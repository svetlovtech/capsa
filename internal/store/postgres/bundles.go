package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// A bundle is one row: named by its slug (unique), carrying the uuid every API hands out. Its metadata — the
// title, the description, the OKF version, the settings — is one jsonb: no statement filters on it.

// bundleData is what a bundle's data holds.
type bundleData struct {
	Title       string          `json:"title"`
	Description string          `json:"description"`
	OKFVersion  string          `json:"okf_version"`
	Settings    json.RawMessage `json:"settings"`
}

// bundleColumns is what every read of a bundle selects, in scanBundle's order: the database of its own last, as
// the listing reads it before its counts.
const bundleColumns = `id, slug, data, created_at, updated_at, database`

// dataOf is the bundle's metadata as it is stored.
func dataOf(b *store.Bundle) bundleData {
	return bundleData{Title: b.Title, Description: b.Description, OKFVersion: b.OKFVersion, Settings: b.Settings}
}

func (d bundleData) raw() ([]byte, error) {
	raw, err := json.Marshal(d) //nolint:errchkjson // a bundle's metadata is strings and JSON
	if err != nil {
		return nil, fmt.Errorf("a bundle's data: %w", err)
	}
	return raw, nil
}

// scanBundle decodes one row of bundleColumns: the bundle as it is stored, its times the server's, in UTC.
func scanBundle(scan func(dest ...any) error) (*store.Bundle, error) {
	var (
		b   store.Bundle
		raw []byte
		// The column is absent on every row that stood before it: the base lives in the home.
		database sql.Null[string]
	)
	if err := scan(&b.ID, &b.Slug, &raw, &b.CreatedAt, &b.UpdatedAt, &database); err != nil {
		return nil, err
	}
	if database.Valid {
		b.Database = database.V
	}
	var d bundleData
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("a bundle's data: %w", err)
	}
	b.Title, b.Description, b.OKFVersion, b.Settings = d.Title, d.Description, d.OKFVersion, d.Settings
	if len(b.Settings) == 0 {
		b.Settings = json.RawMessage(`{}`)
	}
	b.CreatedAt, b.UpdatedAt = utc(b.CreatedAt), utc(b.UpdatedAt)
	return &b, nil
}

// UpsertBundle creates the bundle or refreshes its metadata; the settings are replaced as a whole. One statement:
// two first writers of one slug are decided by the unique index, and the loser's refresh writes over the winner's
// metadata. The send options change nothing: a transaction is always awaited.
func (s *Store) UpsertBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, _ ...store.SendOption) (*store.Bundle, error) {
	b := store.DraftBundle(slug, title, description, version, settings)
	raw, err := dataOf(b).raw()
	if err != nil {
		return nil, fmt.Errorf("upsert bundle: %w", err)
	}
	stored, err := scanBundle(s.db.QueryRowContext(ctx, `INSERT INTO bundles (id, slug, data, created_at, updated_at)
		VALUES ($1, $2, $3::jsonb, now(), now())
		ON CONFLICT (slug) DO UPDATE SET data = EXCLUDED.data, updated_at = now()
		RETURNING `+bundleColumns, b.ID, slug, raw).Scan)
	if err != nil {
		return nil, fmt.Errorf("upsert bundle: %w", mapErr(err))
	}
	return stored, nil
}

// CreateBundle stores a new bundle and records its row in the same transaction; it never updates. A slug that is
// taken is refused here by store.ErrExists: the service answers its own before it comes to that, so this is the
// race's refusal — another request's write landed first — and nothing is written, no row among it. Without an
// audit row the bundle alone is stored: the import's way of a bare bundle.
func (s *Store) CreateBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, audit *store.AuditRow) (*store.Bundle, error) {
	return s.StoreBundle(ctx, store.DraftBundle(slug, title, description, version, settings), audit)
}

