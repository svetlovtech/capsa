package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The family of the connections: a folder of a provider one bundle's files are followed by, its secret in a table
// of its own, and the cursor its pass keeps. A write of the doors carries its audit row last, in its own
// transaction, and wakes the feed's reader once it has committed — the row names the connection by its id, never
// by its title; the pass's writes of the cursor, the backoff and the refusal carry a row only where something
// changed, and wake only where a row stands. The secret is read by ConnectionSecret alone and is in no row a
// listing answers.

// connectionColumns is a row of the connections as every read of the family answers it. The mime types cross as
// JSON text: the array is the driver's business in neither direction.
// connectionFields is the same row unqualified: what a write's RETURNING answers, where no alias stands.
const connectionFields = `id, bundle_id, provider, title, root, array_to_json(mime_types)::text, max_mb, cursor, cursor_at,
	next_pass_at, backoff, state, created_at, updated_at, listing, reconcile_after`

const connectionColumns = `c.id, c.bundle_id, c.provider, c.title, c.root, array_to_json(c.mime_types)::text, c.max_mb, c.cursor,
	c.cursor_at, c.next_pass_at, c.backoff, c.state, c.created_at, c.updated_at, c.listing, c.reconcile_after`

// absentPredicate says of an asset's row that a whole listing did not name it: the connection's, taken by a pass,
// not gone and marked with a number that is not the listing's — a connection reading no listing (0) has none —,
// or gone with its concept still live, its mark whatever it is: the write that set the row gone landed and the
// trash after it did not — refused by a page's mark, and the write-back that follows refused in its turn — and
// the deletion is asked again until it is whole, brought back or trashed. A gone asset whose concept is in the
// trash is taken already. The statement joins the concept (c).
const absentPredicate = `a.connection_id = n.id AND a.kind = $2 AND n.listing <> 0 AND (a.listed <> n.listing OR a.state = $3)
	AND (a.state <> $3 OR c.deleted_at IS NULL)`

// scanConnection reads one row of the connections: the cursor's instant as the asset's nullable columns are.
func scanConnection(sc scanner) (*store.Connection, error) {
	var c store.Connection
	var mimes string
	var cursorAt sql.NullTime
	if err := sc.Scan(&c.ID, &c.BundleID, &c.Provider, &c.Title, &c.Root, &mimes, &c.MaxMB, &c.Cursor, &cursorAt,
		&c.NextPassAt, &c.Backoff, &c.State, &c.CreatedAt, &c.UpdatedAt, &c.Listing, &c.After); err != nil {
		return nil, fmt.Errorf("scan connection: %w", err)
	}
	if err := json.Unmarshal([]byte(mimes), &c.MimeTypes); err != nil {
		return nil, fmt.Errorf("scan connection: the mime types: %w", err)
	}
	c.CursorAt = nullableTime(cursorAt)
	return &c, nil
}

// mimeTypes is the connection's mime types as the statement takes them: never NULL, an empty array for none.
func mimeTypes(c *store.Connection) []string {
	if len(c.MimeTypes) == 0 {
		return []string{}
	}
	return c.MimeTypes
}

// bundleForAudit is the bundle a connection's audit row names, read in the write's own transaction: its id and
// its slug, which the row carries. An unknown base is ErrNotFound.
func bundleForAudit(ctx context.Context, tx *sql.Tx, id string) (*store.Bundle, error) {
	var b store.Bundle
	err := tx.QueryRowContext(ctx, `SELECT id, slug FROM bundles WHERE id = $1`, id).Scan(&b.ID, &b.Slug)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, store.ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("the bundle of a connection: %w", mapErr(err))
	}
	return &b, nil
}

// connectionRef is what a connection's audit row names where a concept's row names its path: the connection's id,
// never its title — a title is a person's words, and the row is kept (docs/files.md: identifiers only).
func connectionRef(id int64) string { return strconv.FormatInt(id, 10) }

