package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Tasks: the lease table (memory_task_leases), the atomic claim, the work
// queue and the listings the service builds a task view from. A task is a
// concept of type Task (okf); what makes it a task is its status and its
// dependencies, both of which live in the concept and in the bundle graph.
// This file only adds the lease, which holds no content: a token id, a
// holder name and timestamps.

// The task vocabulary, spelled for the statements below. okf is where it is
// defined; TestTaskVocabulary keeps the two in step.
const (
	taskType      = "Task"
	dependsOnKind = "depends_on"
	// statusOpen is the status of a task that may be claimed. "stable" is
	// the parser's value for an absent status: such a task is open too.
	statusOpen   = "('open', 'stable')"
	statusLive   = "in_progress"
	statusDone   = "done"
	claimableSQL = "('open', 'stable', 'in_progress')"
)

// TaskLease is one row of memory_task_leases: who holds a task and until
// when.
type TaskLease struct {
	ConceptID  int64     `db:"concept_id"`
	TokenID    string    `db:"token_id"`
	Holder     string    `db:"holder"`
	ClaimedAt  time.Time `db:"claimed_at"`
	LeaseUntil time.Time `db:"lease_until"`
	// Live reports whether the lease had not run out when it was read.
	Live bool `db:"live"`
}

// leaseReturning lists a lease from an INSERT or UPDATE ... RETURNING, with
// whether it is live.
const leaseReturning = `concept_id AS concept_id, token_id::text AS token_id, holder AS holder,
	claimed_at AS claimed_at, lease_until AS lease_until, (lease_until > now()) AS live`

// millis is a lease length for the statements below, which measure it from
// the database clock: the same now() that decides whether a lease has run
// out also sets when the new one does.
func millis(d time.Duration) int64 { return d.Milliseconds() }

// ClaimTask gives the lease of the task to the token for lease when nobody
// holds it: no row yet, or a row whose lease has run out. One statement
// decides it. Concurrent callers serialize on the conflict: the first one
// inserts, every other one re-evaluates the WHERE clause against the
// committed row, finds a live lease and updates nothing — exactly one winner.
// The task must be in a status a claim makes sense for; an in_progress task
// with no live lease is one whose holder died or ran out of time. Returns
// claimed=false when another token holds the lease; nothing was written then.
func (r *Repo) ClaimTask(ctx context.Context, conceptID int64, tokenID, holder string, lease time.Duration) (TaskLease, bool, error) {
	rows, err := r.conn().Query(ctx, `INSERT INTO memory_task_leases (concept_id, token_id, holder, lease_until)
		SELECT c.id, $2::uuid, $3, now() + $4 * interval '1 millisecond'
		FROM memory_concepts c
		WHERE c.id = $1 AND c.type = '`+taskType+`' AND c.status IN `+claimableSQL+`
		ON CONFLICT (concept_id) DO UPDATE SET token_id = EXCLUDED.token_id, holder = EXCLUDED.holder,
			claimed_at = now(), lease_until = EXCLUDED.lease_until
		WHERE memory_task_leases.lease_until <= now()
		RETURNING `+leaseReturning, conceptID, tokenID, holder, millis(lease))
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("claim task: %w", mapErr(err))
	}
	l, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[TaskLease])
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskLease{}, false, nil
	}
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("claim task: %w", mapErr(err))
	}
	return l, true, nil
}

// ClaimedTaskRow is a task the queue claimed: its lease, its path and the
// task's version at the claim — what the claim's status write is made
// conditional on.
type ClaimedTaskRow struct {
	TaskLease
	Path string `db:"path"`
	// Version is the task's version when the lease was taken.
	Version int `db:"version"`
}

