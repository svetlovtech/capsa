package hub

// The hub against stands that answer as the Streamable HTTP binding says — a server of the file
// each. No server is needed: a spoke is an httptest.Server and the pipes are the test's own.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Two fictional catalogs: what each server says of the tool they both list is its own word.
const (
	workCatalog = `[{"name":"memory_search","description":"work's word","inputSchema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false},"outputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},
		{"name":"work_tool","description":"work alone","inputSchema":{"type":"object","properties":{}}}]`
	homeCatalog = `[{"name":"memory_search","description":"home's word","inputSchema":{"type":"object","properties":{"query":{"type":"string"}}},"annotations":{"readOnlyHint":false}},
		{"name":"home_tool","description":"home alone","inputSchema":{"type":"object","properties":{}}}]`
	// hubVersion is the binary's version in a test.
	hubVersion = "9.9.9-test"
)

// askedCall is one POST a spoke had: the method, the params as they came, and the headers.
type askedCall struct {
	method, bearer            string
	params                    json.RawMessage
	session, harness, machine []string
}

// spoke is one server of the hub in a test: it answers /mcp as the binding says and keeps what the
// hub asked.
type spoke struct {
	*httptest.Server
	mu      sync.Mutex
	had     []askedCall
	catalog string
	// refuse, when not zero, is the status of every POST over a body that is not a message.
	refuse atomic.Int32
	// answerCall, when set, answers a call to a tool in the spoke's place.
	answerCall func(w http.ResponseWriter, id string)
	// answerPing, when set, answers a ping in the spoke's place.
	answerPing func(w http.ResponseWriter, id string)
}

func newSpoke(t *testing.T, catalog string) *spoke {
	t.Helper()
	s := &spoke{catalog: catalog}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *spoke) serve(w http.ResponseWriter, r *http.Request) {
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
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		http.Error(w, "not a message", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.had = append(s.had, askedCall{
		method: msg.Method, params: msg.Params, bearer: r.Header.Get("Authorization"),
		session: r.Header.Values(HeaderSession), harness: r.Header.Values(HeaderHarness), machine: r.Header.Values(HeaderMachine),
	})
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case s.refuse.Load() != 0:
		w.WriteHeader(int(s.refuse.Load()))
		_, _ = fmt.Fprint(w, `{"detail":"not admitted"}`)
	case msg.ID == nil:
		w.WriteHeader(http.StatusAccepted)
	case msg.Method == "ping" && s.answerPing != nil:
		s.answerPing(w, string(msg.ID))
	case msg.Method == "ping":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, msg.ID)
	case msg.Method == "tools/list":
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":%s}}`, msg.ID, s.catalog)
	case s.answerCall != nil:
		s.answerCall(w, string(msg.ID))
	default:
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, msg.ID, answerResult)
	}
}

// server is the spoke as an entry of the hub's file.
func (s *spoke) server(name string) HubServer {
	return HubServer{Name: name, URL: s.URL, TokenEnv: "CAPSA_TOKEN_" + strings.ToUpper(name), Token: testBearer}
}

// callsOf is what the spoke had for a method, in order.
func (s *spoke) callsOf(method string) []askedCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var calls []askedCall
	for i := range s.had {
		if s.had[i].method == method {
			calls = append(calls, s.had[i])
		}
	}
	return calls
}

// awaitCalls waits until the spoke had n calls of a method.
func (s *spoke) awaitCalls(t *testing.T, method string, n int) []askedCall {
	t.Helper()
	require.Eventually(t, func() bool { return len(s.callsOf(method)) >= n }, 10*time.Second, 5*time.Millisecond,
		"the spoke was asked %d times for %s", n, method)
	return s.callsOf(method)
}

// startHub is the hub over a pipe against servers of a file.
func startHub(t *testing.T, logger *slog.Logger, servers ...HubServer) *session {
	t.Helper()
	pr, pw := io.Pipe()
	s := &session{t: t, in: pw, out: &sink{}, done: make(chan error, 1)}
	go func() {
		s.done <- Hub(context.Background(), pr, s.out, HubOptions{Servers: servers, Logger: logger, Version: hubVersion})
	}()
	t.Cleanup(func() { _ = s.end() })
	return s
}

// toolSaid is what an isError answer of the hub's own says.
func toolSaid(t *testing.T, line string) string {
	t.Helper()
	var resp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(line), &resp), line)
	assert.True(t, resp.Result.IsError, line)
	require.Len(t, resp.Result.Content, 1, line)
	return resp.Result.Content[0].Text
}