// connectionForAudit is the bundle a connection's audit row names, by the connection's id and in the write's own
// transaction — what its row names once the row itself is gone. An unknown id is ErrNotFound.
func connectionForAudit(ctx context.Context, tx *sql.Tx, id int64) (*store.Bundle, error) {
	var bundleID string
	err := tx.QueryRowContext(ctx, `SELECT bundle_id FROM connections WHERE id = $1`, id).Scan(&bundleID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, store.ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("the connection: %w", mapErr(err))
	}
	return bundleForAudit(ctx, tx, bundleID)
}

// CreateConnection is Store.CreateConnection: the row and its secret, the audit row last. The cursor is empty and
// its instant NULL; backoff is 0; next_pass_at is the one the caller names. A title the bundle's other connection
// holds is ErrExists.
func (s *Store) CreateConnection(ctx context.Context, c *store.Connection, secret string, audit store.AuditRow) (*store.Connection, error) {
	if err := c.Check(); err != nil {
		return nil, fmt.Errorf("create connection: %w", err)
	}
	var out *store.Connection
	err := s.transact(ctx, func(tx *sql.Tx) error {
		row, err := scanConnection(sqlRow{tx.QueryRowContext(ctx, `INSERT INTO connections (bundle_id, provider, title, root, mime_types, max_mb,
			next_pass_at, backoff, state, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, 0, $8, now(), now())
			RETURNING `+connectionFields, c.BundleID, c.Provider, c.Title, c.Root, mimeTypes(c), c.MaxMB, c.NextPassAt, c.State)})
		if err != nil {
			return mapErr(err)
		}
		out = row
		if _, err := tx.ExecContext(ctx, `INSERT INTO connection_secrets (connection_id, secret) VALUES ($1, $2::jsonb)`,
			out.ID, secret); err != nil {
			return mapErr(err)
		}
		b, err := bundleForAudit(ctx, tx, out.BundleID)
		if err != nil {
			return err
		}
		return auditRow(ctx, tx, audit, b, connectionRef(out.ID), audit.Extra)
	})
	if err != nil {
		return nil, fmt.Errorf("create connection: %w", takenTitle(err, c.Title))
	}
	s.wakeFeed()
	return out, nil
}

// takenTitle is the refusal a title the bundle's other connection holds makes: the index's unique violation read
// as the family's own error, which is ErrExists. Every other error stands as it is.
func takenTitle(err error, title string) error {
	if v, ok := errors.AsType[*store.UniqueViolationError](err); ok && v.Index == "connections_bundle_id_title_key" {
		return &store.TakenTitleError{Title: title}
	}
	return err
}

