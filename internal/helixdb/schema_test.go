package helixdb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// statusField is the JSON field of an operation's status, as the server
// spells it.
const statusField = "status"

// operationStatus is a server's answer to GET-the-status, shaped as the
// server shapes it: every field the SDK requires.
func operationStatus(status string, extra map[string]any) map[string]any {
	body := map[string]any{
		statusField: status, "operation_id": "9d15bc54-da37-4558-9cef-6a947ac3d87a",
		"index_id": "1", "generation": "1", "operation_kind": "build",
		"family": "secondary", "stage": "activate", "attempt": 1,
		"progress": map[string]any{"entities": "0", "input_bytes": "0", "output_operations": "0", "output_bytes": "0"},
	}
	maps.Copy(body, extra)
	return body
}

// TestEnsureWaitsForTheBuildAndEnds: the server's answer to a CREATE that
// starts a build, the statuses it answers on the way, and what Ensure
// returns for each. The statuses come as pointers from the SDK: a switch on
// values polled forever (2026-12-04, the first live run).
func TestEnsureWaitsForTheBuildAndEnds(t *testing.T) {
	const id = "9d15bc54-da37-4558-9cef-6a947ac3d87a"
	for _, tc := range []struct {
		name     string
		statuses []map[string]any
		assert   func(t *testing.T, err error)
	}{
		{
			name:     "succeeded at once",
			statuses: []map[string]any{operationStatus("succeeded", nil)},
		},
		{
			name: "running, queued, then succeeded",
			statuses: []map[string]any{
				operationStatus("running", nil), operationStatus("queued", nil), operationStatus("succeeded", nil),
			},
		},
		{
			name: "blocked",
			statuses: []map[string]any{operationStatus("blocked", map[string]any{
				"blocker_code": "uniqueness_violation", "message": "two nodes hold the key",
			})},
			assert: func(t *testing.T, err error) {
				t.Helper()
				var e *IndexBuildError
				require.ErrorAs(t, err, &e)
				require.Equal(t, "blocked", e.Status)
				require.Equal(t, "uniqueness_violation", e.Blocker)
				require.Contains(t, e.Error(), IdxTokenHash)
			},
		},
		{
			name: "aborted",
			statuses: []map[string]any{operationStatus("aborted", map[string]any{
				"operation_kind": "build", "stage": "aborting_finalize",
			})},
			assert: func(t *testing.T, err error) {
				t.Helper()
				var e *IndexBuildError
				require.ErrorAs(t, err, &e)
				require.Equal(t, "aborted", e.Status)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Every index is active on this server but token.hash, whose
			// build is under way.
			var creates, polls int
			position := 0
			for i, ix := range Indexes(0) {
				if ix.Name == IdxTokenHash {
					position = i + 1
				}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.Contains(string(body), `"request_type":"write"`):
					creates++
					// token.hash by its label and its property: a session's hash
					// builds like any other index here.
					if strings.Contains(string(body), `"label":"Token"`) && strings.Contains(string(body), `"property":"hash"`) {
						_, _ = w.Write([]byte(`{"index": {"kind": "accepted", "operation_id": "` + id + `", "index_id": "1", "generation": "1"}}`))
						return
					}
					_, _ = w.Write([]byte(`{"index": {"kind": "already_active", "index_id": "1", "generation": "1"}}`))
				case polls < len(tc.statuses):
					out, _ := json.Marshal(map[string]any{statusField: tc.statuses[polls]})
					polls++
					_, _ = w.Write(out)
				default:
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			t.Cleanup(srv.Close)
			c, err := New(srv.URL)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			built, err := c.Ensure(ctx, 0)
			if tc.assert != nil {
				require.Error(t, err)
				tc.assert(t, errors.Unwrap(err))
				// The error stops Ensure at token.hash: every index
				// before it answered already_active, none was built.
				require.Empty(t, built)
				require.Equal(t, position, creates)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{IdxTokenHash}, built)
			require.Equal(t, len(Indexes(0)), creates)
			require.Len(t, tc.statuses, polls)
		})
	}
}

func TestEnsureReportsAnotherDefinition(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error": "index_definition_conflict", "msg": "exists as unique", "retryable": false}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	require.NoError(t, err)
	_, err = c.Ensure(context.Background(), 0)
	var e *DefinitionConflictError
	require.ErrorAs(t, err, &e)
	require.Equal(t, IdxBundleSlug, e.Index)
	// The way out leads; the drop is a person's decision, said last — never
	// "must be dropped before it is built again" (the acceptance test of
	// 2026-12-06).
	require.True(t, strings.HasPrefix(e.Error(), "helixdb: the index bundle.slug exists with another definition: the graph opens under the model and the width it was built with — set CAPSA_EMBEDDINGS_MODEL and CAPSA_EMBEDDINGS_DIM"), e.Error())
	require.Contains(t, e.Error(), "CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b CAPSA_EMBEDDINGS_DIM=512", "the message names the two variables that keep a graph")
	require.Contains(t, e.Error(), "capsa index", "and the command that makes the vectors again")
	require.Contains(t, e.Error(), "capsa import", "and the fresh graph")
	require.NotContains(t, e.Error(), "must be dropped")
	require.True(t, strings.HasSuffix(e.Error(), "a dropped index is a person's decision, and what it indexed is made again"), e.Error())
}

func TestDropWaitsForTheRemoval(t *testing.T) {
	const id = "3eeccc34-39f5-48fc-88a1-447d996c3b35"
	var statuses []map[string]any
	var polls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query struct {
				Read struct {
					Entries []struct {
						Query struct {
							Root map[string]json.RawMessage `json:"root"`
						} `json:"query"`
					} `json:"entries"`
				} `json:"read"`
			} `json:"query"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if len(req.Query.Read.Entries) == 0 {
			_, _ = w.Write([]byte(`{"index": {"kind": "existing_operation", "operation_id": "` + id + `"}}`))
			return
		}
		assert.Contains(t, req.Query.Read.Entries[0].Query.Root, "get_index_operation")
		if polls < len(statuses) {
			body, _ := json.Marshal(map[string]any{statusField: statuses[polls]})
			polls++
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	require.NoError(t, err)
	ix := Index{Name: IdxTokenHash, Spec: helix.NodeUniqueEqualityIndex(LabelToken, "hash")}

	statuses = []map[string]any{operationStatus("running", nil), operationStatus("succeeded", nil)}
	require.NoError(t, c.Drop(context.Background(), ix))
	require.Equal(t, 2, polls)

	// A blocked removal is an error, not a wait without end.
	polls = 0
	statuses = []map[string]any{operationStatus("blocked", map[string]any{"blocker_code": "invariant_violation"})}
	var e *IndexBuildError
	require.ErrorAs(t, c.Drop(context.Background(), ix), &e)
}

func TestDropOfAMissingIndexIsNotAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error": "index_not_found", "msg": "no such index"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	require.NoError(t, err)
	require.NoError(t, c.Drop(context.Background(), Index{Name: "probe.login", Spec: helix.NodeUniqueEqualityIndex(probeLabel, "login")}))
}

// The unique index is the one that refuses a value, so it is the one a
// violation names when a property has two indexes (the key: unique and
// range); a property without one is not found; and a server message of
// another shape names nothing.
func TestIndexOfAndConstraintOf(t *testing.T) {
	ix, ok := IndexOf(LabelConcept, "key")
	require.True(t, ok)
	require.Equal(t, IdxConceptKey, ix.Name)
	require.True(t, ix.Unique())
	require.Equal(t, LabelConcept, ix.Label())
	require.Equal(t, "key", ix.Property())

	ix, ok = IndexOf(LabelAudit, "bundle_id")
	require.True(t, ok)
	require.Equal(t, IdxAuditBundleID, ix.Name)
	require.False(t, ix.Unique())

	_, ok = IndexOf(LabelConcept, "body")
	require.False(t, ok, "a property no index orders")
	_, ok = IndexOf(LabelToken, "key")
	require.False(t, ok, "the label must match too")

	violation := &helix.HelixError{Kind: helix.ErrorRemote, Code: codeUniqueViolation,
		Details: "db error: Unique constraint violated for Token.name on value <hashed secondary value>: existing node 6018, attempted node 6019"}
	label, property, ok := ConstraintOf(violation)
	require.True(t, ok)
	require.Equal(t, LabelToken, label)
	require.Equal(t, "name", property)
	ix, ok = IndexOf(label, property)
	require.True(t, ok)
	require.Equal(t, IdxTokenName, ix.Name)

	_, _, ok = ConstraintOf(&helix.HelixError{Kind: helix.ErrorRemote, Code: codeConflict, Details: "Unique constraint violated for Token.name on value"})
	require.False(t, ok, "another code is not a violation")
	_, _, ok = ConstraintOf(&helix.HelixError{Kind: helix.ErrorRemote, Code: codeUniqueViolation, Details: "a message of a later server"})
	require.False(t, ok, "a shape this binary does not read names nothing: the text is the caller's to show")
	_, _, ok = ConstraintOf(nil)
	require.False(t, ok)
}

// Every index knows the label and the property it is built over, and its
// name is built from them: what a violation's answer stands on. A second
// index of one property says what it is for in a suffix.
func TestIndexesKnowTheirProperty(t *testing.T) {
	for _, ix := range Indexes(vectorDim) {
		require.NotEmpty(t, ix.Label(), ix.Name, "made by Indexes, described")
		require.NotEmpty(t, ix.Property(), ix.Name)
		want := snake(ix.Label()) + "." + ix.Property()
		require.True(t, ix.Name == want || ix.Name == want+".range" || ix.Name == want+".eq",
			"%s is not named after %s.%s", ix.Name, ix.Label(), ix.Property())
	}
	require.Equal(t, IdxConceptKey, indexNamed(IdxConceptKey).Name)
	for name, unique := range map[string]bool{IdxConceptKey: true, IdxConceptKeyRange: false, IdxTokenHash: true, IdxAuditSeq: false, IdxCounterName: true, IdxCounterNameRange: false, IdxChunkText: false} {
		require.Equal(t, unique, indexNamed(name).Unique(), name)
	}
	require.Len(t, VectorIndexes(8), 2)
	for _, ix := range VectorIndexes(8) {
		require.Equal(t, "embedding", ix.Property())
		require.False(t, ix.Unique())
	}
	// Built elsewhere: known by its name and its definition, nothing more.
	bare := Index{Name: "probe.key", Spec: helix.NodeUniqueEqualityIndex(probeLabel, "key")}
	require.Empty(t, bare.Label())
	require.Empty(t, bare.Property())
	require.False(t, bare.Unique())
	_, ok := IndexOf(probeLabel, "key")
	require.False(t, ok, "IndexOf knows the graph's indexes only")
}

// snake is a label as an index name spells it: lower-case, a word boundary
// an underscore (QueryLog → query_log).
func snake(label string) string {
	var out []byte
	for i := range len(label) {
		c := label[i]
		if c >= 'A' && c <= 'Z' {
			if i > 0 && label[i-1] >= 'a' && label[i-1] <= 'z' {
				out = append(out, '_')
			}
			out = append(out, c+'a'-'A')
			continue
		}
		out = append(out, c)
	}
	return string(out)
}

func indexNamed(name string) Index {
	for _, ix := range Indexes(vectorDim) {
		if ix.Name == name {
			return ix
		}
	}
	return Index{}
}

// TestEnsureSendsTheChecksOfAStart: what every process sends at its start, on a
// store that holds every index. The count is pinned, not read back from
// Indexes: a forty-first check is a decision, not an accident — each is a
// round trip of about a millisecond, and at the engine's default interval of
// 100 ms two or three of them wait a flush when a start follows a write
// (measured 2026-12-05: 234 ms p50, against 41 at the recipe's 5 ms). None carries
// x-helix-await-durable: the server's default awaits a write, and a check is
// one to the server.
func TestEnsureSendsTheChecksOfAStart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dim    uint
		optIn  []Index
		checks int
	}{
		{name: "without a provider", checks: 41}, // 33 of the store, 7 of the task tools and the login (concept.rank and the users' and sessions') and episode.content
		{name: "with a provider: the two vector indexes beside", dim: 3, checks: 43},
		{name: "with the opt-in index last", optIn: []Index{NormalisedIndex()}, checks: 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var queries []string
			var bad []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil:
					bad = append(bad, "unreadable")
				case r.Header.Get("X-Helix-Await-Durable") != "":
					bad = append(bad, "x-helix-await-durable")
				case !strings.Contains(string(body), `"request_type":"write"`) ||
					!strings.Contains(string(body), `"if_not_exists":true`):
					bad = append(bad, "not a CREATE IF NOT EXISTS")
				}
				queries = append(queries, between(body, `"query_name":"`, `"`))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"index": {"kind": "already_active", "index_id": "1", "generation": "1"}}`))
			}))
			t.Cleanup(srv.Close)
			c, err := New(srv.URL)
			require.NoError(t, err)
			t.Cleanup(func() { _ = c.Close() })

			built, err := c.EnsureWith(context.Background(), tc.dim, tc.optIn...)
			require.NoError(t, err)
			require.Empty(t, built, "nothing is built on a store that holds every index")
			mu.Lock()
			defer mu.Unlock()
			require.Empty(t, bad)
			require.Len(t, queries, tc.checks)
			// One request an index, in the order of Indexes, the opt-in last.
			var want []string
			for _, ix := range Indexes(tc.dim) {
				want = append(want, "create_index_"+strings.ReplaceAll(ix.Name, ".", "_"))
			}
			for _, ix := range tc.optIn {
				want = append(want, "create_index_"+strings.ReplaceAll(ix.Name, ".", "_"))
			}
			require.Equal(t, want, queries)
		})
	}
}

// between is the part of body after the first mark and before the quote that
// ends it: "" when the mark is not there.
func between(body []byte, mark, end string) string {
	_, rest, found := strings.Cut(string(body), mark)
	if !found {
		return ""
	}
	return strings.SplitN(rest, end, 2)[0]
}
