package service

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The map of a bundle: what is in it, how it is connected and where the islands are. A node carries
// identifiers and counters, never a chunk's text, and no model is called.

// How many stars the map draws: the view's limit.
const (
	defaultGraphNodes = 2000
	maxGraphNodes     = 5000
)

// GraphOptions is what a view asks of the map.
type GraphOptions struct {
	// Limit caps the concepts drawn; zero or less is the default, at most the largest.
	Limit int
	// Near asks for the near edges beside the links: the map's other kind of
	// line, those the configured identity made.
	Near bool
}

// Graph is the map of one bundle: its concepts as stars and its links as lines.
type Graph struct {
	Bundle string      `json:"bundle"`
	Nodes  []GraphNode `json:"nodes"`
	Links  []GraphLink `json:"links"`
	// Total is every concept the map draws: the current ones and the deprecated, tasks apart.
	Total int `json:"total"`
	// LeftOut is how many concepts the limit left out; Truncated says there are any.
	LeftOut   int  `json:"left_out"`
	Truncated bool `json:"truncated"`
	// Islands is how many of the drawn concepts have no link at all — to another drawn one, and none leaving the view.
	Islands int `json:"islands"`
	// Tasks are the bundle's tasks: not current knowledge, and not drawn — the board has them.
	Tasks int `json:"tasks"`
	// Near is the map's other kind of line — a near edge the configured
	// identity made between two drawn concepts, by their paths and with its
	// score — in path order, when a view asks for it.
	Near []GraphNearEdge `json:"near,omitempty"`
	// NearPending is how many of the drawn concepts wait for the pass that
	// makes the near edges.
	NearPending int `json:"near_pending,omitempty"`
}