// UpdateConnection is Store.UpdateConnection: the settings set whole — the title, the root, the mime types, the
// size bound and the state — and the secret where one is given (an empty text leaves it). The cursor, the backoff
// and the next pass are the pass's alone to move, with two exceptions: a connection a hand makes active again —
// from paused or refused — is due now, its failures forgotten; and another root is a first pass again — the cursor
// stands empty and the next pass is due now, the listing of the new folder following from its first page, the old
// root's assets absent from it; the listing left behind stands for nothing — its number is cleared, its unmarked
// files no absent of the new root's — and where a reconciliation stood is the head again. An unknown id is
// ErrNotFound.
func (s *Store) UpdateConnection(ctx context.Context, id int64, c *store.Connection, secret string, audit store.AuditRow) (*store.Connection, error) {
	if err := c.Check(); err != nil {
		return nil, fmt.Errorf("update connection: %w", err)
	}
	var out *store.Connection
	err := s.transact(ctx, func(tx *sql.Tx) error {
		b, err := connectionForAudit(ctx, tx, id)
		if err != nil {
			return err
		}
		row, err := scanConnection(sqlRow{tx.QueryRowContext(ctx, `UPDATE connections SET title = $2, root = $3, mime_types = $4, max_mb = $5, state = $6,
			backoff = CASE WHEN $6 = 'active' AND state <> 'active' THEN 0 ELSE backoff END,
			next_pass_at = CASE WHEN $6 = 'active' AND state <> 'active' THEN now() WHEN root <> $3 THEN now() ELSE next_pass_at END,
			cursor = CASE WHEN root <> $3 THEN '' ELSE cursor END,
			cursor_at = CASE WHEN root <> $3 THEN NULL ELSE cursor_at END,
			listing = CASE WHEN root <> $3 THEN 0 ELSE listing END,
			reconcile_after = CASE WHEN root <> $3 THEN 0 ELSE reconcile_after END,
			updated_at = now() WHERE id = $1 RETURNING `+connectionFields, id, c.Title, c.Root, mimeTypes(c), c.MaxMB, c.State)})
		if errors.Is(err, sql.ErrNoRows) {
			return store.ErrNotFound
		}
		if err != nil {
			return mapErr(err)
		}
		out = row
		if secret != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO connection_secrets (connection_id, secret) VALUES ($1, $2::jsonb)
				ON CONFLICT (connection_id) DO UPDATE SET secret = EXCLUDED.secret`, id, secret); err != nil {
				return mapErr(err)
			}
		}
		return auditRow(ctx, tx, audit, b, connectionRef(id), audit.Extra)
	})
	if err != nil {
		return nil, fmt.Errorf("update connection: %w", takenTitle(err, c.Title))
	}
	s.wakeFeed()
	return out, nil
}

// DeleteConnection is Store.DeleteConnection: the row and its secret, the audit row last. The assets stay — the
// table's rule makes their connection_id NULL — and their bytes stay. An unknown id is ErrNotFound.
func (s *Store) DeleteConnection(ctx context.Context, id int64, audit store.AuditRow) error {
	err := s.transact(ctx, func(tx *sql.Tx) error {
		b, err := connectionForAudit(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM connections WHERE id = $1`, id); err != nil {
			return mapErr(err)
		}
		return auditRow(ctx, tx, audit, b, connectionRef(id), audit.Extra)
	})
	if err != nil {
		return err
	}
	s.wakeFeed()
	return nil
}

// ListConnections is Store.ListConnections: a bundle's connections by id — the rows, without their secrets.
func (s *Store) ListConnections(ctx context.Context, bundleID string) ([]store.Connection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+connectionColumns+` FROM connections c WHERE c.bundle_id = $1 ORDER BY c.id`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list connections: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("list connections: %w", mapErr(err))
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list connections: %w", mapErr(err))
	}
	return out, nil
}

// GetConnection is Store.GetConnection: one connection's row, without its secret. An unknown id is ErrNotFound.
func (s *Store) GetConnection(ctx context.Context, id int64) (*store.Connection, error) {
	c, err := scanConnection(s.db.QueryRowContext(ctx, `SELECT `+connectionColumns+` FROM connections c WHERE c.id = $1`, id))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, store.ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("get connection: %w", mapErr(err))
	}
	return c, nil
}

// ConnectionSecret is Store.ConnectionSecret: what a provider is called with, as the JSON text it was stored as.
// The one read of it — the service asks in the one method that calls the provider, and no view carries the answer.
// An unknown id is ErrNotFound.
func (s *Store) ConnectionSecret(ctx context.Context, id int64) (string, error) {
	var secret string
	err := s.db.QueryRowContext(ctx, `SELECT secret::text FROM connection_secrets WHERE connection_id = $1`, id).Scan(&secret)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", store.ErrNotFound
	case err != nil:
		return "", fmt.Errorf("connection secret: %w", mapErr(err))
	}
	return secret, nil
}

