package mcp

// The hub: `capsa hub` on a machine that reaches several capsa servers — the servers of the file
// CAPSA_SERVERS_FILE names. It runs the bridge's loop over a connection to each of them. A call to a
// tool names its server as `server` and is posted to that server alone, with `server` taken out, and
// the server's answer is written to stdout as it came; initialize, ping and tools/list are the hub's
// own answers, and the rest of the protocol is refused as not built.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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
	// said: the token's refusal was said once.
	said atomic.Bool
}

func newHub(opts HubOptions) *hub {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	h := &hub{logger: opts.Logger, version: opts.Version, byName: make(map[string]*peer, len(opts.Servers))}
	h.b = &bridge{logger: opts.Logger, inFlight: map[string]*pending{}, hub: h}
	h.who = whoOf(opts.Logger, envCaller())
	for _, s := range opts.Servers {
		p := &peer{server: s, h: h}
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

// current is the peer's connection, made when there is none.
func (p *peer) current(ctx context.Context) (sdkConn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil {
		conn, err := dial(ctx, p.server.URL, p.server.Token, p.h.who, p.h.b)
		if err != nil {
			return nil, err
		}
		p.conn = conn
	}
	return p.conn, nil
}

// renew ends the connection old when it is still the peer's: the SDK ended it, and a fresh one
// carries the next request.
func (p *peer) renew(old sdkConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn != old {
		return
	}
	p.conn = nil
	_ = old.Close()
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
// goes on with the servers that answered. None answered is an error.
func (h *hub) start(ctx context.Context) error {
	var live atomic.Int32
	var wg sync.WaitGroup
	for _, p := range h.peers {
		wg.Go(func() {
			switch v, _, _ := pingOnce(ctx, p.conn); v {
			case answered:
				live.Add(1)
			case tokenRefused:
				h.logger.Warn("a server of the hub refused its token: its calls answer an error naming it until the variable names an active token",
					"server", p.server.Name, "token_env", p.server.TokenEnv)
			default:
				h.logger.Warn("a server of the hub did not answer a ping: its calls answer an error naming it until it does",
					"server", p.server.Name)
			}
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
		conn, err := p.current(ctx)
		if err != nil {
			stop(fmt.Errorf("%s: server %q cannot be addressed: %w", ServersFileEnv, p.server.Name, cause(err)))
			return
		}
		msg, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			p.renew(conn) // ended while the hub stands: a fresh one carries what comes next
			continue
		}
		if resp, ok := msg.(*jsonrpc.Response); ok && !h.b.answerArrived(resp.ID) {
			continue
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
	default:
		h.write(&jsonrpc.Response{ID: req.ID, Error: &jsonrpc.Error{
			Code: jsonrpc.CodeMethodNotFound, Message: "the method is not built in the hub: a server is reached by tools/call, and tools/list is the union of their catalogs",
		}}, outbound)
	}
	return nil
}

// close ends every connection.
func (h *hub) close() {
	for _, p := range h.peers {
		if conn := p.take(); conn != nil {
			_ = conn.Close()
		}
	}
}

// call carries a call to the server it names. With several servers a call that names none — or a
// name the file does not have — is refused before anything is sent: an isError answer naming what
// was asked and the file's names. `server` is taken out of the arguments before the call is posted.
func (h *hub) call(ctx, callCtx context.Context, f *flight, req *jsonrpc.Request, outbound chan<- []byte) error {
	p, posted, refusal := h.route(req)
	if refusal != nil {
		h.answer(req.ID, refusal, outbound)
		return nil
	}
	conn, err := p.current(ctx)
	if err != nil {
		h.answer(req.ID, unreached(p.server), outbound)
		return nil //nolint:nilerr // the call's answer names the server; the hub stands
	}
	err = conn.Write(callCtx, posted)
	// The context of a cancelled call is not the hub's to blame: closing the posting is what the
	// cancellation asked. A call whose posting failed is out of flight.
	cancelled := callCtx.Err() != nil
	if err != nil && f.key != "" {
		h.b.forget(f.key)
	}
	switch {
	case err == nil, cancelled:
		return nil //nolint:nilerr // the client cancelled this call: a posting closed by that is not a failure
	}
	// The connection that failed a posting is ended — the SDK ends it on some answers — and the
	// next call is tried again on one of its own.
	p.renew(conn)
	return h.notCarried(ctx, p, req, f, outbound)
}

// route says which server a call goes to and the request as it is posted; or, in its place, the
// hub's refusal. With one server `server` is never needed, and accepted when it names it.
func (h *hub) route(req *jsonrpc.Request) (p *peer, posted *jsonrpc.Request, refusal json.RawMessage) {
	var params struct {
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	_ = json.Unmarshal(req.Params, &params)
	raw, named := params.Arguments[serverArg]
	var name string
	if named && json.Unmarshal(raw, &name) != nil {
		return nil, nil, toolError("the call's `server` must be a string: the name of a server")
	}
	p, found := h.byName[name]
	switch {
	case named && !found:
		return nil, nil, toolError(fmt.Sprintf("the call names the server %q, which %s does not have: %s", name, ServersFileEnv, strings.Join(h.names(), ", ")))
	case !named && len(h.peers) > 1:
		return nil, nil, toolError(fmt.Sprintf("the call names no server: name one of %s as `server`", strings.Join(h.names(), ", ")))
	case !named:
		p = h.peers[0]
		return p, req, nil
	}
	// `server` is taken out of the arguments: no server sees it. The rest of the message stands as
	// it came.
	delete(params.Arguments, serverArg)
	arguments, err := json.Marshal(params.Arguments)
	if err != nil {
		return p, req, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(req.Params, &fields) != nil {
		return p, req, nil
	}
	fields["arguments"] = arguments
	if raw, err := json.Marshal(fields); err == nil {
		return p, &jsonrpc.Request{ID: req.ID, Method: req.Method, Params: raw}, nil
	}
	return p, req, nil
}

// notCarried answers a call whose posting failed. The server's own refusal — a JSON-RPC message
// under a status that is not 2xx — is written as it came. A server not reached answers its call with
// the hub's error naming it, and the next call tries again; a token the server refused is said on
// stderr once, the variable named.
func (h *hub) notCarried(ctx context.Context, p *peer, req *jsonrpc.Request, f *flight, outbound chan<- []byte) error {
	if f.rep.body != nil && f.rep.body.Len() > 0 {
		if _, derr := jsonrpc.DecodeMessage(f.rep.body.Bytes()); derr == nil {
			outbound <- append(f.rep.body.Bytes(), '\n')
			return nil
		}
	}
	if ctx.Err() != nil {
		return nil //nolint:nilerr // stdin ended, or a signal: the message is dropped with what is in flight
	}
	if refused(f.rep.status) && p.said.CompareAndSwap(false, true) {
		h.logger.Warn("a server of the hub refused the token of a call: its calls answer an error naming it until the variable names an active token",
			"server", p.server.Name, "token_env", p.server.TokenEnv)
	}
	h.answer(req.ID, unreached(p.server), outbound)
	return nil
}

// unreached is the hub's error for a call a server did not answer: it names the server and nothing
// of the transport.
func unreached(s HubServer) json.RawMessage {
	return toolError(fmt.Sprintf("the server %q did not answer: the call was not carried to it; the next call tries again", s.Name))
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
		"instructions": fmt.Sprintf("capsa hub is one door to %d capsa servers, in this order: %s. A call to a tool names its server in the argument `server`, and reaches that server alone. tools/list is the union of their catalogs: a tool is described by the first server that lists it. A server that does not answer a call answers an error naming itself; the next call tries again.",
			len(h.peers), strings.Join(h.names(), ", ")),
	})
	return result
}

// catalog is the hub's tools/list: every server is asked for its catalog at the request, in
// parallel, its pages followed until its list is whole. The union is by tool name — the first server
// of the file that lists a tool gives its description, its schemas and its annotations — and
// `server` is added to every tool's inputSchema, and to `required` with several servers. A server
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

// withServer is a tool of the union with `server` in its inputSchema and in `required`: the server
// of a call, by its name. The rest of the tool is as its server listed it.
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
	var properties map[string]json.RawMessage
	if len(schema["properties"]) > 0 {
		if json.Unmarshal(schema["properties"], &properties) != nil || properties == nil {
			properties = map[string]json.RawMessage{}
		}
	}
	properties[serverArg], _ = json.Marshal(map[string]string{
		"type":        "string",
		"description": "The server of this call, by its name: " + strings.Join(h.names(), ", "),
	})
	schema["properties"], _ = json.Marshal(properties)
	var required []string
	if json.Unmarshal(schema["required"], &required) != nil || required == nil {
		required = []string{}
	}
	if !slices.Contains(required, serverArg) {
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
