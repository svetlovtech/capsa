package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// marker opens a value a test sends over a bound: an answer that refuses the
// value carries its length alone, so the marker is in none of them.
const marker = "Zq7marker"

// The schema no longer refuses a query over the bound: `minLength` stays, the
// query's `maxLength` is gone, and the description names the bound the
// service cuts to. The number is the service's, read from it, never copied
// into the description by hand. A query one character over the bound, in
// either script, is cut to its first characters and searched; one at the
// bound is searched whole and names no cut.
func TestSearchQueryHasABound(t *testing.T) {
	var schema struct {
		Properties struct {
			Query struct {
				MinLength   int    `json:"minLength"`
				MaxLength   int    `json:"maxLength"`
				Description string `json:"description"`
			} `json:"query"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal([]byte(searchSchema), &schema))
	assert.Equal(t, 1, schema.Properties.Query.MinLength, "an empty query is refused as before")
	assert.Zero(t, schema.Properties.Query.MaxLength, "the bound is the service's cut now, not the schema's refusal")
	assert.Contains(t, schema.Properties.Query.Description, strconv.Itoa(service.MaxQueryRunes), "the description names the bound the service cuts to")

	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	// A Cyrillic letter is two bytes: the cut is counted in characters, and
	// one character over the bound is searched, never refused.
	for _, letter := range []string{"a", "ы"} {
		at := strings.Repeat(letter, service.MaxQueryRunes)
		out := e.must("memory_search", `{"query":"`+at+`"}`)
		_, cut := out["query_runes"]
		assert.False(t, cut, "a query at the bound names no cut: "+letter)
		assert.Contains(t, out, "mode", "a query at the bound is searched with: "+letter)

		over := strings.Repeat(letter, service.MaxQueryRunes+1)
		env, text := e.call("memory_search", `{"query":"`+over+`"}`)
		assert.Nil(t, env.Error, "an answer, not a protocol error: "+letter)
		assert.False(t, env.Result.IsError, "nothing is refused by the bound: "+letter)
		out = mustJSON(t, text)
		assert.EqualValues(t, service.MaxQueryRunes+1, out["query_runes"], "the answer names the length the query had: "+letter)
		assert.Contains(t, out, "mode", "the cut query is searched with: "+letter)
	}
}

// A query over the bound is answered, not refused, on both transports: the
// cut query is searched, the answer names the length the query had, and it
// carries no word of the query itself.
func TestSearchQueryOverItsBoundIsSearchedOnBothTransports(t *testing.T) {
	f := newFixture(t)
	over := marker + strings.Repeat("a", service.MaxQueryRunes)
	args := `{"query":"` + over + `"}`
	n := utf8.RuneCountInString(over)

	t.Run("HTTP", func(t *testing.T) {
		e := f.endpoint(t, f.plain[tokenReader])
		status, env := e.rpc("tools/call", `{"name":"`+searchTool.Name+`","arguments":`+args+`}`)
		require.Equal(t, status, 200)
		assert.Nil(t, env.Error, "an answer, not a protocol error")
		assert.False(t, env.Result.IsError, "nothing is refused by the bound")
		var out map[string]any
		require.NoError(t, json.Unmarshal(env.Result.StructuredContent, &out))
		assert.EqualValues(t, n, out["query_runes"], "the answer names the length the query had")
		assert.NotContains(t, string(env.Result.StructuredContent), marker, "the answer carries the length of the query, never the query")
	})

	t.Run("stdio", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		ct, st := mcp.NewInMemoryTransports()
		done := make(chan error, 1)
		tok := f.token(t, tokenReader)
		go func() { done <- f.srv.Serve(ctx, tok, st) }()
		client := mcp.NewClient(&mcp.Implementation{Name: testVersion, Version: "0"}, nil)
		cs, err := client.Connect(ctx, ct, nil)
		require.NoError(t, err)
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: searchTool.Name, Arguments: map[string]any{"query": over}})
		require.NoError(t, err, "an answer, not a protocol error")
		require.NotNil(t, res)
		require.False(t, res.IsError)
		raw, err := json.Marshal(res)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"query_runes":`+strconv.Itoa(n))
		assert.NotContains(t, string(raw), marker, "the answer carries the length of the query, never the query")
		require.NoError(t, cs.Close())
		cancel()
		require.NoError(t, <-done)
	})
}

