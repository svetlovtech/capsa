package mcp

// A page across servers against spokes: memory_changes, memory_list and events/poll asked of every
// server answer one page and one cursor, the stamps' order, no row lost and none twice but after a cut.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	stamp1 = "2026-12-19T10:00:00Z"
	stamp2 = "2026-12-19T10:00:02Z"
	stamp3 = "2026-12-19T10:00:05.5Z"
	stamp4 = "2026-12-19T10:00:05.50Z" // the same instant as stamp3: a tie, by the file's order
	stamp5 = "2026-12-19T10:00:09Z"
)

func changeRow(at, path string) string {
	return fmt.Sprintf(`{"cursor":1,"at":%q,"kind":"concept.put","bundle":"ops","path":%q}`, at, path)
}

func conceptRow(path string) string {
	return fmt.Sprintf(`{"bundle":"ops","path":%q,"type":"note","title":%q,"status":"stable","version":1}`, path, path)
}

func eventRow(at string) string {
	return fmt.Sprintf(`{"eventId":"e-%s","name":"memory.changed","timestamp":%q,"data":%s}`, at, at, changeRow(at, "a"))
}

// pageSpoke is a spoke answering a call that pages: the rows after the place the call names — a
// number of its rows shown so far — at the most the page size asked, and whether more follows. A
// feed answers its next as a number, as over one log; a listing its next_cursor while more follows;
// events/poll its cursor as text.
func pageSpoke(t *testing.T, tool string, rows []string) *spoke {
	t.Helper()
	s := newSpoke(t, workCatalog)
	s.answerCall = func(w http.ResponseWriter, id string) {
		s.mu.Lock()
		require.NotEmpty(t, s.had)
		var params map[string]json.RawMessage
		_ = json.Unmarshal(s.had[len(s.had)-1].params, &params)
		s.mu.Unlock()
		var after, size int
		if tool == fanPollMethod {
			after, size = numberIn(params["cursor"]), numberIn(params["maxEvents"])
			if c := stringIn(params["cursor"]); c != "" {
				after = numberIn(json.RawMessage(c))
			}
		} else {
			var arguments map[string]json.RawMessage
			_ = json.Unmarshal(params["arguments"], &arguments)
			after, size = numberIn(arguments["since"]), numberIn(arguments["limit"])
			if c := stringIn(arguments["cursor"]); c != "" {
				after = numberIn(json.RawMessage(c))
			}
		}
		require.LessOrEqual(t, after, len(rows))
		kept, more := rows[after:], false
		if size > 0 && len(kept) > size {
			kept, more = kept[:size], true
		}
		more = more || after+len(kept) < len(rows)
		list := strings.Join(kept, ",")
		var object string
		switch tool {
		case fanChangesTool:
			object = fmt.Sprintf(`{"changes":[%s],"next_cursor":%d,"has_more":%t}`, list, after+len(kept), more)
		case fanListTool:
			next := ""
			if more {
				next = fmt.Sprintf(`,"next_cursor":"%d"`, after+len(kept))
			}
			object = fmt.Sprintf(`{"concepts":[%s]%s}`, list, next)
		default:
			object = fmt.Sprintf(`{"resultType":"complete","events":[%s],"cursor":"%d","truncated":false,"hasMore":%t,"nextPollMs":30000}`, list, after+len(kept), more)
		}
		if tool == fanPollMethod {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, id, object)
			return
		}
		answeredWith(object)(w, id)
	}
	return s
}

// callLine is a client's tools/call of a tool with arguments given.
func callLine(id int, tool, arguments string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, arguments)
}

// pageRows is a page's rows as "server:at" — a listing's as "server:path" — in their order.
func pageRows(out map[string]any, key string) []string {
	rows := out[key].([]any)
	got := make([]string, 0, len(rows))
	for _, r := range rows {
		row := r.(map[string]any)
		place, _ := row["at"].(string)
		if key == "concepts" {
			place, _ = row["path"].(string)
		}
		got = append(got, fmt.Sprint(row["server"], ":", place))
	}
	return got
}

// pageEntries is the page's `servers`, a server's entry by name.
func pageEntries(t *testing.T, out map[string]any) map[string]map[string]any {
	t.Helper()
	return fanEntriesOf(t, out)
}

