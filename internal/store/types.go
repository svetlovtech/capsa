package store

// The types the service and the transports exchange with the store, frozen
// for the port's parallel round: the names and fields the service already
// used. The `db` tags are inert here — a node's properties are read
// through decode.go — and go when nothing needs them to remember it.
// A time is a time.Time at millisecond precision, UTC: the graph keeps
// an instant as an i64 of milliseconds since the epoch (decode.go).

import (
	"encoding/json"
	"math"
	"slices"
	"time"
)

// VectorDim is the shipped width of an embedding vector — 1024, what the
// provider is asked for when CAPSA_EMBEDDINGS_DIM is unset, and what New
// gives a repository. The width of a graph is the configured model's
// (NewDim): the two vector indexes, chunk.embedding and episode.embedding,
// are built at it, and a vector of another width is never stored, searched
// or ranked there.
const VectorDim = 1024

// validVector reports whether v can be stored and compared at the width dim:
// exactly that wide, finite components, not all zero (a zero vector has no
// cosine). A store without a width (0: no provider) takes no vector.
func validVector(v []float32, dim int) bool {
	if len(v) != dim || dim <= 0 {
		return false
	}
	var norm float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		norm += float64(x) * float64(x)
	}
	return norm > 0
}

// Bundle is a knowledge base: one OKF bundle. ID is the bundle's uuid, the
// `id` of its node — what a token's restriction and a search's filter name;
// Slug is its name in every concept's key.
type Bundle struct {
	ID          string `db:"id" json:"id"`
	Slug        string `db:"slug" json:"slug"`
	Title       string `db:"title" json:"title"`
	Description string `db:"description" json:"description"`
	OKFVersion  string `db:"okf_version" json:"okf_version"`
	// Settings records how the bundle is indexed (embedding provider, model).
	Settings  json.RawMessage `db:"settings" json:"settings"`
	CreatedAt time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt time.Time       `db:"updated_at" json:"updated_at"`
}

// BundleWithCount is a bundle with its number of concepts.
type BundleWithCount struct {
	Bundle
	Concepts int64 `db:"concepts" json:"concepts"`
}

