package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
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

// newFixtureWith builds the fixture around a service of the test's own, over the
// store it reads: the store's wake reaches the server, as newFixture wires it.
func newFixtureWith(t *testing.T, repo store.Store, svc *service.Service) *fixture {
	t.Helper()
	f := &fixture{svc: svc, plain: map[string]string{}, wake: feedsignal.New()}
	repo.SetWake(f.wake)
	f.srv = New(svc, &Options{Version: testVersion, Wake: f.wake})
	for name, scopes := range map[string][]string{tokenReader: {store.ScopeRead}, tokenWriter: {store.ScopeRead, store.ScopeWrite}} {
		plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, name, scopes, nil)
		require.NoError(t, err)
		f.plain[name] = plain
	}
	return f
}

// newFixtureWithoutProvider is the fixture of an installation with no
// embeddings provider: the word search answers.
func newFixtureWithoutProvider(t *testing.T) *fixture {
	t.Helper()
	repo := teststore.Store(t)
	svc := service.New(repo, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	return newFixtureWith(t, repo, svc)
}

// searchRefuser is a store whose vector search fails, once armed: every other
// read and write goes through to the store it wraps — the vector search alone.
type searchRefuser struct {
	store.Store
	on atomic.Bool
}

func (r *searchRefuser) SearchVector(ctx context.Context, query []float32, f *store.Filter, limit int) ([]store.Hit, error) {
	if r.on.Load() {
		return nil, errors.New("refused: the search")
	}
	return r.Store.SearchVector(ctx, query, f, limit)
}

// newFixtureWithRefusedSearch arms the refuser after seed: everything a
// test stores goes through, and the search alone fails.
func newFixtureWithRefusedSearch(t *testing.T) (*fixture, *searchRefuser) {
	t.Helper()
	tr := &searchRefuser{Store: teststore.Store(t)}
	svc := service.New(tr, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	return newFixtureWith(t, tr, svc), tr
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
	assert.Equal(t, "vector", n["mode"], "the vector search by name, whatever the service's default")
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

// Without an embeddings provider near answers by words with the reason — no cosine stands, so no
// warning; a token restricted to another bundle never meets a foreign concept; long titles are cut — the
// farthest dropped, a hit never shortened — and a search the store refuses leaves the write stored, near
// saying it could not be read.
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
	plain, _, err := g.svc.Tokens().CreateToken(t.Context(), testCompany, "restricted", []string{store.ScopeRead, store.ScopeWrite}, []string{"other"})
	require.NoError(t, err)
	r := g.endpoint(t, plain).must(toolMemoryStore, `{"bundle":"other","path":"`+storeNearPath+`","content":`+js(storeNearFile)+`}`)
	assert.Equal(t, []string{"notes/elsewhere"}, rowPaths(contextRows(t, nearOf(t, r), "related")), "the token's bundles alone")

	// Long titles, worded away from the new concept so that no warning stands beside them: the bound of
	// 600 bytes holds one hit whole, the rest is dropped, and truncated says so.
	h := newFixture(t)
	long := strings.Repeat("Rolling releases of the billing stack through CI ", 6)
	for _, path := range []string{"notes/long-a", "notes/long-b", "notes/long-c"} {
		h.put(t, claimContextSlug, path, "---\ntype: Note\ntitle: "+long+"\n---\n"+long)
	}
	e = h.endpoint(t, h.plain[tokenWriter])
	r = e.must(toolMemoryStore, args2(storeNearPath))
	n = nearOf(t, r)
	assert.Equal(t, true, n["truncated"], "three long hits do not fit 600 bytes")
	assert.LessOrEqual(t, len(compact(t, n)), nearBytes, "near is fitted to its bound")
	rows := contextRows(t, n, "related")
	assert.NotEmpty(t, rows, "the near: %s", compact(t, n))
	assert.Less(t, len(rows), 3)
	for _, row := range rows {
		assert.Equal(t, strings.TrimSpace(long), row["title"], "a hit is never shortened")
	}

	// A search whose vector leg fails in the store: the write is stored, and the near — the vector
	// search's read, by name — could not be made: near says so, names no mode and no leg, and never a
	// failed write, never the provider blamed.
	i, tr := newFixtureWithRefusedSearch(t)
	tr.on.Store(true)
	e = i.endpoint(t, i.plain[tokenWriter])
	r = e.must(toolMemoryStore, args2(storeNearPath))
	assert.Equal(t, true, r["created"], "the write is not the read's to fail")
	assert.EqualValues(t, 1, r[keyVersion])
	n = nearOf(t, r)
	assert.Equal(t, nearUnreadReason, n["fallback_reason"], "the store failed, not the provider")
	assert.Equal(t, "", n["mode"], "no leg answered the mirror")
	assert.Empty(t, contextRows(t, n, "related"))
	assertNoWarning(t, r, "a near that could not be read")
	got := e.must(toolMemoryGet, `{"bundle":"kb","path":"`+storeNearPath+`"}`)
	assert.Equal(t, storeNearTitle, got["title"], "the concept is stored")
}

// The output schema grows by the optional property alone: near is an object
// the answer may leave out, its hits a way in each, and the warning of a
// near-duplicate beside it. The schema is derived here as addTool derives it
// when a server first registers the tool — putTool carries none before that,
// and under -shuffle this runs before any server.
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
	warning, ok := schema.Properties["warning"]
	require.True(t, ok, "warning is a property of the answer")
	assert.Contains(t, warning.Properties, "near_duplicate")
	assert.Contains(t, warning.Properties, "text")
	assert.Nil(t, schema.Required, "the answer's schema requires nothing: near and warning are optional")
}

// fitNear keeps what fits as it is and drops the farthest first.
func TestFitNearDropsTheFarthestFirst(t *testing.T) {
	hit := func(p string) nearHit {
		return nearHit{Path: p, Type: "Note", Title: "T", Status: "draft", TrustTier: "unverified", Score: 1}
	}
	n := &nearView{Mode: "vector", Related: []nearHit{hit("a"), hit("b"), hit("c")}}
	got, warning := fitNear(n, nil, 600)
	assert.Same(t, n, got, "within the bound, as it is")
	assert.Nil(t, warning)
	bound := jsonBytes(nearParts{Near: &nearView{Mode: "vector", Truncated: true, Related: []nearHit{hit("a"), hit("b")}}})
	got, _ = fitNear(n, nil, bound)
	assert.True(t, got.Truncated)
	assert.Equal(t, []string{"a", "b"}, rowPathsOf(got.Related), "the nearest stay")
}

// nearWarningOf answers the warning over the hits that carry a cosine — the vector leg's — at the bound or
// closer (the bound's edge stands), the nearest first, with its sentence; a hit with no cosine is another
// leg's, whatever its score, and the mode's name decides nothing.
func TestNearWarningStandsOnTheCosine(t *testing.T) {
	at, over, under := float32(nearDuplicateScore), float32(0.97), float32(0.84)
	hits := []nearHit{{Path: "a", Cosine: &over, Score: over}, {Path: "b", Cosine: &at, Score: at}, {Path: "c", Cosine: &under, Score: under}, {Path: "d", Score: 1}}
	for _, mode := range []string{"vector", "vector+rerank", "hybrid", "fts", "similar", ""} {
		w := nearWarningOf(&nearView{Mode: mode, Related: hits})
		require.NotNil(t, w, mode)
		assert.Equal(t, []string{"a", "b"}, duplicatePathsOf(w.NearDuplicate), "%s: those at the bound or closer, the nearest first", mode)
		assert.Equal(t, at, w.NearDuplicate[1].Score, "%s: the edge of the bound stands, with its score", mode)
		assert.Equal(t, "2 concepts stand near this one at 0.85 or closer: read them and update one instead of keeping a copy", w.Text)
	}
	one := nearWarningOf(&nearView{Mode: "vector", Related: hits[:1]})
	assert.Equal(t, "1 concept stands near this one at 0.85 or closer: read it and update it instead of keeping a copy", one.Text)
	assert.Nil(t, nearWarningOf(&nearView{Mode: "vector", Related: hits[2:3]}), "below the bound: no warning")
	assert.Nil(t, nearWarningOf(&nearView{Mode: "vector", Related: hits[3:]}), "a hit with no cosine is not the vector leg's, whatever its score")
	assert.Nil(t, nearWarningOf(&nearView{Mode: "vector", Related: []nearHit{}}), "nothing near: no warning")
	assert.Nil(t, nearWarningOf(&nearView{Fallback: "the concept has neither a title nor a description to search by", Related: []nearHit{}}), "neither a title nor a description: no cosine, no warning")
}

// nearViewOf shows the cosine of a hit the vector leg placed — one number for the list and for the warning,
// never above 1 — and keeps the word search's score for a hit another leg placed; the cosine is not a key.
func TestNearViewShowsTheCosine(t *testing.T) {
	pure, above, worded := float32(0.93), float32(1.0000001), float32(12.5)
	n := &service.Near{Mode: service.ModeVector, Related: []service.Hit{
		{Path: "a", Score: 0.99, Cosine: &pure},
		{Path: "b", Score: above, Cosine: &above},
		{Path: "c", Score: worded},
	}}
	v := nearViewOf(n)
	require.Len(t, v.Related, 3)
	assert.Equal(t, pure, v.Related[0].Score, "the cosine is shown, not the boosted score")
	require.NotNil(t, v.Related[0].Cosine)
	assert.Equal(t, pure, *v.Related[0].Cosine)
	assert.Equal(t, float32(1), v.Related[1].Score, "never above 1")
	assert.Equal(t, float32(1), *v.Related[1].Cosine)
	assert.Nil(t, v.Related[2].Cosine, "another leg's hit")
	assert.Equal(t, worded, v.Related[2].Score, "the word answer's fallback keeps its score")
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "cosine", "the cosine reaches the answer as the score alone")
}

