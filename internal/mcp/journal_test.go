package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// journalBundle is the slug the calls of the journal's tests name.
const journalBundle = "notes"

// journalMarked is the text no row of the journal may hold: a query, a path, a content, a tool's name a client
// made up, and a header carry it in the tests.
const journalMarked = "MARK-7f3a9c-e5b2"

// TestJournalHoldsIdentifiersAlone is the promise of the journal over MCP: every call is a row with the token,
// the tool's name, the slug, the key of the one concept memory_get reads, the outcome and a wall time — and
// nothing a call carried. The marked text goes into a write's path and content, a read's query and path, a
// made-up tool's name and a header; no row keeps it outside the key of a get that found a concept: a read
// that found none keeps no key, whatever path it was sent.
func TestJournalHoldsIdentifiersAlone(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	writer.must(putTool.Name, fmt.Sprintf(`{"bundle":"notes","path":%q,"content":%q}`, journalMarked+".md", "---\ntype: Note\n---\n"+journalMarked+"\n"))
	writer.must(toolMemorySearch, fmt.Sprintf(`{"bundle":"notes","query":%q}`, journalMarked))
	reader.must(toolMemoryGet, fmt.Sprintf(`{"bundle":"notes","path":%q}`, journalMarked))
	reader.fails(toolMemoryGet, `{"bundle":"notes","path":"gone"}`)
	// A token's value sent as a path: the read finds no concept, and the row keeps nothing of it.
	reader.fails(toolMemoryGet, fmt.Sprintf(`{"bundle":"notes","path":%q}`, "sk-capsa-"+journalMarked))
	reader.fails(putTool.Name, `{"bundle":"notes","path":"other","content":"x"}`)
	reader.fails(toolMemoryGet, `{}`) // the SDK refuses the missing arguments before the handler runs
	unknown, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    revision,
			"io.modelcontextprotocol/clientInfo":         map[string]string{keyName: testVersion, keyVersion: "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
		"name":      journalMarked,
		"arguments": map[string]any{"query": journalMarked},
	}})
	require.NoError(t, err)
	status, _ := reader.post("tools/call", unknown, map[string]string{"X-Journal-Mark": journalMarked})
	require.Equal(t, http.StatusBadRequest, status, "a tool the catalog has not is refused as unknown")
	reader.must(toolMemoryWhoami, `{}`)

	zero := int64(0)
	page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 1000)
	require.NoError(t, err)
	require.Len(t, page.Journal, 9, "every call is a row, memory_whoami among them")
	rows := page.Journal
	writerID, readerID := f.token(t, tokenWriter).ID, f.token(t, tokenReader).ID
	key := journalBundle + "/" + journalMarked
	want := []struct {
		name, bundle, target, status, token, actor string
	}{
		{putTool.Name, journalBundle, "", store.JournalAnswered, writerID, f.token(t, tokenWriter).Name},
		{toolMemorySearch, journalBundle, "", store.JournalAnswered, writerID, f.token(t, tokenWriter).Name},
		{toolMemoryGet, journalBundle, key, store.JournalAnswered, readerID, f.token(t, tokenReader).Name},
		{toolMemoryGet, journalBundle, "", store.JournalIsError, readerID, f.token(t, tokenReader).Name},
		{toolMemoryGet, journalBundle, "", store.JournalIsError, readerID, f.token(t, tokenReader).Name},
		{putTool.Name, journalBundle, "", store.JournalRefused, readerID, f.token(t, tokenReader).Name},
		{toolMemoryGet, "", "", store.JournalRefused, readerID, f.token(t, tokenReader).Name},
		{unknownTool, "", "", store.JournalRefused, readerID, f.token(t, tokenReader).Name},
		{toolMemoryWhoami, "", "", store.JournalAnswered, readerID, f.token(t, tokenReader).Name},
	}
	for i, w := range want {
		row := rows[i]
		assert.Equal(t, w.name, row.Name, "row %d", i)
		assert.Equal(t, w.bundle, row.Bundle, "row %d: the bundle argument alone", i)
		assert.Equal(t, w.target, row.Target, "row %d: the key of the concept a get alone reads", i)
		assert.Equal(t, w.status, row.Status, "row %d", i)
		assert.Equal(t, w.token, row.TokenID, "row %d: the token of the call", i)
		assert.Equal(t, store.JournalTool, row.Kind, "row %d", i)
		assert.Equal(t, w.actor, row.Actor, "row %d: the token's name", i)
		assert.GreaterOrEqual(t, row.Ms, 0, "row %d: a wall time", i)
		assert.False(t, row.At.IsZero(), "row %d: a time", i)
		assert.Positive(t, row.Seq, "row %d: the page's cursor", i)
	}
	assert.Equal(t, rows[len(rows)-1].Seq, page.Next, "the page ends at its last row")
	assert.False(t, page.HasMore)

	// With the keys of the get taken out — the target and the targets, which hold the same key — no column
	// holds a query, a path, a content, a made-up name, a token's value or a header: a write's path and a
	// search's query are nowhere.
	for i := range rows {
		rows[i].Target, rows[i].Targets = "", nil
	}
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), journalMarked, "no column holds a query, a path, a content, a made-up name or a header")
}

