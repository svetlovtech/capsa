package store

import (
	"context"
	"strings"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// The engine's diagnostics name no filter of a lease without an index
// behind it (queue step H1g; found by H1a: after the store suite a fresh
// server said "Concept.lease_token (node equality): 3 queries"). The schema
// has no index on a lease property, and none is needed: measured on
// 2026-12-05, every request of the store that carries a lease predicate
// leaves `queries.missing_indexes` quiet about `lease_token` and
// `lease_until`. The three queries H1a saw were a test's own — an equality
// with a token laid over the label's rows, a shape the store never sends
// (it asks it of one looked-up node). The check is read as
// TestLiveQueryLogPageByMode reads it, and the control is that shape: on
// the same server the diagnostics name it, and with an index built over the
// token the same read runs quiet.

// leaseBoard is a small board for the lease requests: a bundle with a free
// task (open), one in progress under a live lease of another token, and one
// in progress under a lease that ran out (the janitor's candidate; its id is
// no request's).
type leaseBoard struct {
	b          *Bundle
	free       int64
	live       int64
	tokenOther string
}

// newLeaseBoard stores the board, every task the way the service stores one.
func newLeaseBoard(t *testing.T, r *Repo) *leaseBoard {
	t.Helper()
	b := seedBundle(t, r, "lb")
	board := &leaseBoard{
		b:          b,
		free:       seedTaskStatus(t, r, b, "tasks/free", okf.TaskOpen),
		live:       seedTaskStatus(t, r, b, "tasks/live", okf.TaskInProgress),
		tokenOther: tokenID(7),
	}
	ranout := seedTaskStatus(t, r, b, "tasks/ran-out", okf.TaskInProgress)
	lease(t, r, board.live, board.tokenOther, 60_000)
	lease(t, r, ranout, board.tokenOther, -60_000) // into the past: no sleep, no timing
	return board
}

// leaseRequest is one request of the store that carries a lease predicate.
type leaseRequest struct {
	name string
	call func(ctx context.Context, r *Repo, board *leaseBoard) error
}

// leaseRequests lists them, in an order that runs on one board: the ones on
// a looked-up node (the claim, the renewal, the release, the lease of one
// task, a concept write under the lease rule) and the three that filter a
// label's rows (the leases of a bundle, the held tasks, the janitor's read).
func leaseRequests() []leaseRequest {
	taskFile := func(board *leaseBoard, path, body string) *Concept {
		in := concept(board.b.ID, path, body)
		in.Type, in.Status, in.Frontmatter = okf.TaskType, okf.TaskOpen, []byte(`{"type":"Task"}`)
		return in
	}
	return []leaseRequest{
		{"claim", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, _, err := r.ClaimTask(ctx, board.free, tokenID(1), claimantHolder, time.Minute)
			return err
		}},
		{"renew", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, _, err := r.RenewTaskLease(ctx, board.live, board.tokenOther, time.Minute)
			return err
		}},
		{"release", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, err := r.ReleaseTaskLease(ctx, board.live, board.tokenOther)
			return err
		}},
		{"the lease of one task", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, _, err := r.GetTaskLease(ctx, board.live)
			return err
		}},
		{"the leases of a bundle", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, err := r.ListTaskLeases(ctx, board.b.ID)
			return err
		}},
		{"the held tasks", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, err := r.ListHeldTasks(ctx, board.b.ID)
			return err
		}},
		{"the queue", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, _, err := r.ClaimNextReadyTask(ctx, board.b.ID, "", tokenID(1), claimantHolder, time.Minute)
			return err
		}},
		{actorJanitor, func(ctx context.Context, r *Repo, _ *leaseBoard) error {
			_, err := r.ExpireTaskLeases(ctx, 1000)
			return err
		}},
		{"a write under a token's rule", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, err := r.UpsertConceptIf(ctx, taskFile(board, "tasks/free", "the work"), actorAgent,
				WriteOptions{ExceptLeaseOf: tokenID(1)})
			return err
		}},
		{"a write under no token's rule", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			_, err := r.UpsertConceptIf(ctx, taskFile(board, "tasks/free", "the work"), actorAgent,
				WriteOptions{AnyLeaseRefuses: true})
			return err
		}},
		{"the rule on a lane over the label", func(ctx context.Context, r *Repo, board *leaseBoard) error {
			// The write of TestALaneCarriesTheLeaseRule: the rule filters
			// the tasks the `type` index listed.
			w := newWrite("touch")
			w.Bind(aliasTasks, All(helixdb.LabelConcept, helix.SourceEq("type", okf.TaskType)))
			w.When("u", aliasTasks, Of(aliasTasks, exceptLeaseOf(board.tokenOther)))
			w.Set("s", "u", "u", helix.Props{helix.Prop("touched", helix.ExprVal(true))})
			_, err := r.Send(ctx, w)
			return err
		}},
	}
}

// leaseIndexesNamed is the lines of `queries.missing_indexes` that name a
// lease property — the engine's own text. The other checks are no business
// of the callers: an in-memory test server always warns about its storage.
func leaseIndexesNamed(ctx context.Context, t *testing.T, c *helixdb.Client) []string {
	t.Helper()
	checks, err := c.Diagnostics(ctx)
	require.NoError(t, err)
	var named []string
	for _, ch := range checks {
		if ch.ID != diagMissingIndexes {
			continue
		}
		for line := range strings.Lines(ch.Summary + "\n" + ch.Detail) {
			line = strings.TrimSpace(line)
			if strings.Contains(line, leaseToken) || strings.Contains(line, leaseUntil) {
				named = append(named, line)
			}
		}
	}
	return named
}

func TestLeaseReadsNameNoMissingIndex(t *testing.T) {
	ctx := t.Context()
	c := testdb.Another(t)
	r := New(c)
	board := newLeaseBoard(t, r)

	for _, req := range leaseRequests() {
		t.Run(req.name, func(t *testing.T) {
			require.NoError(t, req.call(ctx, r, board))
			named := leaseIndexesNamed(ctx, t, c)
			assert.Empty(t, named, "the diagnostics name a lease filter without an index: %q", named)
		})
	}

	t.Run("the control", func(t *testing.T) { leaseControlOverTheLabel(t, r, c) })
}

// leaseControlOverTheLabel is the control of TestLeaseReadsNameNoMissingIndex:
// the shape the store never sends — leaseHeldBy's equality with a token laid
// over the label's rows — is named; then, with an equality index built over
// the token, the same read runs quiet.
func leaseControlOverTheLabel(t *testing.T, r *Repo, c *helixdb.Client) {
	t.Helper()
	ctx := t.Context()
	seededTasks(t, r)
	overTheLabel := func() {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).Eq("type", okf.TaskType).Where(leaseHeldBy("me")).Asc(conceptKeyProp).Limit(0).Props("path"))
		require.NoError(t, err)
		paths := make([]string, len(rows))
		for i := range rows {
			paths[i] = rows[i].Str("path")
		}
		assert.Equal(t, []string{pathMine}, paths)
	}
	overTheLabel()
	named := leaseIndexesNamed(ctx, t, c)
	require.Len(t, named, 1, "without an index the diagnostics name the filter")
	assert.Contains(t, named[0], "Concept."+leaseToken+" (node equality)")

	_, err := c.EnsureWith(ctx, testdb.DefaultDim, helixdb.Index{
		Name: "probe." + leaseToken, Spec: helix.NodeEqualityIndex(helixdb.LabelConcept, leaseToken),
	})
	require.NoError(t, err)
	overTheLabel()
	assert.Empty(t, leaseIndexesNamed(ctx, t, c), "with the index the read runs quiet")
}
