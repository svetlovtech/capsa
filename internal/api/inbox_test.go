package api

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// inboxAPI mounts the admin routes over an empty graph with the given
// embeddings provider (nil: none, so the inbox is in mode time) and keeps
// the service's log lines, so that a test can pin what never reaches them.
func inboxAPI(t *testing.T, provider embed.Provider) (*service.Service, http.Handler, string, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	svc := service.New(store.New(testdb.New(t)), provider, slog.New(slog.NewTextHandler(logs, nil)), service.Config{})
	h := NewHandler(svc)
	mux := http.NewServeMux()
	h.Register(mux)
	plaintext, _, err := svc.CreateToken(t.Context(), "test", "admin", []string{store.ScopeAdmin}, nil)
	require.NoError(t, err)
	return svc, mux, plaintext, logs
}

// The inbox route is the agent's own read (Service.Inbox) on the admin API:
// the waiting episodes after the cursor, here in mode time — no provider,
// one group an episode, no candidates — with how many wait and since when.
// A bundle the token may not read answers not found, like an unknown one.
func TestAdminInboxInTimeMode(t *testing.T) {
	svc, h, admin, _ := inboxAPI(t, nil)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "ops", "", "")
	require.NoError(t, err)
	ids := make([]int64, 3)
	for i := range ids {
		ids[i], err = svc.Remember(t.Context(), tok, "ops", fmt.Sprintf("note number %d", i))
		require.NoError(t, err)
	}
	_, err = svc.Remember(t.Context(), tok, "other", "another bundle's note")
	require.NoError(t, err)

	r := call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Equal(t, "ops", body["bundle"])
	assert.Equal(t, float64(3), body["remaining"])
	assert.Contains(t, body, "oldest_at")
	assert.Equal(t, "time", body["mode"])
	assert.Contains(t, body["fallback_reason"], "no embedding provider")
	assert.NotContains(t, body, "truncated")
	clusters, _ := body["clusters"].([]any)
	require.Len(t, clusters, 3, "one group an episode, in id order")
	for k, c := range clusters {
		group, _ := c.(map[string]any)
		assert.Equal(t, []any{float64(ids[k])}, group["episodes"])
		assert.Empty(t, group["suggest"], "no suggestion without a vector")
		assert.Empty(t, group["candidates"])
	}
	episodes, _ := body["episodes"].([]any)
	require.Len(t, episodes, 3)
	first, _ := episodes[0].(map[string]any)
	assert.Equal(t, float64(ids[0]), first["id"])
	assert.Equal(t, "note number 0", first["text"])
	assert.Equal(t, "admin", first["actor"], "the token that remembered it")
	assert.Equal(t, float64(len("note number 0")), first["bytes"])
	assert.Empty(t, body["candidates"])

	// The cursor and the limit.
	r = call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/inbox?after=%d&limit=1", ids[0]), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	episodes, _ = body["episodes"].([]any)
	require.Len(t, episodes, 1)
	assert.Equal(t, float64(ids[1]), episodes[0].(map[string]any)["id"])
	assert.Equal(t, true, body["truncated"], "one more waits")
	assert.Equal(t, float64(ids[1]), body["next_cursor"])
	assert.Equal(t, float64(3), body["remaining"], "the count is the queue's, not the page's")

	for name, tc := range map[string]struct {
		path string
		want int
	}{
		"a negative cursor": {"ops/episodes/inbox?after=-1", http.StatusBadRequest},
		"an unknown bundle": {"ghost/episodes/inbox", http.StatusNotFound},
		"a read token":      {"ops/episodes/inbox", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			bearer := admin
			if tc.want == http.StatusForbidden {
				bearer, _, err = svc.CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
				require.NoError(t, err)
			}
			assert.Equal(t, tc.want, call(t, h, "GET", "/api/admin/bundles/"+tc.path, bearer, "").status)
		})
	}

	// A restricted admin token: its own bundle answers, a foreign one is
	// not found — as the log answers.
	restricted, _, err := svc.CreateToken(t.Context(), "test", "restricted", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox", restricted, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", "/api/admin/bundles/other/episodes/inbox", restricted, "").status)
}