// TestJournalKeepsTheKeyOfTheConceptAGetFound: memory_get's row keeps the key of the concept its read found —
// the one it is stored under, whatever the spelling asked, a path ending in `.md` among them — and a read
// that found none keeps no key: a concept that is not stored, a path that is refused and a bundle that is not
// a slug, whatever the client sent. A write of a path that hides a segment is refused: `a/.md.md` never
// becomes the key `a/.md`.
func TestJournalKeepsTheKeyOfTheConceptAGetFound(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	const content = `"content":"---\ntype: Note\n---\nbody\n"`
	writer.must(putTool.Name, `{"bundle":"notes","path":"dir/one.md",`+content+`}`)
	writer.must(putTool.Name, `{"bundle":"notes","path":"dir/two.md.md",`+content+`}`)
	refusedWrites := []string{`a/.md.md`, `a/.md`}
	for _, p := range refusedWrites {
		writer.fails(putTool.Name, fmt.Sprintf(`{"bundle":"notes","path":%q,`+content+`}`, p))
	}
	reader.must(toolMemoryGet, `{"bundle":"notes","path":"dir/one.md"}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":" dir/one "}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":"/dir/one"}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":"dir/two.md.md"}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":"dir/two.md/"}`)
	found := []string{"notes/dir/one", "notes/dir/one", "notes/dir/one", "notes/dir/two.md", "notes/dir/two.md"}
	refused := []string{`gone`, `dir/one.md.md`, `a/.md.md`, `a/.md`, `../one`, `dir/../one`, `.hidden`, `index`, strings.Repeat("a", 501)}
	for _, p := range refused {
		reader.fails(toolMemoryGet, fmt.Sprintf(`{"bundle":"notes","path":%q}`, p))
	}
	reader.fails(toolMemoryGet, `{"bundle":"a private text","path":"dir/one"}`)

	page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
	require.NoError(t, err)
	writes := 2 + len(refusedWrites)
	require.Len(t, page.Journal, writes+len(found)+len(refused)+1)
	rows := page.Journal
	for i, p := range refusedWrites {
		assert.Equal(t, store.JournalIsError, rows[2+i].Status, "%q: a write of it is the tool's own refusal", p)
		assert.Empty(t, rows[2+i].Target)
		assert.Empty(t, rows[2+i].Targets)
	}
	for i, key := range found {
		assert.Equal(t, store.JournalAnswered, rows[writes+i].Status, "read %d", i)
		assert.Equal(t, key, rows[writes+i].Target, "read %d: the key is the one the concept is stored under", i)
		assert.Equal(t, []string{key}, rows[writes+i].Targets, "read %d: a read of one document keeps one key", i)
	}
	for i, p := range refused {
		assert.Empty(t, rows[writes+len(found)+i].Target, "%q", p)
		assert.Empty(t, rows[writes+len(found)+i].Targets, "%q", p)
	}
	assert.Empty(t, rows[writes+len(found)+len(refused)].Target, "a bundle that is not a slug names no concept")
	assert.Empty(t, rows[writes+len(found)+len(refused)].Targets, "a bundle that is not a slug names no concept")
	for i := range writes {
		assert.Empty(t, rows[i].Target, "row %d: a write keeps none: the change feed's", i)
		assert.Empty(t, rows[i].Targets, "row %d: a write keeps none: the change feed's", i)
	}
}

// journalTokenShaped is a concept's name with a token's shape — the prefix and the 32 URL-safe characters of
// a value — and is no token.
const journalTokenShaped = "sk-capsa-" + "aB3-aB3-aB3-aB3-aB3-aB3-aB3-aB3"

