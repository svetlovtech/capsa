package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Both HTTP doors answer the four keys of a hit beside its chunk — a snippet,
// the links both ways, the tags and the time of the last change — in their own
// hits: /api/v1's search answers the service's, the admin route its view's. The
// agent's answer the admin route shows is the tool's one shaping: a listing of
// five keys, the four not among them, and the hit's bundle where the search
// named none.
func TestSearchAnswersTheListingKeysOnBothDoors(t *testing.T) {
	f := newV1Fix(t)
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.full)
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), tok, slugOps, "howto/harbor",
		"---\ntype: How-to\ndescription: The harbor's deploy\ntags:\n  - run\n  - ops\n---\nДеплой порта\nПервый шаг.\n")
	require.NoError(t, err)
	_, _, err = f.svc.PutConcept(t.Context(), tok, slugOps, "howto/ship",
		"---\ntype: How-to\n---\nКорабль\nПро [деплой порта](harbor.md).\n")
	require.NoError(t, err)

	// Both concepts are hit by the words, so their snippet is the window around the query's terms: a text within
	// the snippet's bound is answered whole.
	const path, snippet = "howto/harbor", "Деплой порта\nПервый шаг."
	q := url.QueryEscape("деплой порта") + "&bundle=" + slugOps
	// linksOf is what a hit's concept has in the link graph, both ways: the harbor and the ship are
	// joined by one link, howto/x by none.
	linksOf := func(at string) int {
		if at == path || at == "howto/ship" {
			return 1
		}
		return 0
	}
	// of finds the hit of the path asked and reads its four keys.
	of := func(hit map[string]any) (tags []string, links int, updated time.Time, at string) {
		t.Helper()
		at, _ = hit["path"].(string)
		raw, has := hit["tags"]
		if has {
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &tags)
		}
		n, _ := hit["links"].(float64)
		s, _ := hit["updated"].(string)
		updated, _ = time.Parse(time.RFC3339Nano, s)
		return tags, int(n), updated, at
	}
	v1 := call(t, f.h, methodGET, v1Prefix+"/search?q="+q, f.reader, "")
	require.Equal(t, http.StatusOK, v1.status, v1.raw)
	hits := v1.obj()["hits"].([]any)
	require.GreaterOrEqual(t, len(hits), 2, "the harbor and the ship answer")
	for _, raw := range hits {
		hit := raw.(map[string]any)
		tags, links, updated, at := of(hit)
		want := 0
		if at == path || at == "howto/ship" {
			want = 1
		}
		switch at {
		case path:
			assert.Equal(t, snippet, hit["snippet"], "/api/v1: the window of a hit the words matched")
			assert.Equal(t, []string{"run", "ops"}, tags, "/api/v1: the tags in their order")
		case "howto/ship":
			assert.Equal(t, "Корабль\nПро [деплой порта](harbor.md).", hit["snippet"])
			assert.Contains(t, hit, "tags", "/api/v1: the key is in every hit")
			assert.Empty(t, tags, "/api/v1: a concept without tags answers an empty array")
			assert.NotNil(t, tags, "/api/v1: never null")
		}
		assert.Equal(t, want, links, "/api/v1: "+at+": a link both ways is counted at each end")
		assert.False(t, updated.IsZero(), "/api/v1: "+at+": the time of the last change")
	}

	admin := call(t, f.h, methodGET, prefix+"/search?q="+q, f.admin, "")
	require.Equal(t, http.StatusOK, admin.status, admin.raw)
	require.NotEmpty(t, admin.obj()["hits"])
	for _, raw := range admin.obj()["hits"].([]any) {
		hit := raw.(map[string]any)
		_, links, updated, at := of(hit)
		assert.Equal(t, linksOf(at), links, "the admin view: "+at)
		assert.False(t, updated.IsZero(), "the admin view: "+at)
		assert.Contains(t, hit, "snippet", "the admin view: "+at)
		assert.Contains(t, hit, "tags", "the admin view: "+at+": the key is in every hit")
	}
	// The agent's copy is memory_search's default: the five keys — four here, a match under no heading leaving
	// the fifth out, as the type's omitempty does — no bundle since the search named ops, and neither the
	// passage nor the four keys nor the description.
	keys := []string{"path", "title", "score", "snippet"}
	var agent struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(admin.obj()["agent_answer"].(string)), &agent))
	require.NotEmpty(t, agent.Hits)
	for _, hit := range agent.Hits {
		at, _ := hit["path"].(string)
		assert.ElementsMatch(t, keys, slices.Collect(maps.Keys(hit)), "the agent's answer: "+at)
		if at == path {
			assert.Equal(t, snippet, hit["snippet"])
		}
		for _, key := range []string{"text", "description", "tags", "links", "updated", "bundle", "type", "status"} {
			assert.NotContains(t, hit, key, "the agent's answer: %s: %s is fields', not the default's", at, key)
		}
	}

	// A search that names no bundle may answer hits of several bases — the fixture's second beside ops: every hit
	// of the agent's copy says its own, the harbor's ops.
	every := call(t, f.h, methodGET, prefix+"/search?q="+url.QueryEscape("деплой порта"), f.admin, "")
	require.Equal(t, http.StatusOK, every.status, every.raw)
	var wide struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(every.obj()["agent_answer"].(string)), &wide))
	require.NotEmpty(t, wide.Hits)
	for _, hit := range wide.Hits {
		assert.NotEmpty(t, hit["bundle"], "the hit says its base")
		if hit["path"] == path {
			assert.Equal(t, slugOps, hit["bundle"], "the harbor's base")
		}
		assert.ElementsMatch(t, append([]string{"bundle"}, keys...), slices.Collect(maps.Keys(hit)))
	}
}
