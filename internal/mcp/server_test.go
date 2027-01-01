package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
	"github.com/svetlovtech/capsa/okf"
)

// revision is the protocol revision the tests speak.
const revision = "2026-07-28"

// testClient is the client of every request the tests send to their own server, under a bound of a
// minute: a handler that takes the request and never answers fails its test inside the minute, by
// name, where the suite's timeout would end the binary naming no test. A stream (events/stream) is
// held under the same bound, and a frame is waited for under frameWait; a stream the bound cuts —
// one the server did not close — fails the test that reads its end by the client's error, and never
// passes as a stream the server closed.
var testClient = &http.Client{Timeout: time.Minute}

type fixture struct {
	srv *Server
	svc *service.Service
	// repo is the store the service holds, for a row a test seeds behind the service's back.
	repo store.Store
	// plain is a plaintext token per scope profile, minted by newFixture.
	plain map[string]string
	// wake is the change feed's wake: the repository pings it after a write,
	// and the event streams read the feed on it, as the server wires them.
	wake *feedsignal.Signal
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := teststore.Store(t)
	svc := service.New(repo, embedtest.NewFake(store.VectorDim), slog.New(slog.DiscardHandler), service.Config{})
	f := &fixture{svc: svc, repo: repo, plain: map[string]string{}, wake: feedsignal.New()}
	repo.SetWake(f.wake)
	f.srv = New(svc, &Options{Version: testVersion, Wake: f.wake})
	for name, scopes := range map[string][]string{
		tokenReader: {store.ScopeRead},
		tokenWriter: {store.ScopeRead, store.ScopeWrite},
		tokenAdmin:  {store.ScopeRead, store.ScopeWrite, store.ScopeAdmin},
	} {
		plain, _, err := svc.Tokens().CreateToken(t.Context(), testCompany, name, scopes, nil)
		require.NoError(t, err)
		f.plain[name] = plain
	}
	return f
}

// token authenticates a minted token by its profile name.
func (f *fixture) token(t *testing.T, name string) *store.Token {
	t.Helper()
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.plain[name])
	require.NoError(t, err)
	return tok
}

// put stores a concept through the service, as an agent's memory_store would.
func (f *fixture) put(t *testing.T, slug, path, content string) {
	t.Helper()
	_, _, err := f.svc.PutConcept(t.Context(), f.token(t, tokenWriter), slug, path, content)
	require.NoError(t, err)
}

// http starts the endpoint on a real server: the tests speak the revision
// over HTTP as a client does, with the headers it requires.
type endpoint struct {
	t     *testing.T
	url   string
	token string
}

func (f *fixture) endpoint(t *testing.T, token string) *endpoint {
	t.Helper()
	return &endpoint{t: t, url: served(t, f.srv), token: token}
}

// served is the /mcp URL of srv on a real server, closed with the test.
func served(t *testing.T, srv *Server) string {
	t.Helper()
	server := httptest.NewServer(srv.Handler())
	t.Cleanup(server.Close)
	return server.URL + "/mcp"
}