// fitNear keeps the nearest hits and the warning when the bound is short: the farthest hits go first, the
// warning's list stays whole while a hit went, the sentence never goes, and the warning's own list is cut
// only after the hits.
func TestFitNearKeepsTheNearestAndTheWarning(t *testing.T) {
	long := strings.Repeat("Deploy the payment service with ansible ", 1)
	hit := func(p string) nearHit {
		return nearHit{Path: p, Type: "Note", Title: long, Status: "draft", TrustTier: "unverified", Score: 0.99}
	}
	n := &nearView{Mode: "vector", Related: []nearHit{hit("a"), hit("b"), hit("c")}}
	w := &storeWarning{NearDuplicate: []nearDuplicate{{Path: "a", Score: 0.99}, {Path: "b", Score: 0.98}, {Path: "c", Score: 0.97}}, Text: nearDuplicateText(3)}
	got, kept := fitNear(n, w, nearBytes)
	assert.True(t, got.Truncated)
	assert.Equal(t, []string{"a", "b"}, rowPathsOf(got.Related), "the farthest hit went for the warning; the nearest stay")
	assert.Equal(t, []string{"a", "b", "c"}, duplicatePathsOf(w.NearDuplicate), "the warning's list stays whole while a hit went")
	assert.Equal(t, nearDuplicateText(3), kept.Text, "the sentence stays")

	// A shorter bound: the hits go first, down to none, and then the warning's own list, from its
	// farthest — the sentence stays, and truncated says a hit went.
	tight := jsonBytes(nearParts{Near: &nearView{Mode: "vector", Truncated: true}, Warning: &storeWarning{NearDuplicate: w.NearDuplicate[:2], Text: w.Text}})
	got, kept = fitNear(n, w, tight)
	assert.Empty(t, rowPathsOf(got.Related), "no hit fits: the warning's ids are worth more than a title")
	assert.Equal(t, []string{"a", "b"}, duplicatePathsOf(kept.NearDuplicate), "the farthest of the warning's list went")
	assert.Equal(t, nearDuplicateText(3), kept.Text, "the sentence stays")
	assert.True(t, got.Truncated)
	assert.LessOrEqual(t, jsonBytes(nearParts{Near: got, Warning: kept}), tight)
}

