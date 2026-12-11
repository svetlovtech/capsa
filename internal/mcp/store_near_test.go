package mcp

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The file a create stores, as the near tests write it: worded like the
// three concepts of seedClaimContext, with a description after the title.
const (
	storeNearPath  = "notes/deploying"
	storeNearTitle = claimContextTitle
)

var storeNearFile = "---\ntype: Note\ntitle: " + storeNearTitle + "\ndescription: How the payment service is deployed\n---\nThe deploy goes through ansible."

// nearOf reads the answer's near.
func nearOf(t *testing.T, answer map[string]any) map[string]any {
	t.Helper()
	n, ok := answer["near"].(map[string]any)
	require.True(t, ok, "the answer carries near: %s", compact(t, answer))
	return n
}

// nearestThree holds a near to the bundle's shape: no task and never the
// new path itself; with like, the concepts written like the new one's title
// are the three first, nearest first.
func nearestThree(t *testing.T, n map[string]any, like []string) []map[string]any {
	t.Helper()
	rows := contextRows(t, n, "related")
	require.NotEmpty(t, rows)
	got := rowPaths(rows)
	if len(like) > 0 {
		assert.Subset(t, got[:min(3, len(got))], like, "the ones written like the new concept come first")
	}
	assert.NotContains(t, got, storeNearPath, "never the new path itself")
	for _, row := range rows {
		assert.NotEqual(t, okf.TaskType, row[keyType], "%s: never a task", row[keyPath])
		assert.Equal(t, []string{keyPath, "score", keyStatus, "title", "trust_tier", keyType}, sortedKeys(t, row), "a hit is a way in: no text, no heading, no description")
	}
	return rows
}

// sortedKeys are an object's keys, sorted.
func sortedKeys(t *testing.T, m map[string]any) []string {
	t.Helper()
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// newFixtureWith builds the fixture around a service of the test's own.
func newFixtureWith(t *testing.T, svc *service.Service) *fixture {
	t.Helper()
	f := &fixture{svc: svc, plain: map[string]string{}}
	f.srv = New(svc, Options{Version: testVersion})
	for name, scopes := range map[string][]string{tokenReader: {store.ScopeRead}, tokenWriter: {store.ScopeRead, store.ScopeWrite}} {
		plain, _, err := svc.CreateToken(t.Context(), testCompany, name, scopes, nil)
		require.NoError(t, err)
		f.plain[name] = plain
	}
	return f
}

// newFixtureWithoutProvider is the fixture of an installation with no
// embeddings provider: the word search answers.
func newFixtureWithoutProvider(t *testing.T) *fixture {
	t.Helper()
	svc := service.New(store.New(testdb.New(t)), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	return newFixtureWith(t, svc)
}

// searchRefuser passes every request to the server but the search's, once
// armed: a request whose body carries the vector search is answered with an
// error before it leaves.
type searchRefuser struct {
	base http.RoundTripper
	on   atomic.Bool
}

func (r *searchRefuser) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.on.Load() && req.Body != nil {
		body, _ := io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte("query_vector")) { // the vector search's request alone carries it
			return nil, errors.New("refused: the search")
		}
	}
	return r.base.RoundTrip(req)
}

// newFixtureWithRefusedSearch arms the refuser after seed: everything a
// test stores goes through, and the search alone fails.
func newFixtureWithRefusedSearch(t *testing.T) (*fixture, *searchRefuser) {
	t.Helper()
	base := testdb.New(t)
	tr := &searchRefuser{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: tr}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	f := newFixtureWith(t, service.New(store.New(client), embed.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{}))
	return f, tr
}

// memory_store of a new path answers near — the concepts nearest to the new
// one, a way in each — and an update answers none; more candidates than
// three answer three; the query log holds no row of it.
func TestStoreAnswersNearOnACreate(t *testing.T) {
	f := newFixture(t)
	seedClaimContext(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])
	args := `{"bundle":"kb","path":"` + storeNearPath + `","content":` + js(storeNearFile) + `}`

	r := e.must(toolMemoryStore, args)
	assert.Equal(t, true, r["created"])
	n := nearOf(t, r)
	assert.Equal(t, "hybrid", n["mode"])
	assert.NotContains(t, n, "fallback_reason")
	assert.NotContains(t, n, "truncated", "three short hits fit: %s", compact(t, n))
	rows := nearestThree(t, n, claimContextNearPaths)
	assert.Len(t, rows, 3, "the nearest three, and no more")
	assert.NotContains(t, compact(t, n), claimContextTask)

	// More candidates than three: five more written like it, and the answer
	// is still three.
	for path, title := range map[string]string{"notes/playbook": "Deploy playbooks", "notes/rolling": "Rolling deploys", "notes/stack": "The service stack"} {
		f.put(t, claimContextSlug, path, "---\ntype: Note\ntitle: "+title+"\n---\n"+title+" in short.")
	}
	r = e.must(toolMemoryStore, args2("notes/deploying-again"))
	assert.Len(t, nearestThree(t, nearOf(t, r), nil), 3)

	// An update answers none, and its answer carries no near at all.
	r = e.must(toolMemoryStore, `{"bundle":"kb","path":"`+storeNearPath+`","content":`+js(strings.Replace(storeNearFile, "goes through", "went through", 1))+`}`)
	assert.Equal(t, false, r["created"])
	_, has := r["near"]
	assert.False(t, has, "an update answers no near")
	assert.NotContains(t, compact(t, r), `"near"`)

	logged, err := f.svc.RecentQueries(t.Context(), 10)
	require.NoError(t, err)
	assert.Empty(t, logged, "the near search writes no row of the query log")
}

