package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// assignedTask is an open Task addressed to an account, at a rank of the board: what the service's write sends
// for a file that carries x-capsa-assign.
func assignedTask(b *store.Bundle, path, login string, rank int64) *store.Concept {
	c := taskConcept(b.ID, path, okf.TaskOpen, "for "+login)
	c.Assignee, c.Rank = login, &rank
	return c
}

// claimNextAs claims the first ready task as the account's token would: an installation's token names none.
func claimNextAs(t *testing.T, r store.Store, b *store.Bundle, prefix, account, token, holder string) (store.ClaimedTaskRow, bool) {
	t.Helper()
	got, ok, err := r.ClaimNextReadyTaskIn(t.Context(), b, prefix, account, token, store.Claimant{Holder: holder}, testLease)
	require.NoError(t, err)
	return got, ok
}

// A Task's addressee is a property beside the rank: written through the one write, read back by a get, and what
// a listing of the type filters by. Named empty on a changed write, the task is addressed to nobody from then on.
func taskAssigneeIsWrittenReadAndListed(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "addressed")
	_, err := r.UpsertConceptIn(ctx, assignedTask(b, "tasks/for-bob", "bob", 10), b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	seedTask(t, r, b, "tasks/for-anyone")

	c, err := r.GetConceptOf(ctx, b, "tasks/for-bob")
	require.NoError(t, err)
	assert.Equal(t, "bob", c.Assignee, "the addressee the write named")
	c, err = r.GetConceptOf(ctx, b, "tasks/for-anyone")
	require.NoError(t, err)
	assert.Empty(t, c.Assignee, "a task written with none is addressed to nobody")

	all, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, "", all[0].Assignee, "tasks/for-anyone, first in path order, is addressed to nobody")
	assert.Equal(t, "tasks/for-anyone", all[0].Path)
	assert.Equal(t, "bob", all[1].Assignee, "the listing reads the column, never the file")
	toBob, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Assignee: "bob"})
	require.NoError(t, err)
	require.Len(t, toBob, 1, "the listing keeps the tasks addressed to the account alone")
	assert.Equal(t, "tasks/for-bob", toBob[0].Path)
	toAlice, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Assignee: "alice"})
	require.NoError(t, err)
	assert.Empty(t, toAlice, "an account nothing is addressed to lists nothing")

	// A changed write of bob's task with the addressee named empty: nobody's from now on, at the next version. The file
	// changes with it — the key leaves the frontmatter — and a write of an unchanged file is a no-op, whatever its
	// properties say.
	c, err = r.GetConceptOf(ctx, b, "tasks/for-bob")
	require.NoError(t, err)
	c.Assignee = ""
	c.Body, c.Content = c.Body+" again", c.Content+"\n"
	c.ContentHash = standInHash(c.Content)
	_, err = r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	toBob, err = r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Assignee: "bob"})
	require.NoError(t, err)
	assert.Empty(t, toBob, "cleared by the write that names it empty")
	c, err = r.GetConceptOf(ctx, b, "tasks/for-bob")
	require.NoError(t, err)
	assert.Empty(t, c.Assignee)
}

// A file that carries the addressee in another form than one login is refused by the one write before anything is
// written: an unknown path stays unknown, a stored task stands as it was, and no audit row names it.
func taskAssigneeMalformedIsRefused(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "malformed")
	c := assignedTask(b, "tasks/a-list", "bob", 1)
	c.AssigneeBad = true
	_, err := r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{Audit: &store.AuditRow{TokenID: tokenID(1), Actor: actorAgent, Action: "task.assign"}})
	require.ErrorIs(t, err, store.ErrBadTaskAssign)
	_, err = r.GetConceptOf(ctx, b, "tasks/a-list")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing was written")
	assert.Empty(t, auditRowsOfAction(t, r, "task.assign"), "a refused write writes no row")

	id := seedTask(t, r, b, "tasks/b-standing")
	c, err = r.GetConceptOf(ctx, b, "tasks/b-standing")
	require.NoError(t, err)
	before := c.Version
	c.Assignee, c.AssigneeBad = "bob", true
	_, err = r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
	require.ErrorIs(t, err, store.ErrBadTaskAssign)
	c, err = r.GetConceptOf(ctx, b, "tasks/b-standing")
	require.NoError(t, err)
	assert.Equal(t, before, c.Version, "the stored task stands as it was")
	assert.Empty(t, c.Assignee)
	assert.False(t, hasLease(t, r, id), "and no lease was taken")
}

// A task stored without the property is addressed to nobody: no account's listing names it, and the queue hands it
// to any account and to a token of the installation alike.
func taskWithoutAssigneeIsAddressedToNobody(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "nobody")
	seedTask(t, r, b, "tasks/open")
	toBob, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Assignee: "bob"})
	require.NoError(t, err)
	assert.Empty(t, toBob)
	got, ok := claimNextAs(t, r, b, "", "bob", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/open", got.Path, "an account's token takes a task addressed to nobody")
}

