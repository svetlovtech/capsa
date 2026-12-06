package service

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The map of a bundle: what is in it, how it is connected and where the
// islands are — before any search. The store reads the bundle whole; the
// service ranks by degree when the view's limit is under the count, and the
// answer says how many it left out. A node carries identifiers and counters
// — never a chunk's text — and no model is called.

// How many stars the map draws: the view's limit. A bundle under it is drawn
// whole; a larger one keeps its most linked concepts.
const (
	defaultGraphNodes = 2000
	maxGraphNodes     = 5000
)

// GraphOptions is what a view asks of the map.
type GraphOptions struct {
	// Limit caps the concepts drawn; zero or less is the default, at most
	// the largest.
	Limit int
}

// Graph is the map of one bundle: its concepts as stars and its links as
// lines.
type Graph struct {
	Bundle string      `json:"bundle"`
	Nodes  []GraphNode `json:"nodes"`
	Links  []GraphLink `json:"links"`
	// Total is every concept the map draws: the current ones and the
	// deprecated, tasks apart.
	Total int `json:"total"`
	// LeftOut is how many concepts the limit left out; Truncated says there
	// are any.
	LeftOut   int  `json:"left_out"`
	Truncated bool `json:"truncated"`
	// Islands is how many of the drawn concepts have no link at all — to
	// another drawn one, and none leaving the view.
	Islands int `json:"islands"`
	// Tasks are the bundle's tasks: not current knowledge, and not drawn —
	// the board has them.
	Tasks int `json:"tasks"`
}

// GraphNode is a star: a concept and what the star encodes. LinksIn and
// LinksOut count the lines within the view; Stubs the links with one end
// outside it — to a concept the limit left out, or to or from a task.
type GraphNode struct {
	Path           string    `json:"path"`
	Title          string    `json:"title"`
	Type           string    `json:"type"`
	Status         string    `json:"status"`
	TrustTier      string    `json:"trust_tier"`
	Chunks         int       `json:"chunks"`
	LinksIn        int       `json:"links_in"`
	LinksOut       int       `json:"links_out"`
	Degree         int       `json:"degree"`
	WaitingEpisode int       `json:"waiting_episodes"`
	Stubs          int       `json:"stubs"`
	Version        int       `json:"version"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// GraphLink is a line: a link from one drawn concept to another, by their
// paths.
type GraphLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// Graph answers the map of a bundle: every current and deprecated concept
// with its counts and the links between them — in path order, whole, when
// the bundle is under the limit; ranked by degree (the most linked first, a
// tie in path order) and cut when it is not, with left_out and truncated in
// the answer. A task is not drawn (AGENTS.md §0: it is not current
// knowledge) and is counted apart; a concept of any other status is not
// drawn either. The cut ranks by the links between the concepts the map
// draws — a task's links do not count, before or after the cut. One read of
// the store, and no model. A
// bundle the token may not read answers ErrNoBundle, like an unknown one.
func (s *Service) Graph(ctx context.Context, tok *store.Token, slug string, opts GraphOptions) (*Graph, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = defaultGraphNodes
	}
	limit = min(limit, maxGraphNodes)
	nodes, edges, err := s.repo.BundleGraph(ctx, b.ID)
	if err != nil {
		return nil, wrap("graph", err)
	}
	pathOf := make(map[int64]string, len(nodes))
	drawn := make([]*store.GraphNode, 0, len(nodes))
	// aStar is the set of the concepts the map draws.
	aStar := make(map[int64]bool, len(nodes))
	g := &Graph{Bundle: b.Slug, Nodes: []GraphNode{}, Links: []GraphLink{}}
	for i := range nodes {
		pathOf[nodes[i].ID] = nodes[i].Path
		switch {
		case nodes[i].Type == okf.TaskType:
			g.Tasks++
		case nodes[i].Status == okf.StatusDraft || nodes[i].Status == okf.StatusStable || nodes[i].Status == okf.StatusDeprecated:
			drawn = append(drawn, &nodes[i])
			aStar[nodes[i].ID] = true
		}
		// Anything else — a concept that is neither a task nor current nor
		// deprecated — is not drawn and not counted: its links end in a stub.
	}
	g.Total = len(drawn)
	// rank is a concept's links to the other concepts the map draws, tasks
	// apart and before anything is cut — the degree the map shows when the
	// whole bundle fits, and what the cut ranks by. The store's own counts
	// include the links to and from a task, which is not drawn.
	rank := make(map[int64]int, len(nodes))
	seen := make(map[store.GraphLink]bool, len(edges))
	for _, e := range edges {
		if seen[e] || !aStar[e.From] || !aStar[e.To] {
			continue
		}
		seen[e] = true
		rank[e.From]++
		rank[e.To]++
	}
	g.Truncated = len(drawn) > limit
	if g.Truncated {
		slices.SortFunc(drawn, func(a, b *store.GraphNode) int {
			return cmp.Or(cmp.Compare(rank[b.ID], rank[a.ID]), cmp.Compare(a.Path, b.Path))
		})
		drawn = drawn[:limit]
	}
	g.LeftOut = g.Total - len(drawn)
	at := make(map[string]int, len(drawn))
	stars := make([]GraphNode, len(drawn))
	for i, n := range drawn {
		at[n.Path] = i
		stars[i] = GraphNode{
			Path: n.Path, Title: n.Title, Type: n.Type, Status: n.Status, TrustTier: n.TrustTier,
			Chunks: n.Chunks, WaitingEpisode: n.Waiting, Version: int(n.Version), UpdatedAt: n.UpdatedAt,
		}
	}
	seenPath := make(map[GraphLink]bool, len(edges))
	for _, e := range edges {
		from, to := pathOf[e.From], pathOf[e.To]
		fi, fromDrawn := at[from]
		ti, toDrawn := at[to]
		switch {
		case fromDrawn && toDrawn:
			l := GraphLink{From: from, To: to, Kind: e.Kind}
			if seenPath[l] {
				continue
			}
			seenPath[l] = true
			g.Links = append(g.Links, l)
			stars[fi].LinksOut++
			stars[ti].LinksIn++
		case fromDrawn:
			stars[fi].Stubs++
		case toDrawn:
			stars[ti].Stubs++
		}
	}
	for i := range stars {
		stars[i].Degree = stars[i].LinksIn + stars[i].LinksOut
		if stars[i].Degree == 0 && stars[i].Stubs == 0 {
			g.Islands++
		}
	}
	// The lines in path order — by their ends, a kind the tie — as the stars
	// are: the engine's order of its edges is nobody's.
	slices.SortFunc(g.Links, func(a, b GraphLink) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Kind, b.Kind))
	})
	g.Nodes = stars
	return g, nil
}
