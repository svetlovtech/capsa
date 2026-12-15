package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// fakeNode is a concept of the fake with what the versions below its current one named, the newest first.
type fakeNode struct {
	successionNode
	history []successionNaming
}

// successionFake is the walk's source in a test: a concept by its path, one the caller is not given by its
// presence in hidden; a path absent from nodes is one the base no longer holds. Every concept and every
// version read is counted.
type successionFake struct {
	nodes  map[string]*fakeNode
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
	return &f.nodes[p].successionNode, nil
}

func (f *successionFake) namings(_ context.Context, n *successionNode, before, limit int, reads *int) ([]successionNaming, error) {
	page := []successionNaming{}
	for _, nm := range f.nodes[n.path].history {
		if len(page) == limit {
			break
		}
		if before > 0 && nm.version >= before {
			continue
		}
		if err := takeRead(reads); err != nil {
			return nil, err
		}
		f.reads++
		page = append(page, nm)
	}
	return page, nil
}

// deprecated makes a deprecated concept at p whose current version names by, and below it a deprecated version
// for each of older — the first of them the newest — naming it. The concept stands at the version above them.
func deprecated(p, by string, older ...string) *fakeNode {
	n := &fakeNode{successionNode: successionNode{path: p, status: okf.StatusDeprecated, version: len(older) + 1, by: by}}
	for i, b := range older {
		n.history = append(n.history, successionNaming{version: n.version - 1 - i, by: b, status: okf.StatusDeprecated})
	}
	return n
}

// current makes a concept at p that replaces what names it.
func current(p string) *fakeNode {
	return &fakeNode{successionNode: successionNode{path: p, status: okf.StatusStable, version: 3, current: true}}
}

// line makes a chain of n deprecated concepts, c0 naming c1 and so on, ending in the current concept "rule".
func line(n int) map[string]*fakeNode {
	nodes := map[string]*fakeNode{"rule": current("rule")}
	for i := range n {
		next := "rule"
		if i < n-1 {
			next = fmt.Sprintf("c%d", i+1)
		}
		nodes[fmt.Sprintf("c%d", i)] = deprecated(fmt.Sprintf("c%d", i), "/"+next+".md")
	}
	return nodes
}

// repeated is by, count times.
func repeated(by string, count int) []string {
	return slices.Repeat([]string{by}, count)
}