// ConnectionsDue is Store.ConnectionsDue: a page of the connections whose next pass is due — active, and
// next_pass_at at or before now — by their next pass and their id, at most limit rows (ConnectionPageLimit when
// none is named). The page is one statement, served by the partial index of the due.
func (s *Store) ConnectionsDue(ctx context.Context, now time.Time, limit int) ([]store.Connection, error) {
	if limit <= 0 || limit > store.ConnectionPageLimit {
		limit = store.ConnectionPageLimit
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+connectionColumns+` FROM connections c
		WHERE c.state = 'active' AND c.next_pass_at <= $1 ORDER BY c.next_pass_at, c.id LIMIT $2`, now, limit)
	if err != nil {
		return nil, fmt.Errorf("connections due: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("connections due: %w", mapErr(err))
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("connections due: %w", mapErr(err))
	}
	return out, nil
}

// ConnectionSynced is Store.ConnectionSynced: the cursor a pass read to, under the cursor the pass started from —
// one guarded statement, as a claim is. The row is written only where the cursor still is what the pass read, so a
// second replica's write of the same page changes nothing and answers false: its pass ends, with no failure
// recorded. A pass that lands has its failures forgotten and its next pass at next. audit, when not nil, is the
// row a pass that changed something records — in the same transaction, last; a pass that changed nothing writes no
// row. An unknown id answers false. listing, when not nil, is a page of a listing: where the page is the
// listing's first the connection takes a number no mark of its assets holds — one above the greatest mark, and
// above the greatest number a listing of the connection ever took (listing_max, which the first page stands at
// the number too: a listing that named no file leaves no mark, and its number is never taken again) — and the
// files the page names are marked with the number — in the same transaction as the cursor and only where it
// landed, so a replica that kept not the page marks nothing. The marks are bookkeeping: no row and no wake of
// their own, and none is ever cleared: a number never repeats on a connection, so an old mark is never mistaken.
// The listing's first page stands the reconciliation at the head beside its number: nothing of the listing is
// passed over yet. The page's Number is answered once the transaction stands: a page that did not land, or whose
// transaction was taken back, leaves it zero.
func (s *Store) ConnectionSynced(ctx context.Context, id int64, from, cursor string, next time.Time, audit *store.AuditRow, listing *store.ListingPage) (bool, error) {
	landed, written := false, false
	var number int
	// The page lands only where the connection stands at the root the pass listed: one changed between the two
	// makes the page another folder's — kept not, whoever changed it.
	root := ""
	if listing != nil {
		root = listing.Root
	}
	err := s.transact(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `UPDATE connections SET cursor = $2, cursor_at = now(), backoff = 0, next_pass_at = $3,
			updated_at = now(), listing = CASE WHEN $5 = 1 THEN `+listingNumber+` ELSE listing END,
			listing_max = CASE WHEN $5 = 1 THEN `+listingNumber+` ELSE listing_max END,
			reconcile_after = CASE WHEN $5 = 1 THEN 0 ELSE reconcile_after END
			WHERE id = $1 AND cursor = $4 AND root = CASE WHEN $6 = '' THEN root ELSE $6 END RETURNING listing`,
			id, cursor, next, from, listingStep(listing), root).Scan(&number)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return mapErr(err)
		}
		landed = err == nil
		if !landed {
			return nil
		}
		if listing != nil && len(listing.IDs) > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE assets a SET listed = n.listing FROM connections n
				WHERE n.id = a.connection_id AND a.connection_id = $1 AND a.external_id = ANY($2::text[])`, id, listing.IDs); err != nil {
				return mapErr(err)
			}
		}
		if audit == nil {
			return nil
		}
		b, err := connectionForAudit(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := auditRow(ctx, tx, *audit, b, connectionRef(id), audit.Extra); err != nil {
			return err
		}
		written = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("connection synced: %w", err)
	}
	if written {
		s.wakeFeed()
	}
	if landed && listing != nil {
		listing.Number = number
	}
	return landed, nil
}

// listingNumber is the number a listing's first page takes: one above the greatest mark on the connection's assets
// and above the greatest number a listing of the connection ever took — a listing that named no file leaves no
// mark, and its number is not taken again by a replacement listing begun under a pass of it. $1 is the connection.
const listingNumber = `(SELECT GREATEST(COALESCE((SELECT MAX(a.listed) FROM assets a WHERE a.connection_id = n.id), 0), n.listing_max) + 1
			FROM connections n WHERE n.id = $1)`

// listingStep says whether a page is a listing's first: one where it is, none where it is not a listing's page
// or is one of its pages after the first.
func listingStep(l *store.ListingPage) int {
	if l != nil && l.Start {
		return 1
	}
	return 0
}

// ConnectionAbsent is Store.ConnectionAbsent: a page of the assets a whole listing did not name — the connection's,
// taken by a pass, not gone or gone with its concept live, their mark not the listing's number — by their id, at
// most limit rows
// (ConnectionPageLimit when none is named — the ceiling, whatever a pass asks above it), by their id past after, and
// only where the connection's number is the listing the pass saw: under another, the listing was begun again and
// the statement is one and bounded; a pass that takes the page away
// asks again, and the next pass reads the rest. An unknown id answers no row.
func (s *Store) ConnectionAbsent(ctx context.Context, id int64, listing int, after int64, limit int) ([]store.AbsentAsset, error) {
	if limit <= 0 || limit > store.ConnectionPageLimit {
		limit = store.ConnectionPageLimit
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+assetColumns+`, c.path FROM assets a
		JOIN concepts c ON c.id = a.concept_id JOIN connections n ON `+absentPredicate+`
		WHERE a.connection_id = $1 AND n.listing = $5 AND a.id > $6 ORDER BY a.id LIMIT $4`, id, store.AssetConnection, store.AssetGone, limit, listing, after)
	if err != nil {
		return nil, fmt.Errorf("connection absent: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.AbsentAsset{}
	for rows.Next() {
		ar := &absentRow{rows: rows}
		a, err := scanAsset(ar)
		if err != nil {
			return nil, fmt.Errorf("connection absent: %w", mapErr(err))
		}
		out = append(out, store.AbsentAsset{Asset: *a, Path: ar.path})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("connection absent: %w", mapErr(err))
	}
	return out, nil
}

// absentRow is a row of the absent: the asset's row, then its concept's path.
type absentRow struct {
	rows *sql.Rows
	path string
}

func (r *absentRow) Scan(dest ...any) error {
	if err := r.rows.Scan(append(dest, &r.path)...); err != nil {
		return fmt.Errorf("the row: %w", err)
	}
	return nil
}

// ConnectionReconciled is Store.ConnectionReconciled: the end of a pass that took a page of the absent away. Where
// an asset of the connection is absent still, the listing's number stands, after — where the next pass asks the
// absent from — is kept, and the next pass is due at once — the pass goes on with the next page; where none is,
// the number is cleared and after with it: the listing is whole. Under the number the pass saw: where the
// connection's is another, the listing was begun again under the pass, and ErrNotFound answers — nothing is
// reconciled and no row is written. One statement, all from the same predicate. audit, when not nil, is the row
// the pass records — in the same transaction, last — and the feed's reader is woken once it has committed. An
// unknown id is ErrNotFound.
func (s *Store) ConnectionReconciled(ctx context.Context, id int64, listing int, after int64, audit *store.AuditRow) error {
	written := false
	err := s.transact(ctx, func(tx *sql.Tx) error {
		absent := `EXISTS (SELECT 1 FROM assets a JOIN concepts c ON c.id = a.concept_id JOIN connections n ON ` + absentPredicate + ` WHERE n.id = $1 AND n.listing = $4)`
		res, err := tx.ExecContext(ctx, `UPDATE connections SET
			next_pass_at = CASE WHEN `+absent+` THEN now() ELSE next_pass_at END,
			listing = CASE WHEN `+absent+` THEN listing ELSE 0 END,
			reconcile_after = CASE WHEN `+absent+` THEN $5 ELSE 0 END,
			updated_at = now() WHERE id = $1 AND listing = $4`, id, store.AssetConnection, store.AssetGone, listing, after)
		if err != nil {
			return mapErr(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return mapErr(err)
		}
		if n == 0 {
			return store.ErrNotFound
		}
		if audit == nil {
			return nil
		}
		b, err := connectionForAudit(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := auditRow(ctx, tx, *audit, b, connectionRef(id), audit.Extra); err != nil {
			return err
		}
		written = true
		return nil
	})
	if err != nil {
		return fmt.Errorf("connection reconciled: %w", err)
	}
	if written {
		s.wakeFeed()
	}
	return nil
}

// ConnectionFailed is Store.ConnectionFailed: a page the provider refused. The failures in a row grow by one and
// the next pass moves by delay — the service's doubled minute, an hour at most. Nothing else moves: the cursor
// stands where the last change that stood left it. An unknown id is ErrNotFound.
func (s *Store) ConnectionFailed(ctx context.Context, id int64, delay time.Duration) error {
	res, err := s.db.ExecContext(ctx, `UPDATE connections SET backoff = backoff + 1,
		next_pass_at = clock_timestamp() + ($2 * interval '1 millisecond'), updated_at = now() WHERE id = $1`, id, delay.Milliseconds())
	if err != nil {
		return fmt.Errorf("connection failed: %w", mapErr(err))
	}
	return notFoundUnlessOne(res, "connection failed")
}

// ConnectionRefused is Store.ConnectionRefused: the provider refused the connection's credential — a token that ran
// out. Its state is refused until a hand makes it active again; its cursor and its next pass stand. An unknown id
// is ErrNotFound.
func (s *Store) ConnectionRefused(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE connections SET state = 'refused', updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("connection refused: %w", mapErr(err))
	}
	return notFoundUnlessOne(res, "connection refused")
}

// ConnectionDue is Store.ConnectionDue: a hand's «sync now» — the next pass at once. The pass itself is not run
// here. An unknown id is ErrNotFound.
func (s *Store) ConnectionDue(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE connections SET next_pass_at = now(), updated_at = now() WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("connection due: %w", mapErr(err))
	}
	return notFoundUnlessOne(res, "connection due")
}

// ConnectionsOfProvider is Store.ConnectionsOfProvider: the active connections of one provider, by id. A
// notification's door verifies the candidates it answers before any is named.
func (s *Store) ConnectionsOfProvider(ctx context.Context, provider string) ([]store.Connection, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+connectionColumns+` FROM connections c
		WHERE c.provider = $1 AND c.state = 'active' ORDER BY c.id`, provider)
	if err != nil {
		return nil, fmt.Errorf("connections of a provider: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("connections of a provider: %w", mapErr(err))
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("connections of a provider: %w", mapErr(err))
	}
	return out, nil
}

// WakeConnections is Store.WakeConnections: a provider's webhook named the accounts of these connections —
// the active ones among them are due at once, in one statement. Nothing else moves: no cursor, no failure, no
// updated_at — a wake says that something changed and is no change of its own — and no row is written. The
// count is of the rows moved; an id that is not there, paused or refused moves nothing and is no error.
func (s *Store) WakeConnections(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx, `UPDATE connections SET next_pass_at = now() WHERE id = ANY($1::bigint[]) AND state = 'active'`, ids)
	if err != nil {
		return 0, fmt.Errorf("connections woken: %w", mapErr(err))
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("connections woken: %w", mapErr(err))
	}
	return int(n), nil
}

// AssetFetched is Store.AssetFetched: a fetch on demand's write, under the source hash the asker read, the
// hash the asker read, the size and the modified time the asker read and the state pending — one guarded
// statement. A row another ask fetched first changes nothing and answers false: the bytes are the store's by
// their hash, so the asker opens them all the same. A row set anew under the ask — a change's write or the
// unchanged lane's renewal — carries another source hash with no hash and pending still, and answers false
// too: the bytes the ask fetched are not its. A file whose source gives no hash is bound by its size and its
// modified time: none is none, and the source hash alone would tell nothing of a change. The audit row is
// written in the same transaction, last, and only where the write landed; the feed's reader is woken once it
// has committed.
func (s *Store) AssetFetched(ctx context.Context, b *store.Bundle, path, source, expect, sha256 string, size int64,
	modified *time.Time, audit store.AuditRow) (bool, error) {
	landed, written := false, false
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `UPDATE assets a SET sha256 = $1, state = $2, fetched_at = now(), updated_at = now()
			FROM concepts c
			WHERE c.id = a.concept_id AND c.deleted_at IS NULL AND c.bundle_id = $3 AND c.path = $4
				AND a.sha256 IS NOT DISTINCT FROM NULLIF($5, '') AND a.state = $6
				AND a.source_hash IS NOT DISTINCT FROM NULLIF($7, '')
				AND a.size = $8 AND a.modified_at IS NOT DISTINCT FROM $9
			RETURNING a.id`, sha256, store.AssetRead, b.ID, path, expect, store.AssetPending, source, size, modified).Scan(&id)
		switch {
		case err == nil:
			landed = true
		case errors.Is(err, sql.ErrNoRows):
			// The row is there and no longer as it was read, or it is not there: asked apart.
			var stands int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM assets a JOIN concepts c ON c.id = a.concept_id AND c.deleted_at IS NULL
				WHERE c.bundle_id = $1 AND c.path = $2`, b.ID, path).Scan(&stands); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return store.ErrNotFound
				}
				return fmt.Errorf("asset fetched: %w", mapErr(err))
			}
			return nil
		default:
			return fmt.Errorf("asset fetched: %w", mapErr(err))
		}
		if err := auditRow(ctx, tx, audit, b, connectionRef(id), audit.Extra); err != nil {
			return err
		}
		written = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if written {
		s.wakeFeed()
	}
	return landed, nil
}

