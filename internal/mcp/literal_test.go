package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// grepFile is a concept whose lines are known by number: the frontmatter's
// four, then one a line.
const grepFile = "---\ntype: Playbook\ntitle: Hosts\n---\nIntro line.\nThe port 8115 is taken by runet-ip.\nPlain.\naxb is not it\na.b is ( not * a pattern\nlast a.b\n"

// grepGroups is a group list that turns the literal search on beside memory.
var grepGroups = []string{groupMemory, GroupLiteral}

// grepServer is the fixture's server with the literal group on — the one way
// memory_grep is in a catalog.
func (f *fixture) grepServer(t *testing.T, token string) *endpoint {
	t.Helper()
	return f.served(t, New(f.svc, &Options{Version: testVersion, Groups: grepGroups}), token)
}

// grepLine is one match of an answer as a test reads it.
func grepLine(m map[string]any) (path string, line int, text string, before, after []string) {
	path, _ = m[keyPath].(string)
	text, _ = m["text"].(string)
	if n, ok := m["line"].(float64); ok {
		line = int(n)
	}
	for key, into := range map[string]*[]string{"before": &before, "after": &after} {
		if raw, ok := m[key].([]any); ok {
			for _, v := range raw {
				s, _ := v.(string)
				*into = append(*into, s)
			}
		}
	}
	return path, line, text, before, after
}

func matchesOf(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["matches"].([]any)
	require.True(t, ok, "matches: %v", out["matches"])
	ms := make([]map[string]any, 0, len(raw))
	for _, m := range raw {
		ms = append(ms, m.(map[string]any))
	}
	return ms
}

func linesOf(t *testing.T, out map[string]any) []string {
	t.Helper()
	ms := matchesOf(t, out)
	lines := make([]string, len(ms))
	for i, m := range ms {
		_, line, _, _, _ := grepLine(m)
		lines[i] = strconv.Itoa(line)
	}
	return lines
}

// memory_grep finds the lines that hold a string as written — a
// metacharacter is itself — with their context and their line's number in
// the file, current concepts and not current alike.
func TestGrepFindsLinesAsWritten(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "hosts/main", grepFile)
	f.put(t, opsBundle, "hosts/old", "---\ntype: Note\nstatus: deprecated\n---\n8115 of a deprecated concept\n")
	e := f.grepServer(t, f.plain[tokenReader])

	out := e.must("memory_grep", `{"bundle":"ops","needle":"8115"}`)
	assert.Equal(t, opsBundle, out[keyBundle])
	assert.Equal(t, "8115", out["needle"])
	ms := matchesOf(t, out)
	require.Len(t, ms, 2, "a deprecated concept is matched: a literal match has no status")
	path, line, text, before, after := grepLine(ms[0])
	assert.Equal(t, "hosts/main", path, "the keys' order: main before old")
	assert.Equal(t, 6, line, "the line's number in the file, the frontmatter's lines counted")
	assert.Equal(t, "The port 8115 is taken by runet-ip.", text)
	assert.Equal(t, []string{fmEnd, "Intro line."}, before, "two lines asked: the file's, the frontmatter's end among them")
	assert.Equal(t, []string{"Plain.", "axb is not it"}, after)
	path, _, text, _, _ = grepLine(ms[1])
	assert.Equal(t, "hosts/old", path)
	assert.Equal(t, "8115 of a deprecated concept", text)
	_, ok := out["next_cursor"]
	assert.False(t, ok, "the bundle was walked through: no cursor")
	_, ok = out["truncated"]
	assert.False(t, ok, "nothing was cut")

	// A literal, never a pattern.
	out = e.must("memory_grep", `{"bundle":"ops","needle":"a.b"}`)
	assert.Equal(t, []string{"9", "10"}, linesOf(t, out), "axb is not a.b")
	for _, needle := range []string{"(", "*"} {
		assert.Equal(t, []string{"9"}, linesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"`+needle+`"}`)), "%q matches itself alone", needle)
	}
	assert.Len(t, matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"axb"}`)), 1)

	// The case is folded by default, and only then; the context is two lines
	// by default, and none when 0 is asked.
	assert.Len(t, matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"PORT"}`)), 1)
	assert.Empty(t, matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"PORT","ignore_case":false}`)), "the case is the case when the folding is not asked")
	assert.Empty(t, matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"zz-no-such-thing"}`)))
	assert.Empty(t, matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"`+strings.Repeat("x", service.MaxNeedle)+`"}`)), "256 characters are looked for")
	out = e.must("memory_grep", `{"bundle":"ops","needle":"8115","context":0}`)
	_, _, _, before, after = grepLine(matchesOf(t, out)[0])
	assert.Empty(t, before, "arrays, never null")
	assert.Empty(t, after)
	out = e.must("memory_grep", `{"bundle":"ops","needle":"8115","context":1}`)
	_, _, _, before, after = grepLine(matchesOf(t, out)[0])
	assert.Equal(t, []string{"Intro line."}, before)
	assert.Equal(t, []string{"Plain."}, after)
}

