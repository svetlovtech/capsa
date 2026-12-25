package hub

// The fan-out against spokes: a call asked of every server at once answers once, a server never
// silently.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hit is a search's hit as a spoke answers it.
func fanHit(path string) string {
	return `{"bundle":"ops","path":"` + path + `","title":"` + path + `","score":0.5}`
}

// searchOf is a spoke's answer to a search: the hits in their order, and the rest of its output.
func searchOf(hits []string, extra string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, id string) {
		list := make([]string, len(hits))
		copy(list, hits)
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"as text"}],"structuredContent":{"mode":"hybrid","hits":[%s]%s}}}`,
			id, strings.Join(list, ","), extra)
	}
}

// answeredWith is a spoke's answer to any call: the object as its structured content.
func answeredWith(object string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, id string) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"as text"}],"structuredContent":%s}}`, id, object)
	}
}

// away is a server nothing listens on: not reached.
func fanAway(t *testing.T, name string) HubServer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := l.Addr().String()
	require.NoError(t, l.Close())
	return HubServer{Name: name, URL: "http://" + address, TokenEnv: "CAPSA_TOKEN_" + strings.ToUpper(name), Token: testBearer}
}

// startHubBudgeted is the hub with a byte budget of its own.
func startHubBudgeted(t *testing.T, budget int, servers ...HubServer) *session {
	t.Helper()
	pr, pw := io.Pipe()
	s := &session{t: t, in: pw, out: &sink{}, done: make(chan error, 1)}
	go func() {
		s.done <- Hub(context.Background(), pr, s.out, HubOptions{Servers: servers, MaxResultBytes: budget, Version: hubVersion})
	}()
	t.Cleanup(func() { _ = s.end() })
	return s
}

// fanned reads the hub's answer to a call asked of several servers: the structured content, the
// text, and isError.
func fanned(t *testing.T, line string) (out map[string]any, text string, isError bool) {
	t.Helper()
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent json.RawMessage `json:"structuredContent"`
			IsError           bool            `json:"isError"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(line), &resp), line)
	require.Nil(t, resp.Error, line)
	require.Len(t, resp.Result.Content, 1, line)
	require.NoError(t, json.Unmarshal(resp.Result.StructuredContent, &out), line)
	return out, resp.Result.Content[0].Text, resp.Result.IsError
}

// walk is the one list as "server:path", in its order.
func fanWalk(out map[string]any) []string {
	list := out["hits"].([]any)
	got := make([]string, 0, len(list))
	for _, h := range list {
		hit := h.(map[string]any)
		got = append(got, fmt.Sprint(hit["server"], ":", hit["path"]))
	}
	return got
}

// entries is the answer's `servers`, by name.
func fanEntriesOf(t *testing.T, out map[string]any) map[string]map[string]any {
	t.Helper()
	byName := map[string]map[string]any{}
	for _, e := range out["servers"].([]any) {
		entry := e.(map[string]any)
		byName[entry["server"].(string)] = entry
	}
	return byName
}

// A search that names no server asks every server once and answers one list: each server's hits in
// the order it gave them, round-robin in the file's order, every hit with `server`; `servers` an
// entry each; the call's `limit` cuts the list; no cursor.
func TestHubSearchAsksEveryServer(t *testing.T) {
	for _, tt := range []struct {
		name      string
		arguments string
		limit     []string
		dropped   map[string]float64
	}{
		{name: "no limit", arguments: `{"query":"a query"}`},
		{name: "limit 4", arguments: `{"query":"a query","limit":4}`, limit: []string{"work:w1", "home:h1", "work:w2", "home:h2"},
			dropped: map[string]float64{"work": 0, "home": 1}},
		{name: "all named", arguments: `{"query":"a query","server":"all","limit":4}`, limit: []string{"work:w1", "home:h1", "work:w2", "home:h2"},
			dropped: map[string]float64{"work": 0, "home": 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
			work.answerCall = searchOf([]string{fanHit("w1"), fanHit("w2")}, `,"low_confidence":false,"fallback_reason":"no embeddings provider"`)
			// home's answer carries a cursor: the hub reads nothing of it — a search has no next page.
			home.answerCall = searchOf([]string{fanHit("h1"), fanHit("h2"), fanHit("h3")}, `,"low_confidence":true,"truncated":true,"hits_dropped":2,"reranker":"on","next_cursor":"page-2"`)
			s := startHub(t, nil, work.server("work"), home.server("home"))
			s.say(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_search","arguments":` + tt.arguments + `}}`)
			got := s.out.await(t, 1)
			require.Len(t, got, 1)
			out, text, isError := fanned(t, got[0])
			assert.False(t, isError)
			assert.Contains(t, got[0], `"structuredContent"`, "the object is the structured content and the text, as a server answers")
			assert.JSONEq(t, string(fanJSON(t, out)), text)
			if tt.limit == nil {
				tt.limit = []string{"work:w1", "home:h1", "work:w2", "home:h2", "home:h3"}
				tt.dropped = map[string]float64{"work": 0, "home": 0}
			}
			assert.Equal(t, tt.limit, fanWalk(out))
			byName := fanEntriesOf(t, out)
			workWant := map[string]any{"server": "work", "mode": "hybrid", "hits": float64(2), "low_confidence": false,
				"fallback_reason": "no embeddings provider"}
			homeWant := map[string]any{"server": "home", "mode": "hybrid", "hits": float64(3), "low_confidence": true,
				"truncated": true, "reranker": "on"}
			for name, want := range map[string]map[string]any{"work": workWant, "home": homeWant} {
				if tt.dropped[name] > 0 {
					want["hits_dropped"] = tt.dropped[name] // what of ITS hits the one list left out; the server's own count is not carried
				}
				assert.Equal(t, want, byName[name])
			}
			for key, want := range map[string]any{"mode": "federated", "low_confidence": false} {
				assert.Equal(t, want, out[key], key)
			}
			for _, key := range []string{"truncated", "hits_dropped", "next_cursor", "fallback_reason", "fallback", "reranker"} {
				assert.NotContains(t, out, key, "absent at the top when nothing names it")
			}
			assert.Equal(t, []any{byName["work"], byName["home"]}, out["servers"], "the file's order")
			require.NoError(t, s.end())
			for _, spoke := range []*spoke{work, home} {
				calls := spoke.awaitCalls(t, "tools/call", 1)
				assert.Len(t, calls, 1, "each server is asked once")
				assert.NotContains(t, string(calls[0].params), `"server"`, "server is taken out")
			}
		})
	}
}

func fanJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return raw
}

// A server not reached, one answering an isError and one refusing its token are entries with
// their errors — the hub's words or the server's — and the others' hits stand. With every server
// failing the call is an isError naming each.
func TestHubFanNeverSilent(t *testing.T) {
	good := newSpoke(t, workCatalog)
	good.answerCall = searchOf([]string{fanHit("g1")}, "")
	grumpy := newSpoke(t, homeCatalog)
	grumpy.refuse.Store(http.StatusUnauthorized)
	cross := newSpoke(t, homeCatalog)
	cross.answerCall = func(w http.ResponseWriter, id string) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"no such bundle"}],"isError":true}}`, id)
	}
	s := startHub(t, nil, good.server("good"), fanAway(t, "gone"), grumpy.server("grumpy"), cross.server("cross"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"all","query":"q"}}}`)
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	assert.False(t, isError, "one server answering is not a failed call")
	assert.Equal(t, []string{"good:g1"}, fanWalk(out))
	byName := fanEntriesOf(t, out)
	assert.NotContains(t, byName["good"], "error")
	assert.Contains(t, byName["gone"], "error")
	assert.Contains(t, byName["gone"]["error"], `the server "gone"`)
	assert.Contains(t, byName["grumpy"]["error"], "was not carried to it")
	assert.Equal(t, "no such bundle", byName["cross"]["error"], "the server's words")
	assert.Equal(t, float64(0), byName["cross"]["hits"])
	require.NoError(t, s.end())
	assert.Len(t, good.callsOf("tools/call"), 1, "asked once")

	// Every server fails: an isError naming each.
	one, two := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	one.refuse.Store(http.StatusForbidden)
	two.answerCall = func(w http.ResponseWriter, id string) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"query is required"}}`, id)
	}
	s = startHub(t, nil, one.server("one"), two.server("two"))
	s.say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{}}}`)
	out, text, isError := fanned(t, s.out.await(t, 1)[0])
	assert.True(t, isError)
	assert.Empty(t, out["hits"])
	assert.Contains(t, text, "every server failed")
	assert.Contains(t, text, "one:")
	assert.Contains(t, text, "two: query is required", "the server's words")
	byName = fanEntriesOf(t, out)
	assert.Equal(t, "query is required", byName["two"]["error"])
	assert.Contains(t, byName["one"]["error"], `the server "one" did not answer`)
	require.NoError(t, s.end())
}

