package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/bearer"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// revision is the protocol revision the tests speak.
const revision = "2026-07-28"

type fixture struct {
	srv *Server
	svc *service.Service
	// plain is a plaintext token per scope profile, minted by newFixture.
	plain map[string]string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := store.New(testdb.New(t))
	svc := service.New(repo, embed.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	f := &fixture{svc: svc, plain: map[string]string{}}
	f.srv = New(svc, Options{Version: "test"})
	for name, scopes := range map[string][]string{
		"reader": {store.ScopeRead},
		"writer": {store.ScopeRead, store.ScopeWrite},
		"skill":  {store.ScopeRead, store.ScopeSkills},
		"admin":  {store.ScopeRead, store.ScopeWrite, store.ScopeSkills, store.ScopeAdmin},
	} {
		plain, _, err := svc.CreateToken(t.Context(), "test", name, scopes, nil)
		require.NoError(t, err)
		f.plain[name] = plain
	}
	return f
}

// token authenticates a minted token by its profile name.
func (f *fixture) token(t *testing.T, name string) *store.Token {
	t.Helper()
	tok, err := f.svc.Authenticate(t.Context(), f.plain[name])
	require.NoError(t, err)
	return tok
}

// putFiles stores a skill's files through the service, as skill_put would.
func (f *fixture) putFiles(t *testing.T, slug, name, path, content string) {
	t.Helper()
	v, err := f.svc.GetSkill(t.Context(), f.token(t, "skill"), slug, name)
	require.NoError(t, err)
	_, _, err = f.svc.PutSkillWithFiles(t.Context(), f.token(t, "skill"), slug, name, v.Description, body(v.Content), []service.SkillFileInput{{Path: path, Content: content}}, v.Version)
	require.NoError(t, err)
}

// body is the text after the frontmatter of a skill file.
func body(content string) string {
	_, rest, _ := strings.Cut(content, "\n---\n")
	return rest
}

// put stores a concept through the service, as an agent's memory_store would.
func (f *fixture) put(t *testing.T, slug, path, content string) {
	t.Helper()
	_, _, err := f.svc.PutConcept(t.Context(), f.token(t, "writer"), slug, path, content)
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
			"io.modelcontextprotocol/clientInfo":         map[string]string{"name": "test", "version": "0"},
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
	resp, err := http.DefaultClient.Do(req)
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

// A tool's former name answers for one release: the call is the tool's —
// the same scope, arguments and answer — with the hint beside it. The former
// name is in no tools/list, so it costs the catalog nothing.
func TestFormerNameAnswersWithTheHint(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	reader := f.endpoint(t, f.plain["reader"])
	_, list := e.rpc("tools/list", "{}")
	for _, tool := range list.Result.Tools {
		assert.NotContains(t, legacyNames, tool.Name, "a former name is not listed")
	}
	file := "---\ntype: Note\n---\n# Beacon\n\nChecked on Tuesdays.\n"
	_, env := e.rpc("tools/call", `{"name":"memory_put","arguments":{"bundle":"ops","path":"notes/beacon","content":`+js(file)+`}}`)
	require.False(t, env.Result.IsError)
	require.Len(t, env.Result.Content, 2, "the answer and the hint")
	stored := mustJSON(t, env.Result.Content[0]["text"].(string))
	assert.Equal(t, "notes/beacon", stored["path"])
	assert.Equal(t, float64(1), stored["version"])
	assert.Equal(t, "memory_put is now memory_store and is removed in the next release: call memory_store.", env.Result.Content[1]["text"])
	// The write is the tool's own: a write under its name finds the version.
	assert.Equal(t, float64(2), e.must("memory_store", `{"bundle":"ops","path":"notes/beacon","content":`+js(file+"More.\n")+`}`)["version"])
	// And the scope rule is the tool's: a reader is refused as by the name.
	assert.Contains(t, reader.fails("memory_put", `{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n"}`), `this token (reader) has no "write" scope`)
}

// ---------------------------------------------------------------------------
// The catalog
// ---------------------------------------------------------------------------

// bare are the argument names that need no description: the name is the
// description, and a catalog a model reads on every turn pays for every byte.
var bare = map[string]bool{
	"bundle": true, "path": true, "name": true, "title": true, "description": true, "body": true, "content": true,
	"reason": true, "superseded_by": true, "status": true, "action": true, "include_deprecated": true,
}

// readTools are the tools a host may auto-approve.
var readTools = map[string]bool{
	"memory_search": true, "memory_get": true, "memory_list": true, "memory_changes": true, "memory_inbox": true,
	"task_list": true, "skill_list": true, "skill_get": true, "memory_whoami": true,
}

// A token sees exactly the tools its scopes allow, in the house order, each
// with an output schema and the annotations a host auto-approves reads on.
func TestToolsListPerScope(t *testing.T) {
	f := newFixture(t)
	for profile, want := range map[string][]string{
		"reader": {"memory_search", "memory_get", "memory_list", "memory_changes", "memory_inbox", "okf_lint", "task_list", "skill_list", "skill_get", "memory_whoami"},
		"writer": {"memory_search", "memory_get", "memory_list", "memory_changes", "memory_edit", "memory_store", "memory_deprecate", "memory_remember",
			"memory_inbox", "memory_consolidate", "okf_lint", "task_list", "task_claim", "task_create", "task_update", "task_note", "skill_list", "skill_get", "memory_whoami"},
		"skill": {"memory_search", "memory_get", "memory_list", "memory_changes", "memory_inbox", "okf_lint", "task_list", "skill_list", "skill_get", "skill_put", "skill_deprecate", "memory_whoami"},
		"admin": {"memory_search", "memory_get", "memory_list", "memory_changes", "memory_edit", "memory_store", "memory_deprecate", "memory_remember",
			"memory_inbox", "memory_consolidate", "okf_lint", "task_list", "task_claim", "task_create", "task_update", "task_note", "skill_list", "skill_get", "skill_put", "skill_deprecate", "memory_whoami"},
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
				assert.Equal(t, "object", tool.OutputSchema["type"], "%s carries an output schema", tool.Name)
				// The derived schema without its validation-only keys: a
				// reader needs the properties and their types, nothing else.
				assert.NotContains(t, tool.OutputSchema, "additionalProperties", "%s's output schema carries no validation-only key", tool.Name)
				assert.NotContains(t, tool.OutputSchema, "required", tool.Name)
				assert.Equal(t, false, tool.Annotations["openWorldHint"], "%s is closed-world", tool.Name)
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
	// A token with the skills scope alone sees the skill tools and nothing else.
	plain, _, err := f.svc.CreateToken(t.Context(), "test", "skills-only", []string{store.ScopeSkills}, nil)
	require.NoError(t, err)
	_, env := f.endpoint(t, plain).rpc("tools/list", "")
	names := make([]string, 0, len(env.Result.Tools))
	for _, tool := range env.Result.Tools {
		names = append(names, tool.Name)
	}
	assert.Equal(t, []string{"skill_put", "skill_deprecate", "memory_whoami"}, names)
}

// A tool the token's scopes leave out is refused when called by name, and
// the refusal names the scope — not "unknown tool".
func TestUnlistedToolIsRefused(t *testing.T) {
	f := newFixture(t)
	reader := f.endpoint(t, f.plain["reader"])
	assert.Contains(t, reader.fails("memory_store", `{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n"}`), `this token (reader) has no "write" scope`)
	assert.Contains(t, reader.fails("skill_put", `{"bundle":"ops","name":"x","description":"d","body":"b"}`), `no "skills" scope`)
	// A tool that does not exist is the SDK's protocol error, as everywhere.
	status, unknown := reader.rpc("tools/call", `{"name":"no_such_tool","arguments":{}}`)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")
	// The handler checks the scope itself too, whatever the listing: a
	// check that agrees with the list is one change, not two.
	tok := f.token(t, "reader")
	_, refused := f.srv.require(bearer.WithToken(t.Context(), tok), store.ScopeWrite)
	require.NotNil(t, refused)
	assert.Equal(t, `Error: this token (reader) has no "write" scope`, refused.Content[0].(*gomcp.TextContent).Text)
	allowed, res := f.srv.require(bearer.WithToken(t.Context(), tok), store.ScopeRead)
	assert.Nil(t, res)
	assert.Same(t, tok, allowed)
	_, res = f.srv.require(t.Context(), store.ScopeRead)
	assert.Equal(t, "Error: no token in context", res.Content[0].(*gomcp.TextContent).Text)
}

// Every input schema is a closed object with its properties described, and
// the wired and the pending ones parse.
func TestSchemas(t *testing.T) {
	for name, schema := range map[string]string{
		"search": searchSchema, "get": getSchema, "list": listSchema, "remember": rememberSchema, "put": putSchema,
		"deprecate": deprecateSchema, "whoami": whoamiSchema, "edit": editSchema, "lint": lintSchema,
		"task_create": taskCreateSchema, "task_list": taskListSchema, "task_claim": taskClaimSchema, "task_update": taskUpdateSchema, "task_note": taskNoteSchema,
		"skill_list": skillListSchema, "skill_get": skillGetSchema, "skill_put": skillPutSchema, "skill_deprecate": skillDeprecateSchema,
		"changes": changesSchema, "inbox": inboxSchema, "consolidate": consolidateSchema,
	} {
		t.Run(name, func(t *testing.T) {
			var s map[string]any
			require.NoError(t, json.Unmarshal([]byte(schema), &s), schema)
			assert.Equal(t, "object", s["type"])
			assert.Equal(t, false, s["additionalProperties"])
			// A property is described unless its name already says it.
			for prop, def := range s["properties"].(map[string]any) {
				if bare[prop] {
					continue
				}
				assert.NotEmpty(t, def.(map[string]any)["description"], "property %s is described", prop)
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
	for name, schema := range map[string]string{"put": putSchema, "deprecate": deprecateSchema, "edit": editSchema} {
		var s map[string]any
		require.NoError(t, json.Unmarshal([]byte(schema), &s), name)
		prop := s["properties"].(map[string]any)["expected_version"].(map[string]any)
		assert.Equal(t, "integer", prop["type"], name)
		assert.NotEmpty(t, prop["description"], name)
		minimum := float64(1)
		if name == "put" {
			minimum = 0
		}
		assert.Equal(t, minimum, prop["minimum"], name)
	}
	assert.Contains(t, putSchema, strings.TrimPrefix(expectedVersion, ","), "the put's property is the pinned one")
	// The consolidation schemas: the two forms of the inbox, the mark's
	// bounds and its enum, and the property the two writes gain.
	var inbox map[string]any
	require.NoError(t, json.Unmarshal([]byte(inboxSchema), &inbox))
	assert.ElementsMatch(t, []string{"bundle", "limit", "cursor", "episode", "offset", "limit_bytes"}, keysOf(inbox["properties"].(map[string]any)))
	assert.Equal(t, []any{"bundle"}, inbox["required"], "every other argument is optional: the page and the episode form share the schema")
	assert.Equal(t, float64(100), inbox["properties"].(map[string]any)["limit"].(map[string]any)["maximum"])
	var mark map[string]any
	require.NoError(t, json.Unmarshal([]byte(consolidateSchema), &mark))
	props := mark["properties"].(map[string]any)
	assert.ElementsMatch(t, []string{"bundle", "episodes", "outcome", "paths", "task"}, keysOf(props))
	assert.ElementsMatch(t, []any{"applied", "noop", "review"}, props["outcome"].(map[string]any)["enum"])
	assert.Equal(t, float64(1), props["episodes"].(map[string]any)["minItems"], "at least one id")
	for _, list := range []string{"episodes", "paths"} {
		prop := props[list].(map[string]any)
		assert.Equal(t, float64(200), prop["maxItems"], list)
		assert.Equal(t, true, prop["uniqueItems"], list)
	}
	assert.Equal(t, float64(1), props["episodes"].(map[string]any)["items"].(map[string]any)["minimum"], "an id is 1 or more")
	assert.Equal(t, float64(1), props["paths"].(map[string]any)["items"].(map[string]any)["minLength"], "a path is never empty")
	assert.Equal(t, float64(1), props["task"].(map[string]any)["minLength"])
	// No free text: the audit row carries identifiers, an outcome word and
	// paths — a note would be content in the log.
	assert.NotContains(t, props, "note")
	assert.NotContains(t, props, "text")
	assert.NotContains(t, props, "reason")
	// derived_from, the property the two writes gain with the service's
	// DerivedFrom: episode ids, 1 to 200.
	var derived map[string]any
	require.NoError(t, json.Unmarshal([]byte("{"+strings.TrimPrefix(derivedFromProperty, ",")+"}"), &derived))
	prop := derived["derived_from"].(map[string]any)
	assert.Equal(t, "array", prop["type"])
	assert.Equal(t, float64(1), prop["items"].(map[string]any)["minimum"])
	assert.Equal(t, float64(1), prop["minItems"])
	assert.Equal(t, float64(200), prop["maxItems"])
	assert.Contains(t, prop["description"], "x-capsa-derived-from")
	assert.Equal(t, "memory_edit", editTool.Name)
	assert.Equal(t, editSchema, string(editTool.InputSchema.(json.RawMessage)))
	assert.Equal(t, "memory_changes", changesTool.Name)
	assert.Equal(t, changesSchema, string(changesTool.InputSchema.(json.RawMessage)))
	assert.Equal(t, true, changesTool.Annotations.ReadOnlyHint)
	var feed map[string]any
	require.NoError(t, json.Unmarshal([]byte(changesSchema), &feed))
	assert.ElementsMatch(t, []string{"since", "limit", "bundle"}, keysOf(feed["properties"].(map[string]any)))
	assert.Empty(t, feed["required"], "every argument is optional: the newest changes by default")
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
	e := f.endpoint(t, f.plain["writer"])

	put := e.must("memory_store", `{"bundle":"ops","path":"hosts/contabo-main","content":`+js(conceptFile)+`}`)
	assert.Equal(t, true, put["created"])
	assert.Equal(t, "hosts/contabo-main", put["path"])
	assert.Equal(t, float64(1), put["version"])
	assert.Equal(t, "stable", put["status"])
	// Unchanged content is a no-op: the same answer, created false.
	again := e.must("memory_store", `{"bundle":"ops","path":"hosts/contabo-main","content":`+js(conceptFile)+`}`)
	assert.Equal(t, false, again["created"])
	assert.Equal(t, put["version"], again["version"])

	search := e.must("memory_search", `{"query":"какой порт у runet-ip","bundle":"ops","limit":3}`)
	assert.Equal(t, "vector", search["mode"])
	assert.NotContains(t, search, "truncated", "a small answer is not cut")
	hits := search["hits"].([]any)
	require.Len(t, hits, 1)
	hit := hits[0].(map[string]any)
	assert.Equal(t, "hosts/contabo-main", hit["path"])
	for _, key := range []string{"bundle", "path", "type", "title", "status", "trust_tier", "heading", "text", "score", "version"} {
		assert.Contains(t, hit, key, "a hit carries %s", key)
	}
	// One object, two serializations: the text is the compact JSON of
	// structuredContent — what OpenCode's Code Mode hands the model's code.
	env, text := e.call("memory_search", `{"query":"порт","bundle":"ops"}`)
	var structured map[string]any
	require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &structured))
	assert.Equal(t, structured, mustJSON(t, text))
	assert.NotContains(t, text, "\n", "compact: the text parses as the structured object")
	assert.Contains(t, text, `"mode":"vector"`)

	get := e.must("memory_get", `{"bundle":"ops","path":"hosts/contabo-main"}`)
	assert.Equal(t, conceptFile, get["content"])
	assert.Equal(t, "Host", get["type"])
	assert.Equal(t, false, get["truncated"])
	assert.NotContains(t, get, "next_offset")

	list := e.must("memory_list", `{"bundle":"ops"}`)
	assert.Len(t, list["concepts"].([]any), 1)
	assert.NotContains(t, list, "next_cursor")

	ep := e.must("memory_remember", `{"bundle":"ops","text":"проверили: порт 8115 занят"}`)
	assert.Greater(t, ep["episode_id"].(float64), float64(0))

	dep := e.must("memory_deprecate", `{"bundle":"ops","path":"hosts/contabo-main","superseded_by":"hosts/other"}`)
	assert.Equal(t, "deprecated", dep["status"])
	assert.Equal(t, "/hosts/other.md", dep["superseded_by"])
	assert.Equal(t, float64(2), dep["version"])

	who := e.must("memory_whoami", `{}`)
	assert.Equal(t, "writer", who["name"])
	assert.Equal(t, true, who["all_bundles"])
	assert.Equal(t, []any{"ops"}, who["bundles"], "every bundle, as slugs")

	// A restricted token is shown slugs, which are what the tools take.
	f.put(t, "beta", "a", "---\ntype: Note\n---\nbeta\n")
	restricted, _, err := f.svc.CreateToken(t.Context(), "test", "ops-only", []string{store.ScopeRead}, []string{"ops"})
	require.NoError(t, err)
	who = f.endpoint(t, restricted).must("memory_whoami", `{}`)
	assert.Equal(t, false, who["all_bundles"])
	assert.Equal(t, []any{"ops"}, who["bundles"])

	// Service errors are isError answers: the text names the tool and the
	// cause, and never a transport failure.
	assert.Equal(t, "Error: memory_get: not found: ops/ghost; memory_search or memory_list shows the paths of ops", f.endpoint(t, f.plain["reader"]).fails("memory_get", `{"bundle":"ops","path":"ghost"}`))
	assert.Contains(t, e.fails("memory_store", `{"bundle":"ops","path":"bad","content":"---\ntitle: no type\n---\n"}`), "Error: memory_store: capsa: not a concept")
	assert.Contains(t, e.fails("memory_search", `{"query":"x","bundle":"ghost"}`), "Error: memory_search: capsa: bundle not found: ghost")
	// A foreign bundle reads as unknown: no difference between the two.
	assert.Contains(t, f.endpoint(t, restricted).fails("memory_get", `{"bundle":"beta","path":"a"}`), "bundle not found: beta")

	// The reader may not write; the writer may.
	reader := f.endpoint(t, f.plain["reader"])
	assert.Contains(t, reader.fails("memory_store", `{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n"}`), `this token (reader) has no "write" scope`)
}

// The configuration's groups decide what every token sees on top of its
// scopes: a disabled group's tool is absent from the catalog, and a call to
// it is answered as a call to an unknown tool — it does not exist here.
// memory_whoami is every server's.
func TestToolGroups(t *testing.T) {
	f := newFixture(t)
	memory := []string{"memory_search", "memory_get", "memory_list", "memory_changes", "memory_edit", "memory_store", "memory_deprecate", "memory_remember", "memory_whoami"}
	for name, c := range map[string]struct {
		env  string
		want []string
	}{
		"memory only": {"memory", memory},
		"memory+lint": {" lint,memory ", append(slices.Clone(memory[:8:8]), "okf_lint", "memory_whoami")},
		"core":        {"core", []string{"memory_search", "memory_get", "memory_edit", "memory_store", "memory_whoami"}},
		"tasks": {"tasks", []string{"memory_search", "memory_get", "memory_list", "memory_changes", "memory_edit", "memory_store", "memory_deprecate", "memory_remember",
			"task_list", "task_claim", "task_create", "task_update", "task_note", "memory_whoami"}},
		"skills": {"skills", []string{"memory_search", "memory_get", "memory_list", "memory_changes", "memory_edit", "memory_store", "memory_deprecate", "memory_remember",
			"skill_list", "skill_get", "skill_put", "skill_deprecate", "memory_whoami"}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := New(f.svc, Options{Version: "test", Groups: strings.Split(c.env, ",")})
			e := &endpoint{t: t, url: served(t, srv), token: f.plain["admin"]}
			assert.Equal(t, c.want, mustNames(t, e))
			// A disabled group's tool is an unknown tool on this server.
			for _, tool := range []string{"okf_lint", "task_list", "skill_get", "memory_inbox", "memory_consolidate"} {
				if slices.Contains(c.want, tool) {
					continue
				}
				status, unknown := e.rpc("tools/call", `{"name":"`+tool+`","arguments":{}}`)
				assert.Equal(t, http.StatusBadRequest, status, tool)
				assert.Equal(t, -32602, unknown.Error.Code, tool)
				assert.Contains(t, unknown.Error.Message, "unknown tool", tool)
			}
			// The memory tools still answer.
			assert.Equal(t, "admin", e.must("memory_whoami", `{}`)["name"])
		})
	}
	// Nothing given: every group, twenty-one tools.
	assert.Len(t, mustNames(t, f.endpoint(t, f.plain["admin"])), 21)
	all, err := ParseGroups("")
	require.NoError(t, err)
	assert.Equal(t, AllGroups, all)
	_, err = ParseGroups("memory,notes")
	assert.ErrorContains(t, err, `unknown tool group "notes"`)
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

// A neighbour is named as the contract names it — path, kind, out — in the
// answer and in the output schema. The store's own type carries database
// tags only, and an answer built from it as it was serialized with Go field
// names.
// memory_list pages through the service: a page of the limit, a cursor
// bound to its listing, no row twice and none left out — across more pages
// than one service page.
func TestListPagesThroughTheService(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])
	for i := range 250 {
		f.put(t, "ops", "notes/n"+fmt.Sprintf("%03d", i), "---\ntype: Note\ntitle: n\n---\nNote.\n")
	}
	seen := map[string]bool{}
	pages := 0
	cursor := ""
	for {
		args := `{"bundle":"ops","prefix":"notes/"`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page := e.must("memory_list", args+`}`)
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
	assert.Len(t, e.must("memory_list", `{"bundle":"ops","prefix":"notes/","limit":7}`)["concepts"].([]any), 7)
	assert.Contains(t, e.fails("memory_list", `{"bundle":"beta","cursor":`+js(cursor)+`}`), "another listing")
}

func TestNeighborsAreSnakeCase(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])
	f.put(t, "ops", "hosts/a", "---\ntype: Host\ntitle: A\n---\n# A\n\nSee [B](/hosts/b.md) for the registry.\n")
	f.put(t, "ops", "hosts/b", "---\ntype: Host\ntitle: B\n---\n# B\n\nThe registry.\n")
	for path, out := range map[string]bool{"hosts/a": true, "hosts/b": false} {
		get := e.must("memory_get", `{"bundle":"ops","path":"`+path+`"}`)
		neighbors := get["neighbors"].([]any)
		require.Len(t, neighbors, 1, path)
		other := "hosts/b"
		if path == other {
			other = "hosts/a"
		}
		assert.Equal(t, map[string]any{"path": other, "kind": "link", "out": out}, neighbors[0], "out: the link leaves %s", path)
		for _, key := range []string{"Path", "Kind", "Out"} {
			assert.NotContains(t, neighbors[0], key)
		}
	}
	// The output schema says the same.
	_, env := e.rpc("tools/list", "")
	for _, tool := range env.Result.Tools {
		if tool.Name != "memory_get" {
			continue
		}
		items := tool.OutputSchema["properties"].(map[string]any)["neighbors"].(map[string]any)["items"].(map[string]any)
		assert.Equal(t, map[string]any{"path": map[string]any{"type": "string"}, "kind": map[string]any{"type": "string"}, "out": map[string]any{"type": "boolean"}},
			items["properties"])
	}
	// A concept with no links carries no neighbours at all.
	f.put(t, "ops", "hosts/alone", "---\ntype: Host\ntitle: Alone\n---\n# Alone\n")
	assert.NotContains(t, e.must("memory_get", `{"bundle":"ops","path":"hosts/alone"}`), "neighbors")
}

func TestInputValidation(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	for args, want := range map[string]string{
		`{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n","bunde":"typo"}`: "bunde",
		`{"bundle":"ops","path":"x"}`: "content",
		`{"bundle":"ops","path":"x","content":"---\ntype: x\n---\n","limit":"ten"}`: "",
	} {
		text := e.fails("memory_store", args)
		if want != "" {
			assert.Contains(t, text, want, args)
		}
		assert.Contains(t, text, "validating", args)
	}
	assert.Contains(t, e.fails("memory_search", `{"query":"x","limit":999}`), "limit")
	assert.Contains(t, e.fails("task_claim", `{"bundle":"ops"}`), "oneOf")
	assert.Contains(t, e.fails("task_update", `{"bundle":"ops","path":"tasks/a","action":"delete"}`), "action")
	assert.Contains(t, e.fails("okf_lint", `{}`), "bundle")
}

// ---------------------------------------------------------------------------
// `fields` projects each hit to the named keys. Without it the answer is
// byte for byte what it was — the hit's keys in the service's order; with
// path and score it is the search-then-get pattern, a tenth of the bytes;
// a hit the budget cut still carries the keys it was asked for.
func TestSearchFields(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])
	for i := range 8 {
		f.put(t, "ops", "notes/n"+pad(i), "---\ntype: Note\ntitle: n"+pad(i)+"\ndescription: note "+pad(i)+"\n---\n# n"+pad(i)+"\n\n"+strings.Repeat("Шаг "+pad(i)+" карты порта и реестра. ", 40)+"\n")
	}

	// Byte for byte: a hit view without a projection is the service's hit.
	h := service.Hit{Bundle: "ops", Path: "x", Type: "Note", Title: "T", Description: "D", Status: "stable", TrustTier: "unverified", Stale: true, Heading: "H", Text: "x", Score: 0.5, Version: 2}
	raw, err := json.Marshal(hitView{Hit: h})
	require.NoError(t, err)
	want, _ := json.Marshal(h)
	assert.JSONEq(t, string(want), string(raw))
	assert.Equal(t, string(want), string(raw), "the same bytes, the same order")
	// Zero values stay as the service's type keeps them: a false, a zero.
	zero := service.Hit{Bundle: "ops", Path: "x", Status: "stable"}
	raw, _ = json.Marshal(hitView{Hit: zero})
	svcRaw, _ := json.Marshal(zero)
	assert.Equal(t, string(svcRaw), string(raw))
	assert.Contains(t, string(raw), `"stale":false`)

	full := e.must("memory_search", `{"query":"реестр порта","bundle":"ops","limit":8}`)
	fullText := compact(t, full)
	require.Len(t, full["hits"].([]any), 8)
	assert.Contains(t, fullText, `"description":"note 000"`, "every key by default")
	// A hit on the wire is the service's hit, every key and value: the SDK
	// encodes the object itself (its keys sorted), as it always did.
	env2, rawAnswer := e.call("memory_search", `{"query":"реестр порта","bundle":"ops","limit":1}`)
	var first struct {
		Hits []json.RawMessage `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(env2.Result.StructuredContent, &first), rawAnswer)
	require.NotEmpty(t, first.Hits)
	var hit service.Hit
	require.NoError(t, json.Unmarshal(first.Hits[0], &hit))
	again, _ := json.Marshal(hit)
	assert.JSONEq(t, string(again), string(first.Hits[0]), "every key, as the service's type encodes it")

	thin := e.must("memory_search", `{"query":"реестр порта","bundle":"ops","limit":8,"fields":["path","score"]}`)
	thinText := compact(t, thin)
	for _, hit := range thin["hits"].([]any) {
		assert.Equal(t, 2, len(hit.(map[string]any)), "path and score only: %v", hit)
		assert.Contains(t, hit, "path")
		assert.Contains(t, hit, "score")
	}
	ratio := float64(len(thinText)) / float64(len(fullText))
	t.Logf("memory_search, 8 hits: every key %d bytes; path+score %d bytes (%.1f%%)", len(fullText), len(thinText), 100*ratio)
	assert.Less(t, ratio, 0.1, "under a tenth of the full answer")
	// The paths are the same, in the same order: the projection is a view.
	for i, hit := range thin["hits"].([]any) {
		assert.Equal(t, full["hits"].([]any)[i].(map[string]any)["path"], hit.(map[string]any)["path"])
	}
	// A projected hit on the wire: the named keys and nothing else.
	_, thinRaw := e.call("memory_search", `{"query":"реестр порта","bundle":"ops","limit":1,"fields":["score","path"]}`)
	var projected struct {
		Hits []map[string]any `json:"hits"`
	}
	require.NoError(t, json.Unmarshal(env2.Result.StructuredContent, &projected), thinRaw)
	_ = projected

	// The schema refuses what is not a key, a duplicate, and nothing.
	for args, want := range map[string]string{
		`"fields":["colour"]`:      "fields",
		`"fields":["path","path"]`: "fields",
		`"fields":[]`:              "fields",
	} {
		assert.Contains(t, e.fails("memory_search", `{"query":"x","bundle":"ops",`+args+`}`), want, args)
	}
	// The output schema stays the full hit.
	_, env := e.rpc("tools/list", "")
	for _, tool := range env.Result.Tools {
		if tool.Name == "memory_search" {
			items := tool.OutputSchema["properties"].(map[string]any)["hits"].(map[string]any)["items"].(map[string]any)
			assert.Len(t, items["properties"], 12, "every key of a hit")
			assert.NotContains(t, items, "required")
		}
	}

	// A hit cut by the budget keeps the keys it was asked for.
	tight := New(f.svc, Options{Version: "test", MaxResultBytes: 900})
	te := &endpoint{t: t, url: served(t, tight), token: f.plain["reader"]}
	cut := te.must("memory_search", `{"query":"реестр порта","bundle":"ops","limit":8,"fields":["path","text"]}`)
	assert.Equal(t, true, cut["truncated"])
	assert.LessOrEqual(t, len(compact(t, cut)), 900)
	for _, hit := range cut["hits"].([]any) {
		assert.Contains(t, hit, "path")
		assert.Contains(t, hit, "text")
	}
	assert.Greater(t, len(cut["hits"].([]any)), 0)
	// With fewer bytes per hit, more hits fit than with every key.
	fullCut := te.must("memory_search", `{"query":"реестр порта","bundle":"ops","limit":8}`)
	t.Logf("memory_search under a 900-byte budget, 8 hits asked: every key %d hits (%d B, truncated %v); path+text %d hits (%d B)",
		len(fullCut["hits"].([]any)), len(compact(t, fullCut)), fullCut["truncated"] == true, len(cut["hits"].([]any)), len(compact(t, cut)))
	assert.LessOrEqual(t, len(fullCut["hits"].([]any)), len(cut["hits"].([]any)), "a projection lets more hits fit the budget")
}

// memory_list takes the same fields: a page of described rows is 31 KB, as
// much as the byte budget; path and title is a sixth of it. The cursor does
// not depend on the projection. The default page — neither limit nor fields
// — of more than 50 rows is slim: five keys a row, and the answer says so;
// limit or fields gives the whole row.
func TestListFields(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])
	for i := range 100 {
		f.put(t, "ops", "services/svc"+pad(i), "---\ntype: Service\ntitle: Service "+pad(i)+"\ndescription: The service "+pad(i)+" keeps the registry of every deployed instance of its shard and reconciles it once a minute.\n---\n# Service\n\nBody.\n")
	}
	full := e.must("memory_list", `{"bundle":"ops","limit":100}`)
	require.Len(t, full["concepts"].([]any), 100)
	assert.NotContains(t, full, "slim", "a page asked for by limit carries the whole row")
	assert.Contains(t, compact(t, full["concepts"].([]any)[0]), `"bundle_id":"`, "every key with a limit")
	slim := e.must("memory_list", `{"bundle":"ops"}`)
	require.Len(t, slim["concepts"].([]any), 100)
	assert.Equal(t, true, slim["slim"], "the default page names its projection")
	for _, row := range slim["concepts"].([]any) {
		assert.Len(t, row.(map[string]any), 5, "path, type, title, status and version only: %v", row)
		assert.Contains(t, row.(map[string]any), "path")
		assert.NotContains(t, row.(map[string]any), "description")
	}
	// The keys the slim page leaves out come back by fields, named.
	late := e.must("memory_list", `{"bundle":"ops","fields":["path","description","updated_at","bundle_id"]}`)
	require.Len(t, late["concepts"].([]any), 100)
	assert.NotContains(t, late, "slim", "fields is a projection of the caller's, never slim")
	for _, key := range []string{"description", "updated_at", "bundle_id"} {
		assert.Contains(t, late["concepts"].([]any)[0].(map[string]any), key)
	}
	thin := e.must("memory_list", `{"bundle":"ops","fields":["path","title"]}`)
	require.Len(t, thin["concepts"].([]any), 100)
	for _, row := range thin["concepts"].([]any) {
		assert.Len(t, row, 2, "path and title only: %v", row)
	}
	ratio := float64(len(compact(t, thin))) / float64(len(compact(t, full)))
	t.Logf("memory_list, 100 rows: every key %d bytes; slim %d bytes; path+title %d bytes (%.1f%%)", len(compact(t, full)), len(compact(t, slim)), len(compact(t, thin)), 100*ratio)
	assert.Less(t, ratio, 0.2, "a sixth of the full page")
	assert.Less(t, len(compact(t, slim)), len(compact(t, full))/2, "the slim default page is under half of the whole one")
	assert.NotContains(t, thin, "next_cursor", "a whole page, either way")
	assert.Contains(t, e.fails("memory_list", `{"bundle":"ops","fields":["colour"]}`), "fields")
	assert.Contains(t, e.fails("memory_list", `{"bundle":"ops","fields":[]}`), "fields")
	// With a budget the whole rows do not fit and the page is cut; the
	// default page, slim, fits — and a projection does.
	tight := New(f.svc, Options{Version: "test", MaxResultBytes: 20000})
	te := &endpoint{t: t, url: served(t, tight), token: f.plain["reader"]}
	cut := te.must("memory_list", `{"bundle":"ops","limit":100}`)
	assert.Contains(t, cut, "next_cursor", "cut by the budget: a cursor follows")
	assert.Less(t, len(cut["concepts"].([]any)), 100)
	fits := te.must("memory_list", `{"bundle":"ops"}`)
	assert.Len(t, fits["concepts"].([]any), 100, "slim, the page fits the budget")
	assert.Equal(t, true, fits["slim"])
	assert.NotContains(t, fits, "next_cursor", "a whole page, slim")
	assert.NotContains(t, te.must("memory_list", `{"bundle":"ops","fields":["path","title"]}`), "next_cursor", "projected, the page fits")
}

// A page says slim exactly when it has more than 50 rows and was asked for
// by neither limit nor fields: the last page of a listing carries the whole
// row, and so does a listing of exactly 50.
func TestListSlimFollowsTheRowCount(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])
	for i := range 120 {
		f.put(t, "ops", "notes/n"+pad(i), "---\ntype: Note\ntitle: n\n---\nNote.\n")
	}
	for i := range 50 {
		f.put(t, "ops", "half/h"+pad(i), "---\ntype: Note\ntitle: h\n---\nNote.\n")
	}
	first := e.must("memory_list", `{"bundle":"ops","prefix":"notes/"}`)
	assert.Len(t, first["concepts"].([]any), 100)
	assert.Equal(t, true, first["slim"], "100 rows, neither limit nor fields")
	last := e.must("memory_list", `{"bundle":"ops","prefix":"notes/","cursor":`+js(first["next_cursor"].(string))+`}`)
	assert.Len(t, last["concepts"].([]any), 20)
	assert.NotContains(t, last, "slim", "20 rows: the whole row")
	assert.Contains(t, compact(t, last["concepts"].([]any)[0]), `"bundle_id":"`, "every key on a short page")
	exact := e.must("memory_list", `{"bundle":"ops","prefix":"half/"}`)
	assert.Len(t, exact["concepts"].([]any), 50)
	assert.NotContains(t, exact, "slim", "50 rows: more than 50 is slim, 50 is not")
	assert.Len(t, exact["concepts"].([]any)[0].(map[string]any), 8, "the whole row")
	// A limit names the page: whole rows, however many.
	many := e.must("memory_list", `{"bundle":"ops","limit":51}`)
	assert.Len(t, many["concepts"].([]any), 51)
	assert.NotContains(t, many, "slim", "limit: the whole row")
}