// notFoundUnlessOne reads a statement's count: one row is the write, none is ErrNotFound.
func notFoundUnlessOne(res sql.Result, what string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", what, mapErr(err))
	}
	if n == 0 {
		return fmt.Errorf("%s: %w", what, store.ErrNotFound)
	}
	return nil
}

// AssetByExternal is Store.AssetByExternal: the row of the asset a connection knows by the provider's id of the
// file — what a pass finds a change by — with its concept's path and version, as the concept stands in the trash
// too. No such asset is ErrNotFound.
func (s *Store) AssetByExternal(ctx context.Context, connectionID int64, externalID string) (a *store.Asset, path string, version int, err error) {
	row := sqlRow{s.db.QueryRowContext(ctx, `SELECT `+assetColumns+`, c.path, c.version FROM assets a
		JOIN concepts c ON c.id = a.concept_id WHERE a.connection_id = $1 AND a.external_id = $2`, connectionID, externalID)}
	a, err = scanAsset(rowScanner{row, []any{&path, &version}})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, "", 0, store.ErrNotFound
	case err != nil:
		return nil, "", 0, fmt.Errorf("asset by external: %w", mapErr(err))
	}
	return a, path, version, nil
}

// BundleByID is Store.BundleByID: the row of a bundle by its id — what a connection's pass reads to write into
// the bundle the connection is bound to. An unknown id is ErrNotFound.
func (s *Store) BundleByID(ctx context.Context, id string) (*store.Bundle, error) {
	b, err := scanBundle(s.db.QueryRowContext(ctx, `SELECT `+bundleColumns+` FROM bundles WHERE id = $1`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get bundle by id: %w", mapErr(err))
	}
	return b, nil
}

// sqlRow is a *sql.Row as the family's scanner: one row's Scan.
type sqlRow struct{ row *sql.Row }

func (r sqlRow) Scan(dest ...any) error {
	if err := r.row.Scan(dest...); err != nil {
		return fmt.Errorf("the row: %w", err)
	}
	return nil
}

// rowScanner is a row read through another scanner and then the columns after it: the asset's row, and what the
// statement answers beside it.
type rowScanner struct {
	sc    scanner
	after []any
}

func (r rowScanner) Scan(dest ...any) error {
	if err := r.sc.Scan(append(dest, r.after...)...); err != nil {
		return fmt.Errorf("the row: %w", err)
	}
	return nil
}
