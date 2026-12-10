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
// written. A concept that is not there has none.
func (s *Store) ListVersions(ctx context.Context, conceptID int64) ([]store.Version, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, actor, data, created_at FROM versions WHERE concept_id = $1 ORDER BY version DESC`, conceptID)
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
	FROM versions WHERE concept_id = $1`

const (
	versionsPageAll     = versionsPageHead + ` ORDER BY version DESC`
	versionsPageBefore  = versionsPageHead + ` AND version < $2 ORDER BY version DESC`
	versionsPageLimited = versionsPageHead + ` ORDER BY version DESC LIMIT $2`
	versionsPageBounded = versionsPageHead + ` AND version < $2 ORDER BY version DESC LIMIT $3`
)

// GetVersion returns one version of a concept, n, as it was written. A concept that is not there, or a version it
// never had, is ErrNotFound.
func (s *Store) GetVersion(ctx context.Context, conceptID int64, n int) (*store.Version, error) {
	v, err := scanVersion(s.db.QueryRowContext(ctx,
		`SELECT version, actor, data, created_at FROM versions WHERE concept_id = $1 AND version = $2`, conceptID, n).Scan)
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

// StoredHashes answers each concept of the bundle by path with its id and the content hash it stores: one read,
// every row. An unknown bundle has none.
func (s *Store) StoredHashes(ctx context.Context, bundleID string) (map[string]store.StoredConcept, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, content_hash FROM concepts WHERE bundle_id = $1`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("stored hashes: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]store.StoredConcept)
	for rows.Next() {
		var c store.StoredConcept
		var path string
		if err := rows.Scan(&c.ID, &path, &c.Hash); err != nil {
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
