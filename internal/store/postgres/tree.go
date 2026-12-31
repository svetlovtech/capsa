package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/internal/store"
)

// treeSQL is the one statement of a bundle's tree. Its inner select reads the bundle's documents under the key
// prefix — the listing's own bound, in byte order — each with its bytes. The lateral join gives a document one row
// for every folder it stands under: the prefix asked (0) and each level under it down to the depth asked. The middle
// select counts them by folder — the prefix asked is its own row, "/" when it is the bundle's root, and a folder
// under it is the prefix asked, the parts of the path down to its level and a slash; the outer one keeps the rows
// after the cursor, in an order of its own — the prefix asked's row first, whatever the byte order says of its
// name beside its folders' ("-" sorts before "/", and `-inbox/` is still under the root), then the others in path
// order — and cuts them by the limit. The parameters, in order: the two ends of the key range, the statuses, the
// path prefix asked (a slash at its end, or empty), its length in the key (the slug and its slash included), the
// depth, the cursor, the limit, whether the cursor is the row of the prefix asked, and the types whose concepts
// are never current knowledge — the store's list, a parameter. The cursor stands on the
// page before: empty, every row stands after it; the row of the prefix asked, every other row does. The order and
// the cursor stand under the "C" collation: the byte order of the listings, whatever the database's.
const treeSQL = `SELECT t.prefix, t.depth, t.documents, t.bytes FROM (
	SELECT CASE WHEN g.k = 0 THEN CASE WHEN $4 = '' THEN '/' ELSE $4 END
		ELSE $4::text || array_to_string(d.parts[1:g.k], '/') || '/' END AS prefix, g.k AS depth,
		COUNT(*)::bigint AS documents, SUM(d.nbytes)::bigint AS bytes
	FROM (
		SELECT string_to_array(substr(c.key, $5 + 1), '/') AS parts,
			COALESCE(a.size, octet_length(COALESCE(c.data->>'content', ''))::bigint) AS nbytes
		FROM concepts c
		LEFT JOIN assets a ON a.concept_id = c.id
		WHERE c.deleted_at IS NULL AND c.status = ANY($3::text[]) AND c.type <> ALL($10::text[])
			AND c.key >= $1 AND c.key < $2
	) d
	CROSS JOIN LATERAL generate_series(0, least($6, cardinality(d.parts) - 1)) AS g(k)
	GROUP BY 1, 2
) t
WHERE (t.depth = 0 AND $7::text = '') OR (t.depth > 0 AND ($9::boolean OR t.prefix > $7 COLLATE "C"))
ORDER BY (t.depth = 0) DESC, t.prefix COLLATE "C"
LIMIT $8`