// A call names its server: it reaches that server alone, which sees no `server` among its
// arguments, and the answer is carried as it came — the JSON form and the SSE form. Who is working
// goes to every server.
func TestHubCarriesCallToItsServer(t *testing.T) {
	for _, tt := range []struct {
		name string
		sse  bool
	}{{name: "json"}, {name: "sse", sse: true}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CAPSA_SESSION", "ses_1")
			work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
			want := []string{`{"jsonrpc":"2.0","id":1,"result":` + answerResult + `}`}
			if tt.sse {
				work.answerCall = func(w http.ResponseWriter, id string) {
					w.Header().Set("Content-Type", "text/event-stream")
					for _, event := range []string{
						`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"total":2}}`,
						`{"jsonrpc":"2.0","id":` + id + `,"result":` + answerResult + `}`,
					} {
						_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", event)
						w.(http.Flusher).Flush()
					}
				}
				want = []string{
					`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1,"total":2}}`,
					`{"jsonrpc":"2.0","id":1,"result":` + answerResult + `}`,
				}
			}
			s := startHub(t, nil, work.server("work"), home.server("home"))
			s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"a query","server":"work"}}}`)
			got := s.out.await(t, len(want))
			require.Len(t, got, len(want))
			for i := range want {
				assert.JSONEq(t, want[i], got[i])
			}
			require.NoError(t, s.end())
			calls := work.awaitCalls(t, "tools/call", 1)
			require.Len(t, calls, 1)
			assert.JSONEq(t, `{"name":"memory_search","arguments":{"query":"a query"}}`, string(calls[0].params),
				"server is taken out; the rest of the message as it came")
			assert.Equal(t, "Bearer "+testBearer, calls[0].bearer)
			assert.Equal(t, []string{"ses_1"}, calls[0].session)
			assert.Empty(t, home.callsOf("tools/call"), "the other server is not asked")
			for _, c := range home.awaitCalls(t, "ping", 1) {
				assert.Equal(t, []string{"ses_1"}, c.session, "who is working reaches every server, the ping's among them")
			}
		})
	}
}

// With several servers a call that names none — to a tool but the search, which asks every server
// —, or a name the file does not have, is refused before anything is sent: an isError answer naming
// what was asked and the file's names.
func TestHubRefusesCallThatNamesNoServer(t *testing.T) {
	for _, tt := range []struct{ name, tool, arguments, said string }{
		{name: "no server", tool: "home_tool", arguments: `"arguments":{"query":"a query"}`, said: "the call names no server: name one of work, home as `server`"},
		{name: "no server, memory_whoami", tool: "memory_whoami", arguments: `"arguments":{}`, said: "the call names no server: name one of work, home as `server`"},
		{name: "a name the file does not have", tool: "memory_search", arguments: `"arguments":{"server":"lab"}`, said: `the call names the server "lab", which CAPSA_SERVERS_FILE does not have: work, home`},
		{name: "not a string", tool: "memory_search", arguments: `"arguments":{"server":3}`, said: "the call's `server` must be a string: the name of a server"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
			s := startHub(t, nil, work.server("work"), home.server("home"))
			s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tt.tool + `",` + tt.arguments + `}}`)
			got := s.out.await(t, 1)
			require.Len(t, got, 1)
			assert.Equal(t, tt.said, toolSaid(t, got[0]))
			require.NoError(t, s.end())
			assert.Empty(t, work.callsOf("tools/call"), "refused before anything is sent")
			assert.Empty(t, home.callsOf("tools/call"), "refused before anything is sent")
		})
	}
}

// With one server alone `server` is never needed, and is accepted when it names it; a name the file
// does not have is refused. The catalog is the server's own, as it came.
func TestHubWithOneServer(t *testing.T) {
	only := newSpoke(t, workCatalog)
	s := startHub(t, nil, only.server("work"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"one"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"lab"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{"cursor":"a page the hub never asks"}}`)
	byID := answersByID(t, s.out.await(t, 4), 4)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":`+answerResult+`}`, byID["1"])
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"result":`+answerResult+`}`, byID["2"])
	assert.Contains(t, toolSaid(t, byID["3"]), `names the server "lab"`)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":4,"result":{"tools":`+workCatalog+`}}`, byID["4"], "one page, the server's catalog as it came")
	require.NoError(t, s.end())
	calls := only.awaitCalls(t, "tools/call", 2)
	// The two are carried as they come, not one behind another: which of them the server had first
	// is not the test's to say.
	var bare []string
	for _, c := range calls {
		assert.NotContains(t, string(c.params), `"server"`, "server naming the one server is taken out too")
		if !strings.Contains(string(c.params), "query") {
			bare = append(bare, string(c.params))
		}
	}
	require.Len(t, bare, 1)
	assert.JSONEq(t, `{"name":"memory_search","arguments":{}}`, bare[0])
}

