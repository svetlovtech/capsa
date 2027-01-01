// The bridge: `capsa mcp` on a machine that reaches a server alone (CAPSA_SERVER_URL). The stdio
// binding on its own streams, the Streamable HTTP binding to the server's /mcp, built on the SDK's
// client transport: it posts every message as the revision says and reads both forms of an answer.
// It carries who is working — the environment it was given, as the three headers of a remote client.

package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
)

// The two settings the bridge runs on, as its errors name them.
const (
	serverEnv = "CAPSA_SERVER_URL"
	tokenEnv  = "CAPSA_TOKEN"
)

const (
	// versionHeader is the revision's MCP-Protocol-Version.
	versionHeader = "Mcp-Protocol-Version"
	// pingID names the bridge's own request at the start: its answer is never written.
	pingID = "capsa-bridge-ping"
	// outQueue is how many answers may wait for stdout.
	outQueue = 64
	// methodCancelled is the client's cancellation of a request.
	methodCancelled = "notifications/cancelled"
)

// ErrTokenRefused: the server refused the token in CAPSA_TOKEN.
var ErrTokenRefused = errors.New(tokenEnv + " is not an active token: the server refused it")

// BridgeOptions names the server the bridge carries to, and as whom.
type BridgeOptions struct {
	// ServerURL is the base address CAPSA_SERVER_URL names: a scheme, a host and a port at most.
	ServerURL string
	// Token is the bearer, CAPSA_TOKEN.
	Token string
	// Logger receives the bridge's diagnostics; nil discards them. Nothing of the protocol
	// reaches it.
	Logger *slog.Logger
}

// Bridge carries the stdio binding on in and out to the /mcp of the server named: every message of
// the client is posted as the Streamable HTTP binding says, and every message of the server is
// written to out as the SDK decodes it — params, result and error.data as they came — and nothing
// else reaches out. Before the first byte of in is read, one ping asks the server whether it is
// there and the token is active. The end of in ends the bridge: what is in flight is dropped.
//
// The environment is read once, here, at the start: CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE
// go to the server as the three headers on every request, the ping's among them.
func Bridge(ctx context.Context, in io.Reader, out io.Writer, opts BridgeOptions) error {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	b := &bridge{logger: opts.Logger, inFlight: map[string]*pending{}}
	conn, err := dial(ctx, opts.ServerURL, opts.Token, whoOf(opts.Logger, envCaller()), b)
	if err != nil {
		return fmt.Errorf("%s names a server the bridge cannot address: %w", serverEnv, err)
	}
	b.conn = conn
	defer func() { _ = conn.Close() }()
	if err := b.probe(ctx); err != nil {
		return err
	}
	return b.run(ctx, in, out)
}

// dial is the SDK's connection to a server's /mcp, on the client transport: every message is posted
// as the revision says and both forms of an answer are read, as the token, carrying who is working
// on every request. What a request answered is kept through the loop the carrier is bound to.
func dial(ctx context.Context, serverURL, token string, who []header, b *bridge) (sdkConn, error) {
	base := http.DefaultTransport
	if t, ok := base.(*http.Transport); ok {
		base = t.Clone()
	}
	tr := &gomcp.StreamableClientTransport{
		Endpoint: serverURL + "/mcp",
		HTTPClient: &http.Client{Transport: &carrier{
			base: base, token: token, who: who, b: b,
		}},
		// The server keeps no session, so an interrupted stream cannot be resumed: a retry ends as
		// the first attempt did.
		MaxRetries: -1,
	}
	conn, err := tr.Connect(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller names the setting or the server
	}
	return conn, nil
}

// bridge is one run: the SDK's connection, the calls in flight and the version the client names.
type bridge struct {
	conn   sdkConn
	logger *slog.Logger

	mu sync.Mutex
	// inFlight is a call from its posting to its answer, by the key of its id.
	inFlight map[string]*pending
	// version is what the client's last request named in its _meta: a notification's body names none.
	version string
	// undecodable counts the lines of stdin that were dropped: not a message, or over the bound.
	undecodable int
	// hub is what the hub brings to the loop (hub.go); nil in the bridge, which has one connection
	// and posts every message to it as it came.
	hub hubLoop
}

// hubLoop is the hub's part of the bridge's loop: nil in the bridge.
type hubLoop interface {
	// read carries the servers' messages to outbound until the hub ends, a reader a connection; the
	// connections are the hub's to keep, and a message is dropped whose call the client cancelled.
	read(ctx context.Context, outbound chan []byte, stop func(error))
	// deliver does what is done of a client's message, after admit: the bridge's carry, or the hub's.
	deliver(ctx, callCtx context.Context, f *flight, msg jsonrpc.Message, outbound chan<- []byte) error
	// close ends every connection.
	close()
}

