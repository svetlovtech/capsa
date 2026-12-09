package helixdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// The graph of capsa: the contract's one home in the repository. Nothing
// else in the store defines a label, an edge type or an index — a change
// here is a change to every file of internal/store.
//
// One label per node, one type per edge. A property that is absent is not
// there (not null): a pending chunk has no `embedding`; a free task has no
// `lease_until`. A null is never written: under a range index it fails the
// write (`invalid_secondary_index_value: unsupported range value type Null`),
// and an absent property is accepted. Booleans only under equality indexes (a
// bool on a range-indexed property fails the write with the same code). Every
// instant is an i64 of milliseconds since the epoch, set with
// `helix.ExprTimestamp()` or sent as an i64 parameter: a native request cannot
// add a duration to a datetime. Every number an index orders is written one
// way only — the server's `add` makes an f64 (`2.0`), a parameter and a bare
// timestamp are an i64. A node that belongs to a bundle carries the bundle
// twice: `bundle`, its slug, for the key's prefix and for people, and
// `bundle_id`, its uuid, for the service and the tokens' restrictions; the
// equality index is on `bundle_id`.
//
//	Label       | Properties | Indexes
//	------------|------------|--------
//	`Bundle`    | `id` (uuid), `slug`, `title`, `description`, `okf_version`, `settings` (JSON string), `created_at`, `updated_at` (i64 ms) | `slug` unique; `id` eq
//	`Concept`   | `$id` = the concept id; an edge from its bundle; `bundle` (slug), `bundle_id` (uuid), `path`, `key` = `slug + "/" + path`, `type`, `title`, `description`, `tags`[] (the export's), `status`, `stale_after`? (i64 ms), `stale_malformed`, `superseded_by`, `trust_tier`, `frontmatter` (JSON string), `body`, `content`, `content_hash`, `version` (i64), `created_by`, `created_at`, `updated_at` (i64 ms), `link_paths`[] (the bundle-relative paths its links name), `near_model`? (the identity that made its `NEAR` edges), `near_queued`? (its key, only while it waits for the near pass: the page of the waiting walks it; gone with the edges); for a Task only: `lease_token`, `lease_holder`, `lease_claimed_at`, `lease_until` (i64 ms) — absent when nobody holds it — and, when the claim's source named them, `lease_session`, `lease_harness`, `lease_machine` (identifiers; absent when it did not); for a Task only, `rank` (i64: the order of the board — the file's `x-capsa-rank`, or the instant of `created_at` where nobody ordered it) | `key` unique AND range asc (the listing: one bound, cut to the bundle's prefix); `bundle_id` eq; `type` eq; `status` eq; `id` eq; `rank` range asc (the task queue's order: every task has one — the concept write gives it at the creation, a pass at the server's start gives the tasks written before it theirs); `near_queued` range asc (the near pass's page: one bound) |
//	`Chunk`     | `$id`; an edge from its concept; `ord` (i64), `heading`, `text`, `embedding`? (f32[]), `embedding_model`?, `pending` (bool: no vector yet, or one another known model made — it keeps that vector until it is made again), `queued`? (a string, only while pending: the concept's `key`, a space, the ordinal in six digits — the indexer's page walks it; gone with the flag) | `text` BM25; `embedding` vector cosine (dim = the model's); `pending` eq; `embedding_model` eq; `queued` range asc
//	`Version`   | `$id`; an edge from its concept; `version` (i64), `content`, `content_hash`, `actor`, `created_at` (i64 ms) | —
//	`Episode`   | `$id`; an edge from its bundle; `bundle` (slug), `bundle_id` (uuid), `content`, `actor`, `happened_at` (i64 ms), `seq` (f64 from the episode counter: the episode's id and the queue's order), `pending` (bool: not consolidated), `consolidated_at`? (i64 ms), `outcome`, `paths`? (the concepts an applied mark wrote), `task`? (the task a review holds them for), `embedded` (bool), `embedding`?, `embedding_model`? | `bundle_id` eq; `pending` eq; `embedded` eq; `seq` range asc AND eq; `embedding_model` eq; `embedding` vector cosine; `content` BM25 (memory_inbox with `q` finds a waiting episode by its words: the index is there from the episode's write, and `pending` inside the request keeps a consolidated episode out of every answer)
//	`Token`     | `id` (uuid), `name`, `hash` (SHA-256 hex), `prefix`, `scopes`[], `bundle_ids`[] (uuids; absent = all), `tool_groups`[]? (the token's own tool groups — `core` and the four groups; absent = the installation's `CAPSA_TOOLS`), `created_at`, `last_used_at`?, `revoked_at`? (i64 ms), `called`? (what a revoked token was named: the revoke writes it and makes `name` `<called>#revoked-<the first eight of the id>`, so the name is free again; absent on a live token and on a token revoked before it was kept) | `name` unique; `hash` unique; `id` eq
//	`Audit`     | `seq` (f64 from the audit counter), `at` (i64 ms), `token_id`?, `actor`, `action`, `bundle`? (slug), `bundle_id`?, `path`?, `detail` (JSON string), `changed`? | `seq` range asc; `bundle_id` eq; `action` eq; `changed` eq; `path` eq
//	`QueryLog`  | `$id`; `token_id`?, `tool`, `query`, `bundle`?, `mode`, `latency_ms`, `results`, `top_score`?, `hits`? (the keys `slug/path` of at most eight concepts the search answered, in their order — identifiers), `at` (i64 ms), `nid` (the node's own id, set by the entry after the create — a unique, monotonic sort key, because `at` ties at a millisecond) | `at` range; `nid` range asc; `tool` eq; `mode` eq
//	`Counter`   | `name`, `value` (f64) — `audit` orders the change feed, `episode` numbers the episodes from 1; `query_log:` is the query log's watermark (`value`: the `at` of the last row folded, an i64) and `query_log:<tool>` a tool's sums (`calls`, `vector_calls`, `latency_sum`, `results_sum`: f64; `last_at`: i64 ms) | `name` unique; `name` range (the statistics read the query log's counters by one bound) |
//	`Meta`      | `name`, `value` (strings) — `embedding_model`: the model the store was last indexed with | `name` unique
//	`Tag`       | `name` | `name` unique — a concept's tags are `HAS_TAG` edges to these nodes (a search filters by tag through them: the engine has no membership predicate over an array); `Concept.tags` stays for the export
//	`TaskNote`  | `$id`; an edge from its task; `at` (i64 ms, the server's clock), `actor` (the token's id, as an audit row names it), `text` (1–2,000 characters), `nid` (the node's own id, set by the entry after the create — the journal's order: no counter) | — (read through the traversal from the task, never as a label scan)
//	`User`      | `id` (uuid), `login`, `password_hash` (the string the service made of a password — `pbkdf2-sha256$600000$<salt>$<dk>`, base64: held, never read), `created_at` (i64 ms), `disabled_at`? (i64 ms — absent while the user may log in) | `login` unique AND range asc (the listing: one bound from the low end — the unique index alone serves no range); `id` eq
//	`Session`   | `id` (uuid); an edge from its user; `user_id` (uuid), `hash` (the SHA-256 hex of a token of capsa's own: never the token), `created_at` (i64 ms), `expires_at` (the server's timestamp plus the ttl, as a lease's end: made by the server's add, an f64 there), `last_seen_at`? (i64 ms) | `hash` unique; `user_id` eq; `expires_at` range (the janitor's page: one bound, the server's clock)
//	`Proposal`  | `$id`; an edge from its bundle; `bundle` (slug), `bundle_id` (uuid), `path` (the target), `actor`, `token_id`, `created_at` (i64 ms), `expected_version` (i64; `0` a new concept), `episodes`[] (i64: the source episodes' `seq` — ids alone), `content` (the file as a put would write it), `op`? (an edit's `Edit` as JSON; absent for a whole file), `state` (`pending` | `published` | `refused`), `nid` (the node's own id, set by the entry after the create — the page's order: no counter), `decided_at`?, `decided_by`? (i64 ms, the actor — absent until a decision) | `nid` range asc; `state` eq; `bundle_id` eq
//
// A proposal is a change an agent asks a person to publish: the installation's
// state, as an episode and an audit row are, and never OKF — it is no
// `Concept`, because `draft` and `stable` are both searched, and no search,
// listing or export reaches this label. The two writes are its insert and its
// guarded decision; a target that moved is not a state of the node.
//
// A task's notes are separate nodes behind the task's node. A note is not
// OKF content: it is not a property of the task, not a part of its body,
// and never enters a file.
//
// `Chunk.queued` is the indexer's cursor: the page of
// pending chunks walks its range, with `pending = true` beside it. A page on
// `$id` walked the `pending` index from its first row at every depth, and
// `/v2/diagnostics` named `Chunk.$id (node range)`; an index on `$id` is
// refused by the engine as a cursor (it lists nothing once it is built), so
// the cursor is a property of the store's own. A chunk written before the
// property has none and is not listed until its concept is written again
// (no backfill needed, AGENTS.md §4).
//
// Audit's `action`, `changed` and `path` are indexed because the change feed
// filters on them beside its range: a filter without an index is named by
// `/v2/diagnostics` (`queries.missing_indexes`) on every read, and a page of
// one concept without `path` costs seventeen times a page of the bundle
// (docs/helixdb.md §3).
//
// Edges: `HAS_CONCEPT` (Bundle → Concept), `HAS_CHUNK` (Concept → Chunk),
// `HAS_VERSION` (Concept → Version),
// `HAS_EPISODE` (Bundle → Episode), `CITES` (Episode → Concept), `LINKS`
// (Concept → Concept, `kind` a property of the edge), `HAS_TAG`
// (Concept → Tag), `NEAR` (Concept → Concept: the nearest concepts by the
// vectors of the chunks; `score` and `embedding_model` are properties of the
// edge), `HAS_NOTE` (Concept → TaskNote: a task's journal — the note's
// choice was open, see the table), `HAS_SESSION` (User → Session) and
// `HAS_PROPOSAL` (Bundle → Proposal: a bundle's delete drops what hangs
// under it through its edge, the proposals as the episodes).
//
// A user and a session are the console's login: a `User` node holds a login, unique by index, and the hash
// of its password; a `Session` node is bound to its user by `HAS_SESSION`
// and by `user_id`, and is known to its holder by the hash of the token it
// carries. Both keep uuid strings, as tokens do. The store holds the two
// hashes and compares nothing: the service hashes and verifies.
const (
	LabelBundle   = "Bundle"
	LabelConcept  = "Concept"
	LabelChunk    = "Chunk"
	LabelVersion  = "Version"
	LabelEpisode  = "Episode"
	LabelTag      = "Tag"
	LabelToken    = "Token"
	LabelAudit    = "Audit"
	LabelQueryLog = "QueryLog"
	LabelCounter  = "Counter"
	LabelMeta     = "Meta"
	// LabelTaskNote is a task's journal: one note a worker left behind the
	// task, reached through HAS_NOTE from the task's node.
	LabelTaskNote = "TaskNote"
	// LabelUser is an account of the console's login; LabelSession is one
	// of its logins, bound to the user by HAS_SESSION.
	LabelUser    = "User"
	LabelSession = "Session"
	// LabelProposal is a change an agent asks a person to publish: the
	// installation's state, hung under its bundle by HAS_PROPOSAL.
	LabelProposal = "Proposal"
)

