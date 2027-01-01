package mcp

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The single shape of memory_store is pinned, byte for byte: the properties of its arguments that are one
// concept's, and its structured answer as the wire carries it. The list (items) changes neither — a client that stores one
// concept sees no change.
const (
	pinnedSingleArgs = `{"bundle":"notes","path":"pinned/one","content":"---\ntype: Note\ntitle: One\ndescription: The first pinned concept\nstatus: stable\n---\nOne body.\n"}`

	// The answer's keys are in the order the wire carries them.
	pinnedSingleAnswer = `{"bundle":"notes","bundle_created":true,"changed":true,"created":true,"path":"pinned/one","status":"stable","trust_tier":"unverified","version":1}`
)

// pinnedSingleProperties are the single shape's properties in memory_store's input schema, compact.
// bundle carries the slug's own bound, as on every tool: a name over it is refused by its length, never
// quoted by a refusal of the service's.
var pinnedSingleProperties = map[string]string{
	"bundle":           `{"type":"string","maxLength":100}`,
	"path":             `{"type":"string"}`,
	"content":          `{"type":"string","minLength":1,"description":"The whole file: ---, frontmatter with a type, ---, markdown. YAML: a value with a colon-space or a space-hash is quoted"}`,
	"expected_version": `{"type":"integer","minimum":0,"description":"Absent: no check. 0: the concept must not exist. n: the stored version the write expects"}`,
}

func compactJSON(t *testing.T, raw []byte) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, json.Compact(&buf, raw))
	return buf.String()
}

func TestStoreSingleSchemaIsPinned(t *testing.T) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	require.NoError(t, json.Unmarshal(putTool.InputSchema.(json.RawMessage), &schema))
	for prop, pinned := range pinnedSingleProperties {
		raw, ok := schema.Properties[prop]
		require.True(t, ok, "%s is a property of memory_store", prop)
		assert.Equal(t, pinned, compactJSON(t, raw), "%s, byte for byte", prop)
	}
}

func TestStoreSingleAnswerIsPinned(t *testing.T) {
	f := newFixture(t)
	env, _ := f.endpoint(t, f.plain[tokenWriter]).call(putTool.Name, pinnedSingleArgs)
	require.False(t, env.Result.IsError, "memory_store failed: %s", env.Result.Content)
	assert.Equal(t, pinnedSingleAnswer, string(env.Result.StructuredContent), "the answer as the wire carries it")
}