// sdkConn is the part of the SDK's connection the bridge uses.
type sdkConn interface {
	Read(ctx context.Context) (jsonrpc.Message, error)
	Write(ctx context.Context, msg jsonrpc.Message) error
	Close() error
}

// pending is a call in flight: the context its request runs under, and what the server answered.
type pending struct {
	cancel context.CancelFunc
	rep    *reply
	// dropped: the client cancelled the call; its answer is not written.
	dropped bool
}

// replyKey carries a reply through a request's context to the carrier.
type replyKey struct{}

// reply is what the server answered a request: filled by the carrier.
type reply struct {
	status int
	// neverLeft: the request made no connection — a dial failed — so nothing of it was sent. The
	// carrier marks it before the SDK answers the posting's failure: the reader of a hub's
	// connection, woken by another call, holds no error to classify and reads this.
	neverLeft bool
	// got: the headers arrived. stream: the answer is an SSE stream, which a cancellation closes.
	got, stream bool
	// body is the answer as it came when the status is not 2xx.
	body *bytes.Buffer
}

// carrier is the HTTP client's transport: the bearer on every request, who is working as the three
// headers, the protocol version a notification's body does not name, and — through the context of a
// call — what the server answered. The SDK's transport sets the rest of the metadata headers from
// the body of a message that names a version in its _meta.
type carrier struct {
	base  http.RoundTripper
	token string
	// who is who is working as headers: one for each variable the environment named with a value
	// a header can carry, and none for the others.
	who []header
	b   *bridge
}

// header is one HTTP header as the carrier sets it.
type header struct{ name, value string }

func (c *carrier) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+c.token)
	for _, h := range c.who {
		req.Header.Set(h.name, h.value)
	}
	if req.Header.Get(versionHeader) == "" {
		if v := c.b.versionOf(); v != "" {
			req.Header.Set(versionHeader, v)
		}
	}
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		// Known here first: no connection was made. Said on the call's reply, under the mutex it is
		// read by, before the SDK fails the connection and before Write answers.
		if rep, _ := req.Context().Value(replyKey{}).(*reply); rep != nil {
			c.b.mu.Lock()
			rep.neverLeft = neverLeft(err)
			c.b.mu.Unlock()
		}
		return nil, err //nolint:wrapcheck // a RoundTripper's error is the client's to word
	}
	rep, _ := req.Context().Value(replyKey{}).(*reply)
	if rep == nil {
		return resp, nil
	}
	c.b.mu.Lock()
	rep.status, rep.got = resp.StatusCode, true
	media, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	rep.stream = strings.EqualFold(strings.TrimSpace(media), "text/event-stream")
	c.b.mu.Unlock()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		rep.body = &bytes.Buffer{}
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.TeeReader(resp.Body, rep.body), resp.Body}
	}
	return resp, nil
}

func (b *bridge) versionOf() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.version
}

// envCaller is the environment the bridge was given: it is a process of the
// harness's, so CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE are whatever
// the harness's configuration or its shell holds. Not settings of the server:
// they name a caller, and capsa serve never reads them. The bridge is their
// one reader.
func envCaller() service.Caller {
	return service.Caller{
		Session: os.Getenv("CAPSA_SESSION"),
		Harness: os.Getenv("CAPSA_HARNESS"),
		Machine: os.Getenv("CAPSA_MACHINE"),
	}
}

// whoHeaders is a variable of the environment beside the header the bridge
// carries it as; whoOf reads them in this order.
var whoHeaders = [...]struct{ variable, header string }{
	{"CAPSA_SESSION", HeaderSession},
	{"CAPSA_HARNESS", HeaderHarness},
	{"CAPSA_MACHINE", HeaderMachine},
}

// whoOf is who is working as headers. The values are the client's own word
// about itself: shown beside a lease and trusted for no right, as the door
// treats the same three headers of any remote client. A variable that is
// absent or blank sends no header. A value a header cannot carry — a control
// character — is not sent, and the bridge says so once: the variable's name,
// never its value.
func whoOf(logger *slog.Logger, env service.Caller) []header {
	values := [...]string{env.Session, env.Harness, env.Machine}
	var sent []header
	for i, h := range whoHeaders {
		value := strings.TrimSpace(values[i])
		switch {
		case value == "":
		case carries(value):
			sent = append(sent, header{h.header, value})
		default:
			logger.Warn("a variable of who is working names a value a header cannot carry; it is not sent", "variable", h.variable)
		}
	}
	return sent
}