// request is one JSON-RPC request, sent the way the revision asks: the
// version and the method in headers and in _meta. params is a JSON object
// ("" for none); the _meta goes beside its fields.
func (e *endpoint) request(method, params string) (status int, body string) {
	e.t.Helper()
	fields := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    revision,
			"io.modelcontextprotocol/clientInfo":         map[string]string{keyName: testVersion, keyVersion: "0"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	if params != "" {
		require.NoError(e.t, json.Unmarshal([]byte(params), &fields), params)
	}
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": fields})
	require.NoError(e.t, err)
	return e.post(method, payload, nil)
}

// post sends a raw body with the headers a client of the revision sends.
func (e *endpoint) post(method string, body []byte, extra map[string]string) (status int, raw string) {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(string(body)))
	require.NoError(e.t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", revision)
	// Mcp-Name is the method's target: a tool's name for tools/call, the
	// method itself otherwise.
	req.Header.Set("Mcp-Method", method)
	var probe struct {
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &probe)
	if probe.Params.Name != "" {
		req.Header.Set("Mcp-Name", probe.Params.Name)
	} else {
		req.Header.Set("Mcp-Name", method)
	}
	if e.token != "" {
		req.Header.Set("Authorization", "Bearer "+e.token)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	return e.do(req)
}

func (e *endpoint) do(req *http.Request) (status int, body string) {
	e.t.Helper()
	resp, err := testClient.Do(req)
	require.NoError(e.t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(e.t, err)
	require.NoError(e.t, resp.Body.Close())
	return resp.StatusCode, string(raw)
}

// envelope is a decoded JSON-RPC response.
type envelope struct {
	Result struct {
		ResultType        string           `json:"resultType"`
		TTLMs             int              `json:"ttlMs"`
		CacheScope        string           `json:"cacheScope"`
		Tools             []listedTool     `json:"tools"`
		Content           []map[string]any `json:"content"`
		StructuredContent json.RawMessage  `json:"structuredContent"`
		IsError           bool             `json:"isError"`
		SupportedVersions []string         `json:"supportedVersions"`
		Instructions      string           `json:"instructions"`
		Meta              map[string]any   `json:"_meta"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type listedTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	Annotations  map[string]any `json:"annotations"`
	InputSchema  map[string]any `json:"inputSchema"`
	OutputSchema map[string]any `json:"outputSchema"`
}

// rpc sends one request and returns the HTTP status and the decoded answer.
func (e *endpoint) rpc(method, params string) (int, envelope) {
	e.t.Helper()
	status, raw := e.request(method, params)
	var env envelope
	require.NoError(e.t, json.Unmarshal([]byte(raw), &env), raw)
	return status, env
}

// call runs a tool and returns its answer: the decoded envelope and the text
// of its first content — what OpenCode's Code Mode hands the model's code.
func (e *endpoint) call(name, args string) (env envelope, text string) {
	e.t.Helper()
	_, env = e.rpc("tools/call", `{"name":"`+name+`","arguments":`+args+`}`)
	if len(env.Result.Content) > 0 {
		text, _ = env.Result.Content[0]["text"].(string)
	}
	return env, text
}

// must calls a tool that must succeed and returns its object, read from the
// text the way a client does: JSON.parse.
func (e *endpoint) must(name, args string) map[string]any {
	e.t.Helper()
	env, text := e.call(name, args)
	require.False(e.t, env.Result.IsError, "%s failed: %s", name, text)
	return mustJSON(e.t, text)
}

// fails calls a tool that must answer with an error and returns its text.
func (e *endpoint) fails(name, args string) string {
	e.t.Helper()
	env, text := e.call(name, args)
	require.True(e.t, env.Result.IsError, "%s should have failed, got: %s", name, text)
	return text
}

// bare are the argument names that need no description: the name is the
// description, and a catalog a model reads on every turn pays for every byte.
var bare = map[string]bool{
	keyBundle: true, keyPath: true, keyName: true, keyTitle: true, keyDescription: true, "body": true, keyContent: true,
	"reason": true, "superseded_by": true, keyStatus: true, "action": true, "include_deprecated": true,
	"section": true, "version": true, "path_prefix": true, "stale": true, "items": true,
	"to":   true,               // the new path of a move, as path names the old one
	"keep": true, "drop": true, // the two paths of a merge: the one kept and the one dropped
}

// readTools are the tools a host may auto-approve.
var readTools = map[string]bool{
	toolMemorySearch: true, toolMemoryContext: true, toolMemoryRead: true, toolMemoryGet: true, toolFile: true, toolMemoryLinks: true, toolMemoryList: true, toolMemoryMap: true,
	toolMemoryChanges: true, toolMemoryDigest: true, toolMemoryDiff: true, toolTaskList: true, toolMemoryWhoami: true, toolMemoryStart: true,
}

// A token sees exactly the tools its scopes allow, in the registration order, each
// with an output schema and the annotations a host auto-approves reads on.
func TestToolsListPerScope(t *testing.T) {
	f := newFixture(t)
	for profile, want := range map[string][]string{
		tokenReader: {toolMemorySearch, toolMemoryContext, toolMemoryRead, toolMemoryGet, toolFile, toolMemoryLinks, toolMemoryList, toolMemoryMap, toolMemoryChanges, toolMemoryDigest, toolMemoryDiff, toolOKFLint, toolMemoryHealth, toolTaskList, toolMemoryWhoami, toolMemoryStart},
		tokenWriter: {toolMemorySearch, toolMemoryContext, toolMemoryRead, toolMemoryGet, toolFile, toolMemoryLinks, toolMemoryList, toolMemoryMap, toolMemoryChanges, toolMemoryDigest, toolMemoryDiff, toolMemoryEdit, toolMemoryStore, toolAttach, toolMemoryDeprecate, toolMemoryMove, toolMemoryMerge, toolMemoryRestore,
			toolOKFLint, toolMemoryHealth, toolTaskList, toolTaskClaim, toolTaskCreate, toolTaskUpdate, toolTaskNote, toolMemoryWhoami, toolMemoryStart},
		tokenAdmin: {toolMemorySearch, toolMemoryContext, toolMemoryRead, toolMemoryGet, toolFile, toolMemoryLinks, toolMemoryList, toolMemoryMap, toolMemoryChanges, toolMemoryDigest, toolMemoryDiff, toolMemoryEdit, toolMemoryStore, toolAttach, toolMemoryDeprecate, toolMemoryMove, toolMemoryMerge, toolMemoryRestore,
			toolOKFLint, toolMemoryHealth, toolTaskList, toolTaskClaim, toolTaskCreate, toolTaskUpdate, toolTaskNote, toolMemoryWhoami, toolMemoryStart},
	} {
		t.Run(profile, func(t *testing.T) {
			e := f.endpoint(t, f.plain[profile])
			status, env := e.rpc("tools/list", "")
			require.Equal(t, http.StatusOK, status)
			assert.Equal(t, "complete", env.Result.ResultType)
			assert.Equal(t, "private", env.Result.CacheScope, "one token's view: never public")
			names := make([]string, 0, len(env.Result.Tools))
			for _, tool := range env.Result.Tools {
				names = append(names, tool.Name)
				assert.Equal(t, "object", tool.OutputSchema[keyType], "%s carries an output schema", tool.Name)
				// The derived schema without its validation-only keys: a
				// reader needs the properties and their types, nothing else.
				assert.NotContains(t, tool.OutputSchema, "additionalProperties", "%s's output schema carries no validation-only key", tool.Name)
				assert.NotContains(t, tool.OutputSchema, "required", tool.Name)
				// Open world on memory_attach alone: its file comes from outside.
				assert.Equal(t, tool.Name == toolAttach, tool.Annotations["openWorldHint"], "%s: open-world on memory_attach alone", tool.Name)
				if readTools[tool.Name] {
					assert.NotContains(t, tool.Annotations, "destructiveHint", "%s is a read: the write hints are not meaningful and not sent", tool.Name)
				}
				assert.Equal(t, false, tool.InputSchema["additionalProperties"], "%s refuses unknown arguments", tool.Name)
				assert.Less(t, len(strings.Fields(tool.Description)), 51, "%s's description is within 50 words", tool.Name)
				assert.Equal(t, readTools[tool.Name], tool.Annotations["readOnlyHint"] == true, "%s: readOnlyHint on every read tool and only those", tool.Name)
				if !readTools[tool.Name] {
					assert.Contains(t, tool.Annotations, "destructiveHint", "%s says whether it is destructive", tool.Name)
				}
			}
			assert.Equal(t, want, names)
			// The same list twice: deterministic.
			_, again := e.rpc("tools/list", "")
			assert.Equal(t, env.Result.Tools, again.Result.Tools)
		})
	}
}

// A tool the token's scopes leave out is refused when called by name, and
// the refusal names the scope — not "unknown tool".
func TestUnlistedToolIsRefused(t *testing.T) {
	f := newFixture(t)
	reader := f.endpoint(t, f.plain[tokenReader])
	assert.Contains(t, reader.fails(toolMemoryStore, `{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n"}`), `this token (reader) has no "write" scope`)
	assert.Contains(t, reader.fails(toolTaskCreate, `{"bundle":"ops","path":"tasks/x","title":"t"}`), `no "write" scope`)
	// A tool that does not exist is the SDK's protocol error, as everywhere.
	status, unknown := reader.rpc("tools/call", `{"name":"no_such_tool","arguments":{}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")
	// The handler refuses a context without a token itself, whatever the
	// listing says of the tool.
	_, res := f.srv.require(t.Context(), store.ScopeRead)
	assert.Equal(t, "Error: no token in context", res.Content[0].(*gomcp.TextContent).Text)
}

// schemaOf is the input schema of one of the Tasks plugin's tools, as text: the plugin's package holds
// the schemas, and the door reads them from the tool.
func schemaOf(name string) string {
	for _, tool := range taskTools() {
		if tool.Name == name {
			raw, _ := tool.InputSchema.(json.RawMessage)
			return string(raw)
		}
	}
	return ""
}

// Every input schema is a closed object with its properties described, and
// the wired and the pending ones parse.
func TestSchemas(t *testing.T) {
	for name, schema := range map[string]string{
		"search": searchSchema, "get": getSchema, "list": listSchema, keyPut: putSchema,
		"deprecate": deprecateSchema, "whoami": whoamiSchema, "edit": editSchema, "lint": lintSchema,
		toolTaskCreate: schemaOf(toolTaskCreate), toolTaskList: schemaOf(toolTaskList), toolTaskClaim: schemaOf(toolTaskClaim), toolTaskUpdate: schemaOf(toolTaskUpdate), toolTaskNote: schemaOf(toolTaskNote),
		"changes": changesSchema, "move": moveSchema, "merge": mergeSchema,
	} {
		t.Run(name, func(t *testing.T) {
			var s map[string]any
			require.NoError(t, json.Unmarshal([]byte(schema), &s), schema)
			assert.Equal(t, "object", s[keyType])
			assert.Equal(t, false, s["additionalProperties"])
			// A property is described unless its name already says it.
			for prop, def := range s["properties"].(map[string]any) {
				if bare[prop] {
					continue
				}
				assert.NotEmpty(t, def.(map[string]any)[keyDescription], "property %s is described", prop)
			}
			if required, ok := s["required"].([]any); ok {
				for _, req := range required {
					assert.Contains(t, s["properties"], req)
				}
			}
			// Every schema that takes arguments says what it needs: a
			// required list, or anyOf — unless every argument is optional
			// by design, as the feed's are.
			if _, ok := s["anyOf"]; !ok && name != "changes" && len(s["properties"].(map[string]any)) > 0 {
				assert.NotEmpty(t, s["required"])
			}
		})
	}
	// expected_version means one thing on every write: memory_store takes the
	// three states (0 creates only); a deprecation or an edit of what does
	// not exist makes no sense, so theirs starts at 1.
	for name, schema := range map[string]string{keyPut: putSchema, "deprecate": deprecateSchema, "edit": editSchema, "move": moveSchema, "merge": mergeSchema} {
		var s map[string]any
		require.NoError(t, json.Unmarshal([]byte(schema), &s), name)
		prop := s["properties"].(map[string]any)[fieldExpectedVersion].(map[string]any)
		assert.Equal(t, "integer", prop[keyType], name)
		assert.NotEmpty(t, prop[keyDescription], name)
		minimum := 1
		if name == keyPut {
			minimum = 0
		}
		assert.EqualValues(t, minimum, prop["minimum"], name)
	}
	assert.Contains(t, putSchema, strings.TrimPrefix(expectedVersion, ","), "the put's property is the pinned one")
	// A write takes no citation: the properties of the two writes and of
	// task_create, whole.
	for tool, c := range map[string]struct {
		schema string
		want   []string
	}{
		keyPut:         {putSchema, []string{keyBundle, keyContent, fieldExpectedVersion, "items", keyPath}},
		"edit":         {editSchema, []string{"all", "append", keyBundle, "clear", keyContent, "delete", fieldExpectedVersion, "find", "items", "move", keyPath, "rename", "replace_with", "section", "set", "under"}},
		toolTaskCreate: {schemaOf(toolTaskCreate), []string{"assign", "body", keyBundle, "depends_on", keyDescription, keyPath, keyTitle}}, // no citation, and the addressee since the task carries one
	} {
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		require.NoError(t, json.Unmarshal([]byte(c.schema), &schema), tool)
		assert.Equal(t, c.want, keysOf(schema.Properties), tool)
	}
	assert.Equal(t, toolMemoryEdit, editTool.Name)
	assert.JSONEq(t, editSchema, string(editTool.InputSchema.(json.RawMessage)))
	assert.Equal(t, toolMemoryChanges, changesTool.Name)
	assert.JSONEq(t, changesSchema, string(changesTool.InputSchema.(json.RawMessage)))
	assert.True(t, changesTool.Annotations.ReadOnlyHint)
	var feed map[string]any
	require.NoError(t, json.Unmarshal([]byte(changesSchema), &feed))
	assert.ElementsMatch(t, []string{"since", "since_time", "cursor", keyLimit, keyBundle, keyPath}, keysOf(feed["properties"].(map[string]any)))
	assert.Empty(t, feed["required"], "every argument is optional: the newest changes by default")
}

// TestEditFindNamesItsSection holds memory_edit's find to the section it edits:
// the substitute replaces inside the section the schema's section property
// names, and the description must say so — a reader who takes find as needing
// no section makes the call the service refuses.
func TestEditFindNamesItsSection(t *testing.T) {
	var s struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(editTool.InputSchema.(json.RawMessage), &s), "memory_edit's schema parses")
	find, ok := s.Properties["find"]
	require.True(t, ok, "memory_edit's schema has find")
	assert.Contains(t, find.Description, "named by section", "find's description names the section it replaces inside")
	assert.NotContains(t, find.Description, "alone", "find's description leaves nothing that reads as no section needed")
	// The section is a requirement, not a place: the words that make it one are there, and no wording that
	// permits a section-less edit stands (a reader took «alone» as exactly that).
	assert.Contains(t, find.Description, "and a section", "find's description takes the section with replace_with")
	for _, optional := range []string{"if provided", "otherwise", "optional", "without a section"} {
		assert.NotContains(t, find.Description, optional, "find's description permits no section-less edit")
	}
}

const conceptFile = "---\ntype: Host\ntitle: contabo-main\n---\n# contabo-main\n\nПорт 8115 занят сервисом runet-ip, контейнер backend_runet_ip.\n"

// longFile is a concept whose body is n lines of prose, a few bytes each.
func longFile(n int) string {
	var b strings.Builder
	b.WriteString("---\ntype: Note\ntitle: long\n---\n# Long\n\n")
	for i := range n {
		b.WriteString("Линия ")
		b.WriteRune(rune('a' + i%26))
		b.WriteString(" with \"quotes\" & <marks> to grow the JSON encoding.\n")
	}
	return b.String()
}

func TestMemoryTools(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])

	put := e.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/contabo-main","content":`+js(conceptFile)+`}`)
	assert.Equal(t, true, put["created"])
	assert.Equal(t, "hosts/contabo-main", put[keyPath])
	assert.EqualValues(t, 1, put[keyVersion])
	assert.Equal(t, statusStable, put[keyStatus])
	// Unchanged content is a no-op: the same answer, created false.
	again := e.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/contabo-main","content":`+js(conceptFile)+`}`)
	assert.Equal(t, false, again["created"])
	assert.Equal(t, put[keyVersion], again[keyVersion])

	// The keys the default leaves out are asked by fields (the five of the default are
	// TestSearchAnswersListing's): the hit carries every one of them when named.
	search := e.must(toolMemorySearch, `{"query":"какой порт у runet-ip","bundle":"ops","limit":3,"fields":["bundle","path","type","title","status","trust_tier","heading","score","version"]}`)
	assert.Equal(t, "hybrid", search["mode"])
	assert.NotContains(t, search, "truncated", "a small answer is not cut")
	hits := search["hits"].([]any)
	require.Len(t, hits, 1)
	hit := hits[0].(map[string]any)
	assert.Equal(t, "hosts/contabo-main", hit[keyPath])
	for _, key := range []string{keyBundle, keyPath, keyType, keyTitle, keyStatus, "trust_tier", "heading", "score", keyVersion} {
		assert.Contains(t, hit, key, "a hit carries %s", key)
	}
	assert.NotContains(t, hit, fieldText, "the passage comes when fields names it")
	// One object, two serializations: the text is the compact JSON of
	// structuredContent — what OpenCode's Code Mode hands the model's code.
	env, text := e.call(toolMemorySearch, `{"query":"порт","bundle":"ops"}`)
	var structured map[string]any
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &structured))
	assert.Equal(t, structured, mustJSON(t, text))
	assert.NotContains(t, text, "\n", "compact: the text parses as the structured object")
	assert.Contains(t, text, `"mode":"hybrid"`)

	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"hosts/contabo-main"}`)
	assert.Equal(t, conceptFile, get["content"])
	assert.Equal(t, "Host", get[keyType])
	assert.Equal(t, false, get["truncated"])
	assert.NotContains(t, get, "next_offset")

	list := e.must(toolMemoryList, `{"bundle":"ops"}`)
	assert.Len(t, list["concepts"].([]any), 1)
	assert.NotContains(t, list, "next_cursor")

	dep := e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/contabo-main","superseded_by":"hosts/other"}`)
	assert.Equal(t, "deprecated", dep[keyStatus])
	assert.Equal(t, "/hosts/other.md", dep["superseded_by"])
	assert.EqualValues(t, 2, dep[keyVersion])

	who := e.must(toolMemoryWhoami, `{}`)
	assert.Equal(t, tokenWriter, who[keyName])
	assert.Equal(t, true, who["all_bundles"])
	assert.Equal(t, []any{opsBundle}, who["bundles"], "every bundle, as slugs")

	// A restricted token is shown slugs, which are what the tools take.
	f.put(t, "beta", "a", "---\ntype: Note\n---\nbeta\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	who = f.endpoint(t, restricted).must(toolMemoryWhoami, `{}`)
	assert.Equal(t, false, who["all_bundles"])
	assert.Equal(t, []any{opsBundle}, who["bundles"])

	// Service errors are isError answers: the text names the tool and the
	// cause, and never a transport failure.
	assert.Equal(t, "Error: memory_get: not found: ops/ghost; memory_search or memory_list shows the paths of ops", f.endpoint(t, f.plain[tokenReader]).fails(toolMemoryGet, `{"bundle":"ops","path":"ghost"}`))
	assert.Contains(t, e.fails(toolMemoryStore, `{"bundle":"ops","path":"bad","content":"---\ntitle: no type\n---\n"}`), "Error: memory_store: capsa: not a concept")
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"x","bundle":"ghost"}`), "Error: memory_search: capsa: bundle not found: ghost")
	// A foreign bundle reads as unknown: no difference between the two.
	assert.Contains(t, f.endpoint(t, restricted).fails(toolMemoryGet, `{"bundle":"beta","path":"a"}`), "bundle not found: beta")

	// The reader may not write; the writer may.
	reader := f.endpoint(t, f.plain[tokenReader])
	assert.Contains(t, reader.fails(toolMemoryStore, `{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n"}`), `this token (reader) has no "write" scope`)
}

// The configuration's groups decide what every token sees on top of its scopes: a disabled group's tool
// is absent from the catalog, and a call to it is answered as a call to an unknown tool.
// memory_whoami is every server's.
func TestToolGroups(t *testing.T) {
	f := newFixture(t)
	memory := []string{toolMemorySearch, toolMemoryContext, toolMemoryRead, toolMemoryGet, toolFile, toolMemoryLinks, toolMemoryList, toolMemoryMap, toolMemoryChanges, toolMemoryDigest, toolMemoryDiff, toolMemoryEdit, toolMemoryStore, toolAttach, toolMemoryDeprecate, toolMemoryMove, toolMemoryMerge, toolMemoryRestore, toolMemoryWhoami, toolMemoryStart}
	for name, c := range map[string]struct {
		env  string
		want []string
	}{
		"memory only":    {groupMemory, memory},
		groupsMemoryLint: {" lint,memory ", append(slices.Clone(memory[:18:18]), toolOKFLint, toolMemoryHealth, toolMemoryWhoami, toolMemoryStart)},
		groupCore:        {groupCore, []string{toolMemorySearch, toolMemoryGet, toolMemoryLinks, toolMemoryEdit, toolMemoryStore, toolMemoryWhoami}},
		GroupTasks: {GroupTasks, []string{toolMemorySearch, toolMemoryContext, toolMemoryRead, toolMemoryGet, toolFile, toolMemoryLinks, toolMemoryList, toolMemoryMap, toolMemoryChanges, toolMemoryDigest, toolMemoryDiff, toolMemoryEdit, toolMemoryStore, toolAttach, toolMemoryDeprecate, toolMemoryMove, toolMemoryMerge, toolMemoryRestore,
			toolTaskList, toolTaskClaim, toolTaskCreate, toolTaskUpdate, toolTaskNote, toolMemoryWhoami, toolMemoryStart}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := New(f.svc, &Options{Version: testVersion, Groups: strings.Split(c.env, ",")})
			e := &endpoint{t: t, url: served(t, srv), token: f.plain[tokenAdmin]}
			assert.Equal(t, c.want, mustNames(t, e))
			// A disabled group's tool is an unknown tool on this server.
			for _, tool := range []string{toolOKFLint, toolMemoryHealth, toolTaskList} {
				if slices.Contains(c.want, tool) {
					continue
				}
				status, unknown := e.rpc("tools/call", `{"name":"`+tool+`","arguments":{}}`)
				assert.Equal(t, http.StatusBadRequest, status, tool)
				assert.Equal(t, -32602, unknown.Error.Code, tool)
				assert.Contains(t, unknown.Error.Message, "unknown tool", tool)
			}
			// The memory tools still answer.
			assert.Equal(t, tokenAdmin, e.must(toolMemoryWhoami, `{}`)[keyName])
		})
	}
	// Nothing given: every group, twenty-seven tools.
	assert.Len(t, mustNames(t, f.endpoint(t, f.plain[tokenAdmin])), 27)
	all, err := parseGroups("")
	require.NoError(t, err)
	assert.Equal(t, AllGroups, all)
	_, err = parseGroups("memory,notes")
	require.ErrorContains(t, err, `unknown tool group "notes"`)
	_, err = parseGroups("memory,skills")
	require.Error(t, err, "the group that left with Skills is an unknown one")
	require.ErrorContains(t, err, `unknown tool group "skills"`)
	assert.ErrorContains(t, err, "removed")
}

// mustNames lists the tools of a token's catalog.
func mustNames(t *testing.T, e *endpoint) []string {
	t.Helper()
	_, env := e.rpc("tools/list", "")
	names := make([]string, 0, len(env.Result.Tools))
	for _, tool := range env.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// A neighbour is named as the contract names it — path, title, type, kind, out — in the answer and in the output
// schema. memory_list pages through the service: a page of the limit, a cursor bound to its listing,
// no row twice and none left out — across more pages than one service page.
func TestListPagesThroughTheService(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for i := range 250 {
		f.put(t, opsBundle, "notes/n"+fmt.Sprintf("%03d", i), "---\ntype: Note\ntitle: n\n---\nNote.\n")
	}
	seen := map[string]bool{}
	pages := 0
	cursor := ""
	for {
		args := `{"bundle":"ops","prefix":"notes/"`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page := e.must(toolMemoryList, args+`}`)
		slim, _ := page["slim"].(bool)
		assert.Equal(t, len(page["concepts"].([]any)) > 50, slim, "a page of more than 50 rows, neither limit nor fields, is slim")
		for _, c := range summaries(t, page["concepts"]) {
			assert.False(t, seen[c.Path], "%s twice", c.Path)
			seen[c.Path] = true
		}
		pages++
		next, _ := page["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
		require.Less(t, pages, 10, "the pages end")
	}
	assert.Len(t, seen, 250, "every concept came through")
	assert.Equal(t, 3, pages, "the default page of 100, then 100, then 50")
	// The limit is honoured below the default, and a foreign listing's
	// cursor is refused.
	assert.Len(t, e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","limit":7}`)["concepts"].([]any), 7)
	assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"beta","cursor":`+js(cursor)+`}`), "another listing")
}

func TestNeighborsAreSnakeCase(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\ntitle: A\n---\n# A\n\nSee [B](/hosts/b.md) for the registry.\n")
	f.put(t, opsBundle, "hosts/b", "---\ntype: Host\ntitle: B\n---\n# B\n\nThe registry.\n")
	for path, out := range map[string]bool{"hosts/a": true, "hosts/b": false} {
		get := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)
		neighbors := get["neighbors"].([]any)
		require.Len(t, neighbors, 1, path)
		other := "hosts/b"
		if path == other {
			other = "hosts/a"
		}
		assert.Equal(t, map[string]any{keyPath: other, keyTitle: strings.ToUpper(other[len(other)-1:]), keyType: "Host", keyKind: "link", "out": out},
			neighbors[0], "out: the link leaves %s", path)
		for _, key := range []string{"Path", "Title", "Type", "Kind", "Out"} {
			assert.NotContains(t, neighbors[0], key)
		}
	}
	// The output schema says the same.
	_, env := e.rpc("tools/list", "")
	for _, tool := range env.Result.Tools {
		if tool.Name != toolMemoryGet {
			continue
		}
		items := tool.OutputSchema["properties"].(map[string]any)["neighbors"].(map[string]any)["items"].(map[string]any)
		assert.Equal(t, map[string]any{keyPath: map[string]any{keyType: "string"}, keyTitle: map[string]any{keyType: "string"},
			keyType: map[string]any{keyType: "string"}, keyKind: map[string]any{keyType: "string"}, "out": map[string]any{keyType: "boolean"}},
			items["properties"])
	}
	// A concept with no links carries no neighbours at all.
	f.put(t, opsBundle, "hosts/alone", "---\ntype: Host\ntitle: Alone\n---\n# Alone\n")
	assert.NotContains(t, e.must(toolMemoryGet, `{"bundle":"ops","path":"hosts/alone"}`), "neighbors")
}

func TestInputValidation(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for args, want := range map[string]string{
		`{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n","bunde":"typo"}`: "bunde",
		`{"bundle":"ops","path":"x"}`: "content",
		`{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n","limit":"ten"}`: "",
	} {
		text := e.fails(toolMemoryStore, args)
		if want != "" {
			assert.Contains(t, text, want, args)
		}
		assert.Contains(t, text, "validating", args)
	}
	assert.Contains(t, e.fails(toolMemorySearch, `{"query":"x","limit":999}`), keyLimit)
	assert.Contains(t, e.fails(toolTaskClaim, `{"bundle":"ops"}`), "give path (this task) or next:true")
	assert.Contains(t, e.fails(toolTaskUpdate, `{"bundle":"ops","path":"tasks/a","action":"delete"}`), "action")
	assert.Contains(t, e.fails(toolOKFLint, `{}`), keyBundle)
}

// `fields` projects each hit to the named keys; without it the answer is the hit's keys in the
// service's order, and a hit the budget cut still carries the keys it was asked for.
func TestSearchFields(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for i := range 8 {
		f.put(t, opsBundle, "notes/n"+pad(i), "---\ntype: Note\ntitle: n"+pad(i)+"\ndescription: note "+pad(i)+"\n---\n# n"+pad(i)+"\n\n"+strings.Repeat("Шаг "+pad(i)+" карты порта и реестра. ", 40)+"\n")
	}

	// Byte for byte: a hit view without a projection is the service's hit.
	h := service.Hit{Bundle: opsBundle, Path: "x", Type: typeNote, Title: "T", Description: "D", Status: statusStable, TrustTier: tierUnverified, Stale: true, Heading: "H", Text: "x", Score: 0.5, Version: 2}
	raw, err := json.Marshal(hitView{Hit: h})
	require.NoError(t, err)
	want, _ := json.Marshal(h)
	assert.JSONEq(t, string(want), string(raw))
	assert.Equal(t, string(want), string(raw), "the same bytes, the same order")
	// Zero values stay as the service's type keeps them: a false, a zero.
	zero := service.Hit{Bundle: opsBundle, Path: "x", Status: statusStable}
	raw, _ = json.Marshal(hitView{Hit: zero})
	svcRaw, _ := json.Marshal(zero)
	assert.Equal(t, string(svcRaw), string(raw))
	assert.Contains(t, string(raw), `"stale":false`)

	// Every key named is the whole hit; named none is the listing (TestSearchAnswersListing).
	every := `,"fields":["` + strings.Join(hitKeys, `","`) + `"]`
	full := e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","limit":8`+every+`}`)
	fullText := compact(t, full)
	require.Len(t, full["hits"].([]any), 8)
	assert.Contains(t, fullText, `"description":"note 000"`, "every key by default")
	// A hit on the wire is the service's hit, every key and value: the SDK encodes the object itself
	// (its keys sorted). The one key more is bytes: asked for by name, written from the tool's own shape —
	// the service's type encodes the size never.
	env2, rawAnswer := e.call(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","limit":1`+every+`}`)
	var first struct {
		Hits []json.RawMessage `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(env2.Result.StructuredContent, &first), rawAnswer)
	require.NotEmpty(t, first.Hits)
	var hit service.Hit
	require.NoError(t, json.Unmarshal(first.Hits[0], &hit))
	again, _ := json.Marshal(hit)
	var onWire map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(first.Hits[0], &onWire))
	var size int
	require.NoError(t, json.Unmarshal(onWire["bytes"], &size), "bytes is named, and it is on the wire")
	assert.Positive(t, size)
	delete(onWire, "bytes")
	rest, _ := json.Marshal(onWire)
	assert.JSONEq(t, string(again), string(rest), "every key, as the service's type encodes it")

	thin := e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","limit":8,"fields":["path","score"]}`)
	thinText := compact(t, thin)
	for _, hit := range thin["hits"].([]any) {
		assert.Len(t, hit.(map[string]any), 2, "path and score only: %v", hit)
		assert.Contains(t, hit, keyPath)
		assert.Contains(t, hit, "score")
	}
	ratio := float64(len(thinText)) / float64(len(fullText))
	t.Logf("memory_search, 8 hits: every key %d bytes; path+score %d bytes (%.1f%%)", len(fullText), len(thinText), 100*ratio)
	assert.Less(t, ratio, 0.1, "under a tenth of the full answer")
	// The paths are the same, in the same order: the projection is a view.
	for i, hit := range thin["hits"].([]any) {
		assert.Equal(t, full["hits"].([]any)[i].(map[string]any)[keyPath], hit.(map[string]any)[keyPath])
	}
	// A projected hit on the wire: the named keys and nothing else.
	_, thinRaw := e.call(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","limit":1,"fields":["score","path"]}`)
	var projected struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(env2.Result.StructuredContent, &projected), thinRaw)
	_ = projected

	// The schema refuses what is not a key, a duplicate, and nothing.
	for args, want := range map[string]string{
		`"fields":["colour"]`:      keyFields,
		`"fields":["path","path"]`: keyFields,
		`"fields":[]`:              keyFields,
	} {
		assert.Contains(t, e.fails(toolMemorySearch, `{"query":"x","bundle":"ops",`+args+`}`), want, args)
	}
	// The output schema stays the full hit — and opened, the mark of a document the answer holds.
	_, env := e.rpc("tools/list", "")
	for _, tool := range env.Result.Tools {
		if tool.Name == toolMemorySearch {
			items := tool.OutputSchema["properties"].(map[string]any)["hits"].(map[string]any)["items"].(map[string]any)
			assert.Len(t, items["properties"], len(hitKeys)+1, "every key of a hit, and opened")
			assert.Contains(t, items["properties"], "opened")
			assert.NotContains(t, items, "required")
		}
	}

	// A hit cut by the budget keeps the keys it was asked for.
	tight := New(f.svc, &Options{Version: testVersion, MaxResultBytes: 900})
	te := &endpoint{t: t, url: served(t, tight), token: f.plain[tokenReader]}
	cut := te.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","limit":8,"fields":["path","text"]}`)
	assert.Equal(t, true, cut["truncated"])
	assert.LessOrEqual(t, len(compact(t, cut)), 900)
	for _, hit := range cut["hits"].([]any) {
		assert.Contains(t, hit, keyPath)
		assert.Contains(t, hit, "text")
	}
	assert.NotEmpty(t, cut["hits"].([]any))
	// With fewer bytes per hit, more hits fit than with every key.
	fullCut := te.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops","limit":8}`)
	t.Logf("memory_search under a 900-byte budget, 8 hits asked: the listing %d hits (%d B, truncated %v); path+text %d hits (%d B)",
		len(fullCut["hits"].([]any)), len(compact(t, fullCut)), fullCut["truncated"] == true, len(cut["hits"].([]any)), len(compact(t, cut)))
	assert.LessOrEqual(t, len(fullCut["hits"].([]any)), len(cut["hits"].([]any)), "a projection lets more hits fit the budget")
}

// memory_list takes the same fields: a page of described rows is 31 KB, as much as the byte budget;
// path and title is a sixth of it. The cursor does not depend on the projection. The default page —
// neither limit nor fields — of more than 50 rows is slim, and the answer says so.
func TestListFields(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for i := range 100 {
		f.put(t, opsBundle, "services/svc"+pad(i), "---\ntype: Service\ntitle: Service "+pad(i)+"\ndescription: The service "+pad(i)+" keeps the registry of every deployed instance of its shard and reconciles it once a minute.\n---\n# Service\n\nBody.\n")
	}
	full := e.must(toolMemoryList, `{"bundle":"ops","limit":100}`)
	require.Len(t, full["concepts"].([]any), 100)
	assert.NotContains(t, full, "slim", "a page asked for by limit carries the whole row")
	assert.Contains(t, compact(t, full["concepts"].([]any)[0]), `"bundle_id":"`, "every key with a limit")
	slim := e.must(toolMemoryList, `{"bundle":"ops"}`)
	require.Len(t, slim["concepts"].([]any), 100)
	assert.Equal(t, true, slim["slim"], "the default page names its projection")
	for _, row := range slim["concepts"].([]any) {
		assert.Len(t, row.(map[string]any), 5, "path, type, title, status and version only: %v", row)
		assert.Contains(t, row.(map[string]any), keyPath)
		assert.NotContains(t, row.(map[string]any), keyDescription)
	}
	// The keys the slim page leaves out come back by fields, named.
	late := e.must(toolMemoryList, `{"bundle":"ops","fields":["path","description","updated_at","bundle_id"]}`)
	require.Len(t, late["concepts"].([]any), 100)
	assert.NotContains(t, late, "slim", "fields is a projection of the caller's, never slim")
	for _, key := range []string{keyDescription, "updated_at", "bundle_id"} {
		assert.Contains(t, late["concepts"].([]any)[0].(map[string]any), key)
	}
	thin := e.must(toolMemoryList, `{"bundle":"ops","fields":["path","title"]}`)
	require.Len(t, thin["concepts"].([]any), 100)
	for _, row := range thin["concepts"].([]any) {
		assert.Len(t, row, 2, "path and title only: %v", row)
	}
	ratio := float64(len(compact(t, thin))) / float64(len(compact(t, full)))
	t.Logf("memory_list, 100 rows: every key %d bytes; slim %d bytes; path+title %d bytes (%.1f%%)", len(compact(t, full)), len(compact(t, slim)), len(compact(t, thin)), 100*ratio)
	assert.Less(t, ratio, 0.2, "a sixth of the full page")
	assert.Less(t, len(compact(t, slim)), len(compact(t, full))/2, "the slim default page is under half of the whole one")
	assert.NotContains(t, thin, "next_cursor", "a whole page, either way")
	assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"ops","fields":["colour"]}`), keyFields)
	assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"ops","fields":[]}`), keyFields)
	// With a budget the whole rows do not fit and the page is cut; the
	// default page, slim, fits — and a projection does.
	tight := New(f.svc, &Options{Version: testVersion, MaxResultBytes: 20000})
	te := &endpoint{t: t, url: served(t, tight), token: f.plain[tokenReader]}
	cut := te.must(toolMemoryList, `{"bundle":"ops","limit":100}`)
	assert.Contains(t, cut, "next_cursor", "cut by the budget: a cursor follows")
	assert.Less(t, len(cut["concepts"].([]any)), 100)
	fits := te.must(toolMemoryList, `{"bundle":"ops"}`)
	assert.Len(t, fits["concepts"].([]any), 100, "slim, the page fits the budget")
	assert.Equal(t, true, fits["slim"])
	assert.NotContains(t, fits, "next_cursor", "a whole page, slim")
	assert.NotContains(t, te.must(toolMemoryList, `{"bundle":"ops","fields":["path","title"]}`), "next_cursor", "projected, the page fits")
}

// A page says slim exactly when it has more than 50 rows and was asked for by neither limit nor
// fields: the last page of a listing carries the whole row, and so does a listing of exactly 50.
func TestListSlimFollowsTheRowCount(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for i := range 120 {
		f.put(t, opsBundle, "notes/n"+pad(i), "---\ntype: Note\ntitle: n\n---\nNote.\n")
	}
	for i := range 50 {
		f.put(t, opsBundle, "half/h"+pad(i), "---\ntype: Note\ntitle: h\n---\nNote.\n")
	}
	first := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/"}`)
	assert.Len(t, first["concepts"].([]any), 100)
	assert.Equal(t, true, first["slim"], "100 rows, neither limit nor fields")
	last := e.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/","cursor":`+js(first["next_cursor"].(string))+`}`)
	assert.Len(t, last["concepts"].([]any), 20)
	assert.NotContains(t, last, "slim", "20 rows: the whole row")
	assert.Contains(t, compact(t, last["concepts"].([]any)[0]), `"bundle_id":"`, "every key on a short page")
	exact := e.must(toolMemoryList, `{"bundle":"ops","prefix":"half/"}`)
	assert.Len(t, exact["concepts"].([]any), 50)
	assert.NotContains(t, exact, "slim", "50 rows: more than 50 is slim, 50 is not")
	assert.Len(t, exact["concepts"].([]any)[0].(map[string]any), 8, "the whole row")
	// A limit names the page: whole rows, however many.
	many := e.must(toolMemoryList, `{"bundle":"ops","limit":51}`)
	assert.Len(t, many["concepts"].([]any), 51)
	assert.NotContains(t, many, "slim", "limit: the whole row")
}

// An answer never exceeds the budget: a long file comes back as a window with next_offset, the chunks
// of a search are shortened with a marker, and a listing is a page with a cursor.
func TestByteBudget(t *testing.T) {
	f := newFixture(t)
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 700})
	e := f.endpoint(t, f.plain[tokenReader])
	content := longFile(120)
	f.put(t, opsBundle, "notes/long", content)

	var whole strings.Builder
	offset, windows := 0, 0
	for range 100 {
		windows++
		get := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/long","offset":`+itoa(offset)+`}`)
		part := get["content"].(string)
		assert.True(t, utf8.ValidString(part), "a window never splits a character")
		assert.LessOrEqual(e.t, len(compact(t, get)), 700, "the answer is within the budget")
		whole.WriteString(part)
		if get["truncated"] != true {
			assert.NotContains(t, get, "next_offset")
			break
		}
		assert.EqualValues(t, len(content), get["content_bytes"])
		offset = int(get["next_offset"].(float64))
		assert.Positive(t, offset)
	}
	assert.Equal(t, content, whole.String(), "the windows, end to end, are the file")
	assert.Greater(t, windows, 15, "a window is the budget minus the concept's own fields")
	assert.Equal(t, "Error: memory_get: offset 100000 is past the end of the file ("+itoa(len(content))+" bytes)",
		e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/long","offset":100000}`))
	// A caller's limit cuts a short file too, and says where to continue.
	short := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/long","limit":10}`)
	assert.Len(t, short["content"].(string), 10)
	assert.Equal(t, true, short["truncated"])
	assert.EqualValues(t, 10, short["next_offset"])

	for i := range 30 {
		f.put(t, opsBundle, "notes/page-"+pad(i), "---\ntype: Note\ntitle: p"+pad(i)+"\n---\n"+strings.Repeat("x", 60)+"\n")
	}
	seen := map[string]bool{}
	cursor := ""
	for range 40 {
		args := `{"bundle":"ops","prefix":"notes/page-","limit":500`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page := e.must(toolMemoryList, args+`}`)
		assert.LessOrEqual(e.t, len(compact(t, page)), 700, "a page is within the budget")
		for _, c := range summaries(t, page["concepts"]) {
			assert.False(t, seen[c.Path], "%s twice", c.Path)
			seen[c.Path] = true
		}
		next, _ := page["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	assert.Len(t, seen, 30, "every concept came through the pages")
	// A cursor is opaque and bound to its listing.
	assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"ops","prefix":"other","cursor":`+js(cursor)+`}`), "another listing")
	assert.Contains(t, e.fails(toolMemoryList, `{"bundle":"ops","cursor":"not-a-cursor"}`), "another listing")

	// A search over the long file with every key named: five chunks, too much for the budget. The texts are
	// shortened first, every hit kept; when even the metadata of five hits does not fit, hits go from the
	// end and the answer says how many.
	search := e.must(toolMemorySearch, `{"query":"line with quotes","bundle":"ops","limit":5,"fields":["`+strings.Join(hitKeys, `","`)+`"]}`)
	assert.Equal(t, true, search["truncated"])
	assert.LessOrEqual(e.t, len(compact(t, search)), 700, "the answer is within the budget")
	assert.Positive(t, search["hits_dropped"])
	for _, h := range search["hits"].([]any) {
		hit := h.(map[string]any)
		assert.Contains(t, hit["text"], " …(+", "a shortened chunk ends with a marker: %v", hit["text"])
		assert.Contains(t, hit["text"], "bytes)")
	}
}

// fitSearch keeps every hit when the metadata fits — the texts shortened, each with a marker — and
// gives hits up from the end only when even that is too much, saying how many.
func TestFitSearch(t *testing.T) {
	answer := func() *searchOutput {
		out := &searchOutput{}
		for i := range 5 {
			h := service.Hit{Bundle: opsBundle, Path: "notes/" + pad(i), Type: typeNote, Title: "n", Status: statusStable,
				TrustTier: tierUnverified, Text: strings.Repeat("слово ", 50), Score: 0.5, Version: 1}
			out.Hits = append(out.Hits, hitView{Hit: h})
		}
		return out
	}
	room := New(nil, &Options{MaxResultBytes: 1500})
	out := answer()
	room.fitSearch(out)
	assert.Len(t, out.Hits, 5, "every hit stays")
	assert.True(t, out.Truncated)
	assert.Zero(t, out.HitsDropped)
	for _, h := range out.Hits {
		assert.Contains(t, h.Text, " …(+", "a shortened text ends with a marker")
		assert.Less(t, len(h.Text), 150)
	}
	assert.LessOrEqual(t, jsonBytes(out), 1500)

	tight := New(nil, &Options{MaxResultBytes: 700})
	out = answer()
	tight.fitSearch(out)
	assert.Positive(t, out.HitsDropped, "the metadata of five hits alone is too much: hits go from the end")
	assert.Equal(t, 5, len(out.Hits)+out.HitsDropped, "the count says how many")
	assert.LessOrEqual(t, jsonBytes(out), 700)
	assert.Equal(t, "notes/"+pad(0), out.Hits[0].Path, "the best hits stay")

	small := answer()
	small.Hits = small.Hits[:1]
	New(nil, &Options{}).fitSearch(small)
	assert.False(t, small.Truncated, "an answer within the budget is not touched")
	assert.Equal(t, strings.Repeat("слово ", 50), small.Hits[0].Text)
}

// With the test server: open beside queries is refused before any search is made — a group's answer
// carries hits and no documents, so an open asked there can be nothing but dropped. open 0 is the
// default — none — and stands beside queries as beside query.
func TestSearchRefusesOpenBesideQueries(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "notes/registry", "---\ntype: Note\ntitle: registry\n---\n# Реестр порта\n\nРеестр порта и его карты.\n")
	f.put(t, opsBundle, "notes/deploy", "---\ntype: Note\ntitle: deploy\n---\n# Деплой\n\nРелиз идёт через ansible.\n")
	for _, tc := range []struct{ name, open string }{
		{"the first hit", `"open":1`},
		{"the first hits, to their bytes", `"open":2,"open_bytes":600`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, text := e.call(toolMemorySearch, `{"queries":["деплой","реестр"],"bundle":"ops",`+tc.open+`}`)
			require.True(t, env.Result.IsError, "open beside queries is refused; answered: %s", text)
			assert.Contains(t, text, "Error: memory_search: open stands with query alone, never with queries", text)
			assert.Contains(t, text, "memory_get", "the refusal names the way on")
		})
	}
	// The refusal reads nothing: no query is logged, and the first read of a document counts its own
	// opening alone.
	rows, err := f.repo.RecentQueries(t.Context(), 20)
	require.NoError(t, err)
	assert.Empty(t, rows, "a refused call is searched by no query")
	one := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/deploy"}`)
	reads, ok := one["reads"].(map[string]any)
	require.True(t, ok, "memory_get answers the counts of use: %v", one)
	assert.EqualValues(t, 1, reads["opened"], "a refused call opens no document")
	// open 0 is none, beside queries as beside query: the answer is the one queries alone answers.
	plain := e.must(toolMemorySearch, `{"queries":["деплой","реестр"],"bundle":"ops"}`)
	assert.Equal(t, plain, e.must(toolMemorySearch, `{"queries":["деплой","реестр"],"bundle":"ops","open":0}`))
}

