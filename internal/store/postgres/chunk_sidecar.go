package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The sidecar of an export: a page of a bundle's concepts with their chunks. The export reads the vectors one
// identity made; the import reads the texts the chunks were cut as, to say which record is the stored chunk's.

// sidecarPage is how many concepts a page of the sidecar holds when the caller names no limit.
const sidecarPage = 100

// sidecarConcept is what the page reads of each concept, and sidecarColumns the same from the page's rows: the
// order ListConceptChunks scans.
const (
	sidecarConcept = `c.id, c.key, c.path, c.version, COALESCE(c.data->>'title', '') AS title, c.content_hash, c.rank`
	sidecarColumns = `c.id, c.key, c.path, c.version, c.title, c.content_hash, c.rank`
)

// The page's part of the statement: the concepts named by their keys, or — by a range — the bundle's after a path
// in the byte order of the keys, a row past the limit.
const (
	sidecarByKeys  = `SELECT %s FROM concepts c WHERE c.key = ANY($1::text[]) AND c.deleted_at IS NULL`
	sidecarByRange = `SELECT %s FROM concepts c WHERE c.key > $1 AND c.key < $2 AND c.deleted_at IS NULL ORDER BY c.key LIMIT $3`
)

// sidecarSelect is the statement of a page: a concept's columns, a chunk's place, heading and text, and — the last
// column — what the page answers, a model or a vector; the rows in the byte order of the keys and in ordinal order.
const sidecarSelect = `SELECT %s, k.ord, COALESCE(k.data->>'heading', ''), k.text, %s
		FROM (%s) c LEFT JOIN chunks k %s ORDER BY c.key, k.ord`

