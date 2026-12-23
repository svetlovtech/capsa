// Package hub is the stdio bindings over one loop. The hub — `capsa hub` on a
// machine that reaches several capsa servers — runs the bridge's loop over a connection to each of
// the servers of the file CAPSA_SERVERS_FILE names. A call to a tool names its server as `server`
// and is posted to that server alone, with `server` taken out, and the server's answer is written to
// stdout as it came; initialize, ping and tools/list are the hub's own answers, and the rest of the
// protocol is refused as not built.
//
// The bridge (`capsa mcp`, one server) is beside it here, on the same loop. The package opens no
// database and has no token of its own: a token is handed to it by the caller — read from the
// environment by `cmd/capsa` alone, never by the package — and nothing of the protocol reaches its
// logger.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// hubServerName is what the hub's serverInfo names it.
	hubServerName = "capsa-hub"
	// hubListID is the id of the hub's own tools/list to a server: a page of its catalog.
	hubListID = "capsa-hub-list-"
	// maxHubPages bounds the pages of one server's catalog.
	maxHubPages = 256
	// serverArg is the argument of a tool's call that names the server.
	serverArg = "server"
)

// HubOptions names the servers the hub carries to.
type HubOptions struct {
	// Servers are the file's servers, in its order, each with the token of the variable it names.
	Servers []HubServer
	// Logger receives the hub's diagnostics; nil discards them. Nothing of the protocol reaches it.
	Logger *slog.Logger
	// Version is the binary's, as the hub's serverInfo says it.
	Version string
	// MaxResultBytes is the hub's byte budget for the answer of a call asked of several servers;
	// 0: DefaultMaxResultBytes. A call to one server is carried as it came, whatever its size.
	MaxResultBytes int
	// Nonce is inside the id of every request the hub makes to a server for a call asked of
	// several, so that no client names one: random at the start when empty — sixteen bytes as
	// hex — and never sent to the client.
	Nonce string
}

// HubCheck is one server's answer to the probe of the start, as `capsa hub --check` prints it.
type HubCheck struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Reached bool   `json:"reached"`
	// Token is `active` or `refused` when the server was reached, else `unknown`.
	Token string `json:"token"`
}

// Hub carries the stdio binding on in and out to the /mcp of every server of its file: a call to a
// tool names its server as `server` and is posted to that server alone, with `server` taken out,
// and the server's answer is written to out as it came — no tool is re-described and no answer is
// re-marshalled. `initialize`, `ping` and `tools/list` are the hub's own; a notification of the
// client is swallowed, and every other method is refused with MethodNotFound. Before the first byte
// of in is read, one ping asks each server whether it is there and its token is active: one that
// does not answer is one line on stderr, and the hub goes on with the servers that answered; none
// answered is an error. The end of in ends the hub: what is in flight is dropped.
func Hub(ctx context.Context, in io.Reader, out io.Writer, opts HubOptions) error {
	if opts.Nonce == "" {
		var err error
		if opts.Nonce, err = newNonce(); err != nil {
			return err
		}
	}
	h := newHub(opts)
	for _, p := range h.peers {
		conn, err := dial(ctx, p.server.URL, p.server.Token, h.who, h.b)
		if err != nil {
			h.close()
			return fmt.Errorf("%s: server %q cannot be addressed: %w", ServersFileEnv, p.server.Name, cause(err))
		}
		p.conn = conn
	}
	if err := h.start(ctx); err != nil {
		h.close()
		return err
	}
	return h.b.run(ctx, in, out)
}

// Check asks each server once, in parallel, whether it is there and its token is active: one answer
// a server, in the file's order. A server is reached by a ping's answer alone — its token active or
// refused; any other outcome is a server not reached, which says token `unknown`.
func Check(ctx context.Context, opts HubOptions) ([]HubCheck, error) {
	h := newHub(opts)
	rows := make([]HubCheck, len(h.peers))
	var wg sync.WaitGroup
	for i, p := range h.peers {
		wg.Go(func() {
			rows[i] = HubCheck{Name: p.server.Name, URL: p.server.URL, Token: "unknown"}
			conn, err := dial(ctx, p.server.URL, p.server.Token, h.who, h.b)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			switch v, _, _ := pingOnce(ctx, conn); v {
			case answered:
				rows[i].Reached, rows[i].Token = true, "active"
			case tokenRefused:
				rows[i].Reached, rows[i].Token = true, "refused"
			default:
				// Not reached: the two answers above are the ones the document names. A ping that
				// failed, a status that is not 2xx, an error or no answer leave the row as it began.
			}
		})
	}
	wg.Wait()
	return rows, nil
}