// The ping of the start refused — the library failed that connection — a server is asked on a
// connection of its own: the start ends the failed one, so no call is posted on it and answered
// «outcome unknown» where nothing left. A search fanned to it has its hits.
func TestHubFanAsksAnewAfterARefusedPing(t *testing.T) {
	work, grumpy := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	grumpy.answerPing = func(w http.ResponseWriter, _ string) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"detail":"not admitted"}`)
	}
	work.answerCall = searchOf([]string{fanHit("w1")}, "")
	grumpy.answerCall = searchOf([]string{fanHit("g1")}, "")
	s := startHub(t, nil, work.server("work"), grumpy.server("grumpy"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	assert.False(t, isError)
	assert.Equal(t, []string{"work:w1", "grumpy:g1"}, fanWalk(out))
	byName := fanEntriesOf(t, out)
	assert.NotContains(t, byName["grumpy"], "error", "asked on a connection of its own, it answered")
	require.NoError(t, s.end())
	assert.Len(t, grumpy.callsOf("tools/call"), 1, "asked once")
}

// The budget: two answers of 20 KiB under a hub's 32 KiB — the one list is cut whole from the
// end, `truncated`, `hits_dropped` at the top and in the entry of the server that lost a hit.
func TestHubFanFitsTheHubsBudget(t *testing.T) {
	big := `{"bundle":"ops","path":"%s","title":"%s","score":0.5,"text":"` + strings.Repeat("a", 10_000) + `"}`
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	work.answerCall = searchOf([]string{fmt.Sprintf(big, "w1", "w1"), fmt.Sprintf(big, "w2", "w2")}, "")
	home.answerCall = searchOf([]string{fmt.Sprintf(big, "h1", "h1"), fmt.Sprintf(big, "h2", "h2")}, "")
	s := startHubBudgeted(t, 32<<10, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	line := s.out.await(t, 1)[0]
	out, _, _ := fanned(t, line)
	assert.Equal(t, []string{"work:w1", "home:h1", "work:w2"}, fanWalk(out), "whole hits from the end")
	assert.Equal(t, true, out["truncated"])
	assert.Equal(t, float64(1), out["hits_dropped"])
	byName := fanEntriesOf(t, out)
	assert.NotContains(t, byName["work"], "hits_dropped", "nothing of work's hits went")
	assert.Equal(t, float64(1), byName["home"]["hits_dropped"])
	var resp struct {
		Result struct {
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(line), &resp))
	assert.LessOrEqual(t, len(resp.Result.StructuredContent), 32<<10)
	require.NoError(t, s.end())
}

// The budget against the servers' words: a failed server's are in the answer whatever the hits, each
// as long as its own budget let it be. Two errors of 10,000 bytes under a hub's 8 KiB are each cut to
// what the budget holds — «…» for an end — and the answer is within the budget; the text of a call
// every server failed names the cut words. A server that answered keeps its hits after the cut.
func TestHubFanFitsTheServersWordsToTheBudget(t *testing.T) {
	words := strings.Repeat("w", 10_000)
	refuses := func(w http.ResponseWriter, id string) {
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"%s"}],"isError":true}}`, id, words)
	}
	within := func(t *testing.T, line string) {
		t.Helper()
		var resp struct {
			Result struct {
				StructuredContent json.RawMessage `json:"structuredContent"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &resp))
		assert.LessOrEqual(t, len(resp.Result.StructuredContent), 8<<10)
	}
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	work.answerCall, home.answerCall = refuses, refuses
	s := startHubBudgeted(t, 8<<10, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	line := s.out.await(t, 1)[0]
	out, text, isError := fanned(t, line)
	assert.True(t, isError)
	within(t, line)
	byName := fanEntriesOf(t, out)
	for _, name := range []string{"work", "home"} {
		said := byName[name]["error"].(string)
		assert.Less(t, len(said), 10_000, "%s: cut", name)
		assert.Greater(t, len(said), 3_000, "%s: the most the budget holds", name)
		assert.True(t, strings.HasPrefix(said, "wwww") && strings.HasSuffix(said, "…"), "%s: its words, and an end that says they were cut", name)
		assert.Contains(t, text, name+": "+said, "the text names the cut words")
	}
	require.NoError(t, s.end())

	home = newSpoke(t, homeCatalog)
	home.answerCall = searchOf([]string{fanHit("h1")}, "")
	s = startHubBudgeted(t, 8<<10, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	line = s.out.await(t, 1)[0]
	out, _, isError = fanned(t, line)
	assert.False(t, isError, "one server answering is not a failed call")
	within(t, line)
	assert.Empty(t, fanWalk(out), "the words take the most the budget holds; a hit that does not fit beside them is dropped, named")
	assert.Equal(t, true, out["truncated"])
	assert.Equal(t, float64(1), out["hits_dropped"])
	byName = fanEntriesOf(t, out)
	said := byName["work"]["error"].(string)
	assert.True(t, strings.HasSuffix(said, "…"), "work's words were cut")
	assert.NotContains(t, byName["home"], "error")
	assert.Equal(t, float64(1), byName["home"]["hits_dropped"])
	require.NoError(t, s.end())
}

// Eight at a time: nine servers — the ninth is asked after a place is free.
func TestHubFanEightAtATime(t *testing.T) {
	var live, top atomic.Int32
	release := make(chan struct{})
	servers := make([]HubServer, 0, 9)
	spokes := make([]*spoke, 0, 9)
	for _, name := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine"} {
		spoke := newSpoke(t, workCatalog)
		spoke.answerCall = func(w http.ResponseWriter, id string) {
			n := live.Add(1)
			for old := top.Load(); n > old; old = top.Load() {
				if top.CompareAndSwap(old, n) {
					break
				}
			}
			<-release
			live.Add(-1)
			searchOf([]string{fanHit("x")}, "")(w, id)
		}
		spokes = append(spokes, spoke)
		servers = append(servers, spoke.server(name))
	}
	s := startHub(t, nil, servers...)
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{}}}`)
	// Eight are in the spokes — a place is held to the answer — and one is not asked yet: no
	// place is free before the release. Which eight go first is the goroutines' to say.
	require.Eventually(t, func() bool { return top.Load() == 8 }, 10*time.Second, 5*time.Millisecond, "eight at once")
	asked := func() (spokesAsked, calls int) {
		for _, spoke := range spokes {
			if n := len(spoke.callsOf("tools/call")); n > 0 {
				spokesAsked++
				calls += n
			}
		}
		return spokesAsked, calls
	}
	spokesAsked, calls := asked()
	assert.Equal(t, 8, spokesAsked, "eight servers are asked at once, each once (%d calls)", calls)
	assert.Equal(t, 8, calls)
	assert.Equal(t, int32(8), top.Load(), "never more than eight in a spoke at once")
	close(release)
	out, _, _ := fanned(t, s.out.await(t, 1)[0])
	assert.Len(t, out["hits"], 9, "every server answered once the places were free")
	assert.LessOrEqual(t, top.Load(), int32(8))
	require.NoError(t, s.end())
	for _, spoke := range spokes {
		assert.Len(t, spoke.callsOf("tools/call"), 1, "each server is asked once, none twice")
	}
}

// memory_whoami and memory_health with `all` answer an entry a server as it came — or its error;
// named, they are carried as every call is.
func TestHubWhoamiAndHealthAskEveryServer(t *testing.T) {
	for _, tool := range []string{"memory_whoami", "memory_health"} {
		t.Run(tool, func(t *testing.T) {
			work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
			work.answerCall = answeredWith(`{"name":"the work token","scopes":["read"],"version":"1.2.3"}`)
			home.answerCall = func(w http.ResponseWriter, id string) {
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"read scope needed"}],"isError":true}}`, id)
			}
			s := startHub(t, nil, work.server("work"), fanAway(t, "gone"), home.server("home"))
			s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":{"server":"all"}}}`)
			out, _, isError := fanned(t, s.out.await(t, 1)[0])
			assert.False(t, isError, "one server answering is not a failed call")
			assert.NotContains(t, out, "truncated")
			assert.Equal(t, []any{
				map[string]any{"server": "work", "name": "the work token", "scopes": []any{"read"}, "version": "1.2.3"},
				map[string]any{"server": "gone", "error": `the server "gone" did not answer: the call was not carried to it; the next call tries again`},
				map[string]any{"server": "home", "error": "read scope needed"},
			}, out["servers"], "the file's order, each as it came")
			require.NoError(t, s.end())
		})
	}
	// Named: carried to the server the call names, as every call is.
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	work.answerCall = answeredWith(`{"name":"the work token"}`)
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_whoami","arguments":{"server":"work"}}}`)
	got := s.out.await(t, 1)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"as text"}],"structuredContent":{"name":"the work token"}}}`, got[0])
	require.NoError(t, s.end())
	assert.Empty(t, home.callsOf("tools/call"))
}

// The catalog: the search's `server` leaves `required` and is described in its two forms; the
// other two name `all` and keep `server` in `required`, and so do the two that answer one page. The
// instructions say the search asks every server.
func TestHubFanCatalogAndInstructions(t *testing.T) {
	catalog := `[{"name":"memory_search","inputSchema":{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}},
		{"name":"memory_whoami","inputSchema":{"type":"object","properties":{}}},
		{"name":"memory_health","inputSchema":{"type":"object","properties":{}}},
		{"name":"memory_changes","inputSchema":{"type":"object","properties":{}}},
		{"name":"memory_list","inputSchema":{"type":"object","properties":{}}}]`
	work, home := newSpoke(t, catalog), newSpoke(t, homeCatalog)
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	got := s.out.await(t, 2)
	byID := answersByID(t, got, 2)
	assert.Contains(t, byID["1"], "A search that names no server asks every server and answers one list — each hit names its server; the list is cut to the call's `limit` and to the hub's byte budget, and what is left out is had by a larger `limit` or a narrower `query`, asked of a server by name.")
	tools := catalogOf(t, byID["2"])
	byName := map[string]catalogued{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	search := byName["memory_search"]
	assert.Equal(t, []string{"query"}, search.InputSchema.Required)
	assert.Contains(t, search.InputSchema.Properties["server"].Description, `"all", which asks every server at once and answers one list`)
	for _, name := range []string{"memory_whoami", "memory_health"} {
		assert.Contains(t, byName[name].InputSchema.Properties["server"].Description, `"all", which asks every server at once`, name)
		assert.Contains(t, byName[name].InputSchema.Required, "server", name)
	}
	for _, name := range []string{"memory_changes", "memory_list"} {
		assert.Contains(t, byName[name].InputSchema.Properties["server"].Description, `"all", which asks every server at once and answers one page`, name)
		assert.Contains(t, byName[name].InputSchema.Required, "server", name)
	}
	require.NoError(t, s.end())
}

// With one server `all` is that one: the call is carried as every call is.
func TestHubFanWithOneServer(t *testing.T) {
	only := newSpoke(t, workCatalog)
	s := startHub(t, nil, only.server("work"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"all","query":"one"}}}`)
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":1,"result":`+answerResult+`}`, s.out.await(t, 1)[0])
	require.NoError(t, s.end())
	calls := only.awaitCalls(t, "tools/call", 1)
	assert.JSONEq(t, `{"name":"memory_search","arguments":{"query":"one"}}`, string(calls[0].params))
}

