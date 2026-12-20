package mcp

import (
	"context"
	"testing"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/sdk"
)

// The seam of the tools' table: an extension's rows join the table through registerTools' last
// argument, after the built-ins', and follow the group they stand under — listed where the
// token's catalog holds the group, and where it does not (a plugin off) not registered at all,
// which is to the SDK an unknown tool (-32602: the door's test of a plugin off pins it). The
// built-ins' rows are the same as before the seam: the catalog of a token is unchanged while no
// extension stands (serverFor hands nil), which TestCatalogRatchet and the kept bytes hold.

const fakeGroup = "fake"

type fakePingOut struct {
	OK bool `json:"ok" jsonschema:"ok is true when the tool answered"`
}

// fakeTools is a plugin of the tests that gives one tool.
type fakeTools struct{}

func (fakeTools) Rules() []sdk.TypeRule { return nil }

func (fakeTools) Tools() []ToolLine {
	return []ToolLine{Gated(&gomcp.Tool{Name: "fake_ping", Description: "Answers ok."}, fakeGroup, ScopeRead,
		func(context.Context, *gomcp.CallToolRequest, struct{}) (*gomcp.CallToolResult, fakePingOut, error) {
			return nil, fakePingOut{OK: true}, nil
		})}
}

func TestAnExtensionsRowsJoinTheTableThroughTheSeam(t *testing.T) {
	s := &Server{}
	ext := fakeTools{}.Tools()
	on := groups{GroupMemory, GroupTasks, GroupLint, fakeGroup}
	off := groups{GroupMemory, GroupTasks, GroupLint}

	listed, _, _ := s.registerTools(gomcp.NewServer(&gomcp.Implementation{Name: "capsa"}, nil), scRead, on, ext)
	builtIn, _, _ := s.registerTools(gomcp.NewServer(&gomcp.Implementation{Name: "capsa"}, nil), scRead, on, nil)
	require.Equal(t, append(builtIn[:len(builtIn)-1:len(builtIn)-1], "fake_ping"), listed[:len(listed)-1],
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
