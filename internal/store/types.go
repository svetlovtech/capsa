package store

// The types the service and the transports exchange with the store, frozen:
// the names and fields the service already
// used. The `db` tags are inert here — a node's properties are read
// through decode.go — and go when nothing needs them to remember it.
// A time is a time.Time at millisecond precision, UTC: the store keeps
// an instant as an i64 of milliseconds since the epoch (decode.go).

import (
	"encoding/json"
	"slices"
	"time"
)

// VectorDim is the shipped width of an embedding vector — 1024, the default
// model's own — what the provider is asked for when CAPSA_EMBEDDINGS_DIM is
// unset, and what New gives a repository. The width of a store is the
// configured model's (NewDim): the vector index, chunk.embedding, is built at
// it, and a vector of another width is never stored, searched or ranked there.
const VectorDim = 1024

// FirstVectorDim is the width every database had before the width was a
// setting — 1024, the only width there was: the identities recorded there
// carry none (`<model>`, `<model>@v2`), and a vector of no recorded model
// is that wide. The bare identities are kept at it whatever the shipped
// width becomes (VectorDim), so a database stored at it stays valid — a database
// that holds its vectors cannot take a narrower index, and keeps
// CAPSA_EMBEDDINGS_DIM=1024; the unrecorded vector is ranked there, and
// only there. A database stored at 512, while it was the shipped width, keeps
// its index under CAPSA_EMBEDDINGS_DIM=512, and the vectors it recorded
// under the bare names are another identity's there — pending, until
// `capsa index` has made them again.
const FirstVectorDim = 1024

