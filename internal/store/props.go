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
	// path is the path of a concept, of a chunk's concept, of a link's end.
	propPath = "path"
	// version is the version of a concept.
	propVersion = "version"
	// updated_at is the time of a concept's last change.
	propUpdatedAt = "updated_at"
	// description is the description of a concept.
	propDescription = "description"
	// status is the status of a concept.
	propStatus = "status"
	// title is the title of a concept.
	propTitle = "title"
	// type is the type of a concept.
	propType = "type"
)