// catalogued is a tool of the catalog as a test reads it.
type catalogued struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema struct {
		Properties map[string]struct {
			Type        string `json:"type"`
			Description string `json:"description"`
		} `json:"properties"`
		Required []string `json:"required"`
	} `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema"`
	Annotations  json.RawMessage `json:"annotations"`
}

// catalogOf reads the tools of a tools/list answer.
func catalogOf(t *testing.T, line string) []catalogued {
	t.Helper()
	var resp struct {
		Result struct {
			Tools      []catalogued    `json:"tools"`
			NextCursor json.RawMessage `json:"nextCursor"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(line), &resp), line)
	assert.Empty(t, resp.Result.NextCursor, "one page: no cursor is answered")
	return resp.Result.Tools
}

// The catalog is the union by tool name: the first server's word and order, what only the others
// have after, `server` in every input schema and in `required` — of the search it is not, which
// asks every server unnamed. A server that does not answer
// contributes nothing and is named nowhere.
func TestHubCatalogIsTheUnion(t *testing.T) {
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
	got := s.out.await(t, 1)
	tools := catalogOf(t, got[0])
	require.Len(t, tools, 3)
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	assert.Equal(t, []string{"memory_search", "work_tool", "home_tool"}, names, "the first server's order, then what only the others have")
	assert.Equal(t, "work's word", tools[0].Description, "the first server's word")
	assert.JSONEq(t, `{"type":"object"}`, string(tools[0].OutputSchema))
	assert.JSONEq(t, `{"readOnlyHint":true}`, string(tools[0].Annotations))
	assert.Equal(t, []string{"query"}, tools[0].InputSchema.Required, "a search that names no server asks every server: server is not required")
	assert.Equal(t, `The server of this call, by its name: work, home — or "all", which asks every server at once and answers one list; a search that names none asks every server`,
		tools[0].InputSchema.Properties["server"].Description)
	assert.Equal(t, "string", tools[0].InputSchema.Properties["server"].Type)
	assert.Equal(t, []string{"server"}, tools[2].InputSchema.Required)
	require.NoError(t, s.end())
	work.awaitCalls(t, "tools/list", 1)
	home.awaitCalls(t, "tools/list", 1)
}

// A tool whose inputSchema has no properties — `{"type":"object"}` alone, a struct's empty input —
// or names null gets `server` all the same: the map is made before the decode, and nothing panics.
func TestHubCatalogASchemaWithoutProperties(t *testing.T) {
	work := newSpoke(t, `[{"name":"bare","description":"no properties","inputSchema":{"type":"object"}},
		{"name":"nulled","inputSchema":{"type":"object","properties":null,"required":null}}]`)
	home := newSpoke(t, homeCatalog)
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
	tools := catalogOf(t, s.out.await(t, 1)[0])
	require.Len(t, tools, 4, "the two of work, then what only home has")
	for _, tool := range tools[:2] {
		assert.Equal(t, []string{"server"}, tool.InputSchema.Required, tool.Name)
		assert.Equal(t, "string", tool.InputSchema.Properties["server"].Type, tool.Name)
		assert.Equal(t, "The server of this call, by its name: work, home", tool.InputSchema.Properties["server"].Description)
	}
	require.NoError(t, s.end())
}

func TestHubCatalogOfTheServersThatAnswer(t *testing.T) {
	work := newSpoke(t, workCatalog)
	s := startHub(t, nil, work.server("work"), newDead(t).server("away"))
	s.say(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
	got := s.out.await(t, 1)
	tools := catalogOf(t, got[0])
	require.Len(t, tools, 2, "the catalog of the server that answered alone")
	assert.Equal(t, "memory_search", tools[0].Name)
	assert.Equal(t, []string{"query"}, tools[0].InputSchema.Required, "two servers in the file: a search asks every server, and server is not required")
	require.NoError(t, s.end())
}

// answersByID reads answers written as they are made, beside the others: each by its id.
func answersByID(t *testing.T, lines []string, n int) map[string]string {
	t.Helper()
	require.Len(t, lines, n)
	byID := make(map[string]string, n)
	for _, line := range lines {
		var resp struct {
			ID any `json:"id"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &resp), line)
		byID[fmt.Sprint(resp.ID)] = line
	}
	return byID
}

