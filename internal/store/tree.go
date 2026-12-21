package store

// TreeLimit is how many rows one read of a bundle's tree answers at most, and TreeMaxDepth the deepest level under
// the prefix asked that a row names.
const (
	TreeLimit    = 500
	TreeMaxDepth = 8
)

// TreeQuery is what one read of a bundle's tree asks. Prefix is the folder the rows stand under — "" is the
// bundle's root — as the caller wrote it, its last slash there or not. Depth is how many levels under it a row
// names, 1 to TreeMaxDepth; 1 is the folder's own children. After is the cursor: the rows come after the prefix it
// names, in path order. Limit caps the page; zero or less is TreeLimit.
type TreeQuery struct {
	Prefix string
	After  string
	Depth  int
	Limit  int
}

// TreeRow is one folder of a bundle's tree. Prefix is its path with a slash at its end — "/" is the bundle's root.
// Depth is its level under the prefix asked: 0 is the prefix asked itself, its whole answer in one row. Documents is
// how many documents stand under it at any depth, and Bytes their bytes.
type TreeRow struct {
	Prefix    string `json:"prefix"`
	Depth     int    `json:"depth"`
	Documents int64  `json:"documents"`
	Bytes     int64  `json:"bytes"`
}

// Tree is one read's answer: the rows in path order, the prefix asked's own row first whatever the byte order says
// of its name — and, when the bound cut the rows,
// Truncated with NextAfter, the last prefix shown: the page after it is asked with it as the cursor. NextAfter is
// empty on the last page.
type Tree struct {
	Rows      []TreeRow `json:"rows"`
	Truncated bool      `json:"truncated"`
	NextAfter string    `json:"next_after,omitempty"`
}