// ClaimNextReadyTask claims the first ready task of the bundle in path
// order: open, every dependency done, no live lease. prefix limits the
// candidates to a path prefix ("" is the whole bundle). FOR UPDATE SKIP
// LOCKED on the candidate rows is what makes a queue of it: two concurrent
// callers take two different tasks, the second one skips the row the first
// is claiming and moves on to the next one. Returns ok=false when nothing is
// ready for this caller.
func (r *Repo) ClaimNextReadyTask(ctx context.Context, bundleID, prefix, tokenID, holder string, lease time.Duration) (ClaimedTaskRow, bool, error) {
	rows, err := r.conn().Query(ctx, `WITH candidate AS (
			SELECT c.id
			FROM memory_concepts c
			WHERE c.bundle_id = $1::uuid AND c.type = '`+taskType+`' AND c.status IN `+statusOpen+`
				AND c.path LIKE $2
				AND NOT EXISTS (SELECT 1 FROM memory_edges e JOIN memory_concepts d ON d.id = e.dst_id
					WHERE e.src_id = c.id AND e.kind = '`+dependsOnKind+`' AND d.status <> '`+statusDone+`')
				AND NOT EXISTS (SELECT 1 FROM memory_task_leases l WHERE l.concept_id = c.id AND l.lease_until > now())
			ORDER BY c.path
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		), claimed AS (
			INSERT INTO memory_task_leases (concept_id, token_id, holder, lease_until)
			SELECT c.id, $3::uuid, $4, now() + $5 * interval '1 millisecond' FROM candidate c
			ON CONFLICT (concept_id) DO UPDATE SET token_id = EXCLUDED.token_id, holder = EXCLUDED.holder,
				claimed_at = now(), lease_until = EXCLUDED.lease_until
			WHERE memory_task_leases.lease_until <= now()
			RETURNING concept_id, token_id, holder, claimed_at, lease_until
		)
		SELECT x.concept_id AS concept_id, x.token_id::text AS token_id, x.holder AS holder,
			x.claimed_at AS claimed_at, x.lease_until AS lease_until, true AS live, c.path AS path, c.version AS version
		FROM claimed x JOIN memory_concepts c ON c.id = x.concept_id`,
		bundleID, escapeLike(prefix)+"%", tokenID, holder, millis(lease))
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("claim next task: %w", mapErr(err))
	}
	got, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[ClaimedTaskRow])
	if errors.Is(err, pgx.ErrNoRows) {
		return ClaimedTaskRow{}, false, nil
	}
	if err != nil {
		return ClaimedTaskRow{}, false, fmt.Errorf("claim next task: %w", mapErr(err))
	}
	return got, true, nil
}

// RenewTaskLease extends a live lease held by the token to now + lease. A
// lease that ran out is not extended — its holder claims again like anyone
// else, which is what keeps a renewal from racing a fresh claim — and
// another token's lease is never touched. Returns false when nothing was
// renewed.
func (r *Repo) RenewTaskLease(ctx context.Context, conceptID int64, tokenID string, lease time.Duration) (TaskLease, bool, error) {
	rows, err := r.conn().Query(ctx, `UPDATE memory_task_leases SET lease_until = now() + $3 * interval '1 millisecond'
		WHERE concept_id = $1 AND token_id = $2::uuid AND lease_until > now()
		RETURNING `+leaseReturning, conceptID, tokenID, millis(lease))
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("renew task lease: %w", mapErr(err))
	}
	l, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[TaskLease])
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskLease{}, false, nil
	}
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("renew task lease: %w", mapErr(err))
	}
	return l, true, nil
}

// GetTaskLease returns the lease row of the task, false when it has none.
func (r *Repo) GetTaskLease(ctx context.Context, conceptID int64) (TaskLease, bool, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+leaseReturning+` FROM memory_task_leases WHERE concept_id = $1`, conceptID)
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("get task lease: %w", mapErr(err))
	}
	l, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[TaskLease])
	if errors.Is(err, pgx.ErrNoRows) {
		return TaskLease{}, false, nil
	}
	if err != nil {
		return TaskLease{}, false, fmt.Errorf("get task lease: %w", mapErr(err))
	}
	return l, true, nil
}

// ListTaskLeases returns the lease rows of a bundle's tasks.
func (r *Repo) ListTaskLeases(ctx context.Context, bundleID string) ([]TaskLease, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+leaseReturning+` FROM memory_task_leases l
		JOIN memory_concepts c ON c.id = l.concept_id WHERE c.bundle_id = $1::uuid ORDER BY l.concept_id`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list task leases: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[TaskLease])
	return out, opErr("list task leases", err)
}

// HeldTask is a task a live lease sits on, with the file that is stored:
// what an import reads to leave the task alone — its graph is rebuilt from
// the stored file, not from the directory's — and to name it.
type HeldTask struct {
	ID      int64  `db:"id"`
	Path    string `db:"path"`
	Content string `db:"content"`
}