// hub is one run of the hub: the bridge's loop over a connection to each server.
type hub struct {
	b       *bridge
	logger  *slog.Logger
	who     []header
	version string
	// peers are the servers in the file's order; byName finds one by the name a call gives.
	peers  []*peer
	byName map[string]*peer
	// maxResultBytes is HubOptions.MaxResultBytes; maxBytes answers the budget.
	maxResultBytes int
	// nonce is HubOptions.Nonce: inside the id of every fanned request, and the mark by which
	// the hub knows one.
	nonce string
	// fanMu guards fans: the calls asked of several servers, in flight by the key of their request
	// to a server. fanSem holds the places of the eight asked at once; fanWorkers counts the
	// goroutines asking — close waits for them, so that none answers into a closed stdout.
	fanMu      sync.Mutex
	fans       map[string]chan fanAnswer
	fanSem     chan struct{}
	fanWorkers sync.WaitGroup
}

// inFlightCall is a client's call posted on a connection: the connection and the call's id.
type inFlightCall struct {
	conn sdkConn
	id   jsonrpc.ID
}

// peer is one server of the file: its connection, which is made again when the SDK ends it — a
// legacy call the server refused, a ping that refused the token — so that the next call is posted
// anew.
type peer struct {
	server HubServer
	h      *hub
	mu     sync.Mutex
	// conn is nil between a renewal and the next request.
	conn sdkConn
	// calls are the calls in flight on the peer's connection, by the key of their id: a connection
	// that ends takes them, and an answer takes its own out.
	calls map[string]inFlightCall
	// said: the token's refusal was said once.
	said atomic.Bool
}

func newHub(opts HubOptions) *hub {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	h := &hub{logger: opts.Logger, version: opts.Version, maxResultBytes: opts.MaxResultBytes, nonce: opts.Nonce,
		byName: make(map[string]*peer, len(opts.Servers)), fans: map[string]chan fanAnswer{}, fanSem: make(chan struct{}, maxFanOut)}
	h.b = &bridge{logger: opts.Logger, inFlight: map[string]*pending{}, hub: h}
	h.who = whoOf(opts.Logger, envCaller())
	for _, s := range opts.Servers {
		p := &peer{server: s, h: h, calls: map[string]inFlightCall{}}
		h.peers = append(h.peers, p)
		h.byName[s.Name] = p
	}
	return h
}

// names is the file's names, in its order.
func (h *hub) names() []string {
	names := make([]string, len(h.peers))
	for i, p := range h.peers {
		names[i] = p.server.Name
	}
	return names
}

// posting is the peer's connection, made when there is none, with the call of key noted on it: a
// connection that ends takes the calls noted on it.
func (p *peer) posting(ctx context.Context, key string, id jsonrpc.ID) (sdkConn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil {
		conn, err := dial(ctx, p.server.URL, p.server.Token, p.h.who, p.h.b)
		if err != nil {
			return nil, err
		}
		p.conn = conn
	}
	if key != "" {
		p.calls[key] = inFlightCall{conn: p.conn, id: id}
	}
	return p.conn, nil
}

// renew ends the connection old when it is still the peer's: the SDK ended it, and a fresh one
// carries the next request. The calls noted on it are taken out with it — their answers never come
// on it — and answered are their ids.
func (p *peer) renew(old sdkConn) []jsonrpc.ID {
	p.mu.Lock()
	defer p.mu.Unlock()
	var taken []jsonrpc.ID
	for key, call := range p.calls {
		if call.conn == old {
			taken = append(taken, call.id)
			delete(p.calls, key)
		}
	}
	if p.conn != old {
		return taken
	}
	p.conn = nil
	_ = old.Close()
	return taken
}

// arrived: the call's answer came on the peer's connection; the call is none in flight any more.
func (p *peer) arrived(id jsonrpc.ID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.calls, idKey(id))
}

// take is the peer's connection, leaving none: the end of the hub.
func (p *peer) take() sdkConn {
	p.mu.Lock()
	defer p.mu.Unlock()
	conn := p.conn
	p.conn = nil
	return conn
}