// askedOf is what a spoke was asked for a method, the arguments of each call.
func askedOf(s *spoke, method string) []map[string]json.RawMessage {
	var args []map[string]json.RawMessage
	calls := s.callsOf(method)
	for i := range calls {
		var params map[string]json.RawMessage
		_ = json.Unmarshal(calls[i].params, &params)
		if method != "tools/call" {
			args = append(args, params)
			continue
		}
		var arguments map[string]json.RawMessage
		_ = json.Unmarshal(params["arguments"], &arguments)
		args = append(args, arguments)
	}
	return args
}

// newest is the last line a session wrote: a session keeps every line, so a call after the first
// reads the newest, never the first.
func newest(t *testing.T, lines []string) string {
	t.Helper()
	require.NotEmpty(t, lines)
	return lines[len(lines)-1]
}

// Two feeds answer one page by their stamps, the oldest first, a tie by the file's order, every row
// with `server`; a listing answers one page by the concept's key across both. No more follows: no cursor.
func TestHubPageMergesByTheStampsAndByKey(t *testing.T) {
	work, home := pageSpoke(t, fanChangesTool, []string{changeRow(stamp1, "w1"), changeRow(stamp3, "w2")}),
		pageSpoke(t, fanChangesTool, []string{changeRow(stamp2, "h1"), changeRow(stamp4, "h2"), changeRow(stamp5, "h3")})
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(callLine(5, fanChangesTool, `{"since":0,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	assert.Equal(t, []string{"work:" + stamp1, "home:" + stamp2, "work:" + stamp3, "home:" + stamp4, "home:" + stamp5}, pageRows(out, "changes"))
	assert.False(t, out["has_more"].(bool))
	assert.NotContains(t, out, "next_cursor", "nothing follows: no cursor")
	assert.Equal(t, 2.0, pageEntries(t, out)["work"]["rows"])
	assert.Equal(t, 3.0, pageEntries(t, out)["home"]["rows"])
	assert.Len(t, askedOf(work, "tools/call"), 1, "a call is posted once to each server")
	assert.Len(t, askedOf(home, "tools/call"), 1)
	require.Equal(t, "0", string(askedOf(work, "tools/call")[0]["since"]))

	lw, lh := pageSpoke(t, fanListTool, []string{conceptRow("b"), conceptRow("d")}), pageSpoke(t, fanListTool, []string{conceptRow("a"), conceptRow("c")})
	s = startHub(t, nil, lw.server("work"), lh.server("home"))
	s.say(callLine(6, fanListTool, `{"bundle":"ops","server":"all"}`))
	out, _, isError = fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	assert.Equal(t, []string{"home:a", "work:b", "home:c", "work:d"}, pageRows(out, "concepts"))
	assert.NotContains(t, out, "next_cursor", "memory_list answers next_cursor alone, and none at the end")
}

// A server with more and one without: the cursor names the first alone; the continuation asks it
// alone, with ITS cursor; a server added to the file since is not asked on a continuation.
func TestHubPageCursorAsksTheOnesWithMore(t *testing.T) {
	work := pageSpoke(t, fanChangesTool, []string{changeRow(stamp1, "w1"), changeRow(stamp2, "w2"), changeRow(stamp3, "w3")})
	home := pageSpoke(t, fanChangesTool, []string{changeRow(stamp4, "h1")})
	lab := pageSpoke(t, fanChangesTool, []string{changeRow(stamp5, "l1")})
	s := startHub(t, nil, work.server("work"), home.server("home"))
	// The page size 2 is a share of 1 a server.
	s.say(callLine(5, fanChangesTool, `{"since":0,"limit":2,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	assert.Equal(t, []string{"work:" + stamp1, "home:" + stamp4}, pageRows(out, "changes"))
	require.True(t, out["has_more"].(bool))
	c, ok := decodeHubCursor(out["next_cursor"].(string))
	require.True(t, ok)
	assert.Equal(t, fanChangesTool, c.Tool)
	require.Len(t, c.Servers, 1, "the cursor names the server with more alone")
	place := c.Servers["work"]
	assert.True(t, place.More)
	assert.Equal(t, "1", string(place.At["since"]), "the server's own next, a number over one log")
	assert.Equal(t, 2, c.Page, "the walk's page size is in the cursor")
	assert.Empty(t, c.Args, "every argument but the paging ones is bound")
	require.NoError(t, s.end())

	// The walk goes on under a file that gained a server: it is not asked — a new call takes it in.
	s = startHub(t, nil, work.server("work"), home.server("home"), lab.server("lab"))
	s.say(callLine(6, fanChangesTool, fmt.Sprintf(`{"cursor":%q,"server":"all"}`, out["next_cursor"])))
	out, _, isError = fanned(t, newest(t, s.out.await(t, 1)))
	require.False(t, isError)
	assert.Equal(t, []string{"work:" + stamp2, "work:" + stamp3}, pageRows(out, "changes"))
	assert.False(t, out["has_more"].(bool), "the walk is at its end")
	assert.NotContains(t, out, "next_cursor")
	assert.Len(t, askedOf(work, "tools/call"), 2, "work is asked again, from its own next")
	assert.Equal(t, "1", string(askedOf(work, "tools/call")[1]["since"]))
	assert.Len(t, askedOf(home, "tools/call"), 1, "home said no more follows: not asked again")
	assert.Empty(t, askedOf(lab, "tools/call"), "a server the cursor does not name is not asked")
}

// The cursor is bound to its call: sent to another tool, with another filter, or with an opening
// beside it, it is refused and nothing is asked.
func TestHubPageCursorIsBoundToItsCall(t *testing.T) {
	work, home := pageSpoke(t, fanChangesTool, []string{changeRow(stamp1, "w1"), changeRow(stamp2, "w2")}), pageSpoke(t, fanChangesTool, []string{changeRow(stamp3, "h1")})
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(callLine(5, fanChangesTool, `{"since":0,"bundle":"ops","limit":2,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	cursor := out["next_cursor"].(string)
	for i, tt := range []struct {
		name, tool, arguments string
		said                  string
	}{
		{name: "another tool", tool: fanListTool, arguments: fmt.Sprintf(`{"cursor":%q,"bundle":"ops","server":"all"}`, cursor), said: "not made for this call"},
		{name: "other filters", tool: fanChangesTool, arguments: fmt.Sprintf(`{"cursor":%q,"bundle":"other","server":"all"}`, cursor), said: "other arguments"},
		{name: "an opening beside it", tool: fanChangesTool, arguments: fmt.Sprintf(`{"cursor":%q,"since":0,"bundle":"ops","server":"all"}`, cursor), said: "by the cursor alone"},
		{name: "a server's own cursor", tool: fanChangesTool, arguments: `{"cursor":"not-of-the-hub","bundle":"ops","server":"all"}`, said: "not made for this call"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s.say(callLine(6, tt.tool, tt.arguments))
			assert.Contains(t, toolSaid(t, newest(t, s.out.await(t, i+2))), tt.said)
			assert.Len(t, s.out.of(), i+2, "the refusal is the hub's own: nothing more was answered")
		})
	}
	assert.Len(t, askedOf(work, "tools/call"), 1, "nothing more was asked")
	assert.Len(t, askedOf(home, "tools/call"), 1)
}

// A server that fails is its entry with its error and the others' rows stand; every one failing is an
// isError. The failed server is asked again on a continuation, and answers its rows then.
func TestHubPageNeverSilent(t *testing.T) {
	work, home := pageSpoke(t, fanChangesTool, []string{changeRow(stamp1, "w1")}), pageSpoke(t, fanChangesTool, []string{changeRow(stamp2, "h1")})
	away := home.answerCall
	home.answerCall = func(w http.ResponseWriter, id string) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"the token may read nothing"}],"isError":true}}`, id)
	}
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(callLine(5, fanChangesTool, `{"since":0,"limit":1,"server":"all"}`))
	out, text, isError := fanned(t, newest(t, s.out.await(t, 1)))
	require.False(t, isError, text)
	assert.Equal(t, []string{"work:" + stamp1}, pageRows(out, "changes"))
	assert.Equal(t, "the token may read nothing", pageEntries(t, out)["home"]["error"])
	require.True(t, out["has_more"].(bool), "a failed server is never a walk's end")
	home.answerCall = away
	s.say(callLine(6, fanChangesTool, fmt.Sprintf(`{"cursor":%q,"server":"all"}`, out["next_cursor"])))
	out, _, isError = fanned(t, newest(t, s.out.await(t, 2)))
	require.False(t, isError)
	assert.Equal(t, []string{"home:" + stamp2}, pageRows(out, "changes"), "the failed server answers its rows on the next page")
	assert.False(t, out["has_more"].(bool))

	for _, spoke := range []*spoke{work, home} {
		spoke.answerCall = func(w http.ResponseWriter, id string) {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"down"}],"isError":true}}`, id)
		}
	}
	s.say(callLine(7, fanChangesTool, `{"since":0,"server":"all"}`))
	_, text, isError = fanned(t, newest(t, s.out.await(t, 3)))
	require.True(t, isError, "every server failed")
	assert.Contains(t, text, "every server failed to answer the call")
}

// Two pages that together outgrow the hub's byte budget: the page is a prefix of the merged order,
// whole rows from the end, within its budget. A server whose rows all stand in the page is whole —
// its own next and the walk's share — and one whose rows stand past the cut is cut: the call's
// opening and the rows the page kept; the continuation asks each so.
func TestHubPageFitsTheHubsBudget(t *testing.T) {
	long := strings.Repeat("x", 400)
	wRows, hRows := make([]string, 0, 6), make([]string, 0, 6)
	for i := range 6 {
		wRows = append(wRows, changeRow(fmt.Sprintf("2026-12-19T10:00:1%dZ", i), "w"+long))
		hRows = append(hRows, changeRow(fmt.Sprintf("2026-12-19T10:00:0%dZ", i), "h"+long))
	}
	work, home := pageSpoke(t, fanChangesTool, wRows), pageSpoke(t, fanChangesTool, hRows)
	// Each server is asked four of its six and says more follows. The merged order is home's four,
	// then work's four: a budget that holds five of the eight — home's page whole, one of work's.
	five := 0
	for _, row := range append(append([]string{}, hRows[:4]...), wRows[:1]...) {
		five += len(withServer(json.RawMessage(row), "home"))
	}
	budget := five + 420
	s := startHubBudgeted(t, budget, work.server("work"), home.server("home"))
	s.say(callLine(5, fanChangesTool, `{"since":0,"limit":8,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(raw), budget, "the page is within the hub's budget")
	walk := pageRows(out, "changes")
	assert.Len(t, walk, 5, "a prefix of the merged order: the budget holds five rows, not six")
	assert.Equal(t, "home", strings.Split(walk[0], ":")[0], "home's page stands whole first")
	c, ok := decodeHubCursor(out["next_cursor"].(string))
	require.True(t, ok)
	whole := c.Servers["home"]
	assert.Equal(t, "4", string(whole.At["since"]), "the whole server from its own next")
	assert.Equal(t, 4, whole.Size, "asked with the walk's share")
	cut := c.Servers["work"]
	assert.Equal(t, 1, cut.Size, "the cut server is asked with the rows the page kept")
	assert.Equal(t, "0", string(cut.At["since"]), "from the call's opening")

	s.say(callLine(6, fanChangesTool, fmt.Sprintf(`{"cursor":%q,"server":"all"}`, out["next_cursor"])))
	out, _, isError = fanned(t, newest(t, s.out.await(t, 2)))
	require.False(t, isError)
	assert.Equal(t, []string{"home:2026-12-19T10:00:04Z", "home:2026-12-19T10:00:05Z", "work:2026-12-19T10:00:10Z"}, pageRows(out, "changes"),
		"the walk in its order: the cut server's first row, asked for alone")
	asked := askedOf(home, "tools/call")
	assert.JSONEq(t, `{"since":4,"limit":4}`, string(argumentsAs(t, asked[1])), "home from its own next, with its share")
	asked = askedOf(work, "tools/call")
	assert.JSONEq(t, `{"since":0,"limit":1}`, string(argumentsAs(t, asked[1])), "work from the call's opening, with the rows kept")
	assert.False(t, pageEntries(t, out)["home"]["more"].(bool), "home is at its end: its walk is not asked again")
}

// argumentsAs is a map of arguments as one text.
func argumentsAs(t *testing.T, arguments map[string]json.RawMessage) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(arguments)
	require.NoError(t, err)
	return raw
}