// StoreBundle stores a bundle as it is given — its id, which the caller chose — and never updates: a slug that is
// taken is refused here by store.ErrExists, and nothing is written, no row among it. The row names the database of the bundle's own
// when it has one, and no database when it has none: the registry's row in the home names the base's database, and
// the base's row in that database names none — a store is one database's, and never routes. A refresh of a
// bundle's metadata leaves the column as it stands. Without an audit row the bundle alone is stored.
func (s *Store) StoreBundle(ctx context.Context, b *store.Bundle, audit *store.AuditRow) (*store.Bundle, error) {
	raw, err := dataOf(b).raw()
	if err != nil {
		return nil, fmt.Errorf("create bundle: %w", err)
	}
	var made *store.Bundle
	err = s.transact(ctx, func(tx *sql.Tx) error {
		stored, err := insertBundle(ctx, tx, b, raw)
		if err != nil {
			return err
		}
		if audit != nil {
			if err := auditRow(ctx, tx, *audit, b, b.Slug, audit.Extra); err != nil {
				return fmt.Errorf("create bundle: %w", err)
			}
		}
		made = stored
		return nil
	})
	if err != nil {
		return nil, err
	}
	if audit != nil {
		s.wakeFeed()
	}
	return made, nil
}

// insertBundle is the one statement that stores a bundle's row, in the caller's transaction: StoreBundle's, and a
// base's making's in the database of its own, where the audit row of the making stands in the same commit.
func insertBundle(ctx context.Context, q querier, b *store.Bundle, raw []byte) (*store.Bundle, error) {
	stored, err := scanBundle(q.QueryRowContext(ctx, `INSERT INTO bundles (database, id, slug, data, created_at, updated_at)
		VALUES (NULLIF($4, ''), $1, $2, $3::jsonb, now(), now())
		ON CONFLICT (slug) DO NOTHING
		RETURNING `+bundleColumns, b.ID, b.Slug, raw, b.Database).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &store.TakenSlugError{Slug: b.Slug}
	}
	if err != nil {
		return nil, fmt.Errorf("create bundle: %w", mapErr(err))
	}
	return stored, nil
}

// GetBundle returns the bundle by slug; one that is not there is ErrNotFound.
func (s *Store) GetBundle(ctx context.Context, slug string) (*store.Bundle, error) {
	b, err := scanBundle(s.db.QueryRowContext(ctx, `SELECT `+bundleColumns+` FROM bundles WHERE slug = $1`, slug).Scan)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("get bundle: %w", mapErr(err))
	}
	return b, nil
}

