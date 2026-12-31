package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
)

// The catalog is what every agent pays for before its first call, so it is measured as the client
// receives it: the tools of a group set, as tools/list marshals them. TestCatalogTable prints the
// table with -v; TestCatalogRatchet holds the numbers down, part by part; TestCatalogKeptBytes holds
// the very bytes to a kept file.

// allScopes is a token that may call everything.
var allScopes = &store.Token{Name: tokenAll, Scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}}

// scopeProfile is a scope profile the catalog is measured under.
type scopeProfile struct {
	// name is the tables' name of it: read, write (read and write), all.
	name string
	// fixture is the token newFixture mints with these scopes.
	fixture string
	scopes  []string
}

// scopeProfiles are the scope profiles of every table, in their order.
var scopeProfiles = []scopeProfile{
	{name: "read", fixture: tokenReader, scopes: []string{store.ScopeRead}},
	{name: "write", fixture: tokenWriter, scopes: []string{store.ScopeRead, store.ScopeWrite}},
	{name: tokenAll, fixture: tokenAdmin, scopes: []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}},
}

// token is a token of the profile, for a measurement that needs no service.
func (p scopeProfile) token() *store.Token {
	return &store.Token{Name: p.fixture, Scopes: p.scopes}
}

// coreTools is the core profile: search, get, put, edit and whoami — what one
// agent needs to read and write memory.
var coreTools = []string{searchTool.Name, getTool.Name, putTool.Name, editTool.Name, whoamiTool.Name}

// listedTools is tools/list as a client of the token receives it, over the
// SDK's own transport: the exact bytes on the wire.
func listedTools(t *testing.T, tok *store.Token, groups []string) (tools *gomcp.ListToolsResult, instructions string) {
	t.Helper()
	return servedTools(t, New(nil, &Options{Version: testVersion, Groups: groups}), tok)
}

// servedTools is tools/list and the instructions as a client of the token receives srv.
func servedTools(t *testing.T, srv *Server, tok *store.Token) (tools *gomcp.ListToolsResult, instructions string) {
	t.Helper()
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
	return res, cs.InitializeResult().Instructions
}

// catalogSizes is a tool's entry, part by part, in compact JSON bytes.
type catalogSizes struct {
	name, description, input, output, annotations, total int
}

// hundredthsPerToken: the catalog measures 4.21 bytes a token under
// o200k_base (measured 2026-12-05, a proxy — no tokenizer of the agents'
// models is at hand). A test carries no tokenizer, so its tokens are bytes
// divided by this, and are said as an estimate.
const hundredthsPerToken = 421

// estTokens is the estimate of a byte count's tokens.
func estTokens(size int) int { return (size*100 + hundredthsPerToken/2) / hundredthsPerToken }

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

// catalogSum is a listing's tools, part by part, added up.
func catalogSum(tools *gomcp.ListToolsResult) (sum catalogSizes) {
	for _, tool := range tools.Tools {
		s := measure(tool)
		sum.name += s.name
		sum.description += s.description
		sum.input += s.input
		sum.output += s.output
		sum.annotations += s.annotations
		sum.total += s.total
	}
	return sum
}

// groupSets are the configurations the catalog is measured under: every group, memory alone (the floor:
// it is always on), memory with one more, and core — the tools every agent needs, a name a group list
// holds. own is a token's tool groups that name the same set on a server of every group: the tables'
// last column, which must be the installation's own bytes. Nil: no list of the token's own.
var groupSets = []struct {
	name   string
	groups []string
	own    []string
}{
	{groupsAll, nil, nil},
	{groupMemory, []string{groupMemory}, []string{groupMemory}},
	{groupsMemoryLint, []string{groupMemory, groupLint}, []string{groupMemory, groupLint}},
	{"memory+tasks", []string{groupMemory, GroupTasks}, []string{groupMemory, GroupTasks}},
	{groupCore, []string{groupCore}, []string{groupCore}},
}

// catalogBytes is the size of a group set's tools/list result, compact.
func catalogBytes(t *testing.T, groups []string) (tools *gomcp.ListToolsResult, instructions string, size int) {
	t.Helper()
	tools, instructions = listedTools(t, allScopes, groups)
	raw, err := json.Marshal(tools)
	require.NoError(t, err)
	return tools, instructions, len(raw)
}

// listedBytes is a profile's tools/list as the tables measure it: the
// listing over the SDK's in-memory transport, re-encoded by the test.
func listedBytes(t *testing.T, tok *store.Token, groups []string) int {
	t.Helper()
	tools, _ := listedTools(t, tok, groups)
	raw, err := json.Marshal(tools)
	require.NoError(t, err)
	return len(raw)
}

// withGroups is the profile's token with tool groups of its own.
func (p scopeProfile) withGroups(own []string) *store.Token {
	tok := p.token()
	tok.ToolGroups = slices.Clone(own)
	return tok
}

// TestCatalogTable prints, with -v, what the catalog costs: the server's
// instructions, then per group set its tools part by part, then the same per
// scope profile. Bytes are exact; a token figure is an estimate (bytes
// divided by 4.21: o200k_base's measure of the catalog — no tokenizer in a
// test). Run it with
//
//	go test -run TestCatalogTable -v ./internal/mcp/
func TestCatalogTable(t *testing.T) {
	_, instructions, _ := catalogBytes(t, nil)
	fmt.Printf("catalog: instructions %d bytes (about %d tokens; %d words)\n", len(instructions), estTokens(len(instructions)), len(strings.Fields(instructions)))
	for _, set := range groupSets {
		tools, _, total := catalogBytes(t, set.groups)
		fmt.Printf("\ncatalog: %s — %d tools, tools/list %d bytes (about %d tokens)\n", set.name, len(tools.Tools), total, estTokens(total))
		fmt.Printf("  %-18s %5s %5s %5s %5s %6s %5s %6s %6s\n", "tool", keyName, "desc", "in", "out", "annot", "total", "~tok", "")
		for _, tool := range tools.Tools {
			s := measure(tool)
			fmt.Printf("  %-18s %5d %5d %5d %5d %6d %5d %6d\n", tool.Name, s.name, s.description, s.input, s.output, s.annotations, s.total, estTokens(s.total))
		}
		sum := catalogSum(tools)
		fmt.Printf("  %-18s %5d %5d %5d %5d %6d %5d %6d  (envelope: %d)\n", "sum", sum.name, sum.description, sum.input, sum.output, sum.annotations, sum.total, estTokens(sum.total), total-sum.total)
		for _, part := range []struct {
			name string
			n    int
		}{{"descriptions", sum.description}, {"input schemas", sum.input}, {"output schemas", sum.output}, {"annotations", sum.annotations}} {
			fmt.Printf("  %-18s %5d bytes, about %d tokens (%d%%)\n", part.name, part.n, estTokens(part.n), (part.n*100+total/2)/total)
		}
	}

	// The same catalog per scope profile: what a read token, a read + write
	// token and a token with every scope pays under each group set.
	fmt.Printf("\ncatalog: tools/list bytes, about tokens (tools) per scope profile — read | read+write | all\n")
	// CAPSA_CATALOG_DUMP names a directory: every cell's tools/list is
	// written there as compact JSON (<group set>.<profile>.json), for a
	// tokenizer outside the test.
	dump := os.Getenv("CAPSA_CATALOG_DUMP")
	for _, set := range groupSets {
		cells := make([]string, 3)
		for i, p := range scopeProfiles {
			tools, _ := listedTools(t, p.token(), set.groups)
			raw, err := json.Marshal(tools)
			require.NoError(t, err)
			if dump != "" {
				require.NoError(t, os.WriteFile(filepath.Join(dump, set.name+"."+p.name+".json"), raw, 0o644))
			}
			cells[i] = fmt.Sprintf("%6d, ~%5d (%2d)", len(raw), estTokens(len(raw)), len(tools.Tools))
		}
		fmt.Printf("  %-20s %s\n", set.name, strings.Join(cells, " | "))
		// The same set as a token's own groups, on a server of every group:
		// the installation's narrowing and the token's are one catalog.
		if set.own != nil {
			own := make([]string, 3)
			for i, p := range scopeProfiles {
				size := listedBytes(t, p.withGroups(set.own), nil)
				own[i] = fmt.Sprintf("%6d", size)
				assert.Equal(t, size, listedBytes(t, p.token(), set.groups), "%s/%s: a token given %v on a server of every group is shown what CAPSA_TOOLS=%s shows", set.name, p.name, set.own, set.name)
			}
			fmt.Printf("  %-20s %s  (a token's groups)\n", "  as "+set.name, strings.Join(own, " | "))
		}
	}

	// The core profile — search, get, put, edit and whoami — in the measure docs/mcp.md §3 quotes: the
	// entries of every group's listing with the other tools left out, in an empty envelope (139 B under
	// the wire's: §3a). As a group list it is `core`, above, on the server's side and on the token's.
	core := coreTools
	fmt.Printf("\ncatalog: the core profile (%s), an empty envelope — read | read+write | all\n", strings.Join(core, ", "))
	coreCells := make([]string, 0, 3)
	for _, p := range scopeProfiles {
		all, _ := listedTools(t, p.token(), nil)
		only := &gomcp.ListToolsResult{}
		for _, tool := range all.Tools {
			if slices.Contains(core, tool.Name) {
				only.Tools = append(only.Tools, tool)
			}
		}
		raw, err := json.Marshal(only)
		require.NoError(t, err)
		if dump != "" {
			require.NoError(t, os.WriteFile(filepath.Join(dump, "core."+p.name+".json"), raw, 0o644))
		}
		coreCells = append(coreCells, fmt.Sprintf("%6d, ~%5d (%2d)", len(raw), estTokens(len(raw)), len(only.Tools)))
	}
	fmt.Printf("  %-20s %s\n", groupCore, strings.Join(coreCells, " | "))
}

// The ratchet: a description is within 50 words and says when to reach for its
// tool, and a group set's catalog does not grow past its ceiling — the measured
// bytes plus a margin — as a whole and part by part: descriptions, input
// schemas, output schemas and annotations each have their own, so a diet in one
// cannot pay for growth in another. A tool that needs more says so here, with
// its reason, and the number moves.
const maxDescriptionWords = 50

