package hub

// A page across servers: memory_changes, memory_list and events/poll with `server: "all"` ask every
// server once and answer ONE page and ONE cursor. Each server's page is read and never changed, and
// the pages are merged into a prefix of the merged order — by their stamps, the oldest first, for the
// two feeds, by the concept's key for the listing; a tie by the file's order — as long as the call's
// page size and the hub's byte budget hold, whole rows from the end. After a page a server is whole,
// cut or untouched, and the hub's cursor says which: its own next when whole, the call's opening when
// cut, untouched or failed. A row may repeat once after a cut; none is ever lost.
//
// A FEED's cursor — memory_changes, events/poll — is a position, as a server's own is: answered at the
// end of a walk too, carrying every server's place, and a continuation of it asks every server from
// its place — a poll, answering what is new since. A first call that opens a baseline answers the
// empty page and the cursor of the baselines. A listing is walked, not polled: a cursor while more
// stands, none at the end.

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const (
	fanChangesTool = "memory_changes"
	fanListTool    = "memory_list"
	// fanPollMethod is events/poll: a method of the protocol and no tool — its `server` stands in its
	// params, and its page is the answer's result.
	fanPollMethod = "events/poll"
	// hubCursorKey is the argument a continuation sends the hub's cursor under: the key by which each
	// of the three answers its position and takes it back.
	hubCursorKey = "cursor"
)

// pageTool is what the hub reads of a call that answers a page: the key of a page's rows, the argument
// of its size, the arguments that say where a page opens — replaced together on a continuation — and
// the keys by which it says where it stopped and whether more follows.
type pageTool struct {
	name   string
	method bool // a method of the protocol: its arguments are its params, its page the answer's result
	rows   string
	size   string
	opens  []string
	next   string
	more   string // "": the next key alone says more — a listing answers next_cursor and no has_more
	feed   bool   // a feed: its cursor is a position — answered at the end of a walk, and polled from
}

var pageTools = []pageTool{
	{name: fanChangesTool, rows: "changes", size: "limit", opens: []string{hubCursorKey, "since", "since_time"}, next: "next_cursor", more: "has_more", feed: true},
	{name: fanListTool, rows: "concepts", size: "limit", opens: []string{hubCursorKey}, next: "next_cursor"},
	{name: fanPollMethod, method: true, rows: "events", size: "maxEvents", opens: []string{hubCursorKey}, next: hubCursorKey, more: "hasMore", feed: true},
}

// pageToolOf is the page a tool's or a method's call answers; nil for any other call.
func pageToolOf(name string) *pageTool {
	if i := slices.IndexFunc(pageTools, func(p pageTool) bool { return p.name == name }); i >= 0 {
		return &pageTools[i]
	}
	return nil
}

// hubSaid is the hub's refusal of a call: a tool's is an isError result, a method's an error of the
// protocol — InvalidParams, as a server answers a call of events/poll it refuses.
type hubSaid struct {
	text   string
	method bool
}

func (pt *pageTool) said(text string) *hubSaid { return &hubSaid{text: text, method: pt.method} }

func toolRefusal(text string) *hubSaid { return &hubSaid{text: text} }

// write answers the call with the refusal.
func (r *hubSaid) write(h *hub, id jsonrpc.ID, outbound chan<- []byte) {
	if r.method {
		h.write(&jsonrpc.Response{ID: id, Error: &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: r.text}}, outbound)
		return
	}
	h.answer(id, toolError(r.text), outbound)
}

// pagePlace is a server's place in the hub's cursor: the arguments that say where its next page
// opens — its own cursor when its page was kept whole, the call's when it was cut, untouched or
// failed — the page size the continuation sends it, and whether it is asked at all.
type pagePlace struct {
	At   map[string]json.RawMessage `json:"at,omitempty"`
	Size int                        `json:"size,omitempty"`
	More bool                       `json:"more"`
}