// Every string argument with a maxLength in a listed tool's schema is refused
// over it before the SDK reads it: the answer is an isError one that names the
// argument, its length and the bound, and carries no word of the value. An
// element of an array of strings is refused the same way, by its place. The
// search's query carries no maxLength — its bound is the service's cut.
func TestAnArgumentOverItsBoundIsRefusedWithoutItsText(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	status, env := e.rpc("tools/list", "")
	require.Equal(t, status, 200)
	assert.Nil(t, env.Error)

	bounded := 0
	for _, tool := range env.Result.Tools {
		var props map[string]struct {
			MaxLength int `json:"maxLength"`
			// An element of a property that is an array of strings is bounded as the property would be.
			Items struct {
				MaxLength int `json:"maxLength"`
			} `json:"items"`
		}
		raw, err := json.Marshal(tool.InputSchema["properties"])
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &props), tool.Name)
		for _, name := range slices.Sorted(maps.Keys(props)) {
			limit, place := props[name].MaxLength, name
			if limit == 0 {
				limit, place = props[name].Items.MaxLength, name+"[0]"
			}
			if limit == 0 {
				continue
			}
			bounded++
			over := marker + strings.Repeat("a", limit)
			var value any = over
			if place != name {
				value = []string{over}
			}
			args, err := json.Marshal(map[string]any{name: value})
			require.NoError(t, err)
			status, raw := e.request("tools/call", `{"name":"`+tool.Name+`","arguments":`+string(args)+`}`)
			if len(over) >= maxRequestBytes {
				// A bound as wide as the request's own — replace_with's — is the transport's to refuse on
				// this door: the body stands over its bound before an argument is read, and the answer
				// names that bound, never a word of the value.
				assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%s.%s", tool.Name, name)
				assert.Contains(t, raw, strconv.Itoa(maxRequestBytes), "%s.%s: the answer names the request's bound", tool.Name, name)
				assert.NotContains(t, raw, marker, "%s.%s: the answer carries no word of the value", tool.Name, name)
				continue
			}
			var answer envelope
			require.NoError(t, json.Unmarshal([]byte(raw), &answer), raw)
			assert.Nil(t, answer.Error, "%s.%s: an answer, not a protocol error", tool.Name, name)
			assert.True(t, answer.Result.IsError, "%s.%s is refused", tool.Name, name)
			text, _ := answer.Result.Content[0]["text"].(string)
			want := "Error: " + tool.Name + ": " + place + ": " + strconv.Itoa(len(over)) + " characters, at most " + strconv.Itoa(limit)
			assert.Equal(t, want, text, tool.Name+"."+name)
			assert.NotContains(t, raw, marker, "%s.%s: the answer carries the length, never the value", tool.Name, name)
		}
	}
	// Seventeen: memory_context mirrors memory_search's source, which joined memory_changes.cursor and the six
	// when the search took the excluded paths, the source and the generated range; memory_edit's find and
	// replace_with joined them with the substitute, and its clear with the frontmatter's operation; memory_deprecate's
	// source — memory_search's own entry, taken by the filter form — closed the thirteen; the tasks' three joined
	// them with an addressee, each a login of at most 64 characters: task_create's assign, task_list's assignee and
	// task_update's assign; task_update's note, a closing note of at most 2000 characters, joined them
	// last; memory_read's query, the question each document is read by, at most 8192 characters, joined
	// them after; memory_digest's cursor, memory_changes' own bound, joined them last of all;
	// memory_diff's path and cursor, a concept's path and a page's cursor, joined them after. A bundle is a
	// slug, at most 100 characters by the service's grammar: every tool that takes one bounds it — twenty
	// built-ins and the tasks plugin's five — for a refusal by the service would quote the name asked. A
	// section, a heading as the file writes it, is at most 4096 characters on memory_get, memory_read and
	// memory_edit: memory_get's refusal of a heading the file has not quotes it. An element of the excluded
	// paths is bounded on memory_search, memory_context and memory_deprecate, and refused by its place.
	assert.Equal(t, 52, bounded, "the bounded arguments of the writer's catalog")

	// under carries no maxLength, as rename does: its bound is the request's own, and on this door the body
	// stands over it before an argument is read — the answer names that bound, never a word of the value.
	over := marker + strings.Repeat("a", maxRequestBytes)
	args, err := json.Marshal(map[string]string{"bundle": "ops", "path": "runbooks/restore", "section": "Backup", "move": "under", "under": over})
	require.NoError(t, err)
	status, raw := e.request("tools/call", `{"name":"`+toolMemoryEdit+`","arguments":`+string(args)+`}`)
	assert.Equal(t, http.StatusRequestEntityTooLarge, status, "memory_edit.under")
	assert.Contains(t, raw, strconv.Itoa(maxRequestBytes), "memory_edit.under: the answer names the request's bound")
	assert.NotContains(t, raw, marker, "memory_edit.under: the answer carries no word of the value")

	// The one bound the HTTP door cannot reach is the argument's own where no body bound stands: over the
	// in-memory transport a replace_with past the request's bound is refused before the SDK reads it, naming
	// its length and the bound — never a word of the value. under is not asked of here: it carries no
	// maxLength, and this transport has no bound of a body — nothing refuses its length in memory.
	t.Run("in memory", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		ct, st := mcp.NewInMemoryTransports()
		done := make(chan error, 1)
		tok := f.token(t, tokenWriter)
		go func() { done <- f.srv.Serve(ctx, tok, st) }()
		client := mcp.NewClient(&mcp.Implementation{Name: testVersion, Version: "0"}, nil)
		cs, err := client.Connect(ctx, ct, nil)
		require.NoError(t, err)
		defer func() {
			require.NoError(t, cs.Close())
			cancel()
			require.NoError(t, <-done)
		}()
		over := marker + strings.Repeat("a", maxRequestBytes)
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: toolMemoryEdit, Arguments: map[string]any{"replace_with": over}})
		require.NoError(t, err, "an answer, not a protocol error")
		require.NotNil(t, res)
		require.True(t, res.IsError, "replace_with over its bound is refused")
		raw, err := json.Marshal(res)
		require.NoError(t, err)
		assert.Contains(t, string(raw), "Error: "+toolMemoryEdit+": replace_with: "+strconv.Itoa(len(over))+" characters, at most "+strconv.Itoa(maxRequestBytes))
		assert.NotContains(t, string(raw), marker, "the answer carries the length, never the value")
	})
}

