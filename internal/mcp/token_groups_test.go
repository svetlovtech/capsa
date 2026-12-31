package mcp

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// A group list holds `core` beside the five groups: memory is always on
// unless the list narrows it to core, and core is within memory.
func TestParseGroupsHoldsCore(t *testing.T) {
	for in, want := range map[string][]string{
		"":         AllGroups,
		GroupTasks: {groupMemory, GroupTasks},
		groupCore:  {groupCore},
	} {
		got, err := parseGroups(in)
		require.NoError(t, err, "%q", in)
		assert.Equal(t, want, got, "%q", in)
	}
	// A name is trimmed, and exact: in capitals it is no group's.
	_, err := parseGroups(" core , CORE")
	require.ErrorContains(t, err, `unknown tool group "CORE"`)
	got, err := parseGroups("memory, core")
	require.NoError(t, err)
	assert.Equal(t, []string{groupCore, groupMemory}, got, "both are kept as written: the meet reads core within memory")
	// The service's names for a token's groups are the server's.
	assert.ElementsMatch(t, groupNames, service.TokenGroups())
	assert.Len(t, groupNames, len(AllGroups)+2) // beside the default groups: core, and literal — the one that is off by default
}

// A configuration built by hand is never normalized, so the service applies the server's rule itself —
// it cannot import this package, which imports the service. List by list: the groups ToolGroups names
// are the groups normalizeGroups has on, in the order of TokenGroups, which is not a parsed list's.
func TestServiceNamesTheGroupsTheServerHasOn(t *testing.T) {
	rank := func(name string) int { return slices.Index(service.TokenGroups(), name) }
	for _, list := range [][]string{{GroupTasks}, {GroupLiteral}, {groupCore}, {groupCore, GroupTasks}, nil} {
		svc := service.New(nil, nil, nil, service.Config{Tools: list})
		named := svc.Tokens().ToolGroups()
		assert.ElementsMatch(t, normalizeGroups(list), named, "%v", list)
		assert.True(t, slices.IsSortedFunc(named, func(a, b string) int { return rank(a) - rank(b) }),
			"%v: in the order of TokenGroups", list)
	}
}

// The catalog a token sees is the installation's groups met with the
// token's own. The meet, list by list — what each side holds, and what the
// token is shown.
func TestGroupsMet(t *testing.T) {
	list := func(s string) []string {
		var out []string
		for name := range strings.SplitSeq(s, ",") {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, name)
			}
		}
		return out
	}
	for name, c := range map[string]struct{ installation, token, want string }{
		"a token without the field sees the installation's":  {groupsMemoryTasks, "", groupsMemoryTasks},
		"on every group, nothing given":                      {"", "", "lint,memory,tasks"},
		"core narrows memory to its tools":                   {"", groupCore, groupCore},
		"core with a group":                                  {"", " core,tasks ", groupsCoreTasks},
		"core is within memory":                              {"", "core,memory", groupMemory},
		"a group the installation leaves out is on no token": {groupsMemoryTasks, "core,literal", groupCore},
		"one both hold":                                      {groupsMemoryTasks, groupsCoreTasks, groupsCoreTasks},
		"the installation's core and the token's memory":     {groupCore, "memory,lint", groupCore},
		"an installation of core alone":                      {groupCore, "", groupCore},
		"every group on both sides":                          {"", "tasks,lint,memory", "lint,memory,tasks"},
	} {
		t.Run(name, func(t *testing.T) {
			server, err := parseGroups(c.installation)
			require.NoError(t, err)
			met := normalizeGroups(server).met(list(c.token))
			assert.Equal(t, c.want, strings.Join(met, ","))
			// A set always holds memory or core: a token is never shown nothing.
			assert.True(t, met.has(groupMemory) || met.has(groupCore), "%v", met)
		})
	}
	// A stored list that names nothing the installation holds leaves the
	// core tools — the least a token is shown.
	assert.Equal(t, groups{groupCore}, groups{groupMemory}.met([]string{"bogus"}))
}

