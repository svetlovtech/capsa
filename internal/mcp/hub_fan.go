package mcp

// The fan-out: the reads that ask every server at once — a search that names no server while the
// file names several, and `server: "all"` on memory_search, memory_whoami and memory_health. Each
// server is asked the same call ONCE, in parallel, eight at a time at the most, and the client is
// answered once: a search as one list, the other two as an entry a server. A server that fails is
// its entry with its error — the server's words, or the hub's — never a silent one, and one
// server failing does not fail the call.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const (
	// allServers is what `server` names to ask every server at once.
	allServers = "all"
	// maxFanOut bounds the servers a fanned call asks at once.
	maxFanOut = 8
	// hubFanID begins the id of a fanned call's request to a server (fanID).
	hubFanID = "capsa-hub-fan-"
	// fanMode is the `mode` of a federated search's answer.
	fanMode = "federated"
	// maxResultBytesEnv names the hub's byte budget where an answer tells the way out of a narrow one.
	maxResultBytesEnv = "CAPSA_MCP_MAX_RESULT_BYTES"
	// fanErrorKey and fanServerKey are the keys of a server's entry in a fanned answer.
	fanServerKey = "server"
	fanErrorKey  = "error"
)

// The reads that take `server: "all"`: the three of the fan-out and — each answered by one page and
// one cursor (hub_page.go) — memory_changes, memory_list and events/poll.
const (
	fanSearchTool = "memory_search"
	fanWhoamiTool = "memory_whoami"
	fanHealthTool = "memory_health"
)

var federatedTools = []string{fanSearchTool, fanWhoamiTool, fanHealthTool, fanChangesTool, fanListTool, fanPollMethod}