// TestAConceptStoredUnderANameThatSpellsATokenKeepsThatKey: no rule of a key judges a name by what it spells,
// so a concept can be stored under a name with a token's shape, and memory_get's row keeps that key as it
// keeps any found concept's — the concept's own name, as the store holds it and as the read's answer gives
// it. The journal reads no token but its id and name: the value that made the call is in no column, and a
// token's value sent as the path of a concept that is not stored is kept nowhere (above).
func TestAConceptStoredUnderANameThatSpellsATokenKeepsThatKey(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	writer.must(putTool.Name, fmt.Sprintf(`{"bundle":"notes","path":%q,"content":"---\ntype: Note\n---\nbody\n"}`, journalTokenShaped+".md"))
	got := reader.must(toolMemoryGet, fmt.Sprintf(`{"bundle":"notes","path":%q}`, journalTokenShaped))
	assert.Equal(t, journalTokenShaped, got[keyPath], "the read's answer names the concept by its key")

	zero := int64(0)
	page, err := f.svc.JournalPage(t.Context(), &zero, "", "", "", 10)
	require.NoError(t, err)
	require.Len(t, page.Journal, 2, "the write and the read")
	assert.Empty(t, page.Journal[0].Target, "a write keeps no key: the change feed's")
	assert.Equal(t, store.JournalAnswered, page.Journal[1].Status)
	assert.Equal(t, journalBundle+"/"+journalTokenShaped, page.Journal[1].Target, "the key is the concept's own name, as the store holds it")
}

// touchCounter counts the writes of a token's last use the store is asked for.
type touchCounter struct {
	store.Store
	touches atomic.Int64
}

func (c *touchCounter) TouchToken(ctx context.Context, id string) error {
	c.touches.Add(1)
	return c.Store.TouchToken(ctx, id)
}

// TestJournalNotesTheTokensLastUseOnceAMinute: three calls of one token inside a minute are one write of
// last_used_at — never a write a call.
func TestJournalNotesTheTokensLastUseOnceAMinute(t *testing.T) {
	counting := &touchCounter{Store: teststore.Store(t)}
	svc := service.New(counting, nil, slog.New(slog.DiscardHandler), service.Config{})
	plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, "journal-agent", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	srv := New(svc, &Options{Version: testVersion})
	f := &fixture{srv: srv, svc: svc}
	e := f.endpoint(t, plain)
	for range 3 {
		e.must(toolMemoryWhoami, `{}`)
	}
	require.Eventually(t, func() bool { return counting.touches.Load() == 1 }, 5*time.Second, 10*time.Millisecond,
		"the first call writes the last use, the next two inside the minute write nothing")
	assert.Equal(t, int64(1), counting.touches.Load())
}

