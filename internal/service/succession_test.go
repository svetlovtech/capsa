package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// successionFake is the walk's source in a test: a concept by its path, one the caller is not given by its
// presence in hidden; a path absent from nodes is one the base no longer holds.
type successionFake struct {
	nodes  map[string]*successionNode
	hidden map[string]bool
	reads  int
}

func (f *successionFake) node(_ context.Context, p string) (*successionNode, error) {
	f.reads++
	switch {
	case f.hidden[p]:
		return nil, errSuccessionRestricted
	case f.nodes[p] == nil:
		return nil, store.ErrNotFound
	}
	return f.nodes[p], nil
}

// deprecated makes a deprecated concept at p that names by — and, over its versions, everything in named, the
// newest first.
func deprecated(p, by string, named ...string) *successionNode {
	return &successionNode{path: p, status: okf.StatusDeprecated, version: 2, by: by, named: named}
}

// current makes a concept at p that replaces what names it.
func current(p string) *successionNode {
	return &successionNode{path: p, status: okf.StatusStable, version: 3}
}

// line makes a chain of n deprecated concepts, c0 naming c1 and so on, ending in the current concept "rule".
func line(n int) map[string]*successionNode {
	nodes := map[string]*successionNode{"rule": current("rule")}
	for i := range n {
		next := "rule"
		if i < n-1 {
			next = fmt.Sprintf("c%d", i+1)
		}
		nodes[fmt.Sprintf("c%d", i)] = deprecated(fmt.Sprintf("c%d", i), "/"+next+".md")
	}
	return nodes
}

func TestSuccessionWalk(t *testing.T) {
	relative := deprecated("old/name", "renamed.md")
	relative.dir = "old"
	competing := map[string]*successionNode{
		"old": deprecated("old", "/c.md", "/c.md", "/b.md"), "b": current("b"), "c": current("c"),
	}
	cases := []struct {
		name      string
		start     string
		nodes     map[string]*successionNode
		hidden    map[string]bool
		want      *Succession
		notNamed  []string
		wantReads int
	}{
		{name: "an old name leads to the current rule in two steps", start: "a",
			nodes: map[string]*successionNode{"a": deprecated("a", "/b.md"), "b": deprecated("b", "/c.md"), "c": current("c")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 2, To: "b"},
				{Path: "b", Status: "deprecated", Version: 2, To: "c"},
			}, Successor: &SuccessionConcept{Path: "c", Status: "stable", Version: 3}},
			wantReads: 3},
		{name: "two competing replacements name no successor and list both ways", start: "old", nodes: competing,
			want: &Succession{Path: "old", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
				Ways: []SuccessionConcept{{Path: "c", Status: "stable", Version: 3}, {Path: "b", Status: "stable", Version: 3}}},
			wantReads: 3},
		{name: "a naming over the versions that the base no longer holds is no second way", start: "old",
			nodes: map[string]*successionNode{"old": deprecated("old", "/c.md", "/c.md", "/gone.md"), "c": current("c")},
			want: &Succession{Path: "old", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "old", Status: "deprecated", Version: 2, To: "c"},
			}, Successor: &SuccessionConcept{Path: "c", Status: "stable", Version: 3}},
			wantReads: 3},
		{name: "a second way the caller is not given is counted and never named", start: "old",
			nodes:  map[string]*successionNode{"old": deprecated("old", "/c.md", "/c.md", "/hidden-way.md"), "c": current("c")},
			hidden: map[string]bool{"hidden-way": true},
			want: &Succession{Path: "old", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
				Ways: []SuccessionConcept{{Path: "c", Status: "stable", Version: 3}}},
			notNamed:  []string{"hidden-way"},
			wantReads: 3},
		{name: "a name written without a leading slash resolves from the concept's directory", start: "old/name",
			nodes: map[string]*successionNode{"old/name": relative, "old/renamed": current("old/renamed")},
			want: &Succession{Path: "old/name", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "old/name", Status: "deprecated", Version: 2, To: "old/renamed"},
			}, Successor: &SuccessionConcept{Path: "old/renamed", Status: "stable", Version: 3}},
			wantReads: 2},
		{name: "a target the caller is not given ends the walk, and nothing of it is named", start: "a",
			nodes:     map[string]*successionNode{"a": deprecated("a", "/hidden.md"), "hidden": deprecated("hidden", "/rule.md")},
			hidden:    map[string]bool{"hidden": true},
			want:      &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopRestricted},
			notNamed:  []string{"hidden"},
			wantReads: 2},
		{name: "a chain that closes on a concept already met is a cycle", start: "a",
			nodes: map[string]*successionNode{"a": deprecated("a", "/b.md"), "b": deprecated("b", "/c.md"), "c": deprecated("c", "/a.md")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 2, To: "b"},
				{Path: "b", Status: "deprecated", Version: 2, To: "c"},
				{Path: "c", Status: "deprecated", Version: 2, To: "a"},
			}, Stop: SuccessionStopCycle},
			wantReads: 4},
		{name: "a self-reference is a cycle of one", start: "a",
			nodes: map[string]*successionNode{"a": deprecated("a", "/a.md")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 2, To: "a"},
			}, Stop: SuccessionStopCycle},
			wantReads: 2},
		{name: "a target the base no longer holds is missing", start: "a",
			nodes: map[string]*successionNode{"a": deprecated("a", "/gone.md")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 2, To: "gone"},
			}, Stop: SuccessionStopMissing},
			wantReads: 2},
		{name: "a deprecated concept that names nothing stops there", start: "a",
			nodes:     map[string]*successionNode{"a": deprecated("a", "")},
			want:      &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopNone},
			wantReads: 1},
		{name: "a name outside the bundle names nothing", start: "a",
			nodes:     map[string]*successionNode{"a": deprecated("a", "https://example.com/rule.md")},
			want:      &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopNone},
			wantReads: 1},
		{name: "a chain of twelve is walked eight steps and then is unbounded", start: "c0", nodes: line(12),
			want: &Succession{Path: "c0", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "c0", Status: "deprecated", Version: 2, To: "c1"},
				{Path: "c1", Status: "deprecated", Version: 2, To: "c2"},
				{Path: "c2", Status: "deprecated", Version: 2, To: "c3"},
				{Path: "c3", Status: "deprecated", Version: 2, To: "c4"},
				{Path: "c4", Status: "deprecated", Version: 2, To: "c5"},
				{Path: "c5", Status: "deprecated", Version: 2, To: "c6"},
				{Path: "c6", Status: "deprecated", Version: 2, To: "c7"},
				{Path: "c7", Status: "deprecated", Version: 2, To: "c8"},
			}, Stop: SuccessionStopUnbounded},
			wantReads: 9},
		{name: "a current concept gains nothing", start: "rule", nodes: map[string]*successionNode{"rule": current("rule")},
			want:      &Succession{Path: "rule", Status: "stable", Version: 3, Steps: []SuccessionStep{}, Stop: SuccessionStopCurrent},
			wantReads: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &successionFake{nodes: tc.nodes, hidden: tc.hidden}
			got, err := walkSuccession(context.Background(), src, tc.start)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantReads, src.reads, "concepts read")
			assertNothingNamed(t, got, tc.notNamed...)
		})
	}
}

