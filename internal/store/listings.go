package store

import "time"

// ConceptSummary is a listing entry: what memory_list and the admin listing
// show of a concept. BundleID is its bundle's uuid.
type ConceptSummary struct {
	BundleID    string    `json:"bundle_id"`
	Path        string    `json:"path"`
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updated_at"`
	// BodyHead is the body's first 1 024 runes as the row keeps it: what the service shows in place of a
	// description the frontmatter has none of. It is content — never answered, never written, never a line of a
	// log — and the service clears it before the row leaves.
	BodyHead string `json:"-"`
}