// rowPathsOf are the view's paths, in their order.
func rowPathsOf(hits []nearHit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Path)
	}
	return out
}

// duplicatePathsOf are the warning's paths, in their order.
func duplicatePathsOf(dups []nearDuplicate) []string {
	out := make([]string, 0, len(dups))
	for _, d := range dups {
		out = append(out, d.Path)
	}
	return out
}

// nearCopy is a concept written like the new one's title and description: by the fake's vectors it stands
// at the bound of a near-duplicate or closer.
const nearCopyPath = "notes/copy"

var nearCopyFile = "---\ntype: Note\ntitle: Payment deploys\n---\n" + storeNearTitle + ". How the payment service is deployed."

// warningOf reads the answer's warning, which must be there.
func warningOf(t *testing.T, answer map[string]any) map[string]any {
	t.Helper()
	w, ok := answer["warning"].(map[string]any)
	require.True(t, ok, "the answer carries warning: %s", compact(t, answer))
	return w
}

// assertNoWarning holds an answer to carry no warning key.
func assertNoWarning(t *testing.T, answer map[string]any, why string) {
	t.Helper()
	_, has := answer["warning"]
	assert.False(t, has, "%s: no warning — %s", why, compact(t, answer))
}

// A create whose title and description stand at the bound or closer to a stored concept, answered in the
// vector mode, carries a warning beside near — the id and the score of that concept, the nearest first,
// and a sentence in the text view — and the write is stored as to-day: the lint's counts, the audit row.
func TestStoreWarnsOfANearDuplicateOnACreate(t *testing.T) {
	f := newFixture(t)
	seedClaimContext(t, f)
	f.put(t, claimContextSlug, nearCopyPath, nearCopyFile)
	e := f.endpoint(t, f.plain[tokenWriter])
	_, text := e.call(toolMemoryStore, args2(storeNearPath))
	r := mustJSON(t, text)

	assert.Equal(t, true, r["created"], "a warning is never a refusal")
	assert.EqualValues(t, 1, r[keyVersion])
	lint, has := r["lint"].(map[string]any)
	if assert.False(t, has && lint["errors"] != float64(0), "the lint's counts stand — none for a clean file: %s", compact(t, r)) {
		assert.False(t, has, "a file the linter found nothing in answers no lint, as to-day")
	}
	n := nearOf(t, r)
	assert.Equal(t, "vector", n["mode"], "the vector search by name, under a service whose default is hybrid")
	assert.NotContains(t, n, "fallback_reason", "both legs stand: nothing fell back")
	// Near as to-day — the copy the nearest, a hit a way in — under the one bound: the warning rides
	// in near's bytes, and the farthest hit may go for it, truncated saying so.
	rows := nearestThree(t, n, nil)
	assert.GreaterOrEqual(t, len(rows), 2, "the nearest two stay: %s", compact(t, n))
	assert.Equal(t, nearCopyPath, rows[0][keyPath], "the copy is the nearest")

	warning := warningOf(t, r)
	dups := contextRows(t, warning, "near_duplicate")
	require.Len(t, dups, 1, "one concept at the bound or closer: %s", compact(t, warning))
	assert.Equal(t, nearCopyPath, dups[0][keyPath])
	score, ok := dups[0]["score"].(float64)
	require.True(t, ok)
	assert.GreaterOrEqual(t, score, nearDuplicateScore)
	assert.Equal(t, rows[0]["score"], dups[0]["score"], "the score is the one near carries")
	assert.Equal(t, []string{keyPath, "score"}, sortedKeys(t, dups[0]), "an id and a score, nothing else")
	assert.Equal(t, "1 concept stands near this one at 0.85 or closer: read it and update it instead of keeping a copy", warning["text"])
	assert.Contains(t, text, "read it and update it instead of keeping a copy", "the sentence is in the text view")

	// The write stands: the concept is read, and the feed carries its row.
	got := e.must(toolMemoryGet, `{"bundle":"kb","path":"`+storeNearPath+`"}`)
	assert.Equal(t, storeNearTitle, got["title"])
	changes := e.must(toolMemoryChanges, `{"bundle":"kb","path":"`+storeNearPath+`","since":0}`)
	assert.NotEmpty(t, changes["changes"], "the audit row of the write stands")

	// An update of the same path answers no near and no warning.
	r = e.must(toolMemoryStore, `{"bundle":"kb","path":"`+storeNearPath+`","content":`+js(strings.Replace(storeNearFile, "goes through", "went through", 1))+`}`)
	_, nearAgain := r["near"]
	assert.False(t, nearAgain)
	assertNoWarning(t, r, "an update")
}