// The values of an object of strings (where, on memory_search and memory_list; the values of set, on
// memory_edit) carry a bound in the schema as a string argument does, and are refused over it the same
// way: before the SDK reads the call — its own refusal would quote the value whole — with the argument's
// name, the length and the bound, and never a key or a letter of the value.
func TestAValueOfWhereOverItsBoundIsRefusedWithoutItsText(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	status, env := e.rpc("tools/list", "")
	require.Equal(t, status, 200)
	assert.Nil(t, env.Error)

	bounded := 0
	for _, tool := range env.Result.Tools {
		raw, err := json.Marshal(tool.InputSchema["properties"])
		require.NoError(t, err)
		var props map[string]struct {
			AdditionalProperties struct {
				MaxLength int `json:"maxLength"`
			} `json:"additionalProperties"`
		}
		if json.Unmarshal(raw, &props) != nil { //nolint:errchkjson // a schema of another shape lists no object of strings
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(props)) {
			limit := props[name].AdditionalProperties.MaxLength
			if limit == 0 {
				continue
			}
			bounded++
			over := marker + strings.Repeat("a", limit)
			args, err := json.Marshal(map[string]any{name: map[string]string{marker: over}})
			require.NoError(t, err)
			status, raw := e.request("tools/call", `{"name":"`+tool.Name+`","arguments":`+string(args)+`}`)
			if limit >= maxRequestBytes {
				// A value's bound as wide as the request's own — set's — is the transport's to refuse on this
				// door: the body stands over its bound before a value is read, and the answer names that
				// bound, never a word of the value. The value's own bound is reached in memory, below.
				assert.Equal(t, http.StatusRequestEntityTooLarge, status, "%s.%s", tool.Name, name)
				assert.Contains(t, raw, strconv.Itoa(maxRequestBytes), "%s.%s: the answer names the request's bound", tool.Name, name)
				assert.NotContains(t, raw, marker, "%s.%s: the answer carries no word of the value", tool.Name, name)
				continue
			}
			var answer envelope
			require.NoError(t, json.Unmarshal([]byte(raw), &answer), raw)
			assert.Nil(t, answer.Error, "%s.%s: an answer, not a protocol error", tool.Name, name)
			assert.True(t, answer.Result.IsError, "%s.%s is refused", tool.Name, name)
			text, _ := answer.Result.Content[0]["text"].(string)
			assert.Equal(t, "Error: "+tool.Name+": "+name+": a value of "+strconv.Itoa(len(over))+" characters, at most "+strconv.Itoa(limit), text, tool.Name+"."+name)
			assert.NotContains(t, raw, marker, "%s.%s: the answer carries the length, never the key or the value", tool.Name, name)
		}
	}
	// Five: where on memory_search, on memory_context, on memory_deprecate — the filter form's entry, memory_search's
	// own — and on memory_list, and the values of set on memory_edit, in the writer's catalog.
	assert.Equal(t, 5, bounded, "the objects of bounded strings, in the writer's catalog")

	// The one bound the HTTP door cannot reach is the value's own where no body bound stands: over the
	// in-memory transport a value of set past the request's bound is refused before the SDK reads it, naming
	// the argument, the length and the bound — never a key or a word of the value.
	t.Run("in memory", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		ct, st := mcp.NewInMemoryTransports()
		done := make(chan error, 1)
		tok := f.token(t, tokenWriter)
		go func() { done <- f.srv.Serve(ctx, tok, st) }()
		client := mcp.NewClient(&mcp.Implementation{Name: testVersion, Version: "0"}, nil)
		cs, err := client.Connect(ctx, ct, nil)
		require.NoError(t, err)
		defer func() {
			require.NoError(t, cs.Close())
			cancel()
			require.NoError(t, <-done)
		}()
		over := marker + strings.Repeat("a", maxRequestBytes)
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: toolMemoryEdit, Arguments: map[string]any{"set": map[string]any{marker: over}}})
		require.NoError(t, err, "an answer, not a protocol error")
		require.NotNil(t, res)
		require.True(t, res.IsError, "a value of set over its bound is refused")
		raw, err := json.Marshal(res)
		require.NoError(t, err)
		assert.Contains(t, string(raw), "Error: "+toolMemoryEdit+": set: a value of "+strconv.Itoa(len(over))+" characters, at most "+strconv.Itoa(maxRequestBytes))
		assert.NotContains(t, string(raw), marker, "the answer carries the length, never the key or the value")
	})
}
