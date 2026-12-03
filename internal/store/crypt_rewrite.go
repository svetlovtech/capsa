package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DecryptAll opens every sealed content value in place — what a 0.1.0
// database holds — and returns how many values changed. It needs the key
// that sealed them (SetBox); a value already in plaintext is left alone, so
// it can be re-run. Without a key the walk stops at the first sealed value
// and nothing is changed: the rewrite is one transaction. This is the way
// out of 0.1.0 — `capsa decrypt` — and the only write that opens a value.
func (r *Repo) DecryptAll(ctx context.Context) (int, error) {
	return r.rewriteContent(ctx)
}

// openLegacy is one value's step of DecryptAll: a value 0.1.0 sealed is
// opened for its row, a plaintext one is left as it is.
func (r *Repo) openLegacy(val, aad string) (out string, changed bool, err error) {
	if !strings.HasPrefix(val, sealedPrefix) {
		return val, false, nil
	}
	out, err = r.open(val, aad)
	return out, true, err
}

// openLegacyJSON is openLegacy for a jsonb column (the concept frontmatter):
// the sealed form is a JSON string holding the sealed value; any other
// document is left as it is.
func (r *Repo) openLegacyJSON(raw, aad string) (out string, changed bool, err error) {
	var inner string
	if json.Unmarshal([]byte(raw), &inner) != nil || !strings.HasPrefix(inner, sealedPrefix) {
		return raw, false, nil
	}
	plain, err := r.box.OpenJSON([]byte(raw), aad)
	return string(plain), true, err
}

// The rows of the content tables as the rewrite reads them: the content
// columns and what the AAD is built from. Every column 0.1.0 sealed is
// here, and the one that arrived after it (the skill files'); a column
// missing from this walk would stay sealed for good, which is what
// TestDecryptForgetsNoColumn (store_test.go) holds.
type conceptRow struct {
	ID          int64  `db:"id"`
	BundleID    string `db:"bundle_id"`
	Path        string `db:"path"`
	Title       string `db:"title"`
	Description string `db:"description"`
	Frontmatter string `db:"frontmatter"`
	Body        string `db:"body"`
	Content     string `db:"content"`
}

type versionRow struct {
	ConceptID int64  `db:"concept_id"`
	Version   int    `db:"version"`
	Content   string `db:"content"`
}

type chunkRow struct {
	ConceptID int64  `db:"concept_id"`
	Ord       int    `db:"ord"`
	Heading   string `db:"heading"`
	Text      string `db:"text"`
}

type episodeRow struct {
	ID       int64  `db:"id"`
	BundleID string `db:"bundle_id"`
	Content  string `db:"content"`
}

type queryRow struct {
	ID    int64  `db:"id"`
	Query string `db:"query"`
}

type skillFileRow struct {
	ID        int64  `db:"id"`
	ConceptID int64  `db:"concept_id"`
	Path      string `db:"path"`
	Content   string `db:"content"`
}

// lockedRows reads every row of a SELECT ... FOR UPDATE into memory, for the
// rewrite: the lock the statement took is held until the transaction ends.
func lockedRows[T any](ctx context.Context, tx pgx.Tx, table, query string) ([]T, error) {
	rows, err := tx.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", table, err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[T])
	if err != nil {
		return nil, fmt.Errorf("walk %s: %w", table, err)
	}
	return out, nil
}

