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
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/require"
)

// operationStatus is a server's answer to GET-the-status, shaped as the
// server shapes it: every field the SDK requires.
func operationStatus(status string, extra map[string]any) map[string]any {
	body := map[string]any{
		"status": status, "operation_id": "9d15bc54-da37-4558-9cef-6a947ac3d87a",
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
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.Contains(string(body), `"request_type":"write"`):
					creates++
					if strings.Contains(string(body), `"property":"hash"`) {
						_, _ = w.Write([]byte(`{"index": {"kind": "accepted", "operation_id": "` + id + `", "index_id": "1", "generation": "1"}}`))
						return
					}
					_, _ = w.Write([]byte(`{"index": {"kind": "already_active", "index_id": "1", "generation": "1"}}`))
				case polls < len(tc.statuses):
					out, _ := json.Marshal(map[string]any{"status": tc.statuses[polls]})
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
				// token.hash is the eighth of fourteen: the error stops Ensure there.
				require.Empty(t, built)
				require.Equal(t, 8, creates)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{IdxTokenHash}, built)
			require.Equal(t, 14, creates)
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
		require.Contains(t, req.Query.Read.Entries[0].Query.Root, "get_index_operation")
		if polls < len(statuses) {
			body, _ := json.Marshal(map[string]any{"status": statuses[polls]})
			polls++
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	require.NoError(t, err)
	ix := Index{IdxTokenHash, helix.NodeUniqueEqualityIndex(LabelToken, "hash")}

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
	require.NoError(t, c.Drop(context.Background(), Index{IdxUserLogin, helix.NodeUniqueEqualityIndex(LabelUser, "login")}))
}
