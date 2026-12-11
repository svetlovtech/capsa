package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// marker opens a value a test sends over a bound: an answer that refuses the
// value carries its length alone, so the marker is in none of them.
const marker = "Zq7marker"

// queryRefusal is what memory_search answers to a query of n characters over
// its bound: the sentence the HTTP routes answer, behind the tool's name.
func queryRefusal(n int) string {
	return "Error: " + searchTool.Name + ": " + service.ErrQueryTooLong.Error() + ", not " + strconv.Itoa(n)
}

// The query of memory_search has a bound in its schema: a query over it is
// refused before the handler runs, and one at the bound is searched with. The
// number is the service's, which refuses a longer query again behind the schema.
func TestSearchQueryHasABound(t *testing.T) {
	var schema struct {
		Properties struct {
			Query struct {
				MaxLength int `json:"maxLength"`
			} `json:"query"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal([]byte(searchSchema), &schema))
	assert.Equal(t, service.MaxQueryRunes, schema.Properties.Query.MaxLength, "the schema and the service bound a query alike")

	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenReader])
	// A Cyrillic letter is two bytes: at the bound the query is searched with,
	// and one letter over it is refused as 8,193 characters, never as bytes.
	for _, letter := range []string{"a", "ы"} {
		at := strings.Repeat(letter, service.MaxQueryRunes)
		assert.Contains(t, e.must("memory_search", `{"query":"`+at+`"}`), "mode", "a query at the bound is searched with: "+letter)
		env, text := e.call("memory_search", `{"query":"`+at+letter+`"}`)
		assert.Nil(t, env.Error, "an answer, not a protocol error: "+letter)
		assert.True(t, env.Result.IsError, "a query one character over the bound is refused: "+letter)
		assert.Equal(t, queryRefusal(service.MaxQueryRunes+1), text, letter)
	}
}

// A query over its bound is refused before the SDK reads it, in capsa's own
// words: an isError answer, never a protocol error, with the length and the
// bound — on both transports. The SDK's own refusal quotes the query whole.
func TestSearchQueryOverItsBoundIsRefusedInCapsasWords(t *testing.T) {
	f := newFixture(t)
	over := marker + strings.Repeat("a", service.MaxQueryRunes)
	args := `{"query":"` + over + `"}`

	t.Run("HTTP", func(t *testing.T) {
		e := f.endpoint(t, f.plain[tokenReader])
		status, raw := e.request("tools/call", `{"name":"`+searchTool.Name+`","arguments":`+args+`}`)
		require.Equal(t, status, 200)
		assert.Contains(t, raw, `"isError":true`)
		assert.Contains(t, raw, queryRefusal(len(over)))
		assert.NotContains(t, raw, marker, "the answer carries the length of the query, never the query")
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
		require.True(t, res.IsError)
		raw, err := json.Marshal(res)
		require.NoError(t, err)
		assert.Contains(t, string(raw), queryRefusal(len(over)))
		assert.NotContains(t, string(raw), marker, "the answer carries the length of the query, never the query")
		require.NoError(t, cs.Close())
		cancel()
		require.NoError(t, <-done)
	})
}

// Every string argument with a maxLength in a listed tool's schema is refused
// over it before the SDK reads it: the answer is an isError one that names the
// argument, its length and the bound, and carries no word of the value.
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
		}
		raw, err := json.Marshal(tool.InputSchema["properties"])
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &props), tool.Name)
		for _, name := range slices.Sorted(maps.Keys(props)) {
			limit := props[name].MaxLength
			if limit == 0 {
				continue
			}
			bounded++
			over := marker + strings.Repeat("a", limit)
			args, err := json.Marshal(map[string]string{name: over})
			require.NoError(t, err)
			_, raw := e.request("tools/call", `{"name":"`+tool.Name+`","arguments":`+string(args)+`}`)
			var answer envelope
			require.NoError(t, json.Unmarshal([]byte(raw), &answer), raw)
			assert.Nil(t, answer.Error, "%s.%s: an answer, not a protocol error", tool.Name, name)
			assert.True(t, answer.Result.IsError, "%s.%s is refused", tool.Name, name)
			want := "Error: " + tool.Name + ": " + name + ": " + strconv.Itoa(len(over)) + " characters, at most " + strconv.Itoa(limit)
			if tool.Name == searchTool.Name && name == "query" {
				want = queryRefusal(len(over))
			}
			text, _ := answer.Result.Content[0]["text"].(string)
			assert.Equal(t, want, text, tool.Name+"."+name)
			assert.NotContains(t, raw, marker, "%s.%s: the answer carries the length, never the value", tool.Name, name)
		}
	}
	assert.Equal(t, 7, bounded, "the bounded arguments of the writer's catalog")
}

// The values of an object of strings (where, on memory_search and memory_list) carry a bound in the
// schema as a string argument does, and are refused over it the same way: before the SDK reads the call
// — its own refusal would quote the value whole — with the argument's name, the length and the bound,
// and never a key or a letter of the value.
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
			_, raw := e.request("tools/call", `{"name":"`+tool.Name+`","arguments":`+string(args)+`}`)
			var answer envelope
			require.NoError(t, json.Unmarshal([]byte(raw), &answer), raw)
			assert.Nil(t, answer.Error, "%s.%s: an answer, not a protocol error", tool.Name, name)
			assert.True(t, answer.Result.IsError, "%s.%s is refused", tool.Name, name)
			text, _ := answer.Result.Content[0]["text"].(string)
			assert.Equal(t, "Error: "+tool.Name+": "+name+": a value of "+strconv.Itoa(len(over))+" characters, at most "+strconv.Itoa(limit), text, tool.Name+"."+name)
			assert.NotContains(t, raw, marker, "%s.%s: the answer carries the length, never the key or the value", tool.Name, name)
		}
	}
	assert.Equal(t, 2, bounded, "where on memory_search and on memory_list, in the writer's catalog")
}