// start asks each server once, in parallel, before stdin is read: a server that does not answer, or
// that refuses its token, is one line on stderr — the variable named, never its value — and the hub
// goes on with the servers that answered. None answered is an error. A server whose ping answered
// keeps the ping's connection; any other's is ended, and its next call makes one of its own.
func (h *hub) start(ctx context.Context) error {
	var live atomic.Int32
	var wg sync.WaitGroup
	for _, p := range h.peers {
		wg.Go(func() {
			switch v, _, _ := pingOnce(ctx, p.conn); v {
			case answered:
				live.Add(1)
				return
			case tokenRefused:
				h.logger.Warn("a server of the hub refused its token: its calls answer an error naming it until the variable names an active token",
					"server", p.server.Name, "token_env", p.server.TokenEnv)
			default:
				h.logger.Warn("a server of the hub did not answer a ping: its calls answer an error naming it until it does",
					"server", p.server.Name)
			}
			// A server whose ping answered keeps its connection. Any other is ended here: the
			// library fails a connection whose request it refused and keeps the failure, and a write on
			// it returns that failure and sends nothing. No reader runs yet to renew it, so the first
			// call would be posted on it and answer «outcome unknown» where nothing left; the next call
			// makes a connection of its own.
			p.renew(p.conn)
		})
	}
	wg.Wait()
	if live.Load() > 0 {
		return nil
	}
	return fmt.Errorf("%s: none of its servers answered a ping — %s", ServersFileEnv, strings.Join(h.names(), ", "))
}

// read is the hub's part of the loop: a reader a peer, each its connection's only reader, until the
// hub ends. A connection that fails while the hub stands is made again; every message is written as
// it came, but the answer to a call the client cancelled.
func (h *hub) read(ctx context.Context, outbound chan []byte, stop func(error)) {
	var readers sync.WaitGroup
	for _, p := range h.peers {
		readers.Go(func() { h.readPeer(ctx, p, outbound, stop) })
	}
	readers.Wait()
}

func (h *hub) readPeer(ctx context.Context, p *peer, outbound chan []byte, stop func(error)) {
	for {
		conn, err := p.posting(ctx, "", jsonrpc.ID{})
		if err != nil {
			stop(fmt.Errorf("%s: server %q cannot be addressed: %w", ServersFileEnv, p.server.Name, cause(err)))
			return
		}
		msg, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			// Ended while the hub stands: a fresh one carries what comes next, and the calls posted
			// on this one are answered by the hub — their answer never comes on it.
			h.ended(ctx, p, p.renew(conn), outbound)
			continue
		}
		if resp, ok := msg.(*jsonrpc.Response); ok {
			p.arrived(resp.ID)
			if h.fanDeliver(resp.ID, fanAnswer{resp: resp}) || h.fanBorn(resp.ID) {
				continue // a fanned request's answer: composed once every server's came, or written never — its waiter left
			}
			if !h.b.answerArrived(resp.ID) {
				continue
			}
		}
		data, err := jsonrpc.EncodeMessage(msg)
		if err != nil {
			stop(fmt.Errorf("a message of a server could not be written: %w", cause(err)))
			return
		}
		outbound <- append(data, '\n')
	}
}

// deliver does what is done of a client's message, after admit. A notification is swallowed — no
// server is initialized by the hub, /mcp is stateless — and so is a response: no server asks the
// client anything. The hub's methods are answered here; a call to a tool is carried to its server.
func (h *hub) deliver(ctx, callCtx context.Context, f *flight, msg jsonrpc.Message, outbound chan<- []byte) error {
	req, isRequest := msg.(*jsonrpc.Request)
	if !isRequest || !req.IsCall() {
		return nil
	}
	switch req.Method {
	case "initialize":
		h.answer(req.ID, h.initialised(req.Params), outbound)
	case "ping":
		h.answer(req.ID, json.RawMessage(`{}`), outbound)
	case "tools/list":
		h.answer(req.ID, h.catalog(callCtx), outbound)
	case "tools/call":
		return h.call(ctx, callCtx, f, req, outbound)
	case fanPollMethod:
		return h.poll(ctx, callCtx, f, req, outbound) // carried to its server, or one page of every server's
	default:
		h.write(&jsonrpc.Response{ID: req.ID, Error: &jsonrpc.Error{
			Code: jsonrpc.CodeMethodNotFound, Message: "the method is not built in the hub: a server is reached by tools/call, and tools/list is the union of their catalogs",
		}}, outbound)
	}
	return nil
}

