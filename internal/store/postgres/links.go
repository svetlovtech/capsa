package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// The links of a concept: the edges its file names, read both ways, and made again by the relink pass. One edge
// stands for a source, a target and a kind — the primary key of links — so no read has to take a duplicate away.

// dependsOnKind is the one kind of a task edge the store keeps: `blocks` is its reverse, computed from it and never stored.
const dependsOnKind = "depends_on"

// ListNeighbors returns the concepts linked to and from a concept: each with the kind of its link and
// whether it leaves the concept (Out) or reaches it, and its title and its type beside the edge. In
// path order, then by kind, with the link that reaches before the one that leaves. A link the concept
// made to itself is both ways, as it was. An unknown concept has no neighbours.
func (s *Store) ListNeighbors(ctx context.Context, conceptID int64) ([]store.Neighbor, error) {
	// One statement over the two directions, each on its own index: the primary key of links serves the edges that
	// leave, links_to_concept the edges that reach.
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.path, `+neighborTitle+`, n.type, l.kind, true AS out FROM links l JOIN concepts n ON n.id = l.dst_id WHERE l.src_id = $1 AND n.deleted_at IS NULL
		UNION ALL
		SELECT n.path, `+neighborTitle+`, n.type, l.kind, false AS out FROM links l JOIN concepts n ON n.id = l.src_id WHERE l.dst_id = $1 AND n.deleted_at IS NULL
		ORDER BY path, kind, out`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("list neighbors: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.Neighbor{}
	for rows.Next() {
		var n store.Neighbor
		if err := rows.Scan(&n.Path, &n.Title, &n.Type, &n.Kind, &n.Out); err != nil {
			return nil, fmt.Errorf("list neighbors: %w", mapErr(err))
		}
		out = append(out, n)
	}
	return out, mapErr(rows.Err())
}

// neighborTitle is a linked concept's title as a read beside an edge answers it: the stored one, never
// null — a door answers a title never empty by its own rule.
const neighborTitle = `COALESCE(n.data->>'title', '')`

// bothWays is a concept's links read both ways — each on its own index, the primary key of links for the
// edges that leave it and links_to_concept for those that reach it — with the id of the concept it leads to
// and whether it leaves (out) or reaches.
const bothWays = `SELECT dst_id AS other_id, kind, true AS out FROM links WHERE src_id = $1
		UNION ALL
		SELECT src_id AS other_id, kind, false AS out FROM links WHERE dst_id = $1`

// ListLinks is one page of a concept's links: the concepts one edge away, each with its title and its
// type, in a stable order a cursor walks — the links that leave the concept first, then those that
// reach it, by kind, then by the path of the concept the link leads to — after the position, at most
// limit rows. total is how many the direction names before the page, by the same statement and
// wherever the position stands: a page that holds no link answers the count alone. An unknown
// concept, and a direction that names none of its links, answer an empty page and zero. A concept in the trash
// is no neighbour: the count and the page name the live concepts alone.
func (s *Store) ListLinks(ctx context.Context, conceptID int64, dir store.LinkDirection, after *store.LinkPos, limit int) ([]store.Neighbor, int, error) {
	if limit <= 0 {
		return []store.Neighbor{}, 0, nil
	}
	pos := store.LinkPos{Out: true}
	if after != nil {
		pos = *after
	}
	// The count is the row every page is read from, left-joined to the links after the position: the page
	// holds what stands after it — the links of the other way, and of the same way past the kind and the
	// path — and, when none does, the one row of the count.
	rows, err := s.db.QueryContext(ctx, `
		WITH l AS (SELECT e.* FROM (`+bothWays+`) e JOIN concepts n ON n.id = e.other_id AND n.deleted_at IS NULL
			WHERE ($2 = 'both' OR e.out = ($2 = 'out'))),
			counted AS (SELECT count(*) AS total FROM l)
		SELECT n.path, `+neighborTitle+`, n.type, l.kind, l.out, counted.total
		FROM counted
		LEFT JOIN (l JOIN concepts n ON n.id = l.other_id)
			ON NOT $3 OR (l.out = $4 AND (l.kind, n.path) > ($5, $6)) OR ($4 AND NOT l.out)
		ORDER BY l.out DESC NULLS LAST, l.kind, n.path
		LIMIT $7`, conceptID, string(dir), after != nil, pos.Out, pos.Kind, pos.Path, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("list links: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out, total := []store.Neighbor{}, 0
	for rows.Next() {
		var (
			path, title, typ, kind sql.NullString
			way                    sql.NullBool
			count                  int64
		)
		if err := rows.Scan(&path, &title, &typ, &kind, &way, &count); err != nil {
			return nil, 0, fmt.Errorf("list links: %w", mapErr(err))
		}
		total = int(count)
		if !path.Valid {
			continue // the row of a page that holds no link: the count alone
		}
		out = append(out, store.Neighbor{Path: path.String, Title: title.String, Type: typ.String, Kind: kind.String, Out: way.Bool})
	}
	if err := mapErr(rows.Err()); err != nil {
		return nil, 0, fmt.Errorf("list links: %w", err)
	}
	return out, total, nil
}

// LinkersTo lists the live concepts whose edges reach the concept, each once by the kind of its edge, with the version and
// the file the read saw: who names it, for a rename that carries every link to it. In path order, then by kind. A concept
// in the trash links nothing; an unknown concept has no linkers. The index links_to_concept answers the reach.
func (s *Store) LinkersTo(ctx context.Context, conceptID int64) ([]store.Inbound, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.path, n.version, l.kind, COALESCE(n.data->>'content', '')
		FROM links l JOIN concepts n ON n.id = l.src_id
		WHERE l.dst_id = $1 AND n.deleted_at IS NULL
		ORDER BY n.path, l.kind`, conceptID)
	if err != nil {
		return nil, fmt.Errorf("linkers to: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.Inbound{}
	for rows.Next() {
		var v store.Inbound
		if err := rows.Scan(&v.ID, &v.Path, &v.Version, &v.Kind, &v.Content); err != nil {
			return nil, fmt.Errorf("linkers to: %w", mapErr(err))
		}
		out = append(out, v)
	}
	if err := mapErr(rows.Err()); err != nil {
		return nil, fmt.Errorf("linkers to: %w", err)
	}
	return out, nil
}

// ListDependsOn returns the depends_on links that leave the concepts, each with the path and the status of its
// target: what tells a blocked task from a ready one. Ordered by the source's path, then the target's. A dependency
// is read whatever bundle its target is of. No ids is no statement: an empty answer.
func (s *Store) ListDependsOn(ctx context.Context, conceptIDs []int64) ([]store.DependencyEdge, error) {
	if len(conceptIDs) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT s.path, d.path, d.status
		FROM links l
		JOIN concepts s ON s.id = l.src_id
		JOIN concepts d ON d.id = l.dst_id
		WHERE l.src_id = ANY($1::bigint[]) AND l.kind = $2 AND s.deleted_at IS NULL AND d.deleted_at IS NULL
		ORDER BY s.path, d.path`, conceptIDs, dependsOnKind)
	if err != nil {
		return nil, fmt.Errorf("list dependencies: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	out := []store.DependencyEdge{}
	for rows.Next() {
		var d store.DependencyEdge
		if err := rows.Scan(&d.SrcPath, &d.DstPath, &d.DstStatus); err != nil {
			return nil, fmt.Errorf("list dependencies: %w", mapErr(err))
		}
		out = append(out, d)
	}
	return out, mapErr(rows.Err())
}

// CountLinks returns how many links leave the concepts of the bundle, whoever made them. An unknown bundle has none.
func (s *Store) CountLinks(ctx context.Context, bundleID string) (int, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM links l JOIN concepts c ON c.id = l.src_id WHERE c.bundle_id = $1 AND c.deleted_at IS NULL`, bundleID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count links: %w", mapErr(err))
	}
	return int(n), nil
}