// carries says whether a header's value holds s: no byte under the space, and
// no DEL.
func carries(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

// probe asks the server once, before stdin is read: a ping through the same transport.
func (b *bridge) probe(ctx context.Context) error {
	v, status, err := pingOnce(ctx, b.conn)
	switch v {
	case answered:
		return nil
	case tokenRefused:
		return ErrTokenRefused
	case pingFailed:
		return err
	case errorAnswered:
		return fmt.Errorf("%s names a server that refused a ping", serverEnv)
	case noAnswer:
		return fmt.Errorf("%s names a server that did not answer a ping: %w", serverEnv, err)
	case notReached, statusRefused:
	}
	if status != 0 {
		return fmt.Errorf("%s names a server that answered %d to a ping", serverEnv, status)
	}
	return fmt.Errorf("%s names a server that is not reached: %w", serverEnv, err)
}

// verdict is what the answer to a ping says of a server.
type verdict int

const (
	// answered: the server is there and the token is active.
	answered verdict = iota
	// tokenRefused: the server did not accept the token.
	tokenRefused
	// notReached: the request did not reach the server.
	notReached
	// statusRefused: the server answered a status that is not 2xx and not the token's refusal.
	statusRefused
	// errorAnswered: a JSON-RPC error answered the ping.
	errorAnswered
	// noAnswer: the stream ended before the answer.
	noAnswer
	// pingFailed: the ping itself could not be made.
	pingFailed
)

// pingOnce asks a connection once, as the bridge's probe and the hub's start do: the verdict, the
// status the server answered (0 when none came) and the failure itself — unwrapped, for the caller
// to word. The ping's answer is never written on.
func pingOnce(ctx context.Context, conn sdkConn) (verdict, int, error) {
	rep := &reply{}
	id, err := jsonrpc.MakeID(pingID)
	if err != nil {
		return pingFailed, 0, fmt.Errorf("the ping of the start: %w", err)
	}
	ping := &jsonrpc.Request{Method: "ping", ID: id}
	if err := conn.Write(context.WithValue(ctx, replyKey{}, rep), ping); err != nil {
		switch {
		case refused(rep.status):
			return tokenRefused, rep.status, cause(err)
		case rep.status != 0:
			return statusRefused, rep.status, cause(err)
		}
		return notReached, rep.status, cause(err)
	}
	for {
		msg, err := conn.Read(ctx)
		if err != nil {
			return noAnswer, rep.status, cause(err)
		}
		resp, ok := msg.(*jsonrpc.Response)
		if !ok || idKey(resp.ID) != idKey(id) {
			continue
		}
		if resp.Error != nil {
			return errorAnswered, rep.status, errPingRefused
		}
		return answered, rep.status, nil
	}
}

// errPingRefused stands for a ping the server answered with an error: the callers word it.
var errPingRefused = errors.New("a ping was answered with an error")

// refused: the status of a token the server did not accept.
func refused(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

// run is the bridge itself, until in ends or a message fails to be carried.
func (b *bridge) run(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	outbound := make(chan []byte, outQueue)
	var once sync.Once
	var failure error
	// stop ends the bridge; the first call says why.
	stop := func(err error) {
		once.Do(func() {
			failure = err
			cancel()
		})
	}
	var carries, readers sync.WaitGroup
	// carried spawns a message's posting; none is spawned once the bridge stops.
	carried := func(fn func()) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		carries.Go(fn)
	}
	// stdout's one writer. A failed write ends the bridge, and the writer keeps draining.
	var wrote sync.WaitGroup
	wrote.Go(func() {
		for data := range outbound {
			if _, err := out.Write(data); err != nil {
				stop(fmt.Errorf("stdout: %w", err))
				for range outbound {
				}
				return
			}
		}
	})
	// The server's messages: the bridge's one connection, or the hub's readers.
	if b.hub == nil {
		readers.Go(func() { b.readServer(ctx, b.conn, outbound, stop) })
	} else {
		readers.Go(func() { b.hub.read(ctx, outbound, stop) })
	}
	deliver := b.carry
	if b.hub != nil {
		deliver = b.hub.deliver
	}
	// The client's messages. The reader is not waited for: a stdin that stays open and silent
	// cannot be interrupted, and in is closed when the bridge ends.
	r := bufio.NewReader(in)
	go func() {
		for {
			line, err := readLine(r)
			if line == nil && err == nil {
				// The line was over the bound: dropped up to its newline.
				b.droppedLine()
			}
			if len(bytes.TrimSpace(line)) > 0 {
				if msg, derr := jsonrpc.DecodeMessage(line); derr != nil {
					b.droppedLine()
				} else {
					// Admitted in the order the lines came: a cancellation finds the call it names.
					callCtx, f := b.admit(ctx, msg)
					carried(func() {
						if cerr := deliver(ctx, callCtx, f, msg, outbound); cerr != nil {
							stop(cerr)
						}
					})
				}
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					stop(err) // readLine worded it
				} else {
					stop(nil)
				}
				return
			}
		}
	}()
	<-ctx.Done()
	if b.hub == nil {
		_ = b.conn.Close()
	} else {
		b.hub.close()
	}
	carries.Wait()
	readers.Wait()
	close(outbound)
	wrote.Wait()
	if closer, ok := in.(io.Closer); ok {
		_ = closer.Close()
	}
	return failure
}