// catalogCeiling is one group set's ceilings, in compact JSON bytes. A
// part's is its measured bytes plus 3 %, to the next ten; the total keeps
// the ceiling it had. Each comment carries the measurement a ceiling was
// set from: bytes, and tokens at 4.21 B/t (an estimate, as TestCatalogTable's).
type catalogCeiling struct{ total, descriptions, input, output, annotations int }

var catalogCeilings = map[string]catalogCeiling{
	groupsAll:        {57920, 6410, 25120, 22920, 1790}, // 2026-12-31: the merge of main — memory_search's and memory_list's near_prefixes meet memory_search's facets, groups and several queries in one call: the total 57847 B and the output schemas 22525 B (274 B more, the property its types alone and no description to cut), each within its ceiling, and every other part within its ceiling; before it, 2026-12-31: memory_search's and memory_list's answers took near_prefixes — the folders nearest to a prefix no path starts under, with their counts — 137 bytes more on each output schema, the property its types alone and no description to cut, in one tree with memory_search's open and open_bytes: the output schemas 20569 B, to 21190 (the measured plus 3 %, to the next ten; the tools/list 55261 B and every other part within their ceilings); before it, 2026-12-31: the merge — memory_search's facets, groups and queries (its schema saying one query or several: anyOf) meet open and open_bytes, its documents and a hit's opened, in one tree: the total 57573 B, the descriptions 6218 B, the input schemas 24780 B, the output schemas 22251 B and the annotations 1737 B, the output schemas to 22920 (the measured plus 3 %, to the next ten), every other part within its ceiling; before it,  2026-12-31: the merge of main — memory_search's facets, groups and queries (its schema saying one query or several: anyOf; 2 558 B more on its entry in every set) meet main's titles on every tool, the batch's rule in the instructions and memory_get's description naming path: the total 56780 B, the descriptions 6218 B, the input schemas 24388 B, the output schemas 21850 B and the annotations 1737 B, each within its ceiling; before it,  2026-12-31: memory_search opens its top n — open and open_bytes in its input schema — in one tree with memory_context's fields and the tasks' note and queue_left: the input schemas 24150 B, to 24880 (the measured plus 3 %, to the next ten; every other part within its ceiling); before it, 2026-12-31: memory_get's description names path beside offset=next_offset — a cut entry of a batch is asked again with path, for a list takes no offset of its own: the descriptions 6218 B, stayed within 6410 (the total and every other part within their ceilings); before it, 2026-12-31: items, frontmatter and keys meet in memory_get — the input schemas 23148 B, to 23850, the output schemas 19881 B, to 20480, and the total 53028 B, to 54620 (the measured plus 3 %, to the next ten); before it, 2026-12-30: memory_get takes items — a mixed batch of paths, sections and limits, an argument of the tool in every set, and next_items in its answer: the input schemas 22519 B, to 23200, the output schemas 19827 B, to 20430, and the total to 53920; before it, 2026-12-27: task_update takes seen and declined — the addressee's receipt, a clause of its description; the descriptions 6218 B, stayed within 6400, and the output schemas 19639 B within 19770. 2026-12-27: memory_get's bundle is described and task_note's description says where a long text goes — the descriptions 6207 B, to 6400 (the measured plus 3 %, to the next ten; the input schemas 21371 B, stayed within 21860; the total and every other part within their ceilings); before it, 2026-12-27: task_list's assignee takes unassigned — the tasks addressed to nobody, a third value of an input that exists: the input schemas 21282 B, stayed within 21860, and the total 50738 B within 51840 (every other part within its ceiling); before it, 2026-12-26: task_create's and task_update's answers echo assign — a property of each output schema, in the two sets that list the tasks: the output schemas 19192 B, to 19770, and the total 50321 B, to 51840 (each the measured plus 3 %, to the next ten; memory+tasks stayed within its ceilings, 15331 B and 44480 B); before it, 2026-12-25: a task's addressee — assign on task_create and on task_update (the action beside the others), assignee on task_list, and assign and bundle on its rows: the input schemas 21223 B, to 21860 (the measured plus 3 %); before it, 2026-12-25: the descriptions of the properties cut — a property tools share is described by one string, memory_search's choosing ones are spelled in full there alone and pointed at everywhere else, and a bound is left to the schema that carries it: the descriptions 6051 B, to 6180, the input schemas 25157 B, to 21030, and the total to 50320 (each the measured plus 3 %); before it, 53 657 B, ~12745 tokens at 4.21 B/t, 2026-12-20: memory_file — a read of an asset, a tool of the memory group, not of the core set: the descriptions 6051 B, to 6240, the input schemas 25157 B, to 25920, the output schemas 18582 B, to 19140, the annotations 1737 B, to 1790, and the total to 55180 (each the measured plus 3 %); before it, 51 767 B, ~12288 tokens at 4.21 B/t, 2026-12-20: memory_attach takes bytes — content_base64 and mime_type in its input schema, the asset's row in its output: the output schemas 17483 B, to 18010 (the measured plus 3 %); the total keeps its ceiling; before it, 50 443 B, ~11981 tokens at 4.21 B/t, 2026-12-20: memory_deprecate takes a filter — memory_search's choosing arguments in its input schema, with confirm, and a description that says the two forms: the input schemas 24258 B, to 24990, and the total to 51960 (the measured plus 3 %); before it, 46 940 B, ~11150 tokens at 4.21 B/t, 2026-12-20: memory_merge — a tool of the memory group, not of the core set: the descriptions 5680 B, to 5860, the input schemas 21439 B, to 22090, the output schemas 16392 B, to 16890, and the total to 48350 (the measured plus 3 %); before it, 46 005 B, ~10927 tokens at 4.21 B/t, 2026-12-20: memory_move — a tool of the memory group, not of the core set: the descriptions 5387 B, to 5650, the input schemas 21142 B, to 21880, the annotations 1581 B, to 1730, and the total to 47490 (the measured plus 3 %); before it, 44 342 B, ~10533 tokens at 4.21 B/t, 2026-12-19: memory_edit sets or clears one key of the frontmatter: `set` and `clear` in its input schema and `key` in its output, on a write's profile: the input schemas 20313 B, to 20930, the output schemas 15626 B, to 16100, and the total to 45680 (the measured plus 3 %); before it, 42708 B, ~10144 tokens at 4.21 B/t, 2026-12-19: memory_store — a linter error refuses the write, and its description says so: the descriptions 5067 B, their ceiling to 5220 (the measured plus 3 %); before it, 42658 B, ~10133 tokens at 4.21 B/t, 2026-12-19: memory_context — a context pack, a tool of the memory group, not of the core set: the descriptions 4930 B, to 5170, the input schemas 16010 B, to 19800, the output schemas 14390 B, to 15610, the annotations 1470 B, to 1540, and the total to 43940; before it, 37 408 B B, ~8 886 tokens at 4.21 B/t, 2026-12-19: memory_get's paths and sections — two arguments of the tool, in every set: the input schemas 15 033 B, to 16 010, the output schemas 13 521 B, to 14 390, and the total to 38 540; before it, 2026-12-19: memory_get's outline — an argument of the tool, in every set: the descriptions 4 777 B, to 4 930, the input schemas 15 033 B, to 15 490, the output schemas 13 521 B, to 13 930, and the total to 37 550; before it, 36 043 B, ~8 561 tokens at 4.21 B/t, 2026-12-18: memory_restore — a tool of the memory group, not of the core set: the descriptions 4 630 B, to 4 900, the input schemas 15 140 B, to 15 290, the output schemas 13 440 B, to 13 730, the annotations 1 380 B, to 1 470, and the total to 37 130; before it, 35 321 B, ~8 390 tokens at 4.21 B/t, 2026-12-18: memory_search's excluded paths, source and generated range in its input schema — the input schemas 14 100 B, to 15 140, and the total to 36 390; before it, 34 170 B, ~8 116 tokens at 4.21 B/t on 2026-12-16: memory_links — the graph's door, in the memory and the core sets — and the title and the type on a neighbour of memory_get's answer; before it, 30 909 B, ~7 342 tokens at 4.21 B/t on 2026-12-12: the query's cut named in the schema and query_runes in the output (search), memory_list's four inputs of the reads and reads on memory_get's answer, expires_at on memory_whoami's answer with its tool_groups and user_login, fallback on memory_search's answer (the nearest words); memory_store's list beside them: items in its input schema, stored in its output — its bytes move the ceilings of the descriptions, input, output; the total keeps the ceiling the list gave it — memory_changes' description says a base's own database is not read from the feed: no ceiling moved; memory_health's review — review, cursor and limit in its input schema, a page of candidates in its output and a clause in its description: its bytes move the ceilings of the output and the total — review described in the schema, saying what all asks and that it needs bundle: its bytes move the ceiling of the input; descriptions 3 911, input 12 204, output 12 172, annotations 1 180; memory_attach (2026-12-13): the total and every part moved to the measured bytes plus 3 %; 2026-12-13: the output schemas 12 584 B, to 12 970 (measured plus 3 %, to the next ten): memory_attach's output schema and memory_changes' cursor over several logs landed together
	groupMemory:      {42069, 4380, 19720, 15400, 1190}, // 2026-12-31: the merge of main — memory_search's and memory_list's near_prefixes meet memory_search's facets, groups and several queries in one call: the total 42005 B, to 42069 (the margin main carried); the output schemas 15224 B within 15400 (274 B more, the property its types alone and no description to cut), and every other part within its ceiling; before it, 2026-12-31: memory_search's and memory_list's answers took near_prefixes — the folders nearest to a prefix no path starts under, with their counts — 137 bytes more on each output schema, the property its types alone and no description to cut, in one tree with memory_search's open and open_bytes: the output schemas 13268 B, to 13670 (the measured plus 3 %, to the next ten; the tools/list 39419 B and every other part within their ceilings); before it, 2026-12-31: the merge — memory_search's facets, groups and queries (its schema saying one query or several: anyOf) meet open and open_bytes, its documents and a hit's opened, in one tree: the total 41731 B, the descriptions 4256 B, the input schemas 19536 B, the output schemas 14950 B and the annotations 1152 B, the output schemas to 15400 (the measured plus 3 %, to the next ten), every other part within its ceiling; before it,  2026-12-31: the merge of main — memory_search's facets, groups and queries (its schema saying one query or several: anyOf; 2 558 B more on its entry in every set) meet main's titles on every tool, the batch's rule in the instructions and memory_get's description naming path: the total 40938 B, the descriptions 4256 B, the input schemas 19144 B, the output schemas 14549 B and the annotations 1152 B, each within its ceiling; before it,  2026-12-31: memory_get's description names path beside offset=next_offset — a cut entry of a batch is asked again with path, for a list takes no offset of its own: the descriptions 4256 B, stayed within 4380 (the total and every other part within their ceilings); before it, 2026-12-31: items, frontmatter and keys meet in memory_get — the input schemas 18105 B, to 18650, the output schemas 12621 B, to 13000, and the total 37579 B, to 38710 (the measured plus 3 %, to the next ten); before it, 2026-12-30: memory_get takes items — a mixed batch of paths, sections and limits, an argument of the tool in every set, and next_items in its answer: the input schemas 17476 B, to 18000, the output schemas 12567 B, to 12950, and the total to 38010; before it, 2026-12-25: the descriptions of the properties cut — a property tools share is described by one string, memory_search's choosing ones are spelled in full there alone and pointed at everywhere else, and a bound is left to the schema that carries it: the descriptions 4248 B, to 4320, the input schemas 20990 B, to 16820, and the total to 36360 (each the measured plus 3 %); before it, 40 017 B, ~9505 tokens at 4.21 B/t, 2026-12-20: memory_file — a read of an asset, a tool of the memory group, not of the core set: the descriptions 4248 B, to 4380, the input schemas 20990 B, to 21620, the output schemas 12107 B, to 12480, the annotations 1152 B, to 1190, and the total to 41160 (each the measured plus 3 %); before it, 38 129 B, ~9057 tokens at 4.21 B/t, 2026-12-20: memory_attach takes bytes — content_base64 and mime_type in its input schema, the asset's row in its output: the output schemas 11008 B, to 11340, and the total to 39280 (the measured plus 3 %); before it, 36 831 B, ~8749 tokens at 4.21 B/t, 2026-12-20: memory_deprecate takes a filter — memory_search's choosing arguments in its input schema, with confirm, and a description that says the two forms: the descriptions 4009 B, to 4130, the input schemas 20091 B, to 20700, the output schemas 10270 B, to 10580, and the total to 37940 (the measured plus 3 %); before it, 33 335 B, ~7918 tokens at 4.21 B/t, 2026-12-20: memory_merge — a tool of the memory group, not of the core set: the descriptions 3877 B, to 4000, the input schemas 17272 B, to 17800, the output schemas 9917 B, to 10220, and the total to 34340 (the measured plus 3 %); before it, 32 393 B, ~7694 tokens at 4.21 B/t, 2026-12-20: memory_move — a tool of the memory group, not of the core set: the descriptions 3584 B, to 3800, the output schemas 9549 B, to 9940, the annotations 996 B, to 1130, and the total to 33470 (the measured plus 3 %); before it, 31 392 B, ~7456 tokens at 4.21 B/t, 2026-12-20: memory_edit moves a section's block — `move` and `under` in its input schema and `renamed` in its output, and `set`'s description names the plain name: the input schemas 16683 B, to 17190, and the total to 32340 (the measured plus 3 %); before it, 30 730 B, ~7299 tokens at 4.21 B/t, 2026-12-19: memory_edit sets or clears one key of the frontmatter: `set` and `clear` in its input schema and `key` in its output, on a write's profile: the input schemas 16146 B, to 16640 (the measured plus 3 %); before it, 30 176 B, ~7168 tokens at 4.21 B/t, 2026-12-19: memory_edit — a substitute of a literal text inside a section: `find`, `replace_with` and `all` in its input schema and `replaced` in its output, on a write's profile: the input schemas 15609 B, to 16080, and the total to 31090 (the measured plus 3 %); before it, 29 513 B, ~7013 tokens at 4.21 B/t, 2026-12-19: memory_store warns of a near-duplicate — `warning` in its output schema, on a write's profile alone: the output schemas 9097 B, to 9370 (the measured plus 3 %); before it, 29096 B, ~6911 tokens at 4.21 B/t, 2026-12-19: memory_store — a linter error refuses the write, and its description says so: the descriptions 3264 B, their ceiling to 3370 (the measured plus 3 %); before it, 29046 B, ~6899 tokens at 4.21 B/t, 2026-12-19: memory_context — a context pack, a tool of the memory group, not of the core set: the descriptions 3070 B, to 3320, the input schemas 11720 B, to 15510, the output schemas 7720 B, to 8940, the annotations 870 B, to 940, and the total to 29920; before it, 23 796 B B, ~5 652 tokens at 4.21 B/t, 2026-12-19: memory_get's paths and sections — two arguments of the tool, in every set: the input schemas 10 866 B, to 11 720, the output schemas 7 046 B, to 7 720, and the total to 24 510; before it, 2026-12-19: memory_get's outline — an argument of the tool, in every set: the descriptions 2 974 B, to 3 070, the input schemas 10 866 B, to 11 200, the output schemas 7 046 B, to 7 260, and the total to 23 530; before it, 22 431 B, ~5 328 tokens at 4.21 B/t, 2026-12-18: memory_restore — a tool of the memory group, not of the core set: the descriptions 2 770 B, to 3 040, the input schemas 10 850 B, to 11 000, the output schemas 6 770 B, to 7 060, the annotations 780 B, to 870, and the total to 23 110; before it, 21 709 B, ~5 159 tokens at 4.21 B/t, 2026-12-18: memory_search's excluded paths, source and generated range in its input schema — the input schemas 9 810 B, to 10 850, and the total to 22 370; before it, 20 558 B, ~4 884 tokens at 4.21 B/t on 2026-12-16: memory_links — the graph's door, in the memory and the core sets — and the title and the type on a neighbour of memory_get's answer; before it, 17 312 B, ~4 112 tokens at 4.21 B/t on 2026-12-12: the query's cut and query_runes (search), memory_list's four inputs and reads on memory_get's answer, expires_at on memory_whoami's answer with its tool_groups and user_login, fallback (search); memory_store's list beside them: items in its input schema, stored in its output — its bytes move the ceilings of the descriptions, input, output; the total keeps the ceiling the list gave it — memory_changes' description says a base's own database is not read from the feed: its bytes move the total's ceiling; descriptions 2 128, input 8 037, output 5 697, annotations 595; memory_attach (2026-12-13): the total and every part moved to the measured bytes plus 3 % — 2026-12-16: inspect on memory_get's input schema, a look and not a use: the input schemas 8 981 B, to 9 260 (the measured plus 3 %, to the next ten)
	groupsMemoryLint: {48369, 4950, 20850, 19660, 1350}, // 2026-12-31: the merge of main — memory_search's and memory_list's near_prefixes meet memory_search's facets, groups and several queries in one call: the total 48175 B, to 48369 (the margin main carried); the output schemas 19360 B within 19660 (274 B more, the property its types alone and no description to cut), and every other part within its ceiling; before it, 2026-12-31: memory_search's and memory_list's answers took near_prefixes — the folders nearest to a prefix no path starts under, with their counts — 137 bytes more on each output schema, the property its types alone and no description to cut, in one tree with memory_search's open and open_bytes: the output schemas 17404 B, to 17930 (the measured plus 3 %, to the next ten; the tools/list 45589 B and every other part within their ceilings); before it, 2026-12-31: the merge — memory_search's facets, groups and queries (its schema saying one query or several: anyOf) meet open and open_bytes, its documents and a hit's opened, in one tree: the total 47901 B, the descriptions 4818 B, the input schemas 20631 B, the output schemas 19086 B and the annotations 1308 B, the output schemas to 19660 (the measured plus 3 %, to the next ten), every other part within its ceiling; before it,  2026-12-31: the merge of main — memory_search's facets, groups and queries (its schema saying one query or several: anyOf; 2 558 B more on its entry in every set) meet main's titles on every tool, the batch's rule in the instructions and memory_get's description naming path: the total 47108 B, the descriptions 4818 B, the input schemas 20239 B, the output schemas 18685 B and the annotations 1308 B, each within its ceiling; before it,  2026-12-31: memory_search opens its top n — open and open_bytes in its input schema — in one tree with memory_context's fields: the input schemas 20001 B, to 20610 (the measured plus 3 %, to the next ten; every other part within its ceiling); before it, 2026-12-31: memory_get's description names path beside offset=next_offset — a cut entry of a batch is asked again with path, for a list takes no offset of its own: the descriptions 4818 B, stayed within 4950 (the total and every other part within their ceilings); before it, 2026-12-31: items, frontmatter and keys meet in memory_get — the input schemas 19200 B, to 19780, the output schemas 16757 B, to 17260, and the total 43695 B, to 45010 (the measured plus 3 %, to the next ten); before it, 2026-12-30: memory_get takes items — a mixed batch of paths, sections and limits, an argument of the tool in every set, and next_items in its answer: the input schemas 18571 B, to 19130, and the total to 44310 (every other part within its ceiling); before it, 2026-12-26: a reason of a review carries the rule's name beside its id — `name`, a property of memory_health's output schema, a tool of the lint group (in `all` too, within its ceilings): the output schemas 16265 B, to 16760 (the measured plus 3 %, to the next ten); before it, 2026-12-25: the descriptions of the properties cut — a property tools share is described by one string, memory_search's choosing ones are spelled in full there alone and pointed at everywhere else, and a bound is left to the schema that carries it: the descriptions 4810 B, to 4900, the input schemas 22169 B, to 17950, and the total to 42170 (each the measured plus 3 %); before it, 45 740 B, ~10865 tokens at 4.21 B/t, 2026-12-20: memory_file — a read of an asset, a tool of the memory group, not of the core set: the descriptions 4810 B, to 4960, the input schemas 22169 B, to 22840, the output schemas 15766 B, to 16240, the annotations 1308 B, to 1350, and the total to 47050 (each the measured plus 3 %); before it, 43 852 B, ~10411 tokens at 4.21 B/t, 2026-12-20: memory_attach takes bytes — content_base64 and mime_type in its input schema, the asset's row in its output: the output schemas 14667 B, to 15110, and the total to 45170 (the measured plus 3 %); before it, 42 587 B, ~10116 tokens at 4.21 B/t, 2026-12-20: memory_deprecate's description says the three rules of its two forms — a filter narrows, the forms go alone, confirm with a filter alone: the descriptions 4614 B, to 4760 (the measured plus 3 %); before it, 42 554 B, ~10107 tokens at 4.21 B/t, 2026-12-20: memory_deprecate takes a filter — memory_search's choosing arguments in its input schema, with confirm, and a description that says the two forms: the input schemas 21270 B, to 21910, and the total to 43840 (the measured plus 3 %); before it, 39 056 B, ~9277 tokens at 4.21 B/t, 2026-12-20: memory_merge — a tool of the memory group, not of the core set: the descriptions 4439 B, to 4580, the input schemas 18451 B, to 19010, the output schemas 13576 B, to 13990, and the total to 40230 (the measured plus 3 %); before it, 38 116 B, ~9054 tokens at 4.21 B/t, 2026-12-20: memory_move — a tool of the memory group, not of the core set: the descriptions 4146 B, to 4370, the output schemas 13208 B, to 13710, the annotations 1152 B, to 1290; the total keeps its ceiling; before it, 37 115 B, ~8821 tokens at 4.21 B/t, 2026-12-20: memory_edit moves a section's block — `move` and `under` in its input schema and `renamed` in its output, and `set`'s description names the plain name: the input schemas 17862 B, to 18400, and the total to 38230 (the measured plus 3 %); before it, 36 453 B, ~8659 tokens at 4.21 B/t, 2026-12-19: memory_edit sets or clears one key of the frontmatter: `set` and `clear` in its input schema and `key` in its output, on a write's profile: the input schemas 17325 B, to 17850 (the measured plus 3 %); before it, 35 899 B, ~8527 tokens at 4.21 B/t, 2026-12-19: memory_edit — a substitute of a literal text inside a section: `find`, `replace_with` and `all` in its input schema and `replaced` in its output, on a write's profile: the input schemas 16788 B, to 17300, and the total to 36980 (the measured plus 3 %); before it, 35 236 B, ~8372 tokens at 4.21 B/t, 2026-12-19: memory_store warns of a near-duplicate — `warning` in its output schema, on a write's profile alone: the output schemas 12 756 B, to 13 140 (the measured plus 3 %); before it, 34819 B, ~8271 tokens at 4.21 B/t, 2026-12-19: memory_store — a linter error refuses the write, and its description says so: the descriptions 3826 B, their ceiling to 3950 (the measured plus 3 %); before it, 34769 B, ~8259 tokens at 4.21 B/t, 2026-12-19: memory_context — a context pack, a tool of the memory group, not of the core set: the descriptions 3650 B, to 3890, the input schemas 12940 B, to 16720, the output schemas 11490 B, to 12710, the annotations 1030 B, to 1100, and the total to 35820; before it, 29 519 B B, ~7 012 tokens at 4.21 B/t, 2026-12-19: memory_get's paths and sections — two arguments of the tool, in every set: the input schemas 12 045 B, to 12 940, the output schemas 10 705 B, to 11 490, and the total to 30 410; before it, 2026-12-19: memory_get's outline — an argument of the tool, in every set: the descriptions 3 536 B, to 3 650, the input schemas 12 045 B, to 12 410, the output schemas 10 705 B, to 11 030, and the total to 29 430; before it, 28 154 B, ~6 687 tokens at 4.21 B/t, 2026-12-18: memory_restore — a tool of the memory group, not of the core set: the descriptions 3 350 B, to 3 620, the input schemas 12 070 B, to 12 210, the output schemas 10 540 B, to 10 830, the annotations 940 B, to 1 030, and the total to 29 000; before it, 27 432 B, ~6 516 tokens at 4.21 B/t, 2026-12-18: memory_search's excluded paths, source and generated range in its input schema — the input schemas 11 030 B, to 12 070, and the total to 28 260; before it, 26 281 B, ~6 244 tokens at 4.21 B/t on 2026-12-16: memory_links — the graph's door, in the memory and the core sets — and the title and the type on a neighbour of memory_get's answer; before it, 22 917 B, ~5 443 tokens at 4.21 B/t on 2026-12-12: the query's cut and query_runes (search), memory_list's four inputs and reads on memory_get's answer, expires_at on memory_whoami's answer with its tool_groups and user_login, fallback on memory_search's answer; memory_store's list beside them: items in its input schema, stored in its output — its bytes move the ceilings of the input, output; the total keeps the ceiling the list gave it — memory_changes' description says a base's own database is not read from the feed: its bytes move the ceiling of the descriptions; memory_health's review — review, cursor and limit in its input schema, a page of candidates in its output and a clause in its description: its bytes move the ceilings of the input, output and the total; descriptions 2 670, input 9 113, output 9 356, annotations 751; memory_attach (2026-12-13): the total and every part moved to the measured bytes plus 3 % — 2026-12-16: inspect on memory_get's input schema: the input schemas 10 160 B, to 10 470 (the measured plus 3 %, to the next ten)
	"memory+tasks":   {51919, 5830, 24000, 18660, 1630}, // 2026-12-31: the merge of main — memory_search's and memory_list's near_prefixes meet memory_search's facets, groups and several queries in one call: the total 51677 B, to 51919 (the margin main carried); the output schemas 18389 B within 18660 (274 B more, the property its types alone and no description to cut), and every other part within its ceiling; before it, 2026-12-31: memory_search's and memory_list's answers took near_prefixes — the folders nearest to a prefix no path starts under, with their counts — 137 bytes more on each output schema, the property its types alone and no description to cut, in one tree with memory_search's open and open_bytes: the output schemas 16433 B, to 16930 (the measured plus 3 %, to the next ten; the tools/list 49091 B and every other part within their ceilings); before it, 2026-12-31: the merge — memory_search's facets, groups and queries (its schema saying one query or several: anyOf) meet open and open_bytes, its documents and a hit's opened, in one tree: the total 51403 B, the descriptions 5656 B, the input schemas 23685 B, the output schemas 18115 B and the annotations 1581 B, the output schemas to 18660 (the measured plus 3 %, to the next ten), every other part within its ceiling; before it,  2026-12-31: the merge of main — memory_search's facets, groups and queries (its schema saying one query or several: anyOf; 2 558 B more on its entry in every set) meet main's titles on every tool, the batch's rule in the instructions and memory_get's description naming path: the total 50610 B, the descriptions 5656 B, the input schemas 23293 B, the output schemas 17714 B and the annotations 1581 B, each within its ceiling; before it,  2026-12-31: memory_search opens its top n — open and open_bytes in its input schema — in one tree with the tasks' note and queue_left: the input schemas 23055 B, to 23750 (the measured plus 3 %, to the next ten; every other part within its ceiling); before it, 2026-12-31: memory_get's description names path beside offset=next_offset — a cut entry of a batch is asked again with path, for a list takes no offset of its own: the descriptions 5656 B, stayed within 5830 (the total and every other part within their ceilings); before it, 2026-12-31: items, frontmatter and keys meet in memory_get — the input schemas 22053 B, to 22720, the output schemas 15745 B, to 16220, and the total 46912 B, to 48320 (the measured plus 3 %, to the next ten); before it, 2026-12-30: memory_get takes items — a mixed batch of paths, sections and limits, an argument of the tool in every set, and next_items in its answer: the input schemas 21424 B, to 22070, and the total to 47620 (every other part within its ceiling); before it, 2026-12-27: task_update takes seen and declined — the addressee's receipt, a clause of its description; the output schemas 15503 B, receipt and receipt_reason on task_list's row and task_update's answer, to 15970. 2026-12-27: task_list's assignee takes unassigned — the tasks addressed to nobody, a third value of an input that exists: the input schemas 20187 B, stayed within 20740, and the total 44622 B within 45890 (every other part within its ceiling); before it, 2026-12-26: task_note's description says a note by the holder renews the lease — the descriptions 5604 B, to 5780 (the measured plus 3 %, to the next ten; the total and every other part within their ceilings); before it, 2026-12-26: five descriptions name the next step — memory_restore names the way back for an old version, task_claim the four states of a null task: the total 44544 B, to 45890 (the measured plus 3 %, to the next ten; the descriptions 5561 B, stayed within 5600, and every other part within its ceiling); before it, 2026-12-25: a task's addressee — assign on task_create and on task_update (the action beside the others), assignee on task_list, and assign and bundle on its rows: the input schemas 20128 B, to 20740 (the measured plus 3 %); before it, 2026-12-25: the descriptions of the properties cut — a property tools share is described by one string, memory_search's choosing ones are spelled in full there alone and pointed at everywhere else, and a bound is left to the schema that carries it: the descriptions 5489 B, to 5600, the input schemas 23978 B, to 19900, and the total to 44510 (each the measured plus 3 %); before it, 47 934 B, ~11386 tokens at 4.21 B/t, 2026-12-20: memory_file — a read of an asset, a tool of the memory group, not of the core set: the descriptions 5489 B, to 5660, the input schemas 23978 B, to 24700, the output schemas 14923 B, to 15380, the annotations 1581 B, to 1630, and the total to 49280 (each the measured plus 3 %); before it, 44 743 B, ~10628 tokens at 4.21 B/t, 2026-12-20: memory_attach takes bytes — content_base64 and mime_type in its input schema, the asset's row in its output: the output schemas 13824 B, to 14240 (the measured plus 3 %); the total keeps its ceiling; before it, 44 743 B, ~10628 tokens at 4.21 B/t, 2026-12-20: memory_deprecate's description says the three rules of its two forms — a filter narrows, the forms go alone, confirm with a filter alone: the descriptions 5293 B, to 5460 (the measured plus 3 %); before it, 44 720 B, ~10622 tokens at 4.21 B/t, 2026-12-20: memory_deprecate takes a filter — memory_search's choosing arguments in its input schema, with confirm, and a description that says the two forms: the input schemas 23079 B, to 23780, and the total to 46070 (the measured plus 3 %); before it, 41 219 B, ~9791 tokens at 4.21 B/t, 2026-12-20: memory_merge — a tool of the memory group, not of the core set: the descriptions 5118 B, to 5280, the input schemas 20260 B, to 20870, the output schemas 12733 B, to 13120, and the total to 42460 (the measured plus 3 %); before it, 40 282 B, ~9568 tokens at 4.21 B/t, 2026-12-20: memory_move — a tool of the memory group, not of the core set: the descriptions 4825 B, to 5070, the output schemas 12365 B, to 12840, the annotations 1425 B, to 1570; the total keeps its ceiling; before it, 39 281 B, ~9330 tokens at 4.21 B/t, 2026-12-20: memory_edit moves a section's block — `move` and `under` in its input schema and `renamed` in its output, and `set`'s description names the plain name: the input schemas 19671 B, to 20270, and the total to 40460 (the measured plus 3 %); before it, 38 065 B, ~9042 tokens at 4.21 B/t, 2026-12-19: memory_edit — a substitute of a literal text inside a section: `find`, `replace_with` and `all` in its input schema and `replaced` in its output, on a write's profile: the input schemas 18597 B, to 19160, and the total to 39210 (the measured plus 3 %); before it, 37 392 B, ~8879 tokens at 4.21 B/t, 2026-12-19: memory_store warns of a near-duplicate — `warning` in its output schema, on a write's profile alone: the output schemas 11 913 B, to 12 280 (the measured plus 3 %); before it, 36985 B, ~8785 tokens at 4.21 B/t, 2026-12-19: memory_store — a linter error refuses the write, and its description says so: the descriptions 4505 B, their ceiling to 4650 (the measured plus 3 %); before it, 36935 B, ~8773 tokens at 4.21 B/t, 2026-12-19: memory_context — a context pack, a tool of the memory group, not of the core set: the descriptions 4350 B, to 4590, the input schemas 14800 B, to 18580, the output schemas 10620 B, to 11840, the annotations 1310 B, to 1380, and the total to 38050; before it, 31 685 B B, ~7 526 tokens at 4.21 B/t, 2026-12-19: memory_get's paths and sections — two arguments of the tool, in every set: the input schemas 13 854 B, to 14 800, the output schemas 9 862 B, to 10 620, and the total to 32 640; before it, 2026-12-19: memory_get's outline — an argument of the tool, in every set: the descriptions 4 215 B, to 4 350, the input schemas 13 854 B, to 14 270, the output schemas 9 862 B, to 10 160, and the total to 31 660; before it, 30 320 B, ~7 202 tokens at 4.21 B/t, 2026-12-18: memory_restore — a tool of the memory group, not of the core set: the descriptions 4 050 B, to 4 320, the input schemas 13 930 B, to 14 070, the output schemas 9 670 B, to 9 960, the annotations 1 220 B, to 1 310, and the total to 31 230; before it, 29 598 B, ~7 031 tokens at 4.21 B/t, 2026-12-18: memory_search's excluded paths, source and generated range in its input schema — the input schemas 12 890 B, to 13 930, and the total to 30 490; before it, 28 447 B, ~6 758 tokens at 4.21 B/t on 2026-12-16: memory_links — the graph's door, in the memory and the core sets — and the title and the type on a neighbour of memory_get's answer; before it, 25 201 B, ~5 986 tokens at 4.21 B/t on 2026-12-12: the query's cut and query_runes (search), memory_list's four inputs and reads on memory_get's answer, expires_at on memory_whoami's answer with its tool_groups and user_login, fallback (search); memory_store's list beside them: items in its input schema, stored in its output — its bytes move the ceilings of the input, output; the total keeps the ceiling the list gave it — memory_changes' description says a base's own database is not read from the feed: its bytes move the ceiling of the descriptions; descriptions 3 369, input 11 025, output 8 513, annotations 1 024; memory_attach (2026-12-13): the total and every part moved to the measured bytes plus 3 % — memory_search's `fields` (the listing) beside memory_get's `inspect` (2026-12-16): the input schemas 12 003 B, and the ceiling of the input moved to 12 370
	groupCore:        {23520, 1670, 11280, 9270, 460},   // 2026-12-31: the merge of main — memory_search's near_prefixes meet its facets, groups and several queries in one call: the total 22970 B and the output schemas 9134 B (137 B more, the property its types alone and no description to cut), each within their ceiling; before it, 2026-12-31: the merge — memory_search's facets, groups and queries (its schema saying one query or several: anyOf) meet open and open_bytes, its documents and a hit's opened, in one tree: the total 22833 B, the descriptions 1619 B, the input schemas 10949 B, the output schemas 8997 B and the annotations 441 B, the total to 23520 (the measured plus 3 %, to the next ten), the input schemas to 11280 (the measured plus 3 %, to the next ten), the output schemas to 9270 (the measured plus 3 %, to the next ten), every other part within its ceiling; before it,  2026-12-31: the merge of main — memory_search's facets, groups and queries (its schema saying one query or several: anyOf; 2 558 B more on its entry in every set) meet main's titles on every tool, the batch's rule in the instructions and memory_get's description naming path: the total 22040 B, the descriptions 1619 B, the input schemas 10557 B, the output schemas 8596 B and the annotations 441 B, each within its ceiling; before it,  2026-12-31: memory_get's description names path beside offset=next_offset — a cut entry of a batch is asked again with path, for a list takes no offset of its own: the descriptions 1619 B, stayed within 1670 (the total and every other part within their ceilings); before it, 2026-12-31: items, frontmatter and keys meet in memory_get — the input schemas 9927 B, to 10230, the output schemas 6668 B, to 6870, and the total 19337 B, to 19920 (the measured plus 3 %, to the next ten); before it, 2026-12-30: memory_get takes items — a mixed batch of paths, sections and limits, an argument of the tool in every set, and next_items in its answer: the input schemas 9364 B, to 9650, and the total to 19310 (every other part within its ceiling); before it, 2026-12-27: memory_store's `content` carries its YAML sentence, a property the tool shares with nothing: the input schemas 8474 B, to 8730 (the measured plus 3 %, to the next ten; the total 17655 B within 17720, and every other part within its ceiling); before it, 2026-12-25: memory_store answers `bundle_created` and `dangling_links` — two properties of its output schema, on a write's profile: the output schemas 6453 B, to 6650 (the measured plus 3 %, to the next ten); before it, 2026-12-25: the descriptions of the properties cut — a property tools share is described by one string, memory_search's choosing ones are spelled in full there alone and pointed at everywhere else, and a bound is left to the schema that carries it: the descriptions 1671 B, to 1670, the input schemas 9337 B, to 8470, and the total to 17720 (each the measured plus 3 %); before it, 18 377 B, ~4365 tokens at 4.21 B/t, 2026-12-20: memory_edit moves a section's block — `move` and `under` in its input schema and `renamed` in its output, and `set`'s description names the plain name: the input schemas 9337 B, to 9620, and the total to 18930 (the measured plus 3 %); before it, 17 715 B, ~4208 tokens at 4.21 B/t, 2026-12-19: memory_edit sets or clears one key of the frontmatter: `set` and `clear` in its input schema and `key` in its output, on a write's profile: the input schemas 8800 B, to 9070, and the total to 18250 (the measured plus 3 %); before it, 17 161 B, ~4076 tokens at 4.21 B/t, 2026-12-19: memory_edit — a substitute of a literal text inside a section: `find`, `replace_with` and `all` in its input schema and `replaced` in its output, on a write's profile: the input schemas 8263 B, to 8520, the descriptions 1678 B, to 1730, and the total to 17680 (the measured plus 3 %); before it, 16 498 B, ~3919 tokens at 4.21 B/t, 2026-12-19: memory_store warns of a near-duplicate — `warning` in its output schema, on a write's profile alone: the output schemas 6064 B, to 6250 (the measured plus 3 %); before it, 16 081 B, ~3 820 tokens at 4.21 B/t, 2026-12-19: memory_store — a linter error refuses the write, and its description says so: the descriptions 1612 B, their ceiling to 1670 (the measured plus 3 %); before it, 16 071 B B, ~3 817 tokens at 4.21 B/t, 2026-12-19: memory_get's paths and sections — two arguments of the tool, in every set: the input schemas 7 193 B, to 7 940, the output schemas 5 198 B, to 5 810, and the total to 16 560; before it, 2026-12-19: memory_get's outline — an argument of the tool, in every set: the descriptions 1 602 B, to 1 660, the input schemas 7 193 B, to 7 410, the output schemas 5 198 B, to 5 360, and the total to 15 580; before it, 14 706 B, ~3 493 tokens at 4.21 B/t, 2026-12-18: memory_search's excluded paths, source and generated range in its input schema — the input schemas 6 170 B, to 7 210, and the total to 15 150; before it, 13 555 B, ~3 221 tokens at 4.21 B/t on 2026-12-16: memory_links — the graph's door, in the memory and the core sets — and the title and the type on a neighbour of memory_get's answer; before it, 11 964 B, ~2 842 tokens at 4.21 B/t on 2026-12-12: search, get, store and edit are the core's — the query's cut, query_runes and fallback beside reads on memory_get's answer, expires_at, tool_groups and user_login on memory_whoami's, and memory_store's list: items in its input schema, stored in its output, the list said in its description — its bytes move the ceilings of the input, output; the total keeps the ceiling the list gave it; descriptions 1 312, input 5 275, output 4 401, annotations 376 — 2026-12-16: inspect on memory_get's input schema: tools/list 12 139 B, to 12 510, and the input schemas 5 450 B, to 5 620 (the measured plus 3 %, to the next ten)
}