// close ends every connection and waits for the workers of the calls asked of several servers:
// each ends once its connection is gone or the hub's context is — none waits for a place, and none
// is left to answer into a stdout that closed.
func (h *hub) close() {
	for _, p := range h.peers {
		if conn := p.take(); conn != nil {
			_ = conn.Close()
		}
	}
	h.fanWorkers.Wait()
}

// call carries a call to the server it names. With several servers a call that names none — or a
// name the file does not have — is refused before anything is sent: an isError answer naming what
// was asked and the file's names. `server` is taken out of the arguments before the call is posted.
// A search that names no server, and `server: "all"` on a read that takes it, is asked of every
// server at once (hub_fan.go, hub_page.go).
func (h *hub) call(ctx, callCtx context.Context, f *flight, req *jsonrpc.Request, outbound chan<- []byte) error {
	plan, refusal := h.fanOf(req)
	if refusal != nil {
		refusal.write(h, req.ID, outbound)
		return nil
	}
	if plan != nil {
		h.fan(ctx, callCtx, req, plan, outbound)
		return nil
	}
	p, posted, refusal := h.route(req)
	if refusal != nil {
		refusal.write(h, req.ID, outbound)
		return nil
	}
	return h.post(ctx, callCtx, f, req, p, posted, false, outbound)
}

// poll carries events/poll to the server it names, as any call is carried, with `server` taken out
// of its params; `server: "all"` asks every server and answers one page (hub_page.go). A stream
// (events/stream) stays refused, as every method the hub does not carry.
func (h *hub) poll(ctx, callCtx context.Context, f *flight, req *jsonrpc.Request, outbound chan<- []byte) error {
	pt := pageToolOf(fanPollMethod)
	plan, refusal := h.fanOfIn(req, pt.name, pageArgs(req, pt))
	if refusal != nil {
		refusal.write(h, req.ID, outbound)
		return nil
	}
	if plan != nil {
		h.fan(ctx, callCtx, req, plan, outbound)
		return nil
	}
	p, posted, refusal := h.routed(req, pageArgs(req, pt), true)
	if refusal != nil {
		refusal.write(h, req.ID, outbound)
		return nil
	}
	return h.post(ctx, callCtx, f, req, p, posted, true, outbound)
}

// post is the tail of a carried call: the request goes to the server's connection and its answer
// comes back as it came. A posting that failed is answered by the rule of one server's call; what the
// hub answers for a method is an error of the protocol, never a tool's result.
func (h *hub) post(ctx, callCtx context.Context, f *flight, req *jsonrpc.Request, p *peer, posted *jsonrpc.Request, method bool, outbound chan<- []byte) error {
	conn, err := p.posting(ctx, f.key, req.ID)
	if err != nil {
		h.failed(req.ID, unreachedText(p.server), method, outbound)
		return nil //nolint:nilerr // the call's answer names the server; the hub stands
	}
	err = conn.Write(callCtx, posted)
	// The context of a cancelled call is not the hub's to blame: closing the posting is what the
	// cancellation asked.
	cancelled := callCtx.Err() != nil
	if err != nil && f.key != "" {
		// The call's note leaves the peer with its failed posting — the client cancelled it, the
		// connection's end answered it already, or it is answered below — so a later end answers
		// no call twice, and none the client cancelled. The connection's end comes first when the
		// SDK fails the connection on a status the carrier saw: then its answer is the same, by
		// what was seen.
		p.arrived(req.ID)
		if h.b.takeCall(f.key) == nil {
			return nil // the client cancelled this call, or the connection's end answered it
		}
	}
	switch {
	case err == nil, cancelled:
		return nil //nolint:nilerr // the client cancelled this call: a posting closed by that is not a failure
	}
	// The connection that failed a posting is ended — the SDK ends it on some answers — and the
	// next call is tried again on one of its own. The other calls posted on it go with it.
	cut := p.renew(conn)
	if ctx.Err() == nil {
		h.ended(ctx, p, cut, outbound)
	}
	return h.notCarried(ctx, p, req, f, err, method, outbound)
}

