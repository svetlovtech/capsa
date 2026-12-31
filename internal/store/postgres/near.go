package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/svetlovtech/capsa/internal/store"
)

// The near edges: for each concept, the three concepts of its bundle nearest to it by the meaning of their chunks.
// No provider and no model makes them. The mean of a concept's chunk vectors keys one search per concept: read by
// one statement, and given to the next as its parameter — the search, the ranking and the write are that one
// statement. A page of made concepts is followed by one read of their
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
// concept whose every chunk carries a vector of model gets its edges, two statements each — the key read, then the
// ranking and the three written — and a concept whose chunks are not ready stays waiting for a later pass. The source is marked made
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

// nearMake is one waiting concept's edges, made in two statements. ok is false when nothing was made: the concept's
// chunks are not all the model's, so it stays waiting, or it was rewritten since the page read it. The targets
// come back with the versions the second statement saw, for the read that follows the page.
//
// The first statement reads the key — the mean of the concept's chunk vectors — and the second searches with it,
// ranks and writes. The key is a parameter of the second and never a value joined into it: the index is asked for
// an order to a constant alone, and a key read in the same statement sorts the bundle's chunks whole, whatever
// their number. The two see the concept at one version: the second writes only under the version the page read
// and while the concept still waits, so a key read before a rewrite writes nothing.
func (s *Store) nearMake(ctx context.Context, c nearWaiting, model string) (targets []nearTarget, ok bool, err error) {
	key, own, ok, err := s.nearKey(ctx, c, model)
	if err != nil || !ok {
		return nil, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, mapErr(err)
	}
	defer func() { _ = tx.Rollback() }()
	// The three settings of the vector search's transaction. The scan asks the index for more than its first
	// candidates — a concept's own chunks come first and can be many — until the limit is answered, in the exact
	// order of the distance, and it ends where the vector search's ends.
	if err := setVectorSettings(ctx, tx); err != nil {
		return nil, false, err
	}
	statement := s.nearStatement(c, model, key, own)
	rows, err := tx.QueryContext(ctx, statement.sql, statement.args...)
	if err != nil {
		return nil, false, mapErr(err)
	}
	targets, read, err := nearTargetsOf(rows, c.id)
	if err != nil {
		return nil, false, err
	}
	// A made concept answers one row at least, with no target when it got no edge; one left waiting or rewritten
	// answers none, and nothing was written.
	if read == 0 {
		return nil, false, mapErr(tx.Rollback())
	}
	return targets, true, mapErr(tx.Commit())
}

