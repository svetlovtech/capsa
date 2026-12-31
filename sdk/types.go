package sdk

import (
	"context"
	"encoding/json"
	"math"
	"time"
)

// The types that cross the boundary are defined here, once. Where the store's
// type is the same whole, the store re-exports this one through a type alias
// and no caller is edited; where the store's carries more than a plugin may
// see, the store keeps its own and the service converts. A type that crosses
// is grown, never reshaped (docs/plugins-contract.md §2.3): a field is added
// and never removed or retyped, and its meaning never changes under its name.

// Caller is what a plugin may read of the caller — the token's id and name,
// its scopes and its bundle restriction — and never a secret. A door makes it
// from the token it authenticated, and a plugin hands it back as it came.
type Caller struct {
	// ID is the calling token's id, "" for none.
	ID string
	// Name is the token's name: the audit row's actor.
	Name string
	// Scopes are the token's scopes: read, write, admin.
	Scopes []string
	// BundleIDs restricts the caller to these bundles; nil means all of them.
	BundleIDs []string
}

// Bundle is a knowledge base as a plugin sees it: the id a token's
// restriction and a write name, and the slug every door names it by.
type Bundle struct {
	ID          string
	Slug        string
	Title       string
	Description string
	OKFVersion  string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Filter is what a search and a listing keep: the rows a read asks of the store. A plugin narrows the filter
// the Host hands it and never widens it — BundleIDs are the token's alone.
type Filter struct {
	// BundleID limits to one bundle ("" = every bundle).
	BundleID string
	// Type limits to one concept type ("" = any).
	Type string
	// Tags limits to concepts carrying at least one of the tags.
	Tags []string
	// TagsAll makes Tags keep only the concepts that carry every tag of the
	// list; false (the zero) keeps those that carry any one of them. With no
	// tag named, neither way filters.
	TagsAll bool
	// IncludeNotCurrent also returns deprecated concepts and concepts of an
	// unknown status; current knowledge is draft and stable (OKF §5.4).
	IncludeNotCurrent bool
	// IncludeNotCurrentTypes also keeps the types that are never current knowledge — the Task of the
	// core's rule — among the candidates. A direct read of one named document admits the type the
	// concept's own read admitted; the searches keep the exclusion wherever this is not set, and a
	// filter that names such a type with it unset keeps nothing.
	IncludeNotCurrentTypes bool
	// Statuses limits to the concepts whose status is one of them; nil names none, and the
	// currency rule alone holds. The listing by a filter asks it, under IncludeNotCurrent,
	// for the concepts a status stands at — the deprecated ones a retirement counts.
	Statuses []string
	// BundleIDs limits to these bundles regardless of BundleID: the bundle
	// restriction of the calling token, which must hold in every search mode
	// whether or not the request names a bundle. nil means no restriction.
	BundleIDs []string
	// EmbeddingModel is the model the query vector was made with: a chunk
	// whose vector another model made is never mixed into the ranking. A
	// vector of no recorded model — made before the identity was kept — is a
	// candidate for every model: the mixing this prevents is a vector of
	// another known model, and in the common case an unrecorded one is the
	// very model still configured. It is ranked, and pending: the worker and
	// `capsa index` make it again with the model recorded. The vector search
	// requires a model; the full-text search leaves it empty (no
	// restriction: a chunk waiting for its vector is still found by its words).
	EmbeddingModel string
	// PathPrefix limits to the concepts whose path starts with it ("" — any).
	PathPrefix string
	// PathExact limits to the one concept whose path is it: a read of one named document. It stands
	// before the ranking, so a limit is never spent on a sibling a prefix admits (`notes/ab` beside
	// `notes/a`). The zero is no filter.
	PathExact string
	// Stale keeps the stale concepts (StaleOnly), the rest (StaleExclude) or
	// both (StaleAny, the zero). Staleness is under no index: a read applies
	// it to the candidates it has, by Hit.StaleAt.
	Stale StaleFilter
	// CreatedAfter and CreatedBefore keep the concepts whose first write in
	// the store (`created_at`) is at or after the one and at or before the
	// other; the zero leaves that side open. A concept outside is never a
	// candidate: both searches compare the time before the ranking.
	CreatedAfter  time.Time
	CreatedBefore time.Time
	// UpdatedAfter and UpdatedBefore keep the concepts whose last write in
	// the store (`updated_at`) is at or after the one and at or before the
	// other; the zero leaves that side open. The same two shapes of time and
	// the same bounds as the created range: a last change is not a document's
	// own date, and a concept outside is never a candidate.
	UpdatedAfter  time.Time
	UpdatedBefore time.Time
	// ExcludePathPrefixes keeps out the concepts whose path starts with any one of them; with PathPrefix
	// both hold — inside the one and outside the others. nil excludes nothing.
	ExcludePathPrefixes []string
	// Source keeps the concepts with a `sources` entry whose `resource` starts with it, as PathPrefix
	// stands to a path — an exact resource is a prefix of itself ("" — every source). A concept with no
	// entry is outside when it is named.
	Source string
	// GeneratedAfter and GeneratedBefore keep the concepts whose frontmatter carries `generated.at` at or
	// after the one and at or before the other: the document's own date, never the store's time of a
	// write. The zero leaves that side open. A concept without the stamp, or with one that is not a time,
	// is outside a range that names a side.
	GeneratedAfter  time.Time
	GeneratedBefore time.Time
	// Where keeps the concepts whose frontmatter carries every named key with
	// the value as its scalar text — a string, a number or a boolean: a key
	// that is absent, or whose stored value is an array, an object or a null,
	// never equals. An empty map is no filter.
	Where map[string]string
}

// StaleFilter is what a read keeps of the stale concepts.
type StaleFilter string

const (
	StaleAny     StaleFilter = ""
	StaleOnly    StaleFilter = "only"
	StaleExclude StaleFilter = "exclude"
	// StaleNamedAny is StaleAny as a client writes it.
	StaleNamedAny StaleFilter = "any"
)

// None says the filter keeps every concept, stale or not.
func (s StaleFilter) None() bool { return s == StaleAny || s == StaleNamedAny }

// Valid says the filter is one of the three.
func (s StaleFilter) Valid() bool {
	return s.None() || s == StaleOnly || s == StaleExclude
}

// WriteOptions is what a plugin's write is made conditional on, and what it
// records with itself. The zero value is a write with no condition of the
// caller's: the service's own — conditional on the version its read saw, and
// made again when another writer's landed first.
type WriteOptions struct {
	// ExpectedVersion, when positive, must be the stored version of the
	// concept — the version the caller had read. A concept at another
	// version is refused; so is one that does not exist yet.
	ExpectedVersion int
	// MustNotExist makes the write a creation only: a concept that is
	// already there refuses it, whatever the content.
	MustNotExist bool
	// ExceptLeaseOf is the token a leased type's transition belongs to. While
	// a lease of another token sits on the concept, the write is refused — a
	// ran-out one too: only the holder's own token writes. Only a write that
	// changes content is refused: an unchanged one writes nothing.
	ExceptLeaseOf string
	// AnyLeaseRefuses refuses the write while a live lease sits on the
	// concept, whoever holds it. A lease that ran out does not refuse it.
	AnyLeaseRefuses bool
	// Handoff, when set, is a note written to a leased type's journal in the
	// same request as the write: a release that says where it stopped, for
	// the next holder. A refused write writes no note.
	Handoff string
	// Audit, when set, is the row the write records with itself, in the same
	// request: the action and the identifiers it adds. The actor and the
	// token are the caller's. Without it the write is recorded as a put.
	Audit *AuditRow
}

// WriteResult tells what a write did.
type WriteResult struct {
	// ID is the concept's.
	ID int64
	// Changed says whether the write changed the stored concept.
	Changed bool
	// Version is the concept's version after the write.
	Version int
	// Created is true when the concept did not exist before the write.
	Created bool
}

// Detail holds the identifiers an audit row adds to its own: names, counts
// and versions — never the text of a concept, a query or a token.
type Detail map[string]any

// AuditRow is the row a plugin's write or run records: what it did, and the
// identifiers it adds. The calling token and its actor are the core's to
// write, from the Caller.
type AuditRow struct {
	// Action is the row's action: "concept.put" unless the plugin says another.
	Action string
	// Extra holds identifiers to add to the detail.
	Extra Detail
}

// EmbedKind says which side of a search a text is on: a query, or a document —
// a concept's chunk.
type EmbedKind string

// The two kinds of a text.
const (
	EmbedQuery    EmbedKind = "query"
	EmbedDocument EmbedKind = "document"
)

// Embedder turns texts into vectors of one model's. A plugin uses it for its
// own texts; the chunks of a concept are the core's to embed.
type Embedder interface {
	// Embed makes a vector for each text, in order.
	Embed(ctx context.Context, texts []string, kind EmbedKind) ([][]float32, error)
	// Dim is the width of every vector.
	Dim() int
	// Name identifies the provider and its model.
	Name() string
}

// BudgetBytes is the byte budget an answer stands under when none is
// configured: the size of its JSON encoding. A door configured otherwise
// hands its own to the service.
const BudgetBytes = 32 << 10

// JSONBytes is the size of v as the JSON an answer carries: the measure of
// the budget, because encoding grows a text.
func JSONBytes(v any) int {
	raw, err := json.Marshal(v)
	if err != nil {
		// An answer that does not encode fits nothing: the largest size there is, over every budget
		// a configuration permits.
		return math.MaxInt
	}
	return len(raw)
}

// FitsBudget says whether v stands under a byte budget — the size of its JSON encoding against
// the budget. A value that does not encode fits nothing, whatever the budget: the refusal is
// the encoding's own, never a size compared, so a budget of math.MaxInt — which a configuration
// permits — refuses it too.
func FitsBudget(v any, budget int) bool {
	raw, err := json.Marshal(v)
	return err == nil && len(raw) <= budget
}
