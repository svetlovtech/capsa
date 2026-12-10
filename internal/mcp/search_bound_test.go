package mcp

import (
	"encoding/json"
	"strconv"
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
	assert.Contains(t, e.must("memory_search", `{"query":"`+at+`"}`), "mode", "a query at the bound is searched with")

	// The schema refuses it before the handler runs: the SDK's validator words
	// the refusal.
	env, text := e.call("memory_search", `{"query":"`+at+`a"}`)
	require.True(t, env.Error != nil || env.Result.IsError, "a query one character over the bound is refused")
	assert.Contains(t, text, strconv.Itoa(service.MaxQueryRunes), "the refusal names the bound")
}