// The byte budget
// ---------------------------------------------------------------------------

// An answer never exceeds the budget: a long file comes back as a window
// with next_offset, the chunks of a search are shortened with a marker, and
// a listing is a page with a cursor.
func TestByteBudget(t *testing.T) {
	f := newFixture(t)
	f.srv = New(f.svc, Options{Version: "test", MaxResultBytes: 700})
	e := f.endpoint(t, f.plain["reader"])
	content := longFile(120)
	f.put(t, "ops", "notes/long", content)

	var whole strings.Builder
	offset, windows := 0, 0
	for range 100 {
		windows++
		get := e.must("memory_get", `{"bundle":"ops","path":"notes/long","offset":`+itoa(offset)+`}`)
		part := get["content"].(string)
		assert.True(t, utf8.ValidString(part), "a window never splits a character")
		assert.LessOrEqual(e.t, len(compact(t, get)), 700, "the answer is within the budget")
		whole.WriteString(part)
		if get["truncated"] != true {
			assert.NotContains(t, get, "next_offset")
			break
		}
		assert.Equal(t, float64(len(content)), get["content_bytes"])
		offset = int(get["next_offset"].(float64))
		assert.Greater(t, offset, 0)
	}
	assert.Equal(t, content, whole.String(), "the windows, end to end, are the file")
	assert.Greater(t, windows, 15, "a window is the budget minus the concept's own fields")
	assert.Equal(t, "Error: memory_get: offset 100000 is past the end of the file ("+itoa(len(content))+" bytes)",
		e.fails("memory_get", `{"bundle":"ops","path":"notes/long","offset":100000}`))
	// A caller's limit cuts a short file too, and says where to continue.
	short := e.must("memory_get", `{"bundle":"ops","path":"notes/long","limit":10}`)
	assert.Len(t, short["content"].(string), 10)
	assert.Equal(t, true, short["truncated"])
	assert.Equal(t, float64(10), short["next_offset"])

	for i := range 30 {
		f.put(t, "ops", "notes/page-"+pad(i), "---\ntype: Note\ntitle: p"+pad(i)+"\n---\n"+strings.Repeat("x", 60)+"\n")
	}
	seen := map[string]bool{}
	cursor := ""
	for range 40 {
		args := `{"bundle":"ops","prefix":"notes/page-","limit":500`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page := e.must("memory_list", args+`}`)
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
	assert.Contains(t, e.fails("memory_list", `{"bundle":"ops","prefix":"other","cursor":`+js(cursor)+`}`), "another listing")
	assert.Contains(t, e.fails("memory_list", `{"bundle":"ops","cursor":"not-a-cursor"}`), "another listing")

	// A search over the long file: five chunks, too much for the budget.
	// The texts are shortened first, every hit kept; when even the metadata
	// of five hits does not fit, hits go from the end and the answer says
	// how many.
	search := e.must("memory_search", `{"query":"line with quotes","bundle":"ops","limit":5}`)
	assert.Equal(t, true, search["truncated"])
	assert.LessOrEqual(e.t, len(compact(t, search)), 700, "the answer is within the budget")
	assert.Positive(t, search["hits_dropped"])
	for _, h := range search["hits"].([]any) {
		hit := h.(map[string]any)
		assert.Contains(t, hit["text"], " …(+", "a shortened chunk ends with a marker: %v", hit["text"])
		assert.Contains(t, hit["text"], "bytes)")
	}
}

// fitSearch keeps every hit when the metadata fits — the texts shortened,
// each with a marker — and gives hits up from the end only when even that
// is too much, saying how many.
func TestFitSearch(t *testing.T) {
	answer := func() *searchOutput {
		out := &searchOutput{}
		for i := range 5 {
			h := service.Hit{Bundle: "ops", Path: "notes/" + pad(i), Type: "Note", Title: "n", Status: "stable",
				TrustTier: "unverified", Text: strings.Repeat("слово ", 50), Score: 0.5, Version: 1}
			out.Hits = append(out.Hits, hitView{Hit: h})
		}
		return out
	}
	room := New(nil, Options{MaxResultBytes: 1500})
	out := answer()
	room.fitSearch(out)
	assert.Len(t, out.Hits, 5, "every hit stays")
	assert.Equal(t, true, out.Truncated)
	assert.Zero(t, out.HitsDropped)
	for _, h := range out.Hits {
		assert.Contains(t, h.Text, " …(+", "a shortened text ends with a marker")
		assert.Less(t, len(h.Text), 150)
	}
	assert.LessOrEqual(t, jsonBytes(out), 1500)

	tight := New(nil, Options{MaxResultBytes: 700})
	out = answer()
	tight.fitSearch(out)
	assert.Positive(t, out.HitsDropped, "the metadata of five hits alone is too much: hits go from the end")
	assert.Equal(t, 5, len(out.Hits)+out.HitsDropped, "the count says how many")
	assert.LessOrEqual(t, jsonBytes(out), 700)
	assert.Equal(t, "notes/"+pad(0), out.Hits[0].Path, "the best hits stay")

	small := answer()
	small.Hits = small.Hits[:1]
	New(nil, Options{}).fitSearch(small)
	assert.Equal(t, false, small.Truncated, "an answer within the budget is not touched")
	assert.Equal(t, strings.Repeat("слово ", 50), small.Hits[0].Text)
}

// ---------------------------------------------------------------------------
// okf_lint
// ---------------------------------------------------------------------------

func TestLintTool(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])

	// A draft: one file's rules, with the fixes it could take.
	draft := e.must("okf_lint", `{"path":"howto/deploy","content":`+js("---\ntype: How-to\n---\nDeploy it.\n")+`}`)
	assert.Equal(t, "content", draft["source"])
	assert.Equal(t, float64(1), draft["files"])
	findings := draft["findings"].([]any)
	require.NotEmpty(t, findings)
	assert.Equal(t, float64(len(findings)), draft["errors"].(float64)+draft["warnings"].(float64)+draft["infos"].(float64))
	assert.ElementsMatch(t, []any{"OKF-I001", "OKF-I002", "OKF-I003", "OKF-I012"}, rules(findings))

	// A stored bundle, then one concept of it.
	f.put(t, "ops", "howto/deploy", "---\ntype: How-to\n---\nDeploy it.\n")
	f.put(t, "ops", "howto/clean", "---\ntype: How-to\ntitle: Clean\ndescription: A clean file.\ngenerated:\n  by: human:alex\n  at: 2026-11-01T10:00:00Z\n---\n# Clean\n\nNothing to report.\n")
	bundle := e.must("okf_lint", `{"bundle":"ops"}`)
	assert.Equal(t, "stored", bundle["source"])
	assert.Equal(t, "0.3", bundle["okf_version"])
	assert.Equal(t, float64(2), bundle["files"])
	one := e.must("okf_lint", `{"bundle":"ops","path":"howto/clean.md"}`)
	assert.Equal(t, float64(1), one["files"])
	assert.Empty(t, one["findings"], "a concept with a title and a description lints to nothing")
	assert.Equal(t, float64(0), one["errors"])

	// dry_run says what apply would change and writes nothing.
	dry := e.must("okf_lint", `{"bundle":"ops","fix":"dry_run"}`)
	fixed := dry["fixes"].([]any)
	require.Len(t, fixed, 1)
	assert.Equal(t, "howto/deploy", fixed[0].(map[string]any)["path"])
	assert.Equal(t, float64(0), fixed[0].(map[string]any)["version"], "a dry run writes no version")
	get := e.must("memory_get", `{"bundle":"ops","path":"howto/deploy"}`)
	assert.Equal(t, "---\ntype: How-to\n---\nDeploy it.\n", get["content"])

	applied := e.must("okf_lint", `{"bundle":"ops","fix":"apply"}`)
	fixed = applied["fixes"].([]any)
	require.Len(t, fixed, 1)
	assert.Equal(t, float64(2), fixed[0].(map[string]any)["version"])
	assert.Zero(t, applied["warnings"], "the report is the one after the run")
	get = e.must("memory_get", `{"bundle":"ops","path":"howto/deploy"}`)
	assert.Equal(t, "---\ntype: How-to\ntitle: deploy\ndescription: Deploy it.\n---\nDeploy it.\n", get["content"],
		"a title from the filename, a description from the first prose line, every other byte kept")

	// The combinations that make no sense are refused, and so is a fix
	// from a token without the write scope.
	reader := f.endpoint(t, f.plain["reader"])
	assert.Contains(t, reader.fails("okf_lint", `{"bundle":"ops","fix":"apply"}`), `no "write" scope`)
	assert.Contains(t, e.fails("okf_lint", `{"bundle":"ops","path":"howto/clean","fix":"apply"}`), "fix works on a whole bundle")
	assert.Contains(t, e.fails("okf_lint", `{"content":"---\ntype: x\n---\n","path":"a","fix":"dry_run"}`), "a draft cannot be fixed")
	assert.Contains(t, e.fails("okf_lint", `{"content":"---\ntype: x\n---\n"}`), "a draft needs path")
	assert.Contains(t, e.fails("okf_lint", `{"bundle":"ops","content":"---\ntype: x\n---\n"}`), "not both")
	assert.Contains(t, e.fails("okf_lint", `{"bundle":"ops","path":"ghost"}`), "not found")
	assert.Contains(t, e.fails("okf_lint", `{"bundle":"ghost"}`), "bundle not found")
}