// Bundle is a knowledge base: one OKF bundle. ID is the bundle's uuid, the
// `id` of its node — what a token's restriction and a search's filter name;
// Slug is its name in every concept's key.
type Bundle struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	OKFVersion  string `json:"okf_version"`
	// Settings records how the bundle is indexed (embedding provider, model) and, under `manifest`,
	// what the bundle's last import said of itself: a frontmatter field mapped to an edge kind, the
	// write policy.
	Settings  json.RawMessage `json:"settings"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	// Database is the database of its own the base lives in, in the instance of the home. Empty: the base lives in
	// the home database, as every base does whose row has no name. A name is read from the registry, never made
	// from a slug at a request (store.DatabaseName makes the one a base is given at its making). No answer carries
	// it: a transport names a base by its slug and its id.
	Database string `json:"-"`
}

// BundleWithCount is a bundle with its counts: the concepts under it, the
// chunks of them pending for the configured model, and its edges (ListBundles, one request).
type BundleWithCount struct {
	Bundle
	Concepts int64 `json:"concepts"`
	Pending  int64 `json:"pending_chunks"`
	// Chunks is every chunk under the bundle; Indexed those of them with a
	// vector of the configured identity — the ones not pending for the model
	// (with no model named: the ones with any vector). Chunks - Indexed is
	// what the console's strip shows as «chunks indexed of all».
	Chunks  int64 `json:"chunks"`
	Indexed int64 `json:"indexed"`
	// Links is the bundle's edges: how many links leave its concepts, whoever made the link — what
	// CountLinks counts, and the import reports as edges. A near edge is not a link and is not counted.
	Links int64 `json:"links"`
}

// BundleDatabase is one row of the registry read by its databases (BundleDatabases): a database of the instance —
// "" is the home's — and a base of the caller's in it, the first by slug. The base is the registry's row: a store of
// that database is opened by it, and a log line names it.
type BundleDatabase struct {
	Database string
	Bundle   Bundle
}

// Concept is one stored OKF concept. ID is the concept node's `$id`; BundleID
// its bundle's uuid.
type Concept struct {
	ID             int64
	BundleID       string
	Path           string
	Type           string
	Title          string
	Description    string
	Tags           []string
	Status         string
	StaleAfter     *time.Time
	StaleMalformed bool
	SupersededBy   string
	TrustTier      string
	Frontmatter    []byte
	Body           string
	Content        string
	ContentHash    string
	Version        int
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// Trashed says the concept stands in the trash. Only a write's own read of
	// the stored row sees it: every read skips a concept in the trash, which
	// answers ErrNotFound as an unknown one. A write of its path makes it live
	// again.
	Trashed bool
	// Rank is a Task's place in the board's order — the file's
	// `x-capsa-rank` when it carries an integer (okf.RankKey), and nil when
	// it carries none: the write then gives a new task its `created_at` and
	// leaves a stored one as it is (task_rank.go, taskRankProps). The queue
	// hands out the lowest rank first. A concept of another type
	// carries none.
	Rank *int64
}

// UpsertConceptResult tells what a concept write did.
type UpsertConceptResult struct {
	ID      int64 `json:"id"`
	Changed bool  `json:"changed"`
	Version int   `json:"version"`
	// Created is true when the concept did not exist before the write.
	Created bool `json:"created"`
	// Note is the handoff the write left in the task's journal
	// (WriteOptions.Handoff), as its own request wrote it. nil when the
	// write carried none — and when it changed nothing, which writes no
	// note.
	Note *TaskNote `json:"note,omitempty"`
}

// LinkInput is one OKF link of a concept — link, source, resource,
// superseded_by, depends_on — named by the target's bundle-relative path; a
// target that is not stored is not an edge.
type LinkInput struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// WriteOptions is what a concept write is made conditional on, and what it
// records with itself. The zero value is an unconditional write that records
// nothing here (the import's way): every condition is judged inside the one
// request of the write, so two writers that read the same version cannot
// both pass.
// ConceptWrite is one concept of a list stored in one transaction (UpsertConceptsIn): the concept and the
// options of its own write, as it would carry alone.
type ConceptWrite struct {
	Concept *Concept
	Options WriteOptions
}

type WriteOptions struct {
	// ExpectedVersion, when positive, must be the stored version of the
	// concept — the version the caller had read. A concept at another
	// version is a VersionConflictError; so is one that does not exist yet.
	ExpectedVersion int
	// MustNotExist makes the write a creation only: a concept that is
	// already there refuses it with a VersionConflictError whose Stored is
	// the version it is at, whatever the content.
	MustNotExist bool
	// ExceptLeaseOf is the token a task transition belongs to. While a lease
	// of another token sits on the concept, the write is refused with
	// ErrLeaseHeld — a ran-out one too: only the holder's own token writes,
	// even after its lease ran out. The transition's claim was taken over
	// after its holder last looked. Only a write that changes content is
	// refused: an unchanged one writes nothing.
	ExceptLeaseOf string
	// AnyLeaseRefuses refuses the write while a live lease sits on the
	// concept, whoever holds it: the janitor's rule, and the rule the service
	// gives a writer that carries no token of its own — such a writer holds
	// no lease, so no lease is its own. A lease that ran out does not refuse
	// it: the task is free, as it is to a claim. The two rules are journal
	// 021's pair (lease.go).
	AnyLeaseRefuses bool
	// Imported marks the version the write makes as an import's. The content
	// of the newest marked version is the base the next import decides by
	// (ImportBases): the file alone changed, the store alone changed, or
	// both. Only the import sets it; a version written without it has no
	// such property, and absent reads as false.
	Imported bool

	// Chunks are the concept's new chunks, written in the same request as
	// the concept (nil: only the concept).
	Chunks []ChunkInput
	// Links are the concept's own OKF links by the target's bundle-relative
	// path, resolved inside the request (nil: the links stay as they are).
	Links []LinkInput
	// Audit, when set, is the row the write records with itself, in the same
	// request: a change the feed shows is never without its row, and a row
	// that cannot be written takes the write back with it.
	Audit *AuditRow
	// Asset, when set, is the row of the assets the write stores beside the concept in the same
	// request — the concept must be of the type Asset, and the facts well-formed (AssetInput), or
	// nothing is sent. A creation and a changed write set every fact anew; a write that changes
	// nothing writes no row of it, and the row stands as it was.
	Asset *AssetInput
	// Handoff, when set, is a note written to the task's journal in the same
	// request as the write — a release that says where it stopped, for the
	// next holder. It rides the lane that changed the concept, under its
	// guards (the version, the lease rule) and before the audit row: a
	// refused write writes no note, and a write that changes nothing writes
	// none — the note is written with a version or not at all. The concept
	// must be a stored Task and the write must carry its audit row with the
	// token that notes (the note's actor); anything else, and a text outside
	// the bound of a note, is ErrInvalidTaskNote before anything is sent.
	Handoff string
}

// AuditRow is the row a write records with itself, in the write's own
// request — the change feed reads the audit log, so a write and its row
// commit together or not at all. The detail holds identifiers only. A
// concept write adds created, changed, version (the version after the
// write) and the content hash; Extra adds what the caller knows — which
// section an edit touched, never its text.
type AuditRow struct {
	// TokenID is the calling token's id, "" for none.
	TokenID string
	// Actor is who the row names.
	Actor string
	// Action is the row's action: "concept.put", "task.claim", "bundle.delete", …
	Action string
	// Extra holds identifiers to add to the detail.
	Extra map[string]any
}

// Version is one stored version of a concept.
type Version struct {
	Version     int       `json:"version"`
	Content     string    `json:"content"`
	ContentHash string    `json:"content_hash"`
	Actor       string    `json:"actor"`
	CreatedAt   time.Time `json:"created_at"`
}

// ChunkInput is a chunk to store; its embedding comes later.
type ChunkInput struct {
	Ord     int
	Heading string
	Text    string
}

// PendingChunk is a stored chunk without an embedding, or with one another
// model made.
type PendingChunk struct {
	ConceptID int64
	Ord       int
	// Path is the concept's: what a log line may name when a chunk stays
	// pending — the chunk's text never reaches one.
	Path    string
	Heading string
	Text    string
	// Version is the concept's version the chunk was cut from: the vector
	// is stored under it, and only while it is still the concept's.
	Version int
	// Title is the concept's: the embedding recipe v2 puts it before the
	// chunk's text (Service.chunkInput), so the listing carries it.
	Title string
	// OtherWidth says the chunk carries a vector at a width other than the
	// store's: a change of the width under one model. The listing says it of
	// its own rows alone, and the pass counts the ones it makes again.
	OtherWidth bool
}

// ChunkKey is a chunk's place in the listing of pending chunks: its
// concept and its ordinal there.
type ChunkKey struct {
	ConceptID int64
	Ord       int
}

// Neighbor is a concept one edge away: its path, its title and its type as the store holds them, the kind
// of the link and whether the link leaves the concept (Out) or reaches it.
type Neighbor struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Type  string `json:"type"`
	Kind  string `json:"kind"`
	Out   bool   `json:"out"`
}

// LinkDirection names which of a concept's links a page holds: those that leave it, those that reach
// it, or both.
type LinkDirection string

const (
	LinksOut  LinkDirection = "out"
	LinksIn   LinkDirection = "in"
	LinksBoth LinkDirection = "both"
)

// LinkPos is where a page of a concept's links stopped: the way, the kind and the path of its last
// link. The next page starts after it, in the order of the links.
type LinkPos struct {
	Out  bool
	Kind string
	Path string
}

// ConceptContent is a concept's identity plus its whole file, what the
// service needs to recompute the links of a bundle.
type ConceptContent struct {
	ID      int64
	Path    string
	Content string
	// Rank is a Task's place in the board's order — what an export
	// writes back as `x-capsa-rank`; nil for a concept that is not a task.
	Rank *int64
	// Version and UpdatedAt are the concept's as the listing read them: what a review answers for a candidate
	// of the lint made over this listing — the version that was linted, and the time its age counts from.
	Version   int
	UpdatedAt time.Time
}

// Filter narrows a search.
// PathRow is a concept the listing by a filter names: its path, the version it stands at, its status and its type.
type PathRow struct {
	Path    string
	Version int
	Status  string
	Type    string
}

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

// Hit is one chunk a search returned.
type Hit struct {
	ConceptID      int64
	BundleID       string
	BundleSlug     string
	Path           string
	Type           string
	Title          string
	Description    string
	Status         string
	TrustTier      string
	StaleAfter     *time.Time
	StaleMalformed bool
	Ord            int
	Heading        string
	Text           string
	Version        int
	// Score is the cosine similarity for a vector search and the BM25 score
	// for a word search (SearchFTS); the two are not comparable.
	Score float32
	// EmbeddingModel is the model recorded with the chunk's vector — "" for
	// a chunk with no vector and for one made before the model was kept.
	// The vector itself is never read here.
	EmbeddingModel string
	// BodyHead is the body's first BodyHeadRunes runes as the row keeps it: what the service shows in place of a
	// description the frontmatter has none of. It is content — never answered, never written, never a line of a
	// log — and the service clears it before the row leaves.
	BodyHead string `json:"-"`
}

// StaleAt says the hit's concept is stale at now: its `stale_after` is
// malformed, or has passed.
func (h *Hit) StaleAt(now time.Time) bool {
	return staleAt(h.StaleAfter, h.StaleMalformed, now)
}

// staleAt is the one rule of the two StaleAt: a malformed `stale_after`, or
// one that has passed.
func staleAt(after *time.Time, malformed bool, now time.Time) bool {
	return malformed || (after != nil && !now.Before(*after))
}

// AuditEntry is one audit row. ID is the row's `seq`, the number the audit
// counter gave it: distinct, without a gap, in commit order.
type AuditEntry struct {
	ID        int64           `json:"id"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	Path      string          `json:"path"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt time.Time       `json:"created_at"`
}

// Change is one thing that happened to the knowledge: a row of the audit
// log among the actions the feed shows. The feed never opens content: a
// row's identifiers and its version, nothing more.
type Change struct {
	// Cursor is the audit row's seq: monotonic, and the cursor a client
	// resumes after.
	Cursor int64 `json:"cursor"`
	// At is when the change was written.
	At time.Time `json:"at"`
	// Kind is the action: concept.put, concept.edit, concept.deprecate,
	// concept.delete, concept.restore, file.put, asset.upsert, file.fetch, connection.create, connection.update,
	// connection.delete, connection.sync, task.create, task.claim, task.complete, task.fail,
	// task.release, task.lease_soon, bundle.import, bundle.delete, bundle.migrate,
	// plugin.enable, plugin.disable —
	// and, for a row of a past build only, skill.put, skill.replace_files
	// and bundle.import_skills (names no write records any more).
	Kind string `json:"kind"`
	// Actor is whose write it was — a token's name, an identifier, never
	// content — so that a client can skip its own. Empty for a row that
	// names nobody.
	Actor string `json:"actor,omitempty"`
	// TokenID is the id of the token whose write it was, beside its name:
	// two tokens of one name are told apart by it. Empty for a row that
	// carries none.
	TokenID string `json:"token_id,omitempty"`
	// Bundle is the bundle's slug — of a deleted bundle, the slug its row
	// carries.
	Bundle string `json:"bundle"`
	// Path is the concept's path — of a deleted concept too; empty for a
	// change of a whole bundle (its import, its deletion).
	Path string `json:"path,omitempty"`
	// Version is the concept's version after the change; for a delete, the
	// version it had; 0 for a bundle-wide change.
	Version int `json:"version,omitempty"`
	// Log is the database a row of a page over several logs was read from —
	// "" the home's log. A page over several logs alone writes it, so over
	// one log a row is as it always was.
	Log string `json:"log,omitempty"`
}

// QueryLogEntry is one logged search. Hits are the keys (`slug/path`) of the
// concepts it answered, in the answer's order — identifiers, never a text —
// and are absent on a row that keeps none; TokenID and Bundle are absent
// when no token asked and when every bundle was searched.
type QueryLogEntry struct {
	ID        int64     `json:"id"`
	Tool      string    `json:"tool"`
	Query     string    `json:"query"`
	Mode      string    `json:"mode"`
	LatencyMs int       `json:"latency_ms"`
	Results   int       `json:"results"`
	TopScore  *float32  `json:"top_score"`
	CreatedAt time.Time `json:"created_at"`
	TokenID   string    `json:"token_id,omitempty"`
	Bundle    string    `json:"bundle,omitempty"`
	Hits      []string  `json:"hits,omitempty"`
}

// QueryStats aggregates the query log: calls, vector/fts split, latency and
// result count averages, per tool. It answers "do the agents use it?".
type QueryStats struct {
	Tool         string     `json:"tool"`
	Calls        int64      `json:"calls"`
	VectorCalls  int64      `json:"vector_calls"`
	AvgLatencyMs float64    `json:"avg_latency_ms"`
	AvgResults   float64    `json:"avg_results"`
	LastUsedAt   *time.Time `json:"last_used_at"`
}

// Scopes a token can carry.
const (
	ScopeRead  = "read"  // memory_search, memory_get, memory_list
	ScopeWrite = "write" // memory_store, memory_deprecate, memory_edit
	ScopeAdmin = "admin" // the admin API: tokens, bundles, logs
)

// The scope `skills` left with the Skill feature (CHANGELOG, «Removed»). A
// token whose stored scopes carry it — of a past build — still authenticates,
// and its other scopes hold: the gate asks of a token a scope that exists,
// and a name that matches none is never asked for. A token created with it is
// refused by name (service.ErrInvalidScope).

// Token is an agent's bearer token. The plaintext exists only at creation.
// BundleIDs is nil for every bundle — and AllBundles is read from that.
type Token struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// TokenHash is never serialized: it is what an attacker would need to
	// forge a token, and no API has a reason to show it.
	TokenHash string   `json:"-"`
	Prefix    string   `json:"prefix"`
	Scopes    []string `json:"scopes"`
	// BundleIDs restricts the token to these bundles; nil means all of them.
	BundleIDs  []string `json:"bundle_ids,omitempty"`
	AllBundles bool     `json:"all_bundles"`
	// ToolGroups is the token's own tool groups (`token create --tools`): the
	// catalog it is shown is the installation's groups met with these. Nil —
	// the property is absent, as on every token made before it was recorded —
	// is the installation's groups (CAPSA_TOOLS): nothing changes for it.
	ToolGroups []string   `json:"tool_groups,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	// ExpiresAt is when the token's life ended. Nil — the property is absent,
	// as on every token made before it was recorded — is no expiry: the token
	// lives until it is revoked.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Called is what a revoked token was named. The revoke writes it and
	// makes the node's name a form no create accepts, so the name is free
	// again. It is absent on a live token and on a token revoked before it
	// was kept: that one is named as it was called.
	Called string `json:"called,omitempty"`
	// UserID is the account a token is made for. Empty — the absence of the property, as on every token
	// made before it was recorded — is the installation's token: bound to no account and cut by none.
	UserID string `json:"user_id,omitempty"`
	// UserLogin is the login of the token's account, as a read of the store answers it: by the hash and in
	// the listing. Empty on the installation's token.
	UserLogin string `json:"user_login,omitempty"`
	// Account is what the token's account holds where the token was read: the one read of a request selects
	// it with the row, and the service cuts the token's rights by it. Nil on the installation's token and on
	// every read but that one. Never serialized: a transport answers what it is admitted to, never this.
	Account *TokenAccount `json:"-"`
	// Webhook is the token's webhook as every answer shows it — nil, the property absent as on every token made
	// before it was recorded, when the token names none. The address's host alone and the delivery's state: never
	// the address whole, never the secret.
	Webhook *TokenWebhook `json:"webhook,omitempty"`
	// The webhook's own columns, as the row holds them. Never serialized: a transport answers Webhook alone, and
	// the secret is the service's to show once.
	WebhookURL           string     `json:"-"`
	WebhookSecret        string     `json:"-"`
	WebhookCursor        *int64     `json:"-"`
	WebhookAttempts      int        `json:"-"`
	WebhookNextAttemptAt *time.Time `json:"-"`
	WebhookLastStatus    *int       `json:"-"`
	WebhookFailingSince  *time.Time `json:"-"`
	WebhookGivenUp       int64      `json:"-"`
	// WebhookCursors is the token's webhook on every log beside the home's — the cursor and the per-change state of
	// each base that lives in a database of its own. Read by WebhookDue alone, for the worker's pass: the home's feed is
	// never among them, its state is the columns above. Never serialized.
	WebhookCursors []WebhookCursor `json:"-"`
}