// truncated says the byte budget's cut alone: a page the limit ended whole is not truncated —
// has_more says a page follows — and a page the budget cut says so.
func TestLinksTruncatedSaysTheBudgetCut(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	var body strings.Builder
	for i := range 40 {
		p := fmt.Sprintf("hosts/hub-%02d", i)
		f.put(t, opsBundle, p, fmt.Sprintf("---\ntype: Host\ntitle: Hub %02d\n---\n# Hub %02d\n\nA host.\n", i, i))
		fmt.Fprintf(&body, "[Hub %02d](/%s.md) ", i, p)
	}
	f.put(t, opsBundle, "hosts/hub", "---\ntype: Host\ntitle: Hub\n---\n# Hub\n\n"+body.String()+"\n")

	// Forty links, a page of twenty: the page holds its twenty whole, and a page follows.
	page := e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/hub","limit":20}`)
	require.Len(t, page["links"].([]any), 20)
	assert.True(t, page["has_more"].(bool), "a page follows")
	assert.NotContains(t, page, "truncated", "a whole page is not truncated")
	cursor, _ := page["next_cursor"].(string)
	require.NotEmpty(t, cursor)

	// The pages end whole: the last says no more, and no cut.
	page = e.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/hub","limit":20,"cursor":`+js(cursor)+`}`)
	assert.Len(t, page["links"].([]any), 20)
	assert.False(t, page["has_more"].(bool))
	assert.NotContains(t, page, "truncated")

	// A page the budget cut says so.
	tight := New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1500})
	lean := &endpoint{t: t, url: served(t, tight), token: f.plain[tokenReader]}
	page = lean.must(toolMemoryLinks, `{"bundle":"ops","path":"hosts/hub","limit":100}`)
	assert.Less(t, len(page["links"].([]any)), 40, "the page was cut")
	assert.Positive(t, len(page["links"].([]any)))
	assert.True(t, page["truncated"].(bool), "the budget left rows out")
	assert.True(t, page["has_more"].(bool))
}

func TestLintTool(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])

	// A draft: one file's rules, with the fixes it could take.
	draft := e.must(toolOKFLint, `{"path":"howto/deploy","content":`+js("---\ntype: How-to\n---\nDeploy it.\n")+`}`)
	assert.Equal(t, "content", draft["source"])
	assert.EqualValues(t, 1, draft["files"])
	findings := draft["findings"].([]any)
	require.NotEmpty(t, findings)
	assert.Equal(t, len(findings), intOf(draft["errors"])+intOf(draft["warnings"])+intOf(draft["infos"]))
	assert.ElementsMatch(t, []any{"OKF-I001", "OKF-I002", "OKF-I003", "OKF-I012"}, rules(findings))

	// A stored bundle, then one concept of it.
	f.put(t, opsBundle, "howto/deploy", "---\ntype: How-to\n---\nDeploy it.\n")
	// The clean file links to the other one, so that neither is an island, and its title is of two words.
	f.put(t, opsBundle, "howto/clean", "---\ntype: How-to\ntitle: A clean file\ndescription: Nothing to report.\ngenerated:\n  by: human:alex\n  at: 2026-11-01T10:00:00Z\n---\n# Clean\n\nSee [deploy](deploy.md): nothing to report.\n")
	bundle := e.must(toolOKFLint, `{"bundle":"ops"}`)
	assert.Equal(t, "stored", bundle["source"])
	assert.Equal(t, "0.3", bundle["okf_version"])
	assert.EqualValues(t, 2, bundle["files"])
	assert.NotContains(t, bundle, "missing_targets", "every link resolves: nothing is added to carry")
	one := e.must(toolOKFLint, `{"bundle":"ops","path":"howto/clean.md"}`)
	assert.EqualValues(t, 1, one["files"])
	assert.Empty(t, one["findings"], "a concept with a title and a description, linked, lints to nothing")
	assert.EqualValues(t, 0, one["errors"])

	// The missing targets are the bundle's demand, ranked by the links that point at them.
	f.put(t, opsBundle, "howto/wants", "---\ntype: How-to\ntitle: What the bundle wants\ndescription: D.\n---\n# Wants\n\nSee [gone](/gone.md) and, [again](/gone.md), [pic](/pic.png).\n")
	bundle = e.must(toolOKFLint, `{"bundle":"ops"}`)
	assert.Equal(t, []any{
		map[string]any{"target": "gone.md", "references": float64(1), "from": []any{map[string]any{"path": "howto/wants", "line": float64(8)}}},
		map[string]any{"target": "pic.png", "references": float64(1), "from": []any{map[string]any{"path": "howto/wants", "line": float64(8)}}},
	}, bundle["missing_targets"], "the report of the bundle carries them, ranked, each with the concept and the line its link stands on")
	one = e.must(toolOKFLint, `{"bundle":"ops","path":"howto/wants.md"}`)
	assert.NotContains(t, one, "missing_targets", "the demand is the bundle's, not the concept's")

	// dry_run says what apply would change and writes nothing.
	dry := e.must(toolOKFLint, `{"bundle":"ops","fix":"dry_run"}`)
	fixed := dry["fixes"].([]any)
	require.Len(t, fixed, 1)
	assert.Equal(t, "howto/deploy", fixed[0].(map[string]any)[keyPath])
	assert.EqualValues(t, 0, fixed[0].(map[string]any)[keyVersion], "a dry run writes no version")
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"howto/deploy"}`)
	assert.Equal(t, "---\ntype: How-to\n---\nDeploy it.\n", get["content"])

	applied := e.must(toolOKFLint, `{"bundle":"ops","fix":"apply"}`)
	fixed = applied["fixes"].([]any)
	require.Len(t, fixed, 1)
	assert.EqualValues(t, 2, fixed[0].(map[string]any)[keyVersion])
	assert.Zero(t, applied["warnings"], "the report is the one after the run")
	get = e.must(toolMemoryGet, `{"bundle":"ops","path":"howto/deploy"}`)
	assert.Equal(t, "---\ntype: How-to\ntitle: deploy\ndescription: Deploy it.\n---\nDeploy it.\n", get["content"],
		"a title from the filename, a description from the first prose line, every other byte kept")

	// The combinations that make no sense are refused, and so is a fix
	// from a token without the write scope.
	reader := f.endpoint(t, f.plain[tokenReader])
	assert.Contains(t, reader.fails(toolOKFLint, `{"bundle":"ops","fix":"apply"}`), `no "write" scope`)
	assert.Contains(t, e.fails(toolOKFLint, `{"bundle":"ops","path":"howto/clean","fix":"apply"}`), "fix works on a whole bundle")
	assert.Contains(t, e.fails(toolOKFLint, `{"content":"---\ntype: x\n---\n","path":"a","fix":"dry_run"}`), "a draft cannot be fixed")
	assert.Equal(t, "Error: okf_lint: a draft needs path beside content: the concept id memory_store would store it under", e.fails(toolOKFLint, `{"content":"---\ntype: x\n---\n"}`))
	assert.Equal(t, "Error: okf_lint: give content (a draft) or bundle (a stored bundle), not both — a draft is content + path alone", e.fails(toolOKFLint, `{"bundle":"ops","content":"---\ntype: x\n---\n"}`))
	assert.Contains(t, e.fails(toolOKFLint, `{"bundle":"ops","path":"ghost"}`), "not found")
	assert.Contains(t, e.fails(toolOKFLint, `{"bundle":"ghost"}`), "bundle not found")
}

// memory_health answers the hygiene of a bundle — where the mess is, in counts, never a finding — or a
// line a bundle. A foreign bundle is neither listed nor found, the lint group gates the tool, and
// the block is fitted to the byte budget.
func TestHealthTool(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])

	// A read tool at its house place: after okf_lint, before the tasks.
	_, listing := e.rpc("tools/list", "")
	assert.Equal(t, []string{toolMemorySearch, toolMemoryContext, toolMemoryRead, toolMemoryGet, toolFile, toolMemoryLinks, toolMemoryList, toolMemoryMap, toolMemoryChanges, toolMemoryDigest, toolMemoryDiff, toolOKFLint, toolMemoryHealth, toolTaskList, toolMemoryWhoami, toolMemoryStart},
		mustNames(t, e))
	for _, tool := range listing.Result.Tools {
		if tool.Name != toolMemoryHealth {
			continue
		}
		assert.Equal(t, false, tool.Annotations["readOnlyHint"], "memory_health writes on fix: apply")
		// The block is the service's own document: its nested fields are the
		// schema's.
		props, _ := tool.OutputSchema["properties"].(map[string]any)
		nested, _ := props["hygiene"].(map[string]any)
		blockProps, _ := nested["properties"].(map[string]any)
		assert.Contains(t, blockProps, "by_writer")
		assert.Contains(t, props, "rest_in")
	}

	// Six concepts, each signal one: an island, a giant, a stale file and a
	// dangling link; the block counts them and ranks the rows.
	f.put(t, opsBundle, "howto/deploy", "---\ntype: How-to\n---\nDeploy it.\n")
	f.put(t, opsBundle, "howto/clean", "---\ntype: How-to\ntitle: A clean file\ndescription: Nothing to report.\ngenerated:\n  by: human:alex\n  at: 2026-11-01T10:00:00Z\n---\n# Clean\n\nSee [deploy](deploy.md): nothing to report.\n")
	f.put(t, opsBundle, "howto/wants", "---\ntype: How-to\ntitle: What the bundle wants\ndescription: D.\n---\n# Wants\n\nSee [clean](clean.md) and [gone](/gone.md).\n")
	f.put(t, opsBundle, "howto/old", "---\ntype: How-to\ntitle: An old file\ndescription: D.\nstale_after: 2020-01-01\n---\n# Old\n\nSee [clean](clean.md).\n")
	f.put(t, opsBundle, "notes/giant", "---\ntype: Note\ntitle: A giant\ndescription: D.\n---\n# Giant\n\n"+strings.Repeat("x", okf.GiantBodyBytes)+"\n")
	f.put(t, opsBundle, "notes/orphan", "---\ntype: Note\ntitle: An orphan\ndescription: D.\n---\n# Orphan\n\nAlone.\n")
	figures := map[string]any{"concepts": 6, "current": 6, "islands": 2, "giants": 1, "dangling_links": 1, "missing_targets": 1, "stale": 1, "no_description": 1,
		"supersession_loops": 0, "links_to_deprecated": 0}
	lineFigures := []string{"concepts", "current", "islands", "giants", "dangling_links", "missing_targets", "stale"}
	// The default answer is the counts alone: the five heavy parts come with detail, and the answer grows by them.
	block := e.must(toolMemoryHealth, `{"bundle":"ops"}`)
	slim := block["hygiene"].(map[string]any)
	assert.Equal(t, opsBundle, slim["bundle"])
	for k, want := range figures {
		assert.EqualValues(t, want, slim[k], k)
	}
	for _, heavy := range hygieneHeavy {
		assert.NotContains(t, slim, heavy, "not asked, not answered: %s", heavy)
	}
	assert.NotContains(t, block, "truncated", "the block is whole within the budget")
	assert.NotContains(t, block, "bundles", "one shape alone")
	block = e.must(toolMemoryHealth, `{"bundle":"ops","detail":true}`)
	hyg := block["hygiene"].(map[string]any)
	assert.Equal(t, opsBundle, hyg["bundle"])
	for k, want := range figures {
		assert.EqualValues(t, want, hyg[k], k)
	}
	for _, heavy := range hygieneHeavy {
		assert.Contains(t, hyg, heavy, "asked for, answered: %s", heavy)
	}
	assert.Less(t, len(compact(t, e.must(toolMemoryHealth, `{"bundle":"ops"}`))), len(compact(t, block)), "the default answer is the slimmer one")
	assert.Equal(t, []any{map[string]any{"target": "gone.md", "references": float64(1),
		"from": []any{map[string]any{"path": "howto/wants", "line": float64(8)}}}}, hyg["most_wanted"], "the missing targets, the most wanted first, each with where its link stands")
	assert.NotContains(t, hyg, "backlog", "no queue waits behind a bundle")
	assert.Equal(t, map[string]any{"key": "howto", "concepts": float64(4), "islands": float64(0), "unknown_keys": float64(0), "giants": float64(0), "one_word_titles": float64(0), "no_description": float64(1)},
		hyg["by_folder"].([]any)[0], "the rows by folder, the most concepts first")
	notes := groupRow(hyg["by_folder"], "notes")
	assert.EqualValues(t, 2, notes["islands"], "the giant and the orphan, by folder")
	assert.EqualValues(t, 1, notes["giants"])
	alex := groupRow(hyg["by_writer"], "human:alex")
	require.NotNil(t, alex, "whose template: by writer")
	assert.Equal(t, "human:alex", alex["key"])
	assert.EqualValues(t, 1, alex["concepts"])
	assert.NotContains(t, block, "truncated", "the block is whole within the budget")
	assert.NotContains(t, block, "bundles", "one shape alone")

	// No bundle named: a line a bundle, the figures alone.
	list := e.must(toolMemoryHealth, `{}`)
	lines, ok := list["bundles"].([]any)
	require.True(t, ok)
	require.Len(t, lines, 1)
	line, _ := lines[0].(map[string]any)
	assert.Equal(t, opsBundle, line["bundle"])
	for _, k := range lineFigures {
		assert.Equal(t, hyg[k], line[k], "a line carries %s", k)
	}
	assert.NotContains(t, line, "supersession_loops", "a line carries the figures it always did: the lifecycle's two counts are the summary's alone")
	assert.NotContains(t, line, "by_folder", "the figures alone")
	assert.NotContains(t, list, "hygiene")

	// An empty bundle answers zeros, whole and as a line.
	_, err := f.svc.CreateBundle(t.Context(), tokenWriter, "empty", "Empty", "Nothing in it")
	require.NoError(t, err)
	zero, _ := e.must(toolMemoryHealth, `{"bundle":"empty","detail":true}`)["hygiene"].(map[string]any)
	for k := range figures {
		assert.EqualValues(t, 0, zero[k], "an empty bundle's %s", k)
	}
	assert.Equal(t, []any{}, zero["by_folder"])
	assert.Empty(t, zero["most_wanted"])
	for _, heavy := range hygieneHeavy {
		assert.NotContains(t, e.must(toolMemoryHealth, `{"bundle":"empty"}`)["hygiene"], heavy, "an empty bundle's default answer: %s", heavy)
	}
	lines = e.must(toolMemoryHealth, `{}`)["bundles"].([]any)
	assert.Len(t, lines, 2)

	// The restriction holds as on every read: a foreign bundle is not found
	// and not listed; an unknown one answers the same way.
	assert.Contains(t, e.fails(toolMemoryHealth, `{"bundle":"ghost"}`), "bundle not found: ghost; memory_whoami lists")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	r := &endpoint{t: t, url: served(t, f.srv), token: restricted}
	assert.Contains(t, r.fails(toolMemoryHealth, `{"bundle":"empty"}`), "bundle not found: empty; memory_whoami lists")
	lines = r.must(toolMemoryHealth, `{}`)["bundles"].([]any)
	require.Len(t, lines, 1)
	assert.Equal(t, opsBundle, lines[0].(map[string]any)["bundle"])

	// The scope it needs, and the group it lives in.
	writeOnly, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "write-only", []string{store.ScopeWrite}, nil)
	require.NoError(t, err)
	assert.Contains(t, f.endpoint(t, writeOnly).fails(toolMemoryHealth, `{}`), `this token (write-only) has no "read" scope`)
	nolint := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, Groups: []string{groupMemory}})), token: f.plain[tokenAdmin]}
	assert.NotContains(t, mustNames(t, nolint), toolMemoryHealth)
	status, unknown := nolint.rpc("tools/call", `{"name":"`+toolMemoryHealth+`","arguments":{}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")

	// Over the byte budget the block's rows go first — by writer, by type, by folder — and the figures
	// stay, with where the whole is read. A line is never cut under its figures.
	whole := len(compact(t, block))
	small := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: whole - 150})), token: f.plain[tokenReader]}
	cutOut := small.must(toolMemoryHealth, `{"bundle":"ops","detail":true}`)
	cut, _ := cutOut["hygiene"].(map[string]any)
	assert.Equal(t, true, cutOut["truncated"])
	assert.Equal(t, healthRestConsole, cutOut["rest_in"])
	assert.LessOrEqual(t, len(compact(t, cutOut)), whole-150)
	for k := range figures {
		assert.Equal(t, hyg[k], cut[k], "the figures stay: %s", k)
	}
	assert.Empty(t, cut["by_writer"], "the first table to go")
	assert.Len(t, cut["by_folder"], 2)

	// A line is never cut under its figures: the lines that fit stay whole. The budget is the answer that keeps one
	// line — the first of the two the token reads now — with the fields of the truncation and more_tools standing,
	// and no line of the bytes: two lines do not fit it, and the lines of the bytes — which grow with every call,
	// this one's own counted before it — go before a bundle's line does: none stands, and more_tools says so.
	require.NotNil(t, list["bytes"], "calls were answered before this one: the ledger has a line")
	first := e.must(toolMemoryHealth, `{}`)["bundles"].([]any)
	require.Len(t, first, 2)
	one := map[string]any{"bundles": first[:1], "embeddings": list["embeddings"], "truncated": true, "rest_in": healthRestNamed, "more_tools": true}
	tiny := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: len(compact(t, one))})), token: f.plain[tokenReader]}
	cutList := tiny.must(toolMemoryHealth, `{}`)
	kept := cutList["bundles"].([]any)
	assert.Equal(t, true, cutList["truncated"])
	assert.Equal(t, healthRestNamed, cutList["rest_in"])
	assert.Equal(t, true, cutList["more_tools"], "the lines of the bytes went to the budget: none stands")
	assert.NotContains(t, cutList, "bytes")
	assert.LessOrEqual(t, len(compact(t, cutList)), len(compact(t, one)), "the answer is within the budget")
	require.Len(t, kept, 1)
	assert.Equal(t, first[0], kept[0], "the first line stays whole")
	for _, k := range lineFigures {
		assert.Contains(t, kept[0], k, "a line keeps its figures")
	}
}

// groupRow is the row of a hygiene table whose key is key, or nil.
func groupRow(rows any, key string) map[string]any {
	for _, r := range rows.([]any) {
		if row, _ := r.(map[string]any); row["key"] == key {
			return row
		}
	}
	return nil
}

// reviewLitter is the bundle a review is read on over MCP, in path order: every reason at least once and
// what is no candidate — a deprecated concept outside a loop. The words of its titles, descriptions and
// bodies must never reach an answer.
var reviewLitter = []struct{ path, content string }{
	{"services/joy.md", "---\ntype: Service\ntitle: The joy of the service\ndescription: What it feels like\nstale_after: 2020-01-01\n---\n# joy\n\nSee [bridge](chat.md).\n"},
	{"services/chat.md", "---\ntype: Service\ntitle: The bridge\ndescription: How they talk\n---\n# chat\n\nSee [retired](../old/retired.md) and [joy](joy.md).\n"},
	{"old/retired.md", "---\ntype: Service\ntitle: Retired quietly\ndescription: Was here once\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n# retired\n\nSee [gone](gone.md).\n"},
	{"old/first.md", "---\ntype: Note\ntitle: First turn\ndescription: Half a loop\nstatus: deprecated\nsuperseded_by: /old/second.md\n---\n# first\n"},
	{"old/second.md", "---\ntype: Note\ntitle: Second turn\ndescription: The other half\nstatus: deprecated\nsuperseded_by: /old/first.md\n---\n# second\n"},
	{"run/notes.md", "---\ntype: How-to\ntitle: Field notes\ndescription: Taken alone\n---\n# notes\n"},
	{"run/other-notes.md", "---\ntype: How-to\ntitle: field notes\ndescription: Taken alone too\n---\n# other\n"},
	{"run/deploy.md", "---\ntype: How-to\ntitle: Deploy\ndescription: How to\n---\n# deploy\n\nSee [gone](gone.md), [missing](missing.md) and [joy](../services/joy.md).\n"},
	{"tasks/stale.md", "---\ntype: Task\ntitle: An old task\ndescription: Never closed\nstatus: open\nstale_after: 2020-01-01\n---\n# stale\n"},
	{"notes/orphan.md", "---\ntype: Note\ntitle: An orphan\ndescription: Linked by nobody\n---\n# Orphan\n\nAlone in the dark.\n"},
}

// reviewOrder is the litter's review: the rare and the grave first, the numerous last, a tie in path order.
var reviewOrder = []string{"services/joy", "tasks/stale", "run/notes", "run/other-notes", "old/first", "old/second", "services/chat", "notes/orphan", "run/deploy"}

// reviewPaths is the paths of a review's page, in their order.
func reviewPaths(t *testing.T, out map[string]any) []string {
	t.Helper()
	rev, ok := out["review"].(map[string]any)
	require.True(t, ok, "the answer carries review: %s", compact(t, out))
	rows, ok := rev["candidates"].([]any)
	require.True(t, ok, "candidates is a list")
	return candidatePaths(t, rows)
}

// candidatePaths is a page's path a candidate.
func candidatePaths(t *testing.T, rows []any) []string {
	t.Helper()
	paths := make([]string, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		require.True(t, ok)
		p, ok := row["path"].(string)
		require.True(t, ok)
		paths = append(paths, p)
	}
	return paths
}