// ListHeldTasks returns the tasks of the bundle a live lease sits on, in
// path order, with their stored file. A lease that ran out is not listed:
// the task is free. This is a read for the caller's next steps; whether a
// write lands is decided in the write's own statement (leaseGuard,
// DeleteConceptsNotIn), where a claim that lands meanwhile is met.
func (r *Repo) ListHeldTasks(ctx context.Context, bundleID string) ([]HeldTask, error) {
	rows, err := r.conn().Query(ctx, `SELECT c.id AS id, c.path AS path, c.content AS content
		FROM memory_concepts c JOIN memory_task_leases l ON l.concept_id = c.id
		WHERE c.bundle_id = $1::uuid AND l.lease_until > now() ORDER BY c.path`, bundleID)
	if err != nil {
		return nil, fmt.Errorf("list held tasks: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[HeldTask])
	if err != nil {
		return nil, opErr("list held tasks", err)
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, conceptAAD(bundleID, out[i].Path)+"content"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ReleaseTaskLease deletes the lease of the task when it is the token's.
// Returns false when the task had no lease of that token: released already,
// or run out and taken by another token.
func (r *Repo) ReleaseTaskLease(ctx context.Context, conceptID int64, tokenID string) (bool, error) {
	ct, err := r.conn().Exec(ctx, `DELETE FROM memory_task_leases WHERE concept_id = $1 AND token_id = $2::uuid`, conceptID, tokenID)
	if err != nil {
		return false, fmt.Errorf("release task lease: %w", mapErr(err))
	}
	return ct.RowsAffected() == 1, nil
}

// StaleTask is an in_progress task whose lease the janitor took away: no
// lease row, or one that ran out. The service writes the status back to
// open through the ordinary write path, which is why this carries what
// identifies the task and nothing of its content.
type StaleTask struct {
	ConceptID int64
	BundleID  string
	Slug      string
	Path      string
	// Holder is the name that lost the lease, "" when there was no row.
	Holder string
}

// ExpireTaskLeases is the janitor's step: up to limit tasks of the
// installation that are in_progress with no live lease — their worker died,
// or its lease ran out — lose their lease row and are returned for the
// status write. A lease that became live again between the two halves of the
// statement (another token claimed the task) is not deleted and its task is
// not returned. SKIP LOCKED keeps two replicas from returning the same task.
// Expired rows on tasks that are not in_progress are deleted and not
// returned: there is no status left to write.
func (r *Repo) ExpireTaskLeases(ctx context.Context, limit int) ([]StaleTask, error) {
	rows, err := r.conn().Query(ctx, `WITH stale AS (
			SELECT c.id, c.bundle_id, l.holder AS holder, (l.concept_id IS NULL) AS no_lease
			FROM memory_concepts c LEFT JOIN memory_task_leases l ON l.concept_id = c.id
			WHERE c.type = '`+taskType+`' AND c.status = '`+statusLive+`'
				AND (l.concept_id IS NULL OR l.lease_until <= now())
			ORDER BY c.id
			LIMIT $1
			FOR UPDATE OF c SKIP LOCKED
		), released AS (
			DELETE FROM memory_task_leases l USING stale s
			WHERE l.concept_id = s.id AND l.lease_until <= now()
			RETURNING l.concept_id, l.holder
		)
		SELECT s.id AS concept_id, s.bundle_id AS bundle_id, b.slug AS slug, c.path AS path,
			coalesce(r.holder, '') AS holder
		FROM stale s
			JOIN memory_concepts c ON c.id = s.id
			JOIN memory_bundles b ON b.id = c.bundle_id
			LEFT JOIN released r ON r.concept_id = s.id
		WHERE r.concept_id IS NOT NULL OR s.no_lease`, limit)
	if err != nil {
		return nil, fmt.Errorf("expire task leases: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[StaleTask])
	if err != nil {
		return nil, fmt.Errorf("expire task leases: %w", mapErr(err))
	}
	// Hygiene: a lease that ran out on a task that is not in_progress (the
	// write of done or open landed, the release of the lease after it did
	// not) is deleted without a status write. A live one is never touched.
	if _, err := r.conn().Exec(ctx, `DELETE FROM memory_task_leases l USING memory_concepts c
		WHERE c.id = l.concept_id AND c.status <> '`+statusLive+`' AND l.lease_until <= now()`); err != nil {
		return nil, fmt.Errorf("expire task leases: %w", mapErr(err))
	}
	return out, nil
}

// TypedQuery selects the concepts of one type for the task and skill
// listings, in path order.
type TypedQuery struct {
	// Prefix is a path prefix ("" is the whole bundle).
	Prefix string
	// Statuses are the raw status values to list; nil lists every status.
	Statuses []string
	// After lists the paths after it: the cursor of a previous page.
	After string
	// Limit caps the page (0 and less: 50).
	Limit int
}

// TypedConcept is a concept of one type as the task and skill listings read
// it: the structural columns, the opened title and description, and the
// opened frontmatter (a skill's name lives there). Not-current concepts are
// included on purpose: a task's status is its lifecycle, not its currency,
// and the default listing (ListConcepts) is where that rule lives.
type TypedConcept struct {
	ID          int64     `db:"id"`
	Path        string    `db:"path"`
	Type        string    `db:"type"`
	Title       string    `db:"title"`
	Description string    `db:"description"`
	Status      string    `db:"status"`
	Version     int       `db:"version"`
	UpdatedAt   time.Time `db:"updated_at"`
	Frontmatter []byte    `db:"frontmatter"`
}

// ListConceptsByType lists the concepts of a bundle with the type, in path
// order, a page at a time.
func (r *Repo) ListConceptsByType(ctx context.Context, bundleID, typ string, q TypedQuery) ([]TypedConcept, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.conn().Query(ctx, `SELECT c.id AS id, c.path AS path, c.type AS type, c.title AS title,
		c.description AS description, c.status AS status, c.version AS version, c.updated_at AS updated_at,
		c.frontmatter AS frontmatter
		FROM memory_concepts c
		WHERE c.bundle_id = $1::uuid AND c.type = $2 AND c.path LIKE $3
			AND (cardinality($4::text[]) = 0 OR c.status = ANY($4::text[])) AND ($5::text IS NULL OR c.path > $5)
		ORDER BY c.path LIMIT $6`, bundleID, typ, escapeLike(q.Prefix)+"%", toArray(q.Statuses), nullIfEmpty(q.After), limit)
	if err != nil {
		return nil, fmt.Errorf("list concepts by type: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[TypedConcept])
	if err != nil {
		return nil, fmt.Errorf("list concepts by type: %w", mapErr(err))
	}
	for i := range out {
		row := conceptAAD(bundleID, out[i].Path)
		if out[i].Title, err = r.open(out[i].Title, row+"title"); err != nil {
			return nil, err
		}
		if out[i].Description, err = r.open(out[i].Description, row+"description"); err != nil {
			return nil, err
		}
		if out[i].Frontmatter, err = r.box.OpenJSON(out[i].Frontmatter, row+"frontmatter"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DependencyEdge is one depends_on edge with the status of its target: what
// tells a blocked task from a ready one.
type DependencyEdge struct {
	SrcPath   string `db:"src_path"`
	DstPath   string `db:"dst_path"`
	DstStatus string `db:"dst_status"`
}

// ListDependsOn returns the depends_on edges that leave the concepts, with
// the path and the status of each dependency.
func (r *Repo) ListDependsOn(ctx context.Context, bundleID string, conceptIDs []int64) ([]DependencyEdge, error) {
	if len(conceptIDs) == 0 {
		return nil, nil
	}
	rows, err := r.conn().Query(ctx, `SELECT s.path AS src_path, d.path AS dst_path, d.status AS dst_status
		FROM memory_edges e
			JOIN memory_concepts s ON s.id = e.src_id
			JOIN memory_concepts d ON d.id = e.dst_id
		WHERE e.bundle_id = $1::uuid AND e.kind = '`+dependsOnKind+`' AND e.src_id = ANY($2::bigint[])
		ORDER BY s.path, d.path`, bundleID, conceptIDs)
	if err != nil {
		return nil, fmt.Errorf("list dependencies: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[DependencyEdge])
	return out, opErr("list dependencies", err)
}
