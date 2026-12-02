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

// EncryptAll seals every plaintext content value in place — the rows written
// before a content key was set — and returns how many values changed. It needs
// a key; values already sealed are left alone, so it can be re-run.
func (r *Repo) EncryptAll(ctx context.Context) (int, error) {
	if !r.Enabled() {
		return 0, errors.New("capsa: no content key configured (CAPSA_CONTENT_KEY)")
	}
	return r.rewriteContent(ctx, true)
}

// DecryptAll is EncryptAll's inverse: every sealed value goes back to
// plaintext. A rollback, or the step before a key change.
func (r *Repo) DecryptAll(ctx context.Context) (int, error) {
	return r.rewriteContent(ctx, false)
}

// rewrite is one value's step of EncryptAll/DecryptAll: a no-op for a value
// already in the target form.
func (r *Repo) rewrite(seal bool, val, aad string) (out string, changed bool, err error) {
	if seal {
		if strings.HasPrefix(val, sealedPrefix) {
			return val, false, nil
		}
		out, err = r.seal(val, aad)
		return out, true, err
	}
	if !strings.HasPrefix(val, sealedPrefix) {
		return val, false, nil
	}
	out, err = r.open(val, aad)
	return out, true, err
}

// rewriteJSON is rewrite for a jsonb column (the concept frontmatter): the
// sealed form is a JSON string holding the sealed value.
func (r *Repo) rewriteJSON(seal bool, raw, aad string) (out string, changed bool, err error) {
	var inner string
	sealed := json.Unmarshal([]byte(raw), &inner) == nil && strings.HasPrefix(inner, sealedPrefix)
	if seal == sealed {
		return raw, false, nil
	}
	if seal {
		out, err = r.box.SealJSON([]byte(raw), aad)
		return out, true, err
	}
	plain, err := r.box.OpenJSON([]byte(raw), aad)
	return string(plain), true, err
}

