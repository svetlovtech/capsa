package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/svetlovtech/capsa/internal/store"
)

// BundleGraph reads the whole of one bundle in one transaction, so that its answers stand in one snapshot: every
// concept — a task too, the service decides what a view draws — with the count of its chunks, in path order; the
// links that leave its concepts, each once; and of each concept how many of those links leave it and reach it. Asked
// for the near edges, the same read answers those the identity made, and of each concept whether it waits for the
// pass. It is the store's one read that is not a page, on purpose: a degree is known only once every link is. A
// bundle that is not there answers nothing, and no error.
func (s *Store) BundleGraph(ctx context.Context, bundleID string, opts store.GraphOptions) ([]store.GraphNode, []store.GraphLink, []store.GraphNearEdge, error) {
	const op = "bundle graph"
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", op, mapErr(err))
	}
	// Nothing is written: the transaction is closed, never committed.
	defer func() { _ = tx.Rollback() }()
	nodes, err := graphNodesOf(ctx, tx, bundleID, opts)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", op, err)
	}
	links, err := graphLinksOf(ctx, tx, bundleID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", op, err)
	}
	var near []store.GraphNearEdge
	if opts.Near {
		if near, err = graphNearOf(ctx, tx, bundleID, opts.Model); err != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", op, err)
		}
	}
	index := make(map[int64]*store.GraphNode, len(nodes))
	for i := range nodes {
		index[nodes[i].ID] = &nodes[i]
	}
	for _, l := range links {
		if from, ok := index[l.From]; ok {
			from.LinksOut++
		}
		if to, ok := index[l.To]; ok {
			to.LinksIn++
		}
	}
	return nodes, links, near, nil
}

// graphNodesOf is the bundle's concepts in path order, each with the count of its chunks. Asked for the near edges,
// each says whether it waits for the pass: while it is queued, or when the identity that made its edges is not the
// configured one.
func graphNodesOf(ctx context.Context, q querier, bundleID string, opts store.GraphOptions) ([]store.GraphNode, error) {
	query := `SELECT c.id, c.path, c.type, COALESCE(c.data->>'title', ''), c.status, COALESCE(c.data->>'trust_tier', ''),
	c.version, c.updated_at, (SELECT count(*) FROM chunks k WHERE k.concept_id = c.id)`
	args := []any{bundleID}
	if opts.Near {
		query += `, c.near_queued IS NOT NULL OR c.near_model IS DISTINCT FROM $2`
		args = append(args, opts.Model)
	}
	query += ` FROM concepts c WHERE c.bundle_id = $1 AND c.deleted_at IS NULL ORDER BY c.path`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	nodes := make([]store.GraphNode, 0)
	for rows.Next() {
		var n store.GraphNode
		dest := []any{&n.ID, &n.Path, &n.Type, &n.Title, &n.Status, &n.TrustTier, &n.Version, &n.UpdatedAt, &n.Chunks}
		if opts.Near {
			dest = append(dest, &n.Waits)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, mapErr(err)
		}
		n.UpdatedAt = utc(n.UpdatedAt)
		nodes = append(nodes, n)
	}
	return nodes, mapErr(rows.Err())
}

// graphLinksOf is the links that leave the bundle's concepts and reach a concept that is not in the trash: an
// edge to a hidden one is stored still and is drawn by none. The table's key makes a link of one kind between two
// concepts unique, so each is answered once; the order is nobody's — a view puts its lines in its own.
func graphLinksOf(ctx context.Context, q querier, bundleID string) ([]store.GraphLink, error) {
	rows, err := q.QueryContext(ctx, `SELECT l.src_id, l.dst_id, l.kind FROM links l
		JOIN concepts c ON c.id = l.src_id JOIN concepts d ON d.id = l.dst_id AND d.deleted_at IS NULL
		WHERE c.bundle_id = $1 AND c.deleted_at IS NULL ORDER BY l.src_id, l.kind, l.dst_id`, bundleID)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	links := make([]store.GraphLink, 0)
	for rows.Next() {
		var l store.GraphLink
		if err := rows.Scan(&l.From, &l.To, &l.Kind); err != nil {
			return nil, mapErr(err)
		}
		links = append(links, l)
	}
	return links, mapErr(rows.Err())
}

// graphNearOf is the near edges that leave the bundle's concepts and that the identity made, to a concept that is
// not in the trash. One of another identity is never answered, as such a vector is never ranked; without an
// identity none is.
func graphNearOf(ctx context.Context, q querier, bundleID, model string) ([]store.GraphNearEdge, error) {
	rows, err := q.QueryContext(ctx, `SELECT e.src_id, e.dst_id, e.score, e.embedding_model FROM near_edges e
		JOIN concepts c ON c.id = e.src_id JOIN concepts d ON d.id = e.dst_id AND d.deleted_at IS NULL
		WHERE c.bundle_id = $1 AND c.deleted_at IS NULL AND e.embedding_model = $2
		ORDER BY e.src_id, e.dst_id`, bundleID, model)
	if err != nil {
		return nil, mapErr(err)
	}
	defer func() { _ = rows.Close() }()
	edges := make([]store.GraphNearEdge, 0)
	if model == "" {
		return edges, nil
	}
	for rows.Next() {
		var e store.GraphNearEdge
		if err := rows.Scan(&e.From, &e.To, &e.Score, &e.Model); err != nil {
			return nil, mapErr(err)
		}
		edges = append(edges, e)
	}
	return edges, mapErr(rows.Err())
}