// Labels lists every label, for a store that is emptied or counted.
var Labels = []string{
	LabelBundle, LabelConcept, LabelChunk, LabelVersion, LabelEpisode,
	LabelTag, LabelToken, LabelAudit, LabelQueryLog, LabelCounter, LabelMeta, LabelTaskNote,
	LabelUser, LabelSession, LabelProposal,
}

// Two names left this contract with the Skill feature (CHANGELOG,
// «Removed»): the label `SkillFile` and the edge `HAS_FILE` (Concept →
// SkillFile). Neither is dropped from a graph that has them — a start drops
// nothing — and no request names either any more. The nodes a past build
// stored stay in place behind their concepts: served by nothing, counted by
// nothing (Labels), and they outlive the concept's own delete.

// The edge types of the graph: what hangs under a node hangs behind an edge.
// A child (chunk, version) is replaced inside its parent's own write.
// An edge is removed alone with `OutE(label).Drop()`; `Drop()` over
// `Out(label)` deletes the nodes at the other end (TestLiveDropEdgeRemovesTheEdgeAlone).
const (
	EdgeHasConcept = "HAS_CONCEPT"
	EdgeHasChunk   = "HAS_CHUNK"
	EdgeHasVersion = "HAS_VERSION"
	EdgeHasEpisode = "HAS_EPISODE"
	EdgeCites      = "CITES"
	EdgeLinks      = "LINKS"
	EdgeHasTag     = "HAS_TAG"
	// EdgeNear joins a concept to one of its nearest concepts of its bundle.
	EdgeNear = "NEAR"
	// EdgeHasNote leads from a task to a note of its journal (TaskNote).
	EdgeHasNote = "HAS_NOTE"
	// EdgeHasSession leads from a user to a session of theirs.
	EdgeHasSession = "HAS_SESSION"
	// EdgeHasProposal leads from a bundle to a proposal of it.
	EdgeHasProposal = "HAS_PROPOSAL"
)

