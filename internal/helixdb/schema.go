package helixdb

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// The labels of capsa's graph. A node carries exactly one label and an edge
// exactly one type. The edges are HAS_CONCEPT (a bundle's concepts),
// HAS_CHUNK (a concept's chunks), HAS_VERSION (a concept's earlier content),
// HAS_FILE (a skill's files), CITES (an episode's sources) and LINKS (an OKF
// link between two concepts, its kind a property of the edge).
const (
	LabelBundle    = "Bundle"
	LabelConcept   = "Concept"
	LabelChunk     = "Chunk"
	LabelSkillFile = "SkillFile"
	LabelEpisode   = "Episode"
	LabelToken     = "Token"
	LabelUser      = "User"
	LabelAudit     = "Audit"
	LabelQueryLog  = "QueryLog"
	LabelCounter   = "Counter"
)

// Labels lists every label, for a store that is emptied or counted.
var Labels = []string{
	LabelBundle, LabelConcept, LabelChunk, LabelSkillFile, LabelEpisode,
	LabelToken, LabelUser, LabelAudit, LabelQueryLog, LabelCounter,
}

// The indexes of the graph, by name.
const (
	IdxBundleSlug   = "bundle.slug"   // unique: a bundle is named by it
	IdxBundleID     = "bundle.id"     // a token's bundle restriction names ids
	IdxConceptKey   = "concept.key"   // unique: the bundle's id and the path
	IdxConceptID    = "concept.id"    // chunks, leases, episodes and tools name it
	IdxChunkText    = "chunk.text"    // BM25: the word search
	IdxChunkPending = "chunk.pending" // the indexer's pass reads only these
	IdxTokenName    = "token.name"    // unique
	IdxTokenHash    = "token.hash"    // unique: the SHA-256 of the plaintext
	IdxTokenID      = "token.id"      // revocation, the audit log
	IdxUserLogin    = "user.login"    // unique
	IdxUserID       = "user.id"       // a session's user
	IdxAuditSeq     = "audit.seq"     // the change feed walks it in order
	IdxCounterName  = "counter.name"  // unique: the audit sequence
	IdxQueryLogAt   = "query_log.at"  // the recent queries and their statistics
	IdxChunkVector  = "chunk.embedding"
	IdxEpisodeVec   = "episode.embedding"
)

// Index is one index of the graph: the name capsa knows it by — in an error,
// in the doctor — and its definition on the server.
type Index struct {
	Name string
	Spec helix.IndexSpec
}

// Indexes is every index of the graph. dim is the width of the embedding
// vectors, 0 when no embeddings provider is configured: an index has one
// dimension (the server's documentation, read 2026-12-04), so the two vector
// indexes exist only once that width is known. Both rank by cosine distance.
func Indexes(dim uint) []Index {
	unique, plain := helix.NodeUniqueEqualityIndex, helix.NodeEqualityIndex
	indexes := []Index{
		{IdxBundleSlug, unique(LabelBundle, "slug")},
		{IdxBundleID, plain(LabelBundle, "id")},
		{IdxConceptKey, unique(LabelConcept, "key")},
		{IdxConceptID, plain(LabelConcept, "id")},
		{IdxChunkText, helix.NodeTextIndex(LabelChunk, "text")},
		{IdxChunkPending, plain(LabelChunk, "pending")},
		{IdxTokenName, unique(LabelToken, "name")},
		{IdxTokenHash, unique(LabelToken, "hash")},
		{IdxTokenID, plain(LabelToken, "id")},
		{IdxUserLogin, unique(LabelUser, "login")},
		{IdxUserID, plain(LabelUser, "id")},
		{IdxAuditSeq, helix.NodeRangeIndex(LabelAudit, "seq")},
		{IdxCounterName, unique(LabelCounter, "name")},
		{IdxQueryLogAt, helix.NodeRangeIndex(LabelQueryLog, "at")},
	}
	if dim > 0 {
		indexes = append(indexes,
			Index{IdxChunkVector, helix.NodeVectorIndex(LabelChunk, "embedding", dim, helix.VectorDistanceCosine)},
			Index{IdxEpisodeVec, helix.NodeVectorIndex(LabelEpisode, "embedding", dim, helix.VectorDistanceCosine)},
		)
	}
	return indexes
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
	for _, ix := range Indexes(dim) {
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
// The server refuses to build over it (`index_definition_conflict`); it must
// be dropped first, and what it indexed is made again.
type DefinitionConflictError struct {
	Index string
	Err   error
}

func (e *DefinitionConflictError) Error() string {
	return fmt.Sprintf("helixdb: the index %s exists with another definition and must be dropped before it is built again", e.Index)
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
