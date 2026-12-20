package store

// Inbound is a concept whose edge reaches another: what the rewrite of its file needs — its identity, its path, the version
// the read saw, the kind of the edge and the file — read once. LinkersTo on Store lists them.
type Inbound struct {
	ID      int64  `json:"id"`
	Path    string `json:"path"`
	Version int    `json:"version"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
}