func TestSuccessionWalk(t *testing.T) {
	relative := deprecated("old/name", "renamed.md")
	relative.dir = "old"
	competing := map[string]*fakeNode{
		"old": deprecated("old", "/c.md", "/b.md"), "b": current("b"), "c": current("c"),
	}
	cases := []struct {
		name      string
		start     string
		nodes     map[string]*fakeNode
		hidden    map[string]bool
		want      *Succession
		notNamed  []string
		wantReads int
	}{
		{name: "an old name leads to the current rule in two steps", start: "a",
			nodes: map[string]*fakeNode{"a": deprecated("a", "/b.md"), "b": deprecated("b", "/c.md"), "c": current("c")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 1, To: "b"},
				{Path: "b", Status: "deprecated", Version: 1, To: "c"},
			}, Successor: &SuccessionConcept{Path: "c", Status: "stable", Version: 3}},
			wantReads: 3},
		{name: "two competing replacements name no successor and list both ways", start: "old", nodes: competing,
			want: &Succession{Path: "old", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
				Ways: []SuccessionConcept{{Path: "c", Status: "stable", Version: 3}, {Path: "b", Status: "stable", Version: 3}}},
			wantReads: 4},
		{name: "a naming over the versions that the base no longer holds is no second way", start: "old",
			nodes: map[string]*fakeNode{"old": deprecated("old", "/c.md", "/gone.md"), "c": current("c")},
			want: &Succession{Path: "old", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
				{Path: "old", Status: "deprecated", Version: 2, To: "c"},
			}, Successor: &SuccessionConcept{Path: "c", Status: "stable", Version: 3}},
			wantReads: 4},
		{name: "a second way the caller is not given is counted and never named", start: "old",
			nodes:  map[string]*fakeNode{"old": deprecated("old", "/c.md", "/hidden-way.md"), "c": current("c")},
			hidden: map[string]bool{"hidden-way": true},
			want: &Succession{Path: "old", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
				Ways: []SuccessionConcept{{Path: "c", Status: "stable", Version: 3}}},
			notNamed:  []string{"hidden-way"},
			wantReads: 4},
		{name: "a name written without a leading slash resolves from the concept's directory", start: "old/name",
			nodes: map[string]*fakeNode{"old/name": relative, "old/renamed": current("old/renamed")},
			want: &Succession{Path: "old/name", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
				{Path: "old/name", Status: "deprecated", Version: 1, To: "old/renamed"},
			}, Successor: &SuccessionConcept{Path: "old/renamed", Status: "stable", Version: 3}},
			wantReads: 2},
		{name: "a target the caller is not given ends the walk, and nothing of it is named", start: "a",
			nodes:     map[string]*fakeNode{"a": deprecated("a", "/hidden.md"), "hidden": deprecated("hidden", "/rule.md")},
			hidden:    map[string]bool{"hidden": true},
			want:      &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{}, Stop: SuccessionStopRestricted},
			notNamed:  []string{"hidden"},
			wantReads: 2},
		{name: "a chain that closes on a concept already met is a cycle", start: "a",
			nodes: map[string]*fakeNode{"a": deprecated("a", "/b.md"), "b": deprecated("b", "/c.md"), "c": deprecated("c", "/a.md")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 1, To: "b"},
				{Path: "b", Status: "deprecated", Version: 1, To: "c"},
				{Path: "c", Status: "deprecated", Version: 1, To: "a"},
			}, Stop: SuccessionStopCycle},
			wantReads: 4},
		{name: "a self-reference is a cycle of one", start: "a",
			nodes: map[string]*fakeNode{"a": deprecated("a", "/a.md")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 1, To: "a"},
			}, Stop: SuccessionStopCycle},
			wantReads: 2},
		{name: "a target the base no longer holds is missing", start: "a",
			nodes: map[string]*fakeNode{"a": deprecated("a", "/gone.md")},
			want: &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 1, To: "gone"},
			}, Stop: SuccessionStopMissing},
			wantReads: 2},
		{name: "a deprecated concept that names nothing stops there", start: "a",
			nodes:     map[string]*fakeNode{"a": deprecated("a", "")},
			want:      &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{}, Stop: SuccessionStopNone},
			wantReads: 1},
		{name: "a name outside the bundle names nothing", start: "a",
			nodes:     map[string]*fakeNode{"a": deprecated("a", "https://example.com/rule.md")},
			want:      &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{}, Stop: SuccessionStopNone},
			wantReads: 1},
		{name: "a chain of twelve is walked eight steps and then is unbounded", start: "c0", nodes: line(12),
			want: &Succession{Path: "c0", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
				{Path: "c0", Status: "deprecated", Version: 1, To: "c1"},
				{Path: "c1", Status: "deprecated", Version: 1, To: "c2"},
				{Path: "c2", Status: "deprecated", Version: 1, To: "c3"},
				{Path: "c3", Status: "deprecated", Version: 1, To: "c4"},
				{Path: "c4", Status: "deprecated", Version: 1, To: "c5"},
				{Path: "c5", Status: "deprecated", Version: 1, To: "c6"},
				{Path: "c6", Status: "deprecated", Version: 1, To: "c7"},
				{Path: "c7", Status: "deprecated", Version: 1, To: "c8"},
			}, Stop: SuccessionStopUnbounded},
			wantReads: 9},
		{name: "a current concept gains nothing", start: "rule", nodes: map[string]*fakeNode{"rule": current("rule")},
			want:      &Succession{Path: "rule", Status: "stable", Version: 3, Steps: []SuccessionStep{}, Stop: SuccessionStopCurrent},
			wantReads: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := &successionFake{nodes: tc.nodes, hidden: tc.hidden}
			got, err := walkSuccession(context.Background(), src, tc.start)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantReads, src.reads, "reads")
			assertNothingNamed(t, got, tc.notNamed...)
		})
	}
}

