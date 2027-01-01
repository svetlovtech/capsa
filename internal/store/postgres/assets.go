package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The asset's row, written by the concept's own write (concepts_write.go): in the create lane an insert, in the
// changed lane an upsert by the concept — one row for one concept — and in a write that changes the concept
// nothing, by the row's facts alone (renewAsset): where the write's source hash is not the row's, or where the
// row is gone and the write's state is not, the row is set anew; elsewhere the row stands as it was, marked.
// Last of the lanes and before the audit row: a refused write leaves no row.
//
// The order of the locks is one, and no request takes it otherwise: the bundle's row (holdBase, FOR SHARE), then
// the connection's (holdListing, FOR SHARE; the UPDATEs of ConnectionSynced, ConnectionReconciled and
// UpdateConnection), then the concept's (the UPDATEs of changeConcept, liveAgain, putAway and holdUnchanged), then
// the asset's (namedSince and renewAsset, FOR SHARE; the UPDATEs of the upsert, of markAsset and of
// ConnectionSynced's marks), and the audit's advisory lock last. No request takes an asset's row before its
// concept's; ConnectionSynced takes the connection's and then the assets' with no concept between; nothing
// holding an asset's row waits for a connection's or a concept's — so no two stand in a cycle.

// assetOf refuses, before anything is sent, an asset the write carries on a concept of another type and one
// whose facts are not well-formed.
func assetOf(o *store.WriteOptions, c *store.Concept) error {
	if o.Asset == nil {
		return nil
	}
	if c.Type != okf.AssetType {
		return fmt.Errorf("%w: the concept %s is of the type %s, not %s", store.ErrInvalidAsset, c.Path, c.Type, okf.AssetType)
	}
	if err := o.Asset.Check(); err != nil {
		return fmt.Errorf("%w: the concept %s", err, c.Path)
	}
	return nil
}

// putAsset is the row's statement: the concept's facts under the server's clock. fetched_at is written where
// the bytes' hash is known, and the next attempt where the state waits. The mark is the greater of the row's and
// the write's where it carries one (AssetInput.Listed), and stands as it was where it carries none: a number is
// never taken twice on a connection, so a pass that read the connection under an old listing writes under a newer
// mark and leaves it — the file stays named by the listing that stands. A mark is a number of one connection:
// where the write moves the row to another connection — one path under two connections of a bundle — the row's
// mark is the old connection's number and says nothing of the new, so the write's is taken; kept, a greater one
// would stand against the new connection's listing, and the file would be asked as absent under it. With
// conflict, a row that stands is set anew — the changed lane; without, it is the write's refusal.
func putAsset(conflict bool) string {
	//nolint:dupword // the server's clock is written twice on purpose
	q := `INSERT INTO assets (concept_id, connection_id, external_id, kind, name, path, media_type, size, source_hash, sha256,
		modified_at, link, state, next_attempt_at, created_at, updated_at, fetched_at, listed)
	VALUES ($1, nullif($2, 0), $3, $4, $5, $6, $7, $8, nullif($9, ''), nullif($10, ''), $11, nullif($12, ''), $13,
		CASE WHEN $13 IN ('pending', 'failed') THEN now() END, now(), now(), CASE WHEN $10 <> '' THEN now() END, $14)`
	if !conflict {
		return q
	}
	return q + ` ON CONFLICT (concept_id) DO UPDATE SET connection_id = EXCLUDED.connection_id, external_id = EXCLUDED.external_id,
		kind = EXCLUDED.kind, name = EXCLUDED.name, path = EXCLUDED.path, media_type = EXCLUDED.media_type, size = EXCLUDED.size,
		source_hash = EXCLUDED.source_hash, sha256 = EXCLUDED.sha256, modified_at = EXCLUDED.modified_at, link = EXCLUDED.link,
		state = EXCLUDED.state, next_attempt_at = EXCLUDED.next_attempt_at, updated_at = now(),
		fetched_at = CASE WHEN assets.sha256 IS DISTINCT FROM EXCLUDED.sha256 THEN now() ELSE assets.fetched_at END,
		listed = CASE WHEN assets.connection_id IS NOT DISTINCT FROM EXCLUDED.connection_id
			THEN GREATEST(assets.listed, EXCLUDED.listed) ELSE EXCLUDED.listed END,
		attempts = 0, read_at = NULL, embedded_at = NULL, unembedded = NULL, unembedded_model = NULL`
}

