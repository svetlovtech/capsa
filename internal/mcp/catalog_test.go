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
	"github.com/svetlovtech/capsa/internal/service"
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
	groupsAll:        {75890, 7630, 33420, 29450, 2130}, // 2026-12-31: feat(mcp): memory_merge takes a batch — `items`, up to 16 pairs, one entry per pair in the answer: this tree measures total 73671 B, input schemas 32444 B, output schemas 28583 B — the input schema's `items` and the output schema's `merged`; descriptions 7384 B and annotations 2088 B under theirs; the ceiling 73460 → 75890, the input's 32110 → 33420, the output's 28340 → 29450 (measured plus 3 %, to the next ten). 2026-12-31: chore: merge main — memory_diff beside memory_edit's `items`: the merged tree measures total 71319 B, 1443 B more than main's 69876 B, the memory_diff entry; descriptions 7402 B; input schemas 31173 B; output schemas 27510 B; annotations 2062 B; the ceiling 71980 → 73460, the descriptions' 7410 → 7630, the input's 31460 → 32110, the output's 27170 → 28340, the annotations' 2060 → 2130 (measured plus 3 %, to the next ten). 2026-12-31: feat(mcp): memory_diff answers the changed sections of two versions of a concept: this tree measures total 69097 B, 68080 → 71170; descriptions 7369 B, 7170 → 7600; input 29223 B, 28740 → 30100; output 27271 B, 27170 → 28090; annotations 2062 B, 2060 → 2130; the ceiling moved where it was passed ( keep theirs) (measured plus 3 %, to the next ten).  2026-12-31: chore: merge main — memory_digest (#1590) beside memory_read (#1580): the merged tree measures total 67654 B, 1560 B more than main's 66094 B, the memory_digest entry; the ceiling of the annotations 1990 → 2060, the total and the rest keep theirs (measured plus 3 %, to the next ten).  2026-12-31: #1580 — feat(mcp): memory_read answers the passage of each named document that best meets a question, over `main` with `memory_start` (#1587): the merged tree measures total 66094 B, 1875 B more than main's 64219 B, the memory_read entry; the ceiling 66150 → 68080; of the descriptions 6717 → 6957, the ceiling 6920 → 7170; of the input schemas 27008 → 27900, the ceiling 27820 → 28740; of the output schemas 25823 → 26373, the ceiling 26600 → 27170; of the annotations 1867 → 1932, the ceiling 1930 → 1990 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_start answers a session's start in one call: this tree measures total 64219 B, the memory_start entry; the ceiling 61840 → 66150; descriptions 6717 B, 6680 → 6920; input 27008 B, 26920 → 27820; output 25823 B, 23670 → 26600; annotations 1867 B, 1860 → 1930 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_map answers a bundle's folders in one page: this tree measures total 60928 B, 891 B more, the memory_map entry — the total keeps its ceiling; descriptions 6483 B; annotations 1802 B; the ceiling of the descriptions 6410 → 6680, of the annotations 1790 → 1860 (measured plus 3 %, to the next ten). 2026-12-31: feat(mcp): memory_health is slim by default, its five heavy parts behind detail: this tree measures total 60037 B — 152 B more, the description and the schema's `detail`; the ceiling 60033 → 61840 (measured plus 3 %, to the next ten). 2026-12-31: #1567 — feat(mcp): task_list takes fields and answers the board's counts, task_claim with context : the merged tree measures total 59885 B; the ceiling 59204 → 60033 (the margin main carried). 2026-12-31: #1567 — feat(mcp): task_list takes fields and answers the board's counts, task_claim with context : the merged tree measures input 26133 B; the ceiling 26130 → 26920 (measured plus 3 %, to
	groupMemory:      {55830, 5600, 26770, 20280, 1530}, // 2026-12-31: feat(mcp): memory_merge takes a batch — `items`, up to 16 pairs, one entry per pair in the answer: this tree measures total 55433 B, descriptions 5424 B, output schemas 20127 B and annotations 1477 B under theirs; input schemas 25983 B; the ceiling of the input 25940 → 26770 (measured plus 3 %, to the next ten). 2026-12-31: chore: merge main — memory_diff beside memory_edit's `items`: the merged tree measures total 54196 B, 1443 B more than main's 52753 B, the memory_diff entry; descriptions 5435 B; input schemas 25177 B; output schemas 19685 B; annotations 1477 B; the ceiling 54340 → 55830, the descriptions' 5350 → 5600, the input's 25280 → 25940, the output's 19860 → 20280, the annotations' 1460 → 1530 (measured plus 3 %, to the next ten). 2026-12-31: feat(mcp): memory_diff answers the changed sections of two versions of a concept: this tree measures descriptions 5402 B, 5350 → 5570; output 19446 B, 19110 → 20030; annotations 1477 B, 1460 → 1530; the ceiling moved where it was passed (total, input keep theirs) (measured plus 3 %, to the next ten).  2026-12-31: chore: merge main — memory_digest (#1590) beside memory_read (#1580): the merged tree measures total 50531 B, 1560 B more than main's 48971 B, the memory_digest entry; the ceiling 50450 → 52050; of the descriptions 5140 → 5350; of the input schemas 22570 → 23270; of the annotations 1390 → 1460; the output keeps its ceiling (measured plus 3 %, to the next ten).  2026-12-31: #1580 — feat(mcp): memory_read answers the passage of each named document that best meets a question, over `main` with `memory_start` (#1587): the merged tree measures total 48971 B, 1875 B more than main's 47096 B, the memory_read entry; the ceiling 48510 → 50450; of the descriptions 4750 → 4990, the ceiling 4900 → 5140; of the input schemas 21012 → 21904, the ceiling 21650 → 22570; of the output schemas 17998 → 18548, the ceiling 18540 → 19110; of the annotations 1282 → 1347, the ceiling 1330 → 1390 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_start answers a session's start in one call: this tree measures total 47096 B, the memory_start entry; the ceiling 45120 → 48510; descriptions 4750 B, 4660 → 4900; input 21012 B, 20730 → 21650; output 17998 B, 16200 → 18540; annotations 1282 B, 1260 → 1330 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_map answers a bundle's folders in one page: this tree measures total 43805 B, 891 B more, the memory_map entry; the ceiling 42993 → 45120; of the descriptions 4380 → 4660, of the output schemas 15400 → 16200, of the annotations 1190 → 1260 (measured plus 3 %, to the next ten). 2026-12-31: feat(mcp): unchanged — the same token reading the same version again gets the marker, not the file: this tree measures total 42914 B; the ceiling 42751 → 42993 (the margin main carried). 2026-12-31: #1568 — feat(mcp): a path_prefix that matches nothing answers near_prefixes: the merged tree measures total 42672 B; the ceiling 42462 → 42751 (the margin main carried). 2026-12-31: #1577 — feat(mcp): memory_get reads a folder as a stream: a prefix and a cursor, whole files to th: the merged tree measures total 42398 B; the ceiling 41780 → 42462 (the margin main carri
	groupsMemoryLint: {65100, 6180, 28540, 25970, 1690}, // 2026-12-31: feat(mcp): memory_merge takes a batch — `items`, up to 16 pairs, one entry per pair in the answer: this tree measures total 63195 B, input schemas 27701 B, output schemas 25213 B — the input schema's `items` and the output schema's `merged`; descriptions 5979 B and annotations 1659 B under theirs; the ceiling 62670 → 65100, the input's 27230 → 28540, the output's 24870 → 25970 (measured plus 3 %, to the next ten). 2026-12-31: chore: merge main — memory_diff beside memory_edit's `items`: the merged tree measures total 60843 B, 1443 B more than main's 59400 B, the memory_diff entry; descriptions 5997 B; input schemas 26430 B; output schemas 24140 B; annotations 1633 B; the ceiling 61190 → 62670, the descriptions' 5930 → 6180, the input's 26570 → 27230, the output's 24450 → 24870, the annotations' 1620 → 1690 (measured plus 3 %, to the next ten). 2026-12-31: feat(mcp): memory_diff answers the changed sections of two versions of a concept: this tree measures total 58621 B, 57290 → 60380; descriptions 5964 B, 5930 → 6150; input 24480 B, 23860 → 25220; output 23901 B, 23700 → 24620; annotations 1633 B, 1620 → 1690; the ceiling moved where it was passed ( keep theirs) (measured plus 3 %, to the next ten).  2026-12-31: chore: merge main — memory_digest (#1590) beside memory_read (#1580): the merged tree measures total 57178 B, 1560 B more than main's 55618 B, the memory_digest entry; of the descriptions 5720 → 5930; of the annotations 1550 → 1620; the total, the input and the output keep their ceilings (measured plus 3 %, to the next ten).  2026-12-31: #1580 — feat(mcp): memory_read answers the passage of each named document that best meets a question, over `main` with `memory_start` (#1587): the merged tree measures total 55618 B, 1875 B more than main's 53743 B, the memory_read entry; the ceiling 55360 → 57290; of the descriptions 5312 → 5552, the ceiling 5480 → 5720; of the input schemas 22265 → 23157, the ceiling 22940 → 23860; of the output schemas 22453 → 23003, the ceiling 23130 → 23700; of the annotations 1438 → 1503, the ceiling 1490 → 1550 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_start answers a session's start in one call: this tree measures total 53743 B, the memory_start entry; the ceiling 51970 → 55360; descriptions 5312 B, 5240 → 5480; input 22265 B, 21860 → 22940; output 22453 B, 20410 → 23130; annotations 1438 B, 1420 → 1490 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_map answers a bundle's folders in one page: this tree measures total 50452 B, 891 B more, the memory_map entry; the ceiling 49633 → 51970; of the descriptions 4950 → 5240, of the annotations 1350 → 1420 (measured plus 3 %, to the next ten). 2026-12-31: #1576 — feat(service): the ledger of the answers' bytes — by tool, by token, by bundle, a day: the merged tree measures total 49409 B; the ceiling 49293 → 49633 (the margin main carried). 2026-12-31: #1576 — feat(service): the ledger of the answers' bytes — by tool, by token, by bundle, a day: the merged tree measures output 19809 B; the ceiling 19660 → 20410 (measured plus 3 %, to the
	"memory+tasks":   {66620, 7050, 32120, 23750, 1970}, // 2027-01-01: fix(mcp): an error answer is within the byte budget, and a bundle and a section take their bound in the schemas — every tool that takes a bundle bounds it as a slug, at most 100 characters, and a section is at most 4096: this tree measures input schemas 31179 B; descriptions 6829 B, output schemas 23497 B, annotations 1906 B and the total 66362 B under theirs; the input's 30820 → 32120 (measured plus 3 %, to the next ten). 2026-12-31: chore: merge main — memory_diff beside memory_edit's `items`: the merged tree measures total 64672 B, 1443 B more than main's 63229 B, the memory_diff entry; descriptions 6840 B; input schemas 29920 B; output schemas 23055 B; annotations 1906 B; the ceiling 65130 → 66620, the descriptions' 6800 → 7050, the input's 30170 → 30820, the output's 23330 → 23750, the annotations' 1900 → 1970 (measured plus 3 %, to the next ten). 2026-12-31: feat(mcp): memory_diff answers the changed sections of two versions of a concept: this tree measures total 62450 B, 61240 → 64330; descriptions 6807 B, 6800 → 7020; input 27970 B, 27450 → 28810; output 22816 B, 22580 → 23510; annotations 1906 B, 1900 → 1970; the ceiling moved where it was passed ( keep theirs) (measured plus 3 %, to the next ten).  2026-12-31: chore: merge main — memory_digest (#1590) beside memory_read (#1580): the merged tree measures total 61007 B, 1560 B more than main's 59447 B, the memory_digest entry; of the descriptions 6590 → 6800; of the annotations 1830 → 1900; the total, the input and the output keep their ceilings (measured plus 3 %, to the next ten).  2026-12-31: #1580 — feat(mcp): memory_read answers the passage of each named document that best meets a question, over `main` with `memory_start` (#1587): the merged tree measures total 59447 B, 1875 B more than main's 57572 B, the memory_read entry; the ceiling 59300 → 61240; of the descriptions 6155 → 6395, the ceiling 6340 → 6590; of the input schemas 26647 B, the ceiling 25790 → 27450; of the output schemas 21368 → 21918, the ceiling 22010 → 22580; of the annotations 1711 → 1776, the ceiling 1770 → 1830 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_start answers a session's start in one call: this tree measures total 57572 B, the memory_start entry; the ceiling 55910 → 59300; descriptions 6155 B, 6100 → 6340; output 21368 B, 19290 → 22010; annotations 1711 B, 1700 → 1770 (measured plus 3 %, to the next ten).  2026-12-31: feat(mcp): memory_map answers a bundle's folders in one page: this tree measures total 54281 B, 891 B more, the memory_map entry; the ceiling 53440 → 55910; of the descriptions 5830 → 6100, of the annotations 1630 → 1700 (measured plus 3 %, to the next ten). 2026-12-31: #1567 — feat(mcp): task_list takes fields and answers the board's counts, task_claim with context : the merged tree measures total 53390 B; the ceiling 52611 → 53440 (the margin main carried). 2026-12-31: #1567 — feat(mcp): task_list takes fields and answers the board's counts, task_claim with context : the merged tree measures output 18724 B; the ceiling 18660 → 19290 (measured plus 3 %, t
	groupCore:        {26890, 1730, 14070, 9790, 460},   // 2026-12-31: chore: merge main — memory_diff beside memory_edit's `items`: the core lists memory_diff not and keeps main's ceilings — this tree measures total 26101 B, descriptions 1672 B, input schemas 13658 B, output schemas 9503 B, annotations 441 B, each under the ceiling main carried (2026-12-31). 2026-12-31: feat(mcp): unchanged — the same token reading the same version again gets the marker, not the file: this tree measures total 23879 B; the ceiling 23672 → 23914 (the margin main carried). 2026-12-31: #1568 — feat(mcp): a path_prefix that matches nothing answers near_prefixes: the merged tree measures total 23637 B; the ceiling 23520 → 23672 (the margin main carried). 2026-12-31: #1577 — feat(mcp): memory_get reads a folder as a stream: a prefix and a cursor, whole files to th: the merged tree measures input 11534 B; the ceiling 11280 → 11890 (measured plus 3 %, to
}

