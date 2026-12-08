package capsa

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The engine's lines of `queries.missing_indexes`, as its check wrote them
// on 2026-12-08 (v0.0.21): a label, the property a read filtered on and the
// index it wanted — never a request. One line is of the contract
// (Concept.key, which has a range index), one is not (Audit.at: the seek by
// a time needs no index). The doctor keeps the engine's warning — the server
// stays ready — and its lines, names the contract's index and says what
// builds it, and names nothing to run for the other.
func TestDoctorReadsTheEnginesMissingIndexes(t *testing.T) {
	const detail = "Concept.key (node range): 3 queries, last seen 2 s ago\nAudit.at (node range): 18 queries, last seen 7 s ago\n"
	warned := helixdb.Check{ID: checkMissingIndexes, Category: "queries", Status: "warn",
		Summary: "2 filters scan without an index", Detail: detail}

	r := &Report{}
	r.missingIndexes(&warned, 0)
	require.Len(t, r.Checks, 1)
	got := r.Checks[0]
	assert.Equal(t, checkMissingIndexes, got.Name)
	assert.Equal(t, StatusWarn, got.Status, "a warning leaves the server ready")
	assert.Contains(t, got.Detail, "2 filters scan without an index")
	assert.Contains(t, got.Detail, "Concept.key (node range): 3 queries, last seen 2 s ago (in the contract as "+helixdb.IdxConceptKeyRange+")")
	assert.Contains(t, got.Detail, "Audit.at (node range): 18 queries, last seen 7 s ago (not in the contract: nothing to run)")
	assert.Contains(t, got.Fix, "capsa doctor --fix")

	// Built by this run: said so, and still the engine's warning.
	r = &Report{IndexesBuilt: []string{helixdb.IdxConceptKeyRange}}
	r.missingIndexes(&warned, 0)
	assert.Equal(t, StatusWarn, r.Checks[0].Status)
	assert.Contains(t, r.Checks[0].Detail, "(in the contract as "+helixdb.IdxConceptKeyRange+": built this run)")

	// Only lines outside the contract: nothing is named to run.
	outside := warned
	outside.Detail = "Audit.at (node range): 18 queries, last seen 7 s ago"
	r = &Report{}
	r.missingIndexes(&outside, 0)
	assert.Equal(t, StatusWarn, r.Checks[0].Status)
	assert.Empty(t, r.Checks[0].Fix)

	// The engine's pass and failure are repeated as they are.
	r = &Report{}
	r.missingIndexes(&helixdb.Check{ID: checkMissingIndexes, Status: "pass", Summary: "Queries use indexes", Detail: "No missing index in 1247 recent queries."}, 0)
	assert.Equal(t, Check{Name: checkMissingIndexes, Status: StatusOK, Detail: "No missing index in 1247 recent queries."}, r.Checks[0])
	r = &Report{}
	r.missingIndexes(&helixdb.Check{ID: checkMissingIndexes, Status: "fail", Summary: "the indexes are gone", Fix: "restart"}, 0)
	assert.Equal(t, Check{Name: checkMissingIndexes, Status: StatusFailed, Detail: "the indexes are gone", Fix: "restart"}, r.Checks[0])
}

// The parser: a line of the engine's shape is read, a line of another shape
// is nobody's, and the empty lines are dropped.
func TestMissingIndexesReadTheEnginesLines(t *testing.T) {
	const detail = "Episode.happened_at (node range): 18 queries, last seen 2 s ago\nAudit.at (node range): 90 queries, last seen 7 min ago\n"
	assert.Equal(t, []store.MissingIndex{
		{Label: "Episode", Property: "happened_at", Kind: "node range", Line: "Episode.happened_at (node range): 18 queries, last seen 2 s ago"},
		{Label: "Audit", Property: "at", Kind: "node range", Line: "Audit.at (node range): 90 queries, last seen 7 min ago"},
	}, store.MissingIndexes(detail))
	assert.Equal(t, []store.MissingIndex{{Line: "12 filters scan without an index"}}, store.MissingIndexes("\n  12 filters scan without an index  \n\n"))
	assert.Empty(t, store.MissingIndexes(""))
}

// Against the engine, on a server of the test's own: a range over a property
// the contract indexes by a unique index alone (Bundle.slug) and a filter on
// a time (Audit.at) are both named by `queries.missing_indexes`, and the
// doctor says of the first that the contract indexes it and of the second
// that nothing is to be run — a warning that leaves the report ready.
func TestDoctorNamesAMissingIndexOfTheContractAndOneThatIsNot(t *testing.T) {
	client := testdb.Another(t) // a server of this test's own: the diagnostics are a server's state
	r := store.New(client)
	ctx := t.Context()
	_, err := r.CreateBundle(ctx, "kb", "kb", "", "0.3", nil, nil)
	require.NoError(t, err)
	require.NoError(t, r.Audit(ctx, "", "ann", "concept.put", "", "notes/a", nil))
	_, err = r.Rows(ctx, store.NewPage(helixdb.LabelBundle).Before("slug", "m").Props("slug"))
	require.NoError(t, err)
	_, err = r.Rows(ctx, store.NewPage(helixdb.LabelAudit).After("at", 0).Props("at"))
	require.NoError(t, err)

	report := mustDoctor(t, client)
	require.True(t, report.Ready, "a warning leaves it ready")
	for _, c := range report.Checks {
		if c.Name != checkMissingIndexes {
			continue
		}
		assert.Equal(t, StatusWarn, c.Status, "%v", c)
		assert.Contains(t, c.Detail, "Bundle.slug (node range)")
		assert.Contains(t, c.Detail, "(in the contract as "+helixdb.IdxBundleSlug)
		assert.Contains(t, c.Detail, "Audit.at (node range)")
		assert.Contains(t, c.Detail, "(not in the contract: nothing to run)")
		assert.Contains(t, c.Fix, "capsa doctor --fix")
		return
	}
	t.Fatalf("the doctor said nothing of %s: %v", checkMissingIndexes, report.Checks)
}
