package hub

// The bridge against a stand that answers as the Streamable HTTP binding says. No server is needed:
// the stand is an httptest.Server and the pipes are the test's own.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testBearer is the token of the tests, made of pieces: a fixture must not read as a credential.
const testBearer = "bridge" + "-bearer-of-the-test"

const (
	// modernCall is a request of the revision in force: the version is in its _meta.
	modernCall   = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"a query"},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
	initialised  = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	legacyOpen   = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"legacy","version":"1"}}}`
	legacyAnswer = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"stand","version":"0"}}}`
	// answerResult is a tool's answer as a server gives it: the content, the structured content, isError.
	answerResult = `{"content":[{"type":"text","text":"a hit"}],"structuredContent":{"score":0.5,"hits":[1,2]},"isError":false,"_meta":{"kept":"as it came"}}`
)

// asked is one POST the stand had: the headers the binding names, and the body.
type asked struct {
	bearer, version, accept string
	// hmethod and hname are the Mcp-Method and Mcp-Name headers.
	hmethod, hname string
	// session, harness and machine are the headers of who is working, each as it came: no values
	// when no header was sent.
	session, harness, machine []string
	id                        string
	method, name              string
}

// foreign answers a request that is not the tests' — one under another bearer: another binary's
// client, still asking a port the host gave to a server of this test after a listener elsewhere
// released it — with 401, and says it did: what a server of the tests keeps is what the bridge and
// the hub sent.
func foreign(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") == "Bearer "+testBearer {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = fmt.Fprint(w, `{"detail":"not admitted"}`)
	return true
}

// stand answers as the binding says — a call in JSON with its id echoed, a notification with 202 —
// and keeps what the bridge asked.
type stand struct {
	*httptest.Server
	mu  sync.Mutex
	had []asked
	// answer, when set, answers a call in the stand's place.
	answer func(w http.ResponseWriter, r *http.Request, a asked)
	// refuse, when not zero, is the status of every POST, over a body that is not a message.
	refuse int
}