// The hub's own methods: initialize answers capsa-hub with the instructions naming every server in
// order — the version the client names when the hub speaks it, else the SDK's latest; ping is the
// hub's; what is not built is MethodNotFound. No server sees any of it, nor a notification.
func TestHubOwnMethods(t *testing.T) {
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"client","version":"1"}}}`,
		initialised,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"events/stream","params":{}}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/list"}`)
	// The hub's answers are written as they are made, beside the others: each is read by its id.
	byID := answersByID(t, s.out.await(t, 5), 5)
	var init struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools struct {
					ListChanged bool `json:"listChanged"`
				} `json:"tools"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(byID["1"]), &init))
	assert.Equal(t, "2025-06-18", init.Result.ProtocolVersion)
	assert.False(t, init.Result.Capabilities.Tools.ListChanged)
	assert.Equal(t, "capsa-hub", init.Result.ServerInfo.Name)
	assert.Equal(t, hubVersion, init.Result.ServerInfo.Version)
	assert.Contains(t, init.Result.Instructions, "work, home", "every server in its order")
	assert.Contains(t, init.Result.Instructions, "`server`")
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"result":{}}`, byID["2"])
	assert.Contains(t, byID["3"], `"code":-32601`)
	assert.Contains(t, byID["4"], `"protocolVersion":"`+gomcp.SupportedProtocolVersions()[0]+`"`, "a version the hub does not speak: the SDK's latest")
	assert.Contains(t, byID["4"], `"name":"capsa-hub"`)
	require.NoError(t, s.end())
	for _, method := range []string{"initialize", "tools/list", "events/poll", "events/stream", "resources/list", "notifications/initialized"} {
		assert.Empty(t, work.callsOf(method), "work is not asked %s", method)
		assert.Empty(t, home.callsOf(method), "home is not asked %s", method)
	}
	assert.Len(t, work.callsOf("ping"), 1, "the ping of the start alone")
	assert.Len(t, home.callsOf("ping"), 1, "the ping of the start alone")
}

// Before stdin is read each server is asked once: one that is not there is one line on stderr naming
// it, and the hub goes on; a refused token names the variable, never its value; none answered is an
// error.
func TestHubStart(t *testing.T) {
	t.Run("one server away", func(t *testing.T) {
		work := newSpoke(t, workCatalog)
		var stderr bytes.Buffer
		s := startHub(t, slog.New(slog.NewTextHandler(&stderr, nil)), work.server("work"), newDead(t).server("away"))
		s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
		s.out.await(t, 1)
		require.NoError(t, s.end())
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		require.Len(t, lines, 1, stderr.String())
		assert.Contains(t, lines[0], "away")
		assert.NotContains(t, lines[0], "work")
		assert.NotContains(t, stderr.String(), testBearer)
	})
	t.Run("every server away", func(t *testing.T) {
		err := Hub(context.Background(), &unread{t}, io.Discard, HubOptions{
			Servers: []HubServer{newDead(t).server("one"), newDead(t).server("two")},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), ServersFileEnv)
		assert.Contains(t, err.Error(), "one, two")
		assert.NotContains(t, err.Error(), testBearer)
	})
	t.Run("a refused token", func(t *testing.T) {
		work := newSpoke(t, workCatalog)
		grumpy := newSpoke(t, homeCatalog)
		grumpy.refuse.Store(http.StatusUnauthorized)
		var stderr bytes.Buffer
		s := startHub(t, slog.New(slog.NewTextHandler(&stderr, nil)), work.server("work"), grumpy.server("grumpy"))
		s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"work"}}}`)
		s.out.await(t, 1)
		require.NoError(t, s.end(), "the hub goes on with the servers that answered")
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		require.Len(t, lines, 1, stderr.String())
		assert.Contains(t, lines[0], "grumpy")
		assert.Contains(t, lines[0], "CAPSA_TOKEN_GRUMPY", "the variable is named")
		assert.NotContains(t, stderr.String(), testBearer, "never its value")
	})
}

// The start keeps the ping's connection of a server that answered alone. Any other — its token
// refused, or nothing reached — is ended there: the library failed it, and a write on it returns
// that failure and sends nothing. No reader runs yet to renew it.
func TestHubStartEndsTheConnectionItsPingFailed(t *testing.T) {
	work := newSpoke(t, workCatalog)
	grumpy := newSpoke(t, homeCatalog)
	grumpy.refuse.Store(http.StatusUnauthorized)
	h := newHub(HubOptions{Servers: []HubServer{work.server("work"), grumpy.server("grumpy"), newDead(t).server("away")}})
	for _, p := range h.peers {
		conn, err := dial(context.Background(), p.server.URL, p.server.Token, h.who, h.b)
		require.NoError(t, err)
		p.conn = conn
	}
	require.NoError(t, h.start(context.Background()))
	defer h.close()
	assert.NotNil(t, h.byName["work"].conn, "a server that answered keeps its connection")
	assert.Nil(t, h.byName["grumpy"].conn, "the connection the library failed on the refusal is not the peer's")
	assert.Nil(t, h.byName["away"].conn, "nor the one that reached nothing")
}

// A server not reached answers its call with an isError naming it, and the next call reaches it
// again once it is back.
func TestHubServerNotReachedMidRun(t *testing.T) {
	gone := newDead(t)
	back := gone.server("back")
	work := newSpoke(t, workCatalog)
	s := startHub(t, nil, work.server("work"), back)
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"back"}}}`)
	got := s.out.await(t, 1)
	require.Len(t, got, 1)
	// Nothing was sent: no connection was made. The hub may say the call was not carried.
	assert.Contains(t, toolSaid(t, got[0]), `the server "back"`)
	assert.Contains(t, toolSaid(t, got[0]), "was not carried to it")
	// The server is back on its address: the same socket, made to listen — the port was nobody's
	// in between.
	again, err := gone.back()
	require.NoError(t, err)
	spoke := &spoke{catalog: homeCatalog}
	spoke.Server = httptest.NewUnstartedServer(http.HandlerFunc(spoke.serve))
	spoke.Listener = again
	spoke.Start()
	t.Cleanup(spoke.Close)
	s.say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"back"}}}`)
	got = s.out.await(t, 2)
	require.Len(t, got, 2)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":2,"result":`+answerResult+`}`, got[1], "the next call is tried again, and carried")
	require.NoError(t, s.end())
	spoke.awaitCalls(t, "tools/call", 1)
}

