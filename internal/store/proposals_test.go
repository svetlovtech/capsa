package store

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// proposed writes a pending proposal as the service does, and answers its id.
func proposed(t *testing.T, r *Repo, b *Bundle, path string) int64 {
	t.Helper()
	id, err := r.CreateProposal(t.Context(), b.ID, &ProposalDraft{
		Path: path, ExpectedVersion: 3, Episodes: []int64{7, 9}, Content: "# a\n\nthe file\n",
		TokenID: tokenID(1), Actor: actorAgent,
	}, AuditRow{TokenID: tokenID(1), Actor: actorAgent})
	require.NoError(t, err)
	require.NotZero(t, id)
	return id
}

// proposalIDs is a page's order, as the ids of its rows.
func proposalIDs(page []Proposal) []int64 {
	out := make([]int64, len(page))
	for i := range page {
		out[i] = page[i].ID
	}
	return out
}

// proposalRows is the audit log's rows of the action, oldest first.
func proposalRows(t *testing.T, r *Repo, action string) []AuditEntry {
	t.Helper()
	rows, err := r.AuditAfter(t.Context(), 0, 500)
	require.NoError(t, err)
	var out []AuditEntry
	for _, row := range rows {
		if row.Action == action {
			out = append(out, row)
		}
	}
	return out
}

// The insert answers its id: the node hangs under the bundle by HAS_PROPOSAL,
// it waits, and its audit row is written with it. An unknown bundle writes
// nothing — not a node, not a row.
func TestCreateProposal(t *testing.T) {
	r := newRepo(t)
	b := seedBundle(t, r, "proposals")
	unknown := &Bundle{ID: newUUID(), Slug: "nowhere"}

	_, err := r.CreateProposal(t.Context(), unknown.ID, &ProposalDraft{Path: "hosts/a"}, AuditRow{Actor: actorAgent})
	require.ErrorIs(t, err, ErrNotFound)
	assert.Zero(t, countNodes(t.Context(), t, r, helixdb.LabelProposal))
	assert.Empty(t, proposalRows(t, r, ActionProposalCreate))

	id := proposed(t, r, b, "hosts/a")
	p, found, err := r.ProposalByID(t.Context(), id)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, Proposal{
		ID: id, Bundle: "proposals", BundleID: b.ID, Path: "hosts/a", Actor: actorAgent, TokenID: tokenID(1),
		CreatedAt: p.CreatedAt, ExpectedVersion: 3, Episodes: []int64{7, 9}, State: ProposalPending,
		Content: "# a\n\nthe file\n",
	}, *p)
	assert.False(t, p.CreatedAt.IsZero())
	assert.EqualValues(t, 1, countEdges(t.Context(), t, r, helixdb.EdgeHasProposal))

	// An edit carries its op; a whole file has none — an absent property.
	op := `{"section":"Usage","append":"more"}`
	withOp, err := r.CreateProposal(t.Context(), b.ID, &ProposalDraft{
		Path: "hosts/b", Op: op, TokenID: tokenID(1), Actor: actorAgent,
	}, AuditRow{Actor: actorAgent})
	require.NoError(t, err)
	edited, found, err := r.ProposalByID(t.Context(), withOp)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, op, edited.Op)
	assert.Empty(t, edited.Episodes)

	// The row: one a proposal, under the path, with the version and the count.
	rows := proposalRows(t, r, ActionProposalCreate)
	require.Len(t, rows, 2)
	assert.Equal(t, "hosts/a", rows[0].Path)
	assert.Equal(t, actorAgent, rows[0].Actor)
	var detail map[string]any
	require.NoError(t, json.Unmarshal(rows[0].Detail, &detail))
	assert.EqualValues(t, 3, detail["expected_version"])
	assert.EqualValues(t, 2, detail["episodes"])
	assert.Len(t, detail, 2, "identifiers and a count: no content")

	// An id that is not a proposal's is not found — a task's node, an absent
	// one.
	task, _ := seedTask(t, r, b, "tasks/one")
	for _, id := range []int64{task, id + 1000} {
		_, found, err := r.ProposalByID(t.Context(), id)
		require.NoError(t, err)
		assert.False(t, found, "id %d", id)
	}
}

// The page by state is one bundle's, in the order of the nodes' own ids:
// oldest first after a cursor, newest first down from the head, and a row of
// another bundle is never on it. A row carries no content.
func TestListProposals(t *testing.T) {
	r := newRepo(t)
	one := seedBundle(t, r, "one")
	two := seedBundle(t, r, "two")
	p1 := proposed(t, r, one, "hosts/a")
	p2 := proposed(t, r, one, "hosts/b")
	p3 := proposed(t, r, one, "hosts/c")
	p4 := proposed(t, r, one, "hosts/d")
	q1 := proposed(t, r, two, "hosts/e")
	decided, err := r.DecideProposal(t.Context(), p4, one.ID, "hosts/d", ProposalPublished, AuditRow{Actor: ScopeAdmin})
	require.NoError(t, err)
	require.True(t, decided)

	page, err := r.ListProposals(t.Context(), one.ID, ProposalPending, 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []int64{p1, p2, p3}, proposalIDs(page))
	assert.Empty(t, page[0].Content, "a page carries no content")

	// After a cursor: the rows that follow the last one shown.
	page, err = r.ListProposals(t.Context(), one.ID, ProposalPending, p1, 10)
	require.NoError(t, err)
	assert.Equal(t, []int64{p2, p3}, proposalIDs(page))

	// Newest first, two pages down from the head.
	page, err = r.RecentProposals(t.Context(), one.ID, ProposalPending, 0, 2)
	require.NoError(t, err)
	assert.Equal(t, []int64{p3, p2}, proposalIDs(page))
	page, err = r.RecentProposals(t.Context(), one.ID, ProposalPending, p2, 2)
	require.NoError(t, err)
	assert.Equal(t, []int64{p1}, proposalIDs(page))

	// Every state when none is given; another bundle's page is its own.
	page, err = r.ListProposals(t.Context(), one.ID, "", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []int64{p1, p2, p3, p4}, proposalIDs(page))
	page, err = r.RecentProposals(t.Context(), two.ID, ProposalPending, 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []int64{q1}, proposalIDs(page))
}

