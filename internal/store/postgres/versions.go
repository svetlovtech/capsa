package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// A concept's versions: one row a changed write, unique by the concept and its number, so the newest come first
// over the primary key read backwards. What a version wrote is one jsonb; a listing selects the size alone, and
// the content never crosses to it.

// importActors are the actors an import's version carries when no mark was kept: a version written by an older
// capsa is known by its actor alone.
var importActors = []string{"cli", "cli:init"}

// ListVersions lists the versions of a concept, newest first: each the write that made it, its content as
// written. A concept that is not there has none; one in the trash keeps them and shows none — a restore brings
// the concept back with the versions the retention left it.
func (s *Store) ListVersions(ctx context.Context, conceptID int64) ([]store.Version, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, actor, data, created_at FROM versions v WHERE v.concept_id = $1
		AND EXISTS (SELECT 1 FROM concepts c WHERE c.id = v.concept_id AND c.deleted_at IS NULL) ORDER BY version DESC`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	versions := make([]store.Version, 0)
	for rows.Next() {
		v, err := scanVersion(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("list versions: %w", mapErr(err))
		}
		versions = append(versions, *v)
	}
	return versions, mapErr(rows.Err())
}

// ListVersionsPage lists a concept's versions, newest first, below before (0: from the newest): at most limit,
// every one when limit is 0. Only the size of each content crosses to capsa.
func (s *Store) ListVersionsPage(ctx context.Context, conceptID int64, before, limit int) ([]store.VersionSummary, error) {
	var query string
	var args []any
	switch {
	case before > 0 && limit > 0:
		query, args = versionsPageBounded, []any{conceptID, before, limit}
	case before > 0:
		query, args = versionsPageBefore, []any{conceptID, before}
	case limit > 0:
		query, args = versionsPageLimited, []any{conceptID, limit}
	default:
		query, args = versionsPageAll, []any{conceptID}
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	versions := make([]store.VersionSummary, 0)
	for rows.Next() {
		var v store.VersionSummary
		if err := rows.Scan(&v.Version, &v.Actor, &v.Size, &v.ContentHash, &v.CreatedAt); err != nil {
			return nil, fmt.Errorf("list versions: %w", mapErr(err))
		}
		v.CreatedAt = utc(v.CreatedAt)
		versions = append(versions, v)
	}
	return versions, mapErr(rows.Err())
}

// versionsPageHead is a page of the versions: the number, the actor, the size of the content, its hash and the
// instant. The three bounds below are the page's: below a version, at most a count, both.
const versionsPageHead = `SELECT version, actor, octet_length(data->>'content'), data->>'content_hash', created_at
	FROM versions v WHERE v.concept_id = $1
		AND EXISTS (SELECT 1 FROM concepts c WHERE c.id = v.concept_id AND c.deleted_at IS NULL)`

const (
	versionsPageAll     = versionsPageHead + ` ORDER BY version DESC`
	versionsPageBefore  = versionsPageHead + ` AND version < $2 ORDER BY version DESC`
	versionsPageLimited = versionsPageHead + ` ORDER BY version DESC LIMIT $2`
	versionsPageBounded = versionsPageHead + ` AND version < $2 ORDER BY version DESC LIMIT $3`
)

// GetVersion returns one version of a concept, n, as it was written. A concept that is not there, in the trash,
// or a version it never had, is ErrNotFound.
func (s *Store) GetVersion(ctx context.Context, conceptID int64, n int) (*store.Version, error) {
	v, err := scanVersion(s.db.QueryRowContext(ctx, `SELECT version, actor, data, created_at FROM versions v WHERE v.concept_id = $1 AND v.version = $2
		AND EXISTS (SELECT 1 FROM concepts c WHERE c.id = v.concept_id AND c.deleted_at IS NULL)`, conceptID, n).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: version %d", store.ErrNotFound, n)
	}
	if err != nil {
		return nil, fmt.Errorf("get version: %w", mapErr(err))
	}
	return v, nil
}

// ImportBases answers the ImportBase of each concept named: every version's number, content hash, actor and mark.
// A concept that is not there, or has no version, answers the zero value. No ids: an empty answer and no statement.
func (s *Store) ImportBases(ctx context.Context, conceptIDs []int64) (map[int64]store.ImportBase, error) {
	bases := make(map[int64]store.ImportBase, len(conceptIDs))
	for _, id := range conceptIDs {
		bases[id] = store.ImportBase{}
	}
	if len(conceptIDs) == 0 {
		return bases, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT concept_id, version, imported OR actor = ANY($2::text[]), data->>'content_hash'
		FROM versions WHERE concept_id = ANY($1::bigint[])`, conceptIDs, importActors)
	if err != nil {
		return nil, fmt.Errorf("import bases: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	// The newest version of each concept, and the newest its imports wrote. A row's order is nobody's: the tally
	// takes any.
	tallies := make(map[int64]*importTally, len(conceptIDs))
	for rows.Next() {
		var id int64
		var n int
		var imported bool
		var hash string
		if err := rows.Scan(&id, &n, &imported, &hash); err != nil {
			return nil, fmt.Errorf("import bases: %w", mapErr(err))
		}
		base, tally := bases[id], tallies[id]
		if tally == nil {
			tally = &importTally{}
			tallies[id] = tally
		}
		tally.take(n, imported, hash, &base)
		bases[id] = base
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("import bases: %w", mapErr(err))
	}
	return bases, nil
}

// PruneVersions deletes at most limit versions that stand under keep, a concept at a time from its oldest: of
// every concept the versions whose number is under version − keep + 1 go, and its newest keep stay, the current one
// among them. Three stay besides, wherever they stand under the line: a version the newest an import wrote of its
// concept — the next import decides by its content —, the version a review mark was left on, and a version a mark's
// sources name. One statement, no audit row and no counter: a deleted version was not a change. keep under 1, or a
// limit under 1, deletes nothing. The answer is how many went: a full page may leave more to the next pass.
func (s *Store) PruneVersions(ctx context.Context, keep, limit int) (int, error) {
	if keep < 1 || limit < 1 {
		return 0, nil
	}
	out, err := s.db.ExecContext(ctx, pruneVersionsSQL, keep, limit)
	if err != nil {
		return 0, fmt.Errorf("prune versions: %w", mapErr(err))
	}
	gone, err := out.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune versions: %w", mapErr(err))
	}
	return int(gone), nil
}