// Concept is one stored OKF concept. ID is the concept node's `$id`; BundleID
// its bundle's uuid.
type Concept struct {
	ID             int64      `db:"id"`
	BundleID       string     `db:"bundle_id"`
	Path           string     `db:"path"`
	Type           string     `db:"type"`
	Title          string     `db:"title"`
	Description    string     `db:"description"`
	Tags           []string   `db:"tags"`
	Status         string     `db:"status"`
	StaleAfter     *time.Time `db:"stale_after"`
	StaleMalformed bool       `db:"stale_malformed"`
	SupersededBy   string     `db:"superseded_by"`
	TrustTier      string     `db:"trust_tier"`
	Frontmatter    []byte     `db:"frontmatter"`
	Body           string     `db:"body"`
	Content        string     `db:"content"`
	ContentHash    string     `db:"content_hash"`
	Version        int        `db:"version"`
	CreatedBy      string     `db:"created_by"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	// Rank is a Task's place in the board's order — the file's
	// `x-capsa-rank` when it carries an integer (okf.RankKey), and nil when
	// it carries none: the write then gives a new task its `created_at` and
	// leaves a stored one as it is (tasks.go, taskRankProps). The queue
	// hands out the lowest rank first (P3g). A concept of another type
	// carries none.
	Rank *int64 `db:"rank"`
}

// UpsertConceptResult tells what a concept write did.
type UpsertConceptResult struct {
	ID      int64 `json:"id"`
	Changed bool  `json:"changed"`
	Version int   `json:"version"`
	// Created is true when the concept did not exist before the write.
	Created bool `json:"created"`
	// Files says what the replacement of the skill's files did, as the
	// request itself answers it: nil when the write carried no files.
	Files *SkillsAudit `json:"files,omitempty"`
}

// SkillsAudit is what a replacement of a skill's files did — the counts the
// audit row `skill.replace_files` carries, read from the request and never
// from the read before it.
type SkillsAudit struct {
	// Written is how many files the write stored.
	Written int `json:"written"`
	// Removed are the paths of the files that were there and are gone, in
	// path order.
	Removed []string `json:"removed,omitempty"`
}

// LinkInput is one OKF link of a concept — link, source, resource,
// superseded_by, depends_on — named by the target's bundle-relative path; a
// target that is not stored is not an edge.
type LinkInput struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// SkillFileSet is a skill's files as a write carries them: they replace the
// skill's files in the same request as the skill. An empty set removes every
// file.
type SkillFileSet struct {
	Files []SkillFileInput `json:"files"`
}

// WriteOptions is what a concept write is made conditional on, and what it
// records with itself. The zero value is an unconditional write that records
// nothing here (the import's way): every condition is judged inside the one
// request of the write, so two writers that read the same version cannot
// both pass.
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

	// Chunks are the concept's new chunks, written in the same request as
	// the concept (nil: only the concept).
	Chunks []ChunkInput
	// Links are the concept's own OKF links by the target's bundle-relative
	// path, resolved inside the request (nil: the links stay as they are).
	Links []LinkInput
	// DerivedFrom are the episodes an agent's write cites: a CITES edge from
	// each to the concept is written in the same request and the old ones
	// are replaced (nil: the edges stay as they are).
	DerivedFrom []int64
	// Files, when not nil, replaces the skill's files in the same request
	// (nil: they stay).
	Files *SkillFileSet
	// Audit, when set, is the row the write records with itself, in the same
	// request: a change the feed shows is never without its row, and a row
	// that cannot be written takes the write back with it.
	Audit *AuditRow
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
	Version     int       `db:"version" json:"version"`
	Content     string    `db:"content" json:"content"`
	ContentHash string    `db:"content_hash" json:"content_hash"`
	Actor       string    `db:"actor" json:"actor"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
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
	ConceptID int64 `db:"concept_id"`
	Ord       int   `db:"ord"`
	// Path is the concept's: what a log line may name when a chunk stays
	// pending — the chunk's text never reaches one.
	Path    string `db:"path"`
	Heading string `db:"heading"`
	Text    string `db:"text"`
	// Version is the concept's version the chunk was cut from: the vector
	// is stored under it, and only while it is still the concept's.
	Version int `db:"version"`
	// Title is the concept's: the embedding recipe v2 puts it before the
	// chunk's text (Service.chunkInput), so the listing carries it.
	Title string `db:"title"`
}

// ChunkKey is a chunk's place in the listing of pending chunks: its
// concept and its ordinal there.
type ChunkKey struct {
	ConceptID int64
	Ord       int
}

// EdgeInput is a bundle-graph edge between two concepts, by path: the old
// store's shape, still named by the service until the wiring step. A write
// carries its links as LinkInput.
type EdgeInput struct {
	Src  string
	Dst  string
	Kind string
}

// Neighbor is a concept one edge away.
type Neighbor struct {
	Path string `db:"path" json:"path"`
	Kind string `db:"kind" json:"kind"`
	Out  bool   `db:"out" json:"out"`
}

// Episode is one remembered episode of a bundle, as a listing shows it.
type Episode struct {
	ID         int64     `db:"id" json:"id"`
	Content    string    `db:"content" json:"content"`
	Actor      string    `db:"actor" json:"actor"`
	HappenedAt time.Time `db:"happened_at" json:"happened_at"`
}

// ConceptContent is a concept's identity plus its whole file, what the
// service needs to recompute the links of a bundle.
type ConceptContent struct {
	ID      int64  `db:"id"`
	Path    string `db:"path"`
	Content string `db:"content"`
	// Rank is a Task's place in the board's order (P3g) — what an export
	// writes back as `x-capsa-rank`; nil for a concept that is not a task.
	Rank *int64 `db:"rank"`
}

// Filter narrows a search.
type Filter struct {
	// BundleID limits to one bundle ("" = every bundle).
	BundleID string
	// Type limits to one concept type ("" = any).
	Type string
	// Tags limits to concepts carrying at least one of the tags.
	Tags []string
	// IncludeNotCurrent also returns deprecated concepts and concepts of an
	// unknown status; current knowledge is draft and stable (OKF §5.4).
	IncludeNotCurrent bool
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
}