// A page follows its cursor — one that belongs to its search — and is cut
// by the byte budget with a cursor of its own.
func TestGrepPagesBehindItsCursor(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "hosts/main", grepFile)
	f.put(t, opsBundle, "hosts/old", "---\ntype: Note\nstatus: deprecated\n---\n8115 of a deprecated concept\n")
	e := f.grepServer(t, f.plain[tokenReader])

	var got []string
	args := `{"bundle":"ops","needle":"a.b","limit":1}`
	for range 4 {
		out := e.must("memory_grep", args)
		got = append(got, linesOf(t, out)...)
		next, _ := out["next_cursor"].(string)
		if next == "" {
			break
		}
		args = `{"bundle":"ops","needle":"a.b","limit":1,"cursor":"` + next + `"}`
	}
	assert.Equal(t, []string{"9", "10"}, got, "the page inside a concept continues behind its last line")

	// A cursor goes with its search: another needle is refused, and so is
	// a string that is no cursor.
	first := e.must("memory_grep", `{"bundle":"ops","needle":"a.b","limit":1}`)
	cursor, _ := first["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"8115","cursor":"`+cursor+`"}`), "not a cursor of this search")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"a.b","cursor":"not-a-cursor"}`), "not a cursor this server issued")
}

// The byte budget cuts a page, and says so with the way on: a cursor behind
// the last line kept, which the next page continues from — the lines the cut
// page lost come back, and no other. The budget is looked for: the first
// that holds one line with its cursor, and not the second.
func TestGrepIsCutByTheByteBudget(t *testing.T) {
	f := newFixture(t)
	long := strings.Repeat("detail ", 60)
	f.put(t, opsBundle, "hosts/main", "---\ntype: Note\n---\n"+long+"8115 one\n"+long+"8115 two\n"+long+"8115 three\n")
	e := f.grepServer(t, f.plain[tokenReader])
	assert.Len(t, matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"8115"}`)), 3)

	var out map[string]any
	for budget := 300; budget < 2000; budget += 10 {
		small := f.served(t, New(f.svc, &Options{Version: testVersion, Groups: grepGroups, MaxResultBytes: budget}), f.plain[tokenReader])
		env, _ := small.call("memory_grep", `{"bundle":"ops","needle":"8115"}`)
		if env.Result.IsError {
			continue // too small for one line: refused
		}
		out = small.must("memory_grep", `{"bundle":"ops","needle":"8115"}`)
		if out["truncated"] == true {
			break
		}
	}
	assert.Equal(t, true, out["truncated"], "a budget that cuts the page was found")
	require.Len(t, matchesOf(t, out), 1, "one line fits the budget, not two")
	_, _, text, _, _ := grepLine(matchesOf(t, out)[0])
	assert.True(t, strings.HasSuffix(text, "8115 one"), "the first line is kept whole: %q", text[len(text)-12:])
	next, _ := out["next_cursor"].(string)
	require.NotEmpty(t, next, "a cut page says where the next one starts")

	out = e.must("memory_grep", `{"bundle":"ops","needle":"8115","cursor":"`+next+`"}`)
	ms := matchesOf(t, out)
	require.Len(t, ms, 2, "the two lines the cut page lost")
	_, _, text, _, _ = grepLine(ms[0])
	assert.True(t, strings.HasSuffix(text, "8115 two"))
	_, _, text, _, _ = grepLine(ms[1])
	assert.True(t, strings.HasSuffix(text, "8115 three"))
	_, ok := out["next_cursor"]
	assert.False(t, ok, "then the bundle is walked through")

	// A budget that cannot hold one line is refused, not answered with an
	// empty page: an error naming the budget. The refusal is within the budget
	// too (docs/mcp.md §4): under one this small its own text is cut.
	tiny := f.served(t, New(f.svc, &Options{Version: testVersion, Groups: grepGroups, MaxResultBytes: 64}), f.plain[tokenReader])
	refused := tiny.fails("memory_grep", `{"bundle":"ops","needle":"8115"}`)
	assert.Contains(t, refused, "the byte budget (", "an error naming the budget, not an empty page")
	assert.Contains(t, refused, markerAt, "the refusal's text is within the budget")
}

// What is refused: a needle out of its bounds, an argument the schema could
// not hold, a bundle the token may not read, a token without the scope —
// and the tool is in no default catalog.
func TestGrepIsRefusedAndOptIn(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "hosts/main", grepFile)
	f.put(t, "other", "hosts/main", grepFile)
	e := f.grepServer(t, f.plain[tokenReader])

	// The bounds: a needle over 256 characters, a limit over 100 and a
	// context over 5 are refused — by the schema or by the service, and
	// the answer is never a page.
	refused := func(args string, why string) {
		env, text := e.call("memory_grep", args)
		require.True(t, env.Error != nil || env.Result.IsError, "%s: %s", why, text)
		assert.NotContains(t, text, "matches", why)
	}
	refused(`{"bundle":"ops","needle":"`+strings.Repeat("x", service.MaxNeedle+1)+`"}`, "a needle over 256 characters")
	refused(`{"bundle":"ops","needle":"8115","limit":101}`, "a limit over 100")
	refused(`{"bundle":"ops","needle":"8115","context":6}`, "a context over 5")
	refused(`{"bundle":"ops"}`, "no needle")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"a\nb"}`), "on one line", "a line break in a needle is refused by the service")
	assert.NotContains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"a\nb"}`), "\n", "and the needle is not echoed")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"no-such-bundle","needle":"8115"}`), "bundle not found")

	// The restriction holds: a token of another bundle reads the bundle as
	// not found; one of this bundle finds the line.
	var err error
	f.plain["other-only"], _, err = f.svc.Tokens().CreateToken(t.Context(), testCompany, "other-only", []string{store.ScopeRead}, []string{"other"})
	require.NoError(t, err)
	f.plain["ops-only"], _, err = f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	assert.Contains(t, f.grepServer(t, f.plain["other-only"]).fails("memory_grep", `{"bundle":"ops","needle":"8115"}`), "bundle not found")
	assert.Contains(t, f.grepServer(t, f.plain["ops-only"]).fails("memory_grep", `{"bundle":"other","needle":"8115"}`), "bundle not found")
	own := f.grepServer(t, f.plain["ops-only"])
	require.Len(t, matchesOf(t, own.must("memory_grep", `{"bundle":"ops","needle":"8115"}`)), 1, "the line of the token's own bundle, alone: no match of the other bundle's file")

	// A token without the read scope is refused with the scope it needs.
	f.plain["write-only"], _, err = f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.grepServer(t, f.plain["write-only"]).fails("memory_grep", `{"bundle":"ops","needle":"8115"}`), `"read"`)

	// Off by default: an unknown tool, and in no listing.
	def := f.served(t, New(f.svc, &Options{Version: testVersion}), f.plain[tokenReader])
	_, env := def.rpc("tools/call", `{"name":"memory_grep","arguments":{"bundle":"ops","needle":"8115"}}`)
	require.NotNil(t, env.Error)
	assert.Equal(t, -32602, env.Error.Code, "off by default: an unknown tool")
	assert.NotContains(t, mustNames(t, def), "memory_grep")

	// On, it is listed where the memory tools end, before the queue.
	names := mustNames(t, e)
	require.Contains(t, names, "memory_grep")
	at := 0
	for i, name := range names {
		if name == "memory_grep" {
			at = i
		}
	}
	require.Positive(t, at)
	assert.Equal(t, toolMemoryDiff, names[at-1], "a reader's catalog: after the memory tools")
	assert.Equal(t, toolMemoryWhoami, names[at+1], "and before the last")
	writer := mustNames(t, f.grepServer(t, f.plain[tokenWriter]))
	assert.Equal(t, toolMemoryRestore, writer[indexOf(writer, "memory_grep")-1], "a writer's: behind the last memory tool")
}

