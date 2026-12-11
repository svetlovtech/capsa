package store

// ChunkSummary is one chunk of a concept as a listing shows it: its place,
// its heading, how large its text is, a fingerprint of the heading and the
// text hashed, and the state of its vector. Never the text, never the vector.
type ChunkSummary struct {
	Ord            int    `json:"ord"`
	Heading        string `json:"heading"`
	Size           int    `json:"size"`
	Hash           string `json:"hash"`
	EmbeddingModel string `json:"embedding_model,omitempty"`
	Pending        bool   `json:"pending"`
}
