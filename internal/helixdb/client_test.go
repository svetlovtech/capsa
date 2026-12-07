package helixdb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/require"
)

// answer is what the fake server answers to one request.
type answer struct {
	status    int
	code      string // the error code; "" for a success
	retryable bool
}

// fakeServer answers POST /v2/query with answers in order, and with a
// success once they are used up. It counts the requests it had.
func fakeServer(t *testing.T, answers ...answer) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/query" {
			http.NotFound(w, r)
			return
		}
		i := int(calls.Add(1)) - 1
		w.Header().Set("Content-Type", "application/json")
		if i >= len(answers) || answers[i].code == "" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(answers[i].status)
		body, _ := json.Marshal(map[string]any{
			"error": answers[i].code, "msg": "fake: " + answers[i].code, "retryable": answers[i].retryable,
		})
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// The names the tests share: the server's two conflict codes and the
// properties the schema's table reads.
const (
	codeConflict        = "transaction_conflict"
	codeUniqueViolation = "unique_constraint_violation"
	bundleIDProp        = "bundle_id"
	bundleProp          = "bundle"
	modeProp            = "mode"
)

// The two 409s the server answers: one committed nothing and may be sent
// again, the other fails again unchanged.
var (
	conflict  = answer{status: http.StatusConflict, code: codeConflict, retryable: true}
	duplicate = answer{status: http.StatusConflict, code: codeUniqueViolation}
)

// fastRetry keeps the test's pauses under a few milliseconds.
var fastRetry = RetryPolicy{Attempts: 5, Base: time.Millisecond, Max: 2 * time.Millisecond}

func TestNewNormalisesTheURL(t *testing.T) {
	t.Run("accepted, with a trailing slash dropped", func(t *testing.T) {
		c, err := New("https://db.example:443/")
		require.NoError(t, err)
		require.Equal(t, "https://db.example:443", c.URL())
	})
	for _, bad := range []string{"", "127.0.0.1:6969", "ftp://db.example", "http://", "db.example"} {
		t.Run("rejected "+bad, func(t *testing.T) {
			_, err := New(bad)
			require.ErrorIs(t, err, ErrInvalidURL)
		})
	}
}

func TestReach(t *testing.T) {
	t.Run("healthy", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"ready":true,"mode":"writer","storage":"open","index_runtime":"ready","blocked_index_entity_count":0}`))
		}))
		t.Cleanup(srv.Close)
		c, err := New(srv.URL)
		require.NoError(t, err)
		h, err := c.Reach(context.Background())
		require.NoError(t, err)
		require.True(t, h.Ready)
		require.Equal(t, "writer", h.Mode)
	})
	t.Run("a status that is not 200 is unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)
		c, err := New(srv.URL)
		require.NoError(t, err)
		_, err = c.Reach(context.Background())
		require.ErrorIs(t, err, ErrUnreachable)
	})
	t.Run("a body that is not the health document", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<html>proxy</html>`))
		}))
		t.Cleanup(srv.Close)
		c, err := New(srv.URL)
		require.NoError(t, err)
		_, err = c.Reach(context.Background())
		require.Error(t, err)
	})
}

func TestDiagnostics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"uptime_secs":8,"checks":[{"id":"storage.durability","category":"storage","status":"warn","summary":"Data is kept in memory only","detail":"In-memory storage loses every write when the server stops.","fix":"Set a data directory"}]}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL)
	require.NoError(t, err)
	checks, err := c.Diagnostics(context.Background())
	require.NoError(t, err)
	require.Equal(t, []Check{{
		ID: "storage.durability", Category: "storage", Status: "warn",
		Summary: "Data is kept in memory only", Detail: "In-memory storage loses every write when the server stops.",
		Fix: "Set a data directory",
	}}, checks)
}