// Hit is one chunk a search returned.
type Hit struct {
	ConceptID      int64      `db:"concept_id"`
	BundleID       string     `db:"bundle_id"`
	BundleSlug     string     `db:"bundle_slug"`
	Path           string     `db:"path"`
	Type           string     `db:"type"`
	Title          string     `db:"title"`
	Description    string     `db:"description"`
	Status         string     `db:"status"`
	TrustTier      string     `db:"trust_tier"`
	StaleAfter     *time.Time `db:"stale_after"`
	StaleMalformed bool       `db:"stale_malformed"`
	Ord            int        `db:"ord"`
	Heading        string     `db:"heading"`
	Text           string     `db:"text"`
	Version        int        `db:"version"`
	// Score is the cosine similarity for a vector search and the BM25 score
	// for a word search (SearchFTS); the two are not comparable.
	Score float32 `db:"score"`
}

// AuditEntry is one audit row. ID is the row's `seq`, the number the audit
// counter gave it: distinct, without a gap, in commit order.
type AuditEntry struct {
	ID        int64           `db:"id" json:"id"`
	Actor     string          `db:"actor" json:"actor"`
	Action    string          `db:"action" json:"action"`
	Path      string          `db:"path" json:"path"`
	Detail    json.RawMessage `db:"detail" json:"detail"`
	CreatedAt time.Time       `db:"created_at" json:"created_at"`
}

// Change is one thing that happened to the knowledge: a row of the audit
// log among the actions the feed shows. The feed never opens content: a
// row's identifiers and its version, nothing more.
type Change struct {
	// Cursor is the audit row's seq: monotonic, and the cursor a client
	// resumes after.
	Cursor int64 `db:"cursor" json:"cursor"`
	// At is when the change was written.
	At time.Time `db:"at" json:"at"`
	// Kind is the action: concept.put, concept.edit, concept.deprecate,
	// concept.delete, task.create, task.claim, task.complete, task.fail,
	// task.release, skill.put, skill.replace_files, bundle.import,
	// bundle.import_skills, bundle.delete, episode.consolidate.
	Kind string `db:"kind" json:"kind"`
	// Actor is whose write it was — a token's name, an identifier, never
	// content — so that a client can skip its own. Empty for a row that
	// names nobody.
	Actor string `db:"actor" json:"actor,omitempty"`
	// Bundle is the bundle's slug — of a deleted bundle, the slug its row
	// carries.
	Bundle string `db:"bundle" json:"bundle"`
	// Path is the concept's path — of a deleted concept too; empty for a
	// change of a whole bundle (its import, its deletion).
	Path string `db:"path" json:"path,omitempty"`
	// Version is the concept's version after the change; for a delete, the
	// version it had; 0 for a bundle-wide change.
	Version int `db:"version" json:"version,omitempty"`
}