// namingCond is the condition of the concepts whose link_paths name a path, inside the range of the bundle's keys.
// It is written as the index concepts_naming_a_link is — the expression alone, under no COALESCE — because the
// planner answers a question on an expression by the index of that expression only. A concept with no link_paths
// answers no row: a question put to an absent array is not true.
const namingCond = `c.key > $1 AND c.key < $2 AND c.data->'link_paths' ? $3`

// RelinkSources lists the concepts of the bundle that are to be linked again, in key order, each with its file and
// the version its file was read at. path "" is every concept of the bundle — the pass after a lint fix, and a
// maintenance pass; otherwise the concepts whose link_paths name path: the ones that linked to it while it was
// missing, to be linked now that it is stored. Unbounded.
func (s *Store) RelinkSources(ctx context.Context, slug, path string) ([]store.RelinkSource, error) {
	const columns = `c.id, c.key, c.path, c.version, COALESCE(c.data->>'content', '')`
	var out []store.RelinkSource
	take := func(rows *sql.Rows) (string, error) {
		var (
			v   store.RelinkSource
			key string
		)
		if err := rows.Scan(&v.ID, &v.Key, &v.Path, &v.Version, &v.Content, &key); err != nil {
			return "", mapErr(err)
		}
		out = append(out, v)
		return key, nil
	}
	if path == "" {
		err := s.listBundle(ctx, slug, "", "", "", nil, "", nil, 0, columns, take, func() int { return len(out) })
		if err != nil {
			return nil, fmt.Errorf("relink sources: %w", err)
		}
		return out, nil
	}
	// This read follows every stored concept, in a write's path: the index on the expression answers it, and the
	// files of the bundle's other concepts are not detoasted.
	query, args := listingQuery(columns, namingCond, []any{slug + "/", bundleEnd(slug), path}, "", nil, nil, nil)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("relink sources: %w", mapErr(err))
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if _, err := take(rows); err != nil {
			return nil, fmt.Errorf("relink sources: %w", mapErr(err))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("relink sources: %w", mapErr(err))
	}
	return out, nil
}