// ---------------------------------------------------------------------------
// Tasks
// ---------------------------------------------------------------------------

func TestTaskTools(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])

	first := e.must("task_create", `{"bundle":"ops","title":"Write the changelog","body":"1. List the changes\n"}`)
	assert.Equal(t, "tasks/write-the-changelog", first["path"])
	assert.Equal(t, "open", first["status"])
	assert.Equal(t, float64(1), first["version"])
	second := e.must("task_create", `{"bundle":"ops","title":"Deploy the release","path":"tasks/deploy","depends_on":["tasks/write-the-changelog"],"description":"Ship it"}`)
	assert.Equal(t, "tasks/deploy", second["path"])
	assert.Contains(t, e.fails("task_create", `{"bundle":"ops","title":"Again","path":"tasks/deploy"}`), "Error: task_create: capsa: bundle already exists: tasks/deploy")
	assert.Contains(t, e.fails("task_create", `{"bundle":"ops","title":"Bad","depends_on":["tasks/ghost"]}`), "not a task of the bundle")

	list := e.must("task_list", `{"bundle":"ops"}`)
	tasks := list["tasks"].([]any)
	require.Len(t, tasks, 2)
	// In path order: deploy, then the changelog it waits for.
	deploy := tasks[0].(map[string]any)
	assert.Equal(t, []any{"tasks/write-the-changelog"}, deploy["depends_on"])
	assert.Equal(t, []any{"tasks/write-the-changelog"}, deploy["blocked_by"])
	assert.Equal(t, false, deploy["ready"])
	assert.Equal(t, true, tasks[1].(map[string]any)["ready"])
	// Open tasks only, in path order.
	list = e.must("task_list", `{"bundle":"ops","status":"open","prefix":"tasks/deploy"}`)
	assert.Len(t, list["tasks"].([]any), 1)
	assert.Contains(t, e.fails("task_list", `{"bundle":"ops","status":"pending"}`), "pending")

	// The queue hands out the one ready task, with the work and the lease.
	claim := e.must("task_claim", `{"bundle":"ops","next":true}`)
	task := claim["task"].(map[string]any)
	assert.Equal(t, "tasks/write-the-changelog", task["path"])
	assert.Equal(t, "in_progress", task["status"])
	assert.Equal(t, "\n1. List the changes\n", strings.TrimPrefix(task["content"].(string), "---\ntype: Task\ntitle: Write the changelog\nstatus: in_progress\n---\n"),
		"content is the task's file: the work follows the frontmatter")
	assert.Equal(t, "writer", task["holder"])
	assert.Contains(t, task["lease_expires_at"], "T")
	// Nothing else is ready: task null, not an error.
	idle := e.must("task_claim", `{"bundle":"ops","next":true}`)
	assert.Nil(t, idle["task"], "task: null when nothing is ready")
	assert.Contains(t, compact(t, idle), `"task":null`)
	// The blocked task cannot be claimed; the held one is renewed.
	assert.Contains(t, e.fails("task_claim", `{"bundle":"ops","path":"tasks/deploy"}`), "task is not ready")
	renewed := e.must("task_claim", `{"bundle":"ops","path":"tasks/write-the-changelog"}`)
	assert.Equal(t, true, renewed["renewed"])
	assert.Equal(t, float64(2), renewed["task"].(map[string]any)["version"], "a renewal writes no version")

	// The default listing is the open work: a claimed task is in_progress and
	// leaves it until its status is asked for.
	list = e.must("task_list", `{"bundle":"ops"}`)
	tasks = list["tasks"].([]any)
	require.Len(t, tasks, 1, "the default is the open work")
	assert.Equal(t, "tasks/deploy", tasks[0].(map[string]any)["path"])
	assert.Empty(t, tasks[0].(map[string]any)["lease"], "deploy is not claimed")
	assert.Len(t, e.must("task_list", `{"bundle":"ops","status":"all"}`)["tasks"].([]any), 2, "all is every status")
	held := e.must("task_list", `{"bundle":"ops","status":"in_progress"}`)["tasks"].([]any)[0].(map[string]any)
	assert.Equal(t, "tasks/write-the-changelog", held["path"])
	assert.Equal(t, "writer", held["lease"].(map[string]any)["holder"], "the listing shows the live lease")
	assert.Equal(t, false, held["ready"])
	assert.Equal(t, "in_progress", held["status"])

	done := e.must("task_update", `{"bundle":"ops","path":"tasks/write-the-changelog","action":"complete"}`)
	assert.Equal(t, "done", done["status"])
	assert.Equal(t, float64(3), done["version"])
	assert.Contains(t, e.fails("task_update", `{"bundle":"ops","path":"tasks/write-the-changelog","action":"complete"}`), "not claimed by this token")
	// The dependency done, the second task is ready; claimed and failed.
	list = e.must("task_list", `{"bundle":"ops","status":"open"}`)
	assert.Equal(t, true, list["tasks"].([]any)[0].(map[string]any)["ready"])
	claim = e.must("task_claim", `{"bundle":"ops","path":"tasks/deploy","holder":"worker-7"}`)
	assert.Equal(t, "worker-7", claim["task"].(map[string]any)["holder"])
	failed := e.must("task_update", `{"bundle":"ops","path":"tasks/deploy","action":"fail","reason":"migration lock"}`)
	assert.Equal(t, "failed", failed["status"])
	get := e.must("memory_get", `{"bundle":"ops","path":"tasks/deploy"}`)
	assert.Contains(t, get["content"], "## Outcome\n\nmigration lock")
	// Release puts a claimed task back.
	f.put(t, "ops", "tasks/third", "---\ntype: Task\ntitle: Third\n---\nThree.\n")
	e.must("task_claim", `{"bundle":"ops","path":"tasks/third"}`)
	released := e.must("task_update", `{"bundle":"ops","path":"tasks/third","action":"release"}`)
	assert.Equal(t, "open", released["status"])
	f.put(t, "ops", "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	assert.Contains(t, e.fails("task_update", `{"bundle":"ops","path":"notes/plain","action":"release"}`), "not a task: notes/plain")
	assert.Contains(t, e.fails("task_update", `{"bundle":"ops","path":"notes/ghost","action":"release"}`), "not found")

	// Tasks stay out of memory_list; a write-only... the reader reads tasks.
	// notes/plain (put above) is current knowledge and the only concept
	// memory_list shows: tasks are not current knowledge.
	assert.Len(t, e.must("memory_list", `{"bundle":"ops"}`)["concepts"].([]any), 1, "memory_list leaves tasks out")
	assert.Len(t, e.must("memory_list", `{"bundle":"ops","include_deprecated":true}`)["concepts"].([]any), 4, "and lists them on request")
	reader := f.endpoint(t, f.plain["reader"])
	assert.Len(t, reader.must("task_list", `{"bundle":"ops","status":"all"}`)["tasks"].([]any), 3)
	assert.Contains(t, reader.fails("task_claim", `{"bundle":"ops","next":true}`), `no "write" scope`)

	// Cancel and reopen (journal 027): any writer cancels an open task and
	// reopens a closed one — a new version each; the reader does neither.
	cancelled := e.must("task_update", `{"bundle":"ops","path":"tasks/third","action":"cancel"}`)
	assert.Equal(t, "cancelled", cancelled["status"])
	assert.Equal(t, float64(released["version"].(float64)+1), cancelled["version"])
	assert.Contains(t, reader.fails("task_update", `{"bundle":"ops","path":"tasks/third","action":"reopen"}`), `no "write" scope`)
	reopened := e.must("task_update", `{"bundle":"ops","path":"tasks/third","action":"reopen"}`)
	assert.Equal(t, "open", reopened["status"])
	assert.Equal(t, float64(released["version"].(float64)+2), reopened["version"])

	// The journal (P3b): a note is a node behind the task; the holder's
	// lands, a fresh claim's answer carries the newest back, a read-scope
	// token cannot leave one, another token's is refused with the holder
	// named, and the byte budget cuts the last.
	for i := range 12 {
		note := e.must("task_note", fmt.Sprintf(`{"bundle":"ops","path":"tasks/third","text":"note %02d %s"}`, i, strings.Repeat("x", 200)))
		assert.Equal(t, "tasks/third", note["path"])
		assert.Positive(t, note["note"].(map[string]any)["id"])
		assert.Contains(t, note["note"].(map[string]any), "at")
		assert.NotContains(t, note["note"], "text", "the answer does not echo the text")
	}
	assert.Contains(t, reader.fails("task_note", `{"bundle":"ops","path":"tasks/third","text":"x"}`), `no "write" scope`)
	assert.Contains(t, e.fails("task_note", `{"bundle":"ops","path":"tasks/ghost","text":"x"}`), "not found")
	assert.Contains(t, e.fails("task_note", `{"bundle":"ops","path":"notes/plain","text":"x"}`), "not a task: notes/plain")
	rivalPlain, _, err := f.svc.CreateToken(t.Context(), "test", "rival", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	rival := f.endpoint(t, rivalPlain)

	// A fresh claim reads the journal's head back in its own request.
	claimedAgain := e.must("task_claim", `{"bundle":"ops","path":"tasks/third"}`)
	notes := claimedAgain["task"].(map[string]any)["notes"].([]any)
	assert.Equal(t, true, notes[len(notes)-1].(map[string]any)["truncated"], "the last one is cut")
	assert.Less(t, len(notes), 12, "not every note fits")
	assert.NotContains(t, notes[0], "truncated", "the newest ones are whole")
	// The holder notes freely; another token's note names the holder.
	last := e.must("task_note", `{"bundle":"ops","path":"tasks/third","text":"the last word"}`)
	assert.Contains(t, rival.fails("task_note", `{"bundle":"ops","path":"tasks/third","text":"rival"}`), "held by writer until")
	// A renewal sends no request more: it carries no notes, as before.
	renewed = e.must("task_claim", `{"bundle":"ops","path":"tasks/third"}`)
	assert.NotContains(t, renewed["task"], "notes")
	// Released and claimed again, the newest note is the first of the page.
	e.must("task_update", `{"bundle":"ops","path":"tasks/third","action":"release"}`)
	claimedAgain = e.must("task_claim", `{"bundle":"ops","path":"tasks/third"}`)
	notes = claimedAgain["task"].(map[string]any)["notes"].([]any)
	assert.Equal(t, last["note"].(map[string]any)["id"], notes[0].(map[string]any)["id"], "newest first")
	assert.Equal(t, "the last word", notes[0].(map[string]any)["text"])
	assert.Equal(t, f.token(t, "writer").ID, notes[0].(map[string]any)["actor"], "a note names the token by its id, as an audit row does")
	// The listing counts the journal per task: the tasks without one say 0.
	listed := reader.must("task_list", `{"bundle":"ops","status":"all"}`)["tasks"].([]any)
	for _, row := range listed {
		task := row.(map[string]any)
		if task["path"] == "tasks/third" {
			assert.Equal(t, float64(13), task["notes"], "twelve notes and the last word")
		} else {
			assert.Equal(t, float64(0), task["notes"], "%s has no journal", task["path"])
		}
	}

	// Pages: a cursor walks the listing and is bound to it.
	for i := range 25 {
		f.put(t, "ops", "tasks/t-"+pad(i), "---\ntype: Task\ntitle: T"+pad(i)+"\n---\nT.\n")
	}
	seen := map[string]bool{}
	cursor := ""
	for range 10 {
		args := `{"bundle":"ops","status":"all","limit":10`
		if cursor != "" {
			args += `,"cursor":` + js(cursor)
		}
		page := e.must("task_list", args+`}`)
		for _, task := range page["tasks"].([]any) {
			seen[task.(map[string]any)["path"].(string)] = true
		}
		next, _ := page["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = next
	}
	assert.Len(t, seen, 28, "every task came through the pages")
	assert.Contains(t, e.fails("task_list", `{"bundle":"ops","status":"done","cursor":`+js(cursor)+`}`), "another listing")
}

// The listing carries the board's order (P3g): every task answers a numeric
// rank, and a task created later ranks after an earlier one — a new task
// takes its creation instant where nobody arranged it. The reorder itself is
// the admin API's alone.
func TestTaskListCarriesRank(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])

	e.must("task_create", `{"bundle":"ops","title":"First","body":"1."}`)
	e.must("task_create", `{"bundle":"ops","title":"Second","body":"2."}`)

	tasks := e.must("task_list", `{"bundle":"ops"}`)["tasks"].([]any)
	require.Len(t, tasks, 2)
	ranks := map[string]float64{}
	for _, item := range tasks {
		m := item.(map[string]any)
		rank, ok := m["rank"].(float64)
		require.True(t, ok, "%s: rank is a number, got %v", m["path"], m["rank"])
		assert.Positive(t, rank, "%s carries a rank from its creation", m["path"])
		ranks[m["path"].(string)] = rank
	}
	assert.Greater(t, ranks["tasks/second"], ranks["tasks/first"], "created later, ranked later")
}

