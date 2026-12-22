package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// readsTest seeds four notes, then reads two of them: a is opened twice by memory_get, and b stands once at
// the first place of a search's answer by the words. c and d are never read.
func readsTest(t *testing.T) *endpoint {
	t.Helper()
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for _, p := range []string{"a", "b", "c", "d"} {
		body := "Note " + p + "."
		if p == "b" {
			body = "Note with the word quuxbow in it."
		}
		f.put(t, opsBundle, "notes/"+p, "---\ntype: Note\ntitle: "+p+"\n---\n"+body+"\n")
	}
	e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)
	e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)
	hits := e.must(toolMemorySearch, `{"bundle":"ops","query":"quuxbow","mode":"word"}`)["hits"].([]any)
	require.Len(t, hits, 1, "the search's answer is b alone")
	return e
}

func paths(t *testing.T, page map[string]any) []string {
	t.Helper()
	rows := summaries(t, page["concepts"])
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].Path)
	}
	return out
}

func readsOfRow(t *testing.T, page map[string]any, i int) map[string]any {
	t.Helper()
	row, ok := page["concepts"].([]any)[i].(map[string]any)["reads"].(map[string]any)
	require.True(t, ok, "row %d carries its reads: %v", i, page["concepts"].([]any)[i])
	return row
}