func TestSuccessionNamesThirtyOtherSuccessors(t *testing.T) {
	// The first concept names the second, and over its versions thirty more that still exist: the current
	// naming and the thirty are thirty-one reads after the first — under the bound of thirty-two, so the walk
	// reads them, finds two ways and stops.
	for _, others := range []struct {
		count     int
		stop      string
		wantReads int
	}{
		{count: 30, stop: SuccessionStopTwoWays, wantReads: MaxSuccessionReads},
		{count: 31, stop: SuccessionStopUnbounded, wantReads: MaxSuccessionReads},
	} {
		t.Run(fmt.Sprintf("%d others", others.count), func(t *testing.T) {
			nodes := map[string]*successionNode{"b": current("b")}
			named := []string{"/b.md"}
			for i := range others.count {
				p := fmt.Sprintf("other%d", i)
				nodes[p] = current(p)
				named = append(named, "/"+p+".md")
			}
			nodes["a"] = deprecated("a", "/b.md", named...)
			src := &successionFake{nodes: nodes}
			got, err := walkSuccession(context.Background(), src, "a")
			require.NoError(t, err)
			assert.Equal(t, others.stop, got.Stop)
			assert.Nil(t, got.Successor)
			assert.Equal(t, others.wantReads, src.reads, "concepts read")
		})
	}
}

func TestSuccessionStartIsRefused(t *testing.T) {
	cases := []struct {
		name    string
		hidden  map[string]bool
		wantErr error
	}{
		{name: "a concept the base does not hold", wantErr: store.ErrNotFound},
		{name: "a concept the caller is not given", hidden: map[string]bool{"a": true}, wantErr: errSuccessionRestricted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &successionFake{nodes: map[string]*successionNode{}, hidden: tc.hidden}
			_, err := walkSuccession(context.Background(), src, "a")
			require.ErrorIs(t, err, tc.wantErr)
		})
	}
}

// assertNothingNamed checks that no string of the answer carries a path the caller is not given.
func assertNothingNamed(t *testing.T, got *Succession, paths ...string) {
	t.Helper()
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	for _, p := range paths {
		assert.NotContains(t, string(raw), p)
	}
}