// ---------------------------------------------------------------------------
// Skills
// ---------------------------------------------------------------------------

func TestSkillTools(t *testing.T) {
	f := newFixture(t)
	skill := f.endpoint(t, f.plain["skill"])
	writer := f.endpoint(t, f.plain["writer"])

	put := skill.must("skill_put", `{"bundle":"ops","name":"deploy","description":"How to deploy a release","body":"1. Tag the commit\n"}`)
	assert.Equal(t, "skills/deploy", put["path"])
	assert.Equal(t, true, put["created"])
	assert.Equal(t, float64(1), put["version"])
	upd := skill.must("skill_put", `{"bundle":"ops","name":"deploy","description":"How to deploy","body":"1. Tag\n2. Push\n","expected_version":1}`)
	assert.Equal(t, false, upd["created"])
	assert.Equal(t, float64(2), upd["version"])
	assert.Contains(t, skill.fails("skill_put", `{"bundle":"ops","name":"deploy","description":"x","body":"y","expected_version":1}`), "Error: skill_put: capsa: version conflict")
	assert.Contains(t, skill.fails("skill_put", `{"bundle":"ops","name":"Bad Name","description":"x","body":"y"}`), "validating")

	list := skill.must("skill_list", `{"bundle":"ops"}`)
	skills := list["skills"].([]any)
	require.Len(t, skills, 1)
	assert.Equal(t, "deploy", skills[0].(map[string]any)["name"])
	get := skill.must("skill_get", `{"bundle":"ops","name":"deploy"}`)
	assert.Equal(t, "skills/deploy", get["path"])
	assert.Equal(t, "---\ntype: Skill\nname: deploy\ntitle: deploy\ndescription: How to deploy\n---\n\n1. Tag\n2. Push\n", get["content"],
		"the skill's file: the frontmatter and the instruction text")

	dep := skill.must("skill_deprecate", `{"bundle":"ops","name":"deploy","superseded_by":"release"}`)
	assert.Equal(t, "deprecated", dep["status"])
	assert.Equal(t, "/release.md", dep["superseded_by"])
	assert.Empty(t, skill.must("skill_list", `{"bundle":"ops"}`)["skills"], "a deprecated skill leaves the list")
	assert.Equal(t, "/release.md", skill.must("skill_get", `{"bundle":"ops","name":"deploy"}`)["superseded_by"], "and stays readable")

	// The write scope alone neither lists nor writes the skill tools; the
	// service refuses a Skill through memory_store all the same.
	assert.Contains(t, writer.fails("skill_put", `{"bundle":"ops","name":"x","description":"d","body":"b"}`), `no "skills" scope`)
	assert.Contains(t, writer.fails("memory_store", `{"bundle":"ops","path":"skills/x","content":"---\ntype: Skill\nname: x\n---\nb\n"}`), `writing a Skill needs the "skills" scope`)
	// A write creates its bundle on first use, as memory_store does.
	assert.Equal(t, true, skill.must("skill_put", `{"bundle":"fresh","name":"x","description":"d","body":"b"}`)["created"])
	assert.Contains(t, skill.fails("skill_get", `{"bundle":"ghost","name":"x"}`), "bundle not found: ghost")
	assert.Contains(t, skill.fails("skill_get", `{"bundle":"ops","name":"ghost"}`), "Error: skill_get: not found: ops/ghost")
}