// QueryLogEntry is one logged search.
type QueryLogEntry struct {
	ID        int64     `db:"id" json:"id"`
	Tool      string    `db:"tool" json:"tool"`
	Query     string    `db:"query" json:"query"`
	Mode      string    `db:"mode" json:"mode"`
	LatencyMs int       `db:"latency_ms" json:"latency_ms"`
	Results   int       `db:"results" json:"results"`
	TopScore  *float32  `db:"top_score" json:"top_score"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// QueryStats aggregates the query log: calls, vector/fts split, latency and
// result count averages, per tool. It answers "do the agents use it?".
type QueryStats struct {
	Tool         string     `db:"tool" json:"tool"`
	Calls        int64      `db:"calls" json:"calls"`
	VectorCalls  int64      `db:"vector_calls" json:"vector_calls"`
	AvgLatencyMs float64    `db:"avg_latency_ms" json:"avg_latency_ms"`
	AvgResults   float64    `db:"avg_results" json:"avg_results"`
	LastUsedAt   *time.Time `db:"last_used_at" json:"last_used_at"`
}

// Scopes a token can carry.
const (
	ScopeRead  = "read"  // memory_search, memory_get, memory_list
	ScopeWrite = "write" // memory_put, memory_remember, memory_deprecate
	ScopeAdmin = "admin" // the admin API: tokens, bundles, logs
	// ScopeSkills writes concepts of type Skill — the text an agent runs
	// under. It is a write scope of its own: `write` alone does not change
	// a skill, `skills` alone does not change anything else, and `admin`
	// does not imply it.
	ScopeSkills = "skills"
)

// Token is an agent's bearer token. The plaintext exists only at creation.
// BundleIDs is nil for every bundle — and AllBundles is read from that.
type Token struct {
	ID   string `db:"id" json:"id"`
	Name string `db:"name" json:"name"`
	// TokenHash is never serialized: it is what an attacker would need to
	// forge a token, and no API has a reason to show it.
	TokenHash string   `db:"token_hash" json:"-"`
	Prefix    string   `db:"prefix" json:"prefix"`
	Scopes    []string `db:"scopes" json:"scopes"`
	// BundleIDs restricts the token to these bundles; nil means all of them.
	BundleIDs  []string   `db:"bundle_ids" json:"bundle_ids,omitempty"`
	AllBundles bool       `db:"-" json:"all_bundles"`
	CreatedAt  time.Time  `db:"created_at" json:"created_at"`
	LastUsedAt *time.Time `db:"last_used_at" json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `db:"revoked_at" json:"revoked_at,omitempty"`
}

// HasScope reports whether the token carries the scope.
func (t *Token) HasScope(scope string) bool { return slices.Contains(t.Scopes, scope) }

// Active reports whether the token may be used.
func (t *Token) Active() bool { return t.RevokedAt == nil }

// AllowsBundle reports whether the token may touch the bundle.
func (t *Token) AllowsBundle(bundleID string) bool {
	return len(t.BundleIDs) == 0 || slices.Contains(t.BundleIDs, bundleID)
}

// TaskLease is who holds a task and until when: the four properties of the
// lease on the task's own node — and the three that name where the holder
// works from (Claimant). An empty one is unknown: the property is absent on
// the node.
type TaskLease struct {
	ConceptID int64  `db:"concept_id"`
	TokenID   string `db:"token_id"`
	Holder    string `db:"holder"`
	// Session, Harness and Machine identify the holder's session, harness
	// and machine when a source named them: identifiers shown in listings,
	// never content (rule 1).
	Session    string    `db:"session"`
	Harness    string    `db:"harness"`
	Machine    string    `db:"machine"`
	ClaimedAt  time.Time `db:"claimed_at"`
	LeaseUntil time.Time `db:"lease_until"`
	// Live reports whether the lease had not run out when it was read.
	Live bool `db:"live"`
}

// ClaimedTaskRow is a lease with what the claim's status write is made
// conditional on: the task's path and its version at the claim.
type ClaimedTaskRow struct {
	TaskLease
	Path string `db:"path"`
	// Version is the task's version when the lease was taken.
	Version int `db:"version"`
	// Notes is the head of the task's journal as the claim's own request
	// read it back: the newest notes, at most ClaimNotes, newest first —
	// nil when the task has none (the task journal, task_notes.go).
	Notes []TaskNote `db:"-"`
}

