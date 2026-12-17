package store

import (
	"time"
)

// ConceptMeta is what a search's listing says of a concept beside its hit: its tags as its file names them — a name
// twice kept twice, as a read of the concept answers them — and the time of its last change. Key is the concept's,
// `slug/path`.
type ConceptMeta struct {
	Key       string    `json:"-"`
	Tags      []string  `json:"tags,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LinkCount is how many links a concept has in the link graph, both ways.
type LinkCount struct {
	Key string `json:"-"`
	N   int    `json:"links"`
}
