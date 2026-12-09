package service

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// Unit: the board's rules over values — no server.

func TestLeaseRunningOut(t *testing.T) {
	for _, tc := range []struct {
		length time.Duration
		want   time.Duration
	}{
		{time.Minute, 5 * time.Minute},      // a short lease: the least
		{15 * time.Minute, 5 * time.Minute}, // a fifth is under the least
		{2 * time.Hour, 24 * time.Minute},   // a fifth of its own length
		{10 * time.Hour, 30 * time.Minute},  // the most
	} {
		assert.Equal(t, tc.want, leaseRunningOut(tc.length), "a lease of %s", tc.length)
	}
}

func TestLeaseHealth(t *testing.T) {
	claimed := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	live := store.TaskLease{Live: true, ClaimedAt: claimed, LeaseUntil: claimed.Add(15 * time.Minute)}
	ranOut := store.TaskLease{Live: false, ClaimedAt: live.ClaimedAt, LeaseUntil: live.LeaseUntil}
	for name, tc := range map[string]struct {
		lease *store.TaskLease
		at    time.Duration
		want  string
	}{
		"no lease":                            {nil, 0, ""},
		"just claimed":                        {&live, 0, LeaseLive},
		"ten minutes held, five remain":       {&live, 10 * time.Minute, LeaseLive},
		"a second past ten minutes":           {&live, 10*time.Minute + time.Second, LeaseRunningOut},
		"a minute left":                       {&live, 14 * time.Minute, LeaseRunningOut},
		"its end":                             {&live, 15 * time.Minute, LeaseRanOut},
		"the store read it ran out":           {&ranOut, 0, LeaseRanOut},
		"the clock is past its end, live yet": {&live, 16 * time.Minute, LeaseRanOut},
	} {
		t.Run(name, func(t *testing.T) {
			at := claimed.Add(tc.at)
			assert.Equal(t, tc.want, leaseHealth(tc.lease, at))
		})
	}
}

func TestBoardTaskLane(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	// A lease of fifteen minutes taken at t0, as the store read it: live, or ran out.
	fresh := store.TaskLease{ConceptID: 7, Live: true, ClaimedAt: t0, LeaseUntil: t0.Add(15 * time.Minute)}
	stale := store.TaskLease{ConceptID: 7, Live: false, ClaimedAt: fresh.ClaimedAt, LeaseUntil: fresh.LeaseUntil}
	row := func(status string) store.TypedConcept {
		return store.TypedConcept{ID: 7, Path: "tasks/x", Title: "X", Status: status}
	}
	waits := func(status string) []store.DependencyEdge {
		return []store.DependencyEdge{{SrcPath: "tasks/x", DstPath: "tasks/y", DstStatus: status}}
	}
	for name, tc := range map[string]struct {
		status string
		deps   []store.DependencyEdge
		on     *store.TaskLease
		at     time.Duration // since the lease was taken
		lane   string
		reason string
		health string
	}{
		"open, nothing before it":              {status: okf.TaskOpen, lane: LaneReady},
		"open, its dependency done":            {status: okf.TaskOpen, deps: waits(okf.TaskDone), lane: LaneReady},
		"open, something before it":            {status: okf.TaskOpen, deps: waits(okf.TaskOpen), lane: LaneWaiting},
		"open, blocked by a failed task":       {status: okf.TaskOpen, deps: waits(okf.TaskFailed), lane: LaneAttention, reason: ReasonBlockedByAClosedTask},
		"open, blocked by a cancelled task":    {status: okf.TaskOpen, deps: waits(okf.TaskCancelled), lane: LaneAttention, reason: ReasonBlockedByAClosedTask},
		"in progress, a live lease":            {status: okf.TaskInProgress, on: &fresh, at: time.Minute, lane: LaneInProgress, health: LeaseLive},
		"in progress, a lease running out":     {status: okf.TaskInProgress, on: &fresh, at: 14 * time.Minute, lane: LaneInProgress, health: LeaseRunningOut},
		"in progress, its lease ran out":       {status: okf.TaskInProgress, on: &stale, lane: LaneAttention, reason: ReasonLeaseRanOut, health: LeaseRanOut},
		"in progress, its lease is gone":       {status: okf.TaskInProgress, lane: LaneAttention, reason: ReasonLeaseRanOut},
		"failed":                               {status: okf.TaskFailed, lane: LaneAttention, reason: ReasonFailed},
		"done":                                 {status: okf.TaskDone, lane: LaneClosed},
		"cancelled":                            {status: okf.TaskCancelled, lane: LaneClosed},
		"a status outside the vocabulary":      {status: "later"},
		"open under a live lease is not ready": {status: okf.TaskOpen, on: &fresh, at: time.Minute, lane: LaneWaiting, health: LeaseLive},
	} {
		t.Run(name, func(t *testing.T) {
			var leases []store.TaskLease
			if tc.on != nil {
				leases = append(leases, *tc.on)
			}
			r := row(tc.status)
			task := boardTaskOf(&r, tc.deps, liveLeases(leases), leasesByConcept(leases), t0.Add(tc.at))
			assert.Equal(t, tc.lane, task.lane)
			assert.Equal(t, tc.reason, task.reason)
			assert.Equal(t, tc.health, task.health)
			got, reason := task.laneOf()
			assert.Equal(t, tc.lane, got, "the lane is read once and the same")
			assert.Equal(t, tc.reason, reason)
		})
	}
}

// Unit: the attention lane's count by status is over the whole lane. Today's card counts an
// open task past a page of failed ones, which its cards alone do not know of.
func TestBoardAttentionCountIsOverTheWholeLane(t *testing.T) {
	rows := make([]store.TypedConcept, 0, 13)
	for i := range 12 {
		rows = append(rows, store.TypedConcept{ID: int64(i), Path: fmt.Sprintf("tasks/f%d", i), Title: "F", Status: okf.TaskFailed})
	}
	// Its path is after the failed ones': the lane's order puts it past a page of ten.
	rows = append(rows, store.TypedConcept{ID: 12, Path: "tasks/z", Title: "Z", Status: okf.TaskOpen})
	deps := []store.DependencyEdge{{SrcPath: "tasks/z", DstPath: "tasks/f1", DstStatus: okf.TaskFailed}}
	groups := laneTasks(rows, deps, nil, time.Now())
	lane := groups[slices.Index(boardLanes, LaneAttention)]
	assert.Len(t, lane, 13)
	assert.Equal(t, &AttentionCount{Open: 1, Failed: 12}, attentionCount(lane), "the whole lane")
	assert.Equal(t, &AttentionCount{Failed: 10}, attentionCount(lane[:10]), "the page alone does not know of the open one")
}
