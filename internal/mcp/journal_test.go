package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
const journalMarked = "JRN1-MARK-7f3a9c-e5b2"

// TestJournalHoldsIdentifiersAlone is the promise of the journal over MCP: every call is a row with the token,
// the tool's name, the slug, the key of the one concept memory_get reads, the outcome and a wall time — and
// nothing a call carried. The marked text goes into a write's path and content, a read's query and path, a
// made-up tool's name and a header; no row keeps it outside the key of a get.
func TestJournalHoldsIdentifiersAlone(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	writer.must(putTool.Name, fmt.Sprintf(`{"bundle":"notes","path":%q,"content":%q}`, journalMarked+".md", "---\ntype: Note\n---\n"+journalMarked+"\n"))
	writer.must(toolMemorySearch, fmt.Sprintf(`{"bundle":"notes","query":%q}`, journalMarked))
	reader.must(toolMemoryGet, fmt.Sprintf(`{"bundle":"notes","path":%q}`, journalMarked))
	reader.fails(toolMemoryGet, `{"bundle":"notes","path":"gone"}`)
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
	require.Len(t, page.Journal, 8, "every call is a row, memory_whoami among them")
	rows := page.Journal
	writerID, readerID := f.token(t, tokenWriter).ID, f.token(t, tokenReader).ID
	key := journalBundle + "/" + journalMarked
	want := []struct {
		name, bundle, target, status, token, actor string
	}{
		{putTool.Name, journalBundle, "", store.JournalAnswered, writerID, f.token(t, tokenWriter).Name},
		{toolMemorySearch, journalBundle, "", store.JournalAnswered, writerID, f.token(t, tokenWriter).Name},
		{toolMemoryGet, journalBundle, key, store.JournalAnswered, readerID, f.token(t, tokenReader).Name},
		{toolMemoryGet, journalBundle, journalBundle + "/gone", store.JournalIsError, readerID, f.token(t, tokenReader).Name},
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

	// With the keys of the two gets taken out, no column holds a query, a path, a content, a made-up name or a
	// header: a write's path and a search's query are nowhere.
	for i := range rows {
		rows[i].Target = ""
	}
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), journalMarked, "no column holds a query, a path, a content, a made-up name or a header")
}

// TestJournalKeepsAGetSKeyUnderTheOneRule: memory_get's row keeps the key of the concept it named, spelled as
// the read asks for it, for a concept stored and for one that is not; a path the rule refuses, or a bundle that
// is not a slug, leaves it empty, whatever the client sent.
func TestJournalKeepsAGetSKeyUnderTheOneRule(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	writer.must(putTool.Name, `{"bundle":"notes","path":"dir/one.md","content":"---\ntype: Note\n---\nbody\n"}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":"dir/one.md"}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":" dir/one "}`)
	reader.must(toolMemoryGet, `{"bundle":"notes","path":"/dir/one"}`)
	refused := []string{`../one`, `dir/../one`, `.hidden`, `index`, strings.Repeat("a", 501)}
	for _, p := range refused {
		reader.fails(toolMemoryGet, fmt.Sprintf(`{"bundle":"notes","path":%q}`, p))
	}
	reader.fails(toolMemoryGet, `{"bundle":"a private text","path":"dir/one"}`)

	page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
	require.NoError(t, err)
	require.Len(t, page.Journal, 2+2+len(refused)+1)
	rows := page.Journal
	assert.Equal(t, "notes/dir/one", rows[1].Target, "the suffix a file has is not the key's")
	assert.Equal(t, "notes/dir/one", rows[2].Target, "the spaces around are not the key's")
	assert.Equal(t, "notes/dir/one", rows[3].Target, "a slash at the start is the read's to strip")
	for i, p := range refused {
		assert.Empty(t, rows[4+i].Target, "%q", p)
	}
	assert.Empty(t, rows[4+len(refused)].Target, "a bundle that is not a slug names no concept")
	assert.Empty(t, rows[0].Target, "a write keeps none: the change feed's")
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
	svc := service.New(counting, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	plain, _, err := svc.CreateToken(t.Context(), testCompany, "journal-agent", []string{store.ScopeRead}, nil)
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

// TestJournalUnitReadsTheCall: the accessor reads the `bundle` argument alone and the key of a get's concept
// under the one rule, and the outcome follows what the protocol, the gates and the handler answered.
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
	// The key of the concept a call reads is memory_get's alone, under the one rule: the two properties are
	// read as they came, and a path that is not one a concept may have leaves it empty.
	keys := map[string]string{
		`{"bundle":"notes","path":"x"}`:          "notes/x",
		`{"bundle":"notes","path":"dir/x.md"}`:   "notes/dir/x",
		`{"bundle":"notes","path":"../x"}`:       "",
		`{"bundle":"notes","path":"/x"}`:         "notes/x",
		`{"bundle":"notes","path":".hidden"}`:    "",
		`{"bundle":"a private text","path":"x"}`: "",
		`{"bundle":"notes","path":5}`:            "",
		`{"bundle":"notes"}`:                     "",
		`{"path":"x"}`:                           "",
		`[]`:                                     "",
	}
	for raw, want := range keys {
		assert.Equal(t, want, targetArg([]byte(raw), toolMemoryGet), "%s", raw)
		// Any other tool keeps none, whatever it sent: a search is the query log's, a write the change feed's.
		assert.Equal(t, "", targetArg([]byte(raw), putTool.Name), "%s", raw)
		assert.Equal(t, "", targetArg([]byte(raw), unknownTool), "%s", raw)
	}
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