// everyTool is every tool, registered or waiting for the service: the cap
// holds for the ones that will register too — the built-ins', then the
// plugins' through the registry.
func everyTool() []*gomcp.Tool {
	return append([]*gomcp.Tool{searchTool, contextTool, getTool, fileTool, linksTool, listTool, putTool, attachTool, deprecateTool, moveTool, mergeTool, restoreTool, whoamiTool, editTool, changesTool,
		lintTool, healthTool}, pluginTools()...)
}

// taskTools are the Tasks plugin's five in the order of its table — task_list, task_claim, task_create,
// task_update, task_note — read through the registry as a server mounts them: the catalog's pins hold
// a plugin's tool as they hold a built-in's. The rows are asked with no door: nothing is called.
func taskTools() []*gomcp.Tool {
	ext, _ := plugin.Extension(plugin.Tasks.ID)
	group, ok := ext.(ToolGroup)
	require.True(&testing.T{}, ok, "the Tasks entry gives a tool group")
	tools := make([]*gomcp.Tool, 0, 5)
	for _, line := range group.Tools(nil) {
		tools = append(tools, line.tool)
	}
	return tools
}

func TestCatalogRatchet(t *testing.T) {
	ts := taskTools()
	taskList, taskClaim, taskCreate, taskUpdate, taskNote := ts[0], ts[1], ts[2], ts[3], ts[4]
	for _, tool := range everyTool() {
		words := len(strings.Fields(tool.Description))
		assert.LessOrEqual(t, words, maxDescriptionWords, "%s's description is within %d words", tool.Name, maxDescriptionWords)
		assert.Contains(t, tool.Description, " ", "%s has a description", tool.Name)
	}
	// A title of a few words on every tool, for the clients that show one: the display name
	// precedence is title, annotations.title, then name (the specification's Tool).
	for _, tool := range everyTool() {
		assert.NotEmpty(t, tool.Title, "%s has a title", tool.Name)
		assert.LessOrEqual(t, len(strings.Fields(tool.Title)), 5, "%s's title is within 5 words", tool.Name)
		assert.NotEqual(t, tool.Name, tool.Title, "%s's title is not its name", tool.Name)
	}
	// The sentences a model needs to pick a tool right, each one a wrong call it prevents: a diet must not
	// bring a wrong call back.
	for tool, needs := range map[*gomcp.Tool][]string{
		searchTool:  {"any language", "low_confidence"},
		getTool:     {"trimmed", "path and offset=next_offset"},
		putTool:     {"frontmatter", "new version", "answers its nearest concepts"},
		changesTool: {"since a cursor", "never content", "reads its log, wherever it lives"},
		lintTool:    {"Changes nothing unless fix is apply"},
		healthTool:  {"okf_lint", "changes nothing"},
		taskClaim:   {"renewed", "task:null", "lease_expires_at"},
		editTool:    {"the rest stays", "one frontmatter key"},
		taskCreate:  {toolTaskClaim},
		taskNote:    {"renews the lease"},
	} {
		for _, need := range needs {
			assert.Contains(t, tool.Description, need, "%s's description keeps %q", tool.Name, need)
		}
	}
	// Every description opens with its when — the agreement (server.go) says why a tool is
	// reached for, the catalog says when — and a diet must not take it away.
	for tool, when := range map[*gomcp.Tool]string{
		searchTool:    "at the start of any task",
		contextTool:   "When a search's hits must be read at once",
		getTool:       "when a search names its path",
		listTool:      "To see what a folder holds",
		changesTool:   "To refetch what moved",
		putTool:       "Before a context is lost",
		deprecateTool: "When a concept is wrong or replaced",
		moveTool:      "When a document is renamed",
		restoreTool:   "When a concept was deleted by mistake",
		whoamiTool:    "To learn the bundles this token reaches",
		editTool:      "When one section changes",
		lintTool:      "Before you store a draft",
		healthTool:    "Before a cleanup",
		taskCreate:    "When the user speaks of a task",
		taskList:      "To see what is open",
		taskClaim:     "before you work it",
		taskUpdate:    "When the work is done, fails or changes hands",
		taskNote:      "As you work, under your claim",
		grepTool:      "when the words are known",
	} {
		assert.Contains(t, tool.Description, when, "%s's description says when: %q", tool.Name, when)
	}
	assert.False(t, lintTool.Annotations.ReadOnlyHint, "okf_lint writes on fix: apply: not read-only")
	assert.True(t, healthTool.Annotations.ReadOnlyHint, "memory_health reads alone")
	for _, set := range groupSets {
		t.Run(set.name, func(t *testing.T) {
			tools, instructions, size := catalogBytes(t, set.groups)
			assert.LessOrEqual(t, len(instructions), maxInstructionsChars, "the instructions enter every client's context")
			// The rules every scope set reads; the task's and the store's only where their tools are
			// listed (TestAgreementNamesNoToolOutsideTheCatalog).
			for _, need := range []string{ruleSearch, ruleReadWhole, ruleOneFact, ruleSource, ruleTheStore, ruleNothingSensitive, ruleBatch, agreementClosing} {
				assert.Contains(t, instructions, need, "the instructions say %q", need)
			}
			if slices.ContainsFunc(tools.Tools, func(tool *gomcp.Tool) bool { return tool.Name == toolTaskCreate }) {
				assert.Contains(t, instructions, ruleTask, "a set with task_create reads the task's rule")
			}
			assert.Contains(t, instructions, ruleStore, "a token that can store reads the store's rule")
			sum := catalogSum(tools)
			ceiling := catalogCeilings[set.name]
			for _, part := range []struct {
				name      string
				got, most int
			}{
				{"tools/list", size, ceiling.total},
				{"the descriptions", sum.description, ceiling.descriptions},
				{"the input schemas", sum.input, ceiling.input},
				{"the output schemas", sum.output, ceiling.output},
				{"the annotations", sum.annotations, ceiling.annotations},
			} {
				assert.LessOrEqual(t, part.got, part.most, "%s of %s grew past its ceiling (%d); measure, cut, or move the number with a reason", part.name, set.name, part.most)
			}
			for _, tool := range tools.Tools {
				assert.NotEmpty(t, tool.Title, "%s: a title on every tool of the listing", tool.Name)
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

// TestParameterRatchet holds the parameters as a stand of agents left them (docs/mcp.md §6): a
// parameter carries a description only for a call an agent got wrong — one nobody misgave says
// nothing, and the catalog does not grow by prose — and `bundle` stays required wherever the tool's
// job is within one bundle. The table is tool → the parameters without a description (alphabetical)
// | the required ones (the schema's order).
func TestParameterRatchet(t *testing.T) {
	// The four descriptions a stand of agents corrected: the type filter is an exact match (one agent gave
	// `note` for `Note`: 0 hits), okf_lint refuses a bundle beside a draft (three calls), the work of
	// a task goes in its body, not its description (one agent), and memory_get's bundle is the slug a
	// search's hit or memory_whoami names (one agent carried memory_search's Omit over).
	corrected := map[string]map[string]string{
		searchTool.Name:     {keyType: "case-sensitive"},
		lintTool.Name:       {keyBundle: "never together with content"},
		taskTools()[2].Name: {keyDescription: "goes in body"},
		getTool.Name:        {keyBundle: "search's hit or memory_whoami names it"},
	}
	table := map[string][2]string{
		toolMemorySearch:    {"include_deprecated", ""},      // a query, or several in one call: the schema says one or the other (anyOf), as task_list says bundle or assignee
		toolMemoryContext:   {"include_deprecated", "query"}, // the search's choosing arguments, mirrored
		toolMemoryGet:       {keyPath, keyBundle},            // the bundle is described; a document, or several: paths stands for path, so path is the handler's to require
		toolFile:            {hintBundlePath, "bundle path"}, // an asset by its path; a concept's path is memory_get's
		toolMemoryLinks:     {hintBundlePath, hintBundlePath},
		toolMemoryList:      {"bundle include_deprecated", keyBundle},
		toolMemoryChanges:   {"", ""},
		toolMemoryWhoami:    {"", ""},
		toolMemoryEdit:      {hintBundlePath, hintBundlePath}, // a section's operation or a frontmatter key's: section is the handler's to require when the call names no operation
		toolMemoryStore:     {"bundle items path", keyBundle}, // a concept, or a list of them: one shape or the other
		toolAttach:          {keyBundle, keyBundle},           // a URL or a path, each described; the two together is the handler's refusal
		toolMemoryDeprecate: {hintBundlePath, keyBundle},      // one concept — path — or a filter: the two forms are the handler's to tell apart, so the schema requires the bundle alone
		toolMemoryMove:      {"bundle path to", "bundle path to"},
		toolMemoryMerge:     {"bundle drop keep", "bundle keep drop"},
		toolMemoryRestore:   {hintBundlePath, hintBundlePath},
		toolOKFLint:         {"", ""},
		toolMemoryHealth:    {"", ""}, // a bundle named or none; a review's page when a reason is named — review says it needs bundle
		toolTaskList:        {"", ""}, // bundle is described and no longer required alone: it or assignee (anyOf)
		toolTaskClaim:       {keyBundle, keyBundle},
		toolTaskCreate:      {keyBundle, "bundle title"},
		toolTaskUpdate:      {"action bundle path", "bundle path action"},
		toolTaskNote:        {hintBundlePath, "bundle path text"}, // the task journal's tool
	}
	require.Len(t, table, len(everyTool()))
	undescribed, withBundle := 0, 0
	for _, tool := range everyTool() {
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		raw, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err, tool.Name)
		require.NoError(t, json.Unmarshal(raw, &schema), tool.Name)
		row, ok := table[tool.Name]
		require.True(t, ok, "%s is in the table", tool.Name)
		var bare []string
		for name, p := range schema.Properties {
			if p.Description == "" {
				bare = append(bare, name)
				continue
			}
			if want, is := corrected[tool.Name][name]; is {
				assert.Contains(t, p.Description, want, "%s's %s keeps its correction", tool.Name, name)
			}
		}
		slices.Sort(bare)
		assert.Equal(t, row[0], strings.Join(bare, " "), "%s: the parameters without a description", tool.Name)
		assert.Equal(t, row[1], strings.Join(schema.Required, " "), "%s: the required parameters", tool.Name)
		undescribed += len(bare)
		if slices.Contains(schema.Required, keyBundle) {
			withBundle++
		}
	}
	assert.Equal(t, 32, undescribed, "the parameters without a description") // 17 + task_note's bundle and path + memory_store's items + memory_attach's bundle + memory_links' bundle and path + memory_restore's bundle and path + memory_context's include_deprecated + memory_move's bundle, path and to + memory_merge's bundle, keep and drop + memory_file's bundle and path, one fewer: task_list's bundle is described, one fewer again: memory_get's bundle is described
	assert.Equal(t, 15, withBundle, "the tools that require bundle")         // 9 + task_note + memory_attach + memory_links + memory_restore + memory_move + memory_merge + memory_file, task_list requiring bundle or assignee
}

// catalogKept is the file the catalog's exact bytes are kept in: the instructions, and tools/list for
// every group set of groupSets, every scope profile of scopeProfiles and the core profile — the result
// as a client receives it over HTTP, byte for byte. TestCatalogKeptBytes asks the server again and
// compares, so one added word is a line in a pull request. A deliberate change of the catalog rewrites
// the file with CAPSA_CATALOG_KEEP=1 go test -run TestCatalogKeptBytes ./internal/mcp/ and commits it;
// docs/mcp.md §3a is held to the file by TestCatalogBytesDocument.
const catalogKept = "testdata/catalog_bytes.json"

// docsFile is the document whose §3a carries the kept file's numbers.
const docsFile = "../../docs/mcp.md"

// catalogKeptFile is the kept file.
type catalogKeptFile struct {
	InstructionsBytes int    `json:"instructions_bytes"`
	Instructions      string `json:"instructions"`
	// The agreement as a token without the task tools reads it: eight rules.
	InstructionsEightBytes int    `json:"instructions_eight_bytes"`
	InstructionsEight      string `json:"instructions_eight"`
	// The agreement as a token that cannot store reads it: seven rules.
	InstructionsSevenBytes int           `json:"instructions_seven_bytes"`
	InstructionsSeven      string        `json:"instructions_seven"`
	Cells                  []catalogCell `json:"cells"`
}

// cell is the profile's cell of the file, or nil.
func (f catalogKeptFile) cell(set, profile string) *catalogCell { //nolint:gocritic // hugeParam: the test's kept file by value: read, never written through
	for i := range f.Cells {
		if f.Cells[i].Set == set && f.Cells[i].Profile == profile {
			return &f.Cells[i]
		}
	}
	return nil
}

// catalogCell is one profile's tools/list: Bytes is the length of ToolsList. The core cells are what
// CAPSA_TOOLS=core answers a token without groups of its own (catalogLive asserts the two are one).
type catalogCell struct {
	Set       string          `json:"set"`
	Profile   string          `json:"profile"`
	Tools     int             `json:"tools"`
	Bytes     int             `json:"bytes"`
	ToolsList json.RawMessage `json:"tools_list"`
}

// encodeKept writes the kept file: a number a line, and a cell's tools_list
// on a line of its own, compact — a change to the catalog is two lines of a
// pull request's diff.
func encodeKept(f catalogKeptFile) ([]byte, error) { //nolint:gocritic // hugeParam: the test's kept file by value: read, never written through
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\n  \"instructions_bytes\": %d,\n  \"instructions\": ", f.InstructionsBytes)
	instructions, err := json.Marshal(f.Instructions)
	if err != nil {
		return nil, err
	}
	b.Write(instructions)
	b.WriteString(",\n  \"instructions_eight_bytes\": ")
	fmt.Fprintf(&b, "%d", f.InstructionsEightBytes)
	b.WriteString(",\n  \"instructions_eight\": ")
	seven, err := json.Marshal(f.InstructionsEight)
	if err != nil {
		return nil, err
	}
	b.Write(seven)
	b.WriteString(",\n  \"instructions_seven_bytes\": ")
	fmt.Fprintf(&b, "%d", f.InstructionsSevenBytes)
	b.WriteString(",\n  \"instructions_seven\": ")
	six, err := json.Marshal(f.InstructionsSeven)
	if err != nil {
		return nil, err
	}
	b.Write(six)
	b.WriteString(",\n  \"cells\": [\n")
	for i, c := range f.Cells {
		if i > 0 {
			b.WriteString(",\n")
		}
		fmt.Fprintf(&b, "    {\"set\": %q, \"profile\": %q, \"tools\": %d, \"bytes\": %d,\n     \"tools_list\": ", c.Set, c.Profile, c.Tools, c.Bytes)
		b.Write(c.ToolsList)
		b.WriteByte('}')
	}
	b.WriteString("\n  ]\n}\n")
	return b.Bytes(), nil
}

// readKept is the kept file — and it must be the file encodeKept writes.
func readKept(t *testing.T) catalogKeptFile {
	t.Helper()
	raw, err := os.ReadFile(catalogKept)
	require.NoError(t, err)
	var kept catalogKeptFile
	require.NoError(t, json.Unmarshal(raw, &kept), "%s parses", catalogKept)
	again, err := encodeKept(kept)
	require.NoError(t, err)
	require.Equal(t, string(raw), string(again), "%s is not as the test writes it: rewrite it with CAPSA_CATALOG_KEEP=1", catalogKept)
	return kept
}

// catalogLive is the kept file's content as a server answers it today:
// tools/list over HTTP — the bytes of the result, unchanged — for every
// group set and scope profile, the core profile beside, and the instructions
// from server/discover.
func catalogLive(t *testing.T, f *fixture) catalogKeptFile {
	t.Helper()
	listing := func(srv *Server, token string) []byte {
		t.Helper()
		e := &endpoint{t: t, url: served(t, srv), token: token}
		status, raw := e.request("tools/list", "")
		require.Equal(t, http.StatusOK, status)
		var env struct {
			Result json.RawMessage `json:"result"`
		}
		require.NoError(t, json.Unmarshal([]byte(raw), &env), "the answer is a JSON-RPC envelope")
		return env.Result
	}
	names := func(raw []byte) []string {
		var res gomcp.ListToolsResult
		require.NoError(t, json.Unmarshal(raw, &res))
		list := make([]string, 0, len(res.Tools))
		for _, tool := range res.Tools {
			list = append(list, tool.Name)
		}
		return list
	}
	count := func(raw []byte) int { return len(names(raw)) }
	live := catalogKeptFile{}
	// The core profile is a group list: the file's core cells are the server's answer to CAPSA_TOOLS=core,
	// and a token given core on a server of every group is shown the same bytes — asserted here.
	own := map[string]string{} // a scope profile → a token given core
	for _, p := range scopeProfiles {
		var err error
		own[p.name], _, err = f.svc.Tokens().CreateTokenWithGroups(t.Context(), testCompany, "core-"+p.fixture, p.scopes, nil, []string{groupCore})
		require.NoError(t, err)
	}
	every := New(f.svc, &Options{Version: testVersion})
	for _, set := range groupSets {
		srv := New(f.svc, &Options{Version: testVersion, Groups: set.groups})
		for _, p := range scopeProfiles {
			raw := listing(srv, f.plain[p.fixture])
			if set.name == groupCore {
				require.Equal(t, listing(every, own[p.name]), raw, "%s: a token given core and CAPSA_TOOLS=core are one catalog on the wire", p.name)
			}
			live.Cells = append(live.Cells, catalogCell{Set: set.name, Profile: p.name, Tools: count(raw), Bytes: len(raw), ToolsList: raw})
		}
	}
	// The instructions are server/discover's answer (docs/mcp.md §1): the nine rules to a token with
	// the task tools and the store, the eight to one without the task tools, the seven to one that
	// cannot store.
	discover := func(srv *Server, token string) string {
		t.Helper()
		_, env := (&endpoint{t: t, url: served(t, srv), token: token}).rpc("server/discover", "")
		require.False(t, env.Result.IsError, "server/discover answers")
		require.NotEmpty(t, env.Result.Instructions, "server/discover carries the instructions")
		return env.Result.Instructions
	}
	live.Instructions = discover(every, f.plain[tokenAdmin])
	live.InstructionsBytes = len(live.Instructions)
	live.InstructionsEight = discover(New(f.svc, &Options{Version: testVersion, Groups: []string{groupMemory}}), f.plain[tokenWriter])
	live.InstructionsEightBytes = len(live.InstructionsEight)
	live.InstructionsSeven = discover(every, f.plain[tokenReader])
	live.InstructionsSevenBytes = len(live.InstructionsSeven)
	return live
}

// catalogDifference names, for two tools/list results, the tools whose entry
// differs and their bytes — the file's, then today's — and where the two
// part.
func catalogDifference(file, today []byte) string {
	var a, b gomcp.ListToolsResult
	if err := json.Unmarshal(file, &a); err != nil {
		return "the kept cell is not a listing: " + err.Error()
	}
	if err := json.Unmarshal(today, &b); err != nil {
		return "today's answer is not a listing: " + err.Error()
	}
	size := func(tools []*gomcp.Tool) map[string]int {
		sizes := make(map[string]int, len(tools))
		for _, tool := range tools {
			sizes[tool.Name] = measure(tool).total
		}
		return sizes
	}
	inFile, now := size(a.Tools), size(b.Tools)
	var lines []string
	seen := map[string]bool{}
	for i := range b.Tools {
		name := b.Tools[i].Name
		seen[name] = true
		if inFile[name] != now[name] {
			lines = append(lines, fmt.Sprintf("  %s: %d → %d bytes (%+d)", name, inFile[name], now[name], now[name]-inFile[name]))
		}
	}
	for i := range a.Tools {
		if name := a.Tools[i].Name; !seen[name] {
			lines = append(lines, fmt.Sprintf("  %s: %d → 0 bytes (%d)", name, inFile[name], -inFile[name]))
		}
	}
	return strings.Join(lines, "\n") + "\n" + firstDifference(file, today)
}

// firstDifference is where two listings part, with a window of each side.
func firstDifference(file, today []byte) string {
	i := 0
	for i < len(file) && i < len(today) && file[i] == today[i] {
		i++
	}
	window := func(s []byte) string {
		return "…" + strings.ToValidUTF8(string(s[max(0, i-40):min(len(s), i+60)]), "�") + "…"
	}
	return fmt.Sprintf("they part at byte %d\n  file: %s\n  today: %s", i, window(file), window(today))
}

// TestCatalogKeptBytes holds the catalog to the kept file, byte for byte:
// the instructions and every profile's tools/list, as a client receives them
// from a server of the fixture's.
func TestCatalogKeptBytes(t *testing.T) {
	live := catalogLive(t, newFixture(t))
	if os.Getenv("CAPSA_CATALOG_KEEP") != "" {
		raw, err := encodeKept(live)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(catalogKept), 0o755))
		require.NoError(t, os.WriteFile(catalogKept, raw, 0o644))
		t.Logf("%s is written: %d cells — commit it", catalogKept, len(live.Cells))
	}
	kept := readKept(t)
	assert.Equal(t, kept.Instructions, live.Instructions, "the instructions")
	assert.Equal(t, kept.InstructionsBytes, live.InstructionsBytes, "the instructions' bytes")
	assert.Equal(t, kept.InstructionsEight, live.InstructionsEight, "the eight rules")
	assert.Equal(t, kept.InstructionsEightBytes, live.InstructionsEightBytes, "the eight rules' bytes")
	assert.Equal(t, kept.InstructionsSeven, live.InstructionsSeven, "the seven rules")
	assert.Equal(t, kept.InstructionsSevenBytes, live.InstructionsSevenBytes, "the seven rules' bytes")
	require.Len(t, kept.Cells, len(live.Cells), "a cell a profile")
	for i := range live.Cells {
		want, got := live.Cells[i], kept.Cells[i]
		assert.Equal(t, want.Set, got.Set, "cell %d", i)
		assert.Equal(t, want.Profile, got.Profile, "cell %d", i)
		if got.Bytes != want.Bytes || got.Tools != want.Tools {
			t.Errorf("%s/%s: the file says %d tools, %d bytes; the server answers %d tools, %d bytes (%+d)",
				got.Set, got.Profile, got.Tools, got.Bytes, want.Tools, want.Bytes, want.Bytes-got.Bytes)
		}
		if !bytes.Equal(got.ToolsList, want.ToolsList) {
			t.Errorf("%s/%s: tools/list is not the kept file's —\n%s", got.Set, got.Profile, catalogDifference(got.ToolsList, want.ToolsList))
		}
	}
	// The measure of TestCatalogTable and TestCatalogRatchet — the listing over the SDK's in-memory
	// transport, re-encoded by the test — is the wire's bytes plus what escaping adds: json.Marshal
	// writes `<`, `>` and `&` as six bytes where the wire carries one. So a table's number and a ceiling
	// speak of the kept file's within that — the same for a read token, whose catalog carries none of
	// the three.
	escaped := func(raw []byte) int {
		return 5 * (bytes.Count(raw, []byte(`\u0026`)) + bytes.Count(raw, []byte(`\u003c`)) + bytes.Count(raw, []byte(`\u003e`)))
	}
	for _, set := range groupSets {
		for _, p := range scopeProfiles {
			tools, _ := listedTools(t, p.token(), set.groups)
			raw, err := json.Marshal(tools)
			require.NoError(t, err)
			cell := live.cell(set.name, p.name)
			require.NotNil(t, cell)
			assert.Equal(t, len(raw)-escaped(raw), cell.Bytes, "%s/%s: the table's bytes are the wire's once escaping is undone", set.name, p.name)
			// A token's own groups name the same catalog: the wire's bytes
			// of every group's listing met with them are the installation's.
			if set.own != nil {
				tools, _ := listedTools(t, p.withGroups(set.own), nil)
				raw, err := json.Marshal(tools)
				require.NoError(t, err)
				assert.Equal(t, cell.Bytes, len(raw)-escaped(raw), "%s/%s: a token given %v is shown what the installation's groups show", set.name, p.name, set.own)
			}
		}
	}
}

// docsSection is the text of docs/mcp.md under the heading that starts with
// prefix, up to the next heading.
func docsSection(t *testing.T, prefix string) []string {
	t.Helper()
	raw, err := os.ReadFile(docsFile)
	require.NoError(t, err)
	lines := strings.Split(string(raw), "\n")
	start := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, prefix) })
	require.NotEqual(t, -1, start, "%s has a heading that starts with %q", docsFile, prefix)
	end := len(lines)
	if next := slices.IndexFunc(lines[start+1:], func(l string) bool { return strings.HasPrefix(l, "## ") }); next >= 0 {
		end = start + 1 + next
	}
	return lines[start:end]
}

