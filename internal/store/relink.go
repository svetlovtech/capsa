package store

import "strings"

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

// bundleKey is the key of a link's target: the same bundle as the source's.
func (s RelinkSource) bundleKey(path string) string {
	slug, _, _ := strings.Cut(s.Key, "/")
	return slug + "/" + path
}
