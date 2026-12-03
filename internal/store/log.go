package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Audit records who did what to which concept. tokenID and bundleID may be
// empty; detail may be nil.
func (r *Repo) Audit(ctx context.Context, tokenID, actor, action, bundleID, path string, detail json.RawMessage) error {
	if len(detail) == 0 {
		detail = json.RawMessage(`{}`)
	}
	_, err := r.conn().Exec(ctx, `INSERT INTO memory_audit_log (token_id, actor, action, bundle_id, path, detail)
		VALUES ($1::uuid, $2, $3, $4::uuid, $5, $6)`, nullIfEmpty(tokenID), actor, action, nullIfEmpty(bundleID), path, []byte(detail))
	if err != nil {
		return fmt.Errorf("audit: %w", mapErr(err))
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