// errRelinkStale ends a relink's transaction before it wrote: the source was rewritten after its file was read, and
// its own write made its links.
var errRelinkStale = errors.New("the source was rewritten since its file was read")

// RelinkTo makes a concept's links again from links, in one transaction: its edges go, every link whose target is
// stored — by its key, `bundle + "/" + path` — becomes an edge, and link_paths is what the links name, sorted. A
// target that is not stored makes none. The guard is the version the file was read at: a source rewritten meanwhile
// answers (0, false, nil) and writes nothing. No audit row: a link is made from what the file already says. edges is
// how many links became edges.
//
// The send options are not read: every source is its own transaction, and a transaction is awaited or undone.
func (s *Store) RelinkTo(ctx context.Context, src store.RelinkSource, links []store.LinkInput, _ ...store.SendOption) (edges int, relinked bool, err error) {
	kinds, targets, paths := linkRows(src.Key, links)
	if paths == nil {
		paths = []string{}
	}
	err = s.transact(ctx, func(tx *sql.Tx) error {
		// The guard of every write of a base's rows: the base's registry row is held FOR SHARE to the commit, so a
		// move waits for a relink in flight and a relink that waits for a move answers ErrMoved — its pass there links
		// the concept again. A source that stands in no base is gone: stale, as one rewritten.
		var held int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM concepts WHERE key = $1`, src.Key).Scan(&held); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errRelinkStale
			}
			return mapErr(err)
		}
		if err := holdConceptBase(ctx, tx, held); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return errRelinkStale
			}
			return err
		}
		// The row is locked by the statement that judges the version, and holds the lock to the commit: a write
		// that rewrote the source makes this one answer no row, and one that comes behind waits. A concept with
		// no link carries no link_paths, as the write stores it.
		var id int64
		err := tx.QueryRowContext(ctx, `
			UPDATE concepts SET data = CASE WHEN cardinality($3::text[]) = 0 THEN data - 'link_paths'
				ELSE jsonb_set(data, '{link_paths}', to_jsonb($3::text[]), true) END
			WHERE key = $1 AND version = $2 RETURNING id`, src.Key, src.Version, paths).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return errRelinkStale
		}
		if err != nil {
			return mapErr(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM links WHERE src_id = $1`, id); err != nil {
			return mapErr(err)
		}
		if len(kinds) == 0 {
			return nil
		}
		made, err := tx.ExecContext(ctx, `INSERT INTO links (src_id, dst_id, kind)
			SELECT $1, t.id, x.kind FROM unnest($2::text[], $3::text[]) AS x(target, kind) JOIN concepts t ON t.key = x.target AND t.deleted_at IS NULL`, id, targets, kinds)
		n, err := rowsMoved(made, err)
		if err != nil {
			return err
		}
		edges = int(n)
		return nil
	})
	if err != nil {
		if errors.Is(err, errRelinkStale) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("relink %s: %w", src.Path, err)
	}
	s.wakeFeed()
	return edges, true, nil
}

// linkRows is one walk of a concept's links: the edges the relink's statement inserts — a link twice is one edge,
// and a target is named by its key, the source's bundle and the path — in the order of the links, and the distinct
// paths they name, sorted. A write stores the paths with the concept; the relink makes the edges.
func linkRows(sourceKey string, links []store.LinkInput) (kinds, targets, paths []string) {
	seen := make(map[string]bool, len(links))
	slug, _, _ := strings.Cut(sourceKey, "/")
	for _, l := range links {
		paths = append(paths, l.Path)
		k := l.Kind + "\x00" + l.Path
		if seen[k] {
			continue
		}
		seen[k] = true
		kinds, targets = append(kinds, l.Kind), append(targets, slug+"/"+l.Path)
	}
	slices.Sort(paths)
	return kinds, targets, slices.Compact(paths)
}

// RelinkBundle is the relink pass of a bundle: every source RelinkSources lists is linked again from the links that
// linksOf reads in its file — the caller's parser, for the store reads no OKF. edges is how many links became edges.
// The pass is a transaction a source and stops at the first source that fails to parse, with the edges it made so far.
func (s *Store) RelinkBundle(ctx context.Context, slug, path string, linksOf func(store.RelinkSource) ([]store.LinkInput, error), _ ...store.SendOption) (edges int, err error) {
	sources, err := s.RelinkSources(ctx, slug, path)
	if err != nil {
		return 0, err
	}
	for _, src := range sources {
		links, err := linksOf(src)
		if err != nil {
			return edges, fmt.Errorf("relink %s: %w", src.Path, err)
		}
		n, _, err := s.RelinkTo(ctx, src, links)
		if err != nil {
			return edges, err
		}
		edges += n
	}
	return edges, nil
}