// memory_list orders a page by a figure of the reads, each row carrying its reads as they are answered —
// zeros where a concept was never read — and keeps the two lists of the never-read. The figures are the
// service's: use weighs a direct read like one first place.
func TestListSortsByReads(t *testing.T) {
	e := readsTest(t)
	use := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"use"}`)
	assert.Equal(t, []string{"notes/a", "notes/b", "notes/c", "notes/d"}, paths(t, use), "the default way is descending, rows of one figure in path order")
	a := readsOfRow(t, use, 0)
	assert.Equal(t, float64(2), a["opened"], "a was opened twice")
	assert.Equal(t, float64(2), a["use"])
	assert.Equal(t, float64(0), a["rank_weight"])
	assert.Contains(t, a, "last_opened_at")
	assert.NotContains(t, a, "last_shown_at", "a was never in an answer")
	b := readsOfRow(t, use, 1)
	assert.Equal(t, float64(1), b["shown_word"], "b was shown by the words")
	assert.Equal(t, float64(0), b["shown_vector"])
	assert.Equal(t, float64(1000), b["shown_w"], "at the first place")
	assert.Equal(t, float64(1), b["rank_weight"])
	assert.Equal(t, float64(1), b["use"])
	assert.Contains(t, b, "last_shown_at")
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(0), "shown_w": float64(0), "opened": float64(0),
		"rank_weight": float64(0), "use": float64(0)}, readsOfRow(t, use, 2), "a concept never read answers zeros and no stamp")

	asc := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"use","order":"asc"}`)
	assert.Equal(t, []string{"notes/c", "notes/d", "notes/b", "notes/a"}, paths(t, asc))
	assert.Equal(t, []string{"notes/a", "notes/b", "notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"opened"}`)))
	assert.Equal(t, []string{"notes/b", "notes/a", "notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"shown"}`)),
		"shown: the later of two equal figures' rows in path order, the never-read last")
	assert.Equal(t, []string{"notes/c", "notes/d", "notes/a", "notes/b"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"last_read"}`)),
		"last_read ascends by default: the stale first, the never-read before any read")
	assert.Equal(t, []string{"notes/b", "notes/a", "notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"last_read","order":"desc"}`)),
		"the latest read first, the never-read last")

	assert.Equal(t, []string{"notes/b", "notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","unopened":true}`)), "never opened directly")
	assert.Equal(t, []string{"notes/a", "notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","unshown":true}`)), "never in an answer")
	assert.Equal(t, []string{"notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","unopened":true,"unshown":true}`)))

	// A projection names reads as it names the row's other keys — on a listing by the path too, zeros
	// included; and the path listing's whole row is what it was.
	thin := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","fields":["path","reads"]}`)
	for _, row := range thin["concepts"].([]any) {
		assert.Len(t, row, 2, "path and reads only: %v", row)
	}
	assert.Equal(t, float64(2), readsOfRow(t, thin, 0)["opened"])
	plain := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","limit":10}`)
	assert.NotContains(t, plain["concepts"].([]any)[0], "reads", "the listing by the path carries no reads unless fields names them")
	assert.Equal(t, []string{"notes/a", "notes/b", "notes/c", "notes/d"}, paths(t, plain), "the path is the default sort")
	assert.Equal(t, []string{"notes/d", "notes/c", "notes/b", "notes/a"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","order":"desc"}`)), "the path, descending")
}

// A listing by reads pages by its cursor: no row twice and none left out, the cursor bound to the four
// inputs — one sent with another of them is refused — and a long default page is slim with the reads
// beside the slim five.
func TestListByReadsPagesByCursor(t *testing.T) {
	e := readsTest(t)
	first := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"use","limit":2}`)
	assert.Equal(t, []string{"notes/a", "notes/b"}, paths(t, first))
	next, _ := first["next_cursor"].(string)
	require.NotEmpty(t, next)
	second := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"use","limit":2,"cursor":`+js(next)+`}`)
	assert.Equal(t, []string{"notes/c", "notes/d"}, paths(t, second))
	assert.NotContains(t, second, "next_cursor", "the last page")
	// The stamp: a row a page by the latest read, through a cursor of a concept never read and of one
	// with a stamp.
	var walked []string
	cur := ""
	for range 5 {
		args := `{"bundle":"ops","prefix":"notes/","sort":"last_read","limit":1`
		if cur != "" {
			args += `,"cursor":` + js(cur)
		}
		late := e.must(toolMemoryList, args+`}`)
		walked = append(walked, paths(t, late)...)
		cur, _ = late["next_cursor"].(string)
		if cur == "" {
			break
		}
	}
	assert.Equal(t, []string{"notes/c", "notes/d", "notes/a", "notes/b"}, walked)
	for _, other := range []string{
		`"sort":"opened"`, `"sort":"opened","order":"desc"`, `"sort":"use","order":"asc"`, `"sort":"use","unopened":true`, `"unshown":true`, `"order":"asc"`,
	} {
		assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"ops","prefix":"notes/","limit":2,`+other+`,"cursor":`+js(next)+`}`), "another listing", other)
	}
	// A cursor of the path listing still continues the path listing.
	p := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","limit":1}`)
	path, _ := p["next_cursor"].(string)
	require.NotEmpty(t, path)
	assert.Equal(t, []string{"notes/b", "notes/c", "notes/d"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","sort":"path","cursor":`+js(path)+`}`)), "no sort and the path are one listing")
}

// A long default page of a listing by reads is slim, with the reads beside the slim five: the figure the
// page is ordered by stands on every row.
func TestListByReadsSlimPage(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for i := range 55 {
		f.put(t, opsBundle, "many/n"+fmt.Sprintf("%02d", i), "---\ntype: Note\ntitle: n\n---\nNote.\n")
	}
	slim := e.must(toolMemoryList, `{"bundle":"ops","prefix":"many/","sort":"use"}`)
	assert.Equal(t, true, slim["slim"])
	require.Len(t, slim["concepts"].([]any), 55)
	for _, row := range slim["concepts"].([]any) {
		assert.Len(t, row, 6, "the slim five and reads: %v", row)
	}
}

// The bundle restriction holds on the listings by reads: a restricted token's page never shows a foreign
// concept, however read, and names no slug it was not given.
func TestListByReadsHoldsTheBundleRestriction(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"a", "b"} {
		f.put(t, opsBundle, "notes/"+p, "---\ntype: Note\ntitle: ops "+p+"\n---\nNote quuxbow "+p+".\n")
		f.put(t, "beta", "notes/"+p, "---\ntype: Note\ntitle: beta "+p+"\n---\nNote quuxbow "+p+".\n")
	}
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	e := f.endpoint(t, restricted)
	e.must(toolMemorySearch, `{"query":"quuxbow","mode":"word"}`)
	e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`)
	// A read of a foreign bundle is refused, and counts nothing there.
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"beta","path":"notes/a"}`), "not found")
	for args, want := range map[string][]string{
		`"sort":"use"`:                 {"notes/b", "notes/a"},
		`"sort":"shown"`:               {"notes/a", "notes/b"},
		`"sort":"use","limit":1`:       {"notes/b"},
		`"unopened":true`:              {"notes/a"},
		`"sort":"path","order":"desc"`: {"notes/b", "notes/a"},
	} {
		page := e.must(toolMemoryList, `{"bundle":"ops",`+args+`}`)
		rows := summaries(t, page["concepts"])
		assert.Equal(t, want, paths(t, page), args)
		for i := range rows {
			assert.True(t, strings.HasPrefix(rows[i].Title, opsBundle+" "), "%s: no concept of another bundle: %s", args, rows[i].Title)
		}
	}
}

