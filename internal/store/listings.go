package store

import "time"

// ConceptSummary is a listing entry: what memory_list and the admin listing
// show of a concept. BundleID is its bundle's uuid.
// BodyHeadRunes is how much of the body a row carries with it (ConceptSummary.BodyHead, Hit.BodyHead): the body's
// first so many runes. The stand-in for a missing description is made of the head alone, so it is the same on every
// door — a line of prose past it stands for no description.
const BodyHeadRunes = 1024

type ConceptSummary struct {
	BundleID    string    `json:"bundle_id"`
	Path        string    `json:"path"`
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	Version     int       `json:"version"`
	UpdatedAt   time.Time `json:"updated_at"`
	// BodyHead is the body's first BodyHeadRunes runes as the row keeps it: what the service shows in place of a
	// description the frontmatter has none of. It is content — never answered, never written, never a line of a
	// log — and the service clears it before the row leaves.
	BodyHead string `json:"-"`
	// Bytes is the content's size in bytes, as a hit carries it (Hit.Bytes): read with the row, written by no
	// door of the store — a listing that answers it names the key.
	Bytes int `json:"-"`
}
