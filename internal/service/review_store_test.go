package service

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The review of a stored bundle comes from the lint the hygiene makes and from memory_list's listing: the
// hygiene's own counts beside it, a version and an age a candidate, and a foreign bundle as an unknown one.
func TestReviewHygieneOfAStoredBundle(t *testing.T) {
	var logs bytes.Buffer
	svc := New(teststore.Store(t), nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	writer := token(t, svc, store.ScopeWrite)
	for _, f := range hygieneFiles {
		_, _, err := svc.PutConcept(t.Context(), writer, "kb", f.path, f.content)
		require.NoError(t, err, f.path)
	}
	reader := token(t, svc, store.ScopeRead)
	h, rev, err := svc.ReviewHygiene(t.Context(), reader, "kb", ReviewAll)
	require.NoError(t, err)
	hygiene, err := svc.Hygiene(t.Context(), reader, "kb")
	require.NoError(t, err)
	assert.Equal(t, hygiene.HygieneSummary, h.HygieneSummary, "the hygiene beside the review is Hygiene's own")

	paths := make([]string, len(rev.Candidates))
	for i, c := range rev.Candidates {
		paths[i] = c.Path
		assert.Positive(t, c.Version, c.Path)
		assert.GreaterOrEqual(t, c.Reasons[0].Figures.AgeDays, 0, c.Path)
	}
	assert.Equal(t, []string{"services/joy", "run/notes", "services/alone", "run/deploy"}, paths)
	assert.Equal(t, map[ReviewReason]int{"stale": 1, "shared_title": 0, "superseded_loop": 0, "links_to_deprecated": 0, "island": 2, "dangling_link": 1}, rev.ByReason)
	assert.Equal(t, 4, rev.Total)

	_, one, err := svc.ReviewHygiene(t.Context(), reader, "kb", "island")
	require.NoError(t, err)
	require.Len(t, one.Candidates, 2)
	assert.Equal(t, "run/notes", one.Candidates[0].Path)
	assert.Equal(t, "services/alone", one.Candidates[1].Path)
	assert.Equal(t, rev.ByReason, one.ByReason, "the figures are the bundle's")

	// The token's restriction: a foreign bundle is not found, and an unknown review is refused.
	_, _, err = svc.PutConcept(t.Context(), writer, "other", "notes/jotted", "---\ntype: Note\ntitle: jotted\n---\n# jotted\n")
	require.NoError(t, err)
	_, restricted, err := svc.CreateToken(t.Context(), "admin", "other-only", []string{store.ScopeRead}, []string{"other"})
	require.NoError(t, err)
	_, _, err = svc.ReviewHygiene(t.Context(), restricted, "kb", ReviewAll)
	require.ErrorIs(t, err, ErrNoBundle, "a foreign bundle answers like an unknown one")
	_, _, err = svc.ReviewHygiene(t.Context(), reader, "kb", "near")
	require.ErrorIs(t, err, ErrUnknownReview)

	// Identifiers and figures alone leave the service, and no log line carries more.
	raw, err := json.Marshal(rev)
	require.NoError(t, err)
	for _, secret := range hygieneSecrets {
		assert.NotContains(t, string(raw), secret)
		assert.NotContains(t, logs.String(), secret)
	}
}
