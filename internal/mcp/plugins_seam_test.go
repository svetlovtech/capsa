package mcp

import (
	"context"
	"slices"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/sdk"
)

// The seam of the tools' table: an extension's rows join the table through registerTools' last
// argument, after the built-ins', and follow the group they stand under — listed where the
// token's catalog holds the group, and where it does not (a plugin off) not registered at all,
// which is to the SDK an unknown tool (-32602: the door's test of a plugin off pins it). The
// built-ins' rows are the same as before the seam: the catalog of a token is unchanged while no
// extension is registered (serverFor hands the registry's rows, none), which TestCatalogRatchet and
// the kept bytes hold.

const fakeGroup = "fake"

type fakePingOut struct {
	OK bool `json:"ok" jsonschema:"ok is true when the tool answered"`
}

// fakeTools is a plugin of the tests that gives one tool.
type fakeTools struct{}

func (fakeTools) Rules() []sdk.TypeRule { return nil }

func (fakeTools) Tools(Door) []ToolLine {
	return []ToolLine{Gated(&gomcp.Tool{Name: "fake_ping", Description: "Answers ok."}, fakeGroup, ScopeRead,
		func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, fakePingOut, error) {
			return nil, fakePingOut{OK: true}, nil
		})}
}

func TestAnExtensionsRowsJoinTheTableThroughTheSeam(t *testing.T) {
	s := &Server{}
	ext := fakeTools{}.Tools(nil)
	on := groups{groupMemory, GroupTasks, groupLint, fakeGroup}
	off := groups{groupMemory, GroupTasks, groupLint}

	listed, _, _ := s.registerTools(gomcp.NewServer(&gomcp.Implementation{Name: "capsa"}, nil), scRead, on, ext)
	builtIn, _, _ := s.registerTools(gomcp.NewServer(&gomcp.Implementation{Name: "capsa"}, nil), scRead, on, nil)
	// A listing closes on memory_whoami and memory_start: an extension's row stands before the two.
	require.Equal(t, []string{toolMemoryWhoami, toolMemoryStart}, listed[len(listed)-2:], "whoami, then start, close a listing")
	require.Equal(t, append(builtIn[:len(builtIn)-2:len(builtIn)-2], "fake_ping"), listed[:len(listed)-2],
		"the extension's row stands after the built-ins' rows and before memory_whoami")
	assert.Equal(t, builtIn[len(builtIn)-1], listed[len(listed)-1], "memory_whoami is still last")

	notListed, skipped, _ := s.registerTools(gomcp.NewServer(&gomcp.Implementation{Name: "capsa"}, nil), scRead, off, ext)
	assert.NotContains(t, notListed, "fake_ping", "a group the catalog does not hold registers none of its rows")
	assert.NotContains(t, skipped, "fake_ping", "and it is not a tool the scopes leave out: it is unknown")

	// A write scope on a read token: the row is skipped like a built-in's, naming the scope it needs.
	write := []ToolLine{Gated(&gomcp.Tool{Name: "fake_write", Description: "Writes."}, fakeGroup, ScopeWrite,
		func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, fakePingOut, error) {
			return nil, fakePingOut{}, nil
		})}
	_, skipped, _ = s.registerTools(gomcp.NewServer(&gomcp.Implementation{Name: "capsa"}, nil), scRead, on, write)
	assert.Equal(t, "write", skipped["fake_write"])
	assert.Equal(t, "write", skipped["memory_store"], "as a built-in's write row is on the same token")
}