// No warning stands below the bound; and under a DEFAULT service — hybrid for every other caller — the near
// answers vector and the warning stands for the copy: the hybrid is no longer near's mode. (A concept with
// neither a title nor a description is not reachable through memory_store: a file without a title is stored
// under its path's base — internal/service/rows.go — and the service's own test covers the reason; the
// warning of such a near is the table's, above.)
func TestStoreAnswersNoWarningBelowTheBoundAndWarnsUnderADefaultService(t *testing.T) {
	// Nothing at the bound: the three written like the title stand under it.
	f := newFixture(t)
	seedClaimContext(t, f)
	e := f.endpoint(t, f.plain[tokenWriter])
	r := e.must(toolMemoryStore, args2(storeNearPath))
	n := nearOf(t, r)
	assert.Equal(t, "vector", n["mode"])
	require.Len(t, contextRows(t, n, "related"), 3, "near is answered")
	assertNoWarning(t, r, "below the bound")

	// The default service: a plain search answers hybrid, and the near of the same fixture answers vector.
	plain := e.must(toolMemorySearch, `{"query":"`+storeNearTitle+`","bundle":"kb"}`)
	assert.Equal(t, "hybrid", plain["mode"], "the fixture stays hybrid for every other caller")
}

// twinFile is a concept whose body is its title and description word for word: the near search asks by
// exactly that text, so the query's vector and the twin's chunk are one — an identical copy.
var twinFile = "---\ntype: Note\ntitle: " + storeNearTitle + "\ndescription: How the payment service is deployed\n---\n" +
	storeNearTitle + " How the payment service is deployed"