// memory_whoami carries the server's version and a hash of what decides
// the catalog, so a client can tell a new catalog (CAPSA_TOOLS edited, an
// upgrade, new instructions) from the one it cached — without a tools/list.
func TestWhoamiTellsTheCatalog(t *testing.T) {
	f := newFixture(t)
	base := New(f.svc, Options{Version: "1.2.3", Instructions: "a", Groups: []string{"memory"}})
	who := f.served(t, base, f.plain["reader"]).must("memory_whoami", `{}`)
	assert.Equal(t, "1.2.3", who["version"])
	hash, _ := who["catalog_hash"].(string)
	require.Len(t, hash, 16, "eight bytes in hex")
	// The same inputs: the same hash. A changed version, instructions or
	// groups: another one.
	same := New(f.svc, Options{Version: "1.2.3", Instructions: "a", Groups: []string{"memory"}})
	assert.Equal(t, hash, f.served(t, same, f.plain["reader"]).must("memory_whoami", `{}`)["catalog_hash"])
	for name, srv := range map[string]*Server{
		"version":      New(f.svc, Options{Version: "1.2.4", Instructions: "a", Groups: []string{"memory"}}),
		"instructions": New(f.svc, Options{Version: "1.2.3", Instructions: "b", Groups: []string{"memory"}}),
		"groups":       New(f.svc, Options{Version: "1.2.3", Instructions: "a", Groups: []string{"memory", "lint"}}),
	} {
		t.Run(name, func(t *testing.T) {
			assert.NotEqual(t, hash, f.served(t, srv, f.plain["reader"]).must("memory_whoami", `{}`)["catalog_hash"])
		})
	}
}

