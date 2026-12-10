package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The near edges: for each concept, the three concepts of its bundle nearest to it by the meaning of their chunks.
// No provider and no model makes them. The mean of a concept's chunk vectors keys one search per concept, and the
// search, the ranking and the write are one statement. A page of made concepts is followed by one read of their
// targets: a source whose target was rewritten meanwhile waits again, and the next pass makes its edges from what
// stands. Nothing here writes an audit row: an edge is not knowledge.

const (
	// nearKeep is how many near edges a concept keeps.
	nearKeep = 3
	// nearAsk is how many other chunks one search answers at least. A concept's own chunks come first, so the
	// bound is its own chunk count plus this.
	nearAsk = 13
	// nearSettlePage is how many made concepts share one read of their targets.
	nearSettlePage = 16
)

// nearWaiting is one concept of the page the pass reads: its id, the version the page saw and its key, the cursor.
type nearWaiting struct {
	id, version int64
	key         string
}

// nearTarget is one edge a statement made, with the version its target had in the answer.
type nearTarget struct {
	src, dst, version int64
}

// NearPass makes the near edges of the concepts that wait for them: at most limit concepts after the key after. A
// concept whose every chunk carries a vector of model gets its edges, one statement each — the mean, the ranking,
// the three — and a concept whose chunks are not ready stays waiting for a later pass. The source is marked made
// only under the version the page read and while it still waits, and its edges are written only under that mark. A
// target that is not a current concept, or is a Task, gets no edge.
//
// It answers how many concepts were made and the key the next pass starts after: "" when the page was short. After
// each page of made concepts their targets are read once (nearSettle): a source whose target moved waits again.
func (s *Store) NearPass(ctx context.Context, model, after string, limit int) (made int, next string, err error) {
	if model == "" {
		return 0, after, errors.New("near pass needs the identity of the model: without it an edge would name no vector")
	}
	if limit <= 0 || limit > store.NearPage {
		limit = store.NearPage
	}
	const op = "near pass"
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.version, c.key FROM concepts c
		WHERE c.near_queued IS NOT NULL AND c.key > $1 ORDER BY c.key LIMIT $2`, after, limit)
	if err != nil {
		return 0, after, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	page, err := nearPageOf(rows)
	if err != nil {
		return 0, after, fmt.Errorf("%s: %w", op, err)
	}
	next = ""
	if len(page) == limit {
		next = page[len(page)-1].key
	}
	var (
		settle  []nearTarget
		inBatch int
	)
	for _, c := range page {
		var (
			targets []nearTarget
			ok      bool
		)
		targets, ok, err = s.nearMake(ctx, c, model)
		if err != nil {
			// What the page made before it stands: its targets are read once before the error is answered.
			return made, next, errors.Join(fmt.Errorf("%s: %w", op, err), s.nearSettle(ctx, settle))
		}
		if !ok {
			continue
		}
		made++
		settle = append(settle, targets...)
		inBatch++
		if inBatch == nearSettlePage {
			if err := s.nearSettle(ctx, settle); err != nil {
				return made, next, fmt.Errorf("%s: %w", op, err)
			}
			settle, inBatch = nil, 0
		}
	}
	if err := s.nearSettle(ctx, settle); err != nil {
		return made, next, fmt.Errorf("%s: %w", op, err)
	}
	return made, next, nil
}

// nearPageOf decodes the page of the waiting: each by its id, its version and its key.
func nearPageOf(rows *sql.Rows) ([]nearWaiting, error) {
	defer func() { _ = rows.Close() }()
	var page []nearWaiting
	for rows.Next() {
		var c nearWaiting
		if err := rows.Scan(&c.id, &c.version, &c.key); err != nil {
			return nil, mapErr(err)
		}
		page = append(page, c)
	}
	return page, mapErr(rows.Err())
}

// nearMake is one waiting concept's edges, made by one statement. ok is false when nothing was made: the concept's
// chunks are not all the model's, so it stays waiting, or it was rewritten since the page read it. The targets
// come back with the versions the statement saw, for the read that follows the page.
func (s *Store) nearMake(ctx context.Context, c nearWaiting, model string) (targets []nearTarget, ok bool, err error) {
	rows, err := s.db.QueryContext(ctx, s.nearPassSQL(), c.id, c.version, model, []string{okf.StatusDraft, okf.StatusStable}, okf.TaskType)
	if err != nil {
		return nil, false, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	read := 0
	for rows.Next() {
		read++
		var dst, version sql.Null[int64]
		if err := rows.Scan(&dst, &version); err != nil {
			return nil, false, mapErr(err)
		}
		if dst.Valid {
			targets = append(targets, nearTarget{src: c.id, dst: dst.V, version: version.V})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, false, mapErr(err)
	}
	// A made concept answers one row at least, with no target when it got no edge; one left waiting answers none.
	return targets, read > 0, nil
}

// nearPassSQL is one concept's statement. src is the concept under its guard: the version the page read, and still
// waiting. ready says whether every chunk carries the model's vector — a concept with no chunk is ready. The mean
// of the vectors keys the search (keyed); a mean that is nothing, or of vectors that cancel, is no key, and the
// concept is made with no edge. The search answers the chunks of the bundle's current concepts nearest to the
// key, at most the concept's own chunk count plus nearAsk; each concept once by its nearest chunk (best), and the
// best nearKeep beside itself (top), the higher score first and among equals the lower id.
//
// done marks the concept made — the identity set, the waiting gone — under the same guard, judged again at the
// write. The edges are written only under that mark, in one snapshot: the ones top does not keep go, the rest
// stand with their scores. A target that is not current, or is a Task, is not in the search, so it gets no edge.
// The statement answers a row per edge made with the version its target had in the search; a made concept with no
// edge answers one row with no target, and a concept left waiting or rewritten answers none.
//
// The search measures at the configured width (nearDistance), as the vector search does, and leaves out every vector
// of another width before the cast: so it can walk the index of the vector search where that stands.
func (s *Store) nearPassSQL() string {
	dist, wide, keyed := `k.embedding <=> m.v`, ``, ``
	if s.dim > 0 {
		dist = fmt.Sprintf(`k.embedding::vector(%d) <=> m.v::vector(%d)`, s.dim, s.dim)
		wide = fmt.Sprintf(` AND vector_dims(k.embedding) = %d`, s.dim)
		keyed = fmt.Sprintf(` AND vector_dims(m.v) = %d`, s.dim)
	}
	return `WITH src AS (
	SELECT c.id, c.bundle_id FROM concepts c WHERE c.id = $1 AND c.version = $2 AND c.near_queued IS NOT NULL
),
ready AS (
	SELECT COALESCE(bool_and(k.embedding IS NOT NULL AND k.embedding_model = $3), true) AS ok
	FROM chunks k JOIN src ON k.concept_id = src.id
),
mean AS (
	SELECT avg(k.embedding) AS v FROM chunks k JOIN src ON k.concept_id = src.id CROSS JOIN ready WHERE ready.ok
),
keyed AS (
	SELECT m.v, m.v IS NOT NULL` + keyed + ` AND (SELECT sum(x * x) > 0 FROM unnest(m.v::real[]) AS x) AS yes FROM mean m
),
hits AS (
	SELECT t.id, 1 - (` + dist + `) AS score
	FROM keyed m CROSS JOIN src s
	JOIN concepts t ON t.bundle_id = s.bundle_id
	JOIN chunks k ON k.concept_id = t.id
	WHERE m.yes AND t.status = ANY($4::text[]) AND t.type <> $5 AND k.embedding IS NOT NULL AND k.embedding_model = $3` + wide + `
	ORDER BY ` + dist + `
	LIMIT (SELECT count(*) FROM chunks k JOIN src ON k.concept_id = src.id) + ` + strconv.Itoa(nearAsk) + `
),
best AS (
	SELECT DISTINCT ON (id) id, score FROM hits ORDER BY id, score DESC
),
top AS (
	SELECT id, score FROM best WHERE id <> (SELECT id FROM src) ORDER BY score DESC, id LIMIT ` + strconv.Itoa(nearKeep) + `
),
done AS (
	UPDATE concepts c SET near_model = $3, near_queued = NULL
	WHERE c.id = $1 AND c.version = $2 AND c.near_queued IS NOT NULL AND (SELECT ok FROM ready)
	RETURNING c.id
),
cleared AS (
	DELETE FROM near_edges e WHERE e.src_id = $1 AND EXISTS (SELECT 1 FROM done) AND e.dst_id <> ALL (SELECT id FROM top)
),
ins AS (
	INSERT INTO near_edges (src_id, dst_id, score, embedding_model)
	SELECT $1::bigint, top.id, top.score, $3::text FROM top WHERE EXISTS (SELECT 1 FROM done)
	ON CONFLICT (src_id, dst_id) DO UPDATE SET score = EXCLUDED.score, embedding_model = EXCLUDED.embedding_model
	RETURNING dst_id
)
SELECT ins.dst_id, t.version FROM done d
LEFT JOIN ins ON true
LEFT JOIN concepts t ON t.id = ins.dst_id`
}

// nearSettle is the read after a page's statements. A target rewritten between a source's search and the commit
// of its edge gets that edge with the score the search saw, and its own write — which makes the concepts pointing
// to it wait again — did not see the edge. One read asks the page's targets for their versions: a source whose
// target moved or is gone waits again, and the next pass makes its edges from what stands.
func (s *Store) nearSettle(ctx context.Context, page []nearTarget) error {
	if len(page) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(page))
	for _, e := range page {
		ids = append(ids, e.dst)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.version FROM concepts c WHERE c.id = ANY($1::bigint[])`, ids)
	if err != nil {
		return mapErr(err)
	}
	now, err := nearVersionsOf(rows)
	if err != nil {
		return err
	}
	var moved []int64
	for _, e := range page {
		if now[e.dst] != e.version {
			moved = append(moved, e.src)
		}
	}
	if len(moved) == 0 {
		return nil
	}
	// The same source may be named twice: an UPDATE of one row twice writes once.
	if _, err := s.db.ExecContext(ctx, `UPDATE concepts SET near_queued = key WHERE id = ANY($1::bigint[])`, moved); err != nil {
		return mapErr(err)
	}
	return nil
}