// everyTool is every tool, registered or waiting for the service: the cap
// holds for the ones that will register too — the built-ins', then the
// plugins' through the registry.
func everyTool() []*gomcp.Tool {
	return append([]*gomcp.Tool{searchTool, contextTool, readTool, getTool, fileTool, linksTool, listTool, mapTool, putTool, attachTool, deprecateTool, moveTool, mergeTool, restoreTool, whoamiTool, editTool, changesTool, digestTool, diffTool,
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
		healthTool:  {"okf_lint", "dry-run changes nothing"},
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
		mapTool:       "To learn a bundle's layout",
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
	assert.False(t, healthTool.Annotations.ReadOnlyHint, "memory_health writes on fix: apply: not read-only")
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

// The schema names the bounds of the excluded paths and the source as the service holds them — MaxFilterPrefixes,
// MaxFilterRunes — and its bytes are kept (TestCatalogKeptBytes): a bound is the service's alone, and the schema
// follows it when it moves. memory_context and memory_deprecate take memory_search's properties.
func TestTheCatalogNamesTheServicesFilterBounds(t *testing.T) {
	var schema map[string]any
	require.NoError(t, json.Unmarshal([]byte(searchSchema), &schema))
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "the schema's properties")
	number := func(m map[string]any, key string) int {
		t.Helper()
		n, ok := m[key].(float64)
		require.True(t, ok, "%s is named", key)
		return int(n)
	}
	exclude, ok := properties["exclude_path_prefixes"].(map[string]any)
	require.True(t, ok, "exclude_path_prefixes is a property")
	items, ok := exclude["items"].(map[string]any)
	require.True(t, ok, "an excluded path has its own schema")
	source, ok := properties["source"].(map[string]any)
	require.True(t, ok, "source is a property")
	assert.Equal(t, service.MaxFilterPrefixes, number(exclude, "maxItems"), "how many excluded paths are taken")
	assert.Equal(t, service.MaxFilterRunes, number(items, "maxLength"), "an excluded path's bound, in characters")
	assert.Equal(t, service.MaxFilterRunes, number(source, "maxLength"), "the source's bound, in characters")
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
		readTool.Name:       {keyBundle: "search's hit or memory_whoami names it"},
	}
	table := map[string][2]string{
		toolMemorySearch:    {"include_deprecated", ""},      // a query, or several in one call: the schema says one or the other (anyOf), as task_list says bundle or assignee
		toolMemoryContext:   {"include_deprecated", "query"}, // the search's choosing arguments, mirrored
		toolMemoryRead:      {"", "bundle paths query"},      // the bundle is described, as memory_get's is; the documents, the question and the passage's bytes are one shape
		toolMemoryGet:       {keyPath, keyBundle},            // the bundle is described; a document, or several: paths stands for path, so path is the handler's to require
		toolFile:            {hintBundlePath, "bundle path"}, // an asset by its path; a concept's path is memory_get's
		toolMemoryLinks:     {hintBundlePath, hintBundlePath},
		toolMemoryList:      {"bundle include_deprecated", keyBundle},
		toolMemoryMap:       {keyBundle, keyBundle}, // the layout of one bundle, two levels down: the depth is the tool's own
		toolMemoryChanges:   {"", ""},
		toolMemoryDigest:    {"", ""}, // the openings and the limit are described, none required: bundle narrows, as memory_changes takes it
		toolMemoryDiff:      {"", ""}, // bundle, path, from, to and the cursor carry their descriptions: what each defaults to and what a version not kept answers
		toolMemoryWhoami:    {"", ""},
		toolMemoryEdit:      {hintBundlePath, keyBundle},      // a section's operation or a frontmatter key's: section is the handler's to require when the call names no operation; a path is the single form's alone — an item of items carries its own
		toolMemoryStore:     {"bundle items path", keyBundle}, // a concept, or a list of them: one shape or the other
		toolAttach:          {keyBundle, keyBundle},           // a URL or a path, each described; the two together is the handler's refusal
		toolMemoryDeprecate: {hintBundlePath, keyBundle},      // one concept — path — or a filter: the two forms are the handler's to tell apart, so the schema requires the bundle alone
		toolMemoryMove:      {"bundle path to", "bundle path to"},
		toolMemoryMerge:     {"bundle drop keep", keyBundle}, // one pair — keep and drop — or a batch: the two shapes are the schema's to tell apart, so the bundle is required alone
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
	assert.Equal(t, 33, undescribed, "the parameters without a description") // 17 + task_note's bundle and path + memory_store's items + memory_attach's bundle + memory_links' bundle and path + memory_restore's bundle and path + memory_context's include_deprecated + memory_move's bundle, path and to + memory_merge's bundle, keep and drop + memory_file's bundle and path, one fewer: task_list's bundle is described, one fewer again: memory_get's bundle is described, one more: memory_map's bundle, none more: memory_read's bundle is described
	assert.Equal(t, 17, withBundle, "the tools that require bundle")         // 9 + task_note + memory_attach + memory_links + memory_restore + memory_move + memory_merge + memory_file + memory_map + memory_read, task_list requiring bundle or assignee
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