// bundleIDBySlug answers the id of the bundle stored under the slug, and bundleSlugByID the slug of the one stored
// under the id. One that is not there is ErrNotFound.
func (s *Store) bundleIDBySlug(ctx context.Context, slug string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM bundles WHERE slug = $1`, slug).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", store.ErrNotFound
	case err != nil:
		return "", mapErr(err)
	}
	return id, nil
}

func (s *Store) bundleSlugByID(ctx context.Context, id string) (string, error) {
	var slug string
	err := s.db.QueryRowContext(ctx, `SELECT slug FROM bundles WHERE id = $1`, id).Scan(&slug)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", store.ErrNotFound
	case err != nil:
		return "", mapErr(err)
	}
	return slug, nil
}

// maxListing is how many bundles a listing answers; listingLimit is what it asks the database for, so a row past
// the bound is seen and refused.
const (
	maxListing   = 10000
	listingLimit = maxListing + 1
)

// ListBundles returns every bundle with its counts — the concepts under it, its chunks, among them the indexed and
// the pending ones for the model, and its edges, the links that leave its concepts — by slug, in one statement. model is the configured embedding identity, ""
// without a provider: with none named every vector is as good as any other's, and only a missing one is pending.
// More than maxListing bundles is ErrListingBounded, never a cut listing.
func (s *Store) ListBundles(ctx context.Context, model string) ([]store.BundleWithCount, error) {
	const op = "list bundles"
	args := []any{listingLimit}
	pending := fmt.Sprintf(chunkNoVector, "k")
	if model != "" {
		args = append(args, model)
		// The flag beside the rule, as the whole table's counts read it: a vector at another width under the
		// store's own identity is pending by the adoption's flag alone.
		pending = `(` + fmt.Sprintf(chunkPending, "k", len(args)) + ` OR ` + fmt.Sprintf(adoptedFlag, len(args)) + `)`
	}
	chunksWhere := func(rule string) string {
		return `(SELECT count(*) FROM chunks k JOIN concepts c ON c.id = k.concept_id WHERE c.bundle_id = b.id AND c.deleted_at IS NULL AND (` + rule + `))`
	}
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	rows, err := s.db.QueryContext(ctx, `SELECT b.id, b.slug, b.data, b.created_at, b.updated_at, b.database,
		(SELECT count(*) FROM concepts c WHERE c.bundle_id = b.id AND c.deleted_at IS NULL),
		`+chunksWhere("true")+`, `+chunksWhere(pending)+`, `+chunksWhere("NOT ("+pending+")")+`,
		(SELECT count(*) FROM links l JOIN concepts c ON c.id = l.src_id WHERE c.bundle_id = b.id AND c.deleted_at IS NULL)
		FROM bundles b ORDER BY b.slug LIMIT $1`, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	list := make([]store.BundleWithCount, 0, 8)
	for rows.Next() {
		var concepts, chunks, awaiting, indexed, links int64
		// The bundle's columns, then its counts: one statement answered them in one row.
		b, err := scanBundle(func(dest ...any) error {
			return rows.Scan(append(dest, &concepts, &chunks, &awaiting, &indexed, &links)...)
		})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		list = append(list, store.BundleWithCount{Bundle: *b, Concepts: concepts, Pending: awaiting, Chunks: chunks, Indexed: indexed, Links: links})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(list) >= listingLimit {
		return nil, fmt.Errorf("%s: more than %d bundles, and a listing is bounded at %d: %w", op, maxListing, maxListing, store.ErrListingBounded)
	}
	return list, nil
}

// UpdateBundle changes the title and the description of a stored bundle — one statement, the rest of its data as
// it stands — and records its row in the same transaction: a row that cannot be written takes the change back with
// it. The slug is the row's key and never changes. An unknown slug is ErrNotFound, and nothing is written. Without
// an audit row the record alone is written.
func (s *Store) UpdateBundle(ctx context.Context, slug, title, description string, audit *store.AuditRow) (*store.Bundle, error) {
	var stored *store.Bundle
	err := s.transact(ctx, func(tx *sql.Tx) error {
		b, err := scanBundle(tx.QueryRowContext(ctx, `UPDATE bundles
			SET data = data || jsonb_build_object('title', $2::text, 'description', $3::text), updated_at = now()
			WHERE slug = $1 RETURNING `+bundleColumns, slug, title, description).Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("update bundle: %w", mapErr(err))
		}
		if audit != nil {
			if err := auditRow(ctx, tx, *audit, b, slug, audit.Extra); err != nil {
				return fmt.Errorf("update bundle: %w", mapErr(err))
			}
		}
		stored = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	if audit != nil {
		s.wakeFeed()
	}
	return stored, nil
}

// BundleDatabases reads the registry by its databases: the first base by slug of each, among the bundles named —
// nil or none named is every base's —, by name from the cursor, a page at a time: the home's row is the first and
// comes with the empty cursor, which is the beginning. One row more than the page is asked for: the name answered
// is that row's, and the page that follows begins there; empty, no row does. No count is computed, and maxListing
// is not this read's bound — a registry of any size is read, a page at a time.
func (s *Store) BundleDatabases(ctx context.Context, bundleIDs []string, after string, limit int) ([]store.BundleDatabase, string, error) {
	const op = "bundle databases"
	if limit <= 0 {
		return []store.BundleDatabase{}, "", nil
	}
	// A nil list reaches the server as NULL, and cardinality(NULL) is NULL: the empty list is every base's, as none named is.
	if bundleIDs == nil {
		bundleIDs = []string{}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT ON (COALESCE(database, '')) `+bundleColumns+` FROM bundles
		WHERE (cardinality($1::text[]) = 0 OR id = ANY($1::text[])) AND ($2 = '' OR COALESCE(database, '') >= $2)
		ORDER BY COALESCE(database, ''), slug
		LIMIT $3`, bundleIDs, after, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.BundleDatabase, 0, limit)
	for rows.Next() {
		b, err := scanBundle(rows.Scan)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", op, mapErr(err))
		}
		out = append(out, store.BundleDatabase{Database: b.Database, Bundle: *b})
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(out) <= limit {
		return out, "", nil
	}
	// One row more than the page stood: it is where the page that follows begins.
	next := out[limit].Database
	return out[:limit], next, nil
}