// HeldTask is a task a live lease sits on, with the file that is stored:
// what an import reads to leave the task alone — its graph is rebuilt from
// the stored file, not from the directory's — and to name it.
type HeldTask struct {
	ID      int64  `db:"id"`
	Path    string `db:"path"`
	Content string `db:"content"`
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

// TypedQuery selects the concepts of one type for the task and skill
// listings, in path order.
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

// TypedConcept is a concept of one type as the task and skill listings read
// it: the structural columns, the opened title and description, and the
// opened frontmatter (a skill's name lives there). Not-current concepts are
// included on purpose: a task's status is its lifecycle, not its currency,
// and the default listing (ListConcepts) is where that rule lives.
type TypedConcept struct {
	ID          int64     `db:"id"`
	Path        string    `db:"path"`
	Type        string    `db:"type"`
	Title       string    `db:"title"`
	Description string    `db:"description"`
	Status      string    `db:"status"`
	Version     int       `db:"version"`
	UpdatedAt   time.Time `db:"updated_at"`
	Frontmatter []byte    `db:"frontmatter"`
	// Rank is a Task's place in the board's order (P3g); nil for a concept
	// of another type and for a task written before the rank existed.
	Rank *int64 `db:"rank"`
}

// DependencyEdge is one depends_on edge with the status of its target: what
// tells a blocked task from a ready one.
type DependencyEdge struct {
	SrcPath   string `db:"src_path"`
	DstPath   string `db:"dst_path"`
	DstStatus string `db:"dst_status"`
}

// QueueEpisode is an episode of the consolidation queue: a waiting episode
// with its content opened and, once the worker or the first inbox read has
// given it one, its backlog vector (nil until then).
type QueueEpisode struct {
	ID         int64     `db:"id" json:"id"`
	BundleID   string    `db:"bundle_id" json:"-"`
	Content    string    `db:"content" json:"content"`
	Actor      string    `db:"actor" json:"actor"`
	HappenedAt time.Time `db:"happened_at" json:"happened_at"`
	Vector     []float32 `db:"vector" json:"-"`
	// Model is the model that made the vector, "" when there is none.
	Model string `db:"model" json:"-"`
}

// EpisodeRef is an episode near another one in the queue, with the cosine
// between their backlog vectors.
type EpisodeRef struct {
	ID    int64   `db:"id" json:"id"`
	Score float32 `db:"score" json:"score"`
}

// EpisodeState is one episode of the log as the console lists it: its
// content opened, when and how it left the queue, and the concepts of the
// bundle that cite it.
type EpisodeState struct {
	ID             int64      `db:"id" json:"id"`
	Content        string     `db:"content" json:"content"`
	Actor          string     `db:"actor" json:"actor"`
	HappenedAt     time.Time  `db:"happened_at" json:"happened_at"`
	ConsolidatedAt *time.Time `db:"consolidated_at" json:"consolidated_at,omitempty"`
	Outcome        string     `db:"outcome" json:"outcome,omitempty"`
	CitedBy        []string   `db:"cited_by" json:"cited_by"`
}

// SkillFileInput is a skill file to store. The size and the hash are the
// store's to compute, from the content: a caller cannot get them wrong.
type SkillFileInput struct {
	Path      string `json:"path"`
	MediaType string `json:"media_type"`
	Content   string `json:"content"`
}

// SkillFileInfo is one file of a skill as a listing shows it: no content.
type SkillFileInfo struct {
	ID        int64     `db:"id" json:"id"`
	Path      string    `db:"path" json:"path"`
	MediaType string    `db:"media_type" json:"media_type"`
	Size      int       `db:"size" json:"size"`
	SHA256    string    `db:"sha256" json:"sha256"`
	CreatedAt time.Time `db:"created_at" json:"created_at"`
}

// SkillFile is one file of a skill with its content, read. ConceptID is the
// skill it belongs to.
type SkillFile struct {
	SkillFileInfo
	ConceptID int64  `db:"concept_id" json:"concept_id"`
	Content   string `db:"content" json:"content"`
}

// SkillFileContent is a skill file with its content and the path of the
// skill (the concept) it belongs to: what an export writes back as folders.
type SkillFileContent struct {
	ConceptPath string `db:"concept_path" json:"concept_path"`
	SkillFile
}

// SkillConcept is a Skill concept of a bundle: its id, its path and its
// whole file — the SKILL.md of a skill, wherever it is stored.
type SkillConcept struct {
	ID      int64  `db:"id" json:"id"`
	Path    string `db:"path" json:"path"`
	Content string `db:"content" json:"content"`
}

// SkillFilesAudit is the audit row a write of a skill's files records; the
// row commits with the files or not at all.
type SkillFilesAudit struct {
	TokenID  string `json:"token_id"`
	Actor    string `json:"actor"`
	BundleID string `json:"bundle_id"`
	Path     string `json:"path"`
}