// args2 is a create of the new concept's file at another path.
func args2(path string) string {
	return `{"bundle":"kb","path":"` + path + `","content":` + js(storeNearFile) + `}`
}

// Without an embeddings provider near answers by words with the reason; a
// token restricted to another bundle never meets a foreign concept; long
// titles are cut — the farthest dropped, a hit never shortened — and a
// search that fails leaves the write stored, near absent of hits and
// saying why.
func TestStoreAnswersNearWithoutProviderWithinItsBoundAndWhenTheSearchFails(t *testing.T) {
	// No provider: the word search answers.
	f := newFixtureWithoutProvider(t)
	seedClaimContext(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])
	n := nearOf(t, e.must(toolMemoryStore, args2(storeNearPath)))
	assert.Equal(t, "fts", n["mode"])
	assert.Equal(t, "no embedding provider configured", n["fallback_reason"])
	assert.Len(t, nearestThree(t, n, claimContextNearPaths), 3)

	// A token restricted to another bundle meets that bundle's concepts
	// alone — never the six of the first bundle, three of them written more
	// like the title than the one it may read.
	g := newFixture(t)
	seedClaimContext(t, g)
	g.put(t, "other", "notes/elsewhere", "---\ntype: Note\ntitle: "+storeNearTitle+"\n---\nElsewhere.")
	plain, _, err := g.svc.CreateToken(t.Context(), testCompany, "restricted", []string{store.ScopeRead, store.ScopeWrite}, []string{"other"})
	require.NoError(t, err)
	r := g.endpoint(t, plain).must(toolMemoryStore, `{"bundle":"other","path":"`+storeNearPath+`","content":`+js(storeNearFile)+`}`)
	assert.Equal(t, []string{"notes/elsewhere"}, rowPaths(contextRows(t, nearOf(t, r), "related")), "the token's bundles alone")

	// Long titles: the bound of 600 bytes holds one hit whole, the rest is
	// dropped, and truncated says so.
	h := newFixture(t)
	long := strings.Repeat("Deploy the payment service with ansible ", 6)
	for _, path := range []string{"notes/long-a", "notes/long-b", "notes/long-c"} {
		h.put(t, claimContextSlug, path, "---\ntype: Note\ntitle: "+long+"\n---\n"+long)
	}
	e = h.endpoint(t, h.plain[tokenWriter])
	r = e.must(toolMemoryStore, args2(storeNearPath))
	n = nearOf(t, r)
	assert.Equal(t, true, n["truncated"], "three long hits do not fit 600 bytes")
	assert.LessOrEqual(t, len(compact(t, n)), nearBytes, "near is fitted to its bound")
	rows := contextRows(t, n, "related")
	assert.NotEmpty(t, rows)
	assert.Less(t, len(rows), 3)
	for _, row := range rows {
		assert.Equal(t, strings.TrimSpace(long), row["title"], "a hit is never shortened")
	}

	// A search whose vector leg fails in the store: the write is stored, the words answer
	// the near view and say which leg failed — never a failed write, never the provider blamed.
	i, tr := newFixtureWithRefusedSearch(t)
	tr.on.Store(true)
	e = i.endpoint(t, i.plain[tokenWriter])
	r = e.must(toolMemoryStore, args2(storeNearPath))
	assert.Equal(t, true, r["created"], "the write is not the read's to fail")
	assert.EqualValues(t, 1, r[keyVersion])
	n = nearOf(t, r)
	assert.Contains(t, n["fallback_reason"], "vector search failed")
	assert.NotContains(t, n["fallback_reason"], "embedding provider failed", "the store failed, not the provider")
	assert.Empty(t, contextRows(t, n, "related"))
	assert.Equal(t, "fts", n["mode"], "the words answered the leg the provider failed")
	got := e.must(toolMemoryGet, `{"bundle":"kb","path":"`+storeNearPath+`"}`)
	assert.Equal(t, storeNearTitle, got["title"], "the concept is stored")
}

// The output schema grows by the optional property alone: near is an object
// the answer may leave out, its hits a way in each. The schema is derived
// here as addTool derives it when a server first registers the tool — putTool
// carries none before that, and under -shuffle this runs before any server.
func TestStoreOutputSchemaCarriesNearAsOptional(t *testing.T) {
	schema, err := jsonschema.For[putOutput](nil)
	require.NoError(t, err)
	slimOutput(schema)
	raw := compact(t, schema)
	assert.Contains(t, raw, `"near"`)
	near, ok := schema.Properties["near"]
	require.True(t, ok, "near is a property of the answer")
	for _, key := range []string{"mode", "fallback_reason", "truncated", "related"} {
		assert.Contains(t, near.Properties, key)
	}
	assert.Nil(t, schema.Required, "the answer's schema requires nothing: near is optional")
}

// fitNear keeps what fits as it is and drops the farthest first.
func TestFitNearDropsTheFarthestFirst(t *testing.T) {
	hit := func(p string) nearHit {
		return nearHit{Path: p, Type: "Note", Title: "T", Status: "draft", TrustTier: "unverified", Score: 1}
	}
	n := &nearView{Mode: "vector", Related: []nearHit{hit("a"), hit("b"), hit("c")}}
	assert.Same(t, n, fitNear(n, 600), "within the bound, as it is")
	bound := jsonBytes(&nearView{Mode: "vector", Related: []nearHit{hit("a"), hit("b")}}) + 20
	got := fitNear(n, bound)
	assert.True(t, got.Truncated)
	assert.Equal(t, []string{"a", "b"}, rowPathsOf(got.Related), "the nearest stay")
}

// rowPathsOf are the view's paths, in their order.
func rowPathsOf(hits []nearHit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Path)
	}
	return out
}