// docCell is a line of the table in docs/mcp.md §3a as docRow reads it.
type docCell struct {
	set, profile string
	tools, size  int
	own          int // the bytes as a token's own groups; -1 on a line of four cells
}

// docRow is a line of the table in docs/mcp.md §3a — a group set, a scope
// profile, its tools, its bytes and its bytes as a token's own groups — and
// ok false for any other line: the header, the rule, prose. A number is read
// without its separator; an em dash is none (-1); a line of four cells has
// no column of a token's groups (own is -1).
func docRow(line string) (docCell, bool) {
	none := docCell{tools: -1, size: -1, own: -1}
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return none, false
	}
	cells := strings.Split(strings.Trim(line, "|"), "|")
	if len(cells) != 4 && len(cells) != 5 {
		return none, false
	}
	row := docCell{own: -1}
	if len(cells) == 5 {
		row.own = number(cells[4])
	}
	text := strings.TrimSpace
	row.set, row.profile = text(cells[0]), text(cells[1])
	if row.set != "—" && !strings.HasPrefix(row.set, "`") {
		return none, false
	}
	row.set, row.profile = strings.Trim(row.set, "`"), strings.Trim(row.profile, "`")
	row.tools, row.size = number(text(cells[2])), number(text(cells[3]))
	return row, true
}