func newStand(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, a asked), refuse int) *stand {
	t.Helper()
	s := &stand{answer: answer, refuse: refuse}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *stand) serve(w http.ResponseWriter, r *http.Request) {
	if foreign(w, r) {
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		http.Error(w, "not a message", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.had = append(s.had, asked{
		bearer: r.Header.Get("Authorization"), version: r.Header.Get(versionHeader), accept: r.Header.Get("Accept"),
		hmethod: r.Header.Get("Mcp-Method"), hname: r.Header.Get("Mcp-Name"),
		session: r.Header.Values(HeaderSession), harness: r.Header.Values(HeaderHarness), machine: r.Header.Values(HeaderMachine),
		id: string(msg.ID), method: msg.Method, name: msg.Params.Name,
	})
	s.mu.Unlock()
	switch {
	case s.refuse != 0:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.refuse)
		_, _ = fmt.Fprint(w, `{"detail":"not admitted"}`)
	case msg.ID == nil:
		w.WriteHeader(http.StatusAccepted)
	case msg.Method == "ping":
		s.json(w, s.echo(string(msg.ID), `{}`)) // the bridge's own: answered, never with a stream
	case s.answer != nil:
		s.answer(w, r, asked{id: string(msg.ID), method: msg.Method})
	default:
		s.json(w, s.echo(string(msg.ID), answerResult))
	}
}

// echo is the stand's JSON answer to a call: its id, and a result.
func (s *stand) echo(id, result string) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"result":` + result + `}`
}

func (s *stand) json(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprint(w, body)
}

// sse answers with a stream: the events, each a message, then the end.
func (s *stand) sse(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range events {
		_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", event)
		s.flush(w)
	}
}

func (s *stand) flush(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

// askedOf is what the stand had, in order.
func (s *stand) askedOf() []asked {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]asked(nil), s.had...)
}

// await waits until the stand had n POSTs, and says what they were.
func (s *stand) await(t *testing.T, n int) []asked {
	t.Helper()
	require.Eventually(t, func() bool { return len(s.askedOf()) >= n }, 10*time.Second, 5*time.Millisecond,
		"the stand was asked %d times", n)
	return s.askedOf()
}

// sink is the bridge's stdout in a test: what was written, line by line.
type sink struct {
	mu    sync.Mutex
	lines []string
}

func (s *sink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lines = append(s.lines, strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

func (s *sink) of() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

// await waits until n lines were written, and says what they were.
func (s *sink) await(t *testing.T, n int) []string {
	t.Helper()
	require.Eventually(t, func() bool { return len(s.of()) >= n }, 10*time.Second, 5*time.Millisecond,
		"%d lines on stdout", n)
	return s.of()
}

// session is a bridge over a pipe against the stand.
type session struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *sink
	done chan error
	// endOnce: end is the test's and the cleanup's; the first call keeps the answer.
	endOnce sync.Once
	err     error
}

func start(t *testing.T, st *stand) *session {
	t.Helper()
	return startWith(t, st.URL, testBearer)
}

// startWith is the bridge over a pipe against a server's base address, as the token.
func startWith(t *testing.T, address, token string) *session {
	t.Helper()
	return startLogged(t, address, token, nil)
}

// startLogged is startWith under a logger of the test's: what the bridge says on stderr.
func startLogged(t *testing.T, address, token string, logger *slog.Logger) *session {
	t.Helper()
	pr, pw := io.Pipe()
	s := &session{t: t, in: pw, out: &sink{}, done: make(chan error, 1)}
	go func() {
		s.done <- Bridge(context.Background(), pr, s.out, BridgeOptions{ServerURL: address, Token: token, Logger: logger})
	}()
	// A test that fails before it ends the bridge leaves it holding a connection of the stand's, and
	// the stand's own Close would wait on it for good: the bridge ends first.
	t.Cleanup(func() { _ = s.end() })
	return s
}

// say writes the client's lines.
func (s *session) say(lines ...string) {
	s.t.Helper()
	for _, line := range lines {
		_, err := fmt.Fprintln(s.in, line)
		require.NoError(s.t, err)
	}
}

// end closes stdin and waits for the bridge.
func (s *session) end() error {
	s.t.Helper()
	s.endOnce.Do(func() {
		_ = s.in.Close()
		select {
		case s.err = <-s.done:
		case <-time.After(15 * time.Second):
			s.t.Fatal("the bridge did not end at the end of stdin")
		}
	})
	return s.err
}

// A JSON answer is carried as it came — the content, the structured content, isError — and the
// ping's own answer never reaches stdout.
func TestBridgeCarriesJSONAnswer(t *testing.T) {
	st := newStand(t, nil, 0)
	s := start(t, st)
	s.say(modernCall)
	got := s.out.await(t, 1)
	require.Len(t, got, 1)
	assert.JSONEq(t, st.echo("1", answerResult), got[0])
	require.NoError(t, s.end())
	asked := st.await(t, 2)
	assert.Equal(t, "ping", asked[0].method, "the ping is the bridge's own, and the first")
}

// An SSE answer — a notification, then the response — is carried whole, in order.
func TestBridgeCarriesSSEAnswer(t *testing.T) {
	var st *stand
	st = newStand(t, func(w http.ResponseWriter, _ *http.Request, _ asked) {
		st.sse(w,
			`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"total":2}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"content":[]}}`)
	}, 0)
	s := start(t, st)
	s.say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search"}}`)
	got := s.out.await(t, 2)
	require.Len(t, got, 2)
	assert.JSONEq(t, `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"total":2}}`, got[0])
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"result":{"content":[]}}`, got[1])
	require.NoError(t, s.end())
}

// The metadata headers are on a POST and equal to the body's; the bearer is on every request; a
// notification is answered 202 and nothing is written for it.
func TestBridgeHeadersAndNotification(t *testing.T) {
	st := newStand(t, nil, 0)
	s := start(t, st)
	s.say(modernCall)
	s.out.await(t, 1)
	st.await(t, 2)
	s.say(initialised)
	asked := st.await(t, 3)
	require.Len(t, asked, 3)
	for _, a := range asked {
		assert.Equal(t, "Bearer "+testBearer, a.bearer)
		assert.Equal(t, "application/json, text/event-stream", a.accept)
	}
	ping, call, note := asked[0], asked[1], asked[2]
	assert.Equal(t, "ping", ping.method)
	assert.Empty(t, ping.version, "the ping names no version")
	assert.Equal(t, "tools/call", call.method)
	assert.Equal(t, "2026-07-28", call.version, "equal to the _meta of the body")
	assert.Equal(t, call.method, call.hmethod)
	assert.Equal(t, "memory_search", call.name)
	assert.Equal(t, call.name, call.hname)
	assert.Equal(t, "notifications/initialized", note.method)
	assert.Equal(t, "2026-07-28", note.version, "a notification's body names none: the version of the stream")
	assert.Empty(t, note.hname)
	require.Len(t, s.out.of(), 1, "a notification is not answered: the call's answer alone is on stdout")
	require.NoError(t, s.end())
}

// The bridge carries who is working: CAPSA_SESSION, CAPSA_HARNESS and CAPSA_MACHINE of its
// environment are the three headers on every request, the ping's among them. A variable that is
// absent or blank sends no header — os.Getenv answers an empty string for both. A value a header
// cannot carry is not sent, and stderr says so once: the variable's name, never its value.
func TestBridgeCarriesWhoIsWorking(t *testing.T) {
	of := func(v string) []string {
		if v == "" {
			return nil
		}
		return []string{v}
	}
	for _, tt := range []struct {
		name                                  string
		session, harness, machine             string
		wantSession, wantHarness, wantMachine string
		// said names a variable stderr speaks of, a line each.
		said []string
	}{
		{name: "the three named", session: "ses_1", harness: "harness-1", machine: "box-1",
			wantSession: "ses_1", wantHarness: "harness-1", wantMachine: "box-1"},
		{name: "none named"},
		{name: "one named, the others blank", session: "ses_1", harness: "  ", machine: "\t", wantSession: "ses_1"},
		{name: "the spaces around a value are not the word", session: " ses_1 ", harness: "harness-1", machine: "box-1",
			wantSession: "ses_1", wantHarness: "harness-1", wantMachine: "box-1"},
		{name: "a line feed in a value", session: "ses_1\nmore", harness: "harness-1", machine: "box-1",
			wantHarness: "harness-1", wantMachine: "box-1", said: []string{"CAPSA_SESSION"}},
		{name: "DEL in a value", session: "ses_1", harness: "harness-1\x7f", machine: "box-1",
			wantSession: "ses_1", wantMachine: "box-1", said: []string{"CAPSA_HARNESS"}},
		{name: "two that cannot be carried, said each once", session: "a\x01", harness: "b\x1b", machine: "box-1",
			wantMachine: "box-1", said: []string{"CAPSA_SESSION", "CAPSA_HARNESS"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CAPSA_SESSION", tt.session)
			t.Setenv("CAPSA_HARNESS", tt.harness)
			t.Setenv("CAPSA_MACHINE", tt.machine)
			st := newStand(t, nil, 0)
			var stderr bytes.Buffer
			s := startLogged(t, st.URL, testBearer, slog.New(slog.NewTextHandler(&stderr, nil)))
			s.say(modernCall)
			s.out.await(t, 1)
			asked := st.await(t, 2)
			require.Len(t, asked, 2, "the ping and the call")
			for _, a := range asked {
				assert.Equal(t, of(tt.wantSession), a.session)
				assert.Equal(t, of(tt.wantHarness), a.harness)
				assert.Equal(t, of(tt.wantMachine), a.machine)
			}
			require.NoError(t, s.end())
			if len(tt.said) == 0 {
				assert.Empty(t, stderr.String(), "nothing is said of a value that is sent, nor of none")
				return
			}
			lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
			require.Len(t, lines, len(tt.said), stderr.String())
			for i, variable := range tt.said {
				assert.Contains(t, lines[i], variable)
			}
			assert.NotContains(t, stderr.String(), "more")
		})
	}
}

// A legacy client — one that opens with initialize — is carried and answered byte for byte.
func TestBridgeLegacyInitializeVerbatim(t *testing.T) {
	var st *stand
	st = newStand(t, func(w http.ResponseWriter, _ *http.Request, _ asked) { st.json(w, legacyAnswer) }, 0)
	s := start(t, st)
	s.say(legacyOpen)
	got := s.out.await(t, 1)
	require.Len(t, got, 1)
	assert.Equal(t, legacyAnswer, got[0], "as the server wrote it")
	require.NoError(t, s.end())
	asked := st.await(t, 2)
	assert.Empty(t, asked[1].version, "a legacy message names no version and carries no header")
}

// A cancellation closes the request it names: the stand sees its request end, no answer of that id
// is written, and the bridge stands.
func TestBridgeCancellationClosesRequest(t *testing.T) {
	ended := make(chan struct{})
	halt := make(chan struct{})
	var st *stand
	st = newStand(t, func(w http.ResponseWriter, r *http.Request, a asked) {
		if a.method != "tools/call" {
			st.json(w, st.echo(a.id, `{"tools":[]}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		st.flush(w)
		select {
		case <-r.Context().Done():
		case <-halt: // a test that failed before its cancellation: the stand must be able to close
			return
		}
		close(ended)
	}, 0)
	// Registered after the stand's own Close, so it runs before it.
	t.Cleanup(func() { close(halt) })
	s := start(t, st)
	s.say(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"memory_search"}}`)
	st.await(t, 2)
	s.say(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`)
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the request the client cancelled was not closed")
	}
	s.say(`{"jsonrpc":"2.0","id":8,"method":"tools/list"}`)
	got := s.out.await(t, 1)
	require.Len(t, got, 1, "the answer to the cancelled id is not written")
	assert.JSONEq(t, st.echo("8", `{"tools":[]}`), got[0])
	require.NoError(t, s.end())
}

