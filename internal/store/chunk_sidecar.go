package store

// ConceptChunks is a concept as the sidecar reads it: its id, version, the
// hash of its content as stored, its title (the recipe v2 puts it before a
// chunk's text), the rank a Task carries on the graph, and its chunks in
// ordinal order.
type ConceptChunks struct {
	ID      int64
	Path    string
	Version int
	Title   string
	Hash    string
	Rank    *int64
	Chunks  []ChunkVector
}

// ChunkVector is one chunk of a ConceptChunks: its place, its heading and
// text, the model that made its vector ("" when it has none), and the
// vector itself — read only when the page asked for an identity's, nil
// otherwise.
type ChunkVector struct {
	Ord     int
	Heading string
	Text    string
	Model   string
	Vector  []float32
}

// ChunkPage is one read of concepts with their chunks: of the bundle Slug.
// With Keys the concepts are read by their keys (`slug/path`) — the
// import's page of a sidecar's paths; otherwise the page is the bundle's
// concepts in key order after the path After, up to Limit — the export's
// walk. Identity names the vectors: with one, a concept's chunks are the
// ones it made, with their vectors; with none, every chunk is, with the
// model that made its vector and without the vectors — what the import
// matches a record against.
type ChunkPage struct {
	Slug     string
	After    string
	Keys     []string
	Limit    int
	Identity string
}

// ConceptVectorsIn is one concept's vectors for StoreChunkVectors: the
// concept at a version, and per chunk its ordinal and vector.
type ConceptVectorsIn struct {
	ID      int64
	Version int
	Ords    []int
	Vectors [][]float32
}