// number reads a table cell's number, without its separator; an em dash or
// a word is none (-1).
func number(s string) int {
	n, err := strconv.Atoi(strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s))
	if err != nil {
		return -1
	}
	return n
}

// TestCatalogBytesDocument holds docs/mcp.md §3a to the kept file: a line a
// profile with its bytes, read from the file — as config_test.go holds
// .env.example to the settings. A line's last column is the same catalog as
// a token's own groups: the file's bytes, which the wire answers to a token
// so given (TestCatalogKeptBytes).
func TestCatalogBytesDocument(t *testing.T) {
	kept := readKept(t)
	lines := map[[2]string][3]int{}
	for _, line := range docsSection(t, "## 3a.") {
		row, ok := docRow(line)
		if !ok {
			continue
		}
		key := [2]string{row.set, row.profile}
		_, twice := lines[key]
		assert.False(t, twice, "%s §3a: %s/%s is one line", docsFile, row.set, row.profile)
		lines[key] = [3]int{row.tools, row.size, row.own}
	}
	for _, c := range kept.Cells {
		key := [2]string{c.Set, c.Profile}
		line, ok := lines[key]
		require.True(t, ok, "%s §3a has a line for %s/%s", docsFile, c.Set, c.Profile)
		assert.Equal(t, [3]int{c.Tools, c.Bytes, c.Bytes}, line, "%s §3a: the line of %s/%s is the kept file's, and a token given the set is shown the same bytes", docsFile, c.Set, c.Profile)
		delete(lines, key)
	}
	line, ok := lines[[2]string{"—", keyInstructions}]
	require.True(t, ok, "%s §3a has the line of the instructions", docsFile)
	assert.Equal(t, kept.InstructionsBytes, line[1], "%s §3a: the instructions' bytes")
	delete(lines, [2]string{"—", keyInstructions})
	line, ok = lines[[2]string{"—", keyInstructionsEight}]
	require.True(t, ok, "%s §3a has the line of the eight rules", docsFile)
	assert.Equal(t, kept.InstructionsEightBytes, line[1], "%s §3a: the eight rules' bytes", docsFile)
	delete(lines, [2]string{"—", keyInstructionsEight})
	line, ok = lines[[2]string{"—", keyInstructionsSeven}]
	require.True(t, ok, "%s §3a has the line of the seven rules", docsFile)
	assert.Equal(t, kept.InstructionsSevenBytes, line[1], "%s §3a: the seven rules' bytes", docsFile)
	delete(lines, [2]string{"—", keyInstructionsSeven})
	assert.Empty(t, lines, "%s §3a: every line is a profile of the kept file", docsFile)
}

