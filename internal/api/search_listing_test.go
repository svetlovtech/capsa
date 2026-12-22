package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Both HTTP doors answer the four keys of a hit that memory_search's listing
// carries — a snippet, the links both ways, the tags and the time of the last
// change: /api/v1's search in its hits, the admin route in its own view and
// in the agent's answer it shows. They are the service's hit and the tool's
// one shaping.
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

	const path, snippet = "howto/harbor", "Деплой порта"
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
	v1 := call(t, f.h, methodGET, V1Prefix+"/search?q="+q, f.reader, "")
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
			assert.Equal(t, snippet, hit["snippet"], "/api/v1: the first line holding a term of the query")
			assert.Equal(t, []string{"run", "ops"}, tags, "/api/v1: the tags in their order")
		case "howto/ship":
			assert.Equal(t, "Про [деплой порта](harbor.md).", hit["snippet"])
			assert.Contains(t, hit, "tags", "/api/v1: the key is in every hit")
			assert.Empty(t, tags, "/api/v1: a concept without tags answers an empty array")
			assert.NotNil(t, tags, "/api/v1: never null")
		}
		assert.Equal(t, want, links, "/api/v1: "+at+": a link both ways is counted at each end")
		assert.False(t, updated.IsZero(), "/api/v1: "+at+": the time of the last change")
	}

	admin := call(t, f.h, methodGET, Prefix+"/search?q="+q, f.admin, "")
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
	var agent struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal([]byte(admin.obj()["agent_answer"].(string)), &agent))
	require.NotEmpty(t, agent.Hits)
	for _, hit := range agent.Hits {
		tags, links, updated, at := of(hit)
		assert.Equal(t, linksOf(at), links, "the agent's answer: "+at)
		assert.False(t, updated.IsZero(), "the agent's answer: "+at)
		assert.Contains(t, hit, "snippet", "the agent's answer: "+at)
		if at == path {
			assert.Equal(t, snippet, hit["snippet"])
			assert.Equal(t, []string{"run", "ops"}, tags)
		}
		assert.NotContains(t, hit, "text", "the agent's answer is a listing")
	}
}
