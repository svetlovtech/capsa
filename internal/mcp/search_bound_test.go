package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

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
	at := strings.Repeat("a", service.MaxQueryRunes)
	env, text := e.call("memory_search", `{"query":"`+at+`"}`)
	require.False(t, env.Result.IsError, "a query at the bound is searched with: %s", text)

	env, text = e.call("memory_search", `{"query":"`+at+`a"}`)
	require.True(t, env.Error != nil || env.Result.IsError, "a query one character over the bound is refused: %s", text)
	assert.NotContains(t, text, at, "the answer does not echo the query")
}