// BundleTree is one read of a bundle's tree: for the folder prefix of q — and the levels under it, up to q.Depth —
// every path prefix a document stands under, with the count of those documents and the sum of their bytes; the rows
// in path order, the row of the prefix asked first — the first page of them. A document is what the default listing
// shows: a live concept of a current
// status, and never of a type whose concepts are not current knowledge — a concept in the trash and a deprecated
// one are counted nowhere. A document's bytes
// are its content's, as the database holds it; an asset's are its row's size, the file's own, in place of its
// text's. One statement, over the range of the bundle's keys alone: no row of another bundle is read, and a bundle
// that is not there answers no row. A depth under one is one and one over TreeMaxDepth is TreeMaxDepth; a limit
// under one or over TreeLimit is TreeLimit.
func (s *Store) BundleTree(ctx context.Context, slug string, q store.TreeQuery) (*store.Tree, error) {
	depth := min(max(q.Depth, 1), store.TreeMaxDepth)
	limit := store.TreeLimit
	if q.Limit > 0 {
		limit = min(q.Limit, store.TreeLimit)
	}
	prefix := strings.Trim(q.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	lo := slug + "/" + prefix
	// The cursor is a path prefix as this read answers it: a slash at its end, or empty. Anything else is the first page.
	after := ""
	if strings.HasSuffix(q.After, "/") {
		after = q.After
	}
	// The row of the prefix asked stands before every other, whatever its name's place in the byte order; a cursor
	// that names it is the one after which the folders sorting before it come too.
	root := prefix
	if root == "" {
		root = "/"
	}
	current, neverCurrent := s.currentLists()
	rs, err := s.db.QueryContext(ctx, treeSQL, lo, keyAfterPrefix(lo), current, prefix, utf8.RuneCountInString(lo), depth, after, limit+1, after == root, neverCurrent)
	if err != nil {
		return nil, fmt.Errorf("bundle tree: %w", mapErr(err))
	}
	defer func() { _ = rs.Close() }()
	out := &store.Tree{Rows: []store.TreeRow{}}
	for rs.Next() {
		var r store.TreeRow
		if err := rs.Scan(&r.Prefix, &r.Depth, &r.Documents, &r.Bytes); err != nil {
			return nil, fmt.Errorf("bundle tree: %w", mapErr(err))
		}
		out.Rows = append(out.Rows, r)
	}
	if err := rs.Err(); err != nil {
		return nil, fmt.Errorf("bundle tree: %w", mapErr(err))
	}
	if len(out.Rows) > limit {
		out.Rows = out.Rows[:limit]
		out.Truncated = true
		out.NextAfter = out.Rows[limit-1].Prefix
	}
	return out, nil
}

// mapSQL is the one statement of a bundle's map, the tree's inner selects over the bundle's root alone: a
// document one row for the root (0) and each folder it stands under down to the depth asked, counted by
// folder with its type beside it — the types met, each once and in byte order, as a JSON array, the one
// writing a name keeps whole whatever it carries, a comma among them — and the day of the newest write
// among them, in UTC. The rows come by depth, then in path order under the "C" collation, cut by the limit. The parameters, in order: the statuses, the two ends of the key range, the length of the
// lower end in the key (the slug and its slash included), the types whose concepts are never current
// knowledge — the store's list, a parameter — the depth and the limit.
const mapSQL = `SELECT t.prefix, t.depth, t.concepts, t.types, t.last_write FROM (
	SELECT CASE WHEN g.k = 0 THEN '/' ELSE array_to_string(d.parts[1:g.k], '/') || '/' END AS prefix, g.k AS depth,
		COUNT(*)::bigint AS concepts,
		array_to_json(array_agg(DISTINCT d.typ ORDER BY d.typ))::text AS types,
		to_char(max(d.updated) AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS last_write
	FROM (
		SELECT string_to_array(substr(c.key, $3 + 1), '/') AS parts, c.type AS typ, c.updated_at AS updated
		FROM concepts c
		WHERE c.deleted_at IS NULL AND c.status = ANY($1::text[]) AND c.type <> ALL($4::text[])
			AND c.key >= $2 AND c.key < $5
	) d
	CROSS JOIN LATERAL generate_series(0, least($6, cardinality(d.parts) - 1)) AS g(k)
	GROUP BY 1, 2
) t
ORDER BY t.depth, t.prefix COLLATE "C"
LIMIT $7`

// BundleMap is one read of a bundle's map: the root and the folders under it, down to the depth asked, each
// with the count of the documents under it, their types and the day of the last write among them — the rows
// by depth, then in path order, at most TreeLimit of them, Truncated when the bound cut them. A document is
// what the tree counts: a live concept of a current status, never of a type whose concepts are not current
// knowledge. One statement, over the range of the bundle's keys alone: a bundle that is not there answers
// no row. A depth under one is one and one over TreeMaxDepth is TreeMaxDepth.
func (s *Store) BundleMap(ctx context.Context, slug string, depth int) (*store.Map, error) {
	depth = min(max(depth, 1), store.TreeMaxDepth)
	lo := slug + "/"
	current, neverCurrent := s.currentLists()
	rs, err := s.db.QueryContext(ctx, mapSQL, current, lo, utf8.RuneCountInString(lo), neverCurrent, keyAfterPrefix(lo), depth, store.TreeLimit+1)
	if err != nil {
		return nil, fmt.Errorf("bundle map: %w", mapErr(err))
	}
	defer func() { _ = rs.Close() }()
	out := &store.Map{Rows: []store.MapRow{}}
	for rs.Next() {
		var r store.MapRow
		var types string
		if err := rs.Scan(&r.Folder, &r.Depth, &r.Concepts, &types, &r.LastWrite); err != nil {
			return nil, fmt.Errorf("bundle map: %w", mapErr(err))
		}
		// The types come as the database wrote them, a JSON array: a name is decoded whole, never split.
		if err := json.Unmarshal([]byte(types), &r.Types); err != nil {
			return nil, errors.New("bundle map: the types of a folder do not decode")
		}
		out.Rows = append(out.Rows, r)
	}
	if err := rs.Err(); err != nil {
		return nil, fmt.Errorf("bundle map: %w", mapErr(err))
	}
	if len(out.Rows) > store.TreeLimit {
		out.Rows = out.Rows[:store.TreeLimit]
		out.Truncated = true
	}
	return out, nil
}