// route says which server a call goes to and the request as it is posted; or, in its place, the
// hub's refusal. With one server `server` is never needed, and accepted when it names it.
func (h *hub) route(req *jsonrpc.Request) (p *peer, posted *jsonrpc.Request, refusal *hubSaid) {
	var params struct {
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	_ = json.Unmarshal(req.Params, &params)
	return h.routed(req, params.Arguments, false)
}

// routed is route over a call's arguments given. A method takes `server` at the top of its params,
// where a tool takes it among its arguments: there it is taken out, and the hub's refusals are the
// method's — errors of the protocol.
func (h *hub) routed(req *jsonrpc.Request, arguments map[string]json.RawMessage, method bool) (p *peer, posted *jsonrpc.Request, refusal *hubSaid) {
	said := func(text string) *hubSaid { return &hubSaid{text: text, method: method} }
	raw, named := arguments[serverArg]
	var name string
	if named && json.Unmarshal(raw, &name) != nil {
		return nil, nil, said("the call's `server` must be a string: the name of a server")
	}
	p, found := h.byName[name]
	if len(h.peers) == 1 && name == allServers {
		p, found = h.peers[0], true // with one server `all` is that one
	}
	switch {
	case named && !found:
		return nil, nil, said(fmt.Sprintf("the call names the server %q, which %s does not have: %s", name, ServersFileEnv, strings.Join(h.names(), ", ")))
	case !named && len(h.peers) > 1:
		return nil, nil, said(fmt.Sprintf("the call names no server: name one of %s as `server`", strings.Join(h.names(), ", ")))
	case !named:
		p = h.peers[0]
		return p, req, nil
	}
	// `server` is taken out: no server sees it. The rest of the message stands as it came.
	if method {
		return p, withoutServerTop(req), nil
	}
	return p, withoutServer(req), nil
}

// notCarried answers a call whose posting failed: by what the carrier saw (settle), with the
// posting's failure beside it.
func (h *hub) notCarried(ctx context.Context, p *peer, req *jsonrpc.Request, f *flight, err error, method bool, outbound chan<- []byte) error {
	h.settleAs(ctx, p, req.ID, f.rep, err, method, outbound)
	return nil
}

// ended answers the calls a connection took with it — by what the carrier saw of each, as the
// poster of a failed posting answers its own: one classification, whoever comes to the call first.
// The hub posts a call again never: the outcome of a call whose answer did not come is unknown
// when no status was seen, and the client is told so.
func (h *hub) ended(ctx context.Context, p *peer, taken []jsonrpc.ID, outbound chan<- []byte) {
	for _, id := range taken {
		// A fanned request's answer: composed once every server's came, or written never — its
		// waiter left. The ended text is what a waiter reads: a poster whose write failed forgets
		// the note and answers by what the carrier saw, and reads its waiter only when its write did
		// not fail — then its request left, and the connection ended before the answer came. A
		// poster still inside a write on a connection already failed never reads its waiter.
		if h.fanDeliver(id, fanAnswer{hubText: endedCallText(p.server)}) || h.fanBorn(id) {
			continue
		}
		// A nil reply: the client cancelled the call, or it left the flight already.
		if rep := h.b.takeCall(idKey(id)); rep != nil {
			h.settle(ctx, p, id, rep, nil, outbound)
		}
	}
}

// settle answers a call that came to no answer of its own, by what the carrier saw — the reply of
// the call's flight — and never by who of the hub asks. Two come to a failed call: the poster, when
// Write answers an error, and the reader of the connection, which wakes when the SDK fails the
// connection on a status that is not 2xx — before the posting answers, so as often as not first.
// The server's own refusal — a JSON-RPC message under a status that is not 2xx — is written as it
// came. A call the server refused at its door — a status of the fourth hundred and no message of
// the protocol, the token's refusal among them — answers the hub's error naming the server, and the
// next call tries again; a token the server refused is said on stderr once, the variable named.
// err is the posting's failure, which the reader never has: a dial's means the request was never
// sent, and answers as at the door — the reader by the carrier's mark of it on the reply. Any other
// failure — the request left and the connection ended before the answer came, a status of the fifth
// hundred — answers as a connection that ends: the call's outcome is unknown. A method's answers
// are errors of the protocol (settleAs); a tool's, isError results.
func (h *hub) settle(ctx context.Context, p *peer, id jsonrpc.ID, rep *reply, err error, outbound chan<- []byte) {
	h.settleAs(ctx, p, id, rep, err, false, outbound)
}

func (h *hub) settleAs(ctx context.Context, p *peer, id jsonrpc.ID, rep *reply, err error, method bool, outbound chan<- []byte) {
	if rep.body != nil && rep.body.Len() > 0 {
		if _, derr := jsonrpc.DecodeMessage(rep.body.Bytes()); derr == nil {
			outbound <- append(rep.body.Bytes(), '\n')
			return
		}
	}
	if ctx.Err() != nil {
		return // stdin ended, or a signal: the message is dropped with what is in flight
	}
	if refused(rep.status) && p.said.CompareAndSwap(false, true) {
		h.logger.Warn("a server of the hub refused the token of a call: its calls answer an error naming it until the variable names an active token",
			"server", p.server.Name, "token_env", p.server.TokenEnv)
	}
	if atTheDoor(rep.status) || neverLeft(err) || h.b.neverLeftOf(rep) {
		h.failed(id, unreachedText(p.server), method, outbound)
		return
	}
	h.failed(id, endedCallText(p.server), method, outbound)
}

// failed answers a call the hub knows was not carried, or whose outcome it does not know: a tool's
// isError result, a method's an error of the protocol — the same words.
func (h *hub) failed(id jsonrpc.ID, text string, method bool, outbound chan<- []byte) {
	if method {
		h.write(&jsonrpc.Response{ID: id, Error: &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: text}}, outbound)
		return
	}
	h.answer(id, toolError(text), outbound)
}