// The queue passes over a task addressed to another account, as over a blocked or a busy one, and takes the next
// that is ready for the caller: the addressee's own, or nobody's. A token of the installation — no account — is
// handed nobody's alone.
func claimNextReadyTaskPassesOverAnotherAddressed(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "queue-addressed")
	for _, s := range []struct{ path, login string }{
		{"tasks/a-for-bob", "bob"}, {"tasks/b-open", ""}, {"tasks/c-for-alice", "alice"}, {"tasks/d-for-bob", "bob"},
	} {
		rank := int64(len(s.path))
		c := taskConcept(b.ID, s.path, okf.TaskOpen, "seeded")
		c.Assignee, c.Rank = s.login, &rank
		_, err := r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
		require.NoError(t, err)
	}

	got, ok := claimNextAs(t, r, b, "", "alice", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/b-open", got.Path, "bob's is passed over; nobody's is ready for alice")
	got, ok = claimNextAs(t, r, b, "", "alice", tokenID(1), "w1")
	require.True(t, ok)
	assert.Equal(t, "tasks/c-for-alice", got.Path, "her own")
	_, ok = claimNextAs(t, r, b, "", "alice", tokenID(1), "w1")
	assert.False(t, ok, "nothing else is alice's")

	got, ok = claimNextAs(t, r, b, "", "bob", tokenID(2), "w2")
	require.True(t, ok)
	assert.Equal(t, "tasks/a-for-bob", got.Path, "the first of bob's, in the board's order")
	_, ok = claimNextAs(t, r, b, "", "", tokenID(3), "w3")
	assert.False(t, ok, "a token of the installation is handed none of the addressed ones")
	got, ok = claimNextAs(t, r, b, "", "bob", tokenID(2), "w2")
	require.True(t, ok)
	assert.Equal(t, "tasks/d-for-bob", got.Path)
}

// The tasks addressed to nobody are a listing of their own: TypedQuery.Unassigned keeps them alone — beside the
// prefix, the statuses and the cursor, as an addressee's is — and the addressee's listing and the one of every task
// answer as they did. The mix — an addressee beside the flag — never reaches the store: the service refuses it.
func taskOfNoAddresseeIsListedAlone(t *testing.T, r store.Store) {
	t.Helper()
	ctx := t.Context()
	b := seedBundle(t, r, "nobody-listed")
	for _, s := range []struct {
		path, login string
	}{{"tasks/a-for-bob", "bob"}, {"tasks/b-for-alice", "alice"}} {
		c := assignedTask(b, s.path, s.login, int64(len(s.path)))
		_, err := r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
		require.NoError(t, err)
	}
	seedTask(t, r, b, "tasks/c-for-anyone")

	nobody, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Unassigned: true})
	require.NoError(t, err)
	require.Len(t, nobody, 1, "one of the three is addressed to nobody")
	assert.Equal(t, "tasks/c-for-anyone", nobody[0].Path)
	assert.Empty(t, nobody[0].Assignee)
	all, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{})
	require.NoError(t, err)
	assert.Len(t, all, 3, "neither named: every task, as before")
	toBob, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Assignee: "bob"})
	require.NoError(t, err)
	require.Len(t, toBob, 1, "an addressee's listing is as it was")
	assert.Equal(t, "tasks/a-for-bob", toBob[0].Path)

	// Under a prefix the nobody's are read as an addressee's are, and a cursor past the last row ends the listing.
	under, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Unassigned: true, Prefix: "tasks/c"})
	require.NoError(t, err)
	require.Len(t, under, 1)
	assert.Equal(t, "tasks/c-for-anyone", under[0].Path)
	past, err := r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Unassigned: true, After: "tasks/c-for-anyone"})
	require.NoError(t, err)
	assert.Empty(t, past, "the cursor names a place in the nobody's listing alone")

	// The flag follows the column: a task addressed by a write leaves the listing, one cleared by a write enters it.
	c, err := r.GetConceptOf(ctx, b, "tasks/c-for-anyone")
	require.NoError(t, err)
	c.Assignee = "bob"
	_, err = r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	nobody, err = r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Unassigned: true})
	require.NoError(t, err)
	assert.Empty(t, nobody, "addressed by the write: nobody's no more")
	c, err = r.GetConceptOf(ctx, b, "tasks/a-for-bob")
	require.NoError(t, err)
	c.Assignee, c.Body, c.Content = "", c.Body+" again", c.Content+"\n"
	c.ContentHash = standInHash(c.Content)
	_, err = r.UpsertConceptIn(ctx, c, b, actorAgent, store.WriteOptions{})
	require.NoError(t, err)
	nobody, err = r.ListConceptsByType(ctx, b.Slug, okf.TaskType, store.TypedQuery{Unassigned: true})
	require.NoError(t, err)
	require.Len(t, nobody, 1, "cleared by the write: nobody's from now on")
	assert.Equal(t, "tasks/a-for-bob", nobody[0].Path)
}