// callOf is a tools/call's tool name and its arguments as they came.
func callOf(req *jsonrpc.Request) (name string, arguments map[string]json.RawMessage) {
	var params struct {
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	_ = json.Unmarshal(req.Params, &params)
	return params.Name, params.Arguments
}

// withoutServer is the request as a server is posted it: `server` taken out of the arguments,
// the rest of the message as it came.
func withoutServer(req *jsonrpc.Request) *jsonrpc.Request {
	_, arguments := callOf(req)
	if _, named := arguments[serverArg]; !named {
		return req
	}
	delete(arguments, serverArg)
	raw, err := json.Marshal(arguments)
	if err != nil {
		return req
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(req.Params, &fields) != nil || fields == nil {
		return req
	}
	fields["arguments"] = raw
	if out, err := json.Marshal(fields); err == nil {
		return &jsonrpc.Request{ID: req.ID, Method: req.Method, Params: out}
	}
	return req
}

// fanPlan is a call asked of several servers at once: the servers in the file's order and the request
// as each is posted — the arguments as they came, `server` taken out. A page (hub_page.go) posts
// every peer its own request: a share of the page size, and on a continuation its own place.
type fanPlan struct {
	peers  []*peer
	posted *jsonrpc.Request
	// tool and arguments name a call that is no tool's — a method of the protocol — to the composer;
	// empty for a tool's.
	tool      string
	arguments map[string]json.RawMessage
	// page is set for a call that answers a page; each, aligned with peers, is what a peer is posted.
	page *pageWalk
	each []*jsonrpc.Request
}

// fanOf is a call's plan when it is asked of several servers: `server: "all"` on a read that takes
// it, or a search that names no server while the file names several. Anything else is one server's
// call — nil — or the hub's refusal, as route's. With one server `all` is that one, and the call is
// carried as every call is. fanOfIn is the same over a call's name and arguments given: events/poll
// takes them at the top of its params.
func (h *hub) fanOf(req *jsonrpc.Request) (*fanPlan, *hubSaid) {
	name, arguments := callOf(req)
	return h.fanOfIn(req, name, arguments)
}

func (h *hub) fanOfIn(req *jsonrpc.Request, name string, arguments map[string]json.RawMessage) (*fanPlan, *hubSaid) {
	raw, named := arguments[serverArg]
	var server string
	if named && json.Unmarshal(raw, &server) != nil {
		return nil, saidOf(name, "the call's `server` must be a string: the name of a server")
	}
	if len(h.peers) < 2 || !slices.Contains(federatedTools, name) {
		return nil, nil
	}
	if named && server != allServers || !named && name != fanSearchTool {
		return nil, nil
	}
	if pt := pageToolOf(name); pt != nil {
		return h.pagePlan(req, pt)
	}
	return &fanPlan{peers: slices.Clone(h.peers), posted: withoutServer(req)}, nil
}

// fanCall is one client's call asked of several servers: what each answered and how many are left.
type fanCall struct {
	h        *hub
	id       jsonrpc.ID
	tool     string
	names    []string
	outbound chan<- []byte
	// limit is the call's, when it named one: the one list — the one page — is cut to it. callDone
	// closes when the client's call ends: the client's cancellation.
	limit    int
	callDone <-chan struct{}
	// page is the call's walk, for a call that answers a page (hub_page.go).
	page *pageWalk
	mu   sync.Mutex
	rows []fanAnswer
	// waits hands a server's answer to the goroutine that posted it; left counts the servers
	// still to answer.
	waits []chan fanAnswer
	left  int
	// said is what each server's entry carries as its error once the failed servers' words were
	// cut to the budget (fitErrors); nil while they are the rows' own.
	said []string
}

// fanAnswer is what one server answered a fanned call: its response as it came, or the hub's
// words when the call was not carried or its outcome is unknown.
type fanAnswer struct {
	resp    *jsonrpc.Response
	hubText string
}

// fanID is the id of a fanned call's request to one server: the hub's nonce, then the length of
// the client's key and the key, then the server's name. The length makes no two pairs of a key and
// a name one id, and the nonce — the hub's own, made at its start and never sent — makes it one
// no client names. Its key is what the hub's notes and the peer's calls stand under, as for any
// call.
func (h *hub) fanID(id jsonrpc.ID, server string) jsonrpc.ID {
	key := idKey(id)
	born, _ := jsonrpc.MakeID(fmt.Sprintf("%s%s-%d-%s-%s", hubFanID, h.nonce, len(key), key, server))
	return born
}

// fanBorn: the id is one the hub made for a fanned request — it begins with the hub's nonce, which
// no client is given — and so is no call of the client's, whatever a client sends under it.
func (h *hub) fanBorn(id jsonrpc.ID) bool {
	s, ok := id.Raw().(string)
	return ok && strings.HasPrefix(s, hubFanID+h.nonce+"-")
}

// newNonce is the hub's nonce: sixteen random bytes as hex.
func newNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("the hub's nonce: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// fanNote, fanForget and fanDeliver are the hub's notes of the fanned calls in flight, by the key
// of a server's request: its answer — or the end of its connection — is handed to the call waiting
// for it, once.
func (h *hub) fanNote(key string, ch chan fanAnswer) {
	h.fanMu.Lock()
	defer h.fanMu.Unlock()
	h.fans[key] = ch
}

func (h *hub) fanForget(key string) {
	h.fanMu.Lock()
	defer h.fanMu.Unlock()
	delete(h.fans, key)
}

func (h *hub) fanDeliver(id jsonrpc.ID, a fanAnswer) bool {
	h.fanMu.Lock()
	ch, ok := h.fans[idKey(id)]
	if ok {
		delete(h.fans, idKey(id))
	}
	h.fanMu.Unlock()
	if !ok {
		return false
	}
	ch <- a
	return true
}

// maxBytes is the hub's byte budget for a fanned answer.
func (h *hub) maxBytes() int {
	if h.maxResultBytes <= 0 {
		return DefaultMaxResultBytes
	}
	return h.maxResultBytes
}

// fan asks every server of the plan once, in parallel, eight at a time at the most, and answers
// the client once every server answered or failed. The call is posted again never.
func (h *hub) fan(ctx, callCtx context.Context, req *jsonrpc.Request, plan *fanPlan, outbound chan<- []byte) {
	tool, arguments := callOf(req)
	if plan.tool != "" {
		tool, arguments = plan.tool, plan.arguments // a method: no tool's name, its params its arguments
	}
	fc := &fanCall{
		h: h, id: req.ID, tool: tool, outbound: outbound, left: len(plan.peers), callDone: callCtx.Done(),
		rows: make([]fanAnswer, len(plan.peers)), waits: make([]chan fanAnswer, len(plan.peers)),
		names: make([]string, len(plan.peers)), page: plan.page,
	}
	if raw, ok := arguments["limit"]; ok {
		var n int
		if json.Unmarshal(raw, &n) == nil && n > 0 {
			fc.limit = n
		}
	}
	if plan.page != nil {
		fc.limit = plan.page.size // the one page is cut to the walk's page size
	}
	for i, p := range plan.peers {
		fc.names[i] = p.server.Name
	}
	// A continuation with nothing left to ask is the page's end, answered without a server.
	if len(plan.peers) == 0 {
		fc.finish(fc.emptyPage(), "", false)
		return
	}
	// The least the hub answers is the entry of every server with nothing in it: a budget that
	// cannot hold them refuses the call before any server is asked.
	if jsonBytes(fc.empty()) > h.maxBytes() {
		fc.refuseNarrow()
		return
	}
	for i, p := range plan.peers {
		fc.waits[i] = make(chan fanAnswer, 1)
		h.fanNote(idKey(h.fanID(fc.id, p.server.Name)), fc.waits[i])
	}
	h.fanWorkers.Add(len(plan.peers))
	for i, p := range plan.peers {
		posted := plan.posted
		if plan.each != nil {
			posted = plan.each[i] // a page: every server its own request
		}
		go fc.ask(ctx, callCtx, i, p, posted)
	}
}

// finish writes a composed answer: a tool's in the envelope of a tool's answer, events/poll's as the
// answer's result.
func (fc *fanCall) finish(v any, text string, isError bool) {
	if fc.tool == fanPollMethod {
		fc.h.answerPoll(fc.id, v, text, isError, fc.outbound)
		return
	}
	fc.h.answer(fc.id, fanResult(v, text, isError), fc.outbound)
}

// empty is the call's answer with nothing of a server in it: a search's one list with an entry a
// server and no hit, the other two's entries with a server's name alone, a page with no row. It is
// the least the hub can answer.
func (fc *fanCall) empty() any {
	if fc.page != nil {
		return fc.emptyPage()
	}
	if fc.tool == fanSearchTool {
		servers := make([]fanServer, len(fc.names))
		for i, name := range fc.names {
			servers[i] = fanServer{Server: name}
		}
		return &fanSearch{Mode: fanMode, Hits: []map[string]any{}, Servers: servers}
	}
	rows := make([]map[string]json.RawMessage, len(fc.names))
	for i, name := range fc.names {
		rows[i] = map[string]json.RawMessage{fanServerKey: json.RawMessage(`"` + name + `"`)}
	}
	return &fanEntries{Servers: rows}
}

// ask posts the call to one server and waits for its answer: a place among the eight is held from
// the posting to the answer. The place is taken under the hub's context and the call's: a worker
// that gets none before one of them ends leaves without asking. A posting that failed is answered
// here by the rule of one server's call — `unreached` for what never left or was refused at the
// door, `endedCall` for the rest.
func (fc *fanCall) ask(ctx, callCtx context.Context, i int, p *peer, posted *jsonrpc.Request) {
	defer fc.h.fanWorkers.Done()
	id := fc.h.fanID(fc.id, p.server.Name)
	key := idKey(id)
	select {
	case fc.h.fanSem <- struct{}{}:
	case <-ctx.Done():
		fc.leave(key, id, p)
		return // the hub ends: no place is waited for
	case <-callCtx.Done():
		fc.leave(key, id, p)
		return // the client cancelled the call
	}
	defer func() { <-fc.h.fanSem }()
	call := &jsonrpc.Request{ID: id, Method: posted.Method, Params: posted.Params}
	rep := &reply{}
	subCtx := context.WithValue(callCtx, replyKey{}, rep)
	conn, err := p.posting(ctx, key, id)
	if err != nil {
		fc.h.fanForget(key)
		fc.done(i, fanAnswer{hubText: unreachedText(p.server)})
		return
	}
	err = conn.Write(subCtx, call)
	if err == nil {
		select {
		case a := <-fc.waits[i]:
			fc.done(i, a)
		case <-ctx.Done(): // the hub ends: what is in flight is dropped
			fc.leave(key, id, p)
		case <-callCtx.Done(): // the client cancelled the call: its answer is written never
			fc.leave(key, id, p)
		}
		return
	}
	// The call's note leaves the peer with its failed posting.
	p.arrived(id)
	fc.h.fanForget(key)
	if ctx.Err() != nil || callCtx.Err() != nil {
		fc.leave(key, id, p)
		return // the hub ends, or the client cancelled this call: no answer is written
	}
	// The connection that failed a posting is ended, and the other calls posted on it go with it.
	fc.h.ended(ctx, p, p.renew(conn), fc.outbound)
	fc.done(i, failedAnswer(fc.h, p, rep, err))
}

// failedAnswer words a posting's failure as notCarried answers the one-server call: the server's
// own refusal — a message of the protocol under a status that is not 2xx — as it sent it;
// `unreached` for a call the server refused at its door or that never left; `endedCall` for the
// rest — the call's outcome is unknown, and the hub posts it again never.
func failedAnswer(h *hub, p *peer, rep *reply, err error) fanAnswer {
	if rep.body != nil && rep.body.Len() > 0 {
		if msg, derr := jsonrpc.DecodeMessage(rep.body.Bytes()); derr == nil {
			if resp, ok := msg.(*jsonrpc.Response); ok {
				return fanAnswer{resp: resp}
			}
		}
	}
	if refused(rep.status) {
		h.saidRefused(p)
	}
	if atTheDoor(rep.status) || neverLeft(err) {
		return fanAnswer{hubText: unreachedText(p.server)}
	}
	return fanAnswer{hubText: endedCallText(p.server)}
}

// leave is a worker going without an answer — the hub ends, or the client cancelled the call: the
// hub's note and the peer's are forgotten, so that an answer which comes later finds no waiter and
// is written never, and the last to leave takes the cancelled call out of the flight. The place
// was never the leaver's, or its defer gives it back.
func (fc *fanCall) leave(key string, id jsonrpc.ID, p *peer) {
	fc.h.fanForget(key)
	p.arrived(id)
	fc.mu.Lock()
	fc.left--
	last := fc.left == 0
	fc.mu.Unlock()
	if last {
		select {
		case <-fc.callDone:
			fc.h.b.answerArrived(fc.id)
		default:
		}
	}
}

// done keeps a server's answer; the last one composes the client's answer, unless the client
// cancelled the call — the hub's write answers nothing then.
func (fc *fanCall) done(i int, a fanAnswer) {
	fc.mu.Lock()
	fc.rows[i] = a
	fc.left--
	last := fc.left == 0
	fc.mu.Unlock()
	if !last {
		return
	}
	result, text, failed := fc.compose()
	fc.finish(result, text, failed)
}

// compose is the client's answer: the one list of a search, the one page of the three that answer
// one, the entries of the other two; and whether every server failed — an isError then, its text
// naming each.
func (fc *fanCall) compose() (v any, text string, everyFailed bool) {
	switch fc.tool {
	case fanSearchTool:
		out, failed := fc.search()
		if failed {
			return out, fc.named(), true
		}
		return out, "", false
	case fanChangesTool, fanListTool, fanPollMethod:
		return fc.composePage()
	}
	out, failed := fc.entries()
	if failed {
		return out, fc.named(), true
	}
	return out, "", false
}

// refuseNarrow refuses the call before any server is asked: the hub's byte budget cannot hold the
// entry of every server with nothing in it. The way out is named.
func (fc *fanCall) refuseNarrow() {
	text := fmt.Sprintf("the byte budget (%d bytes) cannot hold the entries of %d servers empty; raise %s",
		fc.h.maxBytes(), len(fc.names), maxResultBytesEnv)
	if fc.tool == fanPollMethod {
		fc.h.answerPoll(fc.id, nil, text, true, fc.outbound)
		return
	}
	fc.h.answer(fc.id, toolError(text), fc.outbound)
}

// named words a call every server of which failed: each server and what it said, as the answer's
// entries carry it.
func (fc *fanCall) named() string {
	var text strings.Builder
	text.WriteString("every server failed to answer the call")
	for i, a := range fc.rows {
		var said string
		if fc.said != nil {
			said = fc.said[i]
		} else {
			_, said, _ = a.read()
		}
		if said == "" {
			said = "without a word"
		}
		text.WriteString("; " + fc.names[i] + ": " + said)
	}
	return text.String()
}

// fitErrors cuts the failed servers' words — an entry's error — to what the hub's budget holds: each
// to the same number of bytes, the most for which least answers true of the entries so cut; «…» in each
// when even that is over; nothing when the entries with «…» are. The cut words are what the call's
// rows say from now on (said), so the text of a call every server of which failed names them too. An
// entry of a server that answered is not touched.
func (fc *fanCall) fitErrors(entries []fanServer, least func(servers []fanServer) bool) []fanServer {
	with := func(n int) []fanServer {
		servers := slices.Clone(entries)
		for i := range servers {
			servers[i].Error = cutError(entries[i].Error, n)
		}
		return servers
	}
	cut, lo, hi := with(-1), 0, 0
	for _, e := range entries {
		hi = max(hi, len(e.Error))
	}
	if least(with(0)) {
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if least(with(mid)) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		cut = with(lo)
	}
	fc.said = make([]string, len(cut))
	for i := range cut {
		fc.said[i] = cut[i].Error
	}
	return cut
}

// cutError is a server's words in at most n bytes, never cut through a character: whole when they
// already are, «…» for an end when anything went, nothing for n below zero.
func cutError(text string, n int) string {
	if n < 0 {
		return ""
	}
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + "…"
}

// read is a server's answer: its output as the JSON the hub reads when it answered one; else its
// words.
func (a fanAnswer) read() (out json.RawMessage, said string, ok bool) {
	if a.hubText != "" {
		return nil, a.hubText, false
	}
	return outputOf(a.resp)
}

// outputOf is a server's answer as the hub reads it: the structured content when it came, else the
// text of its content. An isError answer and an error message are a failure — their words are the
// server's.
func outputOf(resp *jsonrpc.Response) (out json.RawMessage, said string, ok bool) {
	if resp == nil {
		return nil, "the server answered nothing", false
	}
	if resp.Error != nil {
		if e, ok := errors.AsType[*jsonrpc.Error](resp.Error); ok {
			return nil, e.Message, false
		}
		return nil, resp.Error.Error(), false
	}
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	if json.Unmarshal(resp.Result, &r) != nil {
		return nil, "the server answered what the hub could not read", false
	}
	for _, c := range r.Content {
		if r.IsError && c.Type == "text" && c.Text != "" {
			return nil, c.Text, false
		}
	}
	if r.IsError {
		return nil, "the server answered an error", false
	}
	if len(r.StructuredContent) > 0 && string(r.StructuredContent) != "null" {
		return r.StructuredContent, "", true
	}
	for _, c := range r.Content {
		if c.Type == "text" && json.Valid([]byte(c.Text)) {
			return json.RawMessage(c.Text), "", true
		}
	}
	return nil, "the server answered no result", false
}

// fanText and fanEnvelope are the hub's answer to a fanned call: the object as the structured content
// and as the text, as a server answers a tool — the text naming the servers when every failed.
type fanText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type fanEnvelope struct {
	Content           []fanText       `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError,omitempty"`
}

func fanResult(v any, text string, isError bool) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		raw, text = []byte("{}"), "the hub could not write the answer"
	}
	if text == "" {
		text = string(raw)
	}
	result, _ := json.Marshal(fanEnvelope{
		Content:           []fanText{{Type: "text", Text: text}},
		StructuredContent: raw,
		IsError:           isError,
	})
	return result
}

// serverSearch is a server's search answer as the hub reads it: the keys its entry speaks of.
type serverSearch struct {
	Mode           string           `json:"mode"`
	Hits           []map[string]any `json:"hits"`
	LowConfidence  bool             `json:"low_confidence"`
	Truncated      bool             `json:"truncated"`
	FallbackReason string           `json:"fallback_reason"`
	Fallback       string           `json:"fallback"`
	Reranker       string           `json:"reranker"`
}

// fanServer is one server's entry in a federated search's answer: what it answered in its own
// words, or its error.
type fanServer struct {
	Server         string `json:"server"`
	Mode           string `json:"mode,omitempty"`
	Hits           int    `json:"hits"`
	LowConfidence  bool   `json:"low_confidence"`
	Truncated      bool   `json:"truncated,omitempty"`
	HitsDropped    int    `json:"hits_dropped,omitempty"`
	FallbackReason string `json:"fallback_reason,omitempty"`
	Fallback       string `json:"fallback,omitempty"`
	Reranker       string `json:"reranker,omitempty"`
	Error          string `json:"error,omitempty"`
}

// fanSearch is a federated search's answer: the search's own shape with `server` on every hit and
// an entry a server. No cursor: the one list is cut to the call's limit and to the hub's budget,
// and what is left out is had by a larger limit or a narrower query, asked of a server by name.
type fanSearch struct {
	Mode          string           `json:"mode"`
	Hits          []map[string]any `json:"hits"`
	LowConfidence bool             `json:"low_confidence"`
	Truncated     bool             `json:"truncated,omitempty"`
	HitsDropped   int              `json:"hits_dropped,omitempty"`
	Servers       []fanServer      `json:"servers"`
}

// search composes the one list: each server's hits in the order it gave them, round-robin in the
// file's order — no score crosses a server — cut to the call's limit and then to the hub's byte
// budget, whole hits from the end. A search is known by its `mode`: an answer without one — an
// empty object, null, a list of hits alone — is a server that answered what is not a search. A
// failed server is an entry with its error; every one failed is an isError.
func (fc *fanCall) search() (*fanSearch, bool) {
	entries := make([]fanServer, len(fc.rows))
	lists := make([][]map[string]any, len(fc.rows))
	answering, low := 0, 0
	for i, a := range fc.rows {
		e := fanServer{Server: fc.names[i]}
		out, said, ok := a.read()
		var s serverSearch
		switch {
		case !ok:
			e.Error = said
		case json.Unmarshal(out, &s) != nil || s.Mode == "":
			e.Error = "the server answered what is not a search"
		default:
			e.Mode, e.LowConfidence, e.Truncated = s.Mode, s.LowConfidence, s.Truncated
			// A null among a server's hits is no hit: it is left out where the list is built, so
			// no nil map of a server's answer is written to below.
			for _, hit := range s.Hits {
				if hit != nil {
					lists[i] = append(lists[i], hit)
				}
			}
			e.Hits = len(lists[i])
			e.FallbackReason, e.Fallback, e.Reranker = s.FallbackReason, s.Fallback, s.Reranker
			answering++
			if s.LowConfidence {
				low++
			}
		}
		entries[i] = e
	}
	var merged []map[string]any
	var owners []int
	for k := 0; ; k++ {
		more := false
		for i, hits := range lists {
			if k < len(hits) {
				more = true
				hits[k][fanServerKey] = fc.names[i]
				merged = append(merged, hits[k])
				owners = append(owners, i)
			}
		}
		if !more {
			break
		}
	}
	if fc.limit > 0 && len(merged) > fc.limit {
		merged, owners = merged[:fc.limit], owners[:fc.limit]
	}
	build := func(hits []map[string]any) any {
		kept := make([]int, len(lists))
		for _, o := range owners[:len(hits)] {
			kept[o]++
		}
		servers := slices.Clone(entries)
		for i := range servers {
			servers[i].HitsDropped = len(lists[i]) - kept[i]
		}
		if hits == nil {
			hits = []map[string]any{}
		}
		return &fanSearch{
			Mode: fanMode, Hits: hits, Servers: servers,
			LowConfidence: answering > 0 && low == answering,
			Truncated:     len(hits) < len(merged),
			HitsDropped:   len(merged) - len(hits),
		}
	}
	// A failed server's words are in the answer whatever the hits, each as long as its own server's
	// budget let it be — several servers' are not the hub's. They are cut to the most the budget holds
	// beside the entries with no hit, and the hits take what is left.
	entries = fc.fitErrors(entries, func(servers []fanServer) bool {
		before := entries
		entries = servers
		fits := jsonBytes(build(nil)) <= fc.h.maxBytes()
		entries = before
		return fits
	})
	out := build(FitRowsTo(fc.h.maxBytes(), merged, build)).(*fanSearch)
	// Nothing over the budget is answered: the least answer is within it by the pre-check.
	if jsonBytes(out) > fc.h.maxBytes() {
		out = fc.empty().(*fanSearch)
	}
	return out, answering == 0
}

// fanEntries is the answer of memory_whoami and memory_health asked of every server: an entry a
// server — its answer as it came with `server` beside it, or `{server, error}`. A server whose
// entry the byte budget took is named under `dropped`.
type fanEntries struct {
	Servers   []map[string]json.RawMessage `json:"servers"`
	Truncated bool                         `json:"truncated,omitempty"`
	Dropped   []string                     `json:"dropped,omitempty"`
}

func (fc *fanCall) entries() (*fanEntries, bool) {
	rows := make([]map[string]json.RawMessage, len(fc.rows))
	live := 0
	quote := func(s string) json.RawMessage {
		raw, _ := json.Marshal(s)
		return raw
	}
	for i, a := range fc.rows {
		out, said, ok := a.read()
		var fields map[string]json.RawMessage
		switch {
		case !ok:
			rows[i] = map[string]json.RawMessage{fanServerKey: quote(fc.names[i]), fanErrorKey: quote(said)}
		case json.Unmarshal(out, &fields) != nil || fields == nil:
			rows[i] = map[string]json.RawMessage{fanServerKey: quote(fc.names[i]), fanErrorKey: quote("the server answered what is not an object")}
		default:
			fields[fanServerKey] = quote(fc.names[i])
			rows[i] = fields
			live++
		}
	}
	build := func(kept []map[string]json.RawMessage) any {
		out := &fanEntries{Servers: kept}
		if out.Truncated = len(kept) < len(rows); out.Truncated {
			out.Dropped = append(out.Dropped, fc.names[len(kept):]...)
		}
		return out
	}
	out := build(FitRowsTo(fc.h.maxBytes(), rows, build)).(*fanEntries)
	// The rows are fitted, so the answer is within the budget; an empty page's — its dropped names —
	// is checked as a search's is, and nothing over the budget is answered.
	if jsonBytes(out) > fc.h.maxBytes() {
		out = fc.empty().(*fanEntries)
	}
	return out, live == 0
}