// droppedLine counts a line of stdin the bridge does not carry — not a message, or over the bound
// — and says so once.
func (b *bridge) droppedLine() {
	b.undecodable++
	if b.undecodable == 1 {
		b.logger.Warn("a line of stdin is not a JSON-RPC message, or is over the bound; it is dropped")
	}
}

// readLine reads one line of stdin under MaxRequestBytes. ReadBytes would collect a line of any
// length whole, and a line over the bound the server refuses anyway: past the bound the rest of the
// line is dropped up to its newline, and an empty line comes back — the caller drops it as it drops
// a line that is not a message. A line that ends at the end of stdin comes back with io.EOF, and
// the caller decodes it first, as ReadBytes did. A failed read comes back worded for the caller's
// stop, as the loop worded it before.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		switch {
		case err == nil:
			if line == nil {
				return chunk, nil
			}
			line = append(line, chunk...)
			if len(line) > MaxRequestBytes {
				return nil, nil
			}
			return line, nil
		case errors.Is(err, io.EOF):
			if line == nil {
				return chunk, io.EOF
			}
			line = append(line, chunk...)
			if len(line) > MaxRequestBytes {
				return nil, io.EOF
			}
			return line, io.EOF
		case errors.Is(err, bufio.ErrBufferFull):
			line = append(line, chunk...)
			if len(line) > MaxRequestBytes {
				derr := dropLine(r)
				if errors.Is(derr, io.EOF) {
					return nil, io.EOF
				}
				if derr != nil {
					return nil, stdinFailed(derr)
				}
				return nil, nil
			}
		default:
			return nil, stdinFailed(err)
		}
	}
}

// dropLine reads to the line's newline, dropping what it finds: the reader stands at the next line.
// io.EOF comes back when the line never ends — the end of stdin — and a failed read comes back
// worded for the caller's stop.
func dropLine(r *bufio.Reader) error {
	for {
		_, err := r.ReadSlice('\n')
		switch {
		case err == nil:
			return nil
		case errors.Is(err, io.EOF):
			return io.EOF
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return stdinFailed(err)
		}
	}
}

// stdinFailed words a failed read of stdin, as the loop worded it before the bound: the reader's
// errors are its own until here.
func stdinFailed(err error) error {
	return fmt.Errorf("stdin: %w", err)
}

// readServer reads a connection's messages to outbound until the bridge ends or the stream fails:
// every message as it came, but the answer to a call the client cancelled.
func (b *bridge) readServer(ctx context.Context, conn sdkConn, outbound chan []byte, stop func(error)) {
	for {
		msg, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				stop(fmt.Errorf("the server's stream ended: %w", cause(err)))
			}
			return
		}
		if resp, ok := msg.(*jsonrpc.Response); ok && !b.answerArrived(resp.ID) {
			continue
		}
		data, err := jsonrpc.EncodeMessage(msg)
		if err != nil {
			stop(fmt.Errorf("a message of the server could not be written: %w", cause(err)))
			return
		}
		outbound <- append(data, '\n')
	}
}

// flight is what the carrying of a message needs: what the server answered it and, for a call, the
// key it is in flight under. The context a call is posted under is admit's other answer.
type flight struct {
	rep *reply
	key string // a call's; "" for the rest
}

