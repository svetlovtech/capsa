package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// memory_store's list: `items`, up to 16 concepts stored in ONE request — a refused item stores none.

// listBundle is the slug the tests of the list name.
const listBundle = "notes"

// listMarked is the text no row of the journal, no error and no log line may hold: it goes into the
// content of a stored item and of a refused one.
const listMarked = "MARK-4c9e1b-d7a3"

// listItem is one concept of a list as the tool takes it.
type listItem struct {
	Path            string `json:"path"`
	Content         string `json:"content"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
}

// note is a file as an agent stores one: a Note of a title and a description, stable, and its body.
func noteFile(title, body string) string {
	return "---\ntype: Note\ntitle: " + title + "\ndescription: What was learned of " + title + "\nstatus: stable\n---\n" + body + "\n"
}

func listArgs(t *testing.T, items ...listItem) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"bundle": listBundle, "items": items})
	require.NoError(t, err)
	return string(raw)
}

func singleArgs(t *testing.T, path, content string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"bundle": listBundle, "path": path, "content": content})
	require.NoError(t, err)
	return string(raw)
}

// listAnswer is a list's answer on the wire.
type listAnswer struct {
	Bundle    string           `json:"bundle"`
	Stored    []map[string]any `json:"stored"`
	Truncated bool             `json:"truncated"`
}

func storeList(t *testing.T, e *endpoint, args string) (a listAnswer, size int) {
	t.Helper()
	env, text := e.call(putTool.Name, args)
	require.False(t, env.Result.IsError, "memory_store failed: %s", text)
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &a), "the structured answer: %s", env.Result.StructuredContent)
	return a, len(env.Result.StructuredContent)
}

func versionOf(t *testing.T, e *endpoint, path string) int {
	t.Helper()
	got := e.must(toolMemoryGet, `{"bundle":"`+listBundle+`","path":"`+path+`"}`)
	v, ok := got[keyVersion].(float64)
	require.True(t, ok, "%s answers its version: %s", path, compact(t, got))
	return int(v)
}

func absent(t *testing.T, e *endpoint, path string) {
	t.Helper()
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"`+listBundle+`","path":"`+path+`"}`), "not found", "%s is not stored", path)
}

// journalSize is how many rows of the journal a tool's calls wrote.
func journalSize(t *testing.T, f *fixture, tool string) int {
	t.Helper()
	zero := int64(0)
	page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 1000)
	require.NoError(t, err)
	n := 0
	for i := range page.Journal {
		if page.Journal[i].Name == tool {
			n++
		}
	}
	return n
}