func assetArgs(id int64, a *store.AssetInput) []any {
	return []any{id, a.ConnectionID, a.ExternalID, a.Kind, a.Name, a.Path, a.MediaType, a.Size, a.SourceHash, a.SHA256,
		a.ModifiedAt, a.Link, a.State, a.Listed}
}

// insertAsset is the create lane's row. A row that stands for the concept is a unique violation — the store's
// error, by its SQLSTATE.
func insertAsset(ctx context.Context, tx *sql.Tx, id int64, a *store.AssetInput) error {
	return mapErr(tx.QueryRowContext(ctx, putAsset(false)+` RETURNING id`, assetArgs(id, a)...).Scan(new(int64)))
}

// upsertAsset is a changed lane's row, and the row renewAsset sets anew: the facts set anew under the concept.
func upsertAsset(ctx context.Context, tx *sql.Tx, id int64, a *store.AssetInput) error {
	return mapErr(tx.QueryRowContext(ctx, putAsset(true)+` RETURNING id`, assetArgs(id, a)...).Scan(new(int64)))
}

// holdListing is the guard of a write decided under a listing's number (AssetInput.UnderListing): the connection is
// held to that number — a shared lock on its row, so a listing's page that would move it waits for this write, and
// one that moved it already is seen — before the write's lane is chosen, so every lane answers it alike: another
// number is store.ErrListingMoved and nothing of the write lands, a lane that would send no row included. The
// asset's own row is read after it, in the same transaction (concept is its concept's id): one marked with the
// number was named by a live change under the listing since the selection — it is not absent, and the write
// answers store.ErrAssetNamed and lands nothing either.
func holdListing(ctx context.Context, tx *sql.Tx, a *store.AssetInput, concept int64) error {
	if a.UnderListing <= 0 {
		return nil
	}
	var one int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM connections WHERE id = $1 AND listing = $2 FOR SHARE`,
		a.ConnectionID, a.UnderListing).Scan(&one)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return store.ErrListingMoved
	case err != nil:
		return mapErr(err)
	}
	if concept == 0 {
		return nil
	}
	var named bool
	err = tx.QueryRowContext(ctx, `SELECT count(*) > 0 FROM assets WHERE concept_id = $1 AND connection_id = $2 AND listed = $3`,
		concept, a.ConnectionID, a.UnderListing).Scan(&named)
	switch {
	case err != nil:
		return mapErr(err)
	case named:
		return store.ErrAssetNamed
	}
	return nil
}

// namedSince is holdListing's read of the asset's row again, under the concept's row: the changed lane holds the
// concept — changeConcept took its row — and a live write's mark takes the asset's alone, so between the first
// read and the upsert one may land: the upsert keeps the mark and sets the row gone. Read for share after the
// concept's row, the mark is seen and the write answers store.ErrAssetNamed, nothing landing. The order is the
// lane's own — the concept's row, then the asset's — never the other way: a changed write of the same file takes
// them so, and a lock taken before the concept's would stand in a cycle with it.
func namedSince(ctx context.Context, tx *sql.Tx, a *store.AssetInput, concept int64) error {
	if a.UnderListing <= 0 {
		return nil
	}
	var listed int
	err := tx.QueryRowContext(ctx, `SELECT listed FROM assets WHERE concept_id = $1 AND connection_id = $2 FOR SHARE`,
		concept, a.ConnectionID).Scan(&listed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return mapErr(err)
	case listed == a.UnderListing:
		return store.ErrAssetNamed
	}
	return nil
}

// goneStill is the bring-back's guard (AssetInput.BringBack), read under the concept's row — which every lane
// holds before it: the changed lane, the unchanged one and the revival — and before the asset's is read or written: the change was built from a row read gone with the
// write's source hash, and it lands only where the row still stands so under the concept and the connection.
// Another state or another hash is a write that set the row since the read — a change of the file, another
// replica's bring-back — and the write answers store.ErrAssetMoved, nothing landing: the hash read before that
// write is never written over it. No row of the connection under the concept is answered alike. The order is
// the lane's own, the concept's row then the asset's, so no two stand in a cycle.
func goneStill(ctx context.Context, tx *sql.Tx, a *store.AssetInput, concept int64) error {
	if !a.BringBack {
		return nil
	}
	var still bool
	err := tx.QueryRowContext(ctx, `SELECT state = $3 AND source_hash IS NOT DISTINCT FROM nullif($4, '') FROM assets
		WHERE concept_id = $1 AND connection_id = $2 FOR SHARE`, concept, a.ConnectionID, store.AssetGone, a.SourceHash).Scan(&still)
	switch {
	case errors.Is(err, sql.ErrNoRows), err == nil && !still:
		return store.ErrAssetMoved
	case err != nil:
		return mapErr(err)
	}
	return nil
}

// holdUnchanged is the unchanged lane's guard before its file's mark: the concept's row at the version the write
// read, taken as the changed lane takes it. The gone-write of a reconciliation holds that row from its own write
// to its commit; a live write that read the concept before it and finds nothing changed would mark the file under
// the listing while the gone-write stands — and the trash that ends the deletion, which reads the version alone,
// would take a concept the listing named. Zero rows — the concept moved on since the read — answers errWriteAgain:
// the write is read again and takes the lane the concept stands at, the changed one over a gone-write, which
// brings the file back under its mark.
func holdUnchanged(ctx context.Context, tx *sql.Tx, id int64, version int) error {
	written, err := tx.ExecContext(ctx, `UPDATE concepts SET version = version WHERE id = $1 AND version = $2`, id, version)
	if err != nil {
		return mapErr(err)
	}
	n, err := written.RowsAffected()
	if err != nil {
		return mapErr(err)
	}
	if n == 0 {
		return errWriteAgain
	}
	return nil
}

// markAsset is a write that leaves the concept's content as it stands writing to the row: the row itself is not
// sent, and two things of the file are its own — the mark it carries (AssetInput.Listed), and its connection
// where the row has none. The mark is what a live change's page names the file with under the listing, whatever
// the write's lane; the greater of the row's and the write's is kept, as putAsset keeps it. The other lanes take
// the mark with the row. The answer is the rows the statement moved — one where a mark stood above the row's or a
// row was claimed, zero where the row stands as it was.
//
// The claim: a connection dropped leaves its rows with no connection, and a connection made again under the same
// title lists the same files — the concept's body is the same, so the write changes nothing, and the row would
// never be the new connection's: found by no external id, marked by no page, absent from no listing. A row of the
// connection kind with no connection is taken by the write's connection, with the write's external id and its mark
// alone — the dropped connection's number says nothing of the new one's listing, and kept it would stand against
// it. An upload's row is never claimed: it is of another kind.
func markAsset(ctx context.Context, tx *sql.Tx, id int64, a *store.AssetInput) (int64, error) {
	if a.Listed <= 0 && a.ConnectionID == 0 {
		return 0, nil
	}
	moved, err := tx.ExecContext(ctx, `UPDATE assets SET
		connection_id = COALESCE(connection_id, $3),
		external_id = CASE WHEN connection_id IS NULL THEN $4 ELSE external_id END,
		listed = CASE WHEN connection_id IS NULL THEN $1 ELSE GREATEST(listed, $1) END
		WHERE concept_id = $2 AND (connection_id = $3 OR (connection_id IS NULL AND kind = $5 AND $3 <> 0))
			AND (connection_id IS NULL OR listed < $1)`,
		a.Listed, id, a.ConnectionID, a.ExternalID, store.AssetConnection)
	if err != nil {
		return 0, mapErr(err)
	}
	n, err := moved.RowsAffected()
	if err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

// renewAsset is the row of a write that leaves the concept's content as it stands — the unchanged lane and the
// revival lane — decided by the row's facts, under the concept's row the lane holds already. Where one of the
// write's kind stands under the concept it is read for share, and set anew — by upsertAsset: pending, fetched
// again — only where the write's source hash is not empty and the row's is distinct from it, or where the row is
// gone and the write's state is not. Never by the state alone: a connection's change always carries pending, and
// a row ready with the write's hash is the write's — set anew, it would be fetched again at every pass; one
// pending or failed with the write's hash stands as it is, the worker's own attempts. Elsewhere, and where no row
// of the kind stands, the row is marked as before (markAsset), which writes nothing where none stands. An
// upload's row is never read for this, never claimed and never set anew. The answer says whether anything of the
// row moved: it was set anew, a mark moved or a row was claimed — and the hash the row cited before and cites
// no more (freedHash).
func renewAsset(ctx context.Context, tx *sql.Tx, id int64, a *store.AssetInput) (moved bool, freed []string, err error) {
	if a.Kind == store.AssetConnection {
		var hash, sum sql.NullString
		var state string
		err := tx.QueryRowContext(ctx, `SELECT source_hash, state, sha256 FROM assets WHERE concept_id = $1 AND kind = $2 FOR SHARE`, id, a.Kind).
			Scan(&hash, &state, &sum)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, nil, mapErr(err)
		}
		if err == nil && ((a.SourceHash != "" && (!hash.Valid || hash.String != a.SourceHash)) ||
			(state == store.AssetGone && a.State != store.AssetGone)) {
			if err := upsertAsset(ctx, tx, id, a); err != nil {
				return false, nil, err
			}
			return true, freedHash(sum.String, a.SHA256), nil
		}
	}
	n, err := markAsset(ctx, tx, id, a)
	return n > 0, nil, err
}

// assetHash is the hash the asset's row cites under a concept — "" where no row stands or the row holds none,
// a connection's file not fetched. The caller holds the concept's row, as every lane does before the asset's
// is read: no two writes of one asset interleave.
func assetHash(ctx context.Context, tx *sql.Tx, concept int64) (string, error) {
	var sum sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT sha256 FROM assets WHERE concept_id = $1`, concept).Scan(&sum)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", mapErr(err)
	}
	return sum.String, nil
}