func indexOf(names []string, name string) int {
	for i, n := range names {
		if n == name {
			return i
		}
	}
	return -1
}

// The review's finding, through the product: the literal search reads the
// stored file and never the chunks' text. A first heading is matched as the
// line it is, a concept that is one heading is searched, and the
// frontmatter's lines are too — with the file's own numbers and the file's
// lines around.
func TestGrepReadsTheStoredFile(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "settings/unique", "---\ntype: Playbook\ntitle: Unique\n---\n# UniqueSetting\nOrdinary text under it.\n")
	f.put(t, opsBundle, "settings/only", "---\ntype: Note\ntitle: Only\n---\n# OnlyHeading\n")
	e := f.grepServer(t, f.plain[tokenReader])

	for _, tc := range []struct {
		needle, path, text string
		line               int
		before, after      []string
	}{
		{"UniqueSetting", "settings/unique", "# UniqueSetting", 5, []string{"title: Unique", fmEnd}, []string{"Ordinary text under it."}},
		{"OnlyHeading", "settings/only", "# OnlyHeading", 5, []string{"title: Only", fmEnd}, nil},
		{"Playbook", "settings/unique", "type: Playbook", 2, []string{fmEnd}, []string{"title: Unique", fmEnd}},
	} {
		ms := matchesOf(t, e.must("memory_grep", `{"bundle":"ops","needle":"`+tc.needle+`"}`))
		require.Len(t, ms, 1, "%q: one line", tc.needle)
		path, line, text, before, after := grepLine(ms[0])
		assert.Equal(t, tc.path, path, "%q", tc.needle)
		assert.Equal(t, tc.line, line, "%q: the file's number", tc.needle)
		assert.Equal(t, tc.text, text, "%q", tc.needle)
		assert.Equal(t, tc.before, before, "%q: the file's lines before it", tc.needle)
		assert.Equal(t, tc.after, after, "%q: the file's lines after it", tc.needle)
	}
}

