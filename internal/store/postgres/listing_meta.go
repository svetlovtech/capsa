package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// The two reads of a search's listing: what a page of hits says of its concepts beside the chunks — the tags and the
// time of the last change, and the counts of links — each in one statement for the whole page.

// ConceptMeta reads the tags and the time of the last change of the concepts named by their keys: one statement over
// the index of the key, the tags from the row's data as its file names them. A concept in the trash answers no row.
func (s *Store) ConceptMeta(ctx context.Context, keys []string) ([]store.ConceptMeta, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.key, c.data->'tags', c.updated_at FROM concepts c
		WHERE c.key = ANY($1::text[]) AND c.deleted_at IS NULL`, keys)
	if err != nil {
		return nil, fmt.Errorf("concept meta: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.ConceptMeta{}
	for rows.Next() {
		var (
			m    store.ConceptMeta
			tags []byte
		)
		if err := rows.Scan(&m.Key, &tags, &m.UpdatedAt); err != nil {
			return nil, fmt.Errorf("concept meta: %w", mapErr(err))
		}
		if len(tags) > 0 && string(tags) != "null" {
			if err := json.Unmarshal(tags, &m.Tags); err != nil {
				return nil, fmt.Errorf("concept meta: the tags of a concept: %w", err)
			}
		}
		m.UpdatedAt = utc(m.UpdatedAt)
		out = append(out, m)
	}
	if err := mapErr(rows.Err()); err != nil {
		return nil, fmt.Errorf("concept meta: %w", err)
	}
	return out, nil
}

// LinkCounts reads how many links each concept named by its key has, both ways: the edges that leave it on the primary
// key of links and those that reach it on links_to_concept, each to a concept that is not in the trash — as
// memory_links counts them, a link a concept makes to itself both ways. A concept without links is a row of zero.
func (s *Store) LinkCounts(ctx context.Context, keys []string) ([]store.LinkCount, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		WITH asked AS (SELECT c.id, c.key FROM concepts c WHERE c.key = ANY($1::text[]) AND c.deleted_at IS NULL),
		edges AS (
			SELECT l.src_id AS id FROM links l JOIN asked a ON a.id = l.src_id
				JOIN concepts n ON n.id = l.dst_id AND n.deleted_at IS NULL
			UNION ALL
			SELECT l.dst_id AS id FROM links l JOIN asked a ON a.id = l.dst_id
				JOIN concepts n ON n.id = l.src_id AND n.deleted_at IS NULL
		)
		SELECT a.key, count(e.id) FROM asked a LEFT JOIN edges e ON e.id = a.id GROUP BY a.key`, keys)
	if err != nil {
		return nil, fmt.Errorf("link counts: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.LinkCount{}
	for rows.Next() {
		var (
			c store.LinkCount
			n int64
		)
		if err := rows.Scan(&c.Key, &n); err != nil {
			return nil, fmt.Errorf("link counts: %w", mapErr(err))
		}
		c.N = int(n)
		out = append(out, c)
	}
	if err := mapErr(rows.Err()); err != nil {
		return nil, fmt.Errorf("link counts: %w", err)
	}
	return out, nil
}