// freedHash names the hash an asset's row cited before a write set it anew and cites no more: the former,
// where the row named one and the write names another.
func freedHash(before, after string) []string {
	if before == "" || before == after {
		return nil
	}
	return []string{before}
}

// assetColumns is a row of the assets as GetAsset and AssetsWaiting read it.
const assetColumns = `a.id, a.concept_id, a.connection_id, a.external_id, a.kind, a.name, a.path, a.media_type, a.size,
	a.source_hash, a.sha256, a.modified_at, a.link, a.state, a.attempts, a.next_attempt_at, a.created_at, a.updated_at, a.fetched_at,
	a.read_at, a.embedded_at, a.unembedded`

// scanner is what a row and rows have alike: one row's Scan.
type scanner interface {
	Scan(dest ...any) error
}

// scanAsset reads one row of the assets: the nullable columns into the asset's pointers, and nothing of a file.
// A read that joins a column of its own after the row's hands its destination in extra.
func scanAsset(sc scanner, extra ...any) (*store.Asset, error) {
	var a store.Asset
	var ext, kind, name, p, mt, state string
	var sourceHash, sum, link sql.NullString
	var modified, fetched, read, embedded, next sql.NullTime
	var unembedded sql.NullString
	err := sc.Scan(append([]any{&a.ID, &a.ConceptID, &a.ConnectionID, &ext, &kind, &name, &p, &mt, &a.Size, &sourceHash, &sum,
		&modified, &link, &state, &a.Attempts, &next, &a.CreatedAt, &a.UpdatedAt, &fetched, &read, &embedded, &unembedded}, extra...)...)
	if err != nil {
		// As it came: sql.ErrNoRows is the caller's to read before any mapping.
		return nil, fmt.Errorf("scan asset: %w", err)
	}
	a.ExternalID, a.Kind, a.Name, a.Path, a.MediaType, a.State = ext, kind, name, p, mt, state
	// sha256 is NULL until a connection's file is fetched: an upload's is written with its row.
	a.SourceHash, a.SHA256, a.Link = sourceHash.String, sum.String, link.String
	a.ModifiedAt, a.FetchedAt, a.ReadAt, a.EmbeddedAt = nullableTime(modified), nullableTime(fetched), nullableTime(read), nullableTime(embedded)
	a.NextAttemptAt = nullableTime(next)
	a.Unembedded = unembedded.String
	return &a, nil
}