// memory_health with review answers a page of the bundle's review beside its hygiene: a candidate's path,
// type, status and version, the rule of each of its reasons and its figures — identifiers alone, and no
// title, description or line of a body. The page is the limit's, the cursor follows the last candidate kept
// and is refused with another review; a token without the bundle is answered as an unknown one.
func TestHealthReview(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	for _, c := range reviewLitter {
		f.put(t, opsBundle, c.path, c.content)
	}
	byReason := map[string]any{"stale": float64(2), "shared_title": float64(2), "superseded_loop": float64(2),
		"links_to_deprecated": float64(1), "island": float64(3), "dangling_link": float64(1)}

	// The schema names the reasons of the service, all last, and the document says them in their order.
	_, listing := e.rpc("tools/list", "")
	names := []service.ReviewReason{service.ReviewStale, service.ReviewSharedTitle, service.ReviewSupersededLoop,
		service.ReviewLinksToDeprecated, service.ReviewIsland, service.ReviewDanglingLink, service.ReviewAll}
	want := make([]any, 0, len(names))
	for _, name := range names {
		want = append(want, string(name))
	}
	for _, tool := range listing.Result.Tools {
		if tool.Name != toolMemoryHealth {
			continue
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		review, _ := props["review"].(map[string]any)
		assert.Equal(t, want, review["enum"], "the schema's reasons are the service's")
		out, _ := tool.OutputSchema["properties"].(map[string]any)
		nested, _ := out["review"].(map[string]any)
		block, _ := nested["properties"].(map[string]any)
		for _, k := range []string{"total", "by_reason", "candidates", "next_cursor"} {
			assert.Contains(t, block, k, "the review's block names %s", k)
		}
	}
	doc := strings.Join(docsSection(t, "### Lint"), "\n")
	at := 0
	for _, name := range names {
		i := strings.Index(doc[at:], string(name))
		assert.Positive(t, i, "docs/mcp.md says %s after the reason before it", name)
		if i > 0 {
			at += i
		}
	}

	// The whole review in one page, beside the hygiene: the candidates ranked, each with identifiers and
	// figures alone.
	out := e.must(toolMemoryHealth, `{"bundle":"ops","review":"all"}`)
	hyg, ok := out["hygiene"].(map[string]any)
	require.True(t, ok, "the hygiene stands beside the review")
	assert.Equal(t, opsBundle, hyg["bundle"])
	rev, ok := out["review"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(9), rev["total"])
	assert.Equal(t, byReason, rev["by_reason"], "a count a reason, of the bundle")
	assert.Equal(t, reviewOrder, reviewPaths(t, out))
	assert.NotContains(t, rev, "next_cursor", "the review ended with the page")
	assert.NotContains(t, out, "truncated", "the answer is whole within the budget")
	joy := rev["candidates"].([]any)[0].(map[string]any)
	reason := joy["reasons"].([]any)[0].(map[string]any)
	age, ok := reason["figures"].(map[string]any)["age_days"].(float64)
	require.True(t, ok, "the figure of age is a number")
	assert.GreaterOrEqual(t, age, float64(0))
	assert.Len(t, reason["figures"], 1, "one finding: a count is said from two on, and no period and no threshold stand beside the age")
	delete(reason["figures"].(map[string]any), "age_days")
	assert.Equal(t, map[string]any{"path": "services/joy", "type": "Service", "status": "stable", "version": float64(1),
		"reasons": []any{map[string]any{"rule": "OKF-I005", "name": "stale", "figures": map[string]any{}}}}, joy, "identifiers, the rule's name and figures alone")
	deploy := rev["candidates"].([]any)[8].(map[string]any)
	assert.Equal(t, []any{map[string]any{"rule": "OKF-I007", "name": "broken-link", "figures": map[string]any{"age_days": deploy["reasons"].([]any)[0].(map[string]any)["figures"].(map[string]any)["age_days"], "findings": float64(2)}}},
		deploy["reasons"], "a count on the concept, said from two on")
	assert.Equal(t, "deprecated", rev["candidates"].([]any)[4].(map[string]any)["status"], "a loop's candidates are its deprecated concepts")

	// No title, no description and no line of a body is in the answer.
	raw := compact(t, out)
	for _, secret := range []string{"The joy of the service", "What it feels like", "The bridge", "Retired quietly", "Was here once", "First turn",
		"Taken alone", "How to", "Never closed", "Linked by nobody", "Alone in the dark", "See [gone]"} {
		assert.NotContains(t, raw, secret)
	}
	for _, c := range reviewLitter {
		parts := strings.SplitN(c.content, "---\n", 3)
		require.Len(t, parts, 3, c.path)
		for line := range strings.SplitSeq(strings.TrimSpace(parts[2]), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				assert.NotContains(t, raw, trimmed, "no line of a body: %s", c.path)
			}
		}
	}

	// A review that names one reason keeps the candidates that carry it, in the order of all; the figures
	// stay the bundle's.
	one := e.must(toolMemoryHealth, `{"bundle":"ops","review":"island"}`)
	assert.Equal(t, []string{"run/notes", "run/other-notes", "notes/orphan"}, reviewPaths(t, one))
	assert.Equal(t, float64(3), one["review"].(map[string]any)["total"])
	assert.Equal(t, byReason, one["review"].(map[string]any)["by_reason"], "a count of the bundle, not of the page")
	assert.Equal(t, hyg, one["hygiene"])
	stale := e.must(toolMemoryHealth, `{"bundle":"ops","review":"stale","limit":1}`)
	assert.Equal(t, []string{"services/joy"}, reviewPaths(t, stale))
	next, ok := stale["review"].(map[string]any)["next_cursor"].(string)
	require.True(t, ok, "the page is the limit's: a cursor follows")

	// The cursor walks the rest: no candidate twice and none left out, with the reason it was answered for.
	rest := e.must(toolMemoryHealth, `{"bundle":"ops","review":"stale","limit":1,"cursor":"`+next+`"}`)
	assert.Equal(t, []string{"tasks/stale"}, reviewPaths(t, rest))
	assert.NotContains(t, rest["review"], "next_cursor", "the last page carries no cursor")
	assert.Contains(t, e.fails(toolMemoryHealth, `{"bundle":"ops","review":"island","cursor":"`+next+`"}`), "the cursor belongs to another review")
	all := e.must(toolMemoryHealth, `{"bundle":"ops","review":"all","limit":4}`)
	pages := reviewPaths(t, all)
	for range reviewOrder {
		next, ok = all["review"].(map[string]any)["next_cursor"].(string)
		if !ok {
			break
		}
		all = e.must(toolMemoryHealth, `{"bundle":"ops","review":"all","limit":4,"cursor":"`+next+`"}`)
		pages = append(pages, reviewPaths(t, all)...)
	}
	assert.Equal(t, reviewOrder, pages, "four a page, across the places of the reasons")

	// What the schema could not refuse: a review is of a bundle, and a cursor and a limit are a review's.
	assert.Contains(t, e.fails(toolMemoryHealth, `{"review":"all"}`), "a review is of a bundle")
	assert.Contains(t, e.fails(toolMemoryHealth, `{"bundle":"ops","limit":3}`), "cursor and limit are a review's page")
	assert.Equal(t, "Error: memory_health: not a cursor this server issued; ask again without cursor",
		e.fails(toolMemoryHealth, `{"bundle":"ops","review":"all","cursor":"bm90LWEgY3Vyc29y"}`), "an undecodable cursor's cause ends with what to do next")
	assert.Contains(t, e.fails(toolMemoryHealth, `{"bundle":"ops","review":"near"}`), "validating", "an unknown reason is refused by the schema")

	// Without review the answer is as it was: no block of a review.
	assert.NotContains(t, e.must(toolMemoryHealth, `{"bundle":"ops"}`), "review")
	assert.NotContains(t, e.must(toolMemoryHealth, `{}`), "review")

	// The restriction holds as on every read: a foreign bundle answers as an unknown one.
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	r := &endpoint{t: t, url: served(t, f.srv), token: restricted}
	_, err = f.svc.CreateBundle(t.Context(), tokenAdmin, "other", "Other", "Nothing in it")
	require.NoError(t, err)
	assert.Contains(t, r.fails(toolMemoryHealth, `{"bundle":"other","review":"all"}`), "bundle not found: other; memory_whoami lists")
	assert.Equal(t, reviewOrder, reviewPaths(t, r.must(toolMemoryHealth, `{"bundle":"ops","review":"all"}`)))

	// Over the byte budget the summary's rows go first — truncated, and where the whole of them is read —
	// then the page loses candidates from its end, and the cursor follows the last one kept: the pages,
	// end to end, are the review.
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.plain[tokenReader])
	require.NoError(t, err)
	h, revS, err := f.svc.ReviewHygiene(t.Context(), tok, opsBundle, service.ReviewAll)
	require.NoError(t, err)
	// room is the answer with its rows gone and no candidate: the figures, the embeddings' state, the
	// review's figures and where the rows are read. The budget is the answer with the largest candidate
	// alone and the cursor that follows it: a page keeps one candidate and loses the rest to the budget —
	// two never fit, whatever a candidate carries beside its path.
	emb, full := f.svc.Embeddings(), h.HygieneSummary
	bare := &healthOutput{Embeddings: &emb, Hygiene: hygieneViewOf(h, true), Review: &reviewPage{Total: revS.Total, ByReason: revS.ByReason, Candidates: []service.ReviewCandidate{}}}
	bare.fitSummary(New(nil, &Options{Version: testVersion, MaxResultBytes: 1}))
	room := len(compact(t, bare))
	in := &healthInput{Bundle: opsBundle, Review: string(service.ReviewAll)}
	budget := 0
	for i := range revS.Candidates {
		h.HygieneSummary = full // the summary's rows whole again: each answer cuts them under its own budget
		one := &healthOutput{Embeddings: &emb, Hygiene: hygieneViewOf(h, true), Review: reviewPageOf(revS, revS.Candidates[i:i+1], true, in)}
		one.fitSummary(New(nil, &Options{Version: testVersion, MaxResultBytes: 1}))
		budget = max(budget, len(compact(t, one)))
	}
	// The calls ask for the detail: the fixtures above are detailed, and the five tables are what goes first.
	small := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})), token: f.plain[tokenReader]}
	cut := small.must(toolMemoryHealth, `{"bundle":"ops","review":"all","detail":true}`)
	kept := reviewPaths(t, cut)
	assert.NotEmpty(t, kept, "a candidate fits beside the figures")
	assert.Less(t, len(kept), len(reviewOrder), "the page lost candidates to the budget")
	assert.Equal(t, reviewOrder[:len(kept)], kept, "the first of the ranked stay")
	assert.LessOrEqual(t, len(compact(t, cut)), budget)
	assert.Equal(t, true, cut["truncated"], "the summary's rows went first")
	assert.Equal(t, healthRestConsole, cut["rest_in"])
	for _, table := range []string{"by_writer", "by_type", "by_folder"} {
		assert.Empty(t, cut["hygiene"].(map[string]any)[table], "%s went to the budget", table)
	}
	assert.Equal(t, byReason, cut["review"].(map[string]any)["by_reason"], "the figures of the review never go")
	for pages = kept; ; pages = append(pages, reviewPaths(t, cut)...) {
		next, ok = cut["review"].(map[string]any)["next_cursor"].(string)
		if !ok {
			break
		}
		cut = small.must(toolMemoryHealth, `{"bundle":"ops","review":"all","detail":true,"cursor":"`+next+`"}`)
		assert.LessOrEqual(t, len(compact(t, cut)), budget)
	}
	assert.Equal(t, reviewOrder, pages, "the pages under the budget, end to end, are the review")

	// Under a budget that holds no candidate beside the figures the page is an error naming the budget:
	// it is never answered empty.
	tiny := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: room})), token: f.plain[tokenReader]}
	assert.Contains(t, tiny.fails(toolMemoryHealth, `{"bundle":"ops","review":"all","detail":true}`), "cannot hold one candidate beside the figures; raise CAPSA_MCP_MAX_RESULT_BYTES")
}

// A slim review — no detail — over the byte budget loses candidates to the page's own fit and says so by its
// cursor alone: the five heavy tables are not in the answer, so no row of the summary went, and `truncated`
// with the console's `rest_in` would name a cut that nobody can see.
func TestHealthReviewSlimOverTheBudgetNamesNoConsole(t *testing.T) {
	f := newFixture(t)
	for _, c := range reviewLitter {
		f.put(t, opsBundle, c.path, c.content)
	}
	tok, err := f.svc.Tokens().Authenticate(t.Context(), f.plain[tokenReader])
	require.NoError(t, err)
	h, rev, err := f.svc.ReviewHygiene(t.Context(), tok, opsBundle, service.ReviewAll)
	require.NoError(t, err)
	// The budget holds one candidate alone beside the figures, as the detailed review's does: two never fit.
	emb := f.svc.Embeddings()
	in := &healthInput{Bundle: opsBundle, Review: string(service.ReviewAll)}
	budget := 0
	for i := range rev.Candidates {
		one := &healthOutput{Embeddings: &emb, Hygiene: hygieneViewOf(h, false), Review: reviewPageOf(rev, rev.Candidates[i:i+1], true, in)}
		one.fitSummary(New(nil, &Options{Version: testVersion, MaxResultBytes: 1}))
		budget = max(budget, len(compact(t, one)))
	}
	small := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})), token: f.plain[tokenReader]}
	cut := small.must(toolMemoryHealth, `{"bundle":"ops","review":"all"}`)
	kept := reviewPaths(t, cut)
	assert.NotEmpty(t, kept, "a candidate fits beside the figures")
	assert.Less(t, len(kept), len(reviewOrder), "the page lost candidates to the budget")
	assert.LessOrEqual(t, len(compact(t, cut)), budget)
	assert.NotContains(t, cut, "truncated", "no row the answer shows went: the summary's tables are not in it")
	assert.NotContains(t, cut, "rest_in")
	hyg, ok := cut["hygiene"].(map[string]any)
	require.True(t, ok)
	for _, table := range hygieneHeavy {
		assert.NotContains(t, hyg, table)
	}
	pages := kept
	for {
		next, ok := cut["review"].(map[string]any)["next_cursor"].(string)
		if !ok {
			break
		}
		cut = small.must(toolMemoryHealth, `{"bundle":"ops","review":"all","cursor":"`+next+`"}`)
		assert.LessOrEqual(t, len(compact(t, cut)), budget)
		assert.NotContains(t, cut, "truncated")
		assert.NotContains(t, cut, "rest_in")
		pages = append(pages, reviewPaths(t, cut)...)
	}
	assert.Equal(t, reviewOrder, pages, "the pages under the budget, end to end, are the review")
}

// A page's cursor compares the paths the review returns, and the candidates are ranked by them: two
// unlinked notes, `notes/a` and `notes/a-b`, are two pages of one candidate — the linter's own order
// is by the stored file — and neither is skipped nor answered twice.
func TestHealthReviewWalksThePathsItReturns(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	_, err := f.svc.CreateBundle(t.Context(), tokenAdmin, "pair", "A pair", "Two unlinked notes")
	require.NoError(t, err)
	f.put(t, "pair", "notes/a", "---\ntype: Note\ntitle: A\n---\n# A\n")
	f.put(t, "pair", "notes/a-b", "---\ntype: Note\ntitle: A B\n---\n# A B\n")

	var pages []string
	args := `{"bundle":"pair","review":"island","limit":1}`
	for range 5 {
		out := e.must(toolMemoryHealth, args)
		paths := reviewPaths(t, out)
		if len(pages) > 0 {
			require.Len(t, paths, 1, "a page of one candidate")
		}
		pages = append(pages, paths...)
		next, ok := out["review"].(map[string]any)["next_cursor"].(string)
		if !ok {
			break
		}
		args = `{"bundle":"pair","review":"island","limit":1,"cursor":"` + next + `"}`
	}
	assert.Equal(t, []string{"notes/a", "notes/a-b"}, pages, "two pages, a candidate each: both are answered and neither twice")
}

// At the floor of the byte budget a review that has nothing to answer is a page that fits: nothing is
// stale, the summary's rows go to the budget with the way they went, and the answer is within it.
func TestHealthReviewOfNothingAtTheFloor(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.CreateBundle(t.Context(), tokenAdmin, "wide", "A wide bundle", "Fresh concepts in many folders")
	require.NoError(t, err)
	for i, folder := range []string{"notes", "run", "docs", "faq"} {
		for j, typ := range []string{"Note", "How-to", "Term"} {
			name := folder[:1] + fmt.Sprintf("%02d", i*3+j)
			f.put(t, "wide", folder+"/"+name, "---\ntype: "+typ+"\ntitle: Fresh "+name+"\ndescription: A fresh one\ngenerated: { by: agent:"+
				string(rune('a'+j))+", at: \"2026-06-20T00:00:00Z\" }\n---\n# "+name+"\n\nFresh.\n")
		}
	}
	floor := &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, MaxResultBytes: 1024})), token: f.plain[tokenReader]}
	out := floor.must(toolMemoryHealth, `{"bundle":"wide","review":"stale","detail":true}`)
	rev, ok := out["review"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(0), rev["total"])
	assert.Equal(t, []any{}, rev["candidates"], "an empty list, never null and never an error")
	assert.NotContains(t, rev, "next_cursor")
	assert.Equal(t, true, out["truncated"], "the summary's rows went to the budget")
	assert.Equal(t, healthRestConsole, out["rest_in"])
	assert.LessOrEqual(t, len(compact(t, out)), 1024, "rest_in is said within the budget")
}

func TestTaskTools(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])

	first := e.must(toolTaskCreate, `{"bundle":"ops","title":"Write the changelog","body":"1. List the changes\n"}`)
	assert.Equal(t, "tasks/write-the-changelog", first[keyPath])
	assert.Equal(t, "open", first[keyStatus])
	assert.EqualValues(t, 1, first[keyVersion])
	second := e.must(toolTaskCreate, `{"bundle":"ops","title":"Deploy the release","path":"tasks/deploy","depends_on":["tasks/write-the-changelog"],"description":"Ship it"}`)
	assert.Equal(t, "tasks/deploy", second[keyPath])
	assert.Contains(t, e.fails(toolTaskCreate, `{"bundle":"ops","title":"Again","path":"tasks/deploy"}`), "Error: task_create: capsa: already exists: path tasks/deploy — task_update it after task_claim, or another path")
	assert.Contains(t, e.fails(toolTaskCreate, `{"bundle":"ops","title":"Bad","depends_on":["tasks/ghost"]}`), "not a task of the bundle")

	list := e.must(toolTaskList, `{"bundle":"ops"}`)
	tasks := list[keyTasks].([]any)
	require.Len(t, tasks, 2)
	// In path order: deploy, then the changelog it waits for.
	deploy := tasks[0].(map[string]any)
	assert.Equal(t, []any{"tasks/write-the-changelog"}, deploy["depends_on"])
	assert.Equal(t, []any{"tasks/write-the-changelog"}, deploy["blocked_by"])
	assert.Equal(t, false, deploy["ready"])
	assert.Equal(t, true, tasks[1].(map[string]any)["ready"])
	// Open tasks only, in path order.
	list = e.must(toolTaskList, `{"bundle":"ops","status":"open","prefix":"tasks/deploy"}`)
	assert.Len(t, list[keyTasks].([]any), 1)
	assert.Contains(t, e.fails(toolTaskList, `{"bundle":"ops","status":"pending"}`), "pending")

	// The queue hands out the one ready task, with the work and the lease.
	claim := e.must(toolTaskClaim, `{"bundle":"ops","next":true}`)
	task := claim["task"].(map[string]any)
	assert.Equal(t, "tasks/write-the-changelog", task[keyPath])
	assert.Equal(t, "in_progress", task[keyStatus])
	assert.Equal(t, "\n1. List the changes\n", strings.TrimPrefix(task["content"].(string), "---\ntype: Task\ntitle: Write the changelog\nstatus: in_progress\n---\n"),
		"content is the task's file: the work follows the frontmatter")
	assert.Equal(t, tokenWriter, task["holder"])
	assert.Contains(t, task["lease_expires_at"], "T")
	// Nothing else is ready: task null, not an error.
	idle := e.must(toolTaskClaim, `{"bundle":"ops","next":true}`)
	assert.Nil(t, idle["task"], "task: null when nothing is ready")
	assert.Contains(t, compact(t, idle), `"task":null`)
	// The blocked task cannot be claimed; the held one is renewed.
	assert.Contains(t, e.fails(toolTaskClaim, `{"bundle":"ops","path":"tasks/deploy"}`), "task is not ready")
	renewed := e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/write-the-changelog"}`)
	assert.Equal(t, true, renewed["renewed"])
	assert.EqualValues(t, 2, renewed["task"].(map[string]any)[keyVersion], "a renewal writes no version")

	// The default listing is the open work: a claimed task is in_progress and
	// leaves it until its status is asked for.
	list = e.must(toolTaskList, `{"bundle":"ops"}`)
	tasks = list[keyTasks].([]any)
	require.Len(t, tasks, 1, "the default is the open work")
	assert.Equal(t, "tasks/deploy", tasks[0].(map[string]any)[keyPath])
	assert.Empty(t, tasks[0].(map[string]any)["lease"], "deploy is not claimed")
	assert.Len(t, e.must(toolTaskList, `{"bundle":"ops","status":"all"}`)[keyTasks].([]any), 2, "all is every status")
	held := e.must(toolTaskList, `{"bundle":"ops","status":"in_progress"}`)[keyTasks].([]any)[0].(map[string]any)
	assert.Equal(t, "tasks/write-the-changelog", held[keyPath])
	assert.Equal(t, tokenWriter, held["lease"].(map[string]any)["holder"], "the listing shows the live lease")
	assert.Equal(t, false, held["ready"])
	assert.Equal(t, "in_progress", held[keyStatus])

	done := e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/write-the-changelog","action":"complete"}`)
	assert.Equal(t, "done", done[keyStatus])
	assert.EqualValues(t, 3, done[keyVersion])
	assert.Contains(t, e.fails(toolTaskUpdate, `{"bundle":"ops","path":"tasks/write-the-changelog","action":"complete"}`), "has no claim of this token")
	// The dependency done, the second task is ready; claimed and failed.
	list = e.must(toolTaskList, `{"bundle":"ops","status":"open"}`)
	assert.Equal(t, true, list[keyTasks].([]any)[0].(map[string]any)["ready"])
	claim = e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/deploy","holder":"worker-7"}`)
	assert.Equal(t, "worker-7", claim["task"].(map[string]any)["holder"])
	failed := e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/deploy","action":"fail","reason":"migration lock"}`)
	assert.Equal(t, "failed", failed[keyStatus])
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"tasks/deploy"}`)
	assert.Contains(t, get["content"], "## Outcome\n\nmigration lock")
	// Release puts a claimed task back.
	f.put(t, opsBundle, "tasks/third", "---\ntype: Task\ntitle: Third\n---\nThree.\n")
	e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/third"}`)
	released := e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"release"}`)
	assert.Equal(t, "open", released[keyStatus])
	f.put(t, opsBundle, "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	assert.Contains(t, e.fails(toolTaskUpdate, `{"bundle":"ops","path":"notes/plain","action":"release"}`), "not a task: notes/plain")
	assert.Contains(t, e.fails(toolTaskUpdate, `{"bundle":"ops","path":"notes/ghost","action":"release"}`), "not found")

	// Tasks stay out of memory_list: notes/plain (put above) is current knowledge and the only concept
	// it shows — tasks are not current knowledge.
	assert.Len(t, e.must(toolMemoryList, `{"bundle":"ops"}`)["concepts"].([]any), 1, "memory_list leaves tasks out")
	assert.Len(t, e.must(toolMemoryList, `{"bundle":"ops","include_deprecated":true}`)["concepts"].([]any), 4, "and lists them on request")
	reader := f.endpoint(t, f.plain[tokenReader])
	assert.Len(t, reader.must(toolTaskList, `{"bundle":"ops","status":"all"}`)[keyTasks].([]any), 3)
	assert.Contains(t, reader.fails(toolTaskClaim, `{"bundle":"ops","next":true}`), `no "write" scope`)

	// Cancel and reopen: any writer cancels an open task and
	// reopens a closed one — a new version each; the reader does neither.
	cancelled := e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"cancel"}`)
	assert.Equal(t, "cancelled", cancelled[keyStatus])
	assert.Equal(t, intOf(released[keyVersion])+1, intOf(cancelled[keyVersion]))
	assert.Contains(t, reader.fails(toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"reopen"}`), `no "write" scope`)
	reopened := e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"reopen"}`)
	assert.Equal(t, "open", reopened[keyStatus])
	assert.Equal(t, intOf(released[keyVersion])+2, intOf(reopened[keyVersion]))

	// The journal: a note is a node behind the task; the holder's lands, a fresh claim's answer carries
	// the newest back, a read-scope token cannot leave one, another token's is refused with the holder
	// named, and the byte budget cuts the last.
	for i := range 12 {
		note := e.must(toolTaskNote, fmt.Sprintf(`{"bundle":"ops","path":"tasks/third","text":"note %02d %s"}`, i, strings.Repeat("x", 200)))
		assert.Equal(t, "tasks/third", note[keyPath])
		assert.Positive(t, note["note"].(map[string]any)["id"])
		assert.Contains(t, note["note"].(map[string]any), "at")
		assert.NotContains(t, note["note"], "text", "the answer does not echo the text")
		assert.NotContains(t, note, "lease_expires_at", "an open task: the note renews no lease")
	}
	assert.Contains(t, reader.fails(toolTaskNote, `{"bundle":"ops","path":"tasks/third","text":"x"}`), `no "write" scope`)
	assert.Contains(t, e.fails(toolTaskNote, `{"bundle":"ops","path":"tasks/ghost","text":"x"}`), "not found")
	assert.Contains(t, e.fails(toolTaskNote, `{"bundle":"ops","path":"notes/plain","text":"x"}`), "not a task: notes/plain")
	rivalPlain, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "rival", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	rival := f.endpoint(t, rivalPlain)

	// A fresh claim reads the journal's head back in its own request.
	claimedAgain := e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/third"}`)
	notes := claimedAgain["task"].(map[string]any)["notes"].([]any)
	assert.Equal(t, true, notes[len(notes)-1].(map[string]any)["truncated"], "the last one is cut")
	assert.Less(t, len(notes), 12, "not every note fits")
	assert.NotContains(t, notes[0], "truncated", "the newest ones are whole")
	// The holder notes freely; another token's note names the holder.
	last := e.must(toolTaskNote, `{"bundle":"ops","path":"tasks/third","text":"the last word"}`)
	assert.Contains(t, rival.fails(toolTaskNote, `{"bundle":"ops","path":"tasks/third","text":"rival"}`), "held by writer until")
	// A renewal sends no request more: it carries no notes, as before.
	renewed = e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/third"}`)
	assert.NotContains(t, renewed["task"], "notes")
	// Released and claimed again, the newest note is the first of the page.
	e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/third","action":"release"}`)
	claimedAgain = e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/third"}`)
	notes = claimedAgain["task"].(map[string]any)["notes"].([]any)
	assert.Equal(t, last["note"].(map[string]any)["id"], notes[0].(map[string]any)["id"], "newest first")
	assert.Equal(t, "the last word", notes[0].(map[string]any)["text"])
	assert.Equal(t, f.token(t, tokenWriter).ID, notes[0].(map[string]any)["actor"], "a note names the token by its id, as an audit row does")
	// The listing counts the journal per task: the tasks without one say 0.
	listed := reader.must(toolTaskList, `{"bundle":"ops","status":"all"}`)[keyTasks].([]any)
	for _, row := range listed {
		task := row.(map[string]any)
		if task[keyPath] == "tasks/third" {
			assert.EqualValues(t, 13, task["notes"], "twelve notes and the last word")
		} else {
			assert.EqualValues(t, 0, task["notes"], "%s has no journal", task[keyPath])
		}
	}

	// Pages: a cursor walks the listing and is bound to it.
	for i := range 25 {
		f.put(t, opsBundle, "tasks/t-"+pad(i), "---\ntype: Task\ntitle: T"+pad(i)+"\n---\nT.\n")
	}
	seen := map[string]bool{}
	cursor := ""
	for range 10 {
		args := `{"bundle":"ops","status":"all","limit":10`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page := e.must(toolTaskList, args+`}`)
		for _, task := range page[keyTasks].([]any) {
			seen[task.(map[string]any)[keyPath].(string)] = true
		}
		next, _ := page["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	assert.Len(t, seen, 28, "every task came through the pages")
	assert.Contains(t, e.fails(toolTaskList, `{"bundle":"ops","status":"done","cursor":`+js(cursor)+`}`), "another listing")
}

// The listing carries the board's order: every task answers a numeric rank, and a task created
// later ranks after an earlier one. The reorder itself is the admin API's alone.
func TestTaskListCarriesRank(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])

	e.must(toolTaskCreate, `{"bundle":"ops","title":"First","body":"1."}`)
	e.must(toolTaskCreate, `{"bundle":"ops","title":"Second","body":"2."}`)

	tasks := e.must(toolTaskList, `{"bundle":"ops"}`)[keyTasks].([]any)
	require.Len(t, tasks, 2)
	ranks := map[string]float64{}
	for _, item := range tasks {
		m := item.(map[string]any)
		rank, ok := m["rank"].(float64)
		require.True(t, ok, "%s: rank is a number, got %v", m[keyPath], m["rank"])
		assert.Positive(t, rank, "%s carries a rank from its creation", m[keyPath])
		ranks[m[keyPath].(string)] = rank
	}
	assert.Greater(t, ranks["tasks/second"], ranks["tasks/first"], "created later, ranked later")
}

