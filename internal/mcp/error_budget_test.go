package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// markerAt is where the cut's marker begins in a text the byte budget shortened.
const markerAt = " …(+"

// An error answer is within the byte budget, whatever a client sent. A refusal quotes an argument — the
// SDK's own refusal of the schema's, a bundle the service did not find, a heading the file has not — and
// a request may carry four mebibytes of it. An argument the schema bounds is refused first by its name,
// its length and the bound, an element of an array by its place; the text that names it carries none of
// the client's.
func TestAnErrorAnswerIsWithinTheByteBudget(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\n---\n# A\n\nThe body.\n")
	over := strings.Repeat("a", 65536)
	for _, tc := range []struct{ name, tool, args, want string }{
		{"an element of an array the schema bounds", toolMemorySearch,
			`{"query":"x","exclude_path_prefixes":["` + over + `"]}`,
			"Error: " + toolMemorySearch + ": exclude_path_prefixes[0]: 65536 characters, at most 256"},
		{"a bundle the service does not find", toolMemoryGet,
			`{"bundle":"` + over + `","path":"x"}`,
			"Error: " + toolMemoryGet + ": bundle: 65536 characters, at most 100"},
		{"a heading the file has not", toolMemoryGet,
			`{"bundle":"ops","path":"notes/a","section":"` + over + `"}`,
			"Error: " + toolMemoryGet + ": section: 65536 characters, at most 4096"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := f.endpoint(t, f.plain[tokenReader]).fails(tc.tool, tc.args)
			assert.LessOrEqual(t, len(text), f.srv.opts.MaxResultBytes, "the text is within the byte budget")
			assert.NotContains(t, text, strings.Repeat("a", 512), "no run of the client's text")
			assert.Equal(t, len(tc.want), len(text), "the refusal's length")
			assert.Equal(t, tc.want, text)
		})
	}
}

// What no bound refuses first — an argument the schema bounds nowhere, a value of a wrong type, a property
// the schema does not know, an item's property, whose bound stands deeper than the door reads — the SDK
// and the tool answer in their own words, quoting the client's text: that answer is cut to the byte
// budget on its way back, as a content is, keeping its head and ending with the marker that counts what
// was left out. A refusal that fits stands as it is.
func TestAnErrorAnswerOverTheByteBudgetIsCut(t *testing.T) {
	f := newFixture(t)
	f.put(t, opsBundle, "notes/a", "---\ntype: Note\n---\n# A\n\nThe body.\n")
	over := strings.Repeat("a", 65536)
	// The whole text of a not-found, as the service words it: its cut keeps a prefix of it and counts the rest.
	notFound := "Error: " + toolMemoryGet + ": not found: ops/" + over + "; memory_search or memory_list shows the paths of ops"
	for _, tc := range []struct {
		name, tool, args string
		// whole is the refusal's whole text; open is what the answer must begin with where whole is not
		// known — the SDK's words.
		whole, open string
	}{
		{"a path the bundle does not hold", toolMemoryGet, `{"bundle":"ops","path":"` + over + `"}`, notFound, ""},
		{"a value of a wrong type", toolMemorySearch, `{"query":"x","limit":"` + over + `"}`, "", `validating "arguments": `},
		{"a property the schema does not know", toolMemorySearch, `{"query":"x","` + over + `":1}`, "", `validating "arguments": `},
		{"a value outside an enum", toolMemorySearch, `{"query":"x","mode":"` + over + `"}`, "", `validating "arguments": `},
		{"an item's property, deeper than the door reads", toolMemoryEdit, `{"bundle":"ops","items":[{"path":"a","find":"` + over + `","replace_with":""}]}`, "", `validating "arguments": `},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := f.endpoint(t, f.plain[tokenWriter]).fails(tc.tool, tc.args)
			assert.LessOrEqual(t, len(text), f.srv.opts.MaxResultBytes, "the text is within the byte budget")
			require.True(t, utf8.ValidString(text), "the cut never splits a character")
			i := strings.LastIndex(text, markerAt)
			require.Positive(t, i, "the text ends with the marker: %s", text[len(text)-40:])
			part, marker := text[:i], text[i:]
			switch {
			case tc.whole != "":
				assert.True(t, strings.HasPrefix(tc.whole, part), "the part is the refusal's head")
				assert.Equal(t, fmt.Sprintf("%s%d bytes)", markerAt, len(tc.whole)-len(part)), marker, "the marker counts the bytes left out")
			default:
				assert.True(t, strings.HasPrefix(part, tc.open), "the part opens as the SDK's refusal: %s", part[:min(len(part), 60)])
				assert.Equal(t, " bytes)", marker[len(marker)-7:], "the marker counts bytes")
			}
		})
	}

	// A refusal that fits stands as it is: no marker.
	text := f.endpoint(t, f.plain[tokenReader]).fails(toolMemoryGet, `{"bundle":"ops","path":"nowhere"}`)
	assert.True(t, strings.HasPrefix(text, "Error: "+toolMemoryGet+": not found: ops/nowhere"), text)
	assert.NotContains(t, text, markerAt, "a refusal within the budget is not cut")
}

// The bundle's bound in the schemas is the slug's own grammar: the service keeps no slug of more than 100
// bytes, so a name over it is refused by its length and never quoted. Every tool that takes a bundle
// carries the bound, the plugins' as the built-ins'.
func TestBundlesBoundIsTheSlugsOwn(t *testing.T) {
	assert.True(t, service.ValidSlug(strings.Repeat("a", 100)), "a slug of 100 bytes")
	assert.False(t, service.ValidSlug(strings.Repeat("a", 101)), "no slug of 101 bytes")
	bounded := 0
	for _, tool := range append(everyTool(), grepTool) {
		raw, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		var schema struct {
			Properties map[string]struct {
				MaxLength int `json:"maxLength"`
			} `json:"properties"`
		}
		require.NoError(t, json.Unmarshal(raw, &schema), tool.Name)
		prop, is := schema.Properties[keyBundle]
		if !is {
			continue
		}
		bounded++
		assert.Equal(t, 100, prop.MaxLength, "%s: bundle is bounded as a slug is", tool.Name)
	}
	// The tools that take a bundle: twenty-one built-ins and the tasks plugin's five.
	assert.Equal(t, 26, bounded, "every tool that takes a bundle bounds it")
}
