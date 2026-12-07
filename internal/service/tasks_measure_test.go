package service

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The measurement of P3g (Do 4): what one `task_claim next` costs the
// store, counted by the engine's own counter — the N of `/v2/diagnostics`
// («… in N recent queries», H1d's counter) before and after a call — on a
// board of 20 and on 1,000 half blocked, and which task «next» takes in
// three orders of a board. Printed with -v; asserted on what must hold in
// every order (a drain takes each task once), never on a number: a count of
// requests is a measurement, and the report gives both of its runs.

var recentQueriesRe = regexp.MustCompile(`in ([\d,]+) recent queries`)

// recentQueries is the engine's counter of the queries it ran, or -1 when
// the diagnostics do not carry it: once another test left the checks of
// missing indexes or unbounded scans in their warning state, their text
// names the scans and no longer the counter. The count is a measurement to
// print, never an assertion — the report gives its runs.
func recentQueries(t *testing.T, f serviceFixture) int {
	t.Helper()
	checks, err := f.client.Diagnostics(t.Context())
	require.NoError(t, err)
	for _, c := range checks {
		if m := recentQueriesRe.FindStringSubmatch(c.Summary + " " + c.Detail); m != nil {
			n, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
			require.NoError(t, err)
			return n
		}
	}
	return -1
}

// seedTaskNative writes an open task the way a concept write does, in one
// request: with its creation time and — explicitly — a rank of the same
// instant, so the board is the same before the queue reads the rank and
// after (a task written before the rank existed would have none).
func (f serviceFixture) seedTaskNative(t *testing.T, bundleID, path string) {
	t.Helper()
	_, err := f.client.Cypher(t.Context(), "seed_board_task",
		"CREATE (c:Concept {key: $key, bundle: $slug, bundle_id: $id, path: $path, type: 'Task', status: 'open', "+
			"version: 1, created_at: timestamp(), rank: timestamp(), content: $content, body: 'work\n'})",
		map[string]any{fixtureKey: f.slug + "/" + path, "slug": f.slug, "id": bundleID, "path": path,
			"content": "---\ntype: Task\ntitle: " + path + "\nstatus: open\n---\nwork\n"})
	require.NoError(t, err)
}

// blockNative makes a task wait for another that is open.
func (f serviceFixture) blockNative(t *testing.T, blocked, dep string) {
	t.Helper()
	_, err := f.client.Cypher(t.Context(), "seed_board_dep",
		"MATCH (a:Concept {key: $a}), (b:Concept {key: $b}) CREATE (a)-[:LINKS {kind: 'depends_on'}]->(b)",
		map[string]any{"a": f.slug + "/" + blocked, "b": f.slug + "/" + dep})
	require.NoError(t, err)
}

// rankedNative sets a task's rank, as a reorder does.
func (f serviceFixture) rankedNative(t *testing.T, path string, rank int64) {
	t.Helper()
	_, err := f.client.Cypher(t.Context(), "seed_board_rank",
		"MATCH (c:Concept {key: $key}) SET c.rank = $rank",
		map[string]any{fixtureKey: f.slug + "/" + path, "rank": rank})
	require.NoError(t, err)
}

// board seeds n open tasks named tasks/t0000… and returns their paths. With
// deps, half of them wait for the next one — interleaved (every second one,
// starting with the first) or the first half (blockedFirst).
func (f serviceFixture) board(t *testing.T, bundleID string, n int, deps, blockedFirst bool) []string {
	t.Helper()
	paths := make([]string, n)
	for i := range n {
		paths[i] = fmt.Sprintf("tasks/t%04d", i)
		f.seedTaskNative(t, bundleID, paths[i])
	}
	if !deps {
		return paths
	}
	for i := 0; i+1 < n; i++ {
		if blockedFirst && i >= n/2 || !blockedFirst && i%2 == 1 {
			continue
		}
		f.blockNative(t, paths[i], paths[i+1])
	}
	return paths
}

// bundleOf makes the bundle stand with one concept that is not a task, so
// the board's tasks are the only ones the queue can hand out.
func (f serviceFixture) bundleOf(t *testing.T) *store.Bundle {
	t.Helper()
	w := token(t, f.svc, store.ScopeWrite)
	_, _, err := f.svc.PutConcept(t.Context(), w, f.slug, "notes/readme", "---\ntype: Note\n---\nThe board.\n")
	require.NoError(t, err)
	b, err := f.svc.bundle(t.Context(), f.slug)
	require.NoError(t, err)
	return b
}