// memory_whoami carries the server's version and a hash of what decides
// the catalog, so a client can tell a new catalog (CAPSA_TOOLS edited, an
// upgrade, new instructions) from the one it cached — without a tools/list.
func TestWhoamiTellsTheCatalog(t *testing.T) {
	f := newFixture(t)
	base := New(f.svc, &Options{Version: baseVersion, Instructions: "a", Groups: []string{groupMemory}})
	who := f.served(t, base, f.plain[tokenReader]).must(toolMemoryWhoami, `{}`)
	assert.Equal(t, baseVersion, who[keyVersion])
	hash, _ := who["catalog_hash"].(string)
	require.Len(t, hash, 16, "eight bytes in hex")
	// The same inputs: the same hash. A changed version, instructions or
	// groups: another one.
	same := New(f.svc, &Options{Version: baseVersion, Instructions: "a", Groups: []string{groupMemory}})
	assert.Equal(t, hash, f.served(t, same, f.plain[tokenReader]).must(toolMemoryWhoami, `{}`)["catalog_hash"])
	for name, srv := range map[string]*Server{
		keyVersion:      New(f.svc, &Options{Version: "1.2.4", Instructions: "a", Groups: []string{groupMemory}}),
		keyInstructions: New(f.svc, &Options{Version: baseVersion, Instructions: "b", Groups: []string{groupMemory}}),
		"groups":        New(f.svc, &Options{Version: baseVersion, Instructions: "a", Groups: []string{groupMemory, "lint"}}),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotEqual(t, hash, f.served(t, srv, f.plain[tokenReader]).must(toolMemoryWhoami, `{}`)["catalog_hash"])
		})
	}
}

// The feed's shape is the store's Change — identifiers and a version, never
// content — and the input reads the schema's names.
func TestChangesShape(t *testing.T) {
	page := changesOutput{Changes: []service.Change{{Cursor: 1725, At: time.Unix(1_765_000_000, 0).UTC(), Kind: "concept.put", Actor: tokenWriter, Bundle: opsBundle, Path: "hosts/x", Version: 3}}}
	raw := compact(t, page)
	for _, key := range []string{`"cursor":1725`, `"kind":"concept.put"`, `"actor":"writer"`, `"bundle":"ops"`, `"path":"hosts/x"`, `"version":3`, `"has_more":false`, `"next_cursor":0`} {
		assert.Contains(t, raw, key)
	}
	assert.NotContains(t, raw, "content")
	var in changesInput
	require.NoError(t, json.Unmarshal([]byte(`{"since":1725,"limit":50,"bundle":"ops"}`), &in))
	assert.Equal(t, int64(1725), *in.Since)
	var absent changesInput
	require.NoError(t, json.Unmarshal([]byte(`{"limit":50}`), &absent))
	assert.Nil(t, absent.Since, "an absent since is a baseline at the head")
}

// keysOf lists a JSON object's keys, sorted.
func keysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// served is the endpoint of srv on a real server, as a fixture would make it.
func (f *fixture) served(t *testing.T, srv *Server, token string) *endpoint {
	t.Helper()
	return &endpoint{t: t, url: served(t, srv), token: token}
}

// task_note by the holder of a live lease renews it and answers the new end; the note of a token that holds
// no live lease — an open task, or a lease that ran out — renews nothing and answers the end of no lease.
func TestTaskNoteRenewsTheHoldersLease(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	e.must(toolTaskCreate, `{"bundle":"ops","title":"First","path":"tasks/first"}`)
	open := e.must(toolTaskNote, `{"bundle":"ops","path":"tasks/first","text":"before the claim"}`)
	assert.NotContains(t, open, "lease_expires_at", "an open task: no lease to renew")

	claimed := e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/first"}`)
	before := claimed["task"].(map[string]any)["lease_expires_at"].(string)
	noted := e.must(toolTaskNote, `{"bundle":"ops","path":"tasks/first","text":"halfway"}`)
	until, ok := noted["lease_expires_at"].(string)
	require.True(t, ok, "the holder's note answers the lease it renewed: %v", noted)
	claimedAt, err := time.Parse(time.RFC3339Nano, before)
	require.NoError(t, err)
	renewedTo, err := time.Parse(time.RFC3339Nano, until)
	require.NoError(t, err)
	assert.False(t, renewedTo.Before(claimedAt), "the end moves on, never back")
	assert.EqualValues(t, 2, e.must(toolMemoryGet, `{"bundle":"ops","path":"tasks/first"}`)[keyVersion], "a note and its renewal write no version")

	// A release takes the lease with it: the next note renews nothing.
	e.must(toolTaskUpdate, `{"bundle":"ops","path":"tasks/first","action":"release"}`)
	released := e.must(toolTaskNote, `{"bundle":"ops","path":"tasks/first","text":"after the release"}`)
	assert.NotContains(t, released, "lease_expires_at", "no lease of this token stands")
}

// The text of an append may open with its own section's heading line: the tool answers the append and
// the body holds the heading once. A heading the text doubles is refused naming the text, never as a
// heading the body has when it has none.
func TestMemoryEditAppendWithItsOwnHeadingLine(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	const file = "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/restore","content":`+js(file)+`}`)
	edit := func(args string) map[string]any {
		return e.must(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore",`+args+`}`)
	}
	content := func() string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)["content"].(string)
	}

	r := edit(`"section":"## Rollback","append":true,"content":"### Rollback\n\nRun the rollback script."`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(2), "changed": true, "op": "append"}, r)
	assert.True(t, strings.HasSuffix(content(), "## Rollback\n\nRun the rollback script.\n"), "the heading once, at the level section names: %q", content())

	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","append":true,"content":"### Step\n\none\n\n### Step\n\ntwo"}`),
		`the text you append carries the heading "Step" twice under "Restore > Verify"`)
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","append":true,"content":"## Backup\n\nfrom the text"}`),
		`the text you append carries the heading "Backup", which exists under "Restore"`)
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","append":true,"content":"## Verify"}`),
		"an append needs the text under the heading")
	assert.EqualValues(t, 2, e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)[keyVersion], "a refusal writes no version")
}

// task_claim takes its two forms as a client sends them: `next: false` beside a path is the path's
// form, an empty `path` beside `next: true` the queue's; a call naming neither, or a path with
// `next: true`, is refused in words that say what to send.
func TestTaskClaimTakesItsTwoFormsAsSent(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	e.must(toolTaskCreate, `{"bundle":"ops","title":"First","path":"tasks/first"}`)
	e.must(toolTaskCreate, `{"bundle":"ops","title":"Second","path":"tasks/second"}`)

	byPath := e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/second","next":false}`)
	assert.Equal(t, "tasks/second", byPath["task"].(map[string]any)[keyPath])
	assert.Nil(t, byPath["renewed"], "a fresh claim")
	assert.Equal(t, true, e.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/second","next":false}`)["renewed"], "the holder's second claim renews")

	byNext := e.must(toolTaskClaim, `{"bundle":"ops","path":"","next":true}`)
	assert.Equal(t, "tasks/first", byNext["task"].(map[string]any)[keyPath], "the queue's first: the lowest rank")

	assert.Contains(t, e.fails(toolTaskClaim, `{"bundle":"ops","path":"tasks/first","next":true}`), "give path (this task) or next:true (the next ready task), not both")
	refusal := e.fails(toolTaskClaim, `{"bundle":"ops"}`)
	assert.Contains(t, refusal, "give path (this task) or next:true (the next ready task)")
	assert.NotContains(t, refusal, "anonymous", "the refusal says what to send, not the schema's shape")
}

// memory_edit replaces, appends, deletes or renames one section by its heading, as a new version,
// with the frontmatter untouched; an edit that changes nothing says so; a stale expected_version
// is refused with both versions; the combinations the schema cannot refuse are answered before
// anything is read.
func TestMemoryEdit(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	file := "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n\n## Rollback\n\nRun the rollback script.\n\n### Notes\n\nSlow on large sets.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/restore","content":`+js(file)+`}`)
	edit := func(args string) map[string]any {
		return e.must(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore",`+args+`}`)
	}
	content := func() string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)["content"].(string)
	}

	r := edit(`"section":"Rollback","content":"Run the rollback script, then verify."`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(2), "changed": true, "op": "replace"}, r)
	assert.Contains(t, content(), "## Rollback\n\nRun the rollback script, then verify.\n\n### Notes", "a replace keeps the subsections")

	r = edit(`"section":"Verify","append":true,"content":"Check the row counts."`)
	assert.EqualValues(t, 3, r[keyVersion])
	assert.Equal(t, "append", r["op"])
	assert.True(t, strings.HasSuffix(content(), "## Verify\n\nCheck the row counts.\n"), "appended at the end of the body: %q", content())

	r = edit(`"section":"Notes","rename":"Caveats"`)
	assert.Equal(t, "rename", r["op"])
	assert.EqualValues(t, 4, r[keyVersion])
	assert.Contains(t, content(), "### Caveats\n\nSlow on large sets.", "a rename keeps the text")

	// An edit that lands the text already there changes nothing and writes
	// no version.
	r = edit(`"section":"Verify","content":"Check the row counts."`)
	assert.Equal(t, false, r["changed"])
	assert.EqualValues(t, 4, r[keyVersion])

	r = edit(`"section":"Rollback","delete":true`)
	assert.Equal(t, "delete", r["op"])
	assert.EqualValues(t, 5, r[keyVersion])
	assert.NotContains(t, content(), "Rollback")
	assert.NotContains(t, content(), "Caveats", "a delete takes the subsections with it")
	assert.Contains(t, content(), "## Backup\n\nTake the backup first.", "the rest stays")

	// A stale expected_version: both versions named, nothing moves.
	before := content()
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","content":"x","expected_version":3}`), "is at version 5, not 3")
	assert.Equal(t, before, content())
	r = edit(`"section":"Verify","content":"Check the row counts, twice.","expected_version":5`)
	assert.EqualValues(t, 6, r[keyVersion])
	assert.Equal(t, true, r["changed"])

	// The combinations the schema cannot refuse.
	for args, want := range map[string]string{
		`"section":"Verify","content":"  "`:                            "a replace is section (the heading as memory_get outline shows it) + content (the section's whole new text); a new section is append: true, its heading in section, its text in content",
		`"content":"x"`:                                                "capsa: invalid section: section names the heading to edit — a replace carries its new text in content, a new section is append: true with its heading and text, a delete is delete: true and a rename is rename: the new heading, neither taking content",
		`"section":"New","append":true,"content":""`:                   "an append needs the new section's text in content",
		`"section":"Verify","delete":true,"content":"x"`:               "a delete is section + delete: true, a rename is section + rename: the new heading — neither takes content",
		`"section":"Verify","rename":"Other","content":"x"`:            "a delete is section + delete: true, a rename is section + rename: the new heading — neither takes content",
		`"section":"Verify","delete":true,"rename":"Other"`:            "a section is deleted or renamed, not both",
		`"section":"New","append":true,"delete":true,"content":"x"`:    "append takes a heading and text, nothing else",
		`"section":"New","append":true,"rename":"Other","content":"x"`: "append takes a heading and text, nothing else",
	} {
		t.Run(args, func(t *testing.T) {
			assert.Equal(t, "Error: memory_edit: "+want, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore",`+args+`}`))
		})
	}
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"Ghost","content":"x"}`), "Error: memory_edit: capsa: section not found: \"Ghost\"")
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/missing","section":"X","content":"x"}`), "not found")
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ghost","path":"runbooks/restore","section":"X","content":"x"}`), "bundle not found")
	// A call that names no operation is the handler's — the schema requires bundle and path alone; the rest
	// the schema refuses before it.
	assert.Equal(t, "Error: memory_edit: a replace is section (the heading as memory_get outline shows it) + content (the section's whole new text); a new section is append: true, its heading in section, its text in content", e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore"}`))
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"X","content":"x","expected_version":0}`), "expected_version")
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"X","content":"x","bunde":"y"}`), "bunde")

	// The frontmatter never moves; the reader may not; the listing has it
	// between memory_list and memory_store.
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)
	assert.Equal(t, "How-to", get[keyType])
	assert.Equal(t, "Restore", get[keyTitle])
	assert.Contains(t, f.endpoint(t, f.plain[tokenReader]).fails(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","content":"x"}`), `no "write" scope`)
	assert.Contains(t, mustNames(t, e), toolMemoryEdit)
}

// memory_edit substitutes a literal text inside one section: the answer says op substitute and how many occurrences
// changed, the other operations' answers carry no count, and every refusal names a key, a heading or a count — never
// a text of the body. The schema holds find and replace_with to their bounds.
func TestMemoryEditSubstitute(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	file := "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\nThe backup is nightly.\n\n## Rollback\n\nRun the rollback script.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/restore","content":`+js(file)+`}`)
	call := `{"bundle":"ops","path":"runbooks/restore",`
	edit := func(args string) map[string]any { return e.must(toolMemoryEdit, call+args+`}`) }
	content := func() string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)["content"].(string)
	}

	// The refusals come first and write nothing: a key, a heading or a count — never a text.
	for args, want := range map[string]string{
		`"section":"Backup","find":"nightly"`:                                            `Error: memory_edit: capsa: invalid section: find needs replace_with — an empty string removes the text, an absent key is no edit`,
		`"section":"Backup","find":"nightly","replace_with":"nightly"`:                   "Error: memory_edit: capsa: invalid section: the replacement is the text itself",
		`"section":"Backup","find":"nightly","replace_with":"x","content":"y"`:           "Error: memory_edit: capsa: invalid section: find replaces a text inside the section: it takes replace_with, not content, append, delete or rename",
		`"section":"Backup","find":"nightly","replace_with":"x","append":true`:           "Error: memory_edit: capsa: invalid section: find replaces a text inside the section: it takes replace_with, not content, append, delete or rename",
		`"section":"Backup","content":"y","all":true`:                                    "Error: memory_edit: capsa: invalid section: all replaces every occurrence of a text: name it in find",
		`"section":"Backup","find":"ackup","replace_with":"x"`:                           `Error: memory_edit: capsa: invalid section: the text stands 2 times in the section "Backup"; name all: true to replace every one`,
		`"section":"Rollback","find":"a secret sentence of the body","replace_with":"x"`: `Error: memory_edit: capsa: text not found: the text stands 0 times in the section "Rollback"; memory_get with section returns it as it is written`,
		`"section":"Ghost","find":"a secret sentence of the body","replace_with":"x"`:    `Error: memory_edit: capsa: section not found: "Ghost"`,
	} {
		t.Run(args, func(t *testing.T) {
			got := e.fails(toolMemoryEdit, call+args+`}`)
			assert.Contains(t, got, want)
			assert.NotContains(t, got, "a secret sentence of the body", "a refusal carries no text of the body")
		})
	}
	assert.Equal(t, file, content(), "a refused substitute writes nothing")

	// Once: case-sensitive, the heading and the other section untouched.
	r := edit(`"section":"Backup","find":"the backup","replace_with":"a snapshot"`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(2), "changed": true, "op": "substitute", "replaced": float64(1)}, r)
	assert.Equal(t, strings.Replace(file, "Take the backup first.", "Take a snapshot first.", 1), content(), "every other byte stands")

	// The four operations answer as before: no count stands in their answer.
	r = edit(`"section":"Rollback","content":"Run the rollback script, then verify."`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(3), "changed": true, "op": "replace"}, r)

	// all asked, the text allowed to go, the expected version honoured.
	r = edit(`"section":"Backup","find":"backup","replace_with":"","all":true,"expected_version":3`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(4), "changed": true, "op": "substitute", "replaced": float64(1)}, r)
	assert.Contains(t, content(), "## Backup\n\nTake a snapshot first.\nThe  is nightly.\n")
	assert.Contains(t, e.fails(toolMemoryEdit, call+`"section":"Backup","find":"is","replace_with":"was","expected_version":3}`), "is at version 4, not 3")

	// The schema's bounds: find is 1 to 4096 bytes; replace_with is bounded by the request's own bound.
	assert.Contains(t, e.fails(toolMemoryEdit, call+`"section":"Backup","find":"`+strings.Repeat("x", 4097)+`","replace_with":"y"}`), "find")
	assert.Contains(t, e.fails(toolMemoryEdit, call+`"section":"Backup","find":"","replace_with":"y"}`), "find")
	var schema struct {
		Properties map[string]struct {
			MinLength int `json:"minLength"`
			MaxLength int `json:"maxLength"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal([]byte(editSchema), &schema))
	assert.Equal(t, 1, schema.Properties["find"].MinLength)
	assert.Equal(t, 4096, schema.Properties["find"].MaxLength)
	assert.Equal(t, maxRequestBytes, schema.Properties["replace_with"].MaxLength, "the bound of a body is the bound of the request that carries it")
}

