package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The catalog is what every agent pays for before its first call, so it is
// measured as the client receives it: the tools of a group set, as
// tools/list marshals them. TestCatalogTable prints the table with -v;
// TestCatalogCeiling holds the numbers down.

// allScopes is a token that may call everything.
var allScopes = &store.Token{Name: "all", Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeSkills, store.ScopeAdmin}}

// listedTools is tools/list as a client of the token receives it, over the
// SDK's own transport: the exact bytes on the wire.
func listedTools(t *testing.T, tok *store.Token, groups []string) (tools *gomcp.ListToolsResult, instructions string) {
	t.Helper()
	srv := New(nil, Options{Version: "test", Groups: groups})
	ctx, cancel := context.WithCancel(t.Context())
	ct, st := gomcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: "measure", Version: "0"}, nil)
	cs, err := client.Connect(ctx, ct, &gomcp.ClientSessionOptions{ProtocolVersion: revision})
	require.NoError(t, err)
	res, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, cs.Close())
	cancel()
	require.NoError(t, <-done)
	return res, srv.opts.Instructions
}

// catalogSizes is a tool's entry, part by part, in compact JSON bytes.
type catalogSizes struct {
	name, description, input, output, annotations, total int
}

func measure(tool *gomcp.Tool) catalogSizes {
	size := func(v any) int {
		raw, err := json.Marshal(v)
		if err != nil {
			return 1 << 30
		}
		return len(raw)
	}
	return catalogSizes{
		name: size(tool.Name), description: size(tool.Description), input: size(tool.InputSchema),
		output: size(tool.OutputSchema), annotations: size(tool.Annotations), total: size(tool),
	}
}

// groupSets are the configurations the catalog is measured under: every
// group, memory alone (the floor: it is always on), and memory with one more.
var groupSets = []struct {
	name   string
	groups []string
}{
	{"all", nil},
	{"memory", []string{GroupMemory}},
	{"memory+consolidate", []string{GroupMemory, GroupConsolidate}},
	{"memory+lint", []string{GroupMemory, GroupLint}},
	{"memory+tasks", []string{GroupMemory, GroupTasks}},
	{"memory+skills", []string{GroupMemory, GroupSkills}},
}

// catalogBytes is the size of a group set's tools/list result, compact.
func catalogBytes(t *testing.T, groups []string) (tools *gomcp.ListToolsResult, instructions string, bytes int) {
	t.Helper()
	tools, instructions = listedTools(t, allScopes, groups)
	raw, err := json.Marshal(tools)
	require.NoError(t, err)
	return tools, instructions, len(raw)
}