// pruneVersionsSQL is the retention's one statement: the candidates ordered by the concept and its oldest first, cut
// at a page. A concept with no version under the line gives none, and the walk of the index stops at the page.
const pruneVersionsSQL = `DELETE FROM versions
WHERE (concept_id, version) IN (
	SELECT v.concept_id, v.version
	FROM versions v
	JOIN concepts c ON c.id = v.concept_id
	WHERE v.version < c.version - $1 + 1
	  AND NOT (v.imported AND NOT EXISTS (
			SELECT 1 FROM versions i WHERE i.concept_id = v.concept_id AND i.imported AND i.version > v.version))
	  AND NOT EXISTS (
			SELECT 1 FROM review_marks m
			WHERE m.bundle_id = c.bundle_id AND m.path = c.path AND m.note_version = v.version)
	  AND NOT EXISTS (
			SELECT 1 FROM review_marks m, jsonb_array_elements(m.sources) s
			WHERE m.bundle_id = c.bundle_id AND s->>'path' = c.path AND (s->>'version')::integer = v.version)
	ORDER BY v.concept_id, v.version
	LIMIT $2)`

// StoredHashes answers each concept of the bundle by path with its id, the version it stands at, the content hash it
// stores and whether it stands in the trash: one read, every row — a concept in the trash among them, since an import's
// file of its path is written. An unknown bundle has none.
func (s *Store) StoredHashes(ctx context.Context, bundleID string) (map[string]store.StoredConcept, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, content_hash, deleted_at IS NOT NULL, version FROM concepts WHERE bundle_id = $1`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("stored hashes: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]store.StoredConcept)
	for rows.Next() {
		var c store.StoredConcept
		var path string
		if err := rows.Scan(&c.ID, &path, &c.Hash, &c.Trashed, &c.Version); err != nil {
			return nil, fmt.Errorf("stored hashes: %w", mapErr(err))
		}
		out[path] = c
	}
	return out, mapErr(rows.Err())
}

// scanVersion decodes one row of a version: its number, its actor, its data and its instant.
func scanVersion(scan func(dest ...any) error) (*store.Version, error) {
	var (
		v   store.Version
		raw []byte
	)
	if err := scan(&v.Version, &v.Actor, &raw, &v.CreatedAt); err != nil {
		return nil, err
	}
	var d versionData
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("a version's data: %w", err)
	}
	v.Content, v.ContentHash, v.CreatedAt = d.Content, d.ContentHash, utc(v.CreatedAt)
	return &v, nil
}

// importTally follows one concept's versions as they are read: the newest of them, and the newest an import wrote.
type importTally struct {
	any, imported int
}

// take counts one version of the concept into its base.
func (t *importTally) take(n int, imported bool, hash string, base *store.ImportBase) {
	base.Versions++
	if n > t.any {
		t.any, base.NewestImported = n, imported
	}
	if imported && n > t.imported {
		t.imported, base.ImportHash = n, hash
	}
}
