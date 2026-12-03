package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Audit records who did what to which concept. tokenID and bundleID may be
// empty; detail may be nil. In a transaction, under the audit lock — like
// every audit row, so that ids follow commits.
func (r *Repo) Audit(ctx context.Context, tokenID, actor, action, bundleID, path string, detail json.RawMessage) error {
	if len(detail) == 0 {
		detail = json.RawMessage(`{}`)
	}
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		if err := lockAudit(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO memory_audit_log (token_id, actor, action, bundle_id, path, detail)
			VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6)`, nullIfEmpty(tokenID), actor, action, nullIfEmpty(bundleID), path, []byte(detail))
		return mapErr(err)
	})
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

// AuditEntry is one audit row.
type AuditEntry struct {
	ID        int64           `db:"id" json:"id"`
	Actor     string          `db:"actor" json:"actor"`
	Action    string          `db:"action" json:"action"`
	Path      string          `db:"path" json:"path"`
	Detail    json.RawMessage `db:"detail" json:"detail"`
	CreatedAt time.Time       `db:"created_at" json:"created_at"`
}

// RecentAudit returns the newest audit rows.
func (r *Repo) RecentAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := r.conn().Query(ctx, `SELECT id AS id, actor AS actor, action AS action, path AS path, detail AS detail,
		created_at AS created_at FROM memory_audit_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("recent audit: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[AuditEntry])
	return out, opErr("recent audit", err)
}

// Change is one thing that happened to the knowledge: a row of the audit
// log among the actions the feed shows. The feed never opens content, so it
// reads the same on a sealed instance with or without a key.
type Change struct {
	// Cursor is the audit row's id: monotonic, and the cursor a client
	// resumes after.
	Cursor int64 `db:"cursor" json:"cursor"`
	// At is when the change was written.
	At time.Time `db:"at" json:"at"`
	// Kind is the action: concept.put, concept.edit, concept.deprecate,
	// concept.delete, task.create, task.claim, task.complete, task.fail,
	// task.release, skill.put, skill.replace_files, bundle.import,
	// bundle.import_skills, bundle.delete, episode.consolidate.
	Kind string `db:"kind" json:"kind"`
	// Actor is whose write it was — a token's name, an identifier, never
	// content — so that a client can skip its own. Empty for a row that
	// names nobody.
	Actor string `db:"actor" json:"actor,omitempty"`
	// Bundle is the bundle's slug — of a deleted bundle, the slug its row
	// carries.
	Bundle string `db:"bundle" json:"bundle"`
	// Path is the concept's path — of a deleted concept too; empty for a
	// change of a whole bundle (its import, its deletion).
	Path string `db:"path" json:"path,omitempty"`
	// Version is the concept's version after the change; for a delete, the
	// version it had; 0 for a bundle-wide change.
	Version int `db:"version" json:"version,omitempty"`
}

// bundleActions are the actions of a whole bundle, whose row names a
// directory or nothing: the feed shows them with no path.
var bundleActions = []string{"bundle.import", "bundle.import_skills", "bundle.delete"}

// changeActions are the actions the change feed shows: what changed the
// knowledge. Not the tokens', not an episode's append (an append-only log
// nobody searches), not a bundle's creation (empty: its first concept is the
// change), not a lint run's summary (each fixed concept is a concept.put).
// A skill's files are a change: a skill is its SKILL.md and what it loads.
// An episode's mark is one too: it says the episode was handled, with which
// outcome — a person must be able to see that in the feed (journal 016).
var changeActions = []string{
	"concept.put", "concept.edit", "concept.deprecate", "concept.delete",
	"task.create", "task.claim", "task.complete", "task.fail", "task.release",
	"skill.put", "skill.replace_files",
	"bundle.import", "bundle.import_skills", "bundle.delete",
	"episode.consolidate",
}

// AuditHead is the newest id of the audit log — where a baseline cursor
// starts, and where the next page begins when this one is the last.
func (r *Repo) AuditHead(ctx context.Context) (int64, error) {
	var head int64
	if err := r.conn().QueryRow(ctx, `SELECT coalesce(max(id), 0) AS head FROM memory_audit_log`).Scan(&head); err != nil {
		return 0, opErr("audit head", err)
	}
	return head, nil
}

// Changes returns up to limit changes after the cursor since, oldest first,
// of the given bundles only (nil: every bundle), and the head — the newest
// id of the audit log, where the next page starts when this one is the last.
// A row of a write that changed nothing (changed: false) is not a change.
func (r *Repo) Changes(ctx context.Context, since int64, limit int, bundleIDs []string) ([]Change, int64, error) {
	rows, err := r.conn().Query(ctx, `SELECT a.id AS cursor, a.created_at AS at, a.action AS kind, a.actor AS actor,
		coalesce(b.slug, a.detail->>'slug', '') AS bundle,
		CASE WHEN a.action = ANY($5::text[]) THEN '' ELSE a.path END AS path,
		coalesce((a.detail->>'version')::int, 0) AS version
		FROM memory_audit_log a LEFT JOIN memory_bundles b ON b.id = a.bundle_id
		WHERE a.id > $1 AND a.action = ANY($2::text[]) AND a.detail->>'changed' IS DISTINCT FROM 'false'
			AND (cardinality($3::uuid[]) = 0 OR a.bundle_id = ANY($3::uuid[]))
		ORDER BY a.id LIMIT $4`, since, changeActions, toArray(bundleIDs), limit, bundleActions)
	if err != nil {
		return nil, 0, fmt.Errorf("changes: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[Change])
	if err != nil {
		return nil, 0, opErr("changes", err)
	}
	head, err := r.AuditHead(ctx)
	if err != nil {
		return nil, 0, err
	}
	return out, head, nil
}

// QueryLog records one search — the query log is what tells whether the
// agents use the memory. topScore may be nil (no results).
func (r *Repo) QueryLog(ctx context.Context, tokenID, tool, query, bundleID, mode string, latency time.Duration, results int, topScore *float32) error {
	// The question an agent asked is content too: sealed with the rest.
	sealed, err := r.seal(query, queryAAD())
	if err != nil {
		return err
	}
	_, err = r.conn().Exec(ctx, `INSERT INTO memory_query_log (token_id, tool, query, bundle_id, mode, latency_ms, results, top_score)
		VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6, $7, $8)`,
		nullIfEmpty(tokenID), tool, sealed, nullIfEmpty(bundleID), mode, latency.Milliseconds(), results, topScore)
	if err != nil {
		return fmt.Errorf("query log: %w", mapErr(err))
	}
	return nil
}

// QueryLogEntry is one logged search.
type QueryLogEntry struct {
	ID        int64     `db:"id" json:"id"`
	Tool      string    `db:"tool" json:"tool"`
	Query     string    `db:"query" json:"query"`
	Mode      string    `db:"mode" json:"mode"`
	LatencyMs int       `db:"latency_ms" json:"latency_ms"`
	Results   int       `db:"results" json:"results"`
	TopScore  *float32  `db:"top_score" json:"top_score"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// RecentQueries returns the newest logged searches.
func (r *Repo) RecentQueries(ctx context.Context, limit int) ([]QueryLogEntry, error) {
	rows, err := r.conn().Query(ctx, `SELECT id AS id, tool AS tool, query AS query, mode AS mode, latency_ms AS latency_ms,
		results AS results, top_score AS top_score, created_at AS created_at
		FROM memory_query_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("recent queries: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[QueryLogEntry])
	if err != nil {
		return nil, opErr("recent queries", err)
	}
	for i := range out {
		if out[i].Query, err = r.open(out[i].Query, queryAAD()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// QueryStats aggregates the query log: calls, vector/fts split, latency and
// result count averages, per tool. It answers "do the agents use it?".
type QueryStats struct {
	Tool         string     `db:"tool" json:"tool"`
	Calls        int64      `db:"calls" json:"calls"`
	VectorCalls  int64      `db:"vector_calls" json:"vector_calls"`
	AvgLatencyMs float64    `db:"avg_latency_ms" json:"avg_latency_ms"`
	AvgResults   float64    `db:"avg_results" json:"avg_results"`
	LastUsedAt   *time.Time `db:"last_used_at" json:"last_used_at"`
}

// QueryStats returns the per-tool aggregates.
func (r *Repo) QueryStats(ctx context.Context) ([]QueryStats, error) {
	rows, err := r.conn().Query(ctx, `SELECT tool AS tool, count(*) AS calls,
		count(*) FILTER (WHERE mode = 'vector') AS vector_calls,
		coalesce(avg(latency_ms), 0) AS avg_latency_ms,
		coalesce(avg(results), 0) AS avg_results,
		max(created_at) AS last_used_at
		FROM memory_query_log GROUP BY tool ORDER BY tool`)
	if err != nil {
		return nil, fmt.Errorf("query stats: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[QueryStats])
	return out, opErr("query stats", err)
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