// With q the route is memory_inbox's own read by words: the waiting episodes
// of the bundle whose words match, best first with a score, no cursor — in
// mode time here, no provider being set. An episode of another bundle is
// never a hit and a marked one is in no answer; q with after is refused, and
// a token's restriction holds as on the listing.
func TestAdminInboxByWords(t *testing.T) {
	svc, h, admin, _ := inboxAPI(t, nil)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "ops", "", "")
	require.NoError(t, err)
	harbor, err := svc.Remember(t.Context(), tok, "ops", "the harbor bridge opens at dawn: harbor at dawn")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), tok, "ops", "a wholly different matter about tax forms")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), tok, "other", "a harbor in another bundle")
	require.NoError(t, err)

	r := call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox?q=harbor", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Equal(t, "ops", body["bundle"])
	assert.Equal(t, "time", body["mode"])
	assert.Equal(t, float64(2), body["remaining"], "the count is the queue's, not the hits'")
	episodes, _ := body["episodes"].([]any)
	require.Len(t, episodes, 1, "the one episode of the bundle that says the word", r.raw)
	first, _ := episodes[0].(map[string]any)
	assert.Equal(t, float64(harbor), first["id"])
	assert.Greater(t, first["score"], float64(0))
	assert.Equal(t, "the harbor bridge opens at dawn: harbor at dawn", first["text"])
	assert.NotContains(t, body, "next_cursor", "the words' page has no cursor")

	// The words alone: the terms are ORed and the episode that says more of
	// them ranks first; a text with no letter or digit finds nothing; an
	// episode of another bundle is never a hit; a marked one is in no answer.
	other, err := svc.Remember(t.Context(), tok, "ops", "the harbor pilot retired in may")
	require.NoError(t, err)
	body = call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox?q=harbor+may", admin, "").obj()
	episodes, _ = body["episodes"].([]any)
	require.Len(t, episodes, 2, "both episodes of the bundle that say harbor")
	assert.Equal(t, float64(other), episodes[0].(map[string]any)["id"], "it says both words")
	assert.Equal(t, float64(harbor), episodes[1].(map[string]any)["id"])
	body = call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox?q=%22%3F%21%22", admin, "").obj()
	episodes, _ = body["episodes"].([]any)
	assert.Empty(t, episodes)
	_, err = svc.Consolidate(t.Context(), tok, "ops", []int64{other}, service.OutcomeNoop, nil, "")
	require.NoError(t, err)
	body = call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox?q=may", admin, "").obj()
	episodes, _ = body["episodes"].([]any)
	assert.Empty(t, episodes, "the marked episode is in no answer")

	reader, _, err := svc.CreateToken(t.Context(), "test", "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	restricted, _, err := svc.CreateToken(t.Context(), "test", "restricted", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		path   string
		bearer string
		want   int
	}{
		"q with a cursor":    {fmt.Sprintf("ops/episodes/inbox?q=harbor&after=%d", harbor), admin, http.StatusBadRequest},
		"q past its 200":     {"ops/episodes/inbox?q=" + strings.Repeat("a", 201), admin, http.StatusBadRequest},
		"an unknown bundle":  {"ghost/episodes/inbox?q=harbor", admin, http.StatusNotFound},
		"a read token":       {"ops/episodes/inbox?q=harbor", reader, http.StatusForbidden},
		"a restricted token": {"other/episodes/inbox?q=harbor", restricted, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, call(t, h, "GET", "/api/admin/bundles/"+tc.path, tc.bearer, "").status)
		})
	}
}

// With a provider the inbox is what memory_inbox answers: the episodes
// grouped by likeness, a group's suggestion a heuristic, and its candidates
// — the concepts nearest to it, best first, with the heading and the excerpt
// of the best chunk.
func TestAdminInboxInVectorMode(t *testing.T) {
	svc, h, admin, _ := inboxAPI(t, embed.NewFake(store.VectorDim))
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "ops", "", "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, "ops", "notes/harbor", "---\ntype: Note\n---\nthe harbor bridge opens at dawn\n")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), tok, "ops", "the harbor bridge opens at dawn")
	require.NoError(t, err)
	_, err = svc.Remember(t.Context(), tok, "ops", "a wholly different matter about tax forms")
	require.NoError(t, err)

	r := call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Equal(t, "vector", body["mode"])
	assert.NotContains(t, body, "fallback_reason")
	clusters, _ := body["clusters"].([]any)
	require.NotEmpty(t, clusters)
	first, _ := clusters[0].(map[string]any)
	assert.Equal(t, "update", first["suggest"], r.raw)
	assert.Equal(t, []any{"notes/harbor"}, first["candidates"])
	candidates, _ := body["candidates"].([]any)
	require.Len(t, candidates, 1)
	c, _ := candidates[0].(map[string]any)
	assert.Equal(t, "notes/harbor", c["path"])
	assert.Equal(t, "Note", c["type"])
	assert.Greater(t, c["score"], float64(0))
	assert.Contains(t, c["excerpt"], "harbor bridge")
	for _, key := range []string{"heading", "title", "status", "trust_tier", "version"} {
		assert.Contains(t, c, key)
	}
	// The answer carries scores, never a vector.
	assert.NotContains(t, r.raw, `"vector":`)
	assert.NotContains(t, r.raw, `"embedding":`)
}