// A server's answer is a search by its `mode` alone: an empty object, null and a list of hits
// without one — which decode into an empty search — are an entry with its error, never a server
// counted answering with no hit.
func TestHubFanAnswerWithoutAModeIsNotASearch(t *testing.T) {
	for _, tt := range []struct{ name, result string }{
		{name: "an empty object", result: `{"content":[],"structuredContent":{}}`},
		{name: "null as the text", result: `{"content":[{"type":"text","text":"null"}]}`},
		{name: "hits without a mode", result: `{"structuredContent":{"hits":[]}}`},
		{name: "a mode alone", result: `{"structuredContent":{"mode":"vector"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
			work.answerCall = searchOf(nil, "")
			home.answerCall = func(w http.ResponseWriter, id string) {
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, id, tt.result)
			}
			s := startHub(t, nil, work.server("work"), home.server("home"))
			s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"all","query":"q"}}}`)
			out, _, isError := fanned(t, s.out.await(t, 1)[0])
			assert.False(t, isError, "work answered a search")
			entry := fanEntriesOf(t, out)["home"]
			require.NotNil(t, entry)
			if tt.name == "a mode alone" {
				assert.Equal(t, map[string]any{"server": "home", "mode": "vector", "hits": float64(0), "low_confidence": false}, entry)
			} else {
				assert.Equal(t, "the server answered what is not a search", entry["error"])
			}
			require.NoError(t, s.end())
		})
	}
}