// The production path: a registered extension that gives a group is in the catalog by the registry — its
// rows are collected from the registry's entries whose plugin is on, and gated by the group and the scope
// as a built-in's. Listed and called with the plugin on and the group in the installation's; an unknown
// tool (-32602) with the plugin off, with the group left out of CAPSA_TOOLS, and for a token that does not
// carry it; the built-ins' catalog stands as it was. A registered plugin's group is a group the lists
// accept — CAPSA_TOOLS and a token's own.
func TestARegisteredExtensionSToolsJoinTheCatalog(t *testing.T) {
	info := plugin.Info{ID: "fake", Title: "Fake", Summary: "a plugin of the tests", Group: fakeGroup, Section: "/fake"}
	require.NoError(t, plugin.Register(info, fakeTools{}))
	t.Cleanup(func() { require.True(t, plugin.Unregister(info.ID)) })

	f := newFixture(t)
	_, err := parseGroups(fakeGroup)
	require.NoError(t, err, "a registered plugin's group is a group CAPSA_TOOLS names")
	_, err = f.svc.SetPlugin(t.Context(), "admin:ada", info.ID, true)
	require.NoError(t, err)
	with := func(groups ...string) *endpoint {
		return &endpoint{t: t, url: served(t, New(f.svc, &Options{Version: testVersion, Groups: groups, Wake: f.wake})), token: f.plain[tokenAdmin]}
	}
	plain, ticketer := with(groupMemory), with(groupMemory, fakeGroup)

	before, names := mustNames(t, plain), mustNames(t, ticketer)
	assert.Equal(t, append(slices.Clone(before[:len(before)-2]), "fake_ping"), names[:len(names)-2],
		"the extension's row after the built-ins' and before memory_whoami")
	assert.Equal(t, before[len(before)-1], names[len(names)-1], "memory_whoami is still last")
	assert.Equal(t, true, ticketer.must("fake_ping", `{}`)["ok"], "the tool answers")

	// A token that does not carry the group: its catalog is met without it, and the tool is unknown.
	plain2, _, err := f.svc.Tokens().CreateTokenWithGroups(t.Context(), testCompany, "core-only", []string{store.ScopeRead}, nil, []string{groupCore})
	require.NoError(t, err)
	coreOnly := &endpoint{t: t, url: ticketer.url, token: plain2}
	assert.NotContains(t, mustNames(t, coreOnly), "fake_ping", "a token without the group is shown none of it")
	_, unknown := coreOnly.rpc("tools/call", `{"name":"fake_ping","arguments":{}}`)
	assert.Equal(t, -32602, unknown.Error.Code)

	// The group left out of the installation's list: an unknown tool, as a built-in's is.
	_, unknown = plain.rpc("tools/call", `{"name":"fake_ping","arguments":{}}`)
	assert.Equal(t, -32602, unknown.Error.Code)
	assert.Contains(t, unknown.Error.Message, "unknown tool")

	// The plugin off: gone from the catalog it stood in, and back when on again.
	_, err = f.svc.SetPlugin(t.Context(), "admin:ada", info.ID, false)
	require.NoError(t, err)
	assert.Equal(t, before, mustNames(t, ticketer), "the plugin off leaves the catalog as the group's absence does")
	_, unknown = ticketer.rpc("tools/call", `{"name":"fake_ping","arguments":{}}`)
	assert.Equal(t, -32602, unknown.Error.Code)
	_, err = f.svc.SetPlugin(t.Context(), "admin:ada", info.ID, true)
	require.NoError(t, err)
	assert.Equal(t, names, mustNames(t, ticketer), "on again, the tools are back")
}

// The rows answer to the set the catalog's key is made of, and to nothing else: one read of the plugins'
// state stands behind both. The function reads no registry again — a plugin's state is in the set or it is
// not, and the same set gates the rows.
func TestTheExtensionsRowsAnswerToTheCatalogSKey(t *testing.T) {
	info := plugin.Info{ID: "fake", Title: "Fake", Summary: "a plugin of the tests", Group: fakeGroup, Section: "/fake"}
	require.NoError(t, plugin.Register(info, fakeTools{}))
	t.Cleanup(func() { require.True(t, plugin.Unregister(info.ID)) })

	s := &Server{}
	with := s.extensionLines(groups{groupMemory, fakeGroup})
	require.Len(t, with, 1, "the set that names the group holds the plugin's row")
	require.Equal(t, "fake_ping", with[0].tool.Name)
	require.Empty(t, s.extensionLines(groups{groupMemory}), "a set without the group holds none of it")
}