// WebhookCursor is a token's webhook on one log beside the home's: the delivery's cursor and its per-change state on
// the log of a base that lives in a database of its own (CAPSA_DATABASE_PER_BASE=on), in a row of the home's. Database
// is the log's name, as the registry gives it. The columns mean what the token's own do, for that log alone: a
// backoff on one log holds no other.
type WebhookCursor struct {
	TokenID       string     `json:"-"`
	Database      string     `json:"-"`
	Cursor        *int64     `json:"-"`
	Attempts      int        `json:"-"`
	NextAttemptAt *time.Time `json:"-"`
	LastStatus    *int       `json:"-"`
	FailingSince  *time.Time `json:"-"`
	GivenUp       int64      `json:"-"`
}

// TokenWebhook is a token's webhook as every answer shows it: the host of its address alone, whether a signing
// secret stands beside it, and the delivery's state — the changes waiting after the cursor, the last status the
// receiver answered, since when the delivery fails and how many changes were given up. A view never answers more
// of a webhook than this.
type TokenWebhook struct {
	Host         string     `json:"host"`
	Secret       bool       `json:"secret"`
	Pending      int64      `json:"pending"`
	LastStatus   *int       `json:"last_status,omitempty"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
	GivenUp      int64      `json:"given_up"`
}

// HasWebhook says whether the token names a webhook: an address stands on its row.
func (t *Token) HasWebhook() bool { return t.WebhookURL != "" }

// TokenAccount is the account a token is made for, as the one read of a request finds it: the role, whether it
// is disabled, and the grants as they stand there — each with the base's id and slug, the level and the tool
// groups. The service cuts a token's rights by it at the request; no transport answers it. Grants is nil —
// never an empty list — where the account holds no base: an empty list is every bundle, and is never one.
type TokenAccount struct {
	Role     string
	Disabled bool
	Grants   []Grant
}

// DisplayName is the name to show: what a revoked token was called, and the
// name itself of every other token.
func (t *Token) DisplayName() string {
	if t.Called != "" {
		return t.Called
	}
	return t.Name
}

// HasScope reports whether the token carries the scope.
func (t *Token) HasScope(scope string) bool { return slices.Contains(t.Scopes, scope) }

// Active reports whether the token may be used.
func (t *Token) Active() bool { return t.RevokedAt == nil }

// Expired reports whether the token's moment has passed at now, the clock of
// whoever asks: a token with no expiry never did.
func (t *Token) Expired(now time.Time) bool { return t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) }

// AllowsBundle reports whether the token may touch the bundle.
func (t *Token) AllowsBundle(bundleID string) bool {
	return len(t.BundleIDs) == 0 || slices.Contains(t.BundleIDs, bundleID)
}

// TaskLease is who holds a task and until when: the four properties of the
// lease on the task's own node — and the three that name where the holder
// works from (Claimant). An empty one is unknown: the property is absent on
// the node.
type TaskLease struct {
	ConceptID int64
	TokenID   string
	Holder    string
	// Session, Harness and Machine identify the holder's session, harness
	// and machine when a source named them: identifiers shown in listings,
	// never content (rule 1).
	Session    string
	Harness    string
	Machine    string
	ClaimedAt  time.Time
	LeaseUntil time.Time
	// Live reports whether the lease had not run out when it was read.
	Live bool
	// Announced says the janitor announced this lease as about to run out (task.lease_soon): the stamp on the
	// row. A renewal clears it; the page words it, never its own clock.
	Announced bool
}

// ClaimedTaskRow is a lease with what the claim's status write is made
// conditional on: the task's path and its version at the claim.
type ClaimedTaskRow struct {
	TaskLease
	Path string
	// Version is the task's version when the lease was taken.
	Version int
	// Notes is the head of the task's journal as the claim's own request
	// read it back: the newest notes, at most ClaimNotes, newest first —
	// nil when the task has none (the task journal, task_notes.go).
	Notes []TaskNote
}

// StaleTask is an in_progress task whose lease the janitor took away: no
// lease, or one that ran out. The service writes the status back to open
// through the ordinary write path, which is why this carries what identifies
// the task and nothing of its content.
type StaleTask struct {
	ConceptID int64
	BundleID  string
	Slug      string
	Path      string
	// Holder is the name that lost the lease, "" when there was no lease.
	Holder string
}

// AnnouncedLease is a live lease the janitor announced — a third of its length or less left, once: what the
// feed's row task.lease_soon carries, identifiers alone. The stamp and the row are one request in the store.
type AnnouncedLease struct {
	ConceptID int64
	BundleID  string
	Slug      string
	Path      string
	Holder    string
	// LeaseUntil is when the lease runs out; SecondsLeft what stood of it at the announcement; Third the
	// bound it crossed — a third of the lease's length, in seconds: the one the service passed, or the less
	// the row showed of a lease made under a shorter setting.
	LeaseUntil  time.Time
	SecondsLeft int64
	Third       int64
}

// TypedQuery selects the concepts of one type for the task listing, in
// path order.
type TypedQuery struct {
	// Prefix is a path prefix ("" is the whole bundle).
	Prefix string
	// Statuses are the raw status values to list; nil lists every status.
	Statuses []string
	// After lists the paths after it: the cursor of a previous page.
	After string
	// Limit caps the page (0 and less: 50).
	Limit int
}

// TypedConcept is a concept of one type as the task listing reads it: the
// structural columns, the opened title and description, and the opened
// frontmatter. Not-current concepts are
// included on purpose: a task's status is its lifecycle, not its currency,
// and the default listing (ListConcepts) is where that rule lives.
type TypedConcept struct {
	ID          int64
	Path        string
	Type        string
	Title       string
	Description string
	Status      string
	Version     int
	UpdatedAt   time.Time
	Frontmatter []byte
	// Rank is a Task's place in the board's order; nil for a concept
	// of another type and for a task written before the rank existed.
	Rank *int64
}

// DependencyEdge is one depends_on edge with the status of its target: what
// tells a blocked task from a ready one.
type DependencyEdge struct {
	SrcPath   string
	DstPath   string
	DstStatus string
}