// A null among a server's hits is left out where the list is built: the server is answering with
// its other hits — the count is of the kept — and nothing in the hub panics on it.
func TestHubFanDropsANullHit(t *testing.T) {
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	work.answerCall = searchOf([]string{"null", fanHit("w1"), "null", fanHit("w2")}, "")
	home.answerCall = searchOf([]string{"null", "null"}, "")
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"all","query":"q"}}}`)
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	assert.False(t, isError)
	assert.Equal(t, []string{"work:w1", "work:w2"}, fanWalk(out))
	byName := fanEntriesOf(t, out)
	assert.Equal(t, float64(2), byName["work"]["hits"])
	assert.Equal(t, map[string]any{"server": "home", "mode": "hybrid", "hits": float64(0), "low_confidence": false}, byName["home"])
	require.NoError(t, s.end())
}

// The least the hub answers a call asked of several servers is an entry a server. A budget that
// cannot hold them empty refuses the call before any server is asked — naming the budget, the
// count and the setting — and the same budget with two servers is answered.
func TestHubFanRefusesABudgetTooNarrowForTheEntries(t *testing.T) {
	servers := make([]HubServer, 0, 16)
	spokes := make([]*spoke, 0, 16)
	for i := range 16 {
		spoke := newSpoke(t, workCatalog)
		spoke.answerCall = searchOf([]string{fanHit("x")}, "")
		spokes = append(spokes, spoke)
		servers = append(servers, spoke.server(fmt.Sprintf("s%031d", i))) // a name of 32 letters, as long as a name may be
	}
	s := startHubBudgeted(t, 1_024, servers...)
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"all","query":"q"}}}`)
	got := s.out.await(t, 1)
	require.Len(t, got, 1)
	said := toolSaid(t, got[0])
	assert.Contains(t, said, "the byte budget (1024 bytes) cannot hold the entries of 16 servers empty")
	assert.Contains(t, said, "CAPSA_MCP_MAX_RESULT_BYTES")
	require.NoError(t, s.end())
	for _, spoke := range spokes {
		assert.Empty(t, spoke.callsOf("tools/call"), "no server is asked")
	}

	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	work.answerCall, home.answerCall = searchOf([]string{fanHit("w1")}, ""), searchOf([]string{fanHit("h1")}, "")
	s = startHubBudgeted(t, 1_024, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_search","arguments":{"server":"all","query":"q"}}}`)
	out, _, isError := fanned(t, s.out.await(t, 1)[0])
	assert.False(t, isError)
	assert.Equal(t, []string{"work:w1", "home:h1"}, fanWalk(out))
	require.NoError(t, s.end())
}