// admit is the stdin reader's look at a message, in the order the lines came: the version a request
// names, the cancellation of a call in flight, and a call's own context. A call is in flight from
// here to its answer. The context is the bridge's for everything that is not a call.
func (b *bridge) admit(ctx context.Context, msg jsonrpc.Message) (context.Context, *flight) {
	f := &flight{rep: &reply{}}
	req, isRequest := msg.(*jsonrpc.Request)
	if !isRequest {
		return ctx, f
	}
	b.rememberVersion(req.Params)
	if !req.IsCall() {
		if req.Method == methodCancelled {
			b.cancelCall(req.Params)
		}
		return ctx, f
	}
	callCtx, cancel := context.WithCancel(context.WithValue(ctx, replyKey{}, f.rep))
	f.key = idKey(req.ID)
	b.mu.Lock()
	b.inFlight[f.key] = &pending{cancel: cancel, rep: f.rep}
	b.mu.Unlock()
	return callCtx, f
}

// carry posts one message of the client as it came, beside the others; a call is posted under the
// context admit made for it.
func (b *bridge) carry(ctx, callCtx context.Context, f *flight, msg jsonrpc.Message, outbound chan<- []byte) error {
	err := b.conn.Write(callCtx, msg)
	// The context of a cancelled call is not the bridge's to blame: closing the posting is
	// what the cancellation asked.
	cancelled := callCtx.Err() != nil
	// A call that was posted stays in flight to its answer, and its context with it: the SDK
	// reads the answer's body under that context — a whole one, or a stream to its end — and one
	// ended early takes the answer with it. A call whose posting failed is out of flight.
	if err != nil && f.key != "" {
		b.forget(f.key)
	}
	switch {
	case err == nil:
		return nil
	case cancelled:
		return nil //nolint:nilerr // the client cancelled this call: a posting closed by that is not a failure
	default:
		return b.notCarried(ctx, err, *f.rep, outbound)
	}
}

// rememberVersion keeps what a request's _meta names as the protocol version.
func (b *bridge) rememberVersion(params json.RawMessage) {
	var p struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	raw, ok := p.Meta[gomcp.MetaKeyProtocolVersion]
	if !ok {
		return
	}
	var v string
	if json.Unmarshal(raw, &v) != nil || v == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.version = v
}

// cancelCall: the client cancelled a call in flight. A stream is closed by the cancellation, and a
// posting still in flight; an answer that is being read whole is read, and dropped.
func (b *bridge) cancelCall(params json.RawMessage) {
	var p struct {
		RequestID any `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	id, err := jsonrpc.MakeID(p.RequestID)
	if err != nil || !id.IsValid() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if call, ok := b.inFlight[idKey(id)]; ok {
		call.dropped = true
		if !call.rep.got || call.rep.stream {
			call.cancel()
		}
	}
}

// forget: a call whose posting failed is out of flight.
func (b *bridge) forget(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if call, ok := b.inFlight[key]; ok {
		delete(b.inFlight, key)
		call.cancel()
	}
}

// answerArrived: false for the answer to a call the client cancelled. A call's context ends here.
func (b *bridge) answerArrived(id jsonrpc.ID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	call, ok := b.inFlight[idKey(id)]
	if !ok {
		return true
	}
	delete(b.inFlight, idKey(id))
	call.cancel()
	return !call.dropped
}

// notCarried words the failure of a message that was not carried. The server's own refusal of a
// message — a JSON-RPC error under a status that is not 2xx — is written as it came.
func (b *bridge) notCarried(ctx context.Context, err error, rep reply, outbound chan<- []byte) error {
	switch {
	case refused(rep.status):
		return ErrTokenRefused
	case rep.body != nil && rep.body.Len() > 0:
		if _, derr := jsonrpc.DecodeMessage(rep.body.Bytes()); derr == nil {
			outbound <- append(rep.body.Bytes(), '\n')
			return nil
		}
	}
	if ctx.Err() != nil {
		return nil //nolint:nilerr // stdin ended, or a signal: the message is dropped with what is in flight
	}
	if rep.status != 0 {
		return fmt.Errorf("the server answered %d to a message: the bridge ends", rep.status)
	}
	return fmt.Errorf("a message did not reach the server: %w", cause(err))
}

// idKey is an id as the bridge keys it: a number and a string never meet.
func idKey(id jsonrpc.ID) string {
	if s, ok := id.Raw().(string); ok {
		return "s" + s
	}
	return fmt.Sprintf("n%v", id.Raw())
}

// cause is an error without the SDK's wording around it: the failure itself.
func cause(err error) error {
	if uerr, ok := errors.AsType[*url.Error](err); ok {
		err = uerr.Err
	}
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}