// The tool groups' names and their parser are the registry's data, re-declared by the door under the
// names it has always read: the door's parseGroups answers as the leaf's does — the lists and the
// refusals' texts alike — and the default list is the leaf's.
func TestParseGroupsIsTheRegistrys(t *testing.T) {
	for _, in := range []string{"", "  ", ",", "tasks, memory", "core", "CORE", "memory,core", "literal", "skills", "consolidate", "bogus"} {
		want, wantErr := plugin.ParseGroups(in)
		got, gotErr := parseGroups(in)
		assert.Equal(t, want, got, "ParseGroups(%q)", in)
		if wantErr != nil {
			require.EqualError(t, gotErr, wantErr.Error(), "ParseGroups(%q)", in)
		} else {
			require.NoError(t, gotErr, "ParseGroups(%q)", in)
		}
	}
	assert.Equal(t, plugin.AllGroups, AllGroups)
	assert.ElementsMatch(t, AllGroups, []string{groupMemory, GroupTasks, groupLint}, "on by default: every group but literal")
	for _, name := range []string{groupMemory, GroupTasks, groupLint, GroupLiteral, groupCore} {
		require.True(t, slices.Contains(groupNames, name), "the registry names %q", name)
	}
	owned, ok := plugin.OfGroup(GroupTasks)
	require.True(t, ok, "a built-in plugin owns the tasks group by the registry's name")
	assert.Equal(t, plugin.Tasks, owned)
}