// GraphNode is a star: a concept and what the star encodes. LinksIn and LinksOut count the lines within
// the view; Stubs the links with one end outside it.
type GraphNode struct {
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	Type      string    `json:"type"`
	Status    string    `json:"status"`
	TrustTier string    `json:"trust_tier"`
	Chunks    int       `json:"chunks"`
	LinksIn   int       `json:"links_in"`
	LinksOut  int       `json:"links_out"`
	Degree    int       `json:"degree"`
	Stubs     int       `json:"stubs"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
}

// GraphLink is a line: a link from one drawn concept to another, by their paths.
type GraphLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

// GraphNearEdge is the map's other kind of line: a near edge from one drawn
// concept to another, by their paths, with the score the pass stored — the
// cosine between the concept's mean vector and the neighbour's nearest chunk.
type GraphNearEdge struct {
	From  string  `json:"from"`
	To    string  `json:"to"`
	Score float64 `json:"score"`
}

// Graph answers the map of a bundle: every current and deprecated concept with its counts and the
// links between them — in path order, whole, when the bundle is under the limit; ranked by degree (the
// most linked first, a tie in path order) and cut when it is not. A task is not drawn and is counted
// apart; its links do not count. Asked for the near edges, it answers those the configured identity
// made between two drawn concepts, and how many of the drawn concepts wait for the pass. One read of
// the store, and no model. A bundle the token may not read answers ErrNoBundle, like an unknown one.
func (s *Service) Graph(ctx context.Context, tok *store.Token, slug string, opts GraphOptions) (*Graph, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	nodes, edges, near, err := repo.BundleGraph(ctx, b.ID, store.GraphOptions{Near: opts.Near, Model: s.chunkIdentity()})
	if err != nil {
		return nil, wrap("graph", err)
	}
	return graphOf(b.Slug, nodes, edges, near, graphLimit(opts.Limit)), nil
}

// graphLimit is how many stars the map draws at most: the default for 0 or a negative number, never more than the largest.
func graphLimit(limit int) int {
	if limit <= 0 {
		return defaultGraphNodes
	}
	return min(limit, maxGraphNodes)
}

// graphOf is the map of the link graph the store read of a bundle.
func graphOf(slug string, nodes []store.GraphNode, edges []store.GraphLink, near []store.GraphNearEdge, limit int) *Graph {
	g := &Graph{Bundle: slug, Nodes: []GraphNode{}, Links: []GraphLink{}}
	links := linkOnce(edges)
	drawn, pathOf := drawnNodes(nodes, g)
	rank := rankAmong(drawn, links)
	g.Total = len(drawn)
	drawn = cutDrawn(drawn, rank, limit, g)
	g.LeftOut = g.Total - len(drawn)
	stars, at := graphStars(drawn)
	g.Links = linkLines(links, pathOf, at, stars)
	countStars(stars, g)
	// The lines in path order, by their ends: the engine's order of its edges is nobody's.
	slices.SortFunc(g.Links, func(a, b GraphLink) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Kind, b.Kind))
	})
	g.Near = nearLines(near, pathOf, at)
	g.NearPending = waitingStars(drawn)
	g.Nodes = stars
	return g
}

// drawnNodes is the concepts the map draws — current or deprecated — and every node's path by its id,
// which a line needs for an end that is not drawn. A task is counted apart, in the map's Tasks.
func drawnNodes(nodes []store.GraphNode, g *Graph) (drawn []*store.GraphNode, pathOf map[int64]string) {
	pathOf = make(map[int64]string, len(nodes))
	drawn = make([]*store.GraphNode, 0, len(nodes))
	for i := range nodes {
		pathOf[nodes[i].ID] = nodes[i].Path
		switch {
		case nodes[i].Type == okf.TaskType:
			g.Tasks++
		case isDrawn(nodes[i].Status):
			drawn = append(drawn, &nodes[i])
		}
		// A concept that is neither a task nor current nor deprecated is not drawn
		// and not counted: its links end in a stub.
	}
	return drawn, pathOf
}

// isDrawn says whether a concept's status is one the map draws: draft, stable or deprecated.
func isDrawn(status string) bool {
	return status == okf.StatusDraft || status == okf.StatusStable || status == okf.StatusDeprecated
}

// linkOnce is the store's edges each once — by its two ends and its kind, the first of its
// occurrences in the store's order. An edge answered twice is one line, one degree and one stub,
// wherever a walk meets it.
func linkOnce(edges []store.GraphLink) []store.GraphLink {
	seen := make(map[store.GraphLink]bool, len(edges))
	links := make([]store.GraphLink, 0, len(edges))
	for _, e := range edges {
		if !seen[e] {
			seen[e] = true
			links = append(links, e)
		}
	}
	return links
}

// rankAmong is a concept's links to the other concepts the map draws — tasks apart and before anything
// is cut — the degree the map shows, and what the cut ranks by. The store's own counts include the
// links to and from a task.
func rankAmong(drawn []*store.GraphNode, links []store.GraphLink) map[int64]int {
	aStar := make(map[int64]bool, len(drawn))
	for _, n := range drawn {
		aStar[n.ID] = true
	}
	rank := make(map[int64]int, len(drawn))
	for _, e := range links {
		if aStar[e.From] && aStar[e.To] {
			rank[e.From]++
			rank[e.To]++
		}
	}
	return rank
}

// cutDrawn is the concepts the map draws when the bundle is over the limit: ranked by degree — the
// most linked first, a tie in path order — and cut to the limit, the map saying so (truncated).
func cutDrawn(drawn []*store.GraphNode, rank map[int64]int, limit int, g *Graph) []*store.GraphNode {
	g.Truncated = len(drawn) > limit
	if !g.Truncated {
		return drawn
	}
	slices.SortFunc(drawn, func(a, b *store.GraphNode) int {
		return cmp.Or(cmp.Compare(rank[b.ID], rank[a.ID]), cmp.Compare(a.Path, b.Path))
	})
	return drawn[:limit]
}

func graphStars(drawn []*store.GraphNode) (stars []GraphNode, at map[string]int) {
	at = make(map[string]int, len(drawn))
	stars = make([]GraphNode, len(drawn))
	for i, n := range drawn {
		at[n.Path] = i
		stars[i] = GraphNode{
			Path: n.Path, Title: n.Title, Type: n.Type, Status: n.Status, TrustTier: n.TrustTier,
			Chunks: n.Chunks, Version: int(n.Version), UpdatedAt: n.UpdatedAt,
		}
	}
	return stars, at
}

// linkLines is the map's lines — only between two drawn concepts — and each star's ends counted
// with them: a link in, a link out, and a stub for an edge with one end outside the map.
func linkLines(links []store.GraphLink, pathOf map[int64]string, at map[string]int, stars []GraphNode) []GraphLink {
	lines := []GraphLink{}
	for _, e := range links {
		from, to := pathOf[e.From], pathOf[e.To]
		fi, fromDrawn := at[from]
		ti, toDrawn := at[to]
		switch {
		case fromDrawn && toDrawn:
			lines = append(lines, GraphLink{From: from, To: to, Kind: e.Kind})
			stars[fi].LinksOut++
			stars[ti].LinksIn++
		case fromDrawn:
			stars[fi].Stubs++
		case toDrawn:
			stars[ti].Stubs++
		}
	}
	return lines
}

// countStars gives each star its degree and counts the map's islands — the drawn concepts with no link and no stub.
func countStars(stars []GraphNode, g *Graph) {
	for i := range stars {
		stars[i].Degree = stars[i].LinksIn + stars[i].LinksOut
		if stars[i].Degree == 0 && stars[i].Stubs == 0 {
			g.Islands++
		}
	}
}

// nearLines is the map's near edges — only between two drawn concepts, an
// edge the store answers twice once with its better score — in path order by
// their ends. None leaves nil: the answer carries no empty list.
func nearLines(edges []store.GraphNearEdge, pathOf map[int64]string, at map[string]int) []GraphNearEdge {
	var lines []GraphNearEdge
	seen := make(map[[2]string]int, len(edges))
	for _, e := range edges {
		from, to := pathOf[e.From], pathOf[e.To]
		_, fromDrawn := at[from]
		_, toDrawn := at[to]
		if !fromDrawn || !toDrawn {
			continue
		}
		ends := [2]string{from, to}
		if i, again := seen[ends]; again {
			lines[i].Score = max(lines[i].Score, e.Score)
			continue
		}
		seen[ends] = len(lines)
		lines = append(lines, GraphNearEdge{From: from, To: to, Score: e.Score})
	}
	slices.SortFunc(lines, func(a, b GraphNearEdge) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return lines
}

// waitingStars is how many of the drawn concepts wait for the near pass.
func waitingStars(drawn []*store.GraphNode) int {
	n := 0
	for _, c := range drawn {
		if c.Waits {
			n++
		}
	}
	return n
}
