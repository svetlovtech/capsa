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
}

// currentStatuses are what a listing shows unless it is asked for the rest:
// current knowledge is draft and stable (OKF §5.4).
var currentStatuses = []string{"draft", "stable"}