func TestClaimNextRequestsMeasured(t *testing.T) {
	for _, c := range []struct {
		name         string
		n            int
		blockedFirst bool
	}{
		{"board of 20", 20, false},
		{"1,000, half blocked, interleaved", 1000, false},
		{"1,000, the blocked half first", 1000, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newServiceFixtureIn(t, "board"+strconv.Itoa(c.n)+strconv.FormatBool(c.blockedFirst), Config{})
			b := f.bundleOf(t)
			f.board(t, b.ID, c.n, true, c.blockedFirst)
			w := token(t, f.svc, store.ScopeWrite)
			before := recentQueries(t, f)
			claimed, err := f.svc.ClaimNextTask(t.Context(), w, f.slug, "", "")
			require.NoError(t, err)
			require.NotNil(t, claimed)
			after := recentQueries(t, f)
			if before < 0 || after < 0 {
				t.Logf("MEASURE requests of one task_claim next on %s: not counted here (the diagnostics name scans, not the counter); it took %s", c.name, claimed.Path)
				return
			}
			t.Logf("MEASURE requests of one task_claim next on %s: %d (counter %d → %d); it took %s", c.name, after-before, before, after, claimed.Path)
		})
	}

	// Three orders of one board of five: which task «next» takes, draining
	// the queue. Creation order is the default; a rank set by the board
	// (tasks/t0003 to the front, tasks/t0000 to the back) is the order the
	// agents get; a tie — two tasks at one rank — is the engine's to break.
	for i, c := range []struct {
		name  string
		ranks map[string]int64
	}{
		{"creation order", nil},
		{"reordered by the board", map[string]int64{"tasks/t0003": 1, "tasks/t0000": 9_000_000_000_000}},
		{"a tie on the lowest rank", map[string]int64{"tasks/t0002": 5, "tasks/t0004": 5}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newServiceFixtureIn(t, "order"+strconv.Itoa(i), Config{})
			b := f.bundleOf(t)
			paths := f.board(t, b.ID, 5, false, false)
			for p, rank := range c.ranks {
				f.rankedNative(t, p, rank)
			}
			w := token(t, f.svc, store.ScopeWrite)
			var taken []string
			for {
				claimed, err := f.svc.ClaimNextTask(t.Context(), w, f.slug, "", "")
				require.NoError(t, err)
				if claimed == nil {
					break
				}
				taken = append(taken, claimed.Path)
			}
			t.Logf("MEASURE the queue's order on %s: %v", c.name, taken)
			require.Len(t, taken, len(paths), "a drain takes every task once")
			seen := map[string]bool{}
			for _, p := range taken {
				require.False(t, seen[p], "%s taken twice", p)
				seen[p] = true
			}
			for _, p := range paths {
				require.True(t, seen[p], "%s was never taken", p)
			}
		})
	}

	// What the server says of its queries once the boards were read: the
	// lines of the `queries` checks, printed for the report. The diagnostics
	// remember the queries of the whole test binary: run after other tests,
	// they name those tests' scans too — the report's line is from a run of
	// this test alone.
	f := newServiceFixture(t)
	checks, err := f.client.Diagnostics(t.Context())
	require.NoError(t, err)
	for _, c := range checks {
		if c.Category == "queries" || strings.Contains(c.ID, "quer") || strings.Contains(c.ID, "index") || strings.Contains(c.ID, "scan") {
			t.Logf("DIAGNOSTICS %s [%s] %s — %s", c.ID, c.Status, c.Summary, c.Detail)
		}
	}
}

// More tasks at one rank than a page holds, through the service: a claim
// writes in_progress, which takes the task off the page, so the ones behind
// it come forward — the store alone cannot tell them apart
// (TestClaimNextReadyTaskEndsPastAPageOfOneRank).
func TestClaimNextDrainsAPageOfOneRank(t *testing.T) {
	f := newServiceFixtureIn(t, "flat", Config{})
	b := f.bundleOf(t)
	paths := f.board(t, b.ID, 60, false, false)
	for _, p := range paths {
		f.rankedNative(t, p, 5)
	}
	w := token(t, f.svc, store.ScopeWrite)
	taken := map[string]bool{}
	for range paths {
		claimed, err := f.svc.ClaimNextTask(t.Context(), w, f.slug, "", "")
		require.NoError(t, err)
		require.NotNil(t, claimed, "claim %d of %d", len(taken)+1, len(paths))
		require.False(t, taken[claimed.Path], "%s taken twice", claimed.Path)
		taken[claimed.Path] = true
	}
	claimed, err := f.svc.ClaimNextTask(t.Context(), w, f.slug, "", "")
	require.NoError(t, err)
	assert.Nil(t, claimed, "the board is drained")
}
