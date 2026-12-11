package store

// RelinkSource is a concept whose links are to be made again: what names it,
// the version its file was read at, and the file — the caller parses the
// links from it.
type RelinkSource struct {
	ID      int64  `json:"id"`
	Key     string `json:"key"`
	Path    string `json:"path"`
	Version int    `json:"version"`
	Content string `json:"content"`
}