// memory_grep is narrowed to a path prefix and to what is not stale, as
// memory_search is, and a cursor goes with the filters it was answered for.
func TestGrepIsNarrowedToAPathPrefixAndToStale(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "facts/one", "---\ntype: Note\n---\nреестр порта один\n")
	f.put(t, opsBundle, "facts/old", "---\ntype: Note\nstale_after: 2020-01-01\n---\nреестр порта старый\n")
	f.put(t, opsBundle, "glossary/two", "---\ntype: Note\n---\nреестр порта два\n")
	e := f.grepServer(t, f.plain[tokenReader])
	grep := func(extra string) map[string]any {
		return e.must("memory_grep", `{"bundle":"ops","needle":"реестр порта"`+extra+`}`)
	}
	paths := func(out map[string]any) []string {
		ms := matchesOf(t, out)
		got := make([]string, 0, len(ms))
		for _, m := range ms {
			path, _, _, _, _ := grepLine(m)
			got = append(got, path)
		}
		return got
	}
	assert.Equal(t, []string{"facts/old", "facts/one", "glossary/two"}, paths(grep("")))
	assert.Equal(t, []string{"facts/old", "facts/one"}, paths(grep(`,"path_prefix":"facts/"`)))
	nowhere := grep(`,"path_prefix":"nowhere/"`)
	assert.Empty(t, matchesOf(t, nowhere), "a prefix nothing is under: an empty page, not an error")
	_, ok := nowhere["next_cursor"]
	assert.False(t, ok)

	fresh := grep(`,"path_prefix":"facts/","stale":"exclude"`)
	assert.Equal(t, []string{"facts/one"}, paths(fresh))
	assert.EqualValues(t, 1, fresh["filtered"])
	stale := grep(`,"stale":"only"`)
	assert.Equal(t, []string{"facts/old"}, paths(stale))
	assert.EqualValues(t, 2, stale["filtered"])

	first := grep(`,"path_prefix":"facts/","limit":1`)
	cursor, _ := first["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	assert.Equal(t, []string{"facts/one"}, paths(e.must("memory_grep", `{"bundle":"ops","needle":"реестр порта","path_prefix":"facts/","limit":1,"cursor":"`+cursor+`"}`)), "the page continues behind the last line shown")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"реестр порта","path_prefix":"glossary/","limit":1,"cursor":"`+cursor+`"}`), "not a cursor of this search")
	assert.NotEmpty(t, e.fails("memory_grep", `{"bundle":"ops","needle":"реестр порта","stale":"sometimes"}`), "a stale filter outside its three values is refused")
}