// The check asks each server once: reached, and its token active or refused; one that was not
// reached says unknown.
func TestHubCheck(t *testing.T) {
	work := newSpoke(t, workCatalog)
	away := newDead(t).server("away")
	grumpy := newSpoke(t, homeCatalog)
	grumpy.refuse.Store(http.StatusForbidden)
	rows, err := Check(context.Background(), HubOptions{Servers: []HubServer{work.server("work"), away, grumpy.server("grumpy")}})
	require.NoError(t, err)
	assert.Equal(t, []hubCheck{
		{Name: "work", URL: work.URL, Reached: true, Token: "active"},
		{Name: "away", URL: away.URL, Reached: false, Token: "unknown"},
		{Name: "grumpy", URL: grumpy.URL, Reached: true, Token: "refused"},
	}, rows)
}

// A server is reached by a ping's answer alone — its token active or refused. A ping answered by a
// status that is not 2xx, by nothing, by a body that is cut or by an error message is a server not
// reached: its row says so, and --check exits 1.
func TestHubCheckCountsAPingsAnswerAlone(t *testing.T) {
	cut := func(w http.ResponseWriter, id string) {
		w.Header().Set("Content-Length", "200")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":`, id)
	}
	silent := newSpoke(t, homeCatalog)
	silent.answerPing = func(w http.ResponseWriter, _ string) { w.WriteHeader(http.StatusAccepted) }
	broken := newSpoke(t, homeCatalog)
	broken.answerPing = cut
	cross := newSpoke(t, homeCatalog)
	cross.answerPing = func(w http.ResponseWriter, id string) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"no ping here"}}`, id)
	}
	unwell := newSpoke(t, homeCatalog)
	unwell.refuse.Store(http.StatusInternalServerError)
	rows, err := Check(context.Background(), HubOptions{Servers: []HubServer{
		silent.server("silent"), broken.server("broken"), cross.server("cross"), unwell.server("unwell"),
	}})
	require.NoError(t, err)
	require.Len(t, rows, 4)
	for i, name := range []string{"silent", "broken", "cross", "unwell"} {
		assert.Equal(t, hubCheck{Name: name, URL: rows[i].URL, Reached: false, Token: "unknown"}, rows[i])
	}
}

// A spoke keeps what the hub asked alone: a POST under another bearer — another binary's client, on
// a port the host gave to the spoke after a listener elsewhere released it — is refused and is not
// kept, where the tests count what each server was asked.
func TestASpokeRefusesWhatIsNotTheHubs(t *testing.T) {
	work := newSpoke(t, workCatalog)
	client := &http.Client{Timeout: time.Minute}
	req, err := http.NewRequest(http.MethodPost, work.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":"x","method":"ping"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer another-binary-key")
	resp, err := client.Do(req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	_ = resp.Body.Close()
	assert.Empty(t, work.had, "not kept")
}