// memory_edit sets or clears one key of the frontmatter: the answer says op frontmatter and the key, the five
// operations' answers carry no key, and every refusal names the key or the reason — never a value. The schema
// holds set to one key of a string value and clear to a string of 1 to 256 characters.
func TestMemoryEditFrontmatter(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	file := "---\ntype: How-to\ntitle: Restore\nstale_after: 2026-03-01\ntags:\n  - a\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/restore","content":`+js(file)+`}`)
	call := `{"bundle":"ops","path":"runbooks/restore",`
	edit := func(args string) map[string]any { return e.must(toolMemoryEdit, call+args+`}`) }
	content := func() string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)["content"].(string)
	}
	const takes = "Error: memory_edit: capsa: invalid section: set or clear changes one key of the frontmatter: it takes no section, content, append, delete, rename, find, replace_with or all"

	// The refusals come first and write nothing: a key or a reason — never a value.
	for args, want := range map[string]string{
		`"set":{"stale_after":"2027-01-01"},"section":"Backup"`:      takes,
		`"clear":"tags","append":true,"section":"New","content":"x"`: takes,
		`"clear":"tags","find":"a","replace_with":"b","section":"X"`: takes,
		`"set":{"stale_after":"2027-01-01"},"clear":"tags"`:          "Error: memory_edit: capsa: invalid section: set and clear take one key each, not both",
		`"set":{"x-reviewer":"a\nb"}`:                                "Error: memory_edit: capsa: invalid section: the value of x-reviewer is one line, as you write it; a block is memory_store's",
		`"set":{"verified":"human:bob"}`:                             "Error: memory_edit: capsa: invalid section: verified is the administrator's: a person confirms a document",
		`"set":{"generated":"human:bob"}`:                            "Error: memory_edit: capsa: invalid section: generated is the record of a document's making: memory_store stores it as the author wrote it, and capsa renews it under a badge",
		`"set":{"status":"stable"}`:                                  "Error: memory_edit: capsa: invalid section: status is the model's: memory_deprecate retires a concept, and the task tools write a task's status",
		`"set":{"x-capsa-rank":"3"}`:                                 "Error: memory_edit: capsa: invalid section: x-capsa-rank is a task's field: the task tools write a task's fields",
		`"clear":"lease_until"`:                                      "Error: memory_edit: capsa: invalid section: lease_until is a task's lease: the task tools write a task's fields",
		`"clear":"ghost"`:                                            `Error: memory_edit: capsa: invalid section: the frontmatter has no key "ghost" to clear`,
		`"set":{"x-broken":"[unterminated zz-quiet-value"}`:          `Error: memory_edit: capsa: frontmatter does not parse after setting "x-broken"`,
		`"set":{"\"status\"":"deprecated"}`:                          "Error: memory_edit: capsa: invalid section: " + plainKeyRule + ` — "\"status\"" is not one`,
		`"set":{"status ":"deprecated"}`:                             "Error: memory_edit: capsa: invalid section: " + plainKeyRule + ` — "status " is not one`,
		`"clear":"tags "`:                                            "Error: memory_edit: capsa: invalid section: " + plainKeyRule + ` — "tags " is not one`,
		`"set":{"x-note":"one\u0085status: deprecated"}`:             "Error: memory_edit: capsa: invalid section: the value of x-note is one line, as you write it; a block is memory_store's",
		`"set":{"x-note":"one\u2028status: deprecated"}`:             "Error: memory_edit: capsa: invalid section: the value of x-note is one line, as you write it; a block is memory_store's",
	} {
		t.Run(args, func(t *testing.T) {
			got := e.fails(toolMemoryEdit, call+args+`}`)
			assert.Contains(t, got, want)
			assert.NotContains(t, got, "zz-quiet-value", "a refusal carries no value")
			assert.NotContains(t, got, "[unterminated", "a refusal carries no value")
			assert.NotContains(t, got, "deprecated", "a refusal carries no value")
		})
	}
	assert.Equal(t, file, content(), "a refused set writes nothing")
	assert.NotContains(t, content(), "status: deprecated", "a status behind a line break never reaches the file")

	// A key past the bound is refused by the rule and not named: the answer stays inside the byte budget.
	long := e.fails(toolMemoryEdit, call+`"set":{"`+strings.Repeat("k", 40000)+`":"v"}`+`}`)
	assert.Contains(t, long, "Error: memory_edit: capsa: invalid section: "+plainKeyRule)
	assert.Less(t, len(long), 512, "no answer echoes a key of 40000 characters")
	// A key whose quoted form is past the bound is not named: a control character is escaped four bytes wide.
	nul := e.fails(toolMemoryEdit, call+`"set":{"`+strings.Repeat("\\u0000", 256)+`":"v"}`+`}`)
	assert.Contains(t, nul, "Error: memory_edit: capsa: invalid section: "+plainKeyRule)
	assert.NotContains(t, nul, "x00", "a key whose quoted form is past the bound is not named")
	assert.Less(t, len(nul), 512)
	assert.Equal(t, file, content(), "and nothing is written")

	// Set in place: the line where it stands; every other byte stands.
	r := edit(`"set":{"stale_after":"2027-01-01"}`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(2), "changed": true, "op": "frontmatter", "key": "stale_after"}, r)
	stamped := strings.Replace(file, "stale_after: 2026-03-01\n", "stale_after: 2027-01-01\n", 1)
	assert.Equal(t, stamped, content(), "every other byte stands")

	// A retried set lands the line already there: no version.
	r = edit(`"set":{"stale_after":"2027-01-01"}`)
	assert.Equal(t, false, r["changed"])
	assert.EqualValues(t, 2, r[keyVersion])

	// A new key as the last line, before the closing delimiter.
	r = edit(`"set":{"x-reviewer":"ops"}`)
	assert.Equal(t, "x-reviewer", r["key"])
	assert.Equal(t, "frontmatter", r["op"])
	assert.Equal(t, strings.Replace(stamped, "  - a\n---", "  - a\nx-reviewer: ops\n---", 1), content())

	// A block value cleared with its lines; the expected version honoured.
	r = edit(`"clear":"tags","expected_version":3`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(4), "changed": true, "op": "frontmatter", "key": "tags"}, r)
	assert.Equal(t, strings.Replace(stamped, "tags:\n  - a\n", "x-reviewer: ops\n", 1), content())

	// A key's line is the line the parser gives its node: `title: secret` inside the scalar of another key is no
	// key — a set adds it as the block's last line, the scalar standing byte for byte, and a clear is refused.
	const quoted = "---\ntype: How-to\nx-quoted: \"hello\ntitle: secret\nend\"\nowner: team\n---\n# Quoted\n\nText.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/quoted","content":`+js(quoted)+`}`)
	at := `{"bundle":"ops","path":"runbooks/quoted",`
	quotedNow := func() string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/quoted"}`)["content"].(string)
	}
	assert.Contains(t, e.fails(toolMemoryEdit, at+`"clear":"title"}`), `the frontmatter has no key "title" to clear`)
	assert.Equal(t, quoted, quotedNow(), "the refused clear writes nothing")
	r = e.must(toolMemoryEdit, at+`"set":{"title":"changed"}}`)
	assert.Equal(t, [4]any{opsBundle, "runbooks/quoted", float64(2), true}, [4]any{r[keyBundle], r[keyPath], r[keyVersion], r["changed"]})
	assert.Equal(t, [2]any{"frontmatter", "title"}, [2]any{r["op"], r["key"]})
	assert.Equal(t, strings.Replace(quoted, "owner: team\n---", "owner: team\ntitle: changed\n---", 1), quotedNow(), "the scalar stands byte for byte, and the key is the block's last line")
	r = e.must(toolMemoryEdit, at+`"set":{"x-quoted":"plain"}}`)
	assert.Equal(t, "x-quoted", r["key"])
	assert.Equal(t, "---\ntype: How-to\nx-quoted: plain\nowner: team\ntitle: changed\n---\n# Quoted\n\nText.\n", quotedNow(), "the scalar's lines are replaced with its key's line")

	// The guard: after the splice every other key reads as it did and the key as the caller wrote it, or the edit
	// is refused — an error naming the key, never a value — and nothing is written.
	const keep = "---\ntype: How-to\ndescription: |+\n  Keep\nx: old\n\nowner: team\n---\n# Keep\n\nText.\n"
	const anchor = "---\ntype: How-to\nowner: &g team\nx: old\ntitle: *g\n---\n# Anchor\n\nText.\n"
	const ended = "---\ntype: How-to\nx: old\n...\n---\n# End\n\nText.\n"
	for path, text := range map[string]string{"runbooks/kept": keep, "runbooks/anchored": anchor, "runbooks/ended": ended} {
		e.must(toolMemoryStore, `{"bundle":"ops","path":"`+path+`","content":`+js(text)+`}`)
	}
	now := func(path string) string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)["content"].(string)
	}
	for _, c := range []struct{ path, args, want string }{
		{"runbooks/kept", `"clear":"x"`, `Error: memory_edit: capsa: invalid section: clearing "x" would change another key of the frontmatter`},
		{"runbooks/anchored", `"set":{"x":"&g revised"}`, `Error: memory_edit: capsa: invalid section: setting "x" would change another key of the frontmatter`},
		{"runbooks/anchored", `"set":{"x":"*g"}`, `Error: memory_edit: capsa: invalid section: setting "x" would not read as written`},
	} {
		got := e.fails(toolMemoryEdit, `{"bundle":"ops","path":"`+c.path+`",`+c.args+`}`)
		assert.Contains(t, got, c.want)
		for _, value := range []string{"Keep", "team", "old", "revised"} {
			assert.NotContains(t, got, value, "a refusal names the key and never a value")
		}
	}
	assert.Equal(t, keep, now("runbooks/kept"), "a refused clear writes nothing")
	assert.Equal(t, anchor, now("runbooks/anchored"), "and a refused set")

	// A new key lands above the document's end, and the last key's clear leaves the end standing.
	r = e.must(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/ended","set":{"x":"new"}}`)
	assert.Equal(t, [4]any{opsBundle, "runbooks/ended", float64(2), true}, [4]any{r[keyBundle], r[keyPath], r[keyVersion], r["changed"]})
	assert.Equal(t, [2]any{"frontmatter", "x"}, [2]any{r["op"], r["key"]})
	assert.Equal(t, "---\ntype: How-to\nx: new\n...\n---\n# End\n\nText.\n", now("runbooks/ended"))
	r = e.must(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/ended","clear":"x"}`)
	assert.Equal(t, [2]any{float64(3), true}, [2]any{r[keyVersion], r["changed"]})
	assert.Equal(t, "---\ntype: How-to\n...\n---\n# End\n\nText.\n", now("runbooks/ended"))

	// The document's end ends the span of a block scalar too: a comment indented deeper after it stays.
	const after = "---\ntype: How-to\nx: |\n  old\n...\n  # keep\n---\n# End\n\nText.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/after","content":`+js(after)+`}`)
	r = e.must(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/after","clear":"x"}`)
	assert.Equal(t, [2]any{"x", true}, [2]any{r["key"], r["changed"]})
	assert.Equal(t, "---\ntype: How-to\n...\n  # keep\n---\n# End\n\nText.\n", now("runbooks/after"))
	e.must(toolMemoryEdit, `{"bundle":"ops","path":"runbooks/after","set":{"x":"new"}}`)
	assert.Equal(t, "---\ntype: How-to\nx: new\n...\n  # keep\n---\n# End\n\nText.\n", now("runbooks/after"), "an absent key lands above the document's end")

	// The five operations answer as before: no key stands in their answer.
	r = edit(`"section":"Backup","content":"Take two backups first."`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(5), "changed": true, "op": "replace"}, r)

	// A task's frontmatter is the task tools'.
	e.must(toolTaskCreate, `{"bundle":"ops","title":"guarded"}`)
	assert.Contains(t, e.fails(toolMemoryEdit, `{"bundle":"ops","path":"tasks/guarded","clear":"x-capsa-rank"}`), "Error: memory_edit: tasks/guarded is a task: its frontmatter is written by the task tools (task_update; task_create), not memory_edit")
	assert.Contains(t, f.endpoint(t, f.plain[tokenReader]).fails(toolMemoryEdit, call+`"set":{"title":"x"}}`), `no "write" scope`)

	// The schema's bounds: set is one key of a string value; clear is a string of 1 to 256 characters.
	for args, name := range map[string]string{
		`"set":{"title":"x","tags":"y"}`: "set",
		`"set":{}`:                       "set",
		`"set":{"title":1}`:              "set",
		`"clear":""`:                     "clear",
		`"clear":"` + strings.Repeat("x", 257) + `"`: "clear",
	} {
		assert.Contains(t, e.fails(toolMemoryEdit, call+args+`}`), name)
	}
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			MinProperties int    `json:"minProperties"`
			MaxProperties int    `json:"maxProperties"`
			MinLength     int    `json:"minLength"`
			MaxLength     int    `json:"maxLength"`
			Description   string `json:"description"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal([]byte(editSchema), &schema))
	assert.Equal(t, []string{"bundle"}, schema.Required, "a frontmatter key is set without a section; a path is the single form's alone — an item of items carries its own")
	assert.Equal(t, [2]int{1, 1}, [2]int{schema.Properties["set"].MinProperties, schema.Properties["set"].MaxProperties})
	assert.Equal(t, [2]int{1, 256}, [2]int{schema.Properties["clear"].MinLength, schema.Properties["clear"].MaxLength})
	// A key's bound is written where a value's is: no schema keyword names it for a property's name,
	// so the description says it — the bound the handler refuses by, without echoing the key.
	assert.Contains(t, schema.Properties["set"].Description, fmt.Sprintf("one key of at most %d characters", maxKeyBytes))
}

// memory_deprecate takes expected_version: a stale one is refused with both
// versions; the schema refuses anything below 1 — a deprecation makes no
// sense for a concept that does not exist.
func TestDeprecateExpectedVersion(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "hosts/old", "---\ntype: Host\n---\nOld.\n")
	assert.Contains(t, e.fails(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/old","expected_version":7}`), "is at version 1, not 7")
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"hosts/old"}`)
	assert.Equal(t, statusStable, get[keyStatus], "a refused deprecation changed nothing")
	assert.Contains(t, e.fails(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/old","expected_version":0}`), "expected_version")
	dep := e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/old","expected_version":1}`)
	assert.Equal(t, "deprecated", dep[keyStatus])
	assert.EqualValues(t, 2, dep[keyVersion])
	// Repeated with the new version: the same content, no new version.
	dep = e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/old","expected_version":2}`)
	assert.EqualValues(t, 2, dep[keyVersion])
}

// memory_changes is the feed over the audit log: a baseline at the head when since is absent, a
// page oldest first with its cursor, the actor on a row, the bundle filter, the token's
// restriction, the byte budget, and a cursor past the head.
func TestMemoryChanges(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	reader := f.endpoint(t, f.plain[tokenReader])
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\n---\nA.\n")

	// A baseline: no changes, next_cursor at the head; the next call from
	// there hears only what comes next.
	base := e.must(toolMemoryChanges, `{}`)
	assert.Empty(t, base["changes"])
	assert.Equal(t, false, base["has_more"])
	head, ok := base["next_cursor"].(float64)
	require.True(t, ok)
	assert.Greater(t, head, float64(0), "the head of the log, after the write above")
	nothing := e.must(toolMemoryChanges, `{"since":`+jsonNumber(head)+`}`)
	assert.Empty(t, nothing["changes"])
	assert.Equal(t, int(head), intOf(nothing["next_cursor"]))

	// Writes through other tools: a put, an edit, a deprecation, a task.
	e.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/b","content":"---\ntype: Host\n---\n# B\n\nB.\n"}`)
	e.must(toolMemoryEdit, `{"bundle":"ops","path":"hosts/b","section":"B","content":"B, edited."}`)
	e.must(toolTaskCreate, `{"bundle":"ops","title":"Check","body":"Check it."}`)
	e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/b","superseded_by":"hosts/a"}`)
	page := e.must(toolMemoryChanges, `{"since":`+jsonNumber(head)+`}`)
	rows := page["changes"].([]any)
	require.Len(t, rows, 4, "a write that changed nothing is not a change; each change is a row")
	assert.Equal(t, false, page["has_more"])
	kinds := make([]string, 0, len(rows))
	var last float64
	for i, r := range rows {
		m := r.(map[string]any)
		kinds = append(kinds, m[keyKind].(string))
		assert.Equal(t, opsBundle, m[keyBundle])
		assert.Equal(t, tokenWriter, m["actor"], "the token's name, so a client can skip itself")
		assert.Equal(t, f.token(t, tokenWriter).ID, m["token_id"], "the token's id beside its name: two tokens of one name are told apart")
		assert.GreaterOrEqual(t, m["cursor"].(float64), last, "oldest first")
		if i > 0 {
			assert.Greater(t, m["cursor"].(float64), last)
		}
		last = m["cursor"].(float64)
		for _, key := range []string{"cursor", "at", keyKind, "actor", "token_id", keyBundle, keyPath, keyVersion} {
			assert.Contains(t, m, key, key)
		}
		assert.NotContains(t, m, "content")
	}
	assert.Equal(t, []string{"concept.put", "concept.edit", "task.create", "concept.deprecate"}, kinds)
	assert.Equal(t, "hosts/b", rows[0].(map[string]any)[keyPath])
	assert.EqualValues(t, 1, rows[0].(map[string]any)[keyVersion])
	assert.EqualValues(t, 2, rows[1].(map[string]any)[keyVersion], "the version after the edit")
	assert.Equal(t, "tasks/check", rows[2].(map[string]any)[keyPath])
	assert.Equal(t, int(last), intOf(page["next_cursor"]), "the last page ends at its last row — or at the head, which is past it")

	// Pages: a limit cuts, has_more says so, and the cursor resumes right
	// after the last row shown.
	p1 := e.must(toolMemoryChanges, `{"since":`+jsonNumber(head)+`,"limit":3}`)
	assert.Len(t, p1["changes"].([]any), 3)
	assert.Equal(t, true, p1["has_more"])
	assert.Equal(t, rows[2].(map[string]any)["cursor"], p1["next_cursor"])
	p2 := e.must(toolMemoryChanges, `{"since":`+jsonNumber(p1["next_cursor"])+`}`)
	assert.Len(t, p2["changes"].([]any), 1)
	assert.Equal(t, false, p2["has_more"])

	// Since 0 is the beginning: everything the token may see, the fixture's
	// writes included.
	all := e.must(toolMemoryChanges, `{"since":0,"limit":500}`)
	assert.GreaterOrEqual(t, len(all["changes"].([]any)), 4)
	assert.Equal(t, "concept.put", all["changes"].([]any)[0].(map[string]any)[keyKind])

	// A bundle narrows; a foreign or unknown bundle answers as unknown.
	f.put(t, "beta", "x", "---\ntype: Note\n---\nX.\n")
	opsOnly := e.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`)
	for _, r := range opsOnly["changes"].([]any) {
		assert.Equal(t, opsBundle, r.(map[string]any)[keyBundle])
	}
	assert.Contains(t, e.fails(toolMemoryChanges, `{"bundle":"ghost"}`), "Error: memory_changes: capsa: bundle not found: ghost")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	rw := f.endpoint(t, restricted)
	assert.Contains(t, rw.fails(toolMemoryChanges, `{"bundle":"beta"}`), "bundle not found: beta", "a foreign bundle answers as unknown")
	feed := rw.must(toolMemoryChanges, `{"since":0}`)
	for _, r := range feed["changes"].([]any) {
		assert.Equal(t, opsBundle, r.(map[string]any)[keyBundle], "a foreign bundle's change never appears")
	}

	// A reader may use it; the schema refuses a string and a negative.
	assert.NotEmpty(t, reader.must(toolMemoryChanges, `{"since":0}`)["changes"])
	assert.Contains(t, reader.fails(toolMemoryChanges, `{"since":"1725"}`), "since")
	assert.Contains(t, reader.fails(toolMemoryChanges, `{"since":-1}`), "since")

	assert.Contains(t, reader.fails(toolMemoryChanges, `{"limit":0}`), keyLimit)

	// The byte budget cuts a page, and the cursor follows the last row kept.
	tight := New(f.svc, &Options{Version: testVersion, MaxResultBytes: 400})
	te := &endpoint{t: t, url: served(t, tight), token: f.plain[tokenReader]}
	cut := te.must(toolMemoryChanges, `{"since":0,"limit":500}`)
	assert.LessOrEqual(t, len(compact(t, cut)), 400)
	assert.Equal(t, true, cut["has_more"])
	kept := cut["changes"].([]any)
	require.NotEmpty(t, kept)
	assert.Equal(t, kept[len(kept)-1].(map[string]any)["cursor"], cut["next_cursor"], "the next page starts right after the last row kept")

	// A budget that cannot hold one row is refused — not an empty page a
	// client would read as "nothing changed". The refusal is within the budget
	// too (docs/mcp.md §4): under one this small its own text is cut, and its
	// head names the budget.
	tiny := New(f.svc, &Options{Version: testVersion, MaxResultBytes: 60})
	te2 := &endpoint{t: t, url: served(t, tiny), token: f.plain[tokenReader]}
	refused := te2.fails(toolMemoryChanges, `{"since":0}`)
	assert.Contains(t, refused, "the byte budget (", "an error naming the budget, not an empty page")
	assert.Contains(t, refused, markerAt, "the refusal's text is within the budget")
	// A baseline needs no row: it fits anywhere.
	assert.Empty(t, te2.must(toolMemoryChanges, `{}`)["changes"])

	// A cursor past the head comes back with the head: nothing is lost, and
	// a client that asked too far is pulled back to where the log ends.
	ahead := e.must(toolMemoryChanges, `{"since":`+jsonNumber(last+1000)+`}`)
	assert.Empty(t, ahead["changes"])
	assert.GreaterOrEqual(t, ahead["next_cursor"].(float64), last)
	assert.Less(t, ahead["next_cursor"].(float64), last+1000)

	// The feed says what the write was: the fifteen kinds are the service's —
	// fourteen through the tools, the reorder's through the admin API.
}

// memory_changes with a path is the feed of one concept: its rows alone, oldest first, and a page cut by
// the limit resumes right after its last row. A path the bundle does not hold is an empty page — the feed
// never says whether a concept exists — a path with no bundle is refused, and a bundle the token may not
// read answers as unknown.
func TestMemoryChangesOfOneConcept(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\n---\nA.\n")
	e.must(toolMemoryStore, `{"bundle":"ops","path":"hosts/b","content":"---\ntype: Host\n---\n# B\n\nB.\n"}`)
	e.must(toolMemoryEdit, `{"bundle":"ops","path":"hosts/b","section":"B","content":"B, edited."}`)
	e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/b","superseded_by":"hosts/a"}`)

	page := e.must(toolMemoryChanges, `{"since":0,"bundle":"ops","path":"hosts/b"}`)
	rows := page["changes"].([]any)
	require.Len(t, rows, 3, "the concept's put, edit and deprecation; the other concept's put is not among them")
	kinds := make([]string, 0, len(rows))
	var last float64
	for _, r := range rows {
		m := r.(map[string]any)
		assert.Equal(t, "hosts/b", m[keyPath])
		kinds = append(kinds, m[keyKind].(string))
		assert.Greater(t, m["cursor"].(float64), last, "oldest first")
		last = m["cursor"].(float64)
	}
	assert.Equal(t, []string{"concept.put", "concept.edit", "concept.deprecate"}, kinds)
	assert.Equal(t, false, page["has_more"])

	// A limit cuts the page, and the cursor resumes after the concept's last
	// row shown.
	p1 := e.must(toolMemoryChanges, `{"since":0,"bundle":"ops","path":"hosts/b","limit":2}`)
	assert.Len(t, p1["changes"].([]any), 2)
	assert.Equal(t, true, p1["has_more"])
	assert.Equal(t, rows[1].(map[string]any)["cursor"], p1["next_cursor"])
	p2 := e.must(toolMemoryChanges, `{"since":`+jsonNumber(p1["next_cursor"])+`,"bundle":"ops","path":"hosts/b"}`)
	assert.Len(t, p2["changes"].([]any), 1)
	assert.Equal(t, false, p2["has_more"])

	// From a time: the same rows, at or after it.
	late := e.must(toolMemoryChanges, `{"since_time":"2000-01-01T00:00:00Z","bundle":"ops","path":"hosts/b"}`)
	assert.Len(t, late["changes"].([]any), 3)

	// A path the bundle does not hold is an empty page, its cursor at the head.
	none := e.must(toolMemoryChanges, `{"since":0,"bundle":"ops","path":"hosts/never"}`)
	assert.Empty(t, none["changes"])
	assert.Equal(t, false, none["has_more"])
	assert.GreaterOrEqual(t, none["next_cursor"].(float64), last)

	// A path needs its bundle: the same path is another concept in another one.
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since":0,"path":"hosts/b"}`), "Error: memory_changes: capsa: a path narrows the feed to one bundle")
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since":0,"bundle":"ops","path":""}`), keyPath)

	// A restricted token: a foreign bundle answers as unknown; its own
	// bundle's concept is answered.
	f.put(t, "beta", "hosts/b", "---\ntype: Note\n---\nX.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	rw := f.endpoint(t, restricted)
	assert.Contains(t, rw.fails(toolMemoryChanges, `{"since":0,"bundle":"beta","path":"hosts/b"}`), "bundle not found: beta", "a foreign bundle answers as unknown")
	assert.Len(t, rw.must(toolMemoryChanges, `{"since":0,"bundle":"ops","path":"hosts/b"}`)["changes"].([]any), 3)
}

// A path that names no concept — `/`, `.md`, a space and `//` pass the schema and normalize to
// nothing — is refused, and no row is answered: narrowed to a path, the feed reads one concept's
// rows or none. The same from a time. The refusal names no value: a path of 40,000 slashes, which
// the schema takes, is answered in a line, never echoed back.
func TestMemoryChangesOfAPathThatIsNothing(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "hosts/a", "---\ntype: Host\n---\nA.\n")
	for _, path := range []string{"/", ".md", " ", "//"} {
		assert.Contains(t, e.fails(toolMemoryChanges, `{"since":0,"bundle":"ops","path":"`+path+`"}`), `Error: memory_changes: path names no concept`)
	}
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since_time":"2000-01-01T00:00:00Z","bundle":"ops","path":"/"}`), `Error: memory_changes: path names no concept`)
	long := strings.Repeat("/", 40_000)
	failure := e.fails(toolMemoryChanges, `{"since":0,"bundle":"ops","path":"`+long+`"}`)
	assert.Contains(t, failure, `Error: memory_changes: path names no concept`)
	assert.NotContains(t, failure, long, "the refusal echoes no value")
}