// memory_grep is narrowed to the same created range, and its cursor is bound to it: one sent with
// another range is refused, not continued.
func TestGrepIsNarrowedToACreatedRange(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "facts/one", "---\ntype: Note\n---\nреестр порта один\n")
	f.put(t, opsBundle, "glossary/two", "---\ntype: Note\n---\nреестр порта два\n")
	e := f.grepServer(t, f.plain[tokenReader])
	grep := func(extra string) map[string]any {
		return e.must("memory_grep", `{"bundle":"ops","needle":"реестр порта"`+extra+`}`)
	}
	paths := func(out map[string]any) []string {
		ms := matchesOf(t, out)
		got := make([]string, 0, len(ms))
		for _, m := range ms {
			path, _, _, _, _ := grepLine(m)
			got = append(got, path)
		}
		return got
	}
	after := time.Now().Add(-time.Hour).Format(time.RFC3339)
	before := time.Now().Add(time.Hour).Format(time.RFC3339)
	assert.Equal(t, []string{"facts/one", "glossary/two"}, paths(grep(`,"created_after":"`+after+`","created_before":"`+before+`"`)), "a range that keeps every concept")
	none := grep(`,"created_after":"` + before + `"`)
	assert.Empty(t, matchesOf(t, none), "a range nothing was written in: an empty page, not an error")
	_, ok := none["next_cursor"]
	assert.False(t, ok)

	first := grep(`,"created_after":"` + after + `","limit":1`)
	cursor, _ := first["next_cursor"].(string)
	require.NotEmpty(t, cursor)
	assert.Equal(t, []string{"facts/one"}, paths(first))
	assert.Equal(t, []string{"glossary/two"}, paths(e.must("memory_grep", `{"bundle":"ops","needle":"реестр порта","created_after":"`+after+`","limit":1,"cursor":"`+cursor+`"}`)), "the page continues behind the last line shown")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"реестр порта","limit":1,"cursor":"`+cursor+`"}`), "not a cursor of this search")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"реестр порта","created_before":"yesterday"}`), "Error: memory_grep: created_before")
	assert.Contains(t, e.fails("memory_grep", `{"bundle":"ops","needle":"реестр порта","created_after":"2026-01-02T15:04:05"}`), "Error: memory_grep: created_after")
}

// A literal search with no created range digests as it did before the range was added: a cursor made then is
// still its own.
func TestAGrepWithNoRangeDigestsAsBefore(t *testing.T) {
	sum := sha256.Sum256([]byte("ops\x00реестр порта\x00true\x00facts/\x00any"))
	assert.Equal(t, hex.EncodeToString(sum[:8]), grepOf(&grepInput{Bundle: "ops", Needle: "реестр порта", PathPrefix: "facts/", Stale: "any"}))
}

// The handler takes its input by pointer, and the SDK gives a pointer input nil
// when a call carries no arguments: no input reads as the zero value. The
// schema's required fields keep such a call from the handler over a transport,
// so the handler is asked directly. The answer is asked for too: a token
// without the scope refuses both calls alike, before the input is read, and
// proves nothing. An empty needle is refused before the store is asked, so the
// server has no service.
func TestGrepWithNoInputReadsAsEmpty(t *testing.T) {
	s := New(nil, &Options{})
	s.fixed = &store.Token{Name: tokenReader, Scopes: []string{store.ScopeRead}}
	for _, c := range []struct {
		name string
		in   *grepInput
	}{{"no input", nil}, {"an empty input", new(grepInput)}} {
		res, out, err := s.grep(t.Context(), nil, c.in)
		require.NoError(t, err, c.name)
		assert.Empty(t, out, c.name)
		require.NotNil(t, res, c.name)
		assert.True(t, res.IsError, c.name)
		require.Len(t, res.Content, 1, c.name)
		assert.Equal(t, "Error: memory_grep: "+service.ErrInvalidNeedle.Error()+", not 0", res.Content[0].(*gomcp.TextContent).Text, c.name)
	}
}