// memory_get answers a concept's reads, and each of its calls is one opening — a file, a version and a section
// alike; this call's opening is in the figure it answers. Before any read the figure is zeros and no stamp. A
// refused read counts nothing, and a search's hit carries none of it: a lookup of a hit is no verdict.
func TestGetAnswersReads(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: a\n---\n## One\n\nFirst.\n\n## Two\n\nSecond.\n")
	f.put(t, opsBundle, "notes/b", "---\ntype: Note\ntitle: b\n---\nNote with the word quuxbow in it.\n")
	reads := func(m map[string]any) map[string]any {
		r, ok := m["reads"].(map[string]any)
		require.True(t, ok, "memory_get answers reads: %v", m["reads"])
		return r
	}
	a := reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`))
	assert.Contains(t, a, "last_opened_at")
	assert.NotContains(t, a, "last_shown_at", "a was never in an answer")
	delete(a, "last_opened_at")
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(0), "shown_w": float64(0), "opened": float64(1),
		"rank_weight": float64(0), "use": float64(1)}, a, "this call is the first opening")

	for _, args := range []string{`{"bundle":"ops","path":"notes/a","section":"Two"}`, `{"bundle":"ops","path":"notes/a","version":1}`, `{"bundle":"ops","path":"notes/a","offset":3,"limit":2}`} {
		e.must(toolMemoryGet, args)
	}
	a = reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","section":"One"}`))
	assert.Equal(t, float64(5), a["opened"], "five calls, five openings")

	// A read that is refused counts nothing; the one that follows sees none of them.
	for _, args := range []string{`{"bundle":"ops","path":"notes/ghost"}`, `{"bundle":"ops","path":"notes/a","section":"Missing"}`, `{"bundle":"beta","path":"notes/a"}`,
		`{"bundle":"ops","path":"notes/a","offset":100000}`, `{"bundle":"ops","path":"notes/a","section":"Two","offset":100000}`} {
		e.fails(toolMemoryGet, args)
	}
	a = reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`))
	assert.Equal(t, float64(6), a["opened"])

	// A show stands beside the openings, by the leg that placed the hit; the hit itself carries no reads.
	hits := e.must(toolMemorySearch, `{"bundle":"ops","query":"quuxbow","mode":"word"}`)["hits"].([]any)
	require.Len(t, hits, 1)
	assert.NotContains(t, hits[0], "reads", "a hit of memory_search carries no reads")
	b := reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`))
	assert.Contains(t, b, "last_shown_at")
	assert.Contains(t, b, "last_opened_at")
	delete(b, "last_shown_at")
	delete(b, "last_opened_at")
	assert.Equal(t, map[string]any{"shown_vector": float64(0), "shown_word": float64(1), "shown_w": float64(1000), "opened": float64(1),
		"rank_weight": float64(1), "use": float64(2)}, b, "one first place and one opening: use weighs them alike")
}

// noNear is a store whose near pass fails: what memory_get with near: true meets when the edges
// cannot be read.
type noNear struct{ store.Store }

func (noNear) NearOf(context.Context, int64, string, int) ([]store.NearEdge, bool, error) {
	return nil, false, errors.New("the near edges are not readable")
}

// memory_get counts its opening once the call is one it answers: an offset past the end — of the
// file or of a section — and a near pass that fails are refused calls, and a refused request counts
// nothing. The call that follows sees none of them.
func TestGetCountsAnOpeningAfterItsChecks(t *testing.T) {
	svc := service.New(noNear{teststore.Store(t)}, embedtest.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(t.Context(), plain)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), tok, opsBundle, "notes/a", "---\ntype: Note\ntitle: a\n---\n## One\n\nFirst.\n")
	require.NoError(t, err)
	e := &endpoint{t: t, url: served(t, New(svc, &Options{Version: testVersion})), token: plain}
	opened := func() float64 {
		r, ok := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)["reads"].(map[string]any)
		require.True(t, ok, "memory_get answers reads")
		n, ok := r["opened"].(float64)
		require.True(t, ok, "opened is a count: %v", r["opened"])
		return n
	}
	require.Equal(t, float64(1), opened(), "the first call is the first opening")
	for _, refused := range []struct{ args, text string }{
		{`{"bundle":"ops","path":"notes/a","near":true}`, "not readable"},
		{`{"bundle":"ops","path":"notes/a","offset":100000}`, "past the end of the file"},
		{`{"bundle":"ops","path":"notes/a","section":"One","offset":100000}`, "past the end of the section"},
	} {
		assert.Contains(t, e.fails(toolMemoryGet, refused.args), refused.text, refused.args)
	}
	assert.Equal(t, float64(2), opened(), "the refused calls counted nothing: one call of the test's own since the first")
}