// memory_changes opens at a time: since_time alone answers from the first change at or after it —
// the page the cursor before that change answers — the baseline's page after the last; a cursor
// taken there pages on. Both ways given is refused, and a time without its offset; a restricted
// token never sees a foreign bundle's change; a row carries identifiers only. The rows are written
// one after another — a row's `at` is the server's clock — so the times asked are the rows' own;
// the seek across hours and days is the store's own test.
func TestMemoryChangesSinceTime(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for _, path := range []string{"hosts/a", "hosts/b", "hosts/c"} {
		f.put(t, opsBundle, path, "---\ntype: Host\n---\n# "+path+"\n\n"+path+".\n")
	}
	whole := e.must(toolMemoryChanges, `{"since":0,"limit":500}`)
	rows := whole["changes"].([]any)
	require.GreaterOrEqual(t, len(rows), 3)
	row := func(i int) map[string]any { return rows[i].(map[string]any) }
	stamp := func(r map[string]any) string { return r["at"].(string) }
	atOf := func(r map[string]any) time.Time {
		at, err := time.Parse(time.RFC3339, stamp(r))
		require.NoError(t, err)
		return at
	}
	first, second, last := row(0), row(1), row(len(rows)-1)

	// A row of the feed is identifiers only: no field of it carries a text.
	for key := range whole {
		assert.Contains(t, []string{"changes", "next_cursor", "has_more"}, key)
	}
	for _, r := range rows {
		for key := range r.(map[string]any) {
			assert.Contains(t, []string{"cursor", "at", keyKind, "actor", "token_id", keyBundle, keyPath, keyVersion}, key, "identifiers and versions only")
		}
	}

	// Before the first change: the beginning — the page since: 0 answers.
	fromStart := e.must(toolMemoryChanges, `{"since_time":"`+atOf(first).Add(-24*time.Hour).Format(time.RFC3339)+`","limit":500}`)
	assert.Equal(t, whole["changes"], fromStart["changes"])
	assert.Equal(t, whole["next_cursor"], fromStart["next_cursor"])
	assert.Equal(t, whole["has_more"], fromStart["has_more"])

	// A change's own time, with an offset, opens the feed at that change:
	// the page the cursor before it answers. A later change's time: from
	// the first change at or after it on, whatever shares its millisecond.
	zone := time.FixedZone("offset", 3*60*60)
	atFirst := e.must(toolMemoryChanges, `{"since_time":"`+atOf(first).In(zone).Format(time.RFC3339)+`","limit":500}`)
	byCursor := e.must(toolMemoryChanges, `{"since":`+jsonNumber(intOf(first["cursor"])-1)+`,"limit":500}`)
	assert.Equal(t, byCursor, atFirst)
	fromSecond := e.must(toolMemoryChanges, `{"since_time":"`+stamp(second)+`","limit":500}`)
	cut := 0
	for atOf(row(cut)).Before(atOf(second)) {
		cut++
	}
	since := 0
	if cut > 0 {
		since = intOf(row(cut - 1)["cursor"])
	}
	assert.Equal(t, e.must(toolMemoryChanges, `{"since":`+jsonNumber(since)+`,"limit":500}`), fromSecond)

	// The cursor pages on from a page the time opened.
	p1 := e.must(toolMemoryChanges, `{"since_time":"`+stamp(second)+`","limit":1}`)
	assert.Equal(t, true, p1["has_more"])
	assert.Equal(t, fromSecond["changes"].([]any)[0], p1["changes"].([]any)[0])
	rest := e.must(toolMemoryChanges, `{"since":`+jsonNumber(p1["next_cursor"])+`,"limit":500}`)
	assert.Equal(t, fromSecond["changes"].([]any)[1:], rest["changes"])

	// After the last change: the baseline's page — nothing, and the head.
	base := e.must(toolMemoryChanges, `{}`)
	after := e.must(toolMemoryChanges, `{"since_time":"`+atOf(last).Add(time.Hour).Format(time.RFC3339)+`"}`)
	assert.Empty(t, after["changes"])
	assert.Equal(t, false, after["has_more"])
	assert.Equal(t, base["next_cursor"], after["next_cursor"])

	// The two ways of opening are not given together; a time without its
	// offset, or not a time, is refused — by the tool, not the schema.
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since":0,"since_time":"2026-01-01T00:00:00Z"}`), "Error: memory_changes: since and since_time are both given")
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since_time":"2026-01-02T15:04:05"}`), "Error: memory_changes: since_time must be a time")
	// A since_time given empty is given: refused, never read as absent.
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since_time":""}`), "Error: memory_changes: since_time must be a time")
	assert.Contains(t, e.fails(toolMemoryChanges, `{"since_time":"yesterday"}`), "Error: memory_changes: since_time must be a time")

	// The token's restriction holds as on every read: a restricted token's
	// page never shows a foreign bundle's change, and a foreign bundle
	// named answers as unknown.
	f.put(t, "beta", "x", "---\ntype: Note\n---\nX.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	rw := f.endpoint(t, restricted)
	feed := rw.must(toolMemoryChanges, `{"since_time":"2020-01-01T00:00:00Z","limit":500}`)
	require.NotEmpty(t, feed["changes"])
	for _, r := range feed["changes"].([]any) {
		assert.Equal(t, opsBundle, r.(map[string]any)[keyBundle], "a foreign bundle's change never appears")
	}
	assert.Contains(t, rw.fails(toolMemoryChanges, `{"since_time":"2020-01-01T00:00:00Z","bundle":"beta"}`), "bundle not found: beta")
}

// jsonNumber is an integer as JSON: a cursor from a decoded answer (a
// float64), an int64, or a json.Number.
func jsonNumber(v any) string {
	switch n := v.(type) {
	case float64:
		return strconv.FormatInt(int64(n), 10)
	case int64:
		return strconv.FormatInt(n, 10)
	case json.Number:
		return n.String()
	}
	return fmt.Sprint(v)
}

// memory_store takes expected_version in three states: absent is no check, 0
// creates only, n must be the stored version. A conflict names both versions
// and what to do; a create-only refusal says the concept exists; a retried
// write whose content is stored is a no-op success; changed is always said.
func TestPutExpectedVersion(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	file := "---\ntype: Note\ntitle: N\n---\n# N\n\nOne.\n"

	// Create-only: it lands, then refuses naming the stored version.
	r := e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":`+js(file)+`,"expected_version":0}`)
	assert.Equal(t, true, r["created"])
	assert.Equal(t, true, r["changed"], "always said")
	assert.EqualValues(t, 1, r[keyVersion])
	assert.Equal(t, "Error: memory_store: notes/n exists, at version 1; memory_get it, then memory_store it with expected_version 1 — or another path",
		e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nOther.\n","expected_version":0}`))
	// An existing path is left as it was.
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"notes/n"}`)
	assert.EqualValues(t, 1, get[keyVersion])

	// A retry of the same content is a no-op success, not a conflict — the
	// write the caller meant is stored, at or past the version it read.
	for _, ev := range []string{`,"expected_version":1`, ``} {
		r = e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":`+js(file)+ev+`}`)
		assert.Equal(t, false, r["changed"], ev)
		assert.EqualValues(t, 1, r[keyVersion], ev)
	}
	// Create-only is the one refusal a retry does not soften: the concept
	// exists, identical or not.
	assert.Contains(t, e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":`+js(file)+`,"expected_version":0}`), "notes/n exists, at version 1")
	// A stale version with other content is a conflict, both versions named.
	assert.Equal(t, "Error: memory_store: notes/n is at version 1, not 3; memory_get it, then write with expected_version 1",
		e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nOther.\n","expected_version":3}`))
	// n that matches lands as a new version.
	r = e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nTwo.\n","expected_version":1}`)
	assert.Equal(t, true, r["changed"])
	assert.EqualValues(t, 2, r[keyVersion])
	// A missing concept with n: refused, and told how to create.
	assert.Equal(t, "Error: memory_store: notes/missing does not exist; expected version 2 — put without expected_version, or 0, to create it",
		e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/missing","content":"---\ntype: Note\n---\nX.\n","expected_version":2}`))
	// Absent is no check: a plain put over a changed concept lands.
	r = e.must(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nThree.\n"}`)
	assert.EqualValues(t, 3, r[keyVersion])
	// The schema refuses a negative; the mapping refuses it too.
	assert.Contains(t, e.fails(toolMemoryStore, `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nX.\n","expected_version":-1}`), "expected_version")
	negative := -1
	_, err := writeOptions(&negative)
	require.ErrorIs(t, err, service.ErrInvalidVersion)
	// A claimed task is its holder's to write: another token's put is
	// refused, the holder named.
	other := f.endpoint(t, f.plain[tokenAdmin])
	other.must(toolTaskCreate, `{"bundle":"ops","title":"Guarded","body":"Work."}`)
	other.must(toolTaskClaim, `{"bundle":"ops","path":"tasks/guarded"}`)
	text := e.fails(toolMemoryStore, `{"bundle":"ops","path":"tasks/guarded","content":"---\ntype: Task\ntitle: Guarded\nstatus: done\n---\nDone, by someone else.\n"}`)
	assert.Contains(t, text, "Error: memory_store: capsa: the task is held by another token: tasks/guarded is held by admin until ", "the lease refused the write, the holder named: %s", text)
	assert.Contains(t, text, "the task tools write a claimed task", text)
	// memory_edit refuses every Task, saying who writes one.
	assert.Equal(t, "Error: memory_edit: tasks/guarded is a task: its body is written by the task tools (task_update; task_create), not memory_edit",
		e.fails(toolMemoryEdit, `{"bundle":"ops","path":"tasks/guarded","section":"Guarded","content":"x"}`))
}

// A deprecation of what is deprecated already changes nothing and says so.
func TestDeprecateChanged(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "hosts/old", "---\ntype: Host\n---\nOld.\n")
	d := e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/old"}`)
	assert.Equal(t, true, d["changed"])
	assert.EqualValues(t, 2, d[keyVersion])
	d = e.must(toolMemoryDeprecate, `{"bundle":"ops","path":"hosts/old","expected_version":2}`)
	assert.Equal(t, false, d["changed"])
	assert.EqualValues(t, 2, d[keyVersion])
}

// The server with one fixed token is the same tools, over a transport a local client speaks.
func TestServeTransport(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "hosts/contabo-main", conceptFile)
	for _, version := range []string{revision, "2025-06-18"} {
		t.Run(version, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			tok := f.token(t, tokenWriter)
			ct, st := gomcp.NewInMemoryTransports()
			done := make(chan error, 1)
			go func() { done <- f.srv.Serve(ctx, tok, st) }()
			client := gomcp.NewClient(&gomcp.Implementation{Name: testVersion, Version: "0"}, nil)
			cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: version})
			require.NoError(t, err)
			tools, err := cs.ListTools(ctx, nil)
			require.NoError(t, err)
			require.Len(t, tools.Tools, 27, "the writer's tools")
			assert.Equal(t, toolMemorySearch, tools.Tools[0].Name, "in the house order")
			res, err := cs.CallTool(ctx, &gomcp.CallToolParams{Name: toolMemoryGet, Arguments: map[string]any{keyBundle: opsBundle, keyPath: "hosts/contabo-main"}})
			require.NoError(t, err)
			require.False(t, res.IsError)
			text := res.Content[0].(*gomcp.TextContent).Text
			assert.Contains(t, text, `"content":"---\ntype: Host`)
			_, err = cs.CallTool(ctx, &gomcp.CallToolParams{Name: "memory_grep", Arguments: map[string]any{}})
			require.ErrorContains(t, err, "unknown tool", "a tool of a group the server does not hold is not callable")
			require.NoError(t, cs.Close())
			cancel()
			require.NoError(t, <-done)
		})
	}
}

func TestDiscover(t *testing.T) {
	f := newFixture(t)
	status, env := f.endpoint(t, f.plain[tokenReader]).rpc("server/discover", "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "complete", env.Result.ResultType, "every result carries resultType")
	assert.Contains(t, env.Result.SupportedVersions, revision)
	info, _ := env.Result.Meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
	assert.Equal(t, "capsa", info[keyName])
	assert.Equal(t, testVersion, info[keyVersion])
	assert.Equal(t, cacheTTL, 60*1000, "a minute: an edited CAPSA_TOOLS or an upgrade is seen within minutes")
	assert.Equal(t, agreement(false, false), env.Result.Instructions, "a read token can neither take a task nor store: the seven rules")
	assert.Equal(t, cacheTTL, env.Result.TTLMs)
	assert.Equal(t, "private", env.Result.CacheScope, "one token's view: never public")

	// A client on a version the server does not speak is told which ones it
	// does: a JSON-RPC error for a modern version, 400 for an old one.
	e := f.endpoint(t, f.plain[tokenReader])
	ask := func(version string) (int, string) {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"` + version + `",` +
			`"io.modelcontextprotocol/clientInfo":{"name":"t","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
		req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+e.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", version)
		req.Header.Set("Mcp-Method", "tools/list")
		req.Header.Set("Mcp-Name", "tools/list")
		return e.do(req)
	}
	status, raw := ask("2027-01-01")
	require.Equal(t, http.StatusBadRequest, status, raw)
	assert.Contains(t, raw, "-32022", "UnsupportedProtocolVersionError")
	assert.Contains(t, raw, `"supported":["2026-07-28"`)
	assert.Contains(t, raw, `"requested":"2027-01-01"`)
	status, raw = ask("1900-01-01")
	assert.Equal(t, http.StatusBadRequest, status, raw)
}

// An unknown JSON-RPC method under the revision is answered as JSON-RPC — a -32601 error over HTTP
// 404, as SEP-2575 asks — never as 400 in plain text. A request that names no version at all is
// the SDK's: it is read as 2025-03-26 and answered in plain text, before any middleware of ours
// runs.
func TestUnknownMethodIsAJSONRPCError(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"memory_nothing","params":{"query":"x"}}`)
	status, raw := e.post("memory_nothing", body, nil)
	assert.Equal(t, http.StatusNotFound, status, raw)
	assert.Contains(t, raw, "-32601", raw)
	assert.Contains(t, raw, `memory_nothing`, raw)
	assert.Contains(t, raw, `"jsonrpc":"2.0"`, raw)
}

func TestTransportRules(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])

	// The gate comes first: no token, the transport is never reached.
	status, _ := f.endpoint(t, "").request("tools/list", "")
	assert.Equal(t, http.StatusUnauthorized, status)

	// A foreign browser origin is refused, as the revision asks...
	status, _ = e.post("tools/list", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`),
		map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"})
	assert.Equal(t, http.StatusForbidden, status, "a cross-origin browser request")
	// ...and so is an Origin that is not the Host, browser or not.
	req, err := http.NewRequest(http.MethodPost, e.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Origin", "https://agent.example")
	status, _ = e.do(req)
	assert.Equal(t, http.StatusForbidden, status)

	// No Origin at all (an agent, curl): through to the transport.
	status, _ = e.request("tools/list", "")
	assert.Equal(t, http.StatusOK, status)

	// Only POST: a stateless server has no GET stream and no sessions to delete.
	req, err = http.NewRequest(http.MethodGet, e.url, http.NoBody)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+e.token)
	status, _ = e.do(req)
	assert.Equal(t, http.StatusMethodNotAllowed, status)

	// The method header must match the body (a mismatch is a protocol error).
	status, _ = e.post("tools/call", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), nil)
	assert.Equal(t, http.StatusBadRequest, status)

	// A legacy client's handshake works too: the SDK serves both eras, so a
	// client on 2025-xx speaks to the same URL.
	legacy := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`
	req, err = http.NewRequest(http.MethodPost, e.url, strings.NewReader(legacy))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	var raw string
	status, raw = e.do(req)
	require.Equal(t, http.StatusOK, status, raw)
	assert.Contains(t, raw, `"capsa"`)
}

// The SDK's logger keeps every line but one: a cancelled Run is a clean
// stop, not an error. Warnings and real errors still reach the server's
// logger; the per-request session bookkeeping at info does not.
func TestSDKLogger(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	h := sdkLog{logger.Handler()}
	assert.False(t, h.Enabled(t.Context(), slog.LevelInfo), "session bookkeeping: dropped")
	assert.True(t, h.Enabled(t.Context(), slog.LevelWarn))
	for name, c := range map[string]struct {
		msg   string
		err   error
		quiet bool
	}{
		"a cancelled run":    {errRunCancelled, context.Canceled, true},
		"a real error":       {"failed to connect", io.ErrUnexpectedEOF, false},
		"another line":       {"server session ended with error", context.Canceled, false},
		"a run that failed":  {errRunCancelled, errors.New("boom"), false},
		"no error attribute": {errRunCancelled, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			logs.Reset()
			r := slog.NewRecord(time.Now(), slog.LevelError, c.msg, 0)
			if c.err != nil {
				r.AddAttrs(slog.Any("error", c.err))
			}
			require.NoError(t, h.Handle(t.Context(), r))
			if c.quiet {
				assert.Empty(t, logs.String(), "a clean stop says nothing")
			} else {
				assert.Contains(t, logs.String(), c.msg)
			}
		})
	}
	// Through a group and attributes, the rule holds.
	grouped := h.WithGroup("sdk").WithAttrs([]slog.Attr{slog.String("server", "capsa")})
	logs.Reset()
	r := slog.NewRecord(time.Now(), slog.LevelError, errRunCancelled, 0)
	r.AddAttrs(slog.Any("error", context.Canceled))
	require.NoError(t, grouped.Handle(t.Context(), r))
	assert.Empty(t, logs.String())
}

// The handler under the SDK's logger decides too: a server set to write errors alone
// (CAPSA_LOG_LEVEL=error) writes none of the SDK's warnings, as it writes none of its own. A
// handler's Handle reads no level — its Enabled is the one gate — so a wrapper that answers for
// it has every line it refuses written.
func TestSDKLoggerAsksTheHandlerUnderIt(t *testing.T) {
	const line = "keepalive ping failed"
	for name, c := range map[string]struct {
		handler slog.Level
		record  slog.Level
		written bool
	}{
		"at info, a warning is written":        {slog.LevelInfo, slog.LevelWarn, true},
		"at info, an error is written":         {slog.LevelInfo, slog.LevelError, true},
		"at info, the bookkeeping is not":      {slog.LevelInfo, slog.LevelInfo, false},
		"at error, a warning is not written":   {slog.LevelError, slog.LevelWarn, false},
		"at error, an error is written":        {slog.LevelError, slog.LevelError, true},
		"above error, an error is not written": {slog.LevelError + 1, slog.LevelError, false},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			h := sdkLog{slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: c.handler})}
			is := assert.New(t)
			is.Equal(c.written, h.Enabled(t.Context(), c.record), "Enabled")
			slog.New(h).Log(t.Context(), c.record, line)
			if c.written {
				is.Contains(logs.String(), line)
			} else {
				is.Empty(logs.String(), "the line is written")
			}
		})
	}
	// Through a group and attributes, the handler under it is asked as well.
	var logs bytes.Buffer
	h := sdkLog{slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelError})}.
		WithGroup("sdk").WithAttrs([]slog.Attr{slog.String("server", "capsa")})
	assert.False(t, h.Enabled(t.Context(), slog.LevelWarn))
	slog.New(h).Warn(line)
	assert.Empty(t, logs.String())
}

func js(v string) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func itoa(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func pad(i int) string { return fmt.Sprintf("%03d", i) }

// intOf reads a whole number the JSON carried as a float64.
func intOf(v any) int { return int(v.(float64)) }

func compact(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	return string(raw)
}

func mustJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal([]byte(s), &v), s)
	return v
}

// summaries decodes a listing's rows; the store type's JSON names are the
// store's to choose, so the rows are decoded into the type itself.
func summaries(t *testing.T, rows any) []store.ConceptSummary {
	t.Helper()
	raw, err := json.Marshal(rows)
	require.NoError(t, err)
	var out []store.ConceptSummary
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func rules(findings []any) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.(map[string]any)["rule"].(string))
	}
	return out
}

// fiveSections is a file of five sections; the fourth holds long, and is cut by a small budget.
func fiveSections(long string) string {
	return "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\nIntro.\n\n## Backup\n\nTake the backup first.\n\n## Rollback\n\nRun the rollback script.\n\n## Verify\n\n" +
		long + "\n\n## Done\n\nLast.\n"
}

// memory_get reads one section by its heading, as memory_edit names one, and the file of one
// version. A section answers its text, its heading as written and the heading that follows;
// offset and limit are within the section, and its windows end where the section does. A heading
// the file does not have is invalid and the file's headings are named; a version the concept
// never had is invalid and the latest is named. A Task's section is read: a read is not a write.
func TestMemoryGetSectionAndVersion(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	long := strings.Repeat("Check the row counts. ", 40)
	f.put(t, opsBundle, "runbooks/restore", fiveSections(long))
	read := func(args string) map[string]any {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore",`+args+`}`)
	}

	// The third section by its heading, named as memory_edit names one: in any case, with
	// space around, or as a breadcrumb.
	third := read(`"section":" Rollback "`)
	assert.Equal(t, "\nRun the rollback script.\n\n", third["content"])
	assert.Equal(t, "Rollback", third["section"])
	assert.Equal(t, "Verify", third["next_section"])
	assert.Equal(t, "Restore", third[keyTitle], "the other fields are the concept's")
	assert.Equal(t, false, third["truncated"])
	assert.Equal(t, "\nTake the backup first.\n\n", read(`"section":"Restore > Backup"`)["content"])
	last := read(`"section":"Done"`)
	assert.Equal(t, "\nLast.\n", last["content"])
	assert.NotContains(t, last, "next_section", "nothing follows the last section")

	// A heading the file does not have is invalid, and the headings are named as a caller
	// names them; a name that addresses two sections is refused.
	assert.Equal(t, `Error: memory_get: no heading "Ghost" in runbooks/restore; its headings: Restore, Restore > Backup, Restore > Rollback, Restore > Verify, Restore > Done`,
		e.fails(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore","section":"Ghost"}`))
	f.put(t, opsBundle, "notes/twin", "---\ntype: Note\n---\n# A\n\n## Notes\n\nFirst.\n\n# B\n\n## Notes\n\nSecond.\n")
	twin := func(args string) string {
		return `{"bundle":"ops","path":"notes/twin",` + args + `}`
	}
	assert.Contains(t, e.fails(toolMemoryGet, twin(`"section":"Notes"`)), `names 2 sections; name it as "Parent > Child"`)
	assert.Equal(t, "\nSecond.\n", e.must(toolMemoryGet, twin(`"section":"B > Notes"`))["content"])

	// A long section is a window within the section: the rest follows from next_offset, to
	// the section's end, and an offset is the section's own.
	f.srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: 700})
	small := f.endpoint(t, f.plain[tokenReader])
	text := "\n" + long + "\n\n"
	var whole strings.Builder
	offset, windows := 0, 0
	for range 20 {
		windows++
		part := small.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","offset":`+itoa(offset)+`}`)
		assert.LessOrEqual(t, len(compact(t, part)), 700, "the answer is within the budget")
		assert.Equal(t, "Verify", part["section"])
		whole.WriteString(part["content"].(string))
		if part["truncated"] != true {
			assert.NotContains(t, part, "next_offset")
			break
		}
		assert.EqualValues(t, len(text), part["content_bytes"], "the section's length, not the file's")
		offset = intOf(part["next_offset"])
	}
	assert.Equal(t, text, whole.String(), "the windows, end to end, are the section")
	assert.Greater(t, windows, 1, "the section is cut")
	assert.Equal(t, "Error: memory_get: offset 100000 is past the end of the section ("+itoa(len(text))+" bytes)",
		small.fails(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore","section":"Verify","offset":100000}`))

	// A version is the file as it was written then, under the concept's fields as they stand;
	// with a section, that version's section.
	files := []string{
		"---\ntype: Note\n---\n# One\n\nThe first text.\n\n## Steps\n\nFirst steps.\n",
		"---\ntype: Note\n---\n# One\n\nThe first text, kept.\n\n## Steps\n\nSecond steps.\n",
		"---\ntype: Note\n---\n# One\n\nThe first text, kept.\n\n## Steps\n\nThird steps.\n",
	}
	for _, content := range files {
		f.put(t, opsBundle, "notes/a", content)
	}
	at := func(args string) map[string]any {
		return e.must(toolMemoryGet, strings.TrimRight(`{"bundle":"ops","path":"notes/a",`+args, ",")+`}`)
	}
	today := at(``)
	assert.Equal(t, files[2], today["content"], "neither given: today's file")
	assert.NotContains(t, today, "latest_version")
	first := at(`"version":1`)
	assert.Equal(t, files[0], first["content"], "the file as version 1 wrote it")
	assert.EqualValues(t, 1, first[keyVersion])
	assert.EqualValues(t, 3, first["latest_version"])
	assert.Equal(t, false, first["current"])
	assert.Equal(t, "Note", first[keyType])
	latest := at(`"version":3`)
	assert.Equal(t, files[2], latest["content"])
	assert.Equal(t, true, latest["current"])
	old := at(`"version":2,"section":"Steps"`)
	assert.Equal(t, "\nSecond steps.\n", old["content"])
	assert.Equal(t, "Steps", old["section"])
	assert.EqualValues(t, 2, old[keyVersion])
	assert.Equal(t, false, old["current"])
	assert.Equal(t, "Error: memory_get: ops/notes/a has no version 9; its latest is 3",
		e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a","version":9}`))
	assert.Equal(t, `Error: memory_get: no heading "Third" in notes/a; its headings: One, One > Steps`,
		e.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/a","version":1,"section":"Third"}`))

	// A read is not a write: a Task's section is read where memory_edit refuses its body.
	f.put(t, opsBundle, "tasks/t", "---\ntype: Task\ntitle: T\n---\n## Work\n\nDo it.\n")
	assert.Equal(t, "\nDo it.\n", e.must(toolMemoryGet, `{"bundle":"ops","path":"tasks/t","section":"Work"}`)["content"])

	// A bundle the token may not read answers as unknown, whatever is asked of the concept.
	f.put(t, "beta", "notes/a", "---\ntype: Note\n---\nB.\n")
	restricted, _, err := f.svc.Tokens().CreateToken(t.Context(), testCompany, "ops-only", []string{store.ScopeRead}, []string{opsBundle})
	require.NoError(t, err)
	rw := f.endpoint(t, restricted)
	for _, args := range []string{`"section":"Steps"`, `"version":1`, `"version":1,"section":"Steps"`} {
		assert.Contains(t, rw.fails(toolMemoryGet, `{"bundle":"beta","path":"notes/a",`+args+`}`), "bundle not found: beta", args)
	}
}

// memory_search is narrowed to a path prefix and to what is not stale: both are the search's
// own filters, so an excluded concept never takes a place, and `filtered` says what stale took out.
func TestSearchIsNarrowedToAPathPrefixAndToStale(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "facts/one", "---\ntype: Note\n---\nреестр порта один\n")
	f.put(t, opsBundle, "facts/old", "---\ntype: Note\nstale_after: 2020-01-01\n---\nреестр порта старый\n")
	f.put(t, opsBundle, "glossary/two", "---\ntype: Note\n---\nреестр порта два\n")
	_, err := f.svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)
	e := f.endpoint(t, f.plain[tokenReader])
	search := func(extra string) map[string]any {
		return e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops"`+extra+`}`)
	}
	paths := func(page map[string]any) []string {
		hits := page["hits"].([]any)
		out := make([]string, 0, len(hits))
		for _, hit := range hits {
			out = append(out, hit.(map[string]any)["path"].(string))
		}
		return out
	}
	assert.ElementsMatch(t, []string{"facts/one", "facts/old", "glossary/two"}, paths(search("")))
	assert.ElementsMatch(t, []string{"facts/one", "facts/old"}, paths(search(`,"path_prefix":"facts/"`)))
	assert.Empty(t, paths(search(`,"path_prefix":"nowhere/"`)), "a prefix nothing is under: an empty page, not an error")

	fresh := search(`,"path_prefix":"facts/","stale":"exclude"`)
	assert.Equal(t, []string{"facts/one"}, paths(fresh))
	assert.EqualValues(t, 1, fresh["filtered"])
	stale := search(`,"stale":"only"`)
	assert.Equal(t, []string{"facts/old"}, paths(stale))
	assert.EqualValues(t, 2, stale["filtered"])
}

// A search is narrowed to a created range: the concepts first written in the store between two times —
// a stamp with its offset or a full date. A bound that is neither is refused before anything is read.
func TestSearchIsNarrowedToACreatedRange(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "facts/one", "---\ntype: Note\n---\nреестр порта один\n")
	f.put(t, opsBundle, "glossary/two", "---\ntype: Note\n---\nреестр порта два\n")
	_, err := f.svc.IndexPending(t.Context(), 10)
	require.NoError(t, err)
	e := f.endpoint(t, f.plain[tokenReader])
	search := func(extra string) map[string]any {
		return e.must(toolMemorySearch, `{"query":"реестр порта","bundle":"ops"`+extra+`}`)
	}
	paths := func(page map[string]any) []string {
		hits := page["hits"].([]any)
		out := make([]string, 0, len(hits))
		for _, hit := range hits {
			out = append(out, hit.(map[string]any)["path"].(string))
		}
		return out
	}
	after := time.Now().Add(-time.Hour).Format(time.RFC3339)
	before := time.Now().Add(time.Hour).Format(time.RFC3339)
	every := []string{"facts/one", "glossary/two"}
	assert.ElementsMatch(t, every, paths(search(`,"created_after":"`+after+`","created_before":"`+before+`"`)), "a range that keeps every concept")
	assert.ElementsMatch(t, every, paths(search(`,"created_before":"`+before+`"`)), "the upper bound alone")
	assert.Empty(t, paths(search(`,"created_after":"`+before+`"`)), "a range nothing was written in: an empty answer, not an error")
	assert.Empty(t, paths(search(`,"created_before":"2000-01-01"`)), "a full date is its midnight UTC")
	for name, arg := range map[string]string{
		"a stamp without an offset": `,"created_after":"2026-01-02T15:04:05"`,
		"an empty bound":            `,"created_before":""`,
		"a word":                    `,"created_after":"yesterday"`,
	} {
		assert.Contains(t, e.fails(toolMemorySearch, `{"query":"реестр порта","bundle":"ops"`+arg+`}`), "Error: memory_search: created_", name)
	}
}