// A token's own tool groups narrow its catalog: the installation's groups
// met with them and with its scopes. A tool they leave out does not exist
// on the token's server; a token without the field sees what it always saw;
// the hash of memory_whoami is the token's catalog's.
func TestTokenGroupsNarrowTheCatalog(t *testing.T) {
	f := newFixture(t)
	plain, lean, err := f.svc.Tokens().CreateTokenWithGroups(t.Context(), testCompany, "lean", []string{store.ScopeRead, store.ScopeWrite}, nil, []string{groupCore, GroupTasks})
	require.NoError(t, err)
	assert.Equal(t, []string{groupCore, GroupTasks}, lean.ToolGroups)
	core := []string{toolMemorySearch, toolMemoryGet, toolMemoryLinks, toolMemoryEdit, toolMemoryStore}
	tasks := []string{toolTaskList, toolTaskClaim, toolTaskCreate, toolTaskUpdate, toolTaskNote}
	e := f.endpoint(t, plain)
	assert.Equal(t, slices.Concat(core, tasks, []string{toolMemoryWhoami}), mustNames(t, e), "the core tools, the tasks, memory_whoami last")
	// A tool the token's groups leave out is an unknown tool on its server.
	for _, tool := range []string{toolMemoryList, toolMemoryChanges, toolOKFLint, toolMemoryHealth} {
		status, unknown := e.rpc("tools/call", `{"name":"`+tool+`","arguments":{}}`)
		assert.Equal(t, http.StatusBadRequest, status, tool)
		assert.Equal(t, -32602, unknown.Error.Code, tool)
		assert.Contains(t, unknown.Error.Message, "unknown tool", tool)
	}
	assert.Equal(t, "lean", e.must(toolMemoryWhoami, `{}`)[keyName], "the tool that is every token's answers")

	// The scopes still take their tools away: a read token given core is
	// shown three tools, and a write is refused by its scope — not by a group.
	readPlain, _, err := f.svc.Tokens().CreateTokenWithGroups(t.Context(), testCompany, "reader-lean", []string{store.ScopeRead}, nil, []string{groupCore})
	require.NoError(t, err)
	reader := f.endpoint(t, readPlain)
	assert.Equal(t, []string{toolMemorySearch, toolMemoryGet, toolMemoryLinks, toolMemoryWhoami}, mustNames(t, reader))
	assert.Contains(t, reader.fails(toolMemoryStore, `{"bundle":"ops","path":"x","content":"c"}`), `this token (reader-lean) has no "write" scope`)

	// A token without the field sees the installation's: twenty-seven tools.
	assert.Len(t, mustNames(t, f.endpoint(t, f.plain[tokenAdmin])), 27)

	// The installation's groups are met with the token's: a group the
	// installation leaves out is on no token's listing.
	srv := New(f.svc, &Options{Version: testVersion, Groups: []string{groupMemory, GroupTasks}})
	assert.Equal(t, slices.Concat(core, tasks, []string{toolMemoryWhoami}), mustNames(t, f.served(t, srv, plain)))
	literalPlain, _, err := f.svc.Tokens().CreateTokenWithGroups(t.Context(), testCompany, "literal-lean", []string{store.ScopeRead, store.ScopeWrite}, nil, []string{groupCore, "literal"})
	require.NoError(t, err)
	assert.Equal(t, slices.Concat(core, []string{toolMemoryWhoami}), mustNames(t, f.served(t, srv, literalPlain)), "the installation holds no literal search: core alone is left")

	// The hash is of the token's catalog: another catalog, another hash.
	whoami := func(token string) string {
		return f.served(t, srv, token).must(toolMemoryWhoami, `{}`)["catalog_hash"].(string)
	}
	assert.NotEqual(t, whoami(f.plain[tokenAdmin]), whoami(plain), "a token given core,tasks is shown another catalog")
	first := whoami(plain)
	assert.Equal(t, first, whoami(plain), "one token, one catalog, one hash")
	assert.NotEqual(t, whoami(plain), whoami(literalPlain))
}
