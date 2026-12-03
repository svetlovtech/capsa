package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// Episodes: the consolidation queue and the provenance of a write
// (migration 000007_episodes). memory_remember appends an episode; from
// here an agent consolidates — the queue is listed with each episode's
// backlog vector, a write cites the episodes it was written from, and a
// mark takes the episode out of the queue. Nothing here is a content
// column: the vector is a function of the text stored in the clear like
// every chunk vector, the outcome is an enum word, and the link table
// holds ids. The episode's text is read where it is read, through
// episodeAAD, as everywhere: a value 0.1.0 sealed is opened, a plaintext
// one is read as it is.
//
// The service opens nothing itself: these statements return opened episodes.

// QueueEpisode is an episode of the consolidation queue: a waiting episode
// with its content opened and, once the worker or the first inbox read has
// given it one, its backlog vector (nil until then).
type QueueEpisode struct {
	ID         int64     `db:"id" json:"id"`
	BundleID   string    `db:"bundle_id" json:"-"`
	Content    string    `db:"content" json:"content"`
	Actor      string    `db:"actor" json:"actor"`
	HappenedAt time.Time `db:"happened_at" json:"happened_at"`
	Vector     []float32 `db:"vector" json:"-"`
	// Model is the model that made the vector, "" when there is none.
	Model string `db:"model" json:"-"`
}

// EpisodeRef is an episode near another one in the queue, with the cosine
// between their backlog vectors.
type EpisodeRef struct {
	ID    int64   `db:"id" json:"id"`
	Score float32 `db:"score" json:"score"`
}

const queueColumns = `e.id AS id, e.bundle_id AS bundle_id, e.content AS content, e.actor AS actor,
	e.happened_at AS happened_at, e.embedding::real[] AS vector, coalesce(e.embedding_model, '') AS model`

// openQueue collects a queue statement's rows and opens each episode's text.
func (r *Repo) openQueue(rows pgx.Rows) ([]QueueEpisode, error) {
	collected, err := pgx.CollectRows(rows, pgx.RowToStructByName[QueueEpisode])
	if err != nil {
		return nil, opErr("list episode queue", err)
	}
	for i := range collected {
		if collected[i].Content, err = r.open(collected[i].Content, episodeAAD(collected[i].BundleID)); err != nil {
			return nil, err
		}
	}
	return collected, nil
}

// ListEpisodeQueue lists a bundle's waiting episodes in id order, after the
// cursor: consolidated_at is NULL, with or without a backlog vector. The
// content is opened; the vector is nil for an episode that has none yet.
func (r *Repo) ListEpisodeQueue(ctx context.Context, bundleID string, after int64, limit int) ([]QueueEpisode, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+queueColumns+`
		FROM memory_episodes e
		WHERE e.bundle_id = $1::uuid AND e.consolidated_at IS NULL AND e.id > $2
		ORDER BY e.id LIMIT $3`, bundleID, after, limit)
	if err != nil {
		return nil, opErr("list episode queue", err)
	}
	return r.openQueue(rows)
}

// ListUnembeddedEpisodes lists the waiting episodes that are pending for
// the model — no backlog vector, or one another model made — in id order:
// what EmbedEpisodes embeds, which after a model switch is the whole queue
// again. bundleID "" is every bundle's: the worker's pass.
func (r *Repo) ListUnembeddedEpisodes(ctx context.Context, bundleID, model string, limit int) ([]QueueEpisode, error) {
	rows, err := r.conn().Query(ctx, `SELECT `+queueColumns+`
		FROM memory_episodes e
		WHERE ($1::uuid IS NULL OR e.bundle_id = $1::uuid) AND e.consolidated_at IS NULL
			AND (e.embedding IS NULL OR e.embedding_model IS DISTINCT FROM $3::text)
		ORDER BY e.id LIMIT $2`, nullIfEmpty(bundleID), limit, model)
	if err != nil {
		return nil, opErr("list unembedded episodes", err)
	}
	return r.openQueue(rows)
}

