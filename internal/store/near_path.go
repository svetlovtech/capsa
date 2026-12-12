package store

// NearPath is a path of a bundle near another — the nearest to one a caller asked for and the bundle does not
// hold — and how near: the similarity pg_trgm measures between the two, 0 to 1.
type NearPath struct {
	Path  string  `json:"path"`
	Score float32 `json:"score"`
}