// TestCatalogTable prints, with -v, what the catalog costs: the server's
// instructions, then per group set its tools part by part. Run it with
//
//	go test -run TestCatalogTable -v ./internal/mcp/
func TestCatalogTable(t *testing.T) {
	_, instructions, _ := catalogBytes(t, nil)
	fmt.Printf("catalog: instructions %d bytes (%d words)\n", len(instructions), len(strings.Fields(instructions)))
	for _, set := range groupSets {
		tools, _, total := catalogBytes(t, set.groups)
		fmt.Printf("\ncatalog: %s — %d tools, tools/list %d bytes\n", set.name, len(tools.Tools), total)
		fmt.Printf("  %-18s %5s %5s %5s %6s %5s %6s\n", "tool", "name", "desc", "in", "out", "annot", "total")
		var sum catalogSizes
		for _, tool := range tools.Tools {
			s := measure(tool)
			sum.name += s.name
			sum.description += s.description
			sum.input += s.input
			sum.output += s.output
			sum.annotations += s.annotations
			sum.total += s.total
			fmt.Printf("  %-18s %5d %5d %5d %6d %5d %6d\n", tool.Name, s.name, s.description, s.input, s.output, s.annotations, s.total)
		}
		fmt.Printf("  %-18s %5d %5d %5d %6d %5d %6d  (envelope: %d)\n", "sum", sum.name, sum.description, sum.input, sum.output, sum.annotations, sum.total, total-sum.total)
	}

	// The same catalog per scope profile: what a read token, a read + write
	// token and a token with every scope pays under each group set.
	fmt.Printf("\ncatalog: tools/list bytes per scope profile — read | read+write | all (tools)\n")
	reader := &store.Token{Name: "reader", Scopes: []string{store.ScopeRead}}
	writer := &store.Token{Name: "writer", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	for _, set := range groupSets {
		cells := make([]string, 0, 3)
		for _, tok := range []*store.Token{reader, writer, allScopes} {
			tools, _ := listedTools(t, tok, set.groups)
			raw, err := json.Marshal(tools)
			require.NoError(t, err)
			cells = append(cells, fmt.Sprintf("%6d (%2d)", len(raw), len(tools.Tools)))
		}
		fmt.Printf("  %-14s %s\n", set.name, strings.Join(cells, " | "))
	}
}

// The ratchet: a description is within 50 words, and a group set's catalog
// does not grow past its ceiling — the measured bytes plus a margin. A tool
// that needs more says so here, with its reason, and the number moves.
const maxDescriptionWords = 50

var catalogCeilings = map[string]int{
	"all":                28800, // 28 543 with twenty-one tools: a lease names a session, a harness and a machine (P3c), +742 over 27 684 — task_list's lease, task_claim's answer and its three parameters; then task_update's cancel and reopen (P3g), +117, 2026-12-05
	"memory":             11500, // 11 001 (9 tools): derived_from on the two writes, +401
	"memory+consolidate": 16000, // 15 435 (11 tools)
	"memory+lint":        13200, // 12 653
	"memory+tasks":       17750, // 17 702 (14 tools), 2026-12-05: rank on task_list (P3g) — 27 B on its output schema and a clause of 75 B in its description, +102 over 17 600, and no byte was found to cut inside the tasks tools (named for MCP1e, which cuts the catalog); before it: 17 600 — a lease names a session, a harness and a machine (P3c), +769 over 16 714; then task_update's cancel and reopen (P3g), +117
	"memory+skills":      16450, // 15 858
}

// everyTool is every tool, registered or waiting for the service: the cap
// holds for the ones that will register too.
func everyTool() []*gomcp.Tool {
	return []*gomcp.Tool{searchTool, getTool, listTool, putTool, deprecateTool, rememberTool, whoamiTool, editTool, changesTool,
		inboxTool, consolidateTool,
		lintTool, taskListTool, taskClaimTool, taskCreateTool, taskUpdateTool, taskNoteTool, skillListTool, skillGetTool, skillPutTool, skillDeprecateTool}
}

func TestCatalogRatchet(t *testing.T) {
	for _, tool := range everyTool() {
		words := len(strings.Fields(tool.Description))
		assert.LessOrEqual(t, words, maxDescriptionWords, "%s's description is within %d words", tool.Name, maxDescriptionWords)
		assert.Contains(t, tool.Description, " ", "%s has a description", tool.Name)
	}
	// The sentences a model needs to pick a tool right, each one a wrong
	// call it prevents: the docs pass fixed these as untruths, and a diet
	// must not bring one back.
	for tool, needs := range map[*gomcp.Tool][]string{
		searchTool:      {"episode log", "any language", "low_confidence"},
		getTool:         {"trimmed", "offset=next_offset"},
		rememberTool:    {"does not search", "memory_put"},
		putTool:         {"frontmatter", "new version", "skills scope"},
		changesTool:     {"since a cursor", "never content"},
		lintTool:        {"Changes nothing unless fix is apply"},
		taskClaimTool:   {"renewed", "task:null", "lease_expires_at"},
		skillPutTool:    {"skills scope", "expected_version"},
		editTool:        {"derived_from"},
		inboxTool:       {"suggestions, not decisions", "does not consolidate, search or mark", "memory_consolidate marks"},
		consolidateTool: {"Changes no concept", "deletes nothing", "derived_from"},
	} {
		for _, need := range needs {
			assert.Contains(t, tool.Description, need, "%s's description keeps %q", tool.Name, need)
		}
	}
	assert.False(t, lintTool.Annotations.ReadOnlyHint, "okf_lint writes on fix: apply: not read-only")
	for _, set := range groupSets {
		t.Run(set.name, func(t *testing.T) {
			tools, instructions, bytes := catalogBytes(t, set.groups)
			assert.LessOrEqual(t, bytes, catalogCeilings[set.name], "tools/list of %s grew past its ceiling; measure, cut, or move the number with a reason", set.name)
			// 803 measured: 606, and the sentence on tasks (2026-12-04) — the
			// one thing an agent could not read off a tool's description.
			assert.LessOrEqual(t, len(instructions), 850, "the instructions stay short: 803 measured")
			for _, tool := range tools.Tools {
				// A read carries no write hint; an output schema carries no
				// validation-only key.
				if tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
					assert.Nil(t, tool.Annotations.DestructiveHint, "%s: a read carries no write hint", tool.Name)
				}
				slimmed(t, tool.OutputSchema)
			}
		})
	}
}

// slimmed is an output schema as the catalog carries it: no `required`, no
// `additionalProperties`, nowhere.
func slimmed(t *testing.T, schema any) {
	t.Helper()
	raw, err := json.Marshal(schema)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"required"`)
	assert.NotContains(t, string(raw), `"additionalProperties"`)
}