// One waiting episode whole, in windows: up to 4 KiB with the offset of the
// rest. A consolidated episode is no longer the inbox's; a number that is
// no episode, and a bundle the token may not read, answer not found.
func TestAdminInboxEpisode(t *testing.T) {
	svc, h, admin, _ := inboxAPI(t, nil)
	tok, err := svc.Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", "ops", "", "")
	require.NoError(t, err)
	short, err := svc.Remember(t.Context(), tok, "ops", "a short note")
	require.NoError(t, err)
	long, err := svc.Remember(t.Context(), tok, "ops", strings.Repeat("é", 3000))
	require.NoError(t, err)
	done, err := svc.Remember(t.Context(), tok, "ops", "junk to clear")
	require.NoError(t, err)
	foreign, err := svc.Remember(t.Context(), tok, "other", "another bundle's note")
	require.NoError(t, err)
	_, err = svc.Consolidate(t.Context(), tok, "ops", []int64{done}, service.OutcomeNoop, nil, "")
	require.NoError(t, err)

	r := call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/%d", short), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body := r.obj()
	assert.Equal(t, "ops", body["bundle"])
	assert.Equal(t, float64(short), body["id"])
	assert.Equal(t, "a short note", body["text"])
	assert.Equal(t, float64(len("a short note")), body["bytes"])
	assert.Equal(t, "admin", body["actor"], "the token that remembered it")
	assert.NotContains(t, body, "truncated")
	assert.Empty(t, body["cited_by"])

	// A long one: 4 KiB at a character's edge — é is two bytes, so 2048 of
	// them — then the rest from the offset the answer names.
	r = call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/%d", long), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	assert.Equal(t, 4096, len(body["text"].(string)))
	assert.Equal(t, strings.Repeat("é", 2048), body["text"])
	assert.Equal(t, true, body["truncated"])
	assert.Equal(t, float64(4096), body["next_offset"])
	next := int(body["next_offset"].(float64))
	r = call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/%d?offset=%d", long, next), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	body = r.obj()
	assert.Equal(t, strings.Repeat("é", 952), body["text"])
	assert.Equal(t, float64(next), body["offset"])
	assert.NotContains(t, body, "truncated", "the end of the episode")
	r = call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/%d?limit=10", short), admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, "a short no", r.obj()["text"], "the limit is bytes")

	for name, tc := range map[string]struct {
		path string
		want int
	}{
		"an offset past the end":  {fmt.Sprintf("ops/episodes/%d?offset=9999", short), http.StatusBadRequest},
		"a negative limit":        {fmt.Sprintf("ops/episodes/%d?limit=-1", short), http.StatusBadRequest},
		"an id that is no number": {"ops/episodes/inboxx", http.StatusBadRequest},
		"zero":                    {"ops/episodes/0", http.StatusBadRequest},
		"no such episode":         {"ops/episodes/999", http.StatusNotFound},
		"a consolidated episode":  {fmt.Sprintf("ops/episodes/%d", done), http.StatusNotFound},
		"an unknown bundle":       {"ghost/episodes/1", http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, call(t, h, "GET", "/api/admin/bundles/"+tc.path, admin, "").status)
		})
	}
	// Another bundle's episode answers not found through its own bundle,
	// and a foreign bundle is not found to a restricted token.
	restricted, _, err := svc.CreateToken(t.Context(), "test", "restricted", []string{store.ScopeAdmin}, []string{"ops"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/%d", foreign), admin, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/other/episodes/%d", foreign), restricted, "").status)
}

// An episode's text is content a signed-in person reads; it never reaches a
// log line — on either route, in either mode. The mark's own line is in the
// log, so the capture is proven to work.
func TestAdminInboxLogsNoEpisodeText(t *testing.T) {
	const secret = "the-queue-keeps-this-to-the-screen-7f3a9c"
	for name, provider := range map[string]embed.Provider{"time": nil, "vector": embed.NewFake(store.VectorDim)} {
		t.Run(name, func(t *testing.T) {
			svc, h, admin, logs := inboxAPI(t, provider)
			tok, err := svc.Authenticate(t.Context(), admin)
			require.NoError(t, err)
			_, err = svc.CreateBundle(t.Context(), "admin", "ops", "", "")
			require.NoError(t, err)
			id, err := svc.Remember(t.Context(), tok, "ops", secret)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/bundles/ops/episodes/inbox", admin, "").status)
			require.Equal(t, http.StatusOK, call(t, h, "GET", fmt.Sprintf("/api/admin/bundles/ops/episodes/%d", id), admin, "").status)
			require.Equal(t, http.StatusOK, call(t, h, "GET", "/api/admin/bundles/ops/episodes", admin, "").status)
			require.Equal(t, http.StatusOK, call(t, h, "POST", "/api/admin/bundles/ops/episodes/consolidate", admin,
				fmt.Sprintf(`{"episodes":[%d],"outcome":"noop"}`, id)).status)
			require.Contains(t, logs.String(), "capsa: episodes consolidated", "the service's lines are captured")
			assert.NotContains(t, logs.String(), secret)
			assert.NotContains(t, logs.String(), admin, "nor a token")
		})
	}
}