// An identical copy answers 1.00 — in the list and in the warning, one number: the score is the pure cosine,
// and the key-term boost the vector search adds to its order is not in it.
func TestStoreAnswersAnIdenticalCopyAtOne(t *testing.T) {
	f := newFixture(t)
	f.put(t, claimContextSlug, "notes/twin", twinFile)
	r := f.endpoint(t, f.plain[tokenWriter]).must(toolMemoryStore, `{"bundle":"kb","path":"`+storeNearPath+`","content":`+js(twinFile)+`}`)
	n := nearOf(t, r)
	assert.Equal(t, "vector", n["mode"])
	rows := contextRows(t, n, "related")
	require.NotEmpty(t, rows)
	assert.Equal(t, "notes/twin", rows[0][keyPath], "the twin is the nearest")
	score, ok := rows[0]["score"].(float64)
	require.True(t, ok)
	assert.InDelta(t, 1.0, score, 1e-5, "an identical copy answers 1.00")
	assert.LessOrEqual(t, score, float64(1), "never above 1")
	dups := contextRows(t, warningOf(t, r), "near_duplicate")
	require.Len(t, dups, 1)
	assert.Equal(t, "notes/twin", dups[0][keyPath])
	assert.Equal(t, rows[0]["score"], dups[0]["score"], "the list's number and the warning's are one")
}

// Under a default service a create whose copy stands at the bound carries the warning: near asks the vector
// search by name, and the hit carries its cosine.
func TestStoreWarnsOfANearDuplicateUnderADefaultService(t *testing.T) {
	h := newFixture(t)
	seedClaimContext(t, h)
	h.put(t, claimContextSlug, nearCopyPath, nearCopyFile)
	r := h.endpoint(t, h.plain[tokenWriter]).must(toolMemoryStore, args2(storeNearPath))
	n := nearOf(t, r)
	assert.Equal(t, "vector", n["mode"])
	assert.Equal(t, nearCopyPath, contextRows(t, n, "related")[0][keyPath], "the copy is the nearest")
	w := warningOf(t, r)
	assert.Equal(t, nearCopyPath, contextRows(t, w, "near_duplicate")[0][keyPath], "the warning stands under a default installation")
}

