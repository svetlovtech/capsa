package store

// The graph's names that more than one family reads or writes. A name that
// one family alone uses stays where that family is (taskRank, the lease's,
// PropTextNorm). The contract of the graph is the package comment of
// internal/helixdb/schema.go; these are its names in the store's words, and
// a request carries the same bytes as it did with the literals.
const (
	// $id is a node's id.
	propID = "$id"
	// content is the content of a concept, an episode, a version, a link's source.
	propContent = "content"
	// text is the text of a chunk, of a task's note, of the literal search.
	propText = "text"
	// key is a concept's key: its bundle's slug and its path.
	propKey = "key"
	// name is the name of a tag, a counter, a meta, a token.
	propName = "name"
	// kind is the kind of a link.
	propKind = "kind"
	// created_at is the creation time, set by the server's clock.
	propCreatedAt = "created_at"
	// changed is the audit row's `changed`.
	propChanged = "changed"
)