// TestSuccessionHistoryIsReadToItsEnd: a successor is named only where every version's naming was read. The
// current version is the concept itself — its naming is the target — and the history below it is followed page
// after page: a competing replacement on a later page is a second way, and a history the bound stops before its
// end is unbounded, never a successor.
func TestSuccessionHistoryIsReadToItsEnd(t *testing.T) {
	for _, tc := range []struct {
		name      string
		older     []string
		want      *Succession
		wantReads int
	}{
		{name: "the oldest version named another concept, under eight versions naming the same one",
			older: append(repeated("/b.md", 8), "/c.md"),
			want: &Succession{Path: "a", Status: "deprecated", Version: 10, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
				Ways: []SuccessionConcept{{Path: "b", Status: "stable", Version: 3}, {Path: "c", Status: "stable", Version: 3}}},
			wantReads: 12},
		{name: "the same over more versions than one page holds",
			older: append(repeated("/b.md", 16), "/c.md"),
			want: &Succession{Path: "a", Status: "deprecated", Version: 18, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
				Ways: []SuccessionConcept{{Path: "b", Status: "stable", Version: 3}, {Path: "c", Status: "stable", Version: 3}}},
			wantReads: 20},
		{name: "a history the bound stops before its end names no successor",
			older: append(repeated("/b.md", 30), "/c.md"),
			want: &Succession{Path: "a", Status: "deprecated", Version: 32, Steps: []SuccessionStep{
				{Path: "a", Status: "deprecated", Version: 32, To: "b"},
			}, Stop: SuccessionStopUnbounded},
			wantReads: MaxSuccessionReads},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes := map[string]*fakeNode{"a": deprecated("a", "/b.md", tc.older...), "b": current("b"), "c": current("c")}
			src := &successionFake{nodes: nodes}
			got, err := walkSuccession(context.Background(), src, "a")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantReads, src.reads, "reads")
		})
	}
}

// TestSuccessionBoundOfReads: the concepts and the versions share the bound of reads. The first concept names
// the second, and fifteen versions below its current one name fifteen more that still exist: two concepts,
// fifteen versions and fifteen concepts — thirty-two reads, the last at the end of the history, so two ways.
// A sixteenth passes the bound, and the walk is unbounded with no successor and no ways.
func TestSuccessionBoundOfReads(t *testing.T) {
	for _, others := range []struct {
		count     int
		stop      string
		ways      int
		wantReads int
	}{
		{count: 15, stop: SuccessionStopTwoWays, ways: 16, wantReads: MaxSuccessionReads},
		{count: 16, stop: SuccessionStopUnbounded, wantReads: MaxSuccessionReads},
	} {
		t.Run(fmt.Sprintf("%d others", others.count), func(t *testing.T) {
			nodes := map[string]*fakeNode{"b": current("b")}
			older := []string{}
			for i := range others.count {
				p := fmt.Sprintf("other%d", i)
				nodes[p] = current(p)
				older = append(older, "/"+p+".md")
			}
			nodes["a"] = deprecated("a", "/b.md", older...)
			src := &successionFake{nodes: nodes}
			got, err := walkSuccession(context.Background(), src, "a")
			require.NoError(t, err)
			assert.Equal(t, others.stop, got.Stop)
			assert.Nil(t, got.Successor)
			assert.Len(t, got.Ways, others.ways)
			assert.Equal(t, others.wantReads, src.reads, "reads")
		})
	}
}