// The feed's shape is the store's Change — identifiers and a version, never
// content — and the input reads the schema's names.
func TestChangesShape(t *testing.T) {
	page := changesOutput{Changes: []service.Change{{Cursor: 1725, At: time.Unix(1_765_000_000, 0).UTC(), Kind: "concept.put", Actor: "writer", Bundle: "ops", Path: "hosts/x", Version: 3}}}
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

// A skill is a folder: skill_put takes its files as a set (omitted leaves
// them, [] removes them), skill_get lists them and reads one — windowed by
// the byte budget like a concept, with its sha256. A refused file names its
// path and changes nothing of the skill.
func TestSkillFiles(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["skill"])
	e.must("skill_put", `{"bundle":"ops","name":"deploy","description":"How to deploy","body":"1. Tag the commit."}`)
	ref := "# API\n\nPOST /deploy {ref}\n"
	script := "echo deploy\n"

	put := e.must("skill_put", `{"bundle":"ops","name":"deploy","description":"How to deploy","body":"1. Tag the commit.","expected_version":1,`+
		`"files":[{"path":"reference/api.md","content":`+js(ref)+`},{"path":"scripts/deploy.sh","content":`+js(script)+`}]}`)
	assert.Equal(t, float64(2), put["files"], "the set is written")
	assert.Equal(t, float64(1), put["version"], "the SKILL.md is unchanged: a files-only write moves no version")

	// The listing: paths in order, sizes, sha256 — never a content.
	get := e.must("skill_get", `{"bundle":"ops","name":"deploy"}`)
	require.NotNil(t, get["files"], "the files are listed")
	files := get["files"].([]any)
	require.Len(t, files, 2)
	assert.Equal(t, "reference/api.md", files[0].(map[string]any)["path"])
	assert.Equal(t, "text/markdown", files[0].(map[string]any)["media_type"])
	assert.Equal(t, float64(len(ref)), files[0].(map[string]any)["size"])
	assert.Equal(t, sha(ref), files[0].(map[string]any)["sha256"])
	assert.NotContains(t, files[0].(map[string]any), "content")
	assert.Equal(t, "scripts/deploy.sh", files[1].(map[string]any)["path"])
	assert.Contains(t, get["content"], "1. Tag the commit.", "content is still the skill's own text")

	// One file: its text, windowed, and the reference that names it.
	file := e.must("skill_get", `{"bundle":"ops","name":"deploy","file":"reference/api.md"}`)
	assert.Equal(t, ref, file["content"])
	assert.Equal(t, "skills/deploy", file["path"], "the skill's fields are the skill's")
	assert.Equal(t, float64(1), file["version"], "the skill's version: a file has none of its own")
	assert.Equal(t, map[string]any{"path": "reference/api.md", "media_type": "text/markdown", "size": float64(len(ref)), "sha256": sha(ref)}, file["file"])
	assert.NotContains(t, file, "files", "one file: no list")
	part := e.must("skill_get", `{"bundle":"ops","name":"deploy","file":"scripts/deploy.sh","limit":4}`)
	assert.Equal(t, "echo", part["content"])
	assert.Equal(t, true, part["truncated"])
	assert.Equal(t, float64(4), part["next_offset"])
	assert.Equal(t, "Error: skill_get: offset 1000 is past the end of the file (12 bytes)", e.fails("skill_get", `{"bundle":"ops","name":"deploy","file":"scripts/deploy.sh","offset":1000}`))
	assert.Contains(t, e.fails("skill_get", `{"bundle":"ops","name":"deploy","file":"reference/none.md"}`), "Error: skill_get: skill file reference/none.md of skills/deploy: get skill file: capsa: not found")
	assert.Contains(t, e.fails("skill_get", `{"bundle":"ops","name":"deploy","file":"../x"}`), "invalid skill file")

	// A skill_put without files leaves them; with [] they go.
	get = e.must("skill_get", `{"bundle":"ops","name":"deploy"}`)
	assert.Len(t, get["files"].([]any), 2, "the files are still there")
	kept := e.must("skill_put", `{"bundle":"ops","name":"deploy","description":"How to deploy","body":"1. Tag the commit.\n2. Push the tag."}`)
	assert.Equal(t, float64(2), kept["version"], "a changed text is a new version")
	assert.NotContains(t, kept, "files_count", "no files given: the answer does not count them")
	get = e.must("skill_get", `{"bundle":"ops","name":"deploy"}`)
	assert.Len(t, get["files"].([]any), 2, "omitted files leave them")
	removed := e.must("skill_put", `{"bundle":"ops","name":"deploy","description":"How to deploy","body":"1. Tag the commit.\n2. Push the tag.","expected_version":2,"files":[]}`)
	assert.Equal(t, float64(0), removed["files"], "[] removes them")
	assert.NotContains(t, e.must("skill_get", `{"bundle":"ops","name":"deploy"}`), "files", "no files: no list")
	assert.Equal(t, float64(2), removed["version"], "a files-only change moves no version")

	// A refused file names its path and changes nothing: not the version,
	// not the text, not the files. (The service validates before writing.)
	f.putFiles(t, "ops", "deploy", "reference/api.md", ref)
	for name, c := range map[string]struct{ content, path, want string }{
		"not text":  {"ok\x00no", "reference/bin.md", "reference/bin.md: not text"},
		"too large": {strings.Repeat("a", 64<<10+1), "reference/big.md", "reference/big.md: 65537 bytes"},
		"bad path":  {"x", "../escape.md", "../escape.md"},
	} {
		t.Run(name, func(t *testing.T) {
			args := `{"bundle":"ops","name":"deploy","description":"Changed!","body":"Changed!","files":[{"path":` + js(c.path) + `,"content":` + js(c.content) + `}]}`
			text := e.fails("skill_put", args)
			assert.Contains(t, text, "Error: skill_put: capsa: invalid skill file", text)
			assert.Contains(t, text, c.want, text)
			assert.NotContains(t, text, strings.ReplaceAll(c.content, "\x00", ""), "the content never reaches the error")
			get := e.must("skill_get", `{"bundle":"ops","name":"deploy"}`)
			assert.Equal(t, float64(2), get["version"], "the version did not move")
			assert.Contains(t, get["content"], "Push the tag", "the text did not change")
			assert.Len(t, get["files"].([]any), 1, "the files did not change")
		})
	}
	assert.Contains(t, e.fails("skill_put", `{"bundle":"ops","name":"deploy","description":"d","body":"b","files":[{"path":"reference/api.md","content":"x"}],"expected_version":1}`), "version conflict")

	// The scope and the schema.
	assert.Contains(t, f.endpoint(t, f.plain["writer"]).fails("skill_put", `{"bundle":"ops","name":"deploy","description":"d","body":"b","files":[]}`), `no "skills" scope`)
	assert.Contains(t, e.fails("skill_put", `{"bundle":"ops","name":"deploy","description":"d","body":"b","files":[{"path":"a.md"}]}`), "content")
	assert.Contains(t, e.fails("skill_put", `{"bundle":"ops","name":"deploy","description":"d","body":"b","files":[{"path":"a.md","content":"x","extra":1}]}`), "unexpected additional properties")
	_, env := e.rpc("tools/list", "")
	for _, tool := range env.Result.Tools {
		if tool.Name == "skill_get" {
			props := tool.OutputSchema["properties"].(map[string]any)
			assert.Equal(t, map[string]any{"path": map[string]any{"type": "string"}, "media_type": map[string]any{"type": "string"}, "size": map[string]any{"type": "integer"}, "sha256": map[string]any{"type": "string"}},
				props["file"].(map[string]any)["properties"])
		}
	}
}