// ListConceptChunks answers a page of the bundle Slug's concepts in the byte order of their keys, each with its
// chunks in ordinal order, the path of the last — where the next page starts — and whether more follow. With Keys
// the concepts are the keys' (a key is a slug, a slash and a path) and more is false. Identity names the vectors:
// with one, a concept's chunks are the ones it made, with their vectors; with none, every chunk is, with the model
// that made its vector and without the vectors. One statement reads a page: one snapshot.
func (s *Store) ListConceptChunks(ctx context.Context, p *store.ChunkPage) (out []store.ConceptChunks, last string, more bool, err error) {
	if len(p.Keys) == 0 && p.Limit <= 0 {
		p.Limit = sidecarPage
	}
	page, args, byKey := sidecarConcepts(p)
	join, column, identity := sidecarChunks(p.Identity, len(args))
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(sidecarSelect, sidecarColumns, column, page, join), append(args, identity...)...)
	if err != nil {
		return nil, "", false, fmt.Errorf("list concept chunks: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out, last, more = make([]store.ConceptChunks, 0), "", false
	scan := (*sidecarRow).scanModel // the last column: the model that made the vector, or the identity's vector
	if len(identity) > 0 {
		scan = (*sidecarRow).scanVector
	}
	var row sidecarRow
	for rows.Next() {
		if err = scan(&row, rows); err != nil {
			return nil, "", false, fmt.Errorf("list concept chunks: %w", mapErr(err))
		}
		c := store.ConceptChunks{ID: row.id, Path: row.path, Version: row.version, Title: row.title, Hash: row.hash}
		if row.rank.Valid {
			r := row.rank.Int64
			c.Rank = &r
		}
		if len(out) == 0 || row.key != last {
			out, last = append(out, c), row.key
		}
		if !row.ord.Valid {
			continue // the concept has no chunk in the page
		}
		cv := store.ChunkVector{Ord: int(row.ord.Int32), Heading: row.heading.String, Text: row.text.String, Model: row.model}
		if len(identity) > 0 {
			if cv.Vector, err = vectorOf(row.vector.String); err != nil {
				return nil, "", false, fmt.Errorf("list concept chunks: %w", err)
			}
		}
		out[len(out)-1].Chunks = append(out[len(out)-1].Chunks, cv)
	}
	if err := rows.Err(); err != nil {
		return nil, "", false, fmt.Errorf("list concept chunks: %w", mapErr(err))
	}
	if !byKey && len(out) > p.Limit {
		out, more = out[:p.Limit], true // the row past the limit says more; its chunks are not the page's
	}
	if len(out) > 0 {
		return out, out[len(out)-1].Path, more, nil
	}
	return out, "", more, nil
}

// sidecarConcepts is the page's part of the statement and its arguments: the concepts named by their keys, or the
// bundle's after a path, in the byte order of the keys, a row past the limit. byKey says which was asked.
func sidecarConcepts(p *store.ChunkPage) (text string, args []any, byKey bool) {
	if len(p.Keys) > 0 {
		return fmt.Sprintf(sidecarByKeys, sidecarConcept), []any{p.Keys}, true
	}
	return fmt.Sprintf(sidecarByRange, sidecarConcept), []any{p.Slug + "/" + p.After, bundleEnd(p.Slug), p.Limit + 1}, false
}

// sidecarChunks is the join of the chunks and the statement's last column: every chunk, with the model that made
// its vector; or, an identity named, the chunks it made — the arguments' last, after n of them — with their
// vectors. args carries the identity, and nothing without one.
func sidecarChunks(identity string, n int) (join, column string, args []any) {
	if identity == "" {
		return `ON k.concept_id = c.id`, `COALESCE(k.embedding_model, '')`, nil
	}
	return fmt.Sprintf(`ON k.concept_id = c.id AND k.embedding_model = $%d`, n+1), `k.embedding::text`, []any{identity}
}

// sidecarRow is one row of a page: a concept's columns, and a chunk's place, heading and text — null when the
// concept has no chunk in the page. The last column is read by the page's mode: the model that made the chunk's
// vector, or the vector itself as the column gives it.
type sidecarRow struct {
	id            int64
	key, path     string
	version       int
	title, hash   string
	rank          sql.NullInt64
	ord           sql.NullInt32
	heading, text sql.NullString
	model         string
	vector        sql.NullString
}

// scanModel reads a row whose last column is the model that made the chunk's vector.
func (r *sidecarRow) scanModel(rows *sql.Rows) error {
	return mapErr(rows.Scan(&r.id, &r.key, &r.path, &r.version, &r.title, &r.hash, &r.rank, &r.ord, &r.heading, &r.text, &r.model))
}

// scanVector reads a row whose last column is the vector as the column gives it.
func (r *sidecarRow) scanVector(rows *sql.Rows) error {
	return mapErr(rows.Scan(&r.id, &r.key, &r.path, &r.version, &r.title, &r.hash, &r.rank, &r.ord, &r.heading, &r.text, &r.vector))
}

// ConceptFilesByKeys reads the files of the concepts named by their keys (`slug/path`): the path, the content and
// the rank of each, in the byte order of the keys. No keys is nothing read.
func (s *Store) ConceptFilesByKeys(ctx context.Context, keys []string) ([]store.ConceptContent, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.key, c.path, COALESCE(c.data->>'content', ''), c.rank
		FROM concepts c WHERE c.key = ANY($1::text[]) AND c.deleted_at IS NULL ORDER BY c.key`, keys)
	if err != nil {
		return nil, fmt.Errorf("list concept files: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := make([]store.ConceptContent, 0, len(keys))
	for rows.Next() {
		var (
			c    store.ConceptContent
			key  string
			rank sql.NullInt64
		)
		if err := rows.Scan(&c.ID, &key, &c.Path, &c.Content, &rank); err != nil {
			return nil, fmt.Errorf("list concept files: %w", mapErr(err))
		}
		if rank.Valid {
			r := rank.Int64
			c.Rank = &r
		}
		out = append(out, c)
	}
	return out, mapErr(rows.Err())
}