// neverLeftOf: the reply's mark that its request made no connection. The carrier sets it under the
// bridge's mutex, in the goroutine of the posting — which the reader of a hub's connection never
// waits for — so it is read under the same.
func (b *bridge) neverLeftOf(rep *reply) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return rep.neverLeft
}

// atTheDoor: the status of a request the server refused before a message of the protocol — the
// fourth hundred. Nothing of the call was done, and the hub may say so.
func atTheDoor(status int) bool {
	return status >= http.StatusBadRequest && status < http.StatusInternalServerError
}

// neverLeft: a posting's failure means the request was not sent — no connection was made. A
// dial's failure is that, a name that does not resolve or a port nothing listens on among them.
// Any other failure says nothing: a connection that ended before the answer's headers came, a
// write that failed on a connection of its own, a timeout — the server may have had the request
// and done what it asked.
func neverLeft(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// saidRefused says once, on stderr, that the server refused the token of a call: the variable
// named, never its value.
func (h *hub) saidRefused(p *peer) {
	if p.said.CompareAndSwap(false, true) {
		h.logger.Warn("a server of the hub refused the token of a call: its calls answer an error naming it until the variable names an active token",
			"server", p.server.Name, "token_env", p.server.TokenEnv)
	}
}

// unreached is the hub's error for a call the hub knows was not carried: nothing of it was sent,
// or the server refused it at its door. It names the server and nothing of the transport.
func unreached(s HubServer) json.RawMessage { return toolError(unreachedText(s)) }

func unreachedText(s HubServer) string {
	return fmt.Sprintf("the server %q did not answer: the call was not carried to it; the next call tries again", s.Name)
}

// endedCall is the hub's error for a call whose outcome it does not know: the connection ended
// before its answer came, or its posting failed after the request left. The call reached the
// server or did not, and the hub knows not which — it posts no call again.
func endedCall(s HubServer) json.RawMessage { return toolError(endedCallText(s)) }

func endedCallText(s HubServer) string {
	return fmt.Sprintf("the server %q ended the connection before the answer of this call came: the call's outcome is unknown. A read may be sent again by the client; the outcome of a write stays unknown — the hub posts no call again", s.Name)
}

// takeCall: the hub answers a call in flight itself. What comes back is the call's reply — what
// the carrier saw of it — when the call was in flight and the client did not cancel it: then it is
// out of flight and its answer is the hub's to write. A nil reply when its answer is not to be
// written: the call left the flight already, or the client cancelled it.
func (b *bridge) takeCall(key string) *reply {
	b.mu.Lock()
	defer b.mu.Unlock()
	call, ok := b.inFlight[key]
	if !ok {
		return nil
	}
	delete(b.inFlight, key)
	call.cancel()
	if call.dropped {
		return nil
	}
	return call.rep
}

// initialised is the hub's answer to initialize: the protocol version the client names when the hub
// speaks it, else the SDK's latest; tools alone, never changed; the hub's name and the binary's
// version; and an instruction naming every server in its order and the rule of `server`.
func (h *hub) initialised(params json.RawMessage) json.RawMessage {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &p)
	spoken := gomcp.SupportedProtocolVersions()
	version := spoken[0]
	if slices.Contains(spoken, p.ProtocolVersion) {
		version = p.ProtocolVersion
	}
	if h.version == "" {
		h.version = "dev"
	}
	result, _ := json.Marshal(map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]bool{"listChanged": false}},
		"serverInfo":      map[string]string{"name": hubServerName, "version": h.version},
		"instructions": fmt.Sprintf("capsa hub is one door to %d capsa servers, in this order: %s. A call to a tool names its server in the argument `server`, and reaches that server alone. tools/list is the union of their catalogs: a tool is described by the first server that lists it. A server that does not answer a call answers an error naming itself; the next call tries again. A search that names no server asks every server and answers one list — each hit names its server; the list is cut to the call's `limit` and to the hub's byte budget, and what is left out is had by a larger `limit` or a narrower `query`, asked of a server by name.",
			len(h.peers), strings.Join(h.names(), ", ")),
	})
	return result
}