// The names of the graph's counters. A counter is one node of the label
// Counter, read and grown inside the write that takes a number from it, so
// its numbers follow commits and have no gap. The first write that needs one
// makes it, at 1 — as an f64, because the server's add makes one.
const (
	// AuditCounter orders the change feed: every audit row's `seq`.
	AuditCounter = "audit"
	// EpisodeCounter numbers the episodes, from 1: an episode's id.
	EpisodeCounter = "episode"
	// QueryLogCounter is the name of the query log's watermark in the label
	// Counter: its `value` is the `at` of the last row folded into the
	// tools' counters, whose names are QueryLogCounter and the tool's after
	// it. A page of the label after "query_log" reads them, the watermark
	// first.
	QueryLogCounter = "query_log:"
)

// The indexes of the graph, by name: what capsa calls an index in an error,
// in the doctor, and in the answer of Ensure. The name is the label and the
// property, lower-cased; a second index of one property says what it is for.
const (
	IdxBundleSlug            = "bundle.slug"       // unique: a bundle is named by it
	IdxBundleID              = "bundle.id"         // a token's bundle restriction names ids
	IdxConceptKey            = "concept.key"       // unique: the bundle's slug and the path
	IdxConceptKeyRange       = "concept.key.range" // the listing: one bound, cut to the bundle's prefix
	IdxConceptID             = "concept.id"        // chunks, leases, episodes and tools name it
	IdxConceptBundleID       = "concept.bundle_id"
	IdxConceptType           = "concept.type"
	IdxConceptStatus         = "concept.status"
	IdxConceptRank           = "concept.rank"        // the task queue's order
	IdxConceptNearQueued     = "concept.near_queued" // the near pass's page: the concepts that wait for their edges
	IdxChunkText             = "chunk.text"          // BM25: the word search
	IdxChunkTextNorm         = "chunk.text_norm"     // BM25: the word search's opt-in normalisation (CAPSA_FTS_NORM=1)
	IdxChunkPending          = "chunk.pending"
	IdxChunkQueued           = "chunk.queued"          // the indexer's page: the pending chunks in the concept's key order
	IdxChunkEmbeddingModel   = "chunk.embedding_model" // the model-switch pass finds the old model's chunks
	IdxEpisodeBundleID       = "episode.bundle_id"
	IdxEpisodePending        = "episode.pending"
	IdxEpisodeEmbedded       = "episode.embedded"
	IdxEpisodeSeq            = "episode.seq"    // the queue's order
	IdxEpisodeSeqEq          = "episode.seq.eq" // episodes are looked up by lists of ids
	IdxEpisodeEmbeddingModel = "episode.embedding_model"
	IdxEpisodeContent        = "episode.content" // BM25: memory_inbox's q finds the waiting episodes by their words
	IdxMetaName              = "meta.name"       // unique
	IdxTagName               = "tag.name"        // unique
	IdxTokenName             = "token.name"      // unique
	IdxTokenHash             = "token.hash"      // unique: the SHA-256 of the plaintext
	IdxTokenID               = "token.id"        // revocation, the audit log
	IdxAuditSeq              = "audit.seq"       // the change feed walks it in order
	IdxAuditBundleID         = "audit.bundle_id"
	IdxAuditAction           = "audit.action"       // the feed's fifteen kinds
	IdxAuditChanged          = "audit.changed"      // the feed hides a write that changed nothing
	IdxAuditPath             = "audit.path"         // the feed of one concept
	IdxCounterName           = "counter.name"       // unique: the counters
	IdxCounterNameRange      = "counter.name.range" // the query log's statistics read their counters: one bound after the watermark
	IdxQueryLogAt            = "query_log.at"
	IdxQueryLogTool          = "query_log.tool"   // the statistics by tool
	IdxQueryLogMode          = "query_log.mode"   // the statistics' split by mode (the reads family)
	IdxQueryLogNid           = "query_log.nid"    // the newest queries, in a unique order
	IdxUserLogin             = "user.login"       // unique: nobody logs in under another's name
	IdxUserLoginRange        = "user.login.range" // the listing, in login order: one bound
	IdxUserID                = "user.id"          // a session names its user
	IdxSessionHash           = "session.hash"     // unique: the SHA-256 of the token the holder sent
	IdxSessionUserID         = "session.user_id"
	IdxSessionExpiresAt      = "session.expires_at" // the janitor's page: the sessions that ran out
	IdxProposalNid           = "proposal.nid"       // the page of a state: one bound, the order of the nodes' own ids
	IdxProposalState         = "proposal.state"
	IdxProposalBundleID      = "proposal.bundle_id" // a page never answers a row of another bundle
	IdxChunkVector           = "chunk.embedding"
	IdxEpisodeVec            = "episode.embedding"
)

