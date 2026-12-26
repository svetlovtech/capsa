package mcp

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// eventsAnswer is an events/* answer decoded: a page of occurrences, or the
// extension's error with its typed data.
type eventsAnswer struct {
	Result struct {
		ResultType string `json:"resultType"`
		Events     []struct {
			EventID   string         `json:"eventId"`
			Name      string         `json:"name"`
			Timestamp string         `json:"timestamp"`
			Data      map[string]any `json:"data"`
			Cursor    *string        `json:"cursor"`
		} `json:"events"`
		Cursor     string `json:"cursor"`
		Truncated  bool   `json:"truncated"`
		HasMore    bool   `json:"hasMore"`
		NextPollMs int    `json:"nextPollMs"`
	} `json:"result"`
	Error *struct {
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Data    map[string]any `json:"data"`
	} `json:"error"`
}

// pollCall is one events/poll call with the headers the revision asks: the
// event's name in Mcp-Name.
func pollCall(t *testing.T, e *endpoint, params string) (status int, raw string, ans eventsAnswer) {
	t.Helper()
	status, raw = e.request(methodPoll, params)
	require.NoError(t, json.Unmarshal([]byte(raw), &ans), raw)
	return status, raw, ans
}

// revisionBody is a JSON-RPC request as the revision asks: the version and the
// client in _meta, as endpoint.request sends them.
func revisionBody(t *testing.T, id int, method, params string) []byte {
	t.Helper()
	fields := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    revision,
			"io.modelcontextprotocol/clientInfo":         map[string]string{keyName: testVersion, keyVersion: "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	require.NoError(t, json.Unmarshal([]byte(params), &fields), params)
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": fields})
	require.NoError(t, err)
	return payload
}

// events/list answers the one type capsa sends — by both modes, with the schema
// of a row of the feed — and server/discover advertises the extension.
func TestEventsListAdvertisesTheOneTypeAndTheExtension(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	status, raw := e.request(methodList, "")
	require.Equal(t, http.StatusOK, status)
	var env struct {
		Result struct {
			ResultType string `json:"resultType"`
			Events     []struct {
				Name          string         `json:"name"`
				Description   string         `json:"description"`
				Delivery      []string       `json:"delivery"`
				InputSchema   map[string]any `json:"inputSchema"`
				PayloadSchema map[string]any `json:"payloadSchema"`
			} `json:"events"`
			NextCursor string `json:"nextCursor"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &env), raw)
	assert.Equal(t, "complete", env.Result.ResultType)
	assert.Empty(t, env.Result.NextCursor, "one page")
	require.Len(t, env.Result.Events, 1, "one event type")
	event := env.Result.Events[0]
	assert.Equal(t, EventMemoryChanged, event.Name)
	assert.Equal(t, []string{"poll", "push"}, event.Delivery, "both delivery modes")
	assert.Contains(t, event.Description, "never content")
	props := event.PayloadSchema["properties"].(map[string]any)
	assert.ElementsMatch(t, []string{"cursor", "at", "kind", "bundle"}, event.PayloadSchema["required"], "a row's identifiers are always there")
	assert.ElementsMatch(t, []string{"actor", "at", "bundle", "cursor", "kind", "path", "token_id", "version"}, keysOf(props), "the shape memory_changes answers")
	input := event.InputSchema["properties"].(map[string]any)
	assert.Equal(t, []string{"bundle"}, keysOf(input), "the one argument: a bundle")
	assert.Equal(t, false, event.InputSchema["additionalProperties"])

	// The advertisement: the identifier under capabilities.extensions, with
	// no list-change notification, and no other extension.
	status, raw = e.request("server/discover", "")
	require.Equal(t, http.StatusOK, status)
	var discover struct {
		Result struct {
			Capabilities struct {
				Extensions map[string]map[string]any `json:"extensions"`
			} `json:"capabilities"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &discover), raw)
	assert.Equal(t, map[string]any{"listChanged": false}, discover.Result.Capabilities.Extensions[eventsExtension], "advertised, as the extension's settings object")
	assert.Len(t, discover.Result.Capabilities.Extensions, 1)
}

// events/poll is the feed by its cursor: a baseline at the head for a null
// cursor, a page after it, the cursor of a cut page, and nextPollMs.
func TestEventsPollIsTheFeedAfterACursor(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])

	// A null cursor, and an absent one: the head, nothing replayed.
	for _, params := range []string{`{"name":"memory.changed","cursor":null}`, `{"name":"memory.changed"}`} {
		status, _, ans := pollCall(t, e, params)
		require.Equal(t, http.StatusOK, status, params)
		assert.Nil(t, ans.Error, params)
		assert.Equal(t, "complete", ans.Result.ResultType, params)
		assert.Empty(t, ans.Result.Events, params)
		assert.Equal(t, false, ans.Result.Truncated, params)
		assert.Equal(t, false, ans.Result.HasMore, params)
		assert.Equal(t, 30000, ans.Result.NextPollMs, params)
		assert.Regexp(t, `^[0-9]+$`, ans.Result.Cursor, "the cursor is digits")
	}
	_, _, base := pollCall(t, e, `{"name":"memory.changed","cursor":null}`)
	head := base.Result.Cursor

	// Two writes, then a page from the head: one occurrence a row, oldest
	// first, identifiers only.
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\n---\nA.\n")
	f.put(t, opsBundle, "hosts/b", "---\ntype: Host\n---\nB.\n")
	status, raw, page := pollCall(t, e, `{"name":"memory.changed","cursor":"`+head+`"}`)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, page.Result.Events, 2)
	assert.Equal(t, "memory.changed", page.Result.Events[0].Name)
	assert.Equal(t, "hosts/a", page.Result.Events[0].Data["path"])
	assert.Equal(t, opsBundle, page.Result.Events[0].Data["bundle"])
	assert.Equal(t, "concept.put", page.Result.Events[0].Data["kind"])
	assert.Equal(t, tokenWriter, page.Result.Events[0].Data["actor"], "the token's name, so a client can skip itself")
	assert.NotContains(t, page.Result.Events[0].Data, "content", "never content")
	assert.Regexp(t, `^[0-9]+$`, page.Result.Events[0].EventID, "the row's seq is the event's id")
	assert.Equal(t, strconv.Itoa(intOf(page.Result.Events[0].Data["cursor"])), page.Result.Events[0].EventID, "the same digits")
	_, err := time.Parse(time.RFC3339Nano, page.Result.Events[0].Timestamp)
	assert.NoError(t, err, "the timestamp is a time")
	var wire struct {
		Result struct {
			Events []map[string]json.RawMessage `json:"events"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &wire))
	assert.NotContains(t, wire.Result.Events[0], "cursor", "a poll's occurrence carries no cursor: the page's is the one to send back")
	assert.Equal(t, false, page.Result.HasMore)
	assert.Equal(t, false, page.Result.Truncated)

	// From the page's cursor nothing is left; from 0 the beginning is.
	_, _, again := pollCall(t, e, `{"name":"memory.changed","cursor":"`+page.Result.Cursor+`"}`)
	assert.Empty(t, again.Result.Events)
	_, _, all := pollCall(t, e, `{"name":"memory.changed","cursor":"0"}`)
	assert.GreaterOrEqual(t, len(all.Result.Events), 2, "the two writes above are in the feed")

	// maxEvents cuts a page: hasMore says so, and the cursor resumes right
	// after the last occurrence.
	_, _, cut := pollCall(t, e, `{"name":"memory.changed","cursor":"`+head+`","maxEvents":1}`)
	require.Len(t, cut.Result.Events, 1)
	assert.Equal(t, true, cut.Result.HasMore)
	assert.Equal(t, cut.Result.Events[0].EventID, cut.Result.Cursor)
	_, _, rest := pollCall(t, e, `{"name":"memory.changed","cursor":"`+cut.Result.Cursor+`"}`)
	require.Len(t, rest.Result.Events, 1)
	assert.Equal(t, "hosts/b", rest.Result.Events[0].Data["path"])
}

// events/poll is every read: a restricted token sees its bundles alone, and a
// bundle it may not read answers as an unknown one.
func TestEventsPollHoldsTheTokensRestriction(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\n---\nA.\n")
	f.put(t, "beta", "x", "---\ntype: Note\n---\nX.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	_, _, own := pollCall(t, f.endpoint(t, restricted), `{"name":"memory.changed","cursor":"0"}`)
	require.Nil(t, own.Error)
	require.NotEmpty(t, own.Result.Events)
	for _, event := range own.Result.Events {
		assert.Equal(t, opsBundle, event.Data["bundle"], "a foreign bundle's change never appears")
	}

	// A bundle narrows the page.
	_, _, narrowed := pollCall(t, f.endpoint(t, f.plain[tokenWriter]), `{"name":"memory.changed","cursor":"0","arguments":{"bundle":"beta"}}`)
	require.Nil(t, narrowed.Error)
	require.NotEmpty(t, narrowed.Result.Events)
	for _, event := range narrowed.Result.Events {
		assert.Equal(t, "beta", event.Data["bundle"])
	}
	// A foreign bundle and an unknown one answer alike.
	for name, tc := range map[string]struct{ token, bundle string }{
		"a foreign bundle":  {restricted, "beta"},
		"an unknown bundle": {f.plain[tokenWriter], "ghost"},
	} {
		_, _, ans := pollCall(t, f.endpoint(t, tc.token), `{"name":"memory.changed","arguments":{"bundle":"`+tc.bundle+`"}}`)
		require.NotNil(t, ans.Error, name)
		assert.Equal(t, codeForbidden, ans.Error.Code, name)
		assert.Equal(t, "Forbidden", ans.Error.Message, name)
	}
}

// events/poll is refused as the extension's table says: an unknown event name is
// NotFound, a cursor that is not the feed's is InvalidParams, and a token
// without the read scope is Forbidden.
func TestEventsPollRefusesAsTheExtensionSays(t *testing.T) {
	f := newFixture(t)
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "writer-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	for _, tc := range []struct {
		name, token, params string
		code                int
		message             string
		data                map[string]any
	}{
		{"an unknown event name", f.plain[tokenReader], `{"name":"email.received"}`, codeNotFound, "NotFound", map[string]any{"kind": "event"}},
		{"a cursor of words", f.plain[tokenReader], `{"name":"memory.changed","cursor":"head"}`, -32602, "InvalidParams", nil},
		{"a negative cursor", f.plain[tokenReader], `{"name":"memory.changed","cursor":"-1"}`, -32602, "InvalidParams", nil},
		{"digits and a letter", f.plain[tokenReader], `{"name":"memory.changed","cursor":"12x"}`, -32602, "InvalidParams", nil},
		{"no read scope", writeOnly, `{"name":"memory.changed","cursor":"0"}`, codeForbidden, "Forbidden", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, ans := pollCall(t, f.endpoint(t, tc.token), tc.params)
			require.NotNil(t, ans.Error, "refused")
			assert.Equal(t, tc.code, ans.Error.Code)
			assert.Equal(t, tc.message, ans.Error.Message)
			if tc.data != nil {
				assert.Equal(t, tc.data, ans.Error.Data)
			}
			assert.Empty(t, ans.Result.Events, "no page beside an error")
		})
	}
	// A cursor of another JSON type is the transport's own refusal, with its message.
	_, _, typed := pollCall(t, f.endpoint(t, f.plain[tokenReader]), `{"name":"memory.changed","cursor":0}`)
	require.NotNil(t, typed.Error)
	assert.Equal(t, -32602, typed.Error.Code)
	// A request with no name at all reaches the handler over stdio alone: over
	// HTTP the name header is checked first. So it is called as stdio would, with
	// the server's fixed token.
	f.srv.mu.Lock()
	f.srv.fixed = f.token(t, tokenReader)
	f.srv.mu.Unlock()
	_, err = f.srv.poll(t.Context(), &eventsPollParams{})
	assert.EqualError(t, err, "NotFound")
}

// events/poll over HTTP carries the event's name in Mcp-Name: a header that is
// missing or names another event is HTTP 400 with HeaderMismatch, and the name
// in the transport's Base64 sentinel is the name.
func TestEventsPollChecksTheNameHeader(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	body := revisionBody(t, 7, methodPoll, `{"name":"memory.changed","cursor":null}`)
	for _, tc := range []struct {
		name, header string
		refused      bool
	}{
		{"the name", EventMemoryChanged, false},
		{"the name in the sentinel", "=?base64?" + base64.StdEncoding.EncodeToString([]byte(EventMemoryChanged)) + "?=", false},
		{"another name", "email.received", true},
		{"the method's name", methodPoll, true},
		{"a sentinel that does not decode", "=?base64?%%%%?=", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, raw := e.post(methodPoll, body, map[string]string{headerName: tc.header})
			if !tc.refused {
				require.Equal(t, http.StatusOK, status, raw)
				assert.Contains(t, raw, `"resultType":"complete"`, raw)
				return
			}
			assert.Equal(t, http.StatusBadRequest, status, raw)
			var env struct {
				ID    int `json:"id"`
				Error struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal([]byte(raw), &env), raw)
			assert.Equal(t, codeHeaderMismatch, env.Error.Code, raw)
			assert.Equal(t, 7, env.ID, "the request's id")
		})
	}

	// A raw request, as a client sends it.
	post := func(payload string, headers map[string]string) (int, string) {
		req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", revision)
		req.Header.Set("Authorization", "Bearer "+e.token)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		return e.do(req)
	}
	// No Mcp-Name at all: refused the same with the method in its header, and
	// without it — then the body names the method.
	for _, headers := range []map[string]string{{headerMethod: methodPoll}, {}} {
		status, raw := post(string(body), headers)
		assert.Equal(t, http.StatusBadRequest, status, raw)
		assert.Contains(t, raw, `-32020`, raw)
	}
	// A body that is not a request is the transport's to refuse, in its own words.
	_, raw := post("not json", map[string]string{headerMethod: methodPoll})
	assert.NotContains(t, raw, "HeaderMismatch", raw)
}