// memory_get with inspect: true is a look, not a use: the concept is answered with its reads as they
// stand — no opening counted, no stamp moved — and the journal keeps no row of the call, a section
// and a version alike and a read that finds nothing alike. Without the argument a call counts one
// opening and is a row; another tool's row is as before. A token without the read scope is refused
// with the scope it needs, an inspected call alike — and the gate's refusal is a row, as any.
func TestGetInspectedCountsNoOpeningAndLeavesNoRow(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: a\n---\n## One\n\nFirst.\n")
	reads := func(m map[string]any) map[string]any {
		r, ok := m["reads"].(map[string]any)
		require.True(t, ok, "memory_get answers reads: %v", m["reads"])
		return r
	}
	rows := func() []store.JournalEntry {
		page, err := f.svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		return page.Journal
	}
	before := reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`))
	require.Contains(t, before, "last_opened_at")
	require.Equal(t, float64(1), before["opened"])
	had := len(rows())

	for _, args := range []string{``, `,"section":"One"`, `,"version":1`, `,"near":true`} {
		assert.Equal(t, before, reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true`+args+`}`)), args)
	}
	assert.Len(t, rows(), had, "an inspected call leaves no row")

	// A read that finds nothing is refused as on any call, and inspected it leaves no row either.
	assert.Contains(t, e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/ghost","inspect":true}`), "not found")
	assert.Len(t, rows(), had)
	assert.Equal(t, before, reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`)), "nothing moved")

	// inspect: false and an absent argument are to-day's: one opening, one row.
	after := reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":false}`))
	assert.Equal(t, float64(2), after["opened"])
	assert.Equal(t, float64(3), reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`))["opened"])
	kept := rows()
	require.Len(t, kept, had+2, "two calls of to-day's are two rows")
	assert.Equal(t, store.JournalAnswered, kept[len(kept)-1].Status)
	assert.Equal(t, opsBundle+"/notes/a", kept[len(kept)-1].Target, "the row keeps the key of the concept the read found")
	assert.Equal(t, []string{opsBundle + "/notes/a"}, kept[len(kept)-1].Targets, "and one key alone in its list")

	// Another tool's row is as before.
	e.must(toolMemoryList, `{"bundle":"ops"}`)
	require.Len(t, rows(), had+3, "memory_list's call is a row")

	// The scope it needs, an inspected call alike.
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`), `this token (write-only) has no "read" scope`)
	all := rows()
	require.Len(t, all, had+4, "the gate's refusal is a row, as any")
	assert.Equal(t, store.JournalRefused, all[len(all)-1].Status)
	assert.Equal(t, toolMemoryGet, all[len(all)-1].Name)
	assert.Equal(t, float64(3), reads(e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a","inspect":true}`))["opened"], "no call since moved a count")
}

// memory_list leaves a Task out of its default: a Task stored at stable — which an absent status reads as — is
// not current knowledge, and the listing's statuses alone let it through. Asked for the not-current, the tool
// lists it: that page names every type, as every listing's does.
func TestListLeavesATaskOut(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: a\n---\nNote a.\n")
	f.put(t, opsBundle, "tasks/stable", "---\ntype: Task\ntitle: A task\n---\nA task.\n")
	assert.Equal(t, []string{"notes/a"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops"}`)), "a Task is left out by default")
	assert.Equal(t, []string{"notes/a", "tasks/stable"}, paths(t, e.must(toolMemoryList, `{"bundle":"ops","include_deprecated":true}`)), "and listed with the not-current asked")
}

// A cursor made before the sort was carried names no sort: it is the path listing's, the listing's
// default then and now, and it continues that listing — with no sort given and with the path named.
// On any other listing it is refused, as a cursor of another listing is.
func TestListAfterReadsAnAbsentSortAsThePath(t *testing.T) {
	// continued is where the listing asked starts after the cursor, and whether it is continued at all:
	// a cursor of another listing is refused.
	continued := func(prefix, extra string) (store.ReadCursor, bool) {
		var in listInput
		args := `{"bundle":"ops","prefix":"` + prefix + `","cursor":` + js(encodeCursor(&cursor{Bundle: "ops", Prefix: "notes/", After: "notes/a"})) + extra + `}`
		require.NoError(t, json.Unmarshal([]byte(args), &in), args)
		after, res := listAfter(&in)
		return after, res == nil
	}
	for _, extra := range []string{``, `,"sort":"path"`, `,"order":"asc"`} {
		after, ok := continued("notes/", extra)
		require.True(t, ok, "the cursor continues the listing: %s", extra)
		assert.Equal(t, "notes/a", after.Path, extra)
	}
	for _, extra := range []string{
		`,"sort":"use"`, `,"sort":"opened"`, `,"sort":"last_read"`, `,"order":"desc"`, `,"unopened":true`, `,"unshown":true`, `,"include_deprecated":true`,
	} {
		_, ok := continued("notes/", extra)
		assert.False(t, ok, "the cursor belongs to another listing: %s", extra)
	}
	_, ok := continued("other/", ``)
	assert.False(t, ok, "the cursor names the prefix it was made for")
}