// hubCursor is the hub's cursor: the base64url of a JSON object, as a server's is made. It names a
// position a server and is bound to its call — the tool's name and the call's arguments but the
// paging ones are in it, and a cursor sent with another tool or other arguments is refused, never
// reinterpreted. A server it does not name is not asked on a continuation; one it names with no more
// is asked by a poll alone. It is not signed: it grants nothing a token could not ask for itself.
type hubCursor struct {
	Tool    string                     `json:"tool"`
	Page    int                        `json:"page,omitempty"`
	Args    map[string]json.RawMessage `json:"args"`
	Servers map[string]pagePlace       `json:"servers"`
}

func encodeHubCursor(c *hubCursor) string {
	raw, _ := json.Marshal(c) //nolint:errchkjson // a map of JSON and strings
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeHubCursor(s string) (hubCursor, bool) {
	var c hubCursor
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Tool == "" || c.Args == nil {
		return c, false
	}
	return c, true
}

// pageWalk is a call that answers a page as every server is posted: the arguments a continuation
// binds, what each peer was sent, the walk's page size — 0 when none is named — and the places of
// the servers the cursor names that this page does not ask: carried into the next cursor as they are.
type pageWalk struct {
	tool    *pageTool
	args    map[string]json.RawMessage
	sent    []pagePlace
	size    int
	carried map[string]pagePlace
}

// pageArgs is a call's arguments as they came: a tool's, or the params of a method that takes them
// at the top.
func pageArgs(req *jsonrpc.Request, pt *pageTool) map[string]json.RawMessage {
	if pt.method {
		var params map[string]json.RawMessage
		_ = json.Unmarshal(req.Params, &params)
		return params
	}
	_, arguments := callOf(req)
	return arguments
}

// pagePosted is the request as one server is posted it: the arguments given in the call's place — of
// a tool under `arguments`, the rest of its params as it came; of a method as its params.
func pagePosted(req *jsonrpc.Request, pt *pageTool, args map[string]json.RawMessage) *jsonrpc.Request {
	raw, _ := json.Marshal(args) //nolint:errchkjson // a map of JSON
	if pt.method {
		return &jsonrpc.Request{ID: req.ID, Method: req.Method, Params: raw}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(req.Params, &fields) != nil || fields == nil {
		fields = map[string]json.RawMessage{}
	}
	fields["arguments"] = raw
	params, _ := json.Marshal(fields) //nolint:errchkjson // a map of JSON
	return &jsonrpc.Request{ID: req.ID, Method: req.Method, Params: params}
}

// pagePlan is a page's plan: the servers asked and what each is posted. A first call asks every
// server, its opening arguments as they came and its page size a share of the call's. A continuation
// while some server of the cursor has more is a WALK: it asks those alone, each from its own place
// with its own page size, and carries the places of those that finished on an earlier page. A feed's
// continuation with no more is a POLL: it asks every server the cursor names from its place, and
// answers what is new since. The cursor is bound to the call: another tool, another argument beside
// the paging ones, or an opening beside the cursor, is refused before any server is asked.
func (h *hub) pagePlan(req *jsonrpc.Request, pt *pageTool) (*fanPlan, *hubSaid) {
	arguments := pageArgs(req, pt)
	bound := map[string]json.RawMessage{}
	for k, v := range arguments {
		if k != serverArg && k != pt.size && !slices.Contains(pt.opens, k) {
			bound[k] = v
		}
	}
	walk := &pageWalk{tool: pt, args: bound, size: numberIn(arguments[pt.size])}
	var places map[string]pagePlace
	if raw, named := arguments[hubCursorKey]; named && !isNull(raw) {
		c, ok := decodeHubCursor(stringIn(raw))
		if !ok || c.Tool != pt.name {
			return nil, pt.said("the cursor was not made for this call: a cursor goes back to the tool and the arguments it was answered from, or the walk starts anew")
		}
		for _, k := range pt.opens {
			if _, also := arguments[k]; also && k != hubCursorKey {
				return nil, pt.said("the cursor is sent with `" + k + "`: a continuation opens by the cursor alone")
			}
		}
		for k, v := range bound {
			if !sameJSON(c.Args[k], v) {
				return nil, pt.said("the cursor was made for other arguments: `" + k + "` is not what the walk began with")
			}
		}
		places, walk.args = c.Servers, c.Args
		if walk.size == 0 {
			walk.size = c.Page
		}
	}
	opens := map[string]json.RawMessage{}
	if places == nil {
		for _, k := range pt.opens {
			if v, ok := arguments[k]; ok {
				opens[k] = v
			}
		}
	}
	// A continuation walks while some server of the file has more; a feed's with none polls.
	walking := false
	if places != nil {
		for _, p := range h.peers {
			if places[p.server.Name].More {
				walking = true
			}
		}
		walk.carried = maps.Clone(places) // what no peer is asked with is carried
	}
	plan := &fanPlan{tool: pt.name, arguments: arguments, page: walk}
	for _, p := range h.peers {
		place := pagePlace{At: opens, Size: narrow(walk.size, len(h.peers))}
		args := map[string]json.RawMessage{}
		maps.Copy(args, walk.args)
		maps.Copy(args, opens)
		if places != nil {
			saved, named := places[p.server.Name]
			if !named || walking && !saved.More {
				continue // not in the cursor, or — on a walk — one that has no more: not asked
			}
			place = saved
			maps.Copy(args, saved.At)
			delete(walk.carried, p.server.Name)
		}
		if place.Size > 0 {
			args[pt.size], _ = json.Marshal(place.Size) //nolint:errchkjson // an int
		}
		plan.peers = append(plan.peers, p)
		plan.each = append(plan.each, pagePosted(req, pt, args))
		walk.sent = append(walk.sent, place)
	}
	return plan, nil
}

// narrow is the page size a server is asked with when the call names one: its share of the call's,
// among the servers asked, never under one row. No page size named: none is sent — a server answers
// its own default.
func narrow(size, asked int) int {
	if size <= 0 || asked <= 0 {
		return 0
	}
	return (size + asked - 1) / asked
}

// pageServer is one server's entry in a page across servers: how many of its rows the page keeps,
// whether more follows and — a server that failed, or answered what the hub could not read as its
// page — its error.
type pageServer struct {
	Server string `json:"server"`
	Rows   int    `json:"rows"`
	More   bool   `json:"more"`
	Error  string `json:"error,omitempty"`
}

// fanChanges, fanList and fanPoll are the hub's page of each call: the keys a server's page answers,
// every row with `server` beside its other keys, `servers` an entry a server, and the hub's cursor —
// present while any server has more, was cut, was untouched or failed; a feed's is present at the end
// too — where the walk stands — and a listing's absent.
type fanChanges struct {
	Changes    []json.RawMessage `json:"changes"`
	NextCursor string            `json:"next_cursor,omitempty"`
	HasMore    bool              `json:"has_more"`
	Servers    []pageServer      `json:"servers"`
}

type fanList struct {
	Concepts   []json.RawMessage `json:"concepts"`
	NextCursor string            `json:"next_cursor,omitempty"`
	Slim       bool              `json:"slim,omitempty"`
	Servers    []pageServer      `json:"servers"`
}

type fanPoll struct {
	ResultType string            `json:"resultType"`
	Events     []json.RawMessage `json:"events"`
	Cursor     string            `json:"cursor"`
	Truncated  bool              `json:"truncated"`
	HasMore    bool              `json:"hasMore"`
	NextPollMs int               `json:"nextPollMs"`
	Servers    []pageServer      `json:"servers"`
}

// emptyPage is the call's page with no row in it: the least the hub can answer, measured before any
// server is asked. A feed's carries the places its cursor named that no server was asked for: where
// the walk stands.
func (fc *fanCall) emptyPage() any {
	servers := make([]pageServer, len(fc.names))
	for i, name := range fc.names {
		servers[i] = pageServer{Server: name}
	}
	var next string
	if w := fc.page; w != nil && w.tool.feed && len(w.carried) > 0 {
		next = encodeHubCursor(&hubCursor{Tool: w.tool.name, Page: w.size, Args: w.args, Servers: w.carried})
	}
	switch fc.tool {
	case fanChangesTool:
		return &fanChanges{Changes: []json.RawMessage{}, NextCursor: next, Servers: servers}
	case fanListTool:
		return &fanList{Concepts: []json.RawMessage{}, Servers: servers}
	default:
		return &fanPoll{ResultType: resultComplete, Events: []json.RawMessage{}, Cursor: next, Servers: servers}
	}
}

// serverPage is one server's page as the hub read it.
type serverPage struct {
	rows       []json.RawMessage
	at         map[string]json.RawMessage // where the server's next page opens: the position it answered
	more       bool
	slim       bool
	nextPollMs int
	// err is a server that answered no page: its words. note is said in its entry while its rows stand.
	err, note string
}

const notAPage = "the server answered what is not a page"

// resultComplete is what a poll's result says of itself — the Events extension's word, which the door
// declares for its own answers and the hub's page declares here for the page it composes.
const resultComplete = "complete"

// pollOf is a server's answer to events/poll as the hub reads it: the page — the answer's result —
// or its error's words.
func pollOf(a fanAnswer) (out json.RawMessage, said string, ok bool) {
	if a.hubText != "" {
		return nil, a.hubText, false
	}
	if a.resp == nil {
		return nil, "the server answered nothing", false
	}
	if a.resp.Error != nil {
		if e, ok := errors.AsType[*jsonrpc.Error](a.resp.Error); ok {
			return nil, e.Message, false
		}
		return nil, a.resp.Error.Error(), false
	}
	return a.resp.Result, "", true
}

// readPage reads a server's page: its rows, where it stopped and whether more follows. A null among
// its rows is no row. A page that says more and answers no position ends the server's walk there,
// and its entry says so.
func readPage(a fanAnswer, pt *pageTool) serverPage {
	var out json.RawMessage
	var said string
	var ok bool
	if pt.method {
		out, said, ok = pollOf(a)
	} else {
		out, said, ok = a.read()
	}
	if !ok {
		return serverPage{err: said}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(out, &fields) != nil || fields == nil {
		return serverPage{err: notAPage}
	}
	var rows []json.RawMessage
	if raw, has := fields[pt.rows]; !has || json.Unmarshal(raw, &rows) != nil {
		return serverPage{err: notAPage}
	}
	var p serverPage
	for _, row := range rows {
		if !isNull(row) {
			p.rows = append(p.rows, row)
		}
	}
	next, number := positionIn(fields[pt.next])
	if number {
		p.at = map[string]json.RawMessage{"since": json.RawMessage(next)}
	} else if next != "" {
		p.at = map[string]json.RawMessage{hubCursorKey: json.RawMessage(strconv.Quote(next))}
	}
	if pt.more != "" {
		p.more = boolIn(fields[pt.more])
	} else {
		p.more = next != ""
	}
	if p.more && next == "" {
		p.more, p.note = false, "the server said more follows and answered no cursor: its walk ends here; its rows are had by a call to it by name"
	}
	if pt.name == fanListTool {
		p.slim = boolIn(fields["slim"])
	}
	p.nextPollMs = numberIn(fields["nextPollMs"])
	return p
}

// pageRow is a row of the merged page: the server's row with `server` beside its other keys, and
// what places it in the merged order.
type pageRow struct {
	raw   json.RawMessage
	stamp time.Time
	key   string
	owner int
}

// page composes the one page: the servers' pages in the merged order — by their stamps, the oldest
// first, or by the concept's key; a tie by the file's order — cut to the walk's page size and then to
// the hub's byte budget, whole rows from the end; and the hub's cursor, a place a server — a feed's
// at the end of a walk too, carrying every server's place with no more. A failed server is its entry
// with its error; every one failed is an isError.
func (fc *fanCall) composePage() (v any, text string, everyFailed bool) {
	pt, walk := pageToolOf(fc.tool), fc.page
	pages := make([]serverPage, len(fc.rows))
	live, slim, nextPollMs := 0, 0, 0
	for i := range fc.rows {
		pages[i] = readPage(fc.rows[i], pt)
		if pages[i].err == "" {
			live++
			if pages[i].slim {
				slim++
			}
			nextPollMs = max(nextPollMs, pages[i].nextPollMs)
		}
	}
	var rows []pageRow
	for i, p := range pages {
		for _, row := range p.rows {
			rows = append(rows, pageRow{raw: withServer(row, fc.names[i]), owner: i, stamp: stampOf(row, pt), key: keyOf(row, pt)})
		}
	}
	byOrder(rows, pt)
	merged, owners := make([]json.RawMessage, len(rows)), make([]int, len(rows))
	for i, r := range rows {
		merged[i], owners[i] = r.raw, r.owner
	}
	keptBy := make([]int, len(pages))
	build := func(kept []json.RawMessage) any {
		clear(keptBy)
		for _, o := range owners[:len(kept)] {
			keptBy[o]++
		}
		servers := make([]pageServer, len(pages))
		// A server that finished on an earlier page stays in the cursor by the place it finished at.
		places := make(map[string]pagePlace, len(pages)+len(walk.carried))
		maps.Copy(places, walk.carried)
		more := 0
		for i := range pages {
			e := pageServer{Server: fc.names[i], Rows: keptBy[i]}
			place, named := fc.placeOf(i, keptBy[i], &pages[i], walk)
			switch {
			case pages[i].err != "":
				e.Error = pages[i].err
			case pages[i].note != "":
				e.Error = pages[i].note
			default:
				e.More = pages[i].more
			}
			if named {
				if place.More {
					more++
				}
				places[fc.names[i]] = place
			}
			servers[i] = e
		}
		// A server answered whole is asked next with its share of the walk's page size among the
		// servers that call asks: a walk's — those that have more; a poll's — every server the cursor
		// names. A cut, untouched or failed one keeps the page size the call sent it.
		for i := range pages {
			name := fc.names[i]
			if pages[i].err != "" || keptBy[i] != len(pages[i].rows) {
				continue
			}
			place := places[name]
			if place.More {
				place.Size = narrow(walk.size, more)
			} else if pt.feed {
				place.Size = narrow(walk.size, len(places))
			}
			places[name] = place
		}
		if kept == nil {
			kept = []json.RawMessage{}
		}
		next := ""
		if more > 0 || pt.feed {
			next = encodeHubCursor(&hubCursor{Tool: pt.name, Page: walk.size, Args: walk.args, Servers: places})
		}
		switch pt.name {
		case fanChangesTool:
			return &fanChanges{Changes: kept, NextCursor: next, HasMore: more > 0, Servers: servers}
		case fanListTool:
			return &fanList{Concepts: kept, NextCursor: next, Slim: live > 0 && slim == live, Servers: servers}
		default:
			return &fanPoll{ResultType: resultComplete, Events: kept, Cursor: next, HasMore: more > 0,
				Truncated: len(kept) < len(merged), NextPollMs: nextPollMs, Servers: servers}
		}
	}
	if fc.limit > 0 && len(merged) > fc.limit {
		merged, owners = merged[:fc.limit], owners[:fc.limit]
	}
	if jsonBytes(build(nil)) > fc.h.maxBytes() {
		return build(nil), fmt.Sprintf("the byte budget (%d bytes) cannot hold this page's cursor; raise %s", fc.h.maxBytes(), maxResultBytesEnv), true
	}
	out := build(FitRowsTo(fc.h.maxBytes(), merged, build))
	if live == 0 {
		return out, fc.named(), true // every server failed: the page is an isError naming each
	}
	return out, "", false
}

// placeOf is a server's place in the hub's cursor once the page kept some of its rows. WHOLE — every
// row it answered is in the page: its own next, asked again on a walk only if it said more — and by
// a poll, a feed's, from that place. CUT — some of its rows are in the page: the call's opening, asked
// with as many rows as the page kept. UNTOUCHED — it answered rows and none reached the page: the
// call's opening and page size. A server that FAILED keeps the opening and the page size the call sent
// it and is asked again: its error is this page's entry, never its rows' end.
func (fc *fanCall) placeOf(i, kept int, p *serverPage, walk *pageWalk) (pagePlace, bool) {
	sent := walk.sent[i]
	switch {
	case p.err != "", kept == 0 && len(p.rows) > 0:
		sent.More = true
		return sent, true
	case kept < len(p.rows):
		sent.Size, sent.More = max(kept, 1), true
		return sent, true
	default:
		return pagePlace{At: p.at, More: p.more}, p.more || walk.tool.feed
	}
}

// saidOf words a refusal of a call the hub reads: a method's is an error of the protocol.
func saidOf(name, text string) *hubSaid {
	if pt := pageToolOf(name); pt != nil {
		return pt.said(text)
	}
	return toolRefusal(text)
}

// withoutServerTop is withoutServer for a method whose `server` stands in its params: taken out, the
// rest of the message as it came.
func withoutServerTop(req *jsonrpc.Request) *jsonrpc.Request {
	var fields map[string]json.RawMessage
	if json.Unmarshal(req.Params, &fields) != nil || fields == nil {
		return req
	}
	if _, named := fields[serverArg]; !named {
		return req
	}
	delete(fields, serverArg)
	if out, err := json.Marshal(fields); err == nil {
		return &jsonrpc.Request{ID: req.ID, Method: req.Method, Params: out}
	}
	return req
}

// byOrder puts the rows in the merged order: by the concept's key for the listing, by their stamps
// for the feeds; a tie by the file's order.
func byOrder(rows []pageRow, pt *pageTool) {
	slices.SortStableFunc(rows, func(a, b pageRow) int {
		var c int
		if pt.name == fanListTool {
			c = strings.Compare(a.key, b.key)
		} else {
			c = a.stamp.Compare(b.stamp)
		}
		return cmp.Or(c, cmp.Compare(a.owner, b.owner))
	})
}

// stampOf and keyOf read what places a row in the merged order: a change's `at`, an event's
// `timestamp` — a stamp that does not read is the earliest — and a concept's `path`.
func stampOf(row json.RawMessage, pt *pageTool) time.Time {
	var r struct {
		At        string `json:"at"`
		Timestamp string `json:"timestamp"`
	}
	_ = json.Unmarshal(row, &r)
	if pt.name == fanPollMethod {
		r.At = r.Timestamp
	}
	at, _ := time.Parse(time.RFC3339Nano, r.At)
	return at
}

func keyOf(row json.RawMessage, _ *pageTool) string {
	var r struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(row, &r)
	return r.Path
}

// withServer is a server's row with `server` beside its other keys: its bytes as they came. The row
// is joined by appends: no capacity is summed from its length to overflow.
func withServer(row json.RawMessage, name string) json.RawMessage {
	quoted, _ := json.Marshal(name) //nolint:errchkjson // a string
	s := bytes.TrimSpace(row)
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return s
	}
	if len(bytes.TrimSpace(s[1:len(s)-1])) == 0 {
		return append(append([]byte(`{"server":`), quoted...), '}')
	}
	var out []byte
	out = append(out, s[:len(s)-1]...)
	out = append(out, `,"server":`...)
	out = append(out, quoted...)
	return append(out, '}')
}

// positionIn reads a page's position: over several logs the text of a position; a number over one —
// memory_changes' next, which a continuation sends back as `since`.
func positionIn(raw json.RawMessage) (next string, number bool) {
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return strconv.FormatInt(n, 10), true
	}
	return stringIn(raw), false
}

func stringIn(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func numberIn(raw json.RawMessage) int {
	var n int
	if json.Unmarshal(raw, &n) != nil || n < 0 {
		return 0
	}
	return n
}

func boolIn(raw json.RawMessage) bool {
	var b bool
	_ = json.Unmarshal(raw, &b)
	return b
}

func isNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(bytes.TrimSpace(raw)) == "null"
}

// sameJSON says two arguments as they came are one value.
func sameJSON(a, b json.RawMessage) bool {
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// answerPoll writes a merged page of events/poll: the page as the answer's result; every server
// failed is an error of the protocol, its text naming each.
func (h *hub) answerPoll(id jsonrpc.ID, v any, text string, failed bool, outbound chan<- []byte) {
	if failed {
		h.write(&jsonrpc.Response{ID: id, Error: &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: text}}, outbound)
		return
	}
	raw, err := json.Marshal(v)
	if err != nil {
		h.write(&jsonrpc.Response{ID: id, Error: &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "the hub could not write the answer"}}, outbound)
		return
	}
	h.answer(id, raw, outbound)
}