// TestStoreListSchemaIsOneShapeOrTheOther: the schema alone — no server — takes a concept or a list,
// and refuses what is neither: both shapes, neither, a list out of its bounds, an item that is not a concept.
func TestStoreListSchemaIsOneShapeOrTheOther(t *testing.T) {
	var schema jsonschema.Schema
	require.NoError(t, json.Unmarshal(putTool.InputSchema.(json.RawMessage), &schema))
	resolved, err := schema.Resolve(nil)
	require.NoError(t, err)
	refused := func(args string) bool {
		var value any
		require.NoError(t, json.Unmarshal([]byte(args), &value))
		return resolved.Validate(value) != nil
	}
	many := func(n int, extra string) string {
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"path":"p/%d","content":"x"%s}`, i, extra)
		}
		return `{"bundle":"notes","items":[` + strings.Join(items, ",") + `]}`
	}
	for args, want := range map[string]bool{
		`{"bundle":"notes","path":"a","content":"x"}`:                                        false,
		`{"bundle":"notes","path":"a","content":"x","expected_version":0}`:                   false,
		`{"bundle":"notes","items":[{"path":"a","content":"x"},{"path":"b","content":"y"}]}`: false,
		`{"bundle":"notes","items":[{"path":"a","content":"x","expected_version":3}]}`:       false,
		many(16, ""): false,
		`{"bundle":"notes","path":"a","content":"x","items":[{"path":"b","content":"y"}]}`: true, // both shapes
		`{"bundle":"notes","expected_version":1,"items":[{"path":"b","content":"y"}]}`:     true,
		`{"bundle":"notes"}`:              true, // neither
		`{"bundle":"notes","items":[]}`:   true,
		`{"bundle":"notes","items":null}`: true,
		many(17, ""):                      true,
		`{"bundle":"notes","items":[{"path":"a","content":"x","bundle":"other"}]}`:      true,
		`{"bundle":"notes","items":[{"path":"a","content":"x","items":[]}]}`:            true,
		`{"bundle":"notes","items":[{"path":"a"}]}`:                                     true,
		`{"bundle":"notes","items":[{"content":"x"}]}`:                                  true,
		`{"bundle":"notes","items":[{"path":"a","content":"x","expected_version":-1}]}`: true,
		`{"path":"a","content":"x"}`:                                                    true, // bundle stays required
	} {
		assert.Equal(t, want, refused(args), "%s", args)
	}
}

// TestStoreListHandlerRefusesBeforeTheStore: what the handler refuses needs no store — a service is
// never asked (the server here has none), and the refusal names the item.
func TestStoreListHandlerRefusesBeforeTheStore(t *testing.T) {
	srv := &Server{}
	srv.fixed = &store.Token{Name: tokenWriter, Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	one := []putItemInput{{Path: "a", Content: "x"}}
	seventeen := make([]putItemInput, 17)
	negative := -1
	for name, c := range map[string]struct {
		in   putInput
		want string
	}{
		"items beside path and content": {putInput{Bundle: listBundle, Path: "p", Content: "x", Items: one},
			"Error: memory_store: items takes the list alone: a concept's path, content and expected_version go in its item"},
		"items beside expected_version": {putInput{Bundle: listBundle, ExpectedVersion: &negative, Items: one},
			"Error: memory_store: items takes the list alone: a concept's path, content and expected_version go in its item"},
		"no item":   {putInput{Bundle: listBundle, Items: []putItemInput{}}, "Error: memory_store: items takes 1 to 16 concepts, not 0"},
		"seventeen": {putInput{Bundle: listBundle, Items: seventeen}, "Error: memory_store: items takes 1 to 16 concepts, not 17"},
		"an item's version": {putInput{Bundle: listBundle, Items: []putItemInput{{Path: "a", Content: "x"}, {Path: "b", Content: "y", ExpectedVersion: &negative}}},
			"Error: memory_store: item 2 of 2 (b): capsa: invalid expected_version: -1; 0 creates only, a stored version is 1 or more"},
	} {
		res, _, err := srv.put(t.Context(), nil, c.in)
		require.NoError(t, err, name)
		require.NotNil(t, res, name)
		assert.True(t, res.IsError, name)
		require.Len(t, res.Content, 1, name)
		assert.Equal(t, c.want, res.Content[0].(*gomcp.TextContent).Text, name)
	}
	// The refusal of a list names the item's place (the first is 1) and its path; an error no item owns
	// is the list's own.
	assert.Equal(t, "item 2 of 3 (x): capsa: a path named twice in the list",
		srv.itemRefusal(3, &service.ItemError{Index: 1, Path: "x", Err: service.ErrPathTwice}).Error())
	assert.Equal(t, service.ErrPathTwice, srv.itemRefusal(3, service.ErrPathTwice))
	assert.ErrorIs(t, srv.itemRefusal(3, &service.ItemError{Index: 3, Path: "x", Err: service.ErrPathTwice}), service.ErrPathTwice, "an item beyond the list is not named")
}

// TestStoreListFitsTheByteBudget: an answer over the budget loses near first, from the last item, and
// every item's own facts stay; under a budget no list fits, the last items go and truncated says so.
func TestStoreListFitsTheByteBudget(t *testing.T) {
	made := func() putOutput {
		out := putOutput{Bundle: listBundle}
		for i := range maxStoreItems {
			out.Stored = append(out.Stored, putStored{Path: fmt.Sprintf("p/%02d", i), Version: 1, Created: true, Changed: true,
				Status: "stable", TrustTier: "unverified", Near: &nearView{Mode: "hybrid", Related: []nearHit{{Path: "near/one", Type: "Note", Title: "A concept not far", Status: "stable"}}}})
		}
		return out
	}
	roomy := &Server{opts: Options{MaxResultBytes: DefaultMaxResultBytes}}
	out := made()
	roomy.fitList(&out)
	assert.Equal(t, made(), out, "within the budget, nothing is cut")

	tight := &Server{opts: Options{MaxResultBytes: 3_200}}
	out = made()
	tight.fitList(&out)
	assert.False(t, out.Truncated, "near paid for the list")
	require.Len(t, out.Stored, maxStoreItems)
	if assert.NotNil(t, out.Stored[0].Near, "the first item's near stayed") {
		assert.Len(t, out.Stored[0].Near.Related, 1, "with its hit")
		assert.Empty(t, out.Stored[0].Near.Fallback)
	}
	cut := &nearView{Mode: "hybrid", Fallback: nearCutReason, Related: []nearHit{}}
	assert.Equal(t, cut, out.Stored[maxStoreItems-1].Near, "the last item's near says it was cut")
	assert.LessOrEqual(t, jsonBytes(out), 3_200)

	narrow := &Server{opts: Options{MaxResultBytes: 700}}
	out = made()
	narrow.fitList(&out)
	assert.True(t, out.Truncated, "no list of sixteen fits: the last items are left out and the answer says so")
	assert.NotEmpty(t, out.Stored)
	assert.Equal(t, fmt.Sprintf("p/%02d", len(out.Stored)-1), out.Stored[len(out.Stored)-1].Path, "the first items stay")
	assert.LessOrEqual(t, jsonBytes(out), 700)
}

// TestStoreListStoresAllInOneRequest: three new concepts are three rows at version 1, three audit
// rows and ONE row of the journal.
func TestStoreListStoresAllInOneRequest(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	rows := journalSize(t, f, putTool.Name)
	a, _ := storeList(t, e, listArgs(t,
		listItem{"list/a", noteFile("A", "The first."), nil},
		listItem{"list/b", noteFile("B", "The second."), nil},
		listItem{"list/c", noteFile("C", "The third."), nil},
	))
	assert.Equal(t, listBundle, a.Bundle)
	require.Len(t, a.Stored, 3)
	for i, path := range []string{"list/a", "list/b", "list/c"} {
		// An item is the single write's answer without its bundle — near on the created path, read after
		// the request: the concepts of the list are near one another. The near asks the vector search by
		// name, whatever the service's default is.
		if n, ok := a.Stored[i]["near"].(map[string]any); assert.True(t, ok, "item %d answers near", i) {
			assert.Equal(t, "vector", n["mode"])
			assert.Len(t, n["related"], 2, "the other two of the list")
			delete(a.Stored[i], "near")
		}
		// The list made the bundle: each item says so.
		assert.Equal(t, map[string]any{"path": path, "version": float64(1), "created": true, "changed": true, "status": "stable", "trust_tier": "unverified", "bundle_created": true},
			a.Stored[i], "item %d", i)
		assert.Equal(t, 1, versionOf(t, e, path), "%s is stored at version 1", path)
	}
	changes := e.must(toolMemoryChanges, `{"since":0,"bundle":"`+listBundle+`"}`)["changes"].([]any)
	var stored []string
	for _, c := range changes {
		if m := c.(map[string]any); m[keyKind] == "concept.put" && strings.HasPrefix(m[keyPath].(string), "list/") {
			stored = append(stored, m[keyPath].(string))
			assert.EqualValues(t, 1, m[keyVersion], "the audit row's version")
		}
	}
	assert.Equal(t, []string{"list/a", "list/b", "list/c"}, stored, "a concept, its own audit row")
	assert.Equal(t, rows+1, journalSize(t, f, putTool.Name), "the call is one row of the journal")
}

// TestStoreListRefusalStoresNothing: a refused item refuses the list — the concept before it, which
// would have been created, is absent, and one it would have changed stands as it was.
func TestStoreListRefusalStoresNothing(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	e.must(putTool.Name, singleArgs(t, "list/kept", noteFile("Kept", "As it was.")))
	e.must(putTool.Name, singleArgs(t, "list/before", noteFile("Before", "Unchanged.")))
	seven, zero := 7, 0
	seventeen := make([]listItem, 17)
	for i := range seventeen {
		seventeen[i] = listItem{Path: fmt.Sprintf("list/many/%d", i), Content: noteFile("Many", "One of many.")}
	}
	for name, c := range map[string]struct{ args, text string }{
		"a version that is not the stored one": {
			listArgs(t, listItem{"list/new", noteFile("New", "Would have been made."), nil}, listItem{"list/kept", noteFile("Kept", "Moved."), &seven}),
			"Error: memory_store: item 2 of 2: list/kept is at version 1, not 7; memory_get it, then write with expected_version 1"},
		"zero on a path that exists": {
			listArgs(t, listItem{"list/fresh", noteFile("Fresh", "Would have been made."), nil}, listItem{"list/kept", noteFile("Kept", "Again."), &zero}),
			"Error: memory_store: item 2 of 2: list/kept exists, at version 1; memory_get it, then memory_store it with expected_version 1 — or another path"},
		"a path named twice": {
			listArgs(t, listItem{"list/dup", noteFile("Dup", "Once."), nil}, listItem{"list/dup", noteFile("Dup", "Twice."), nil}),
			"Error: memory_store: item 2 of 2 (list/dup): capsa: a path named twice in the list: also item 1"},
		"a file that is not OKF": {
			listArgs(t, listItem{"list/other", noteFile("Other", "Would have been made."), nil}, listItem{"list/bad", "---\ntitle: no type\n---\n", nil}),
			"Error: memory_store: item 2 of 2 (list/bad): capsa: not a concept: frontmatter needs a non-empty `type`"},
		"seventeen items": {listArgs(t, seventeen...), "maxItems"},
		// A field beside `items` is asked alone: with two the validator names either, by its walk's order.
		"items beside path":    {`{"bundle":"notes","path":"list/both","items":[{"path":"list/beside","content":"x"}]}`, "then/properties/path"},
		"items beside content": {`{"bundle":"notes","content":"x","items":[{"path":"list/beside","content":"x"}]}`, "then/properties/content"},
	} {
		text := e.fails(putTool.Name, c.args)
		if strings.HasPrefix(c.text, "Error:") {
			assert.Equal(t, c.text, text, name)
		} else {
			// The schema's refusal, before any handler ran: the reason is the validator's own.
			assert.Contains(t, text, c.text, "%s is refused by the schema", name)
		}
		for _, path := range []string{"list/new", "list/fresh", "list/other", "list/beside", "list/many/0"} {
			absent(t, e, path)
		}
		assert.Equal(t, 1, versionOf(t, e, "list/kept"), "%s: the concept the list would have changed stands as it was", name)
	}
}

// TestStoreListAnUnchangedItemChangesNothing: an item whose content is unchanged stores nothing and
// answers changed false, whatever its neighbours did.
func TestStoreListAnUnchangedItemChangesNothing(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	e.must(putTool.Name, singleArgs(t, "list/a", noteFile("A", "The same.")))
	e.must(putTool.Name, singleArgs(t, "list/b", noteFile("B", "Before.")))
	a, _ := storeList(t, e, listArgs(t,
		listItem{"list/a", noteFile("A", "The same."), nil},
		listItem{"list/b", noteFile("B", "After."), nil},
		listItem{"list/c", noteFile("C", "New."), nil},
	))
	require.Len(t, a.Stored, 3)
	assert.Equal(t, false, a.Stored[0]["changed"], "the unchanged item alone")
	assert.Equal(t, false, a.Stored[0]["created"])
	assert.EqualValues(t, 1, a.Stored[0]["version"])
	assert.Equal(t, true, a.Stored[1]["changed"])
	assert.Equal(t, false, a.Stored[1]["created"])
	assert.EqualValues(t, 2, a.Stored[1]["version"])
	assert.Equal(t, true, a.Stored[2]["changed"])
	assert.Equal(t, true, a.Stored[2]["created"])
	assert.EqualValues(t, 1, a.Stored[2]["version"])
}

// TestStoreListATaskUnderAnotherTokensLease: a Task of the list that another token holds is refused
// as a single write of it is — the holder named — and nothing of the list is stored.
func TestStoreListATaskUnderAnotherTokensLease(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	holder := f.endpoint(t, f.plain[tokenAdmin])
	holder.must(toolTaskCreate, `{"bundle":"`+listBundle+`","title":"Guarded","body":"Work."}`)
	holder.must(toolTaskClaim, `{"bundle":"`+listBundle+`","path":"tasks/guarded"}`)
	text := e.fails(putTool.Name, listArgs(t,
		listItem{"list/around", noteFile("Around", "Would have been made."), nil},
		listItem{"tasks/guarded", "---\ntype: Task\ntitle: Guarded\nstatus: done\n---\nDone, by someone else.\n", nil},
	))
	assert.Equal(t, "Error: memory_store: item 2 of 2 (tasks/guarded): capsa: the task is held by another token: tasks/guarded is held by admin until ", text[:len("Error: memory_store: item 2 of 2 (tasks/guarded): capsa: the task is held by another token: tasks/guarded is held by admin until ")])
	absent(t, e, "list/around")
}

// countingProvider is a provider whose calls are counted.
type countingProvider struct {
	embed.Provider
	calls atomic.Int64
}

func (c *countingProvider) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	c.calls.Add(1)
	return c.Provider.Embed(ctx, texts, kind)
}

// listFixture is the fixture over a provider whose calls are counted and a log every line of which is read.
type listFixture struct {
	*fixture
	provider *countingProvider
	logs     *bytes.Buffer
}

func newListFixture(t *testing.T) *listFixture {
	t.Helper()
	cp := &countingProvider{Provider: embedtest.NewFake(store.VectorDim)}
	logs := &bytes.Buffer{}
	repo := teststore.Store(t)
	svc := service.New(repo, cp, slog.New(slog.NewTextHandler(logs, nil)), service.Config{})
	return &listFixture{fixture: newFixtureWith(t, repo, svc), provider: cp, logs: logs}
}

// TestStoreListNeedsTheWriteScope: the policy stands before anything is prepared — a read token
// stores nothing and no vector is asked of the provider.
func TestStoreListNeedsTheWriteScope(t *testing.T) {
	f := newListFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	assert.Contains(t, e.fails(putTool.Name, listArgs(t, listItem{"list/no", noteFile("No", "Not stored."), nil})), `this token (reader) has no "write" scope`)
	assert.Zero(t, f.provider.calls.Load(), "the provider was asked nothing")
	absent(t, e, "list/no")
}

// TestStoreListHoldsNoContent: a content passed in an item is in no row of the journal, no error and
// no log line — stored or refused.
func TestStoreListHoldsNoContent(t *testing.T) {
	f := newListFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	marked := noteFile(listMarked, "The body names "+listMarked+" twice: "+listMarked+".")
	other := noteFile("Other", "Nothing to mark.")
	_, _ = storeList(t, e, listArgs(t, listItem{"list/one", marked, nil}, listItem{"list/two", other, nil}))
	nine := 9
	text := e.fails(putTool.Name, listArgs(t, listItem{"list/three", other, nil}, listItem{"list/one", marked, &nine}))
	assert.Contains(t, text, "item 2 of 2: list/one", "the refusal names the item")
	assert.NotContains(t, text, listMarked, "the error")
	zero := int64(0)
	page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 1000)
	require.NoError(t, err)
	require.Len(t, page.Journal, 2, "a call is a row, a stored list and a refused one")
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), listMarked, "the journal")
	assert.NotContains(t, f.logs.String(), listMarked, "the log")
}

// TestStoreListLargestAnswer: sixteen created concepts of a real size, each with its near, and the
// bytes of the answer beside the budget.
func TestStoreListLargestAnswer(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	paragraph := "The deploy goes through ansible, once a week, on a Tuesday. Before it runs the row counts of the three " +
		"tables are written down, and after it they are read again: a count that moved is a rollback. The rollback " +
		"is one command, and the person who runs it writes the time in the channel."
	for _, path := range []string{"deploy/tuesday", "deploy/rollback", "deploy/counts", "runbooks/restore", "runbooks/check"} {
		e.must(putTool.Name, singleArgs(t, path, noteFile(strings.ReplaceAll(path, "/", " "), paragraph)))
	}
	items := make([]listItem, maxStoreItems)
	for i := range items {
		items[i] = listItem{Path: fmt.Sprintf("batch/%02d", i), Content: noteFile(fmt.Sprintf("The deploy, part %d", i), paragraph)}
	}
	a, size := storeList(t, e, listArgs(t, items...))
	require.Len(t, a.Stored, maxStoreItems)
	assert.False(t, a.Truncated)
	withNear := 0
	for _, item := range a.Stored {
		if n, ok := item["near"].(map[string]any); ok && len(n["related"].([]any)) > 0 {
			withNear++
		}
	}
	assert.Equal(t, maxStoreItems, withNear, "every created concept answers its near")
	assert.LessOrEqual(t, size, DefaultMaxResultBytes, "the budget did not cut it")
	t.Logf("the largest answer of a list: %d concepts created with near, %d bytes of %d", maxStoreItems, size, DefaultMaxResultBytes)
}
