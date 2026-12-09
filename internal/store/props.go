package store

// The graph's names that more than one family reads or writes; a name one
// family alone uses stays with it. The contract is the package comment of
// internal/helixdb/schema.go.
const (
	// $id is a node's id.
	propID = "$id"
	// content is the content of a concept, a version, a link's source.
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
	// imported marks a version an import wrote; absent on every other.
	propImported = "imported"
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