// A cancellation of a call whose answer the bridge is already reading whole: that answer is dropped.
func TestBridgeCancellationDropsAnswer(t *testing.T) {
	release := make(chan struct{})
	var released sync.Once
	letGo := func() { released.Do(func() { close(release) }) }
	flushed := make(chan struct{})
	var st *stand
	st = newStand(t, func(w http.ResponseWriter, _ *http.Request, a asked) {
		if a.method != "tools/call" {
			st.json(w, st.echo(a.id, `{"tools":[]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		st.flush(w)
		close(flushed) // the cancellation is written only once the headers are out
		<-release
		_, _ = fmt.Fprint(w, st.echo(a.id, `{"content":[]}`))
	}, 0)
	// Registered after the stand's own Close, so it runs before it: a failure before the release
	// must not keep the stand's handler waiting for it.
	t.Cleanup(letGo)
	s := start(t, st)
	s.say(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"memory_search"}}`)
	st.await(t, 2)
	// The wait is the stand's flush, not a duration: the headers are out before the cancellation
	// is written. On a slow one the cancellation closes the posting instead, and the answer is not
	// written either way.
	select {
	case <-flushed:
	case <-time.After(10 * time.Second):
		t.Fatal("the stand's headers were not flushed")
	}
	s.say(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`)
	st.await(t, 3)
	letGo()
	s.say(`{"jsonrpc":"2.0","id":8,"method":"tools/list"}`)
	got := s.out.await(t, 1)
	require.Len(t, got, 1, "the answer to the cancelled id is not written")
	assert.JSONEq(t, st.echo("8", `{"tools":[]}`), got[0])
	require.NoError(t, s.end())
}

// Requests are carried as they come, not one behind another.
func TestBridgeRequestsAreConcurrent(t *testing.T) {
	second := make(chan struct{})
	var st *stand
	st = newStand(t, func(w http.ResponseWriter, _ *http.Request, a asked) {
		if a.id == "1" {
			<-second // the first waits until the second has arrived
		}
		if a.id == "2" {
			close(second)
		}
		st.json(w, st.echo(a.id, `{}`))
	}, 0)
	s := start(t, st)
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	got := s.out.await(t, 2)
	require.Len(t, got, 2)
	assert.ElementsMatch(t, []string{st.echo("1", `{}`), st.echo("2", `{}`)}, got)
	require.NoError(t, s.end())
}

// unread fails the test when it is read: the probe comes before the first byte of stdin.
type unread struct{ t *testing.T }

func (u *unread) Read([]byte) (int, error) {
	u.t.Error("stdin was read before the server answered the ping")
	return 0, io.EOF
}

// Before stdin is read, the bridge asks the server once: one that is not reached names the setting —
// never the token — and one that refuses the token names CAPSA_TOKEN.
func TestBridgeProbe(t *testing.T) {
	t.Run("not reached", func(t *testing.T) {
		err := Bridge(context.Background(), &unread{t}, io.Discard, BridgeOptions{ServerURL: "http://" + newDead(t).address, Token: testBearer})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "CAPSA_SERVER_URL", "not reached")
		assert.NotContains(t, err.Error(), testBearer)
	})
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			st := newStand(t, nil, status)
			err := Bridge(context.Background(), &unread{t}, io.Discard, BridgeOptions{ServerURL: st.URL, Token: testBearer})
			require.ErrorIs(t, err, ErrTokenRefused)
			assert.NotContains(t, err.Error(), testBearer)
		})
	}
}

// A stand keeps what the bridge asked alone: a POST under another bearer — another binary's
// client, on a port the host gave to the stand after a listener elsewhere released it — is refused
// and is not kept, where the bridge's own is.
func TestAStandRefusesWhatIsNotTheBridges(t *testing.T) {
	st := newStand(t, nil, 0)
	client := &http.Client{Timeout: time.Minute}
	req, err := http.NewRequest(http.MethodPost, st.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"x","method":"ping"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer another-binary-key")
	resp, err := client.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	_ = resp.Body.Close()
	assert.Empty(t, st.askedOf(), "not kept")

	s := start(t, st)
	s.say(modernCall)
	s.out.await(t, 1)
	require.NoError(t, s.end())
	asked := st.await(t, 2)
	require.Len(t, asked, 2, "the bridge's ping and the call alone")
	assert.Equal(t, "ping", asked[0].method)
	assert.Equal(t, "tools/call", asked[1].method)
}

// The end of stdin ends the bridge; a line that is not a message is dropped, and never quoted.
func TestBridgeEndsAtStdinEnd(t *testing.T) {
	st := newStand(t, nil, 0)
	var logs bytes.Buffer
	out := &sink{}
	err := Bridge(context.Background(), strings.NewReader("this is not a message\n\n"), out, BridgeOptions{
		ServerURL: st.URL, Token: testBearer, Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	require.NoError(t, err)
	assert.Empty(t, out.of())
	assert.Contains(t, logs.String(), "is not a JSON-RPC message")
	assert.NotContains(t, logs.String(), "this is not a message")
}

// A line over MaxRequestBytes is dropped up to its newline — never buffered whole to be carried and
// refused by the server — and said on stderr in the bridge's own words. The bridge stays up: the
// next well-formed line is carried, and nothing was sent for the one that was dropped.
func TestALineOverTheBoundIsDroppedNotBuffered(t *testing.T) {
	st := newStand(t, nil, 0)
	var logs bytes.Buffer
	s := startLogged(t, st.URL, testBearer, slog.New(slog.NewTextHandler(&logs, nil)))
	// A call the server would refuse: a line of twice the bound, no newline before its end.
	over := `{"jsonrpc":"2.0","id":"over","method":"tools/call","params":{"name":"memory_search","arguments":{"query":"` +
		strings.Repeat("a", 2*MaxRequestBytes) + `"}}}`
	carried := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"a query"}}}`
	s.say(over, carried)
	// The answer is awaited while stdin is open: its end cancels what is in flight.
	got := s.out.await(t, 1)
	require.Len(t, got, 1)
	assert.Contains(t, got[0], `"id":2`, "the answer written is the well-formed line's")
	require.NoError(t, s.end())
	assert.Contains(t, logs.String(), "over the bound", "the line over the bound is refused here, in the hub's words")
	asked := st.await(t, 2)
	require.Len(t, asked, 2, "the ping and the carried call alone")
	assert.Equal(t, "ping", asked[0].method)
	assert.Equal(t, "2", asked[1].id, "nothing was sent for the line over the bound")
}