// TestSuccessionStepKeptWhenTheTargetIsNotRead: when earlier namings have taken every read, the target of the
// concept left is not read — and its step stands in the answer without to, as the route's document says.
func TestSuccessionStepKeptWhenTheTargetIsNotRead(t *testing.T) {
	// Below the current version: the current naming twice more, then fourteen versions naming concepts the base
	// no longer holds. Sixteen versions and fourteen concepts, with the two concepts read: the bound, reached as
	// the history ends — so the step is made, and the next target is the read the bound refuses.
	older := repeated("/c1.md", 2)
	for i := range 14 {
		older = append(older, fmt.Sprintf("/gone%d.md", i))
	}
	nodes := map[string]*fakeNode{
		"c0": deprecated("c0", "/c1.md", older...), "c1": deprecated("c1", "/c2.md"), "c2": current("c2"),
	}
	src := &successionFake{nodes: nodes}
	got, err := walkSuccession(context.Background(), src, "c0")
	require.NoError(t, err)
	assert.Equal(t, &Succession{Path: "c0", Status: "deprecated", Version: 17, Steps: []SuccessionStep{
		{Path: "c0", Status: "deprecated", Version: 17, To: "c1"},
		{Path: "c1", Status: "deprecated", Version: 1},
	}, Stop: SuccessionStopUnbounded}, got)
	assert.Equal(t, MaxSuccessionReads, src.reads, "reads")
}

// TestSuccessionNamingCountsFromADeprecatedVersion: superseded_by has its meaning with status: deprecated. A
// naming kept on a version that was not deprecated is no competing replacement; the same naming from a
// deprecated version is a second way.
func TestSuccessionNamingCountsFromADeprecatedVersion(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   *Succession
	}{
		{status: okf.StatusStable, want: &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{
			{Path: "a", Status: "deprecated", Version: 2, To: "b"},
		}, Successor: &SuccessionConcept{Path: "b", Status: "stable", Version: 3}}},
		{status: okf.StatusDeprecated, want: &Succession{Path: "a", Status: "deprecated", Version: 2, Steps: []SuccessionStep{}, Stop: SuccessionStopTwoWays,
			Ways: []SuccessionConcept{{Path: "b", Status: "stable", Version: 3}, {Path: "c", Status: "stable", Version: 3}}}},
	} {
		t.Run("a naming on a "+tc.status+" version", func(t *testing.T) {
			a := deprecated("a", "/b.md", "/c.md")
			a.history[0].status = tc.status
			src := &successionFake{nodes: map[string]*fakeNode{"a": a, "b": current("b"), "c": current("c")}}
			got, err := walkSuccession(context.Background(), src, "a")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestSuccessionEndIsCurrentKnowledge: the end of a chain is a successor only where its status is one of current
// knowledge; a concept of another status that the base still holds is a stop naming no successor.
func TestSuccessionEndIsCurrentKnowledge(t *testing.T) {
	draft := &fakeNode{successionNode: successionNode{path: "draft", status: okf.StatusDraft, version: 1, current: true}}
	archived := &fakeNode{successionNode: successionNode{path: "archived", status: "Archived", version: 1}}
	for _, tc := range []struct {
		name string
		end  *fakeNode
		want *Succession
	}{
		{name: "a draft is", end: draft, want: &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
			{Path: "a", Status: "deprecated", Version: 1, To: "draft"},
		}, Successor: &SuccessionConcept{Path: "draft", Status: "draft", Version: 1}}},
		{name: "a concept of a status capsa does not know as current is not", end: archived, want: &Succession{Path: "a", Status: "deprecated", Version: 1, Steps: []SuccessionStep{
			{Path: "a", Status: "deprecated", Version: 1, To: "archived"},
		}, Stop: SuccessionStopNotCurrent}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes := map[string]*fakeNode{"a": deprecated("a", "/"+tc.end.path+".md"), tc.end.path: tc.end}
			src := &successionFake{nodes: nodes}
			got, err := walkSuccession(context.Background(), src, "a")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, 2, src.reads, "reads")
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
			src := &successionFake{nodes: map[string]*fakeNode{}, hidden: tc.hidden}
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