// nullableTime answers a nullable timestamp as the asset's column does: nil where the row holds NULL.
func nullableTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	at := utc(t.Time)
	return &at
}

// GetAsset is Store.GetAsset: the row of the asset under a concept's path. A concept in the trash, an unknown
// path and a concept with no row of the assets answer ErrNotFound alike.
func (s *Store) GetAsset(ctx context.Context, b *store.Bundle, path string) (*store.Asset, error) {
	a, err := scanAsset(s.db.QueryRowContext(ctx, `SELECT `+assetColumns+` FROM assets a
		JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
		WHERE c.bundle_id = $1 AND c.path = $2`, b.ID, path))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, store.ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("get asset: %w", mapErr(err))
	}
	return a, nil
}

// AssetsWaiting is Store.AssetsWaiting: a page of the assets that wait for the worker, by their next attempt
// and their id, after the cursor — the order the partial index serves. A waiting row always has its next
// attempt: the write sets it with the state.
func (s *Store) AssetsWaiting(ctx context.Context, after *store.AssetCursor, limit int) ([]store.Asset, error) {
	if limit <= 0 || limit > store.AssetPageLimit {
		limit = store.AssetPageLimit
	}
	at, id := time.Unix(0, 0), int64(0)
	if after != nil {
		at, id = after.NextAttemptAt, after.ID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+assetColumns+` FROM assets a WHERE a.state IN ('pending', 'failed')
		AND (a.next_attempt_at, a.id) > ($1::timestamptz, $2) ORDER BY a.next_attempt_at, a.id LIMIT $3`, at, id, limit)
	if err != nil {
		return nil, fmt.Errorf("assets waiting: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []store.Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, fmt.Errorf("assets waiting: %w", mapErr(err))
		}
		out = append(out, *a)
	}
	return out, mapErr(rows.Err())
}