// catalog is the hub's tools/list: every server is asked for its catalog at the request, in
// parallel, its pages followed until its list is whole. The union is by tool name — the first server
// of the file that lists a tool gives its description, its schemas and its annotations — and
// `server` is added to every tool's inputSchema, and to `required` of every tool but the search
// with several servers: a search that names none asks every server. A server
// that does not answer contributes nothing and is named nowhere. With one server the catalog is the
// server's own, as it came. One page: nextCursor is never answered.
func (h *hub) catalog(ctx context.Context) json.RawMessage {
	catalogs := make([][]json.RawMessage, len(h.peers))
	var wg sync.WaitGroup
	for i, p := range h.peers {
		wg.Go(func() {
			if tools, err := h.catalogOf(ctx, p.server); err == nil {
				catalogs[i] = tools
			}
		})
	}
	wg.Wait()
	if len(h.peers) == 1 {
		return toolsResult(catalogs[0])
	}
	var union []json.RawMessage
	seen := make(map[string]bool)
	for _, tools := range catalogs {
		for _, tool := range tools {
			name := nameOfTool(tool)
			if seen[name] {
				continue
			}
			seen[name] = true
			union = append(union, h.withServer(tool))
		}
	}
	return toolsResult(union)
}

// catalogOf asks one server for its whole catalog on a connection of its own — one reader a
// connection — and answers its tools as they came.
func (h *hub) catalogOf(ctx context.Context, s HubServer) ([]json.RawMessage, error) {
	conn, err := dial(ctx, s.URL, s.Token, h.who, h.b)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	var tools []json.RawMessage
	var cursor json.RawMessage
	for page := 1; ; page++ {
		params := map[string]any{"_meta": h.clientMeta()}
		if len(cursor) > 0 {
			params["cursor"] = cursor
		}
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, fmt.Errorf("the params of a tools/list: %w", err)
		}
		id, _ := jsonrpc.MakeID(fmt.Sprintf("%s%s-%d", hubListID, s.Name, page))
		result, err := ask(ctx, conn, &jsonrpc.Request{Method: "tools/list", ID: id, Params: raw})
		if err != nil {
			return nil, err
		}
		var list struct {
			Tools      []json.RawMessage `json:"tools"`
			NextCursor json.RawMessage   `json:"nextCursor"`
		}
		if err := json.Unmarshal(result, &list); err != nil {
			return nil, fmt.Errorf("%s: server %q answered tools/list with what is not a catalog", ServersFileEnv, s.Name)
		}
		tools = append(tools, list.Tools...)
		cursor = list.NextCursor
		if len(cursor) == 0 || string(cursor) == "null" || page >= maxHubPages {
			return tools, nil
		}
	}
}

// clientMeta is what a request of the hub's own carries, as a client of the revision sends it: the
// protocol version — the client's as it named it, else the SDK's latest — the hub as the client, and
// no capabilities. A server of capsa refuses a request without it (-32602), as the specification
// asks of a stateless door.
func (h *hub) clientMeta() map[string]any {
	version := h.b.versionOf()
	if version == "" {
		version = gomcp.SupportedProtocolVersions()[0]
	}
	if h.version == "" {
		h.version = "dev"
	}
	return map[string]any{
		gomcp.MetaKeyProtocolVersion:    version,
		gomcp.MetaKeyClientInfo:         map[string]string{"name": hubServerName, "version": h.version},
		gomcp.MetaKeyClientCapabilities: map[string]any{},
	}
}

