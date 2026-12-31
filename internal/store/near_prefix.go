package store

// NearPrefix is a folder of a bundle — a path prefix concepts stand under, with its slash — near a prefix a
// caller asked for and nothing stands under, and how many of the bundle's concepts stand under it.
type NearPrefix struct {
	Prefix string `json:"prefix"`
	Count  int    `json:"count"`
}
