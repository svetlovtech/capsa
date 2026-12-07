package capsa

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The doctor says whose an unbounded scan is. The engine names a query shape
// by the label it read whole, never by a request; the reads of the product
// that stand are on one list (store.WholeLabelReads). After one of them the
// doctor's check of `queries.unbounded_scans` is `ok` and names the label
// with its reason, and nothing is to be run. A line of another label — a
// page over a whole label, as the control of the service's test sends — is
// a `warn` that keeps the engine's lines, capsa's own told apart in them.
// Before any of them the engine's check is `pass`, and the doctor says so.
func TestDoctorSaysWhoseUnboundedScanItIs(t *testing.T) {
	client := testdb.Another(t) // a server of this test's own: the diagnostics are a server's state, and the binary's shared one keeps what another test made
	cfg := &Config{HelixURL: client.URL(), EmbeddingsBaseURL: urlXV1, EmbeddingsModel: providerFake}
	repo, err := cfg.NewRepo(t.Context(), client)
	require.NoError(t, err)
	svc, err := cfg.NewService(repo, embed.NewFake(store.VectorDim), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	ctx := t.Context()
	_, reader, err := svc.CreateToken(ctx, "agent", "a", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	_, writer, err := svc.CreateToken(ctx, "agent", "w", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	_, err = svc.CreateBundle(ctx, "admin", "kb", "", "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "kb", "notes/a", "---\ntype: Note\ntitle: a\n---\nalpha beta\n")
	require.NoError(t, err)

	named := func() Check {
		report := mustDoctor(t, client)
		require.True(t, report.Ready, "a warning leaves it ready")
		for _, c := range report.Checks {
			if c.Name == checkUnboundedScans {
				return c
			}
		}
		return Check{Name: "none"}
	}

	quiet := named()
	require.Equal(t, StatusOK, quiet.Status, "%v", quiet)
	assert.Contains(t, quiet.Detail, "No unbounded scan", "the engine's own sentence while nothing is named: %v", quiet)

	// The read that stands: a search over every bundle with
	// include_deprecated filters nothing.
	_, err = svc.Search(ctx, reader, &service.Query{Text: "alpha", IncludeNotCurrent: true})
	require.NoError(t, err)
	own := named()
	require.Equal(t, StatusOK, own.Status, "%v", own)
	assert.Contains(t, own.Detail, "every Concept node", "%v", own)
	for _, read := range store.WholeLabelReads() {
		assert.Contains(t, own.Detail, read.Label)
		assert.Contains(t, own.Detail, read.Reason)
	}
	assert.Contains(t, own.Detail, "Nothing is to be run")
	assert.Empty(t, own.Fix, "nothing to run: %v", own)

	// A line of another label: a warning that keeps the labels and their
	// counts.
	_, err = store.New(client).Rows(ctx, store.NewPage(helixdb.LabelVersion).Limit(0).Props("version"))
	require.NoError(t, err)
	foreign := named()
	require.Equal(t, StatusWarn, foreign.Status, "%v", foreign)
	assert.Contains(t, foreign.Detail, "every Version node: 1 query, last seen")
	assert.Contains(t, foreign.Detail, "every Concept node")
	assert.Contains(t, foreign.Detail, "(capsa's own)")
	assert.NotContains(t, foreign.Detail, "Nothing is to be run")
}