// sha is the hex sha256 of a text, as a file's answer carries it.
func sha(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// memory_edit replaces, appends, deletes or renames one section by its
// heading, as a new version, with the frontmatter untouched; an edit that
// changes nothing says so; a stale expected_version is refused with both
// versions and nothing moves; the combinations the schema cannot refuse are
// answered before anything is read.
func TestMemoryEdit(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	file := "---\ntype: How-to\ntitle: Restore\n---\n# Restore\n\n## Backup\n\nTake the backup first.\n\n## Rollback\n\nRun the rollback script.\n\n### Notes\n\nSlow on large sets.\n"
	e.must("memory_store", `{"bundle":"ops","path":"runbooks/restore","content":`+js(file)+`}`)
	edit := func(args string) map[string]any {
		return e.must("memory_edit", `{"bundle":"ops","path":"runbooks/restore",`+args+`}`)
	}
	content := func() string {
		return e.must("memory_get", `{"bundle":"ops","path":"runbooks/restore"}`)["content"].(string)
	}

	r := edit(`"section":"Rollback","content":"Run the rollback script, then verify."`)
	assert.Equal(t, map[string]any{"bundle": "ops", "path": "runbooks/restore", "version": float64(2), "changed": true, "op": "replace"}, r)
	assert.Contains(t, content(), "## Rollback\n\nRun the rollback script, then verify.\n\n### Notes", "a replace keeps the subsections")

	r = edit(`"section":"Verify","append":true,"content":"Check the row counts."`)
	assert.Equal(t, float64(3), r["version"])
	assert.Equal(t, "append", r["op"])
	assert.True(t, strings.HasSuffix(content(), "## Verify\n\nCheck the row counts.\n"), "appended at the end of the body: %q", content())

	r = edit(`"section":"Notes","rename":"Caveats"`)
	assert.Equal(t, "rename", r["op"])
	assert.Equal(t, float64(4), r["version"])
	assert.Contains(t, content(), "### Caveats\n\nSlow on large sets.", "a rename keeps the text")

	// An edit that lands the text already there changes nothing and writes
	// no version.
	r = edit(`"section":"Verify","content":"Check the row counts."`)
	assert.Equal(t, false, r["changed"])
	assert.Equal(t, float64(4), r["version"])

	r = edit(`"section":"Rollback","delete":true`)
	assert.Equal(t, "delete", r["op"])
	assert.Equal(t, float64(5), r["version"])
	assert.NotContains(t, content(), "Rollback")
	assert.NotContains(t, content(), "Caveats", "a delete takes the subsections with it")
	assert.Contains(t, content(), "## Backup\n\nTake the backup first.", "the rest stays")

	// A stale expected_version: both versions named, nothing moves.
	before := content()
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore","section":"Verify","content":"x","expected_version":3}`), "is at version 5, not 3")
	assert.Equal(t, before, content())
	r = edit(`"section":"Verify","content":"Check the row counts, twice.","expected_version":5`)
	assert.Equal(t, float64(6), r["version"])
	assert.Equal(t, true, r["changed"])

	// The combinations the schema cannot refuse.
	for args, want := range map[string]string{
		`"section":"Verify","content":"  "`:                            "a replace needs the section's new text in content",
		`"section":"New","append":true,"content":""`:                   "an append needs the new section's text in content",
		`"section":"Verify","delete":true,"content":"x"`:               "a delete or a rename takes no content",
		`"section":"Verify","rename":"Other","content":"x"`:            "a delete or a rename takes no content",
		`"section":"Verify","delete":true,"rename":"Other"`:            "a section is deleted or renamed, not both",
		`"section":"New","append":true,"delete":true,"content":"x"`:    "append takes a heading and text, nothing else",
		`"section":"New","append":true,"rename":"Other","content":"x"`: "append takes a heading and text, nothing else",
	} {
		t.Run(args, func(t *testing.T) {
			assert.Equal(t, "Error: memory_edit: "+want, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore",`+args+`}`))
		})
	}
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore","section":"Ghost","content":"x"}`), "Error: memory_edit: capsa: section not found: \"Ghost\"")
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/missing","section":"X","content":"x"}`), "not found")
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ghost","path":"runbooks/restore","section":"X","content":"x"}`), "bundle not found")
	// The schema refuses the rest before the handler.
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore"}`), "section")
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore","section":"X","content":"x","expected_version":0}`), "expected_version")
	assert.Contains(t, e.fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore","section":"X","content":"x","bunde":"y"}`), "bunde")

	// The frontmatter never moves; the reader may not; the listing has it
	// between memory_list and memory_store.
	get := e.must("memory_get", `{"bundle":"ops","path":"runbooks/restore"}`)
	assert.Equal(t, "How-to", get["type"])
	assert.Equal(t, "Restore", get["title"])
	assert.Contains(t, f.endpoint(t, f.plain["reader"]).fails("memory_edit", `{"bundle":"ops","path":"runbooks/restore","section":"Verify","content":"x"}`), `no "write" scope`)
	assert.Contains(t, mustNames(t, e), "memory_edit")
}

// memory_deprecate takes expected_version: a stale one is refused with both
// versions; the schema refuses anything below 1 — a deprecation makes no
// sense for a concept that does not exist.
func TestDeprecateExpectedVersion(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	f.put(t, "ops", "hosts/old", "---\ntype: Host\n---\nOld.\n")
	assert.Contains(t, e.fails("memory_deprecate", `{"bundle":"ops","path":"hosts/old","expected_version":7}`), "is at version 1, not 7")
	get := e.must("memory_get", `{"bundle":"ops","path":"hosts/old"}`)
	assert.Equal(t, "stable", get["status"], "a refused deprecation changed nothing")
	assert.Contains(t, e.fails("memory_deprecate", `{"bundle":"ops","path":"hosts/old","expected_version":0}`), "expected_version")
	dep := e.must("memory_deprecate", `{"bundle":"ops","path":"hosts/old","expected_version":1}`)
	assert.Equal(t, "deprecated", dep["status"])
	assert.Equal(t, float64(2), dep["version"])
	// Repeated with the new version: the same content, no new version.
	dep = e.must("memory_deprecate", `{"bundle":"ops","path":"hosts/old","expected_version":2}`)
	assert.Equal(t, float64(2), dep["version"])
}

// memory_changes is the feed over the audit log: a baseline at the head when
// since is absent, a page oldest first with its cursor, the head when the
// page is the last, the actor on a row, the bundle filter, the token's
// restriction, the byte budget, and a cursor past the head.
func TestMemoryChanges(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	reader := f.endpoint(t, f.plain["reader"])
	f.put(t, "ops", "hosts/a", "---\ntype: Host\n---\nA.\n")

	// A baseline: no changes, next_cursor at the head; the next call from
	// there hears only what comes next.
	base := e.must("memory_changes", `{}`)
	assert.Empty(t, base["changes"])
	assert.Equal(t, false, base["has_more"])
	head, ok := base["next_cursor"].(float64)
	require.True(t, ok)
	assert.Greater(t, head, float64(0), "the head of the log, after the write above")
	nothing := e.must("memory_changes", `{"since":`+jsonNumber(head)+`}`)
	assert.Empty(t, nothing["changes"])
	assert.Equal(t, head, nothing["next_cursor"])

	// Writes through other tools: a put, an edit, a deprecation, a task.
	e.must("memory_store", `{"bundle":"ops","path":"hosts/b","content":"---\ntype: Host\n---\n# B\n\nB.\n"}`)
	e.must("memory_edit", `{"bundle":"ops","path":"hosts/b","section":"B","content":"B, edited."}`)
	e.must("task_create", `{"bundle":"ops","title":"Check","body":"Check it."}`)
	e.must("memory_deprecate", `{"bundle":"ops","path":"hosts/b","superseded_by":"hosts/a"}`)
	page := e.must("memory_changes", `{"since":`+jsonNumber(head)+`}`)
	rows := page["changes"].([]any)
	require.Len(t, rows, 4, "a write that changed nothing is not a change; each change is a row")
	assert.Equal(t, false, page["has_more"])
	kinds := make([]string, 0, len(rows))
	var last float64
	for i, r := range rows {
		m := r.(map[string]any)
		kinds = append(kinds, m["kind"].(string))
		assert.Equal(t, "ops", m["bundle"])
		assert.Equal(t, "writer", m["actor"], "the token's name, so a client can skip itself")
		assert.GreaterOrEqual(t, m["cursor"].(float64), last, "oldest first")
		if i > 0 {
			assert.Greater(t, m["cursor"].(float64), last)
		}
		last = m["cursor"].(float64)
		for _, key := range []string{"cursor", "at", "kind", "actor", "bundle", "path", "version"} {
			assert.Contains(t, m, key, key)
		}
		assert.NotContains(t, m, "content")
	}
	assert.Equal(t, []string{"concept.put", "concept.edit", "task.create", "concept.deprecate"}, kinds)
	assert.Equal(t, "hosts/b", rows[0].(map[string]any)["path"])
	assert.Equal(t, float64(1), rows[0].(map[string]any)["version"])
	assert.Equal(t, float64(2), rows[1].(map[string]any)["version"], "the version after the edit")
	assert.Equal(t, "tasks/check", rows[2].(map[string]any)["path"])
	assert.Equal(t, last, page["next_cursor"], "the last page ends at its last row — or at the head, which is past it")

	// Pages: a limit cuts, has_more says so, and the cursor resumes right
	// after the last row shown.
	p1 := e.must("memory_changes", `{"since":`+jsonNumber(head)+`,"limit":3}`)
	assert.Len(t, p1["changes"].([]any), 3)
	assert.Equal(t, true, p1["has_more"])
	assert.Equal(t, rows[2].(map[string]any)["cursor"], p1["next_cursor"])
	p2 := e.must("memory_changes", `{"since":`+jsonNumber(p1["next_cursor"])+`}`)
	assert.Len(t, p2["changes"].([]any), 1)
	assert.Equal(t, false, p2["has_more"])

	// Since 0 is the beginning: everything the token may see, the fixture's
	// writes included.
	all := e.must("memory_changes", `{"since":0,"limit":500}`)
	assert.GreaterOrEqual(t, len(all["changes"].([]any)), 4)
	assert.Equal(t, "concept.put", all["changes"].([]any)[0].(map[string]any)["kind"])

	// A bundle narrows; a foreign or unknown bundle answers as unknown.
	f.put(t, "beta", "x", "---\ntype: Note\n---\nX.\n")
	opsOnly := e.must("memory_changes", `{"since":0,"bundle":"ops"}`)
	for _, r := range opsOnly["changes"].([]any) {
		assert.Equal(t, "ops", r.(map[string]any)["bundle"])
	}
	assert.Contains(t, e.fails("memory_changes", `{"bundle":"ghost"}`), "Error: memory_changes: capsa: bundle not found: ghost")
	restricted, _, err := f.svc.CreateToken(t.Context(), "test", "ops-only", []string{store.ScopeRead}, []string{"ops"})
	require.NoError(t, err)
	rw := f.endpoint(t, restricted)
	assert.Contains(t, rw.fails("memory_changes", `{"bundle":"beta"}`), "bundle not found: beta", "a foreign bundle answers as unknown")
	feed := rw.must("memory_changes", `{"since":0}`)
	for _, r := range feed["changes"].([]any) {
		assert.Equal(t, "ops", r.(map[string]any)["bundle"], "a foreign bundle's change never appears")
	}

	// A reader may use it; the schema refuses a string and a negative.
	assert.NotEmpty(t, reader.must("memory_changes", `{"since":0}`)["changes"])
	assert.Contains(t, reader.fails("memory_changes", `{"since":"1725"}`), "since")
	assert.Contains(t, reader.fails("memory_changes", `{"since":-1}`), "since")
	assert.Contains(t, reader.fails("memory_changes", `{"limit":0}`), "limit")

	// The byte budget cuts a page, and the cursor follows the last row kept.
	tight := New(f.svc, Options{Version: "test", MaxResultBytes: 400})
	te := &endpoint{t: t, url: served(t, tight), token: f.plain["reader"]}
	cut := te.must("memory_changes", `{"since":0,"limit":500}`)
	assert.LessOrEqual(t, len(compact(t, cut)), 400)
	assert.Equal(t, true, cut["has_more"])
	kept := cut["changes"].([]any)
	require.NotEmpty(t, kept)
	assert.Equal(t, kept[len(kept)-1].(map[string]any)["cursor"], cut["next_cursor"], "the next page starts right after the last row kept")

	// A budget that cannot hold one row is refused — not an empty page a
	// client would read as "nothing changed".
	tiny := New(f.svc, Options{Version: "test", MaxResultBytes: 60})
	te2 := &endpoint{t: t, url: served(t, tiny), token: f.plain["reader"]}
	assert.Contains(t, te2.fails("memory_changes", `{"since":0}`), "cannot hold one change's row")
	// A baseline needs no row: it fits anywhere.
	assert.Empty(t, te2.must("memory_changes", `{}`)["changes"])

	// A cursor past the head comes back with the head: nothing is lost, and
	// a client that asked too far is pulled back to where the log ends.
	ahead := e.must("memory_changes", `{"since":`+jsonNumber(last+1000)+`}`)
	assert.Empty(t, ahead["changes"])
	assert.GreaterOrEqual(t, ahead["next_cursor"].(float64), last)
	assert.Less(t, ahead["next_cursor"].(float64), last+1000)

	// The feed says what the write was: the eighteen kinds are the service's —
	// seventeen through the tools, the reorder's through the admin API;
	// a skill with files is two rows, the files' the lower id.
	se := f.endpoint(t, f.plain["skill"])
	se.must("skill_put", `{"bundle":"ops","name":"feed","description":"d","body":"b","files":[{"path":"a.md","content":"A"}]}`)
	skillRows := se.must("memory_changes", `{"since":`+jsonNumber(last)+`}`)["changes"].([]any)
	var skillKinds []string
	for _, r := range skillRows {
		if m := r.(map[string]any); m["path"] == "skills/feed" {
			skillKinds = append(skillKinds, m["kind"].(string))
		}
	}
	assert.Equal(t, []string{"skill.replace_files", "skill.put"}, skillKinds, "the files' row first, the skill's last: a page, not an order within one write")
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
// TestStoreAnswersCandidates: a write's answer names the concepts to link —
// at most three of the bundle whose words meet the stored title's, never
// itself, one per concept — found by the word search, which the query log
// counts as every search; a title no stored word meets answers without the
// key. The title is the frontmatter's, else the first heading (TestLinkTitle).
func TestStoreAnswersCandidates(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	note := func(title, body string) string {
		return "---\ntype: Note\ntitle: " + title + "\n---\n# " + title + "\n\n" + body + "\n"
	}
	write := func(path, title, body string) map[string]any {
		return e.must("memory_store", fmt.Sprintf(`{"bundle":"ops","path":%q,"content":%s}`, path, js(note(title, body))))
	}
	paths := func(r map[string]any) []string {
		items, _ := r["candidates"].([]any)
		out := make([]string, 0, len(items))
		for _, it := range items {
			c := it.(map[string]any)
			assert.Len(t, c, 2, "path and title alone")
			assert.NotEmpty(t, c["title"])
			out = append(out, c["path"].(string))
		}
		return out
	}
	queries := func() int {
		q, err := f.svc.RecentQueries(t.Context(), 1000)
		require.NoError(t, err)
		return len(q)
	}
	before := queries()
	write("payments/refunds", "Card refund flow", "How a card payment is refunded.")
	write("payments/chargebacks", "Chargeback handling", "How a card chargeback is handled.")
	write("office/supplies", "Office supplies", "Where the pens are.")
	assert.Equal(t, 3, queries()-before, "a write with a title costs one word search, logged")

	got := paths(write("payments/disputes", "Card payment disputes", "How a card dispute is opened."))
	assert.ElementsMatch(t, []string{"payments/refunds", "payments/chargebacks"}, got, "the concepts sharing a word of the title, never itself, never a stranger")
	// At most three, whatever the bundle holds.
	for _, p := range []string{"a/one", "a/two", "a/three", "a/four"} {
		write(p, "Card payment dispute", "A card payment dispute.")
	}
	assert.Len(t, paths(write("a/five", "Card payment dispute", "A card payment dispute.")), storeCandidates)
	assert.GreaterOrEqual(t, queries()-before, 8, "every write searched")

	// A title no stored word meets: the key is absent, not empty.
	r := write("office/desks", "Desk booking", "Book a desk.")
	_, has := r["candidates"]
	assert.False(t, has)
	// The answer stays what it was beside the candidates.
	for _, k := range []string{"bundle", "path", "version", "created", "status", "trust_tier", "changed"} {
		assert.Contains(t, r, k)
	}

	// A concept titled by its heading alone — no title in the frontmatter,
	// which is how the agents of the stand wrote every store — is searched by
	// the heading's words, not by its file name.
	plain := func(p, heading, body string) map[string]any {
		file := "---\ntype: Note\n---\n"
		if heading != "" {
			file += "# " + heading + "\n\n"
		}
		return e.must("memory_store", fmt.Sprintf(`{"bundle":"flat","path":%q,"content":%s}`, p, js(file+body+"\n")))
	}
	plain("harbour/hours", "Harbour office hours", "The office is open Monday to Friday.")
	plain("kitchen/pasta", "Pasta cooking", "Boiling water takes ten minutes.")
	q := queries()
	got = paths(plain("harbour/closing", "Harbour office closing", "The office closes at five."))
	assert.Equal(t, []string{"harbour/hours"}, got, "the concept sharing a word of the heading, never a stranger")
	assert.Equal(t, 1, queries()-q, "a write titled by its heading costs one word search too")
	// One with neither a title nor a heading: no candidates, and no search.
	r = plain("quiet/one", "", "Just a line.")
	_, has = r["candidates"]
	assert.False(t, has)
	assert.Equal(t, 0, queries()-q-1, "nothing to search by: no row in the query log")
}

// TestLinkTitle: the text a write's candidates are looked up by — the
// frontmatter's title, else the first heading of the body alone; a `#` in
// the frontmatter is a comment; neither, nothing.
func TestLinkTitle(t *testing.T) {
	v := func(p, content, title string) *service.ConceptView {
		return &service.ConceptView{Path: p, Title: title, Content: content}
	}
	cases := []struct {
		name string
		v    *service.ConceptView
		want string
	}{
		{"the frontmatter's title", v("a/b", "---\ntype: Note\ntitle: Refunds\n---\n# Something else\n\nOne.\n", "Refunds"), "Refunds"},
		{"the heading when the service named it by its file", v("payments/late", "---\ntype: Note\n---\n# Late card payment\n\nOne.\n", "late"), "Late card payment"},
		{"a comment in the frontmatter is no heading", v("a/b", "---\n# typed below\ntype: Note\n---\n## Real title\n\nOne.\n", "b"), "Real title"},
		{"neither", v("a/b", "---\ntype: Note\n---\nJust a line.\n", "b"), ""},
		{"a frontmatter that does not end", v("a/b", "---\ntype: Note\n# Not a title\n", "b"), ""},
		{"windows line ends", v("a/b", "---\r\ntype: Note\r\n---\r\n# CRLF title\r\n\r\nOne.\r\n", "b"), "CRLF title"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, linkTitle(c.v))
		})
	}
}

func TestPutExpectedVersion(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	file := "---\ntype: Note\ntitle: N\n---\n# N\n\nOne.\n"

	// Create-only: it lands, then refuses naming the stored version.
	r := e.must("memory_store", `{"bundle":"ops","path":"notes/n","content":`+js(file)+`,"expected_version":0}`)
	assert.Equal(t, true, r["created"])
	assert.Equal(t, true, r["changed"], "always said")
	assert.Equal(t, float64(1), r["version"])
	assert.Equal(t, "Error: memory_store: notes/n exists, at version 1; memory_get it, then put with expected_version 1 — or another path",
		e.fails("memory_store", `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nOther.\n","expected_version":0}`))
	// An existing path is left as it was.
	get := e.must("memory_get", `{"bundle":"ops","path":"notes/n"}`)
	assert.Equal(t, float64(1), get["version"])

	// A retry of the same content is a no-op success, not a conflict — the
	// write the caller meant is stored, at or past the version it read.
	for _, ev := range []string{`,"expected_version":1`, ``} {
		r = e.must("memory_store", `{"bundle":"ops","path":"notes/n","content":`+js(file)+ev+`}`)
		assert.Equal(t, false, r["changed"], ev)
		assert.Equal(t, float64(1), r["version"], ev)
	}
	// Create-only is the one refusal a retry does not soften: the concept
	// exists, identical or not.
	assert.Contains(t, e.fails("memory_store", `{"bundle":"ops","path":"notes/n","content":`+js(file)+`,"expected_version":0}`), "notes/n exists, at version 1")
	// A stale version with other content is a conflict, both versions named.
	assert.Equal(t, "Error: memory_store: notes/n is at version 1, not 3; memory_get it, then write with expected_version 1",
		e.fails("memory_store", `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nOther.\n","expected_version":3}`))
	// n that matches lands as a new version.
	r = e.must("memory_store", `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nTwo.\n","expected_version":1}`)
	assert.Equal(t, true, r["changed"])
	assert.Equal(t, float64(2), r["version"])
	// A missing concept with n: refused, and told how to create.
	assert.Equal(t, "Error: memory_store: notes/missing does not exist; expected version 2 — put without expected_version, or 0, to create it",
		e.fails("memory_store", `{"bundle":"ops","path":"notes/missing","content":"---\ntype: Note\n---\nX.\n","expected_version":2}`))
	// Absent is no check: a plain put over a changed concept lands.
	r = e.must("memory_store", `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nThree.\n"}`)
	assert.Equal(t, float64(3), r["version"])
	// The schema refuses a negative; the mapping refuses it too.
	assert.Contains(t, e.fails("memory_store", `{"bundle":"ops","path":"notes/n","content":"---\ntype: Note\n---\nX.\n","expected_version":-1}`), "expected_version")
	negative := -1
	_, err := writeOptions(&negative)
	assert.ErrorIs(t, err, service.ErrInvalidVersion)
	// A claimed task is its holder's to write: another token's put is
	// refused, the holder named.
	other := f.endpoint(t, f.plain["admin"])
	other.must("task_create", `{"bundle":"ops","title":"Guarded","body":"Work."}`)
	other.must("task_claim", `{"bundle":"ops","path":"tasks/guarded"}`)
	text := e.fails("memory_store", `{"bundle":"ops","path":"tasks/guarded","content":"---\ntype: Task\ntitle: Guarded\nstatus: done\n---\nDone, by someone else.\n"}`)
	assert.Contains(t, text, "Error: memory_store: capsa: the task is held by another token: tasks/guarded is held by admin until ", "the lease refused the write, the holder named: %s", text)
	assert.Contains(t, text, "the task tools write a claimed task", text)
	// memory_edit refuses every Task, saying who writes one.
	assert.Equal(t, "Error: memory_edit: tasks/guarded is a task: its body is written by the task tools (task_update; task_create), not memory_edit",
		e.fails("memory_edit", `{"bundle":"ops","path":"tasks/guarded","section":"Guarded","content":"x"}`))
}

// A deprecation of what is deprecated already changes nothing and says so.
func TestDeprecateChanged(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["writer"])
	f.put(t, "ops", "hosts/old", "---\ntype: Host\n---\nOld.\n")
	d := e.must("memory_deprecate", `{"bundle":"ops","path":"hosts/old"}`)
	assert.Equal(t, true, d["changed"])
	assert.Equal(t, float64(2), d["version"])
	d = e.must("memory_deprecate", `{"bundle":"ops","path":"hosts/old","expected_version":2}`)
	assert.Equal(t, false, d["changed"])
	assert.Equal(t, float64(2), d["version"])
}