// The decision is guarded: it lands once, with its row, and a request sent
// again answers that the proposal is decided and writes nothing — the audit
// log holds one row. Another bundle's, another path's and an unknown id are
// not found; a word that is no decision is refused before anything is sent.
func TestDecideProposal(t *testing.T) {
	r := newRepo(t)
	one := seedBundle(t, r, "one")
	two := seedBundle(t, r, "two")
	p1 := proposed(t, r, one, "hosts/a")
	p2 := proposed(t, r, one, "hosts/b")
	before := len(proposalRows(t, r, ActionProposalDecide))

	decided, err := r.DecideProposal(t.Context(), p1, one.ID, "hosts/a", ProposalPublished, AuditRow{Actor: ScopeAdmin})
	require.NoError(t, err)
	assert.True(t, decided)
	got, found, err := r.ProposalByID(t.Context(), p1)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, ProposalPublished, got.State)
	assert.Equal(t, ScopeAdmin, got.DecidedBy)
	require.NotNil(t, got.DecidedAt)
	assert.False(t, got.DecidedAt.IsZero())
	assert.Equal(t, "# a\n\nthe file\n", got.Content, "a decided node keeps its content")

	// Again — the other word too: answered, nothing written.
	for _, word := range []string{ProposalPublished, ProposalRefused} {
		decided, err := r.DecideProposal(t.Context(), p1, one.ID, "hosts/a", word, AuditRow{Actor: ScopeAdmin})
		require.NoError(t, err)
		assert.False(t, decided, "%s again", word)
	}
	got, found, err = r.ProposalByID(t.Context(), p1)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, ProposalPublished, got.State)

	// A refusal is the other decision.
	decided, err = r.DecideProposal(t.Context(), p2, one.ID, "hosts/b", ProposalRefused, AuditRow{Actor: ScopeAdmin})
	require.NoError(t, err)
	assert.True(t, decided)
	got, found, err = r.ProposalByID(t.Context(), p2)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, ProposalRefused, got.State)

	// The rows: two, one a decision, under the path.
	rows := proposalRows(t, r, ActionProposalDecide)
	require.Len(t, rows, before+2)
	assert.Equal(t, "hosts/a", rows[before].Path)
	assert.Equal(t, ScopeAdmin, rows[before].Actor)
	var detail map[string]any
	require.NoError(t, json.Unmarshal(rows[before].Detail, &detail))
	assert.Equal(t, map[string]any{"proposal": float64(p1), "decision": ProposalPublished}, detail)

	// A word that is no decision: refused here, nothing sent.
	p3 := proposed(t, r, one, "hosts/c")
	_, err = r.DecideProposal(t.Context(), p3, one.ID, "hosts/c", "maybe", AuditRow{Actor: ScopeAdmin})
	require.ErrorIs(t, err, ErrInvalidProposalDecision)
	got, found, err = r.ProposalByID(t.Context(), p3)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, ProposalPending, got.State)

	// Not this bundle's, not this path's, not there: not found, nothing
	// written.
	unknown := &Bundle{ID: newUUID(), Slug: "nowhere"}
	for _, tc := range []struct {
		name     string
		id       int64
		bundleID string
		path     string
	}{
		{name: "another bundle's id", id: p3, bundleID: two.ID, path: "hosts/c"},
		{name: "a bundle that is gone", id: p3, bundleID: unknown.ID, path: "hosts/c"},
		{name: "another path", id: p3, bundleID: one.ID, path: "hosts/z"},
		{name: "an unknown id", id: p3 + 1000, bundleID: one.ID, path: "hosts/c"},
	} {
		_, err := r.DecideProposal(t.Context(), tc.id, tc.bundleID, tc.path, ProposalRefused, AuditRow{Actor: ScopeAdmin})
		require.ErrorIs(t, err, ErrNotFound, tc.name)
	}
	got, found, err = r.ProposalByID(t.Context(), p3)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, ProposalPending, got.State)
	require.Len(t, proposalRows(t, r, ActionProposalDecide), before+2)
}

// A bundle's delete drops its proposals through their edge, and nobody else's.
func TestDeleteBundleDropsProposals(t *testing.T) {
	r := newRepo(t)
	one := seedBundle(t, r, "drops-one")
	two := seedBundle(t, r, "drops-two")
	mine := proposed(t, r, one, "hosts/a")
	theirs := proposed(t, r, two, "hosts/b")
	require.EqualValues(t, 2, countNodes(t.Context(), t, r, helixdb.LabelProposal))

	require.NoError(t, r.DeleteBundle(t.Context(), one.Slug, &AuditRow{Actor: ScopeAdmin, Action: "bundle.delete", Extra: map[string]any{"slug": one.Slug}}))
	assert.EqualValues(t, 1, countNodes(t.Context(), t, r, helixdb.LabelProposal))
	_, found, err := r.ProposalByID(t.Context(), mine)
	require.NoError(t, err)
	assert.False(t, found)
	_, found, err = r.ProposalByID(t.Context(), theirs)
	require.NoError(t, err)
	assert.True(t, found)
}