// A server whose rows all stand past the cut is untouched: asked again on a continuation from the
// cursor the call sent it, with no page size — none was named.
func TestHubPageUntouchedServerIsAskedAgain(t *testing.T) {
	hRows := []string{changeRow("2026-12-19T10:00:00Z", "h0"), changeRow("2026-12-19T10:00:00.5Z", "h1"), changeRow("2026-12-19T10:00:01Z", "h2")}
	wRows := []string{changeRow("2026-12-19T10:00:02Z", "w0"), changeRow("2026-12-19T10:00:03Z", "w1")}
	work, home := pageSpoke(t, fanChangesTool, wRows), pageSpoke(t, fanChangesTool, hRows)
	// A budget that holds home's three rows and the page's keys, and not one of work's.
	three := 0
	for _, row := range hRows {
		three += len(withServer(json.RawMessage(row), "home"))
	}
	s := startHubBudgeted(t, three+300, work.server("work"), home.server("home"))
	s.say(callLine(5, fanChangesTool, `{"since":0,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	assert.Len(t, pageRows(out, "changes"), 3, "home's page whole; work's rows stand past the cut")
	entries := pageEntries(t, out)
	assert.Zero(t, entries["work"]["rows"], "untouched")
	assert.False(t, entries["home"]["more"].(bool), "home is at its end")
	c, ok := decodeHubCursor(out["next_cursor"].(string))
	require.True(t, ok)
	_, named := c.Servers["home"]
	assert.False(t, named, "a server at its end is not in the cursor")
	assert.Equal(t, pagePlace{At: map[string]json.RawMessage{"since": json.RawMessage("0")}, More: true}, c.Servers["work"], "the call's opening, and no page size")

	s.say(callLine(6, fanChangesTool, fmt.Sprintf(`{"cursor":%q,"server":"all"}`, out["next_cursor"])))
	out, _, isError = fanned(t, newest(t, s.out.await(t, 2)))
	require.False(t, isError)
	assert.Equal(t, []string{"work:2026-12-19T10:00:02Z", "work:2026-12-19T10:00:03Z"}, pageRows(out, "changes"))
	assert.NotContains(t, out, "next_cursor")
	assert.Len(t, askedOf(home, "tools/call"), 1)
	asked := askedOf(work, "tools/call")
	require.Len(t, asked, 2)
	assert.JSONEq(t, `{"since":0}`, string(argumentsAs(t, asked[1])), "asked again from the call's opening")
}

// memory_list answers next_cursor alone, as a server does: present while more follows and never
// has_more; a continuation asks each server from its own cursor.
func TestHubListAnswersNextCursorAlone(t *testing.T) {
	lw, lh := pageSpoke(t, fanListTool, []string{conceptRow("a"), conceptRow("c"), conceptRow("e")}),
		pageSpoke(t, fanListTool, []string{conceptRow("b"), conceptRow("d"), conceptRow("f")})
	s := startHub(t, nil, lw.server("work"), lh.server("home"))
	s.say(callLine(5, fanListTool, `{"bundle":"ops","limit":2,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	assert.Equal(t, []string{"work:a", "home:b"}, pageRows(out, "concepts"), "a share of one row a server")
	assert.NotContains(t, out, "has_more", "a listing says more by its cursor alone")
	require.Contains(t, out, "next_cursor")
	c, ok := decodeHubCursor(out["next_cursor"].(string))
	require.True(t, ok)
	assert.Equal(t, fanListTool, c.Tool)
	assert.Len(t, c.Servers, 2)
	for name, server := range c.Servers {
		assert.Equal(t, `"1"`, string(server.At["cursor"]), name)
		assert.True(t, server.More, name)
	}
	assert.JSONEq(t, `{"bundle":"ops"}`, string(argumentsAs(t, map[string]json.RawMessage{"bundle": c.Args["bundle"]})), "the listing's filters are bound")

	s.say(callLine(6, fanListTool, fmt.Sprintf(`{"cursor":%q,"server":"all"}`, out["next_cursor"])))
	out, _, isError = fanned(t, newest(t, s.out.await(t, 2)))
	require.False(t, isError)
	assert.Equal(t, []string{"work:c", "home:d"}, pageRows(out, "concepts"))
	for _, spoke := range []*spoke{lw, lh} {
		asked := askedOf(spoke, "tools/call")
		require.Len(t, asked, 2)
		assert.JSONEq(t, `{"bundle":"ops","cursor":"1","limit":1}`, string(argumentsAs(t, asked[1])), "from its own cursor, with its share")
	}
	s.say(callLine(7, fanListTool, fmt.Sprintf(`{"cursor":%q,"server":"all"}`, out["next_cursor"])))
	out, _, isError = fanned(t, newest(t, s.out.await(t, 3)))
	require.False(t, isError)
	assert.Equal(t, []string{"work:e", "home:f"}, pageRows(out, "concepts"))
	assert.NotContains(t, out, "next_cursor", "absent at the end")
}

// The whole walk over two feeds gives every row of both, each at most twice.
func TestHubPageWalkLosesNoRow(t *testing.T) {
	wRows, hRows := make([]string, 0, 12), make([]string, 0, 12)
	want := map[string]int{}
	for i := range 12 {
		at := fmt.Sprintf("2026-12-19T10:%02d:%02dZ", i/2, (i%2)*30+i)
		wRows = append(wRows, changeRow(at, fmt.Sprintf("w%d", i)))
		want["work:"+at] = 0
		at2 := fmt.Sprintf("2026-12-19T10:%02d:%02d.5Z", i/2, (i%2)*30+i)
		hRows = append(hRows, changeRow(at2, fmt.Sprintf("h%d", i)))
		want["home:"+at2] = 0
	}
	work, home := pageSpoke(t, fanChangesTool, wRows), pageSpoke(t, fanChangesTool, hRows)
	s := startHubBudgeted(t, 3000, work.server("work"), home.server("home"))
	arguments, id := `{"since":0,"limit":5,"server":"all"}`, 5
	for range 30 {
		s.say(callLine(id, fanChangesTool, arguments))
		out, _, isError := fanned(t, newest(t, s.out.await(t, id-4)))
		require.False(t, isError)
		for _, place := range pageRows(out, "changes") {
			want[place]++
		}
		next, has := out["next_cursor"]
		if !has {
			break
		}
		arguments = fmt.Sprintf(`{"cursor":%q,"server":"all"}`, next)
		id++
	}
	for place, n := range want {
		assert.GreaterOrEqual(t, n, 1, "%s is in the walk", place)
		assert.LessOrEqual(t, n, 2, "%s repeats once at the most", place)
	}
}

// A page size named is a share a server before dispatch: limit 10 over three servers asks each 4,
// and the page holds 10 rows at the most.
func TestHubPageNarrowsThePageSize(t *testing.T) {
	rows := make([]string, 0, 8)
	for i := range 8 {
		rows = append(rows, changeRow(fmt.Sprintf("2026-12-19T10:00:0%dZ", i), fmt.Sprintf("p%d", i)))
	}
	spokes := []*spoke{pageSpoke(t, fanChangesTool, rows), pageSpoke(t, fanChangesTool, rows), pageSpoke(t, fanChangesTool, rows)}
	s := startHub(t, nil, spokes[0].server("a"), spokes[1].server("b"), spokes[2].server("c"))
	s.say(callLine(5, fanChangesTool, `{"since":0,"limit":10,"server":"all"}`))
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	require.False(t, isError)
	assert.LessOrEqual(t, len(out["changes"].([]any)), 10)
	for _, spoke := range spokes {
		asked := askedOf(spoke, "tools/call")
		require.Len(t, asked, 1)
		assert.Equal(t, "4", string(asked[0]["limit"]))
	}
}

// events/poll: with `all` the merged page as the answer's result, every row with `server`, a cursor
// while more follows; with one server carried as it came; a stream stays refused.
func TestHubPollAsksEveryServer(t *testing.T) {
	work, home := pageSpoke(t, fanPollMethod, []string{eventRow(stamp1), eventRow(stamp3)}), pageSpoke(t, fanPollMethod, []string{eventRow(stamp2), eventRow(stamp5)})
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":5,"method":"events/poll","params":{"name":"memory.changed","arguments":{"bundle":"ops"},"server":"all","maxEvents":2}}`)
	got := s.out.await(t, 1)
	require.Len(t, got, 1)
	var resp struct {
		Result struct {
			ResultType string `json:"resultType"`
			Events     []struct {
				Timestamp string `json:"timestamp"`
				Server    string `json:"server"`
			} `json:"events"`
			Cursor  string `json:"cursor"`
			HasMore bool   `json:"hasMore"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(got[0]), &resp))
	require.Nil(t, resp.Error)
	assert.Equal(t, "complete", resp.Result.ResultType)
	walk := make([]string, 0, len(resp.Result.Events))
	for _, e := range resp.Result.Events {
		walk = append(walk, e.Server+":"+e.Timestamp)
	}
	assert.Equal(t, []string{"work:" + stamp1, "home:" + stamp2}, walk, "a share of one row a server")
	assert.True(t, resp.Result.HasMore, "each said more follows")
	c, ok := decodeHubCursor(resp.Result.Cursor)
	require.True(t, ok)
	require.Len(t, c.Servers, 2)
	assert.Equal(t, `"1"`, string(c.Servers["work"].At["cursor"]), "a whole server from its own next")
	s.say(fmt.Sprintf(`{"jsonrpc":"2.0","id":6,"method":"events/poll","params":{"cursor":%q,"server":"all"}}`, resp.Result.Cursor))
	got = s.out.await(t, 2)
	require.Len(t, got, 2)
	require.NoError(t, json.Unmarshal([]byte(got[1]), &resp))
	walk = make([]string, 0, len(resp.Result.Events))
	for _, e := range resp.Result.Events {
		walk = append(walk, e.Server+":"+e.Timestamp)
	}
	assert.Equal(t, []string{"work:" + stamp3, "home:" + stamp5}, walk, "the second page of each, by the stamps")
	assert.False(t, resp.Result.HasMore)
	asked := askedOf(work, "events/poll")
	require.Len(t, asked, 2)
	assert.Equal(t, "1", string(asked[0]["maxEvents"]), "the share of 2 over two servers")
	assert.Equal(t, `"1"`, string(asked[1]["cursor"]), "asked again from its own next")
	assert.NotContains(t, asked[1], "server", "no server sees `server`")

	s.say(`{"jsonrpc":"2.0","id":7,"method":"events/stream","params":{}}`)
	byID := answersByID(t, s.out.await(t, 3), 3)
	assert.Contains(t, byID["7"], `"code":-32601`)
}

// events/poll to a named server is carried as it came, `server` taken out; with one server `all` is
// that one; a call naming none among several is refused, as any call's.
func TestHubPollToOneServer(t *testing.T) {
	work, home := pageSpoke(t, fanPollMethod, []string{eventRow(stamp1)}), pageSpoke(t, fanPollMethod, []string{eventRow(stamp2)})
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":5,"method":"events/poll","params":{"name":"memory.changed","server":"home"}}`)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":5,"result":{"resultType":"complete","events":[{"eventId":"e-`+stamp2+`","name":"memory.changed","timestamp":"`+stamp2+`","data":{"cursor":1,"at":"`+stamp2+`","kind":"concept.put","bundle":"ops","path":"a"}}],"cursor":"1","truncated":false,"hasMore":false,"nextPollMs":30000}}`, s.out.await(t, 1)[0])
	asked := askedOf(home, "events/poll")
	require.Len(t, asked, 1)
	assert.NotContains(t, asked[0], "server")
	s.say(`{"jsonrpc":"2.0","id":6,"method":"events/poll","params":{"name":"memory.changed"}}`)
	byID := answersByID(t, s.out.await(t, 2), 2)
	assert.Contains(t, byID["6"], `"code":-32602`)
	assert.Empty(t, askedOf(work, "events/poll"))

	one := startHub(t, nil, work.server("work"))
	one.say(`{"jsonrpc":"2.0","id":7,"method":"events/poll","params":{"name":"memory.changed","server":"all"}}`)
	assert.Contains(t, one.out.await(t, 1)[0], `"resultType":"complete"`, "with one server `all` is that one, and its answer as it came")
}