// rewriteContent walks every content column of every table and opens the
// values 0.1.0 sealed, in one transaction. The rows are locked for the walk
// (FOR UPDATE): a write that lands meanwhile waits and then sees the
// rewritten row, instead of being overwritten with the text it replaced. The
// wait for such a writer is bounded (Repo.rewriteWait): after it the run
// fails with a message, not a half-rewrite.
func (r *Repo) rewriteContent(ctx context.Context) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockTimeout(r.rewriteWait)); err != nil {
			return fmt.Errorf("set lock timeout: %w", err)
		}

		// concepts: title, description, frontmatter, body, content
		concepts, err := lockedRows[conceptRow](ctx, tx, "concepts", `SELECT id, bundle_id, path, title, description, frontmatter, body, content
			FROM memory_concepts ORDER BY id FOR UPDATE`)
		if err != nil {
			return err
		}
		for _, c := range concepts {
			row := conceptAAD(c.BundleID, c.Path)
			title, ch, err := r.openLegacy(c.Title, row+"title")
			if err != nil {
				return err
			}
			changed := b2i(ch)
			desc, ch, err := r.openLegacy(c.Description, row+"description")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			fm, ch, err := r.openLegacyJSON(c.Frontmatter, row+"frontmatter")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			body, ch, err := r.openLegacy(c.Body, row+"body")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			content, ch, err := r.openLegacy(c.Content, row+"content")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			if changed == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_concepts SET title = $2, description = $3, frontmatter = $4::jsonb,
				body = $5, content = $6 WHERE id = $1`, c.ID, title, desc, fm, body, content); err != nil {
				return fmt.Errorf("rewrite concept %d: %w", c.ID, err)
			}
			n += changed
		}

		// versions: content
		versions, err := lockedRows[versionRow](ctx, tx, "versions", `SELECT concept_id, version, content FROM memory_concept_versions ORDER BY concept_id, version FOR UPDATE`)
		if err != nil {
			return err
		}
		for _, v := range versions {
			content, ch, err := r.openLegacy(v.Content, versionAAD(v.ConceptID, v.Version)+"content")
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_concept_versions SET content = $3 WHERE concept_id = $1 AND version = $2`,
				v.ConceptID, v.Version, content); err != nil {
				return fmt.Errorf("rewrite version %d/%d: %w", v.ConceptID, v.Version, err)
			}
			n++
		}

		// chunks: heading and text; a sealed row had no full-text vector
		// (0.1.0 withheld it), and gets the whole of it here, in the current
		// shape.
		chunks, err := lockedRows[chunkRow](ctx, tx, "chunks", `SELECT concept_id, ord, heading, text FROM memory_chunks ORDER BY concept_id, ord FOR UPDATE`)
		if err != nil {
			return err
		}
		batch := &pgx.Batch{}
		for _, k := range chunks {
			row := chunkAAD(k.ConceptID, k.Ord)
			heading, ch, err := r.openLegacy(k.Heading, row+"heading")
			if err != nil {
				return err
			}
			changed := b2i(ch)
			text, ch, err := r.openLegacy(k.Text, row+"text")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			if changed == 0 {
				continue
			}
			batch.Queue(`UPDATE memory_chunks SET heading = $3, text = $4, tsv = `+r.chunkTSVAt(5)+`, tsv_version = $9, tsv_config = $10 WHERE concept_id = $1 AND ord = $2`,
				k.ConceptID, k.Ord, heading, text, false, heading, text, bigramVector(heading, text), tsvShape, r.ftsConfig)
			n += changed
		}
		if batch.Len() > 0 {
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("rewrite chunks: %w", err)
			}
		}

		// episodes: content
		episodes, err := lockedRows[episodeRow](ctx, tx, "episodes", `SELECT id, bundle_id, content FROM memory_episodes ORDER BY id FOR UPDATE`)
		if err != nil {
			return err
		}
		for _, e := range episodes {
			content, ch, err := r.openLegacy(e.Content, episodeAAD(e.BundleID))
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_episodes SET content = $2 WHERE id = $1`, e.ID, content); err != nil {
				return fmt.Errorf("rewrite episode %d: %w", e.ID, err)
			}
			n++
		}

		// query log: query
		queries, err := lockedRows[queryRow](ctx, tx, "query log", `SELECT id, query FROM memory_query_log ORDER BY id FOR UPDATE`)
		if err != nil {
			return err
		}
		qbatch := &pgx.Batch{}
		for _, q := range queries {
			query, ch, err := r.openLegacy(q.Query, queryAAD())
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			qbatch.Queue(`UPDATE memory_query_log SET query = $2 WHERE id = $1`, q.ID, query)
			n++
		}
		if qbatch.Len() > 0 {
			if err := tx.SendBatch(ctx, qbatch).Close(); err != nil {
				return fmt.Errorf("rewrite query log: %w", err)
			}
		}

		// skill files: content
		skillFiles, err := lockedRows[skillFileRow](ctx, tx, "skill files", `SELECT id, concept_id, path, content
			FROM memory_skill_files ORDER BY id FOR UPDATE`)
		if err != nil {
			return err
		}
		fbatch := &pgx.Batch{}
		for _, f := range skillFiles {
			content, ch, err := r.openLegacy(f.Content, skillFileAAD(f.ConceptID, f.Path)+"content")
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			fbatch.Queue(`UPDATE memory_skill_files SET content = $2 WHERE id = $1`, f.ID, content)
			n++
		}
		if fbatch.Len() > 0 {
			if err := tx.SendBatch(ctx, fbatch).Close(); err != nil {
				return fmt.Errorf("rewrite skill files: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		// The transaction went back: whatever the walk had opened, nothing
		// was changed, and the count says so.
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "55P03" { // lock_not_available
			return 0, fmt.Errorf("rewrite content: a connection holds content rows (an agent writing, or a transaction left open); run it again when agents are idle: %w", err)
		}
		return 0, fmt.Errorf("rewrite content: %w", err)
	}
	return n, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