func TestAPIKeyTravelsOnEveryRequest(t *testing.T) {
	var sawQuery, sawHealth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			sawHealth.Store(r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"ready":true}`))
			return
		}
		sawQuery.Store(r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, WithAPIKey("proxy-secret"))
	require.NoError(t, err)
	_, err = c.Reach(context.Background())
	require.NoError(t, err)
	err = c.Exec(context.Background(), helix.ReadQuery("nothing").Returning(), nil)
	require.NoError(t, err)
	require.Equal(t, "Bearer proxy-secret", sawHealth.Load())
	require.Equal(t, "Bearer proxy-secret", sawQuery.Load())
}

func TestRetrySendsAgainOnAConflictOnly(t *testing.T) {
	t.Run("two conflicts, then a success: three sends", func(t *testing.T) {
		srv, calls := fakeServer(t, conflict, conflict)
		c, err := New(srv.URL)
		require.NoError(t, err)
		err = c.Retry(context.Background(), fastRetry, func() error {
			return c.Exec(context.Background(), helix.ReadQuery("x").Returning(), nil)
		})
		require.NoError(t, err)
		require.Equal(t, int32(3), calls.Load())
	})
	t.Run("a unique violation is not sent again", func(t *testing.T) {
		srv, calls := fakeServer(t, duplicate)
		c, err := New(srv.URL)
		require.NoError(t, err)
		err = c.Retry(context.Background(), fastRetry, func() error {
			return c.Exec(context.Background(), helix.ReadQuery("x").Returning(), nil)
		})
		require.True(t, IsUniqueViolation(err))
		require.Equal(t, int32(1), calls.Load())
	})
	t.Run("the attempts run out and the conflict is returned", func(t *testing.T) {
		srv, calls := fakeServer(t, conflict, conflict, conflict, conflict, conflict, conflict)
		c, err := New(srv.URL)
		require.NoError(t, err)
		err = c.Retry(context.Background(), fastRetry, func() error {
			return c.Exec(context.Background(), helix.ReadQuery("x").Returning(), nil)
		})
		require.True(t, IsConflict(err))
		require.Equal(t, int32(5), calls.Load())
	})
	t.Run("a server failure is not sent again", func(t *testing.T) {
		srv, calls := fakeServer(t, answer{status: http.StatusInternalServerError, code: "internal_error"})
		c, err := New(srv.URL)
		require.NoError(t, err)
		err = c.Retry(context.Background(), fastRetry, func() error {
			return c.Exec(context.Background(), helix.ReadQuery("x").Returning(), nil)
		})
		require.Error(t, err)
		require.False(t, IsConflict(err))
		require.Equal(t, int32(1), calls.Load())
	})
	t.Run("a policy with no pause sends again at once", func(t *testing.T) {
		srv, calls := fakeServer(t, conflict, conflict)
		c, err := New(srv.URL)
		require.NoError(t, err)
		err = c.Retry(context.Background(), RetryPolicy{Attempts: 3}, func() error {
			return c.Exec(context.Background(), helix.ReadQuery("x").Returning(), nil)
		})
		require.NoError(t, err)
		require.Equal(t, int32(3), calls.Load())
	})
	t.Run("a pause longer than the budget's rest starts no send after the budget", func(t *testing.T) {
		srv, calls := fakeServer(t, conflict, conflict)
		c, err := New(srv.URL)
		require.NoError(t, err)
		err = c.Retry(context.Background(), RetryPolicy{Base: 200 * time.Millisecond, Budget: 40 * time.Millisecond}, func() error {
			return c.Exec(context.Background(), helix.ReadQuery("x").Returning(), nil)
		})
		require.True(t, IsConflict(err), "the last conflict is returned")
		// One send on any machine: a slow first answer may spend the budget
		// whole, and a quick one leaves a pause that is cut at the budget's end.
		require.Equal(t, int32(1), calls.Load())
	})
	t.Run("a context that ends stops the sends", func(t *testing.T) {
		srv, calls := fakeServer(t, conflict, conflict, conflict)
		c, err := New(srv.URL)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		err = c.Retry(ctx, RetryPolicy{Attempts: 10, Base: 50 * time.Millisecond}, func() error {
			err := c.Exec(ctx, helix.ReadQuery("x").Returning(), nil)
			cancel()
			return err
		})
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, int32(1), calls.Load())
	})
	t.Run("an error of the caller's own is returned as it is", func(t *testing.T) {
		sentinel := errors.New("not the server's answer")
		c, err := New("http://127.0.0.1:1")
		require.NoError(t, err)
		err = c.Retry(context.Background(), fastRetry, func() error { return sentinel })
		require.ErrorIs(t, err, sentinel)
	})
}

func TestCodeOf(t *testing.T) {
	require.Empty(t, CodeOf(nil))
	require.Empty(t, CodeOf(errors.New("plain")))
	require.Equal(t, codeConflict, CodeOf(&helix.HelixError{Kind: helix.ErrorRemote, Code: codeConflict}))
	require.Equal(t, codeConflict, CodeOf(errors.Join(errors.New("x"), &helix.HelixError{Code: codeConflict})))
}

func TestIndexes(t *testing.T) {
	plain := Indexes(0)
	withVectors := Indexes(1024)
	require.Len(t, plain, 41) // the store's 33, the task tools' and the login's 7 (concept.rank, the users and sessions) and episode.content
	require.Len(t, withVectors, 43)

	seen := map[string]bool{}
	for _, ix := range withVectors {
		require.False(t, seen[ix.Name], "the name %s is twice in the schema", ix.Name)
		seen[ix.Name] = true
	}
	for _, name := range []string{IdxChunkVector, IdxEpisodeVec} {
		require.False(t, contains(plain, name), "%s is built only once the width is known", name)
		require.True(t, contains(withVectors, name))
	}
	for _, name := range []string{
		IdxBundleSlug, IdxBundleID, IdxConceptKey, IdxConceptKeyRange, IdxConceptID, IdxConceptBundleID, IdxConceptType, IdxConceptStatus, IdxConceptRank,
		IdxChunkText, IdxChunkPending, IdxChunkQueued, IdxChunkEmbeddingModel,
		IdxEpisodeBundleID, IdxEpisodePending, IdxEpisodeEmbedded, IdxEpisodeSeq, IdxEpisodeSeqEq, IdxEpisodeEmbeddingModel, IdxEpisodeContent,
		IdxMetaName, IdxTagName, IdxTokenName, IdxTokenHash, IdxTokenID,
		IdxAuditSeq, IdxAuditBundleID, IdxAuditAction, IdxAuditChanged, IdxCounterName, IdxCounterNameRange,
		IdxQueryLogAt, IdxQueryLogTool, IdxQueryLogMode, IdxQueryLogNid,
		IdxUserLogin, IdxUserLoginRange, IdxUserID, IdxSessionHash, IdxSessionUserID, IdxSessionExpiresAt,
	} {
		require.True(t, contains(plain, name), "%s is in the schema", name)
	}
	for _, name := range []string{IdxTokenHash, IdxTokenName, IdxConceptKey, IdxAuditSeq, IdxChunkText, IdxTagName} {
		require.True(t, contains(plain, name))
	}
	// The console's login is on the graph: its two labels are
	// the store's, and each of its reads has its index (users.go).
	require.Contains(t, Labels, LabelUser)
	require.Contains(t, Labels, LabelSession)
	// A lookup has its index: by a name, by an id, by the model that made
	// a vector; and the bundle's slug has none — the restriction speaks in ids.
	for _, tc := range []struct{ label, property, name string }{
		{LabelTag, "name", IdxTagName}, {LabelMeta, "name", IdxMetaName}, {LabelAudit, bundleIDProp, IdxAuditBundleID},
		{LabelConcept, bundleIDProp, IdxConceptBundleID}, {LabelEpisode, bundleIDProp, IdxEpisodeBundleID},
		{LabelChunk, "embedding_model", IdxChunkEmbeddingModel}, {LabelEpisode, "embedding_model", IdxEpisodeEmbeddingModel},
		{LabelEpisode, "seq", IdxEpisodeSeq}, {LabelQueryLog, "nid", IdxQueryLogNid}, {LabelQueryLog, modeProp, IdxQueryLogMode},
		{LabelUser, "login", IdxUserLogin}, // the unique one is named where two are built
		{LabelSession, "expires_at", IdxSessionExpiresAt},
	} {
		ix, ok := IndexOf(tc.label, tc.property)
		require.True(t, ok, "%s.%s", tc.label, tc.property)
		require.Equal(t, tc.name, ix.Name)
	}
	for _, tc := range []struct{ label, property string }{
		{LabelConcept, bundleProp}, {LabelEpisode, bundleProp}, {LabelAudit, bundleProp}, {LabelConcept, "path"},
	} {
		_, ok := IndexOf(tc.label, tc.property)
		require.False(t, ok, "%s.%s has no index", tc.label, tc.property)
	}
}

func contains(indexes []Index, name string) bool {
	for _, ix := range indexes {
		if ix.Name == name {
			return true
		}
	}
	return false
}