// vectorDim is a width Indexes is asked for when every index is wanted: the
// vector ones exist only once a width is known, and any width lists them.
const vectorDim = 1

// Index is one index of the graph: the name capsa knows it by — in an error,
// in the doctor — and its definition on the server. What it is built over
// is known to the ones Indexes makes; an Index built elsewhere carries no
// description, and Label, Property and Unique answer nothing.
type Index struct {
	Name string
	Spec helix.IndexSpec
	// desc says what the index is built over, and whether it refuses a
	// value that is already there.
	desc *indexDesc
}

type indexDesc struct {
	label, property string
	unique          bool
}

// Label is the node label the index is built over, "" when unknown.
func (i Index) Label() string {
	if i.desc == nil {
		return ""
	}
	return i.desc.label
}

// Property is the property the index orders, "" when unknown.
func (i Index) Property() string {
	if i.desc == nil {
		return ""
	}
	return i.desc.property
}

// Unique reports whether the index refuses a value that is already there.
func (i Index) Unique() bool { return i.desc != nil && i.desc.unique }

// Indexes is every index of the graph. dim is the width of the embedding
// vectors, 0 when no embeddings provider is configured: an index has one
// dimension (the server's documentation, read 2026-12-04), so the two vector
// indexes exist only once that width is known. Both rank by cosine distance.
func Indexes(dim uint) []Index {
	indexes := []Index{
		uniqueIndex(IdxBundleSlug, LabelBundle, "slug"),
		eqIndex(IdxBundleID, LabelBundle, "id"),
		uniqueIndex(IdxConceptKey, LabelConcept, "key"),
		rangeIndex(IdxConceptKeyRange, LabelConcept, "key"),
		eqIndex(IdxConceptID, LabelConcept, "id"),
		eqIndex(IdxConceptBundleID, LabelConcept, "bundle_id"),
		eqIndex(IdxConceptType, LabelConcept, "type"),
		eqIndex(IdxConceptStatus, LabelConcept, "status"),
		rangeIndex(IdxConceptRank, LabelConcept, "rank"),
		rangeIndex(IdxConceptNearQueued, LabelConcept, "near_queued"),
		newIndex(IdxChunkText, LabelChunk, "text", helix.NodeTextIndex(LabelChunk, "text"), false),
		eqIndex(IdxChunkPending, LabelChunk, "pending"),
		rangeIndex(IdxChunkQueued, LabelChunk, "queued"),
		eqIndex(IdxChunkEmbeddingModel, LabelChunk, "embedding_model"),
		eqIndex(IdxEpisodeBundleID, LabelEpisode, "bundle_id"),
		eqIndex(IdxEpisodePending, LabelEpisode, "pending"),
		eqIndex(IdxEpisodeEmbedded, LabelEpisode, "embedded"),
		rangeIndex(IdxEpisodeSeq, LabelEpisode, "seq"),
		eqIndex(IdxEpisodeSeqEq, LabelEpisode, "seq"),
		eqIndex(IdxEpisodeEmbeddingModel, LabelEpisode, "embedding_model"),
		newIndex(IdxEpisodeContent, LabelEpisode, "content", helix.NodeTextIndex(LabelEpisode, "content"), false),
		uniqueIndex(IdxMetaName, LabelMeta, "name"),
		uniqueIndex(IdxTagName, LabelTag, "name"),
		uniqueIndex(IdxTokenName, LabelToken, "name"),
		uniqueIndex(IdxTokenHash, LabelToken, "hash"),
		eqIndex(IdxTokenID, LabelToken, "id"),
		rangeIndex(IdxAuditSeq, LabelAudit, "seq"),
		eqIndex(IdxAuditBundleID, LabelAudit, "bundle_id"),
		eqIndex(IdxAuditAction, LabelAudit, "action"),
		eqIndex(IdxAuditChanged, LabelAudit, "changed"),
		eqIndex(IdxAuditPath, LabelAudit, "path"),
		uniqueIndex(IdxCounterName, LabelCounter, "name"),
		rangeIndex(IdxCounterNameRange, LabelCounter, "name"),
		rangeIndex(IdxQueryLogAt, LabelQueryLog, "at"),
		eqIndex(IdxQueryLogTool, LabelQueryLog, "tool"),
		eqIndex(IdxQueryLogMode, LabelQueryLog, "mode"),
		rangeIndex(IdxQueryLogNid, LabelQueryLog, "nid"),
		uniqueIndex(IdxUserLogin, LabelUser, "login"),
		rangeIndex(IdxUserLoginRange, LabelUser, "login"),
		eqIndex(IdxUserID, LabelUser, "id"),
		uniqueIndex(IdxSessionHash, LabelSession, "hash"),
		eqIndex(IdxSessionUserID, LabelSession, "user_id"),
		rangeIndex(IdxSessionExpiresAt, LabelSession, "expires_at"),
		rangeIndex(IdxProposalNid, LabelProposal, "nid"),
		eqIndex(IdxProposalState, LabelProposal, "state"),
		eqIndex(IdxProposalBundleID, LabelProposal, "bundle_id"),
	}
	if dim > 0 {
		indexes = append(indexes, VectorIndexes(dim)...)
	}
	return indexes
}