// No two pairs of a client's id and a server's name make one id: `x` asked of `work-home` and
// `x-work` asked of `home` are two requests with a waiter each, and each call is answered.
func TestHubFanTwoPairsAreTwoAnswers(t *testing.T) {
	workHome, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	workHome.answerCall = searchOf([]string{fanHit("wh")}, "")
	home.answerCall = searchOf([]string{fanHit("h")}, "")
	s := startHub(t, nil, workHome.server("work-home"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":"x","method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`,
		`{"jsonrpc":"2.0","id":"x-work","method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	got := s.out.await(t, 2)
	require.Len(t, got, 2, "each call is answered once")
	byID := answersByID(t, got, 2)
	for _, id := range []string{"x", "x-work"} {
		out, _, isError := fanned(t, byID[id])
		assert.False(t, isError, id)
		assert.Len(t, out["hits"], 2, id)
	}
	require.NoError(t, s.end())
}

// A client's id that spells what a fanned request's id would is an ordinary call: the hub's own
// id carries a nonce no client is given. While a search of the client's id it spells is in
// flight, the call is carried to the server it names and answered as it came, and the search is
// answered after it.
func TestHubFanAClientsIDIsNoFannedOne(t *testing.T) {
	release := make(chan struct{})
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	work.answerCall = func(w http.ResponseWriter, id string) {
		if id == `"capsa-hub-fan-s5-work"` { // the client's own call
			answeredWith(`{"name":"the work token"}`)(w, id)
			return
		}
		<-release
		searchOf([]string{fanHit("w1")}, "")(w, id)
	}
	home.answerCall = func(w http.ResponseWriter, id string) {
		<-release
		searchOf([]string{fanHit("h1")}, "")(w, id)
	}
	s := startHub(t, nil, work.server("work"), home.server("home"))
	s.say(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	work.awaitCalls(t, "tools/call", 1) // the search is asked of work: its waiter stands
	home.awaitCalls(t, "tools/call", 1)
	say := func(tool string) {
		s.say(`{"jsonrpc":"2.0","id":"capsa-hub-fan-s5-work","method":"tools/call","params":{"name":"` + tool + `","arguments":{"server":"work"}}}`)
	}
	say("memory_whoami")
	assert.JSONEq(t, `{"jsonrpc":"2.0","id":"capsa-hub-fan-s5-work","result":{"content":[{"type":"text","text":"as text"}],"structuredContent":{"name":"the work token"}}}`,
		s.out.await(t, 1)[0], "the client's call is answered as it came")
	close(release)
	byID := answersByID(t, s.out.await(t, 2), 2)
	out, _, isError := fanned(t, byID["5"])
	assert.False(t, isError)
	assert.Equal(t, []string{"work:w1", "home:h1"}, fanWalk(out))
	require.NoError(t, s.end())
}

// The end of stdin while eight servers are asked and four wait for a place: no worker waits for a
// place under the hub's end, and the hub waits for its workers before stdout closes — it ends
// (exit 0) with nothing in flight answered into a closed stdout.
func TestHubFanEndsWhileWorkersWait(t *testing.T) {
	release := make(chan struct{})
	servers := make([]HubServer, 0, 12)
	spokes := make([]*spoke, 0, 12)
	for _, name := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"} {
		spoke := newSpoke(t, workCatalog)
		spoke.answerCall = func(w http.ResponseWriter, id string) {
			<-release
			searchOf([]string{fanHit("x")}, "")(w, id)
		}
		spokes = append(spokes, spoke)
		servers = append(servers, spoke.server(name))
	}
	// Released after the hub ended, before the spokes close: a handler that still waits is let go.
	t.Cleanup(func() { close(release) })
	s := startHub(t, nil, servers...)
	s.say(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	asked := func() int {
		n := 0
		for _, spoke := range spokes {
			if len(spoke.callsOf("tools/call")) > 0 {
				n++
			}
		}
		return n
	}
	require.Eventually(t, func() bool { return asked() == 8 }, 10*time.Second, 5*time.Millisecond, "eight are asked at once")
	require.NoError(t, s.end(), "the hub ends at the end of stdin while eight are asked and four wait")
	assert.Empty(t, s.out.of(), "what is in flight is dropped")
	for _, spoke := range spokes {
		assert.LessOrEqual(t, len(spoke.callsOf("tools/call")), 1, "asked once at the most")
	}
}

// Eight calls asked of every server are cancelled by the client while the servers are silent:
// each worker leaves its place at once, and a ninth is asked and answered. Before, the eight kept
// their places to the hub's end and no fan-out started again.
func TestHubFanCancelledCallsLeaveTheirPlaces(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	work, home := newSpoke(t, workCatalog), newSpoke(t, homeCatalog)
	// The hub's id of a fanned request carries the client's key (a number's: n9). The eight are
	// answered with a stream that stands open — the hub's posting is done, its worker waits for the
	// answer — and the ninth is answered at once.
	hold := func(w http.ResponseWriter, id string) {
		if strings.Contains(id, "-n9-") {
			searchOf([]string{fanHit("x")}, "")(w, id)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progress\":1}}\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"as text\"}],\"structuredContent\":{\"mode\":\"hybrid\",\"hits\":[%s]}}}\n\n", id, fanHit("x"))
	}
	work.answerCall, home.answerCall = hold, hold
	s := startHub(t, nil, work.server("work"), home.server("home"))
	t.Cleanup(func() { once.Do(func() { close(release) }) }) // after the hub ended, before the spokes close
	for i := 1; i <= 8; i++ {
		s.say(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`, i))
	}
	// Eight places are held — a request a place, over both servers — and the rest of the sixteen wait.
	asked := func() int { return len(work.callsOf("tools/call")) + len(home.callsOf("tools/call")) }
	require.Eventually(t, func() bool { return asked() == 8 }, 10*time.Second, 5*time.Millisecond, "eight requests in flight")
	for i := 1; i <= 8; i++ {
		s.say(fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`, i))
	}
	s.say(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	// The streams' notifications are carried as they came; an answer is the ninth's alone.
	awaitAnswer := func() string {
		t.Helper()
		var answer string
		require.Eventually(t, func() bool {
			for _, line := range s.out.of() {
				if strings.Contains(line, `"id":9,`) {
					answer = line
					return true
				}
			}
			return false
		}, 10*time.Second, 5*time.Millisecond, "the ninth is answered")
		return answer
	}
	out, _, isError := fanned(t, awaitAnswer())
	assert.False(t, isError)
	assert.Len(t, out["hits"], 2, "the ninth is asked of both servers and answered")
	// The eight are answered by the servers at last: no answer of theirs is written.
	once.Do(func() { close(release) })
	require.Eventually(t, func() bool { return asked() >= 10 }, 10*time.Second, 5*time.Millisecond, "the ninth's two, beside the eight held")
	require.NoError(t, s.end())
	responses := 0
	for _, line := range s.out.of() {
		if strings.Contains(line, `"result"`) || strings.Contains(line, `"error"`) {
			responses++
			assert.Contains(t, line, `"id":9,`)
		}
	}
	assert.Equal(t, 1, responses, "the ninth's answer alone")
}

// fakeConn is a server's connection as a test drives it: what the hub wrote to it, and the
// messages the test reads from it.
type fakeConn struct {
	written  chan *jsonrpc.Request
	incoming chan jsonrpc.Message
}

func (c *fakeConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	select {
	case m := <-c.incoming:
		return m, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *fakeConn) Write(_ context.Context, msg jsonrpc.Message) error {
	c.written <- msg.(*jsonrpc.Request)
	return nil
}

func (*fakeConn) Close() error { return nil }

// A call the client cancelled while its servers are silent: the notes are forgotten, and an answer
// which comes after finds no waiter — it is written never, and not as an ordinary answer under
// the id the hub made. An ordinary call read after it on the same connection is the proof that the
// late answer was read past.
func TestHubFanALateAnswerIsWrittenNever(t *testing.T) {
	h := newHub(HubOptions{Servers: []HubServer{{Name: "work", Token: testBearer}, {Name: "home", Token: testBearer}}, Version: hubVersion})
	work := &fakeConn{written: make(chan *jsonrpc.Request, 4), incoming: make(chan jsonrpc.Message, 4)}
	home := &fakeConn{written: make(chan *jsonrpc.Request, 4), incoming: make(chan jsonrpc.Message, 4)}
	h.peers[0].conn, h.peers[1].conn = work, home
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	outbound := make(chan []byte, 8)
	go h.read(ctx, outbound, func(error) { cancel() })
	admit := func(line string) (*jsonrpc.Request, context.Context, *flight) {
		t.Helper()
		msg, err := jsonrpc.DecodeMessage([]byte(line))
		require.NoError(t, err)
		callCtx, f := h.b.admit(ctx, msg)
		return msg.(*jsonrpc.Request), callCtx, f
	}
	req, callCtx, _ := admit(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"memory_search","arguments":{"query":"q"}}}`)
	plan, refusal := h.fanOf(req)
	require.Nil(t, refusal)
	go h.fan(ctx, callCtx, req, plan, outbound)
	asked := map[*fakeConn]*jsonrpc.Request{}
	for len(asked) < 2 {
		select {
		case r := <-work.written:
			asked[work] = r
		case r := <-home.written:
			asked[home] = r
		case <-time.After(10 * time.Second):
			t.Fatal("both servers are asked")
		}
	}
	h.b.cancelCall([]byte(`{"requestId":1}`))
	require.Eventually(t, func() bool { h.fanMu.Lock(); defer h.fanMu.Unlock(); return len(h.fans) == 0 },
		10*time.Second, 5*time.Millisecond, "the cancelled call's notes are forgotten")
	for conn, r := range asked {
		conn.incoming <- &jsonrpc.Response{ID: r.ID, Result: json.RawMessage(`{"content":[{"type":"text","text":"as text"}],"structuredContent":{"mode":"hybrid","hits":[{"path":"late"}]}}`)}
	}
	for _, tt := range []struct {
		conn *fakeConn
		name string
		id   string
	}{{work, "work", "7"}, {home, "home", "8"}} {
		req, callCtx, f := admit(`{"jsonrpc":"2.0","id":` + tt.id + `,"method":"tools/call","params":{"name":"memory_whoami","arguments":{"server":"` + tt.name + `"}}}`)
		require.NoError(t, h.call(ctx, callCtx, f, req, outbound))
		written := <-tt.conn.written
		tt.conn.incoming <- &jsonrpc.Response{ID: written.ID, Result: json.RawMessage(answerResult)}
		select {
		case line := <-outbound:
			assert.Contains(t, string(line), `"id":`+tt.id, "the ordinary call is answered as it came")
		case <-time.After(10 * time.Second):
			t.Fatal("the ordinary call is answered")
		}
	}
	assert.Empty(t, outbound, "the late answers are written never")
}