// TestJournalUnitReadsTheCall: the accessor reads the `bundle` argument alone, the key of a read is the
// recorder's to take from the handler and never from the arguments, and the outcome follows what the
// protocol, the gates and the handler answered.
func TestJournalUnitReadsTheCall(t *testing.T) {
	args := map[string]string{
		`{"bundle":"notes","path":"x"}`: journalBundle,
		`{"bundles":["a"],"path":"x"}`:  "",
		`{"bundle":5}`:                  "",
		`[]`:                            "",
		`{"bundle":""}`:                 "",
		`{}`:                            "",
		// Anything that is not a slug is a client's text, and is never kept — for a listed tool as for the rest.
		`{"bundle":"a private query"}`:                  "",
		`{"bundle":"` + strings.Repeat("b", 101) + `"}`: "",
		`{"bundle":"Notes"}`:                            "",
		`{"bundle":"notes/concepts"}`:                   "",
	}
	bounded := argumentBounds{of: map[string]map[string]int{toolMemorySearch: {"query": 2}}, bundle: map[string]bool{toolMemoryGet: true}}
	for raw, want := range args {
		assert.Equal(t, want, bundleArg([]byte(raw), toolMemoryGet, bounded), "%s", raw)
		// A call of a tool whose schema defines no `bundle` names none, whatever it sent.
		assert.Equal(t, "", bundleArg([]byte(raw), "no-such-tool", bounded), "%s", raw)
	}
	// The keys of a read are the view's alone, set by the handler: no argument is read for them, and a read
	// that answered no concept adds none. A read of several appends each in the order answered and a document
	// once; the row's target is the first of them, and a list takes back the keys of a document its answer
	// keeps none of.
	keys := []string{}
	ctx := context.WithValue(t.Context(), targetKey{}, &keys)
	readFound(ctx, nil)
	assert.Empty(t, keys, "no concept answered: no key")
	readFound(ctx, &service.ConceptView{Bundle: "notes", Path: "dir/one.md"})
	assert.Equal(t, []string{"notes/dir/one.md"}, keys)
	assert.Equal(t, "notes/dir/one.md", firstKey(keys))
	readFound(ctx, &service.ConceptView{Bundle: "notes", Path: "dir/two.md"})
	readFound(ctx, &service.ConceptView{Bundle: "notes", Path: "dir/two.md"})
	readFound(ctx, &service.ConceptView{Bundle: "notes/concepts", Path: "dir/two.md"})
	readFound(ctx, &service.ConceptView{Bundle: "notes", Path: ""})
	assert.Equal(t, []string{"notes/dir/one.md", "notes/dir/two.md"}, keys, "each document once, in the order answered; a view that keeps no key adds none")
	assert.Equal(t, "notes/dir/one.md", firstKey(keys), "the row's target is the first key")
	mark := readMark(ctx)
	readFound(ctx, &service.ConceptView{Bundle: "notes", Path: "dir/three.md"})
	assert.Equal(t, 3, len(keys))
	readSince(ctx, mark)
	assert.Equal(t, []string{"notes/dir/one.md", "notes/dir/two.md"}, keys, "a document the answer keeps none of adds nothing")
	readSince(ctx, mark)
	assert.Equal(t, 2, len(keys), "a mark nothing stands after moves nothing")
	assert.Equal(t, "", firstKey(nil), "no key: an empty target")
	readFound(context.Background(), &service.ConceptView{Bundle: "notes", Path: "dir/one"}) // no recorder: nothing to write, no panic
	assert.Equal(t, 0, readMark(context.Background()))
	readSince(context.Background(), 0)
	skipped := map[string]string{putTool.Name: store.ScopeWrite}
	bounds := bounded
	call := func(name, rawArgs string) *gomcp.CallToolRequest {
		return &gomcp.CallToolRequest{Params: &gomcp.CallToolParamsRaw{Name: name, Arguments: []byte(rawArgs)}}
	}
	answered, failed := &gomcp.CallToolResult{}, (&gomcp.CallToolResult{})
	failed.SetError(assert.AnError)
	cases := []struct {
		name    string
		outcome string
		call    *gomcp.CallToolRequest
		res     gomcp.Result
		err     error
		started bool
	}{
		{"a tool that answered", store.JournalAnswered, call(toolMemoryGet, `{}`), answered, nil, true},
		{"a tool's own error", store.JournalIsError, call(toolMemoryGet, `{}`), failed, nil, true},
		{"the protocol failed the call", store.JournalRefused, call(toolMemoryGet, `{}`), nil, assert.AnError, false},
		{"an argument over its bound", store.JournalRefused, call(toolMemorySearch, `{"query":"long"}`), failed, nil, false},
		{"a tool the scopes leave out", store.JournalRefused, call(putTool.Name, `{}`), failed, nil, false},
		{"the schema refused the arguments: a result in error, and no handler ran", store.JournalRefused, call(toolMemoryGet, `{}`), failed, nil, false},
	}
	for _, c := range cases {
		assert.Equal(t, c.outcome, journalOutcome(c.call, c.res, c.err, skipped, bounds, c.started), c.name)
	}
}

// TestAnswerBytesIsTheEncodedAnswer: a row's bytes are the encoded output's size — the number the byte budget
// measures — and a refusal's the text it carries; a call the protocol failed answers 0.
func TestAnswerBytesIsTheEncodedAnswer(t *testing.T) {
	answered := &gomcp.CallToolResult{StructuredContent: json.RawMessage(`{"bundles":[{"bundle":"notes"}]}`)}
	assert.Equal(t, len(`{"bundles":[{"bundle":"notes"}]}`), answerBytes(answered))
	refused := fail(toolMemoryGet, errors.New("no such bundle"))
	assert.Equal(t, len("Error: memory_get: no such bundle"), answerBytes(refused), "a result in error is measured by its text")
	assert.Zero(t, answerBytes(nil), "the protocol failed the call: no answer")
	assert.Zero(t, answerBytes(&gomcp.ListToolsResult{}), "not a tool's answer")
}
