package store

import (
	"encoding/json"
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// Five tasks, one lease state each: free, live (another token's), ran out
// (another token's), mine and live, mine and ran out. Every predicate of
// lease.go is read against them, on the server's clock. The tasks are given
// in key order.
func seededTasks(t *testing.T, r *Repo) []seededTask {
	t.Helper()
	b := seedBundle(t, r, "kb")
	tasks := make([]seededTask, 0, 5)
	byPath := map[string]int64{}
	for _, path := range []string{pathFree, pathLive, pathMine, pathMineOld, pathRanout} {
		byPath[path], _ = seedTask(t, r, b, path)
		tasks = append(tasks, seededTask{path: path, id: byPath[path]})
	}
	lease(t, r, byPath[pathLive], slugOther, 60_000)
	lease(t, r, byPath[pathRanout], slugOther, -60_000) // into the past: no sleep, no timing
	lease(t, r, byPath[pathMine], "me", 60_000)
	lease(t, r, byPath[pathMineOld], "me", -60_000)
	return tasks
}

// seededTask is one of seededTasks: the path of a task and its node's id.
type seededTask struct {
	path string
	id   int64
}

// matching is the paths of the tasks of the label a predicate keeps — the
// predicate laid over the label's rows. It is the shape of the reads that
// go through `type` and `status`; an equality with a lease's token is never
// laid over the label (keptOnNodes): the engine's diagnostics name it as a
// filter without an index, and the store sends it on looked-up nodes.
func matching(t *testing.T, r *Repo, pred helix.Predicate) []string {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelConcept).Eq("type", okf.TaskType).Where(pred).Asc(conceptKeyProp).Limit(0).Props("path"))
	require.NoError(t, err)
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Str("path")
	}
	return out
}

// keptOnNodes is the paths, in the tasks' order, of those a predicate keeps
// when each is looked up by its id and the predicate is read on that node:
// the store's shape for an equality with a lease's token (a renewal's
// `When`, the janitor's clear, GetTaskLease) — never over the label's rows.
func keptOnNodes(t *testing.T, r *Repo, tasks []seededTask, pred helix.Predicate) []string {
	t.Helper()
	var kept []string
	for _, task := range tasks {
		q := helix.ReadQuery("lease_kept")
		ids := q.ParamArray("ids", []int64{task.id}, helix.ParamTypeI64())
		q.VarAs("rows", ByID(ids, pred).ValueMap("path"))
		var out map[string]json.RawMessage
		require.NoError(t, r.read(t.Context(), q.Returning("rows"), &out))
		rows, err := Rows(out["rows"])
		require.NoError(t, err)
		if len(rows) > 0 {
			kept = append(kept, rows[0].Str("path"))
		}
	}
	return kept
}

// A claim's view says which tasks a claim, a renewal or the janitor may
// touch; a write's view (journal 021) says which a changed write may land
// on. The two "free"s look alike and mean different things: a task whose
// lease ran out is free to a claim and writable by a token-less writer, and
// still its holder's own for that holder's write.
func TestLeasePredicates(t *testing.T) {
	r := newRepo(t)
	tasks := seededTasks(t, r)

	t.Run("a claim's view", func(t *testing.T) {
		assert.Equal(t, []string{pathFree, pathMineOld, pathRanout}, matching(t, r, leaseFree()), "no lease, or one that ran out: a claim takes it")
		assert.Equal(t, []string{pathLive, pathMine}, matching(t, r, leaseLive()), "a lease that has not run out")
		assert.Equal(t, []string{pathLive, pathRanout}, matching(t, r, leaseOfAnother("me")), "another token's, ran out or not")
		assert.Equal(t, []string{pathLive, pathMine, pathMineOld, pathRanout}, matching(t, r, leaseOfAnother("nobody")), "every lease is somebody else's")
		assert.Equal(t, []string{pathMine}, keptOnNodes(t, r, tasks, leaseHeldBy("me")), "the holder's own, while live: a renewal's")
		assert.Equal(t, []string{pathLive}, keptOnNodes(t, r, tasks, leaseHeldBy(slugOther)))
		assert.Empty(t, keptOnNodes(t, r, tasks, leaseHeldBy("nobody")))
		assert.Equal(t, []string{pathMineOld, pathRanout}, matching(t, r, leaseRanOut()), "the janitor's")
	})
	t.Run("a write's view", func(t *testing.T) {
		assert.Equal(t, []string{pathFree, pathMine, pathMineOld}, matching(t, r, exceptLeaseOf("me")),
			"another token's lease refuses, ran out or not; the holder's own never does")
		assert.Equal(t, []string{pathFree}, matching(t, r, exceptLeaseOf("nobody")))
		assert.Equal(t, []string{pathFree, pathMineOld, pathRanout}, matching(t, r, anyLeaseRefuses()),
			"only a live lease refuses a writer that can claim nothing")
	})
}

