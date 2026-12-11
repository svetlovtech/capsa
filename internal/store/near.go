package store

// NearPage is how many waiting concepts a pass takes at most.
const NearPage = 256

// NearEdge is one near edge as a read answers it: the neighbour's path and
// title, and its score — the cosine between the concept's mean vector and the
// neighbour's nearest chunk. No text is here.
type NearEdge struct {
	Path  string  `json:"path"`
	Title string  `json:"title"`
	Score float32 `json:"score"`
}
