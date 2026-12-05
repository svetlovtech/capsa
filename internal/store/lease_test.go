package store

import (
	"testing"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// Five tasks, one lease state each: free, live (another token's), ran out
// (another token's), mine and live, mine and ran out. Every predicate of
// lease.go is read against them, on the server's clock.
func seededTasks(t *testing.T, r *Repo) {
	t.Helper()
	b := seedBundle(t, r, "kb")
	tasks := map[string]int64{}
	for _, path := range []string{"free", "live", "mine", "mine-old", "ranout"} {
		tasks[path], _ = seedTask(t, r, b, path)
	}
	lease(t, r, tasks["live"], "other", 60_000)
	lease(t, r, tasks["ranout"], "other", -60_000) // into the past: no sleep, no timing
	lease(t, r, tasks["mine"], "me", 60_000)
	lease(t, r, tasks["mine-old"], "me", -60_000)
}

// matching is the paths of the tasks of the label a predicate keeps.
func matching(t *testing.T, r *Repo, pred helix.Predicate) []string {
	t.Helper()
	rows, err := r.Rows(t.Context(), NewPage(helixdb.LabelConcept).Eq("type", "Task").Where(pred).Asc("key").Limit(0).Props("path"))
	require.NoError(t, err)
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Str("path")
	}
	return out
}

// A claim's view says which tasks a claim, a renewal or the janitor may
// touch; a write's view (journal 021) says which a changed write may land
// on. The two "free"s look alike and mean different things: a task whose
// lease ran out is free to a claim and writable by a token-less writer, and
// still its holder's own for that holder's write.
func TestLeasePredicates(t *testing.T) {
	r := newRepo(t)
	seededTasks(t, r)

	t.Run("a claim's view", func(t *testing.T) {
		assert.Equal(t, []string{"free", "mine-old", "ranout"}, matching(t, r, leaseFree()), "no lease, or one that ran out: a claim takes it")
		assert.Equal(t, []string{"live", "mine"}, matching(t, r, leaseLive()), "a lease that has not run out")
		assert.Equal(t, []string{"live", "ranout"}, matching(t, r, leaseOfAnother("me")), "another token's, ran out or not")
		assert.Equal(t, []string{"live", "mine", "mine-old", "ranout"}, matching(t, r, leaseOfAnother("nobody")), "every lease is somebody else's")
		assert.Equal(t, []string{"mine"}, matching(t, r, leaseHeldBy("me")), "the holder's own, while live: a renewal's")
		assert.Equal(t, []string{"live"}, matching(t, r, leaseHeldBy("other")))
		assert.Empty(t, matching(t, r, leaseHeldBy("nobody")))
		assert.Equal(t, []string{"mine-old", "ranout"}, matching(t, r, leaseRanOut()), "the janitor's")
	})
	t.Run("a write's view", func(t *testing.T) {
		assert.Equal(t, []string{"free", "mine", "mine-old"}, matching(t, r, exceptLeaseOf("me")),
			"another token's lease refuses, ran out or not; the holder's own never does")
		assert.Equal(t, []string{"free"}, matching(t, r, exceptLeaseOf("nobody")))
		assert.Equal(t, []string{"free", "mine-old", "ranout"}, matching(t, r, anyLeaseRefuses()),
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
	assert.Equal(t, []helix.Predicate{exceptLeaseOf("tok")}, laneGuard(WriteOptions{ExceptLeaseOf: "tok"}))
	assert.Equal(t, []helix.Predicate{anyLeaseRefuses()}, laneGuard(WriteOptions{AnyLeaseRefuses: true}))
	assert.Equal(t, []helix.Predicate{anyLeaseRefuses()}, laneGuard(WriteOptions{AnyLeaseRefuses: true, ExceptLeaseOf: "tok"}), "the rule without a token wins, as the service chooses one")
	version := helix.PredEq("version", int64(3))
	assert.Equal(t, []helix.Predicate{version}, laneGuard(WriteOptions{}, version), "the lane's own predicates, untouched")
	assert.Len(t, laneGuard(WriteOptions{ExceptLeaseOf: "tok"}, version), 2)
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
		w.Bind("tasks", All(helixdb.LabelConcept, helix.SourceEq("type", "Task")))
		w.When("u", "tasks", Of("tasks", rule))
		w.Set("s", "u", "u", helix.Props{helix.Prop("touched", helix.ExprVal(true))})
		mustSend(t, r, w)
		return matching(t, r, helix.PredEq("touched", true))
	}
	untouch := func() {
		w := newWrite("clear")
		w.Bind("tasks", All(helixdb.LabelConcept, helix.SourceEq("type", "Task")))
		w.Set("s", "tasks", "tasks", nil, "touched")
		mustSend(t, r, w)
	}

	assert.Equal(t, []string{"free", "mine", "mine-old"}, touched(exceptLeaseOf("me")))
	untouch()
	assert.Equal(t, []string{"free", "mine-old", "ranout"}, touched(anyLeaseRefuses()))
	untouch()

	w := newWrite("token") // the token as a parameter, the way a write names it
	tok := w.Str("_token", "me")
	rule := laneGuard(WriteOptions{ExceptLeaseOf: "me"}, helix.PredEq("status", "open"))
	w.Bind("tasks", All(helixdb.LabelConcept, helix.SourceEq("type", "Task")))
	w.When("u", "tasks", Of("tasks", append(rule, exceptLeaseOf(tok))...))
	w.Set("s", "u", "u", helix.Props{helix.Prop("touched", helix.ExprVal(true))})
	mustSend(t, r, w)
	assert.Equal(t, []string{"free", "mine", "mine-old"}, matching(t, r, helix.PredEq("touched", true)), "a literal and a parameter are one rule")
	_ = ctx
}
