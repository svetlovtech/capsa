package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/sdk"
	"github.com/svetlovtech/capsa/sdk/sdctest"
)

// TestBuiltInsConform is the core's run of the conformance suite (docs/plugins-contract.md §3): the
// identity and the rules are read over the registry as it stands — checks 1 and 2 — and every
// registered extension goes through the rest against the suite's fake Host: checks 2–6 and 9. The
// checks 7 and 8 are the doors' own tests. In this package's binary nothing attaches an extension — the
// registry is a leaf, and the composition root attaches the tasks' — so the suite's fake is registered
// beside the core's entry, and goes through the whole of it.
func TestBuiltInsConform(t *testing.T) {
	ext := &sdctest.Extension{}
	require.NoError(t, Register(Info{ID: "sdctest", Title: "The suite's plugin", Default: true, Section: "/"}, ext))
	t.Cleanup(func() { Unregister("sdctest") })

	// 1. The identity: an id is lower case and unique; a group is owned by one plugin; a section is a path.
	ids, groups := map[string]bool{}, map[string]bool{}
	for _, e := range All {
		require.NotEmpty(t, e.ID)
		require.Equal(t, strings.ToLower(e.ID), e.ID, "%s is not a lower-case id", e.ID)
		require.False(t, ids[e.ID], "%q is registered twice", e.ID)
		ids[e.ID] = true
		if e.Group != "" {
			require.False(t, groups[e.Group], "two plugins own the group %s", e.Group)
			groups[e.Group] = true
		}
		require.True(t, strings.HasPrefix(e.Section, "/"), "the section of %s is not a path", e.ID)
	}
	// 2. No two plugins bring one type, over every registered extension's rules.
	for i, r := range Rules() {
		for _, other := range Rules()[i+1:] {
			require.NotEqual(t, r.Type, other.Type, "two plugins bring the type %s", r.Type)
		}
	}
	// 2–6 and 9, against the fake Host.
	sdctest.Conform(t, ext)
	require.Len(t, Rules(), 1, "the fake's one rule is the registry's: in this package's binary nothing attaches the tasks'")
	var _ sdk.Extension = ext
}