func newIndex(name, label, property string, spec helix.IndexSpec, unique bool) Index {
	return Index{Name: name, Spec: spec, desc: &indexDesc{label: label, property: property, unique: unique}}
}

func uniqueIndex(name, label, property string) Index {
	return newIndex(name, label, property, helix.NodeUniqueEqualityIndex(label, property), true)
}

func eqIndex(name, label, property string) Index {
	return newIndex(name, label, property, helix.NodeEqualityIndex(label, property), false)
}

func rangeIndex(name, label, property string) Index {
	return newIndex(name, label, property, helix.NodeRangeIndex(label, property), false)
}

// NormalisedIndex is the word search's opt-in index (CAPSA_FTS_NORM=1):
// BM25 over a chunk's `text_norm`, the normalised heading and text a write
// stores with the setting on (store.Repo.NormalisedWords). It is not among
// Indexes: an installation with the setting off neither builds it nor
// reads it, and one that turns it on builds it at its next start
// (Config.NewRepo, through EnsureWith). A chunk's `text` keeps its own
// index either way.
func NormalisedIndex() Index {
	return newIndex(IdxChunkTextNorm, LabelChunk, "text_norm", helix.NodeTextIndex(LabelChunk, "text_norm"), false)
}

// IndexOf names the index built over a label's property: the one that can
// refuse a value when there are several, and the unique ones first. ok is
// false for a property the graph has no index on.
func IndexOf(label, property string) (Index, bool) {
	var found Index
	ok := false
	for _, ix := range Indexes(vectorDim) {
		if ix.desc == nil || ix.Label() != label || ix.Property() != property {
			continue
		}
		switch {
		case !ok, ix.Unique() && !found.Unique():
			found, ok = ix, true
		}
	}
	return found, ok
}