// nearKey reads a waiting concept's key in a statement of its own: the mean of its chunk vectors as the server
// prints it, and how many chunks the concept has — the bound of its own chunks in the search. ready is false
// when a chunk carries no vector of the model, and ok is false when the concept no longer stands at the version the
// page read or no longer waits: either way it is left to a later pass. A concept with no chunk is ready and has
// no key: it is made with no edge.
func (s *Store) nearKey(ctx context.Context, c nearWaiting, model string) (key sql.Null[string], own int, ok bool, err error) {
	var ready bool
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(bool_and(k.embedding IS NOT NULL AND k.embedding_model = $3), true),
		avg(k.embedding)::text, count(k.ord)
		FROM concepts c LEFT JOIN chunks k ON k.concept_id = c.id
		WHERE c.id = $1 AND c.version = $2 AND c.near_queued IS NOT NULL GROUP BY c.id`, c.id, c.version, model).
		Scan(&ready, &key, &own)
	if errors.Is(err, sql.ErrNoRows) {
		return key, 0, false, nil
	}
	if err != nil {
		return key, 0, false, mapErr(err)
	}
	if !ready {
		return key, 0, false, nil
	}
	return key, own, true, nil
}

// nearTargetsOf decodes what the pass's statement answers: an edge's target with the version its concept had, and
// how many rows were read.
func nearTargetsOf(rows *sql.Rows, src int64) (targets []nearTarget, read int, err error) {
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		read++
		var dst, version sql.Null[int64]
		if err := rows.Scan(&dst, &version); err != nil {
			return nil, read, mapErr(err)
		}
		if dst.Valid {
			targets = append(targets, nearTarget{src: src, dst: dst.V, version: version.V})
		}
	}
	return targets, read, mapErr(rows.Err())
}

// nearStatement is the pass's second statement for one concept: its text and its parameters. key is the vector the
// first statement read, as the server printed it — nil when the concept has none — and own its chunk count.
//
// The key is asked whether it is the zero vector by the sum of its squares, in double precision: in float4 the
// square of a tiny component underflows and that of a large one overflows, and the server refuses the statement
// (SQLSTATE 22003). Every component a stored vector can hold squares in double precision. The key is then made
// a unit vector in double precision before the distance is taken, by pgvector's l2_normalize: the sum of the
// squares and the division are its own, in double precision. The cosine distance over vector accumulates the
// squared norms in float4: the norm of a key with a large component overflows there, and every neighbour got the
// score 0 (measured 2026-12-16 on pgvector 0.8.7, where l2_normalize makes [1, 1e30, 0] into [1e-30, 1, 0]).
func (s *Store) nearStatement(c nearWaiting, model string, key sql.Null[string], own int) *stmt {
	current, neverCurrent := s.currentLists()
	q := &stmt{args: []any{c.id, c.version, model, current, neverCurrent}}
	k := q.param(keyOrNull(key))
	// dist is taken from the unit key of the CTE `unit` — m.key — never from the key as it was read. Above 2,000
	// dimensions, or over half precision at any width, the column is cast to the index's type and width, a unit
	// vector first (vectorCast), and the key — a
	// unit vector already — is cast with it: the halfvec operator is defined on two halfvec alone.
	dist, wide, keyed, vector := `k.embedding <=> m.key`, ``, ``, k+`::vector`
	if s.dim > 0 {
		dist = vectorCast("k.embedding", s.dim, s.kind()) + ` <=> m.key`
		if s.kind() == vectorHalf {
			dist += "::halfvec(" + strconv.Itoa(s.dim) + ")"
		}
		wide = fmt.Sprintf(` AND vector_dims(k.embedding) = %d`, s.dim)
		keyed = fmt.Sprintf(` AND vector_dims(%s::vector) = %d`, k, s.dim)
	}
	q.sql = `WITH src AS (
	SELECT c.id, c.bundle_id FROM concepts c WHERE c.id = $1 AND c.version = $2 AND c.near_queued IS NOT NULL
),
ready AS (
	SELECT COALESCE(bool_and(k.embedding IS NOT NULL AND k.embedding_model = $3), true) AS ok
	FROM chunks k JOIN src ON k.concept_id = src.id
),
keyed AS (
	SELECT ` + vector + ` IS NOT NULL` + keyed + ` AS stands,
		(SELECT sum(x::double precision * x::double precision) FROM unnest(` + k + `::vector::real[]) AS x) AS square
),
unit AS (
	SELECT l2_normalize(` + k + `::vector) AS key
	FROM keyed m
	WHERE m.stands AND m.square > 0
),
hits AS (
	SELECT t.id, 1 - (` + dist + `) AS score
	FROM unit m CROSS JOIN src s
	JOIN concepts t ON t.bundle_id = s.bundle_id
	JOIN chunks k ON k.concept_id = t.id
	WHERE t.status = ANY($4::text[]) AND t.type <> ALL($5::text[]) AND k.embedding IS NOT NULL AND k.embedding_model = $3` + wide + `
	ORDER BY ` + dist + `
	LIMIT ` + strconv.Itoa(own+nearAsk) + `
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
	return q
}

// keyOrNull is the key as a parameter: a vector printed by the server, or SQL NULL when the concept has none.
func keyOrNull(key sql.Null[string]) any {
	if !key.Valid {
		return nil
	}
	return key.V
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
		LEFT JOIN concepts t ON t.id = e.dst_id AND t.status = ANY($3::text[]) AND t.type <> ALL($4::text[]) AND t.deleted_at IS NULL
		WHERE c.id = $1 AND c.deleted_at IS NULL
		ORDER BY e.score DESC, t.path`
	current, neverCurrent := s.currentLists()
	args := []any{conceptID, model, current, neverCurrent}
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

// nearPairsSQL is the one statement of a page of a base's duplicates: the base's near edges the identity made,
// joined to both ends — neither in the trash, both asked the store's lists, as NearOf asks them —, folded by the
// pair of their ids into one row a pair with the better of the two weights and whether the edge stands each way;
// the figures in the same read, over every pair whatever the page; and the page's rows under the bound after the
// cursor, one more than the limit to learn whether a page follows. The order is the weight descending, then the two
// paths. It selects no data: no title and no line of a body is read. The score is answered twice — as the real the
// row holds and as the server prints it, for the cursor. The page joins the figures' one row on true: they stand on
// every row the statement answers, and on one row alone where the page is empty. Each path is answered with its own
// version and status — the two are chosen by the path's order, never by the edge's ids, which order otherwise: a
// pair's ids are the lower first, and the path that orders first may be the higher id's. The parameters: the base,
// the identity, the two lists, whether a cursor stands (without one the page starts at the head), and then its
// score, its two paths, and the limit.
const nearPairsSQL = `WITH edges AS (
	SELECT LEAST(e.src_id, e.dst_id) AS lo, GREATEST(e.src_id, e.dst_id) AS hi, e.score
	FROM near_edges e
	JOIN concepts s ON s.id = e.src_id
	JOIN concepts t ON t.id = e.dst_id
	WHERE s.bundle_id = $1 AND e.embedding_model = $2 AND s.deleted_at IS NULL AND t.deleted_at IS NULL
		AND s.status = ANY($3::text[]) AND s.type <> ALL($4::text[])
		AND t.status = ANY($3::text[]) AND t.type <> ALL($4::text[])
), pairs AS (
	SELECT lo, hi, MAX(score) AS score, COUNT(*) = 2 AS mutual FROM edges GROUP BY lo, hi
), ranked AS (
	SELECT p.score, p.mutual, LEAST(a.path, b.path) AS a, GREATEST(a.path, b.path) AS b,
		CASE WHEN a.path <= b.path THEN a.version ELSE b.version END AS a_version,
		CASE WHEN a.path <= b.path THEN a.status ELSE b.status END AS a_status,
		CASE WHEN a.path <= b.path THEN b.version ELSE a.version END AS b_version,
		CASE WHEN a.path <= b.path THEN b.status ELSE a.status END AS b_status
	FROM pairs p JOIN concepts a ON a.id = p.lo JOIN concepts b ON b.id = p.hi
), page AS (
	SELECT * FROM ranked
	WHERE NOT $5::boolean OR score < $6::text::real OR (score = $6::text::real AND (a > $7 OR (a = $7 AND b > $8)))
	ORDER BY score DESC, a, b LIMIT $9
)
SELECT f.total, f.mutual, p.a, p.b, p.score, p.score::text, p.mutual, p.a_version, p.a_status, p.b_version, p.b_status
FROM (SELECT COUNT(*)::bigint AS total, (COUNT(*) FILTER (WHERE mutual))::bigint AS mutual FROM pairs) f
LEFT JOIN page p ON true
ORDER BY p.score DESC, p.a, p.b`

// NearPairs answers one page of a base's duplicates in one read: the pairs of near documents, the heaviest first,
// with how many pairs stand and how many both ways. The two directions of an edge are folded into one row; a
// concept in the trash is at neither end; an end is a current concept by the store's lists. A cursor of the page's
// own is followed — its score as the server printed it — and one row more than the limit says where the next page
// starts. Nothing is written: no audit row and no query log. The answer's rows are never nil.
func (s *Store) NearPairs(ctx context.Context, q store.NearPairsQuery) (*store.NearPairsPage, error) {
	const op = "near pairs"
	limit := q.Limit
	if limit <= 0 || limit > store.NearPairsLimit {
		limit = store.NearPairsLimit
	}
	current, neverCurrent := s.currentLists()
	after, score, a, b := false, "", "", ""
	if q.After != nil {
		after, score, a, b = true, q.After.Score, q.After.A, q.After.B
	}
	rows, err := s.db.QueryContext(ctx, nearPairsSQL, q.BundleID, q.Model, current, neverCurrent, after, score, a, b, limit+1)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := &store.NearPairsPage{Pairs: []store.NearPair{}}
	for rows.Next() {
		var p struct {
			a, b, scoreText, aStatus, bStatus sql.Null[string]
			score                             sql.Null[float64]
			mutual                            sql.Null[bool]
			aVersion, bVersion                sql.Null[int64]
		}
		if err = rows.Scan(&out.Total, &out.Mutual, &p.a, &p.b, &p.score, &p.scoreText, &p.mutual, &p.aVersion, &p.aStatus, &p.bVersion, &p.bStatus); err != nil {
			return nil, fmt.Errorf("%s: %w", op, mapErr(err))
		}
		if !p.a.Valid {
			continue // the page is empty: the figures' row alone
		}
		out.Pairs = append(out.Pairs, store.NearPair{A: p.a.V, B: p.b.V, Score: float32(p.score.V), Both: p.mutual.V,
			VersionA: int(p.aVersion.V), StatusA: p.aStatus.V, VersionB: int(p.bVersion.V), StatusB: p.bStatus.V, ScoreText: p.scoreText.V})
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if len(out.Pairs) > limit {
		// One row more than the limit stood: another page follows, from the last row kept.
		last := out.Pairs[limit-1]
		out.Next = &store.NearPairsCursor{Score: last.ScoreText, A: last.A, B: last.B}
		out.Pairs = out.Pairs[:limit]
	}
	return out, nil
}