// BundlesAfter reads the registry's rows by slug, a page at a time: after a slug, the rows that follow, at most
// limit; an empty after is the beginning. One row more than the page is asked for: when it stands, the slug
// answered is the page's last row — the page that follows begins after it —; empty, no row does. No count is
// computed, and maxListing is not
// this read's bound — a registry of any size is read, a page at a time. A page is one statement and reads the rows
// as they stand then: what must not change under the read is held by the caller.
func (s *Store) BundlesAfter(ctx context.Context, after string, limit int) ([]store.Bundle, string, error) {
	const op = "bundles after"
	if limit <= 0 {
		return []store.Bundle{}, "", nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+bundleColumns+` FROM bundles WHERE slug > $1 ORDER BY slug LIMIT $2`, after, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.Bundle, 0, limit)
	for rows.Next() {
		b, err := scanBundle(rows.Scan)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", op, mapErr(err))
		}
		out = append(out, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(out) <= limit {
		return out, "", nil
	}
	// One row more than the page stood: a page follows it, and begins after the page's last row.
	return out[:limit], out[limit-1].Slug, nil
}

// DeleteBundle removes a bundle with everything that hangs under it — its concepts with their chunks, versions,
// links and notes — and records its row in the same transaction: a row that cannot be written takes the deletion
// back with it. An unknown slug is ErrNotFound; the audit rows and the tags outlive the bundle. What the base's
// rows cited in the file store is read by HashesOfBase before the door, by the service.
//
// The locks: the bundle's row, then its concepts' rows one by one, as the cascade reaches them. A write holds its
// own concept's row and then asks for a link's target under FOR KEY SHARE (changeConcept): holding a row the
// cascade waits for while it waits for a row the cascade took, the write stands in a cycle with the deletion. The
// server breaks it (40P01) and the transaction that was the victim takes the round again.
func (s *Store) DeleteBundle(ctx context.Context, slug string, audit *store.AuditRow) error {
	err := s.transactAgain(ctx, func(tx *sql.Tx) error {
		var id string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM bundles WHERE slug = $1 FOR UPDATE`, slug).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ErrNotFound
			}
			return fmt.Errorf("delete bundle: %w", mapErr(err))
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM bundles WHERE id = $1`, id); err != nil {
			return fmt.Errorf("delete bundle: %w", mapErr(err))
		}
		// The row comes after the deletion, as after every write: the audit number is taken under a lock every
		// write asks for, and a deletion that held it while it waited for a concept's row would wait on a writer
		// waiting on it.
		if audit != nil {
			if err := auditRow(ctx, tx, *audit, &store.Bundle{ID: id, Slug: slug}, slug, audit.Extra); err != nil {
				return fmt.Errorf("delete bundle: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if audit != nil {
		s.wakeFeed()
	}
	return nil
}

// HashesOfBase is the hashes a base's rows cite in the file store, each once and in the order of the hashes: its
// assets', and its Documents' sources the pass moved to the store — what the base's deletion frees in this
// database. A read: the service asks it before the door and takes the bytes after, once no database cites them.
func (s *Store) HashesOfBase(ctx context.Context, b *store.Bundle) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.sha256 FROM assets a JOIN concepts c ON c.id = a.concept_id
		WHERE c.bundle_id = $1 AND a.sha256 IS NOT NULL
		UNION SELECT sha256 FROM blobs WHERE bundle_id = $1 AND content IS NULL ORDER BY 1`, b.ID)
	if err != nil {
		return nil, fmt.Errorf("the hashes of the base: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var sum string
		if err := rows.Scan(&sum); err != nil {
			return nil, fmt.Errorf("the hashes of the base: %w", mapErr(err))
		}
		out = append(out, sum)
	}
	return out, mapErr(rows.Err())
}

// BundleSlugs answers the slugs of the bundles of the given ids — one statement over the registry's key, with no
// count. An id no bundle has is left out; none asked is none answered.
func (s *Store) BundleSlugs(ctx context.Context, ids []string) (map[string]string, error) {
	const op = "bundle slugs"
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, slug FROM bundles WHERE id = ANY($1::text[])`, ids)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, slug string
		if err := rows.Scan(&id, &slug); err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		out[id] = slug
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return out, nil
}
