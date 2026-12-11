package store

import "time"

// GraphOptions is what a view asks of the link graph's read beside the stars and
// the links.
type GraphOptions struct {
	// Near asks for the near edges too: the request's fifth answer, and of
	// each concept the two properties that say whether it waits for the pass.
	Near bool
	// Model is the identity whose near edges are answered. Near without one
	// answers no edge: nothing is the configured identity's, and every
	// concept waits.
	Model string
}

// GraphNode is a concept of the map, with its counts. LinksIn and LinksOut
// count the links between the bundle's concepts that reach it and leave it,
// a parallel edge of one kind counted once. Waits says the concept waits for
// the near pass — its edges are not the configured
// identity's — and is read when a view asks for the near edges. No text of
// a chunk is here.
type GraphNode struct {
	ID        int64
	Path      string
	Type      string
	Title     string
	Status    string
	TrustTier string
	Version   int64
	UpdatedAt time.Time
	Chunks    int
	LinksIn   int
	LinksOut  int
	Waits     bool
}

// GraphLink is one link between two concepts of the bundle, by their ids.
type GraphLink struct {
	From, To int64
	Kind     string
}

// GraphNearEdge is one near edge leaving a concept of the bundle: its two ends
// by their ids, the identity that made it and its score. The score is the
// cosine the engine's distance hides, as the pass stored it.
type GraphNearEdge struct {
	From, To int64
	Model    string
	Score    float64
}