// leaseGuard is journal 021's choice on a lane: the token's rule when the
// write carries a token, the live-lease rule when it carries none, and
// nothing when neither — an unchanged write's lane takes none.
func TestLeaseGuardChoosesTheRule(t *testing.T) {
	_, ok := leaseGuard(WriteOptions{})
	assert.False(t, ok, "no rule asked, none given")
	_, ok = leaseGuard(WriteOptions{ExpectedVersion: 3})
	assert.False(t, ok)
	assert.Equal(t, []helix.Predicate{exceptLeaseOf(tokenTok)}, laneGuard(WriteOptions{ExceptLeaseOf: tokenTok}))
	assert.Equal(t, []helix.Predicate{anyLeaseRefuses()}, laneGuard(WriteOptions{AnyLeaseRefuses: true}))
	assert.Equal(t, []helix.Predicate{anyLeaseRefuses()}, laneGuard(WriteOptions{AnyLeaseRefuses: true, ExceptLeaseOf: tokenTok}), "the rule without a token wins, as the service chooses one")
	version := helix.PredEq(extraVersion, int64(3))
	assert.Equal(t, []helix.Predicate{version}, laneGuard(WriteOptions{}, version), "the lane's own predicates, untouched")
	assert.Len(t, laneGuard(WriteOptions{ExceptLeaseOf: tokenTok}, version), 2)
}

// touchedPaths is the paths, in key order, of the tasks the last write
// marked: the tasks are read through the index on `type`, and `touched` is
// judged here. An equality with `touched` laid over the label is a filter
// without an index, which the engine's diagnostics name; the suite leaves
// none behind.
func touchedPaths(t *testing.T, r *Repo) []string {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelConcept).Eq("type", okf.TaskType).Asc(conceptKeyProp).Limit(0).Props("path", "touched"))
	require.NoError(t, err)
	var out []string
	for i := range rows {
		if rows[i].Bool("touched") {
			out = append(out, rows[i].Str("path"))
		}
	}
	return out
}

// The rule sits on the lane, and the lane decides what is written: a set
// under `u` lands on the tasks the rule lets through and on no other. The
// token may be a parameter: a write names the calling token's id.
func TestALaneCarriesTheLeaseRule(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	seededTasks(t, r)

	touched := func(rule helix.Predicate) []string {
		w := newWrite("touch")
		w.Bind(aliasTasks, All(helixdb.LabelConcept, helix.SourceEq("type", okf.TaskType)))
		w.When("u", aliasTasks, Of(aliasTasks, rule))
		w.Set("s", "u", "u", helix.Props{helix.Prop("touched", helix.ExprVal(true))})
		mustSend(t, r, w)
		return touchedPaths(t, r)
	}
	untouch := func() {
		w := newWrite("clear")
		w.Bind(aliasTasks, All(helixdb.LabelConcept, helix.SourceEq("type", okf.TaskType)))
		w.Set("s", aliasTasks, aliasTasks, nil, "touched")
		mustSend(t, r, w)
	}

	assert.Equal(t, []string{pathFree, pathMine, pathMineOld}, touched(exceptLeaseOf("me")))
	untouch()
	assert.Equal(t, []string{pathFree, pathMineOld, pathRanout}, touched(anyLeaseRefuses()))
	untouch()

	w := newWrite("token") // the token as a parameter, the way a write names it
	tok := w.Str("_token", "me")
	rule := laneGuard(WriteOptions{ExceptLeaseOf: "me"}, helix.PredEq("status", okf.TaskOpen))
	w.Bind(aliasTasks, All(helixdb.LabelConcept, helix.SourceEq("type", okf.TaskType)))
	w.When("u", aliasTasks, Of(aliasTasks, append(rule, exceptLeaseOf(tok))...))
	w.Set("s", "u", "u", helix.Props{helix.Prop("touched", helix.ExprVal(true))})
	mustSend(t, r, w)
	assert.Equal(t, []string{pathFree, pathMine, pathMineOld}, touchedPaths(t, r), "a literal and a parameter are one rule")
	assert.Empty(t, engineNames(ctx, t, r.client, "Concept.touched"), "the marked tasks are read through the index on type, not by a filter on touched")
}