// VectorIndexes are the two indexes whose width is the embedding model's, at
// that width: what a test harness drops at one width and builds at another.
// A store that finds another width there does not drop them — every vector
// must be made again first.
func VectorIndexes(dim uint) []Index {
	return []Index{
		newIndex(IdxChunkVector, LabelChunk, "embedding", helix.NodeVectorIndex(LabelChunk, "embedding", dim, helix.VectorDistanceCosine), false),
		newIndex(IdxEpisodeVec, LabelEpisode, "embedding", helix.NodeVectorIndex(LabelEpisode, "embedding", dim, helix.VectorDistanceCosine), false),
	}
}

// pollInterval is how often Ensure looks at an index build.
const pollInterval = 100 * time.Millisecond

// Ensure creates the indexes that are not there and waits for each build to
// end. Every process calls it at its start: on a store that holds them all
// it sends one request per index and waits for nothing. Two processes that
// call it together build each index once — the second is told of the first's
// build. It answers with the names of the indexes it built.
//
// dim is the width of the embedding vectors, as in Indexes.
func (c *Client) Ensure(ctx context.Context, dim uint) (built []string, err error) {
	return c.EnsureWith(ctx, dim)
}

// EnsureWith is Ensure with the opt-in indexes beside the graph's: the
// normalised word search's (NormalisedIndex) when the configuration has it
// on. They are created after the others, and answer as they do.
func (c *Client) EnsureWith(ctx context.Context, dim uint, optIn ...Index) (built []string, err error) {
	for _, ix := range append(Indexes(dim), optIn...) {
		did, err := c.ensureIndex(ctx, ix)
		if err != nil {
			return built, fmt.Errorf("index %s: %w", ix.Name, err)
		}
		if did {
			built = append(built, ix.Name)
		}
	}
	return built, nil
}