// rewriteContent walks every content column of every table and rewrites the
// values that are not yet in the target form, in one transaction. The rows are
// locked for the walk (FOR UPDATE): a write that lands meanwhile waits and
// then sees the rewritten row, instead of being overwritten with a seal of
// the text it replaced. The wait for such a writer is bounded.
func (r *Repo) rewriteContent(ctx context.Context, seal bool) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '30s'`); err != nil {
			return fmt.Errorf("set lock timeout: %w", err)
		}
		// concepts: title, description, frontmatter, body, content
		rows, err := tx.Query(ctx, `SELECT id, bundle_id, path, title, description, frontmatter, body, content
			FROM memory_concepts ORDER BY id FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("scan concepts: %w", err)
		}
		type conceptRow struct {
			id                              int64
			bundleID, path                  string
			title, description, frontmatter string
			body, content                   string
		}
		var cs []conceptRow
		for rows.Next() {
			var c conceptRow
			if err := rows.Scan(&c.id, &c.bundleID, &c.path, &c.title, &c.description, &c.frontmatter, &c.body, &c.content); err != nil {
				rows.Close()
				return fmt.Errorf("scan concept: %w", err)
			}
			cs = append(cs, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("walk concepts: %w", err)
		}
		for _, c := range cs {
			row := conceptAAD(c.bundleID, c.path)
			title, ch, err := r.rewrite(seal, c.title, row+"title")
			if err != nil {
				return err
			}
			changed := b2i(ch)
			desc, ch, err := r.rewrite(seal, c.description, row+"description")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			fm, ch, err := r.rewriteJSON(seal, c.frontmatter, row+"frontmatter")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			body, ch, err := r.rewrite(seal, c.body, row+"body")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			content, ch, err := r.rewrite(seal, c.content, row+"content")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			if changed == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_concepts SET title = $2, description = $3, frontmatter = $4::jsonb,
				body = $5, content = $6 WHERE id = $1`, c.id, title, desc, fm, body, content); err != nil {
				return fmt.Errorf("rewrite concept %d: %w", c.id, err)
			}
			n += changed
		}

		// versions: content
		vrows, err := tx.Query(ctx, `SELECT concept_id, version, content FROM memory_concept_versions ORDER BY concept_id, version FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("scan versions: %w", err)
		}
		type versionRow struct {
			conceptID int64
			version   int
			content   string
		}
		var vs []versionRow
		for vrows.Next() {
			var v versionRow
			if err := vrows.Scan(&v.conceptID, &v.version, &v.content); err != nil {
				vrows.Close()
				return fmt.Errorf("scan version: %w", err)
			}
			vs = append(vs, v)
		}
		vrows.Close()
		if err := vrows.Err(); err != nil {
			return fmt.Errorf("walk versions: %w", err)
		}
		for _, v := range vs {
			content, ch, err := r.rewrite(seal, v.content, versionAAD(v.conceptID, v.version)+"content")
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_concept_versions SET content = $3 WHERE concept_id = $1 AND version = $2`,
				v.conceptID, v.version, content); err != nil {
				return fmt.Errorf("rewrite version %d/%d: %w", v.conceptID, v.version, err)
			}
			n++
		}

		// chunks: heading and text; sealing drops the tsv, unsealing rebuilds it
		krows, err := tx.Query(ctx, `SELECT concept_id, ord, heading, text FROM memory_chunks ORDER BY concept_id, ord FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("scan chunks: %w", err)
		}
		type chunkRow struct {
			conceptID int64
			ord       int
			heading   string
			text      string
		}
		var ks []chunkRow
		for krows.Next() {
			var k chunkRow
			if err := krows.Scan(&k.conceptID, &k.ord, &k.heading, &k.text); err != nil {
				krows.Close()
				return fmt.Errorf("scan chunk: %w", err)
			}
			ks = append(ks, k)
		}
		krows.Close()
		if err := krows.Err(); err != nil {
			return fmt.Errorf("walk chunks: %w", err)
		}
		batch := &pgx.Batch{}
		queued := 0
		for _, k := range ks {
			row := chunkAAD(k.conceptID, k.ord)
			heading, ch, err := r.rewrite(seal, k.heading, row+"heading")
			if err != nil {
				return err
			}
			changed := b2i(ch)
			text, ch, err := r.rewrite(seal, k.text, row+"text")
			if err != nil {
				return err
			}
			changed += b2i(ch)
			if changed == 0 {
				continue
			}
			if seal {
				batch.Queue(`UPDATE memory_chunks SET heading = $3, text = $4, tsv = NULL WHERE concept_id = $1 AND ord = $2`,
					k.conceptID, k.ord, heading, text)
			} else {
				batch.Queue(`UPDATE memory_chunks SET heading = $3, text = $4, tsv = `+chunkTSV+` WHERE concept_id = $1 AND ord = $2`,
					k.conceptID, k.ord, heading, text, false, heading, text)
			}
			n += changed
			queued++
		}
		if queued > 0 {
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("rewrite chunks: %w", err)
			}
		}

		// episodes: content
		erows, err := tx.Query(ctx, `SELECT id, bundle_id, content FROM memory_episodes ORDER BY id FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("scan episodes: %w", err)
		}
		type episodeRow struct {
			id       int64
			bundleID string
			content  string
		}
		var es []episodeRow
		for erows.Next() {
			var e episodeRow
			if err := erows.Scan(&e.id, &e.bundleID, &e.content); err != nil {
				erows.Close()
				return fmt.Errorf("scan episode: %w", err)
			}
			es = append(es, e)
		}
		erows.Close()
		if err := erows.Err(); err != nil {
			return fmt.Errorf("walk episodes: %w", err)
		}
		for _, e := range es {
			content, ch, err := r.rewrite(seal, e.content, episodeAAD(e.bundleID))
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE memory_episodes SET content = $2 WHERE id = $1`, e.id, content); err != nil {
				return fmt.Errorf("rewrite episode %d: %w", e.id, err)
			}
			n++
		}

		// query log: query
		qrows, err := tx.Query(ctx, `SELECT id, query FROM memory_query_log ORDER BY id FOR UPDATE`)
		if err != nil {
			return fmt.Errorf("scan query log: %w", err)
		}
		type queryRow struct {
			id    int64
			query string
		}
		var qs []queryRow
		for qrows.Next() {
			var q queryRow
			if err := qrows.Scan(&q.id, &q.query); err != nil {
				qrows.Close()
				return fmt.Errorf("scan query: %w", err)
			}
			qs = append(qs, q)
		}
		qrows.Close()
		if err := qrows.Err(); err != nil {
			return fmt.Errorf("walk query log: %w", err)
		}
		qbatch := &pgx.Batch{}
		for _, q := range qs {
			query, ch, err := r.rewrite(seal, q.query, queryAAD())
			if err != nil {
				return err
			}
			if !ch {
				continue
			}
			qbatch.Queue(`UPDATE memory_query_log SET query = $2 WHERE id = $1`, q.id, query)
			n++
		}
		if qbatch.Len() > 0 {
			if err := tx.SendBatch(ctx, qbatch).Close(); err != nil {
				return fmt.Errorf("rewrite query log: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "55P03" { // lock_not_available
			return n, fmt.Errorf("rewrite content: a connection holds content rows (an agent writing, or a transaction left open); run it again when agents are idle: %w", err)
		}
		return n, fmt.Errorf("rewrite content: %w", err)
	}
	return n, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