// SetEpisodeEmbeddings stores the backlog vector of each episode, with the
// model that made it. Every vector is checked before anything is written, as
// the chunk embeddings are: pgvector refuses NaN, and one bad vector would
// fail the whole batch and look like a queue that never embeds. An episode
// marked meanwhile keeps no vector: the statement leaves a consolidated row
// alone.
func (r *Repo) SetEpisodeEmbeddings(ctx context.Context, ids []int64, model string, vecs [][]float32) error {
	if len(ids) != len(vecs) {
		return fmt.Errorf("episode embeddings: %d ids for %d vectors", len(ids), len(vecs))
	}
	for i, v := range vecs {
		if !validVector(v) {
			return fmt.Errorf("episode embeddings: episode %d has an unusable vector (length %d, NaN, Inf or all zero)", ids[i], len(v))
		}
	}
	batch := &pgx.Batch{}
	for i, id := range ids {
		batch.Queue(`UPDATE memory_episodes SET embedding = $2::halfvec, embedding_model = $3 WHERE id = $1 AND consolidated_at IS NULL`,
			id, vectorLiteral(vecs[i]), model)
	}
	if err := r.conn().SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("store episode embeddings: %w", mapErr(err))
	}
	return nil
}

// EpisodeNeighbors returns, for each of the ids, its k nearest other waiting
// episodes of the bundle that have a vector, best first, with the cosine
// between their backlog vectors. One statement for the whole page: a lateral
// join runs the k-nearest lookup once per id. Waiting episodes only — a
// consolidated one is no sibling, its vector is gone — and of the same
// model as the episode asked about: two models' vectors are not comparable.
func (r *Repo) EpisodeNeighbors(ctx context.Context, bundleID string, ids []int64, k int) (map[int64][]EpisodeRef, error) {
	out := make(map[int64][]EpisodeRef, len(ids))
	if len(ids) == 0 || k <= 0 {
		return out, nil
	}
	rows, err := r.conn().Query(ctx, `SELECT q.id AS id, n.id AS neighbor_id, (1 - (q.embedding <=> n.embedding))::real AS score
		FROM (SELECT id, embedding, embedding_model FROM memory_episodes
			WHERE bundle_id = $1::uuid AND id = ANY($2::bigint[]) AND embedding IS NOT NULL) q
		CROSS JOIN LATERAL (
			SELECT n.id, n.embedding FROM memory_episodes n
			WHERE n.bundle_id = $1::uuid AND n.consolidated_at IS NULL AND n.embedding IS NOT NULL AND n.id <> q.id
				AND n.embedding_model IS NOT DISTINCT FROM q.embedding_model
			ORDER BY q.embedding <=> n.embedding, n.id
			LIMIT $3
		) n
		ORDER BY q.id, score DESC, neighbor_id`, bundleID, ids, k)
	if err != nil {
		return nil, fmt.Errorf("episode neighbors: %w", mapErr(err))
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ID         int64   `db:"id"`
		NeighborID int64   `db:"neighbor_id"`
		Score      float32 `db:"score"`
	}])
	if err != nil {
		return nil, opErr("episode neighbors", err)
	}
	for _, ref := range refs {
		out[ref.ID] = append(out[ref.ID], EpisodeRef{ID: ref.NeighborID, Score: ref.Score})
	}
	return out, nil
}

// CountEpisodeQueue returns how many episodes of the bundle wait in the
// queue, and when the oldest of them happened (the zero time for none).
// The two numbers are the automation's trigger: a count, or an age.
func (r *Repo) CountEpisodeQueue(ctx context.Context, bundleID string) (n int, oldest time.Time, err error) {
	var since *time.Time
	if err := r.conn().QueryRow(ctx, `SELECT count(*) AS waiting, min(happened_at) AS oldest
		FROM memory_episodes WHERE bundle_id = $1::uuid AND consolidated_at IS NULL`, bundleID).Scan(&n, &since); err != nil {
		return 0, time.Time{}, opErr("count episode queue", err)
	}
	if since != nil {
		oldest = *since
	}
	return n, oldest, nil
}

// CountWaitingEpisodes is how many episodes wait in the queue, over every
// bundle: the installation's figure the console shows beside its pending
// chunks.
func (r *Repo) CountWaitingEpisodes(ctx context.Context) (int, error) {
	var n int
	if err := r.conn().QueryRow(ctx, `SELECT count(*) AS waiting FROM memory_episodes WHERE consolidated_at IS NULL`).Scan(&n); err != nil {
		return 0, opErr("count waiting episodes", err)
	}
	return n, nil
}