// Without a provider the word search answers the mirror — the mode and the reason say so — and no warning
// stands: the list's score is the word search's own, not a cosine.
func TestStoreAnswersNoWarningByTheWords(t *testing.T) {
	w := newFixtureWithoutProvider(t)
	seedClaimContext(t, w)
	w.put(t, claimContextSlug, nearCopyPath, nearCopyFile)
	e := w.endpoint(t, w.plain[tokenWriter])
	r := e.must(toolMemoryStore, args2(storeNearPath))
	n := nearOf(t, r)
	assert.Equal(t, "fts", n["mode"])
	assert.Equal(t, "no embedding provider configured", n["fallback_reason"])
	rows := contextRows(t, n, "related")
	require.NotEmpty(t, rows)
	assert.Equal(t, nearCopyPath, rows[0][keyPath])
	assertNoWarning(t, r, "the word answer carries no cosine")
	asked := `{"query":"` + storeNearTitle + ` How the payment service is deployed","bundle":"kb","mode":"word"}`
	words := contextRows(t, e.must(toolMemorySearch, asked), "hits")
	require.NotEmpty(t, words)
	assert.Equal(t, words[0]["score"], rows[0]["score"], "the list's score is the word search's")
}

// A list: an item carries its own warning as it carries its own near; an item without one carries none.
func TestStoreListCarriesEachItemsOwnWarning(t *testing.T) {
	f := newFixture(t)
	seedClaimContext(t, f)
	f.put(t, claimContextSlug, nearCopyPath, nearCopyFile)
	e := f.endpoint(t, f.plain[tokenWriter])
	r := e.must(toolMemoryStore, `{"bundle":"kb","items":[{"path":"`+storeNearPath+`","content":`+js(storeNearFile)+
		`},{"path":"notes/sailing","content":`+js("---\ntype: Note\ntitle: Sailing at night\n---\nStars show which way is north.")+`}]}`)
	items := contextRows(t, r, "stored")
	require.Len(t, items, 2)
	w := warningOf(t, items[0])
	assert.Equal(t, nearCopyPath, contextRows(t, w, "near_duplicate")[0][keyPath], "the item's own warning")
	assert.Equal(t, "vector", nearOf(t, items[0])["mode"])
	assertNoWarning(t, items[1], "an item whose nearest stands below the bound")
	assert.Equal(t, "vector", nearOf(t, items[1])["mode"], "near is answered all the same")
}

// The bytes: three hits at the bound, titles of a length, and the warning over nearBytes — the fit keeps the
// nearest hit and the warning, truncated says a hit went, and near with its warning is within the bound.
func TestStoreFitsTheWarningWithinNearBytes(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("Deploy the payment service with ansible ", 2)
	for _, path := range []string{"notes/long-a", "notes/long-b", "notes/long-c"} {
		f.put(t, claimContextSlug, path, "---\ntype: Note\ntitle: "+long+"\n---\n"+storeNearTitle+" How the payment service is deployed.")
	}
	r := f.endpoint(t, f.plain[tokenWriter]).must(toolMemoryStore, args2(storeNearPath))
	n := nearOf(t, r)
	assert.Equal(t, "vector", n["mode"])
	assert.Equal(t, true, n["truncated"], "three hits and the warning do not fit 600 bytes")
	rows := contextRows(t, n, "related")
	assert.Len(t, rows, 1, "the nearest hit stays beside the warning: %s", compact(t, r))
	assert.Contains(t, []string{"notes/long-a", "notes/long-b", "notes/long-c"}, rows[0][keyPath], "three at one score: which one is the store's order")
	w := warningOf(t, r)
	assert.Len(t, contextRows(t, w, "near_duplicate"), 3, "the warning's list stays whole while two hits went")
	assert.Contains(t, w["text"], "3 concepts stand near this one")
	assert.LessOrEqual(t, jsonBytes(nearRaw{Near: rawOf(t, n), Warning: rawOf(t, w)}), nearBytes, "near with its warning is within its bound")
}

// nearRaw is near and its warning of a decoded answer, as the answer carries the two keys.
type nearRaw struct {
	Near    json.RawMessage `json:"near,omitempty"`
	Warning json.RawMessage `json:"warning,omitempty"`
}

// rawOf is an object of a decoded answer as the JSON it came in.
func rawOf(t *testing.T, m map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	return raw
}