// nearVersionsOf decodes what the concepts stand at: the id by its version. A concept that is gone is not here.
func nearVersionsOf(rows *sql.Rows) (map[int64]int64, error) {
	defer func() { _ = rows.Close() }()
	now := make(map[int64]int64)
	for rows.Next() {
		var id, version int64
		if err := rows.Scan(&id, &version); err != nil {
			return nil, mapErr(err)
		}
		now[id] = version
	}
	return now, mapErr(rows.Err())
}

// NearOf reads the near edges of one concept that the identity model made, the nearest first and at most limit,
// and only to targets that are still current concepts. pending is true while the concept waits for the pass or its
// edges stand from another identity: what it answers is then not made yet. One statement: the concept, its edges
// and their targets in one snapshot. A concept that is not there answers ErrNotFound.
func (s *Store) NearOf(ctx context.Context, conceptID int64, model string, limit int) (edges []store.NearEdge, pending bool, err error) {
	const op = "near of"
	q := `SELECT c.near_queued IS NOT NULL OR c.near_model IS DISTINCT FROM $2, t.path, t.data->>'title', e.score
		FROM concepts c
		LEFT JOIN near_edges e ON e.src_id = c.id AND e.embedding_model = $2
		LEFT JOIN concepts t ON t.id = e.dst_id AND t.status = ANY($3::text[]) AND t.type <> $4
		WHERE c.id = $1
		ORDER BY e.score DESC, t.path`
	args := []any{conceptID, model, []string{okf.StatusDraft, okf.StatusStable}, okf.TaskType}
	if limit > 0 {
		q += ` LIMIT $5`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	edges = []store.NearEdge{}
	read := 0
	for rows.Next() {
		read++
		var (
			isPending bool
			path      sql.Null[string]
			title     sql.Null[string]
			score     sql.Null[float64]
		)
		if err := rows.Scan(&isPending, &path, &title, &score); err != nil {
			return nil, pending, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		pending = isPending
		// An edge to a target that is no current concept any more is not answered.
		if path.Valid {
			edges = append(edges, store.NearEdge{Path: path.V, Title: title.V, Score: float32(score.V)})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, pending, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if read == 0 {
		return nil, false, store.ErrNotFound
	}
	return edges, pending, nil
}

// CountNearWaiting returns how many concepts wait for the near pass: a status read, and nothing is written.
func (s *Store) CountNearWaiting(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM concepts WHERE near_queued IS NOT NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count near waiting: %w", mapErr(err))
	}
	return n, nil
}