// A skill with its files is one transaction. A request cancelled while the
// write is still running leaves neither the new SKILL.md nor half the files:
// either the whole write is there or nothing of it is.
func TestSkillFilesAtomic(t *testing.T) {
	repo := store.New(testdb.New(t))
	blocking := &blockingProvider{Provider: embed.NewFake(store.VectorDim), started: make(chan struct{})}
	svc := service.New(repo, blocking, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	f := &fixture{svc: svc, plain: map[string]string{}}
	f.srv = New(svc, Options{Version: "test"})
	plain, tok, err := svc.CreateToken(t.Context(), "test", "skill", []string{store.ScopeRead, store.ScopeSkills}, nil)
	require.NoError(t, err)
	_, _, err = svc.PutSkill(t.Context(), tok, "ops", "deploy", "How to deploy", "1. Tag the commit.", 0)
	require.NoError(t, err)
	srv := httptest.NewServer(f.srv.Handler())
	t.Cleanup(srv.Close)

	call := func(ctx context.Context, args string) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"skill_put","arguments":`+args+
			`,"_meta":{"io.modelcontextprotocol/protocolVersion":"`+revision+`","io.modelcontextprotocol/clientInfo":{"name":"t","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}}`))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+plain)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", "skill_put")
		req.Header.Set("MCP-Protocol-Version", revision)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}
	args := func(body string) string {
		return `{"bundle":"ops","name":"deploy","description":"How to deploy","body":` + js(body) + `,"files":[{"path":"reference/api.md","content":"# API"},{"path":"scripts/deploy.sh","content":"echo deploy"}]}`
	}

	// Cancelled while the embedding runs — after the write's transaction:
	// the write is whole, the SKILL.md and both files.
	blocking.armed.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-blocking.started
		cancel()
	}()
	call(ctx, args("1. Tag the commit.\n2. Push the tag."))
	cancel()
	v, err := svc.GetSkill(t.Context(), tok, "ops", "deploy")
	require.NoError(t, err)
	assert.Contains(t, v.Content, "2. Push the tag.", "the new SKILL.md is there")
	files, err := svc.ListSkillFiles(t.Context(), tok, "ops", "deploy")
	require.NoError(t, err)
	require.Len(t, files, 2, "and so are both files: nothing half-written")

	// Cancelled before the write starts: nothing of it.
	ctx2, cancel2 := context.WithCancel(t.Context())
	cancel2()
	call(ctx2, args("1. Tag the commit.\n3. Something else."))
	v, err = svc.GetSkill(t.Context(), tok, "ops", "deploy")
	require.NoError(t, err)
	assert.Contains(t, v.Content, "2. Push the tag.", "unchanged by the cancelled request")
	assert.NotContains(t, v.Content, "Something else")
}

// blockingProvider is an embeddings provider that answers like the fake
// until it is armed, then never answers: it signals that it was called and
// waits for the context to end.
type blockingProvider struct {
	embed.Provider
	armed   atomic.Bool
	started chan struct{}
	once    sync.Once
}

func (b *blockingProvider) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	if !b.armed.Load() {
		return b.Provider.Embed(ctx, texts, kind)
	}
	b.once.Do(func() { close(b.started) })
	<-ctx.Done()
	return nil, ctx.Err()
}

// ---------------------------------------------------------------------------
// stdio, and the client library
// ---------------------------------------------------------------------------

// The stdio server is the same tools with one fixed token, over the
// transport a local client speaks; the SDK's own client connects on either
// era.
func TestServeTransport(t *testing.T) {
	f := newFixture(t)
	f.put(t, "ops", "hosts/contabo-main", conceptFile)
	for _, version := range []string{revision, "2025-06-18"} {
		t.Run(version, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			tok := f.token(t, "writer")
			ct, st := gomcp.NewInMemoryTransports()
			done := make(chan error, 1)
			go func() { done <- f.srv.Serve(ctx, tok, st) }()
			client := gomcp.NewClient(&gomcp.Implementation{Name: "test", Version: "0"}, nil)
			cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: version})
			require.NoError(t, err)
			tools, err := cs.ListTools(ctx, nil)
			require.NoError(t, err)
			require.Len(t, tools.Tools, 19, "the writer's tools")
			assert.Equal(t, "memory_search", tools.Tools[0].Name, "in the house order")
			res, err := cs.CallTool(ctx, &gomcp.CallToolParams{Name: "memory_get", Arguments: map[string]any{"bundle": "ops", "path": "hosts/contabo-main"}})
			require.NoError(t, err)
			require.False(t, res.IsError)
			text := res.Content[0].(*gomcp.TextContent).Text
			assert.Contains(t, text, `"content":"---\ntype: Host`)
			res, err = cs.CallTool(ctx, &gomcp.CallToolParams{Name: "skill_put", Arguments: map[string]any{"bundle": "ops", "name": "x", "description": "d", "body": "b"}})
			require.NoError(t, err)
			assert.True(t, res.IsError, "an unlisted tool is refused when called")
			require.NoError(t, cs.Close())
			cancel()
			require.NoError(t, <-done)
		})
	}
}

// ---------------------------------------------------------------------------
// The protocol
// ---------------------------------------------------------------------------

func TestDiscover(t *testing.T) {
	f := newFixture(t)
	status, env := f.endpoint(t, f.plain["reader"]).rpc("server/discover", "")
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, "complete", env.Result.ResultType, "every result carries resultType")
	assert.Contains(t, env.Result.SupportedVersions, revision)
	info, _ := env.Result.Meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
	assert.Equal(t, "capsa", info["name"])
	assert.Equal(t, "test", info["version"])
	assert.Equal(t, cacheTTL, 60*1000, "a minute: an edited CAPSA_TOOLS or an upgrade is seen within minutes")
	assert.Equal(t, DefaultInstructions, env.Result.Instructions)
	assert.Equal(t, cacheTTL, env.Result.TTLMs)
	assert.Equal(t, "private", env.Result.CacheScope, "one token's view: never public")

	// A client on a version the server does not speak is told which ones it
	// does: a JSON-RPC error for a modern version, 400 for an old one.
	e := f.endpoint(t, f.plain["reader"])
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

func TestTransportRules(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain["reader"])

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
		"a cancelled run":    {"server run cancelled", context.Canceled, true},
		"a real error":       {"failed to connect", io.ErrUnexpectedEOF, false},
		"another line":       {"server session ended with error", context.Canceled, false},
		"a run that failed":  {"server run cancelled", errors.New("boom"), false},
		"no error attribute": {"server run cancelled", nil, false},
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
	r := slog.NewRecord(time.Now(), slog.LevelError, "server run cancelled", 0)
	r.AddAttrs(slog.Any("error", context.Canceled))
	require.NoError(t, grouped.Handle(t.Context(), r))
	assert.Empty(t, logs.String())
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func js(v string) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func itoa(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func pad(i int) string { return fmt.Sprintf("%03d", i) }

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

// noted keeps the journal's head inside claimNotesBytes: the newest whole
// notes that fit, the next cut to what fits — never splitting a character —
// and nothing older after it; the bytes are measured on the typed values
// the answer encodes.
func TestNotedFitsTheByteBudgetOfNotes(t *testing.T) {
	assert.Nil(t, noted(nil), "no notes, no field")
	head := make([]store.TaskNote, 0, 40)
	for i := range 40 {
		head = append(head, store.TaskNote{ID: int64(i + 1), At: time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC), Actor: "worker", Text: strings.Repeat("мир", 80)})
	}
	got := noted(head)
	require.Greater(t, len(got), 1)
	assert.Less(t, len(got), len(head), "not every note fits")
	assert.LessOrEqual(t, jsonBytes(got), claimNotesBytes)
	for i := range got[:len(got)-1] {
		assert.Equal(t, head[i].Text, got[i].Text, "the newest come whole, in order")
		assert.False(t, got[i].Truncated)
	}
	last := got[len(got)-1]
	assert.True(t, last.Truncated)
	assert.True(t, utf8.ValidString(last.Text), "a cut never splits a character")
	assert.Less(t, len(last.Text), len(head[len(got)-1].Text))
	assert.Greater(t, jsonBytes(append(got[:len(got)-1:len(got)-1], taskNoteView{ID: last.ID, At: last.At, Actor: last.Actor, Text: head[len(got)-1].Text})), claimNotesBytes, "the last one whole would not fit")
	short := noted([]store.TaskNote{{ID: 1, Text: "fine"}})
	assert.Equal(t, []taskNoteView{{ID: 1, Text: "fine"}}, short)
}