// ask posts one request of the hub's own to a connection and waits for its answer: the result, or
// the failure. The connection's only reader is here.
func ask(ctx context.Context, conn sdkConn, req *jsonrpc.Request) (json.RawMessage, error) {
	rep := &reply{}
	if err := conn.Write(context.WithValue(ctx, replyKey{}, rep), req); err != nil {
		if refused(rep.status) {
			return nil, errors.New("the server refused the token")
		}
		return nil, fmt.Errorf("the request was not carried: %w", err)
	}
	for {
		msg, err := conn.Read(ctx)
		if err != nil {
			return nil, fmt.Errorf("the request was not answered: %w", err)
		}
		resp, ok := msg.(*jsonrpc.Response)
		if !ok || idKey(resp.ID) != idKey(req.ID) {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("the server answered an error: %w", resp.Error)
		}
		return resp.Result, nil
	}
}

// withServer is a tool of the union with `server` in its inputSchema: the server of a call, by its
// name — or `all` on the reads that ask every server at once. The search alone leaves it out of
// `required`: unnamed, it asks every server. The rest of the tool is as its server listed it.
func (h *hub) withServer(tool json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(tool, &fields) != nil {
		return tool
	}
	schema := map[string]json.RawMessage{}
	if len(fields["inputSchema"]) > 0 {
		if json.Unmarshal(fields["inputSchema"], &schema) != nil || schema == nil {
			schema = map[string]json.RawMessage{}
		}
	}
	// The map is the hub's before the decode: a schema that has no properties, or names null,
	// gets one all the same.
	properties := map[string]json.RawMessage{}
	if len(schema["properties"]) > 0 {
		var decoded map[string]json.RawMessage
		if json.Unmarshal(schema["properties"], &decoded) == nil && decoded != nil {
			properties = decoded
		}
	}
	description := "The server of this call, by its name: " + strings.Join(h.names(), ", ")
	needed := true
	switch nameOfTool(tool) {
	case fanSearchTool:
		description += ` — or "all", which asks every server at once and answers one list; a search that names none asks every server`
		needed = false
	case fanWhoamiTool, fanHealthTool:
		description += ` — or "all", which asks every server at once`
	case fanChangesTool, fanListTool:
		description += ` — or "all", which asks every server at once and answers one page`
	}
	properties[serverArg], _ = json.Marshal(map[string]string{"type": "string", "description": description})
	schema["properties"], _ = json.Marshal(properties)
	var required []string
	if json.Unmarshal(schema["required"], &required) != nil || required == nil {
		required = []string{}
	}
	if needed && !slices.Contains(required, serverArg) {
		required = append(required, serverArg)
	}
	schema["required"], _ = json.Marshal(required)
	fields["inputSchema"], _ = json.Marshal(schema)
	out, _ := json.Marshal(fields)
	return out
}

// toolsResult is a catalog as tools/list answers it: one page, no cursor.
func toolsResult(tools []json.RawMessage) json.RawMessage {
	if tools == nil {
		tools = []json.RawMessage{}
	}
	result, _ := json.Marshal(struct {
		Tools []json.RawMessage `json:"tools"`
	}{tools})
	return result
}

// nameOfTool is a tool's name in its catalog; "" when it has none.
func nameOfTool(tool json.RawMessage) string {
	var t struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(tool, &t)
	return t.Name
}

// toolError is an isError answer of the hub's own: the one answer of a server that is not the
// server's.
func toolError(text string) json.RawMessage {
	result, _ := json.Marshal(map[string]any{
		"content": []map[string]string{{"type": "text", "text": text}},
		"isError": true,
	})
	return result
}

// answer writes the hub's own answer to a call, unless the client cancelled it in flight.
func (h *hub) answer(id jsonrpc.ID, result json.RawMessage, outbound chan<- []byte) {
	h.write(&jsonrpc.Response{ID: id, Result: result}, outbound)
}

// write is stdout's one door for the hub's own answers: the answer to a cancelled call is not
// written.
func (h *hub) write(resp *jsonrpc.Response, outbound chan<- []byte) {
	if !h.b.answerArrived(resp.ID) {
		return
	}
	data, err := jsonrpc.EncodeMessage(resp)
	if err != nil {
		h.logger.Error("an answer of the hub could not be written")
		return
	}
	outbound <- append(data, '\n')
}