// memory_edit moves a section's block: down and up trade it with its sibling as it stands and change no
// path, under makes it the last child of the parent named — the headings shifted, the answer's renamed paths in
// order — and under the parent it already is the last child of changes nothing. Every refusal is an error
// naming the reason, and nothing is written.
func TestMemoryEditMoves(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	file := "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n\n## Rollback\n\nRun the rollback script.\n\n### Notes\n\nSlow on large sets.\n\n## Verify\n\nCheck the row counts.\n"
	e.must(toolMemoryStore, `{"bundle":"ops","path":"runbooks/restore","content":`+js(file)+`}`)
	call := `{"bundle":"ops","path":"runbooks/restore",`
	edit := func(args string) map[string]any { return e.must(toolMemoryEdit, call+args+`}`) }
	content := func() string {
		return e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)["content"].(string)
	}

	r := edit(`"section":"Rollback","move":"down"`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, keyPath: "runbooks/restore", keyVersion: float64(2), "changed": true, "op": "move"}, r)
	assert.Equal(t, "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n\n## Verify\n\nCheck the row counts.\n\n## Rollback\n\nRun the rollback script.\n\n### Notes\n\nSlow on large sets.\n", content(), "the block lands below its sibling with its subsection, as it stood")

	r = edit(`"section":"Rollback","move":"up"`)
	assert.EqualValues(t, 3, r[keyVersion])
	assert.Equal(t, true, r["changed"])
	assert.Equal(t, "move", r["op"])
	assert.NotContains(t, r, "renamed", "up and down change no path")
	assert.True(t, strings.HasSuffix(content(), "## Rollback\n\nRun the rollback script.\n\n### Notes\n\nSlow on large sets.\n\n## Verify\n\nCheck the row counts.\n"), "up moves the block back: %q", content())

	r = edit(`"section":"Rollback","move":"under","under":"Verify"`)
	assert.EqualValues(t, 4, r[keyVersion])
	assert.Equal(t, []any{
		map[string]any{"from": "Restore > Rollback", "to": "Restore > Verify > Rollback"},
		map[string]any{"from": "Restore > Rollback > Notes", "to": "Restore > Verify > Rollback > Notes"},
	}, r["renamed"], "the moved section first, its subsection after")
	assert.Equal(t, "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n\n## Verify\n\nCheck the row counts.\n\n### Rollback\n\nRun the rollback script.\n\n#### Notes\n\nSlow on large sets.\n", content(), "one level deeper, the subsection shifted with it, the frontmatter as it was")

	// Under the parent it is already the last child of: nothing changes and no version is written.
	before := content()
	r = edit(`"section":"Verify","move":"under","under":"Restore"`)
	assert.Equal(t, false, r["changed"])
	assert.EqualValues(t, 4, r[keyVersion])
	assert.NotContains(t, r, "renamed")
	assert.Equal(t, before, content())

	// The refusals: the handler's before anything is read, the service's with the body as it stands —
	// an error each, and the version unmoved.
	for args, want := range map[string]string{
		`"move":"up"`: "Error: memory_edit: capsa: invalid section: a move needs the section's heading in section",
		`"section":"Backup","move":"up","under":"Verify"`:              `Error: memory_edit: capsa: invalid section: up and down take no under — it names the parent of move "under"`,
		`"section":"Backup","under":"Verify"`:                          `Error: memory_edit: capsa: invalid section: under names the parent of move "under": name move`,
		`"section":"Backup","move":"under"`:                            `Error: memory_edit: capsa: invalid section: move "under" needs the new parent's heading in under`,
		`"section":"Backup","move":"up","content":"x"`:                 "Error: memory_edit: capsa: invalid section: a move takes no content, append, delete, rename, find, replace_with, set or clear",
		`"section":"Backup","move":"up","set":{"owner":"ops"}`:         "Error: memory_edit: capsa: invalid section: a move takes no content, append, delete, rename, find, replace_with, set or clear",
		`"section":"Backup","move":"up","under":" "`:                   "Error: memory_edit: capsa: invalid section: the section has none above it at its level", // a blank parent is as none
		`"section":"Backup","move":"up"`:                               "Error: memory_edit: capsa: invalid section: the section has none above it at its level",
		`"section":"Verify","move":"down"`:                             "Error: memory_edit: capsa: invalid section: the section has none below it at its level",
		`"section":"Rollback > Notes","move":"up"`:                     "Error: memory_edit: capsa: invalid section: the section has none above it at its level",
		`"section":"Verify","move":"under","under":"Verify"`:           "Error: memory_edit: capsa: invalid section: a section does not go under itself or under its own subsection",
		`"section":"Verify","move":"under","under":"Rollback > Notes"`: "Error: memory_edit: capsa: invalid section: a section does not go under itself or under its own subsection",
		`"section":"Backup","move":"under","under":"Nowhere"`:          `Error: memory_edit: capsa: section not found: "Nowhere"; memory_get returns the concept: name the heading as it is written, or as "Parent > Child"`,
	} {
		t.Run(args, func(t *testing.T) {
			assert.Contains(t, e.fails(toolMemoryEdit, call+args+`}`), want)
			assert.EqualValues(t, 4, e.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)[keyVersion], "nothing was written")
		})
	}
	// A move that is not one of the three is the schema's to refuse — its enum — before the handler reads the call.
	assert.Contains(t, e.fails(toolMemoryEdit, call+`"section":"Backup","move":"sideways"}`), "enum: sideways does not equal any of: [up down under]")
}

// memory_move renames a document by the service's door: the concept at its new path, every document that named the
// old path written to name the new one, and the old path in the trash. The answer is identifiers and counts: the
// two paths, the new path's version and how many documents were rewritten — never a content.
func TestMemoryMove(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "runbooks/restore", "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\n---\n# Restore\n\nSee [backup](./backup.md).\n")
	f.put(t, opsBundle, "runbooks/backup", "---\ntype: Note\ntitle: Backup\n---\nbackup\n")
	f.put(t, opsBundle, "notes/linker", "---\ntype: Note\ntitle: Linker\n---\n[restore](../runbooks/restore.md)\n")
	f.put(t, opsBundle, "a/b/deep", "---\ntype: Note\ntitle: Deep\n---\nSee [restore](../../runbooks/restore.md) and [abs](/runbooks/restore.md).\n")

	got := writer.must(toolMemoryMove, `{"bundle":"ops","path":"runbooks/restore","to":"runbooks/disaster/restore"}`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, "from": "runbooks/restore", "to": "runbooks/disaster/restore", "version": float64(1), "relinked": float64(2)}, got)
	for _, absent := range []string{keyContent, "How to restore", "status", "changed"} {
		assert.NotContains(t, got, absent)
	}
	moved := writer.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/disaster/restore"}`)
	assert.Equal(t, float64(1), moved["version"])
	assert.Contains(t, moved[keyContent], "[backup](../backup.md)", "the moved file's own relative target is made true from the new directory")
	assert.Contains(t, writer.fails(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`), "Error: memory_get: not found: ops/runbooks/restore", "the old path is in the trash: as an unknown one")
	assert.Contains(t, writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/linker"}`)[keyContent], "[restore](../runbooks/disaster/restore.md)")
	assert.Contains(t, writer.must(toolMemoryGet, `{"bundle":"ops","path":"a/b/deep"}`)[keyContent], "[restore](../../runbooks/disaster/restore.md) and [abs](/runbooks/disaster/restore.md)")
	assert.EqualValues(t, 2, writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/linker"}`)["version"], "a linker is its own write")

	// The feed: the move's own row with its detail, and the rows of the linkers.
	feed := writer.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`)
	moves := 0
	for _, r := range feed["changes"].([]any) {
		row := r.(map[string]any)
		if row[keyKind] == "concept.move" {
			moves++
		}
	}
	assert.Equal(t, 4, moves, "the new path's write, two linkers and the move's summary — the tool adds none")
	assert.Equal(t, 1, kindsOf(feed, "concept.delete", "runbooks/restore"), "the old path went the way a delete goes")
}

// The refusals of memory_move, in the house's forms: every one an isError naming no value of a document, and
// the schema's before the handler reads the call.
func TestMemoryMoveRefusesAsTheDoorDoes(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: A\n---\nA private sentence.\n")
	f.put(t, opsBundle, "notes/b", "---\ntype: Note\ntitle: B\n---\nAnother private sentence.\n")
	f.put(t, opsBundle, "tasks/t", "---\ntype: Task\ntitle: A task\nstatus: open\n---\nDo it.\n")
	const call = `{"bundle":"ops","path":"notes/a","to":"`

	assert.Equal(t, "Error: memory_move: the target notes/b stands, at version 1; memory_get reads it — name another path", writer.fails(toolMemoryMove, call+`notes/b"}`))
	assert.Contains(t, writer.fails(toolMemoryMove, `{"bundle":"ops","path":"notes/ghost","to":"notes/new"}`), "Error: memory_move: not found: ops/notes/ghost; memory_search or memory_list shows the paths of ops")
	assert.Equal(t, "Error: memory_move: capsa: invalid move: tasks/t is a task; its path is the task tools' to write", writer.fails(toolMemoryMove, `{"bundle":"ops","path":"tasks/t","to":"tasks/t2"}`))
	assert.Equal(t, "Error: memory_move: notes/a is at version 1, not 3; memory_get it, then write with expected_version 1", writer.fails(toolMemoryMove, `{"bundle":"ops","path":"notes/a","to":"notes/new","expected_version":3}`))
	assert.Equal(t, "Error: memory_move: capsa: invalid concept path: escapes the bundle", writer.fails(toolMemoryMove, call+`../notes/new"}`), "a path outside the bundle is not a concept's")
	assert.Contains(t, reader(t, f).fails(toolMemoryMove, call+`notes/new"}`), `this token (reader) has no "write" scope`)
	assert.Contains(t, writer.fails(toolMemoryMove, `{"bundle":"ghost","path":"notes/a","to":"notes/new"}`), "Error: memory_move: capsa: bundle not found: ghost; memory_whoami lists the bundles this token may read")
	for _, text := range []string{writer.fails(toolMemoryMove, call+`notes/b"}`), writer.fails(toolMemoryMove, call+`notes/new","bunde":"y"}`)} {
		assert.NotContains(t, text, "private sentence", "a refusal names no content")
	}

	// The schema refuses what the service's door does not take: `to` is required, a version starts at 1, no other key.
	assert.Contains(t, writer.fails(toolMemoryMove, `{"bundle":"ops","path":"notes/a"}`), "to")
	assert.Contains(t, writer.fails(toolMemoryMove, `{"bundle":"ops","path":"notes/a","to":"notes/new","expected_version":0}`), "expected_version")
	assert.Contains(t, writer.fails(toolMemoryMove, call+`notes/new","bunde":"y"}`), "bunde")

	// A refusal wrote nothing: the two concepts stand as they were, the new path is not there, and the feed has no move.
	assert.EqualValues(t, 1, writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)["version"])
	assert.Contains(t, writer.fails(toolMemoryGet, `{"bundle":"ops","path":"notes/new"}`), "not found: ops/notes/new")
	assert.Zero(t, kindsOf(writer.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`), "concept.move", "notes/new"))
}

// The tool is of the memory group and not of the core set: on a server of the core alone it is an unknown tool,
// as every tool of a group the configuration leaves out.
func TestMemoryMoveIsUnknownOutsideItsGroup(t *testing.T) {
	f := newFixture(t)
	core := New(f.svc, &Options{Version: testVersion, Groups: []string{groupCore}})
	e := &endpoint{t: t, url: served(t, core), token: f.plain[tokenAdmin]}
	assert.NotContains(t, mustNames(t, e), toolMemoryMove)
	status, unknown := e.rpc("tools/call", `{"name":"`+toolMemoryMove+`","arguments":{"bundle":"ops","path":"notes/a","to":"notes/b"}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")
}

// memory_merge joins two documents by the service's door: the kept one takes the dropped one's blocks, every document
// that named the dropped path is written to name the kept one, and the dropped one is deprecated pointing at the kept.
// The answer is identifiers and counts: the two paths, the kept path's version, how many blocks were taken, the heading
// paths the kept one had and how many documents were rewritten — never a content.
func TestMemoryMerge(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "runbooks/restore", "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\n---\n# Restore\n\nSteps here.\n")
	f.put(t, opsBundle, "notes/restore-old", "---\ntype: Note\ntitle: Restore old\n---\nOld intro.\n\n# Restore\n\nThe kept text stands.\n\n# Checks\n\n- [x] one\n")
	f.put(t, opsBundle, "notes/linker", "---\ntype: Note\ntitle: Linker\n---\n[old](../notes/restore-old.md)\n")
	f.put(t, opsBundle, "a/b/deep", "---\ntype: Note\ntitle: Deep\n---\nSee [old](../../notes/restore-old.md).\n")

	got := writer.must(toolMemoryMerge, `{"bundle":"ops","keep":"runbooks/restore","drop":"notes/restore-old"}`)
	assert.Equal(t, map[string]any{keyBundle: opsBundle, "keep": "runbooks/restore", "drop": "notes/restore-old", "version": float64(2),
		"sections": float64(2), "standing": []any{"Restore"}, "relinked": float64(2)}, got)
	kept := writer.must(toolMemoryGet, `{"bundle":"ops","path":"runbooks/restore"}`)
	assert.Equal(t, "---\ntype: Playbook\ntitle: Restore\ndescription: How to restore\n---\n# Restore\n\nSteps here.\n\nOld intro.\n\n# Checks\n\n- [x] one\n", kept[keyContent])
	assert.EqualValues(t, 2, kept["version"])
	assert.Contains(t, writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/linker"}`)[keyContent], "[old](../notes/../runbooks/restore.md)", "a linker's target names the kept path, written the way the old one was")
	dropped := writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/restore-old"}`)
	assert.Equal(t, "deprecated", dropped[keyStatus])
	assert.Contains(t, dropped[keyContent], "superseded_by: /runbooks/restore.md\n")
	assert.NotContains(t, writer.must(toolMemoryList, `{"bundle":"ops","prefix":"notes/restore"}`), "notes/restore-old", "a deprecated concept leaves the listing")
	feed := writer.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`)
	assert.Equal(t, 2, kindsOf(feed, "concept.merge", "runbooks/restore"), "the kept document's write and the merge's summary — the tool adds none")
	assert.Equal(t, 1, kindsOf(feed, "concept.move", "notes/linker"), "the linkers' rows are the move's")
	assert.Equal(t, 1, kindsOf(feed, "concept.move", "a/b/deep"))
}

// The refusals of memory_merge, in the house's forms: every one an isError naming no value of a document, and the
// schema's before the handler reads the call.
func TestMemoryMergeRefusesAsTheDoorDoes(t *testing.T) {
	f := newFixture(t)
	writer := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\ntitle: A\n---\nA private sentence.\n")
	f.put(t, opsBundle, "notes/b", "---\ntype: Note\ntitle: B\n---\nAnother private sentence.\n")
	f.put(t, opsBundle, "tasks/t", "---\ntype: Task\ntitle: A task\nstatus: open\n---\nDo it.\n")
	const call = `{"bundle":"ops","keep":"notes/a","drop":"`

	assert.Equal(t, "Error: memory_merge: capsa: invalid merge: notes/a is named twice", writer.fails(toolMemoryMerge, call+`notes/a"}`))
	assert.Contains(t, writer.fails(toolMemoryMerge, call+`notes/ghost"}`), "Error: memory_merge: not found: ops/notes/ghost; memory_search or memory_list shows the paths of ops")
	assert.Contains(t, writer.fails(toolMemoryMerge, `{"bundle":"ops","keep":"notes/ghost","drop":"notes/b"}`), "Error: memory_merge: not found: ops/notes/ghost; memory_search or memory_list shows the paths of ops")
	assert.Equal(t, "Error: memory_merge: capsa: invalid merge: tasks/t is a task; its body is the task tools' to write", writer.fails(toolMemoryMerge, `{"bundle":"ops","keep":"tasks/t","drop":"notes/b"}`))
	assert.Equal(t, "Error: memory_merge: capsa: invalid merge: tasks/t is a task; its body is the task tools' to write", writer.fails(toolMemoryMerge, call+`tasks/t"}`))
	assert.Equal(t, "Error: memory_merge: notes/a is at version 1, not 3; memory_get it, then write with expected_version 1", writer.fails(toolMemoryMerge, call+`notes/b","expected_version":3}`))
	assert.Equal(t, "Error: memory_merge: capsa: invalid concept path: escapes the bundle", writer.fails(toolMemoryMerge, call+`../notes/new"}`), "a path outside the bundle is not a concept's")
	assert.Contains(t, reader(t, f).fails(toolMemoryMerge, call+`notes/b"}`), `this token (reader) has no "write" scope`)
	assert.Contains(t, writer.fails(toolMemoryMerge, `{"bundle":"ghost","keep":"notes/a","drop":"notes/b"}`), "Error: memory_merge: capsa: bundle not found: ghost; memory_whoami lists the bundles this token may read")
	for _, text := range []string{writer.fails(toolMemoryMerge, call+`notes/a"}`), writer.fails(toolMemoryMerge, call+`notes/b","bunde":"y"}`)} {
		assert.NotContains(t, text, "private sentence", "a refusal names no content")
	}

	// The schema refuses what the service's door does not take: `drop` is required, a version starts at 1, no other key.
	assert.Contains(t, writer.fails(toolMemoryMerge, `{"bundle":"ops","keep":"notes/a"}`), "drop")
	assert.Contains(t, writer.fails(toolMemoryMerge, call+`notes/b","expected_version":0}`), "expected_version")
	assert.Contains(t, writer.fails(toolMemoryMerge, call+`notes/b","bunde":"y"}`), "bunde")

	// A refusal wrote nothing: the two concepts stand as they were and the feed has no merge.
	assert.EqualValues(t, 1, writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/a"}`)["version"])
	assert.Equal(t, "Note", writer.must(toolMemoryGet, `{"bundle":"ops","path":"notes/b"}`)[keyType])
	assert.Zero(t, kindsOf(writer.must(toolMemoryChanges, `{"since":0,"bundle":"ops"}`), "concept.merge", "notes/a"))
}

// The tool is of the memory group and not of the core set: on a server of the core alone it is an unknown tool,
// as every tool of a group the configuration leaves out.
func TestMemoryMergeIsUnknownOutsideItsGroup(t *testing.T) {
	f := newFixture(t)
	core := New(f.svc, &Options{Version: testVersion, Groups: []string{groupCore}})
	e := &endpoint{t: t, url: served(t, core), token: f.plain[tokenAdmin]}
	assert.NotContains(t, mustNames(t, e), toolMemoryMerge)
	status, unknown := e.rpc("tools/call", `{"name":"`+toolMemoryMerge+`","arguments":{"bundle":"ops","keep":"notes/a","drop":"notes/b"}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")
}