// ensureIndex creates one index when it is not there and waits for its build.
func (c *Client) ensureIndex(ctx context.Context, ix Index) (bool, error) {
	receipt, err := c.createIndex(ctx, ix)
	if err != nil {
		return false, err
	}
	switch r := receipt.(type) {
	case helix.IndexDdlAlreadyActive:
		return false, nil
	case helix.IndexDdlAccepted:
		return true, c.waitOperation(ctx, ix, string(r.OperationID))
	case helix.IndexDdlExistingOperation:
		return true, c.waitOperation(ctx, ix, string(r.OperationID))
	default:
		return false, fmt.Errorf("unknown receipt for %s", ix.Name)
	}
}

// createIndex sends one CREATE, and again when the server answers
// index_busy: an index of that label and property is still being dropped.
func (c *Client) createIndex(ctx context.Context, ix Index) (helix.IndexDdlReceipt, error) {
	const attempts = 20
	for attempt := 1; ; attempt++ {
		var out map[string]json.RawMessage
		q := helix.WriteQuery("create_index_"+strings.ReplaceAll(ix.Name, ".", "_")).
			VarAs("index", helix.G().CreateIndexIfNotExists(ix.Spec)).
			Returning("index")
		err := c.Exec(ctx, q, &out)
		if err == nil {
			receipt, err := helix.UnmarshalIndexDdlReceipt(out["index"])
			if err != nil {
				return nil, fmt.Errorf("helixdb: %w", err)
			}
			return receipt, nil
		}
		if CodeOf(err) == "index_definition_conflict" {
			return nil, &DefinitionConflictError{Index: ix.Name, Err: err}
		}
		if CodeOf(err) != "index_busy" || attempt == attempts {
			return nil, err
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
}

// Drop removes an index and waits until the server has finished removing
// it: a CREATE of the same label and property answers index_busy until then.
func (c *Client) Drop(ctx context.Context, ix Index) error {
	var out map[string]json.RawMessage
	q := helix.WriteQuery("drop_index_"+strings.ReplaceAll(ix.Name, ".", "_")).
		VarAs("index", helix.G().DropIndex(ix.Spec)).
		Returning("index")
	if err := c.Exec(ctx, q, &out); err != nil {
		if CodeOf(err) == "index_not_found" {
			return nil
		}
		return err
	}
	receipt, err := helix.UnmarshalIndexDdlReceipt(out["index"])
	if err != nil {
		return fmt.Errorf("helixdb: %w", err)
	}
	switch r := receipt.(type) {
	case helix.IndexDdlAccepted:
		return c.waitOperation(ctx, ix, string(r.OperationID))
	case helix.IndexDdlExistingOperation:
		return c.waitOperation(ctx, ix, string(r.OperationID))
	case helix.IndexDdlAlreadyActive:
		return nil
	default:
		return fmt.Errorf("unknown receipt for %s", ix.Name)
	}
}

// waitOperation polls one index operation until it has succeeded, or ends
// with the server's reason when it is blocked or was aborted.
func (c *Client) waitOperation(ctx context.Context, ix Index, id string) error {
	for {
		var out map[string]json.RawMessage
		q := helix.ReadQuery("index_operation_status").
			VarAs("status", helix.G().GetIndexOperation(id)).
			Returning("status")
		if err := c.Exec(ctx, q, &out); err != nil {
			return err
		}
		status, err := helix.UnmarshalIndexOperationStatus(out["status"])
		if err != nil {
			return fmt.Errorf("helixdb: %w", err)
		}
		// The SDK returns every variant as a pointer.
		switch s := status.(type) {
		case *helix.IndexOperationSucceeded:
			return nil
		case *helix.IndexOperationBlocked:
			return &IndexBuildError{Index: ix.Name, Status: "blocked", Blocker: string(s.BlockerCode), Message: s.Message}
		case *helix.IndexOperationAborted:
			return &IndexBuildError{Index: ix.Name, Status: "aborted", Stage: s.Stage}
		case nil:
			return fmt.Errorf("no status for the build of %s", ix.Name)
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

// DefinitionConflictError: the index exists with another definition — a
// vector index of another width, or unique where this binary wants it plain.
// The server refuses to build over it (`index_definition_conflict`). The
// message leads with the way out that drops nothing — the two variables that
// open a graph as it was built, or a fresh graph and an import — and says
// last that a dropped index is a person's decision.
type DefinitionConflictError struct {
	Index string
	Err   error
}

func (e *DefinitionConflictError) Error() string {
	return fmt.Sprintf("helixdb: the index %s exists with another definition: the graph opens under the model and the width it was built with — set CAPSA_EMBEDDINGS_MODEL and CAPSA_EMBEDDINGS_DIM to them (a 512-wide graph of qwen/qwen3-embedding-8b opens under CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b CAPSA_EMBEDDINGS_DIM=512, and `capsa index` makes its vectors again), or start again on a fresh graph and `capsa import`; the server refuses to build over the index as it stands — a dropped index is a person's decision, and what it indexed is made again", e.Index)
}

func (e *DefinitionConflictError) Unwrap() error { return e.Err }

// IndexBuildError: an index build was blocked or aborted.
type IndexBuildError struct {
	Index   string
	Status  string // blocked or aborted
	Blocker string // the server's blocker_code
	Stage   string // how far an aborted build came
	Message string
}

func (e *IndexBuildError) Error() string {
	switch e.Status {
	case "blocked":
		return fmt.Sprintf("helixdb: the build of the index %s is blocked (%s): %s", e.Index, e.Blocker, e.Message)
	default:
		return fmt.Sprintf("helixdb: the build of the index %s was aborted at %s", e.Index, e.Stage)
	}
}

// violated is what the server writes for a unique violation (v0.0.21,
// measured 2026-12-04): `Unique constraint violated for <Label>.<property>
// on value <hashed secondary value>: existing node 6018, attempted node
// 6019`. The value is hashed in the text, so nothing of it reaches a log.
var violated = regexp.MustCompile(`Unique constraint violated for ([A-Za-z_][A-Za-z0-9_]*)\.([A-Za-z_][A-Za-z0-9_]*) on value`)

// ConstraintOf names the label and the property whose unique index refused a
// write: ok is false for any other error. IsUniqueViolation says whether it
// is one; this says which index.
func ConstraintOf(err error) (label, property string, ok bool) {
	if !IsUniqueViolation(err) {
		return "", "", false
	}
	var he *helix.HelixError
	if !errors.As(err, &he) {
		return "", "", false
	}
	m := violated.FindStringSubmatch(he.Details)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}