// MarkEpisodesConsolidated takes the episodes out of the queue: one
// statement sets consolidated_at, the outcome and a NULL vector, and the
// audit row is written in the same transaction, so a mark no row mentions
// never happened. Every id must be an episode of the bundle, whatever its
// state: the statement's WHERE would skip a foreign id silently, so the
// bundle's ids are counted first in the transaction and a mismatch takes
// everything back with ErrNotFound. Returns the ids that were marked (they
// waited) and those that were consolidated already (the call is idempotent
// — a retried mark is safe), each in id order. The detail holds identifiers
// only: the episodes, the outcome and the paths the service hands in.
func (r *Repo) MarkEpisodesConsolidated(ctx context.Context, bundleID string, ids []int64, outcome string, audit *AuditRow) (marked, already []int64, err error) {
	if len(ids) == 0 {
		return nil, nil, errors.New("mark episodes: no episodes given")
	}
	err = r.withTx(ctx, func(tx pgx.Tx) error {
		// The bundle's row lock first, as every writer to a bundle takes it.
		if _, err := tx.Exec(ctx, `SELECT id FROM memory_bundles WHERE id = $1::uuid FOR UPDATE`, bundleID); err != nil {
			return fmt.Errorf("mark episodes: %w", mapErr(err))
		}
		asked := len(slices.Compact(slices.Sorted(slices.Values(ids))))
		var mine int
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT id) AS mine FROM memory_episodes WHERE bundle_id = $1::uuid AND id = ANY($2::bigint[])`,
			bundleID, ids).Scan(&mine); err != nil {
			return fmt.Errorf("mark episodes: %w", mapErr(err))
		}
		if mine != asked {
			return fmt.Errorf("%w: an episode given is not an episode of this bundle", ErrNotFound)
		}
		rows, err := tx.Query(ctx, `SELECT id FROM memory_episodes
			WHERE bundle_id = $1::uuid AND id = ANY($2::bigint[]) AND consolidated_at IS NOT NULL ORDER BY id`, bundleID, ids)
		if err != nil {
			return fmt.Errorf("mark episodes: %w", mapErr(err))
		}
		if already, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
			return opErr("mark episodes", err)
		}
		rows, err = tx.Query(ctx, `UPDATE memory_episodes SET consolidated_at = now(), outcome = $3, embedding = NULL
			WHERE bundle_id = $1::uuid AND id = ANY($2::bigint[]) AND consolidated_at IS NULL RETURNING id`, bundleID, ids, outcome)
		if err != nil {
			return fmt.Errorf("mark episodes: %w", mapErr(err))
		}
		if marked, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
			return opErr("mark episodes", err)
		}
		slices.Sort(marked)
		if audit == nil {
			return nil
		}
		detail := make(map[string]any, len(audit.Extra)+2)
		maps.Copy(detail, audit.Extra)
		detail["episodes"] = marked
		detail["outcome"] = outcome
		if err := insertAudit(ctx, tx, *audit, bundleID, "", detail); err != nil {
			return fmt.Errorf("mark episodes: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return marked, already, nil
}

// CitedBy returns, for each of the episode ids, the paths of the concepts
// of the same bundle whose x-capsa-derived-from names it, in path order —
// what the inbox shows next to an episode that a write already cited, and
// the console next to an episode. A concept of another bundle is never
// named, whatever its file says: a path is not another bundle's to read.
func (r *Repo) CitedBy(ctx context.Context, bundleID string, ids []int64) (map[int64][]string, error) {
	out := make(map[int64][]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.conn().Query(ctx, `SELECT s.episode_id AS episode_id, c.path AS path
		FROM memory_episode_sources s JOIN memory_concepts c ON c.id = s.concept_id
		WHERE c.bundle_id = $1::uuid AND s.episode_id = ANY($2::bigint[])
		ORDER BY s.episode_id, c.path`, bundleID, ids)
	if err != nil {
		return nil, fmt.Errorf("cited by: %w", mapErr(err))
	}
	links, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		EpisodeID int64  `db:"episode_id"`
		Path      string `db:"path"`
	}])
	if err != nil {
		return nil, opErr("cited by", err)
	}
	for _, l := range links {
		out[l.EpisodeID] = append(out[l.EpisodeID], l.Path)
	}
	return out, nil
}

// EpisodeIDsOfBundle returns which of the ids are episodes of the bundle,
// whatever their state. A write that cites episodes refuses when an id is
// missing here: citing an old, consolidated episode is legitimate
// provenance, citing another bundle's is not.
func (r *Repo) EpisodeIDsOfBundle(ctx context.Context, bundleID string, ids []int64) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.conn().Query(ctx, `SELECT id FROM memory_episodes
		WHERE bundle_id = $1::uuid AND id = ANY($2::bigint[]) ORDER BY id`, bundleID, ids)
	if err != nil {
		return nil, fmt.Errorf("episode ids of bundle: %w", mapErr(err))
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	return out, opErr("episode ids of bundle", err)
}

// ReplaceEpisodeSources makes ids the whole set of episodes the concept was
// written from, in the repository's transaction — the concept write's, so
// the table follows the file in the same commit (a later whole-file put
// that drops x-capsa-derived-from empties it). Only the ids that are
// episodes of the concept's own bundle are linked: a file may carry the ids
// of another installation (a directory exported elsewhere and imported),
// and a link never crosses a bundle.
func (r *Repo) ReplaceEpisodeSources(ctx context.Context, conceptID int64, ids []int64) error {
	return r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM memory_episode_sources WHERE concept_id = $1`, conceptID); err != nil {
			return fmt.Errorf("replace episode sources: %w", mapErr(err))
		}
		if len(ids) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memory_episode_sources (episode_id, concept_id)
			SELECT e.id, c.id FROM memory_concepts c
			CROSS JOIN unnest($2::bigint[]) AS e(id)
			JOIN memory_episodes ep ON ep.id = e.id AND ep.bundle_id = c.bundle_id
			WHERE c.id = $1
			ON CONFLICT DO NOTHING`, conceptID, ids); err != nil {
			return fmt.Errorf("replace episode sources: %w", mapErr(err))
		}
		return nil
	})
}

// EpisodeState is one episode of the log as the console lists it: its
// content opened, when and how it left the queue, and the concepts of the
// bundle that cite it.
type EpisodeState struct {
	ID             int64      `db:"id" json:"id"`
	Content        string     `db:"content" json:"content"`
	Actor          string     `db:"actor" json:"actor"`
	HappenedAt     time.Time  `db:"happened_at" json:"happened_at"`
	ConsolidatedAt *time.Time `db:"consolidated_at" json:"consolidated_at,omitempty"`
	Outcome        string     `db:"outcome" json:"outcome,omitempty"`
	CitedBy        []string   `db:"cited_by" json:"cited_by"`
}

// ListEpisodeStates lists the newest episodes of the bundle, waiting or
// not, with their state and their citations.
func (r *Repo) ListEpisodeStates(ctx context.Context, bundleID string, limit int) ([]EpisodeState, error) {
	rows, err := r.conn().Query(ctx, `SELECT e.id AS id, e.content AS content, e.actor AS actor, e.happened_at AS happened_at,
		e.consolidated_at AS consolidated_at, coalesce(NULLIF(e.outcome, ''), '') AS outcome,
		coalesce((SELECT array_agg(c.path ORDER BY c.path) FROM memory_episode_sources s
			JOIN memory_concepts c ON c.id = s.concept_id WHERE s.episode_id = e.id), '{}') AS cited_by
		FROM memory_episodes e WHERE e.bundle_id = $1::uuid ORDER BY e.id DESC LIMIT $2`, bundleID, limit)
	if err != nil {
		return nil, opErr("list episode states", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByName[EpisodeState])
	if err != nil {
		return nil, opErr("list episode states", err)
	}
	for i := range out {
		if out[i].Content, err = r.open(out[i].Content, episodeAAD(bundleID)); err != nil {
			return nil, err
		}
	}
	return out, nil
}