// CountAssetsUnread is Store.CountAssetsUnread: the assets at read with no chunk — a format no reader took.
// A concept in the trash is not counted: the predicate stands under the concept, as on every read.
func (s *Store) CountAssetsUnread(ctx context.Context) (int64, error) {
	return s.assetCount(ctx, "count assets unread", `SELECT count(*) FROM assets a
		JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
		WHERE a.state = 'read' AND NOT EXISTS (SELECT 1 FROM chunks ch WHERE ch.concept_id = a.concept_id)`)
}

// CountImagesUnembedded is Store.CountImagesUnembedded: the assets whose chunk is a picture's — of an empty
// text — with no vector. The state is not asked: a picture stands at embedded without a vector when the pass
// judged it and no model took it.
func (s *Store) CountImagesUnembedded(ctx context.Context) (int64, error) {
	return s.assetCount(ctx, "count images unembedded", `SELECT count(*) FROM assets a
		JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
		JOIN chunks ch ON ch.concept_id = a.concept_id AND ch.text = '' AND ch.embedding IS NULL`)
}

// assetCount is one count of the assets, of the whole database.
func (s *Store) assetCount(ctx context.Context, what, q string) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, q).Scan(&n); err != nil {
		return 0, fmt.Errorf("%s: %w", what, mapErr(err))
	}
	return n, nil
}

// ListAssets is Store.ListAssets: a page of a base's assets whose concept is live — the trash's predicate stands
// on every read — the newest row first by its id, after the cursor's row. The id is the primary key: the order
// asks no index of its own. One statement, cursor or none: without one the cursor's parameter is NULL and the
// condition stands open, as with a state and a connection. One row more than the limit says whether a page
// stands after this one.
func (s *Store) ListAssets(ctx context.Context, b *store.Bundle, q store.AssetListQuery, after *store.AssetListCursor, limit int) (*store.AssetListPage, error) {
	if limit <= 0 || limit > store.AssetPageLimit {
		limit = store.AssetPageLimit
	}
	var cursor, state, connection any
	if after != nil && after.ID > 0 {
		cursor = after.ID
	}
	if q.State != "" {
		state = q.State
	}
	if q.ConnectionID != 0 {
		connection = q.ConnectionID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+assetColumns+`, c.path FROM assets a
		JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
		WHERE c.bundle_id = $1 AND ($2::bigint IS NULL OR a.id < $2)
			AND ($3::text IS NULL OR a.state = $3) AND ($4::bigint IS NULL OR a.connection_id = $4)
		ORDER BY a.id DESC LIMIT $5`, b.ID, cursor, state, connection, limit+1)
	if err != nil {
		return nil, fmt.Errorf("list assets: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	page := &store.AssetListPage{Assets: []store.AssetListed{}}
	for rows.Next() {
		var row store.AssetListed
		a, err := scanAsset(rows, &row.ConceptPath)
		if err != nil {
			return nil, fmt.Errorf("list assets: %w", mapErr(err))
		}
		row.Asset = *a
		if len(page.Assets) == limit {
			// One row more than the limit was read: the page is not the last, and its own last row is where the
			// next page continues — after it.
			page.Next = store.AssetListCursor{ID: page.Assets[limit-1].ID}
			break
		}
		page.Assets = append(page.Assets, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list assets: %w", mapErr(err))
	}
	return page, nil
}
