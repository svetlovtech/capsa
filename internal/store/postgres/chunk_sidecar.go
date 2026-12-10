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

// ListConceptChunks answers a page of the bundle Slug's concepts in the byte order of their keys, each with its
// chunks in ordinal order, the path of the last — where the next page starts — and whether more follow. With Keys
// the concepts are the keys' (a key is a slug, a slash and a path) and more is false. Identity names the vectors:
// with one, a concept's chunks are the ones it made, with their vectors; with none, every chunk is, with the model
// that made its vector and without the vectors. One statement reads a page: one snapshot.
func (s *Store) ListConceptChunks(ctx context.Context, p *store.ChunkPage) (out []store.ConceptChunks, last string, more bool, err error) {
	if len(p.Keys) == 0 && p.Limit <= 0 {
		p.Limit = sidecarPage
	}
	byKey := len(p.Keys) > 0
	var page string
	var args []any
	if byKey {
		page = fmt.Sprintf(`SELECT %s FROM concepts c WHERE c.key = ANY($1::text[])`, sidecarConcept)
		args = []any{p.Keys}
	} else {
		page = fmt.Sprintf(`SELECT %s FROM concepts c WHERE c.key > $1 AND c.key < $2 ORDER BY c.key LIMIT $3`, sidecarConcept)
		args = []any{p.Slug + "/" + p.After, bundleEnd(p.Slug), p.Limit + 1}
	}
	chunks, lastColumn := `ON k.concept_id = c.id`, `COALESCE(k.embedding_model, '')`
	if p.Identity != "" {
		args = append(args, p.Identity)
		chunks += fmt.Sprintf(` AND k.embedding_model = $%d`, len(args))
		lastColumn = `k.embedding::text`
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s, k.ord, COALESCE(k.data->>'heading', ''), k.text, %s
		FROM (%s) c LEFT JOIN chunks k %s ORDER BY c.key, k.ord`, sidecarColumns, lastColumn, page, chunks), args...)
	if err != nil {
		return nil, "", false, fmt.Errorf("list concept chunks: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out, last, more = make([]store.ConceptChunks, 0), "", false
	for rows.Next() {
		var (
			c             store.ConceptChunks
			key           string
			rank          sql.NullInt64
			ord           sql.NullInt32
			heading, text sql.NullString
			vector        sql.NullString
			model         string
			modelOrVector any = &model
		)
		if p.Identity != "" {
			modelOrVector = &vector
		}
		if err := rows.Scan(&c.ID, &key, &c.Path, &c.Version, &c.Title, &c.Hash, &rank, &ord, &heading, &text, modelOrVector); err != nil {
			return nil, "", false, fmt.Errorf("list concept chunks: %w", mapErr(err))
		}
		if rank.Valid {
			r := rank.Int64
			c.Rank = &r
		}
		if len(out) == 0 || key != last {
			out, last = append(out, c), key
		}
		if !ord.Valid {
			continue // the concept has no chunk in the page
		}
		cv := store.ChunkVector{Ord: int(ord.Int32), Heading: heading.String, Text: text.String, Model: model}
		if p.Identity != "" {
			if cv.Vector, err = vectorOf(vector.String); err != nil {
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

// ConceptFilesByKeys reads the files of the concepts named by their keys (`slug/path`): the path, the content and
// the rank of each, in the byte order of the keys. No keys is nothing read.
func (s *Store) ConceptFilesByKeys(ctx context.Context, keys []string) ([]store.ConceptContent, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.key, c.path, COALESCE(c.data->>'content', ''), c.rank
		FROM concepts c WHERE c.key = ANY($1::text[]) ORDER BY c.key`, keys)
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
