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
		"":      AllGroups,
		"tasks": {"memory", "tasks"},
		"core":  {"core"},
	} {
		got, err := ParseGroups(in)
		require.NoError(t, err, "%q", in)
		assert.Equal(t, want, got, "%q", in)
	}
	// A name is trimmed, and exact: in capitals it is no group's.
	_, err := ParseGroups(" core , CORE")
	assert.ErrorContains(t, err, `unknown tool group "CORE"`)
	got, err := ParseGroups("memory, core")
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "memory"}, got, "both are kept as written: the meet reads core within memory")
	// The service's names for a token's groups are the server's.
	assert.ElementsMatch(t, groupNames, service.TokenGroups)
	assert.Len(t, groupNames, len(AllGroups)+2) // beside the default groups: core, and literal — the one that is off by default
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
		"a token without the field sees the installation's":  {"memory,tasks", "", "memory,tasks"},
		"on every group, nothing given":                      {"", "", "consolidate,lint,memory,skills,tasks"},
		"core narrows memory to its tools":                   {"", "core", "core"},
		"core with a group":                                  {"", " core,tasks ", "core,tasks"},
		"core is within memory":                              {"", "core,memory", "memory"},
		"a group the installation leaves out is on no token": {"memory,tasks", "core,skills", "core"},
		"one both hold":                                      {"memory,tasks", "core,tasks", "core,tasks"},
		"the installation's core and the token's memory":     {"core", "memory,lint", "core"},
		"an installation of core alone":                      {"core", "", "core"},
		"every group on both sides":                          {"", "tasks,skills,lint,consolidate,memory", "consolidate,lint,memory,skills,tasks"},
	} {
		t.Run(name, func(t *testing.T) {
			server, err := ParseGroups(c.installation)
			require.NoError(t, err)
			met := normalizeGroups(server).met(list(c.token))
			assert.Equal(t, c.want, strings.Join(met, ","))
			// A set always holds memory or core: a token is never shown nothing.
			assert.True(t, met.has(GroupMemory) || met.has(GroupCore), "%v", met)
		})
	}
	// A stored list that names nothing the installation holds leaves the
	// core tools — the least a token is shown.
	assert.Equal(t, groups{GroupCore}, groups{"memory"}.met([]string{"bogus"}))
}

// A token's own tool groups narrow its catalog: the installation's groups
// met with them and with its scopes. A tool they leave out does not exist
// on the token's server; a token without the field sees what it always saw;
// the hash of memory_whoami is the token's catalog's.
func TestTokenGroupsNarrowTheCatalog(t *testing.T) {
	f := newFixture(t)
	plain, lean, err := f.svc.CreateTokenWithGroups(t.Context(), "test", "lean", []string{store.ScopeRead, store.ScopeWrite}, nil, []string{"core", "tasks"})
	require.NoError(t, err)
	assert.Equal(t, []string{"core", "tasks"}, lean.ToolGroups)
	core := []string{"memory_search", "memory_get", "memory_edit", "memory_store"}
	tasks := []string{"task_list", "task_claim", "task_create", "task_update", "task_note"}
	e := f.endpoint(t, plain)
	assert.Equal(t, slices.Concat(core, tasks, []string{"memory_whoami"}), mustNames(t, e), "the core tools, the tasks, memory_whoami last")
	// A tool the token's groups leave out is an unknown tool on its server.
	for _, tool := range []string{"memory_list", "memory_changes", "memory_remember", "memory_inbox", "okf_lint", "skill_get"} {
		status, unknown := e.rpc("tools/call", `{"name":"`+tool+`","arguments":{}}`)
		assert.Equal(t, http.StatusBadRequest, status, tool)
		assert.Equal(t, -32602, unknown.Error.Code, tool)
		assert.Contains(t, unknown.Error.Message, "unknown tool", tool)
	}
	assert.Equal(t, "lean", e.must("memory_whoami", `{}`)["name"], "the tool that is every token's answers")

	// The scopes still take their tools away: a read token given core is
	// shown three tools, and a write is refused by its scope — not by a group.
	readPlain, _, err := f.svc.CreateTokenWithGroups(t.Context(), "test", "reader-lean", []string{store.ScopeRead}, nil, []string{"core"})
	require.NoError(t, err)
	reader := f.endpoint(t, readPlain)
	assert.Equal(t, []string{"memory_search", "memory_get", "memory_whoami"}, mustNames(t, reader))
	assert.Contains(t, reader.fails("memory_store", `{"bundle":"ops","path":"x","content":"c"}`), `this token (reader-lean) has no "write" scope`)

	// A token without the field sees the installation's: twenty-one tools,
	// as before the token carried a group.
	assert.Len(t, mustNames(t, f.endpoint(t, f.plain["admin"])), 21)

	// The installation's groups are met with the token's: a group the
	// installation leaves out is on no token's listing.
	srv := New(f.svc, Options{Version: "test", Groups: []string{"memory", "tasks"}})
	assert.Equal(t, slices.Concat(core, tasks, []string{"memory_whoami"}), mustNames(t, f.served(t, srv, plain)))
	skillsPlain, _, err := f.svc.CreateTokenWithGroups(t.Context(), "test", "skills-lean", []string{store.ScopeRead, store.ScopeWrite, store.ScopeSkills}, nil, []string{"core", "skills"})
	require.NoError(t, err)
	assert.Equal(t, slices.Concat(core, []string{"memory_whoami"}), mustNames(t, f.served(t, srv, skillsPlain)), "the installation holds no skills: core alone is left")

	// The hash is of the token's catalog: another catalog, another hash.
	whoami := func(token string) string {
		return f.served(t, srv, token).must("memory_whoami", `{}`)["catalog_hash"].(string)
	}
	assert.NotEqual(t, whoami(f.plain["admin"]), whoami(plain), "a token given core,tasks is shown another catalog")
	assert.Equal(t, whoami(plain), whoami(plain), "one token, one catalog, one hash")
	assert.NotEqual(t, whoami(plain), whoami(skillsPlain))
}
