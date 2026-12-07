package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// reviewedFile is a human-reviewed runbook: generated on the 9th, verified
// on the 10th of November 2026.
const reviewedFile = `---
type: Playbook
title: Restore
description: How to restore
generated: { by: human:svetlovtech, at: 2026-11-09T13:47:00Z }
verified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }
---
# Restore

Stop the service first.
`

func generatedAt(t *testing.T, v *ConceptView) string {
	t.Helper()
	c, err := okf.ParseConcept(v.Path, "", []byte(v.Content))
	require.NoError(t, err)
	require.NotNil(t, c.Generated)
	return c.Generated.At.Format("2006-01-02T15:04:05Z07:00")
}

// A `verified` event is a person's word that they read the text, and the
// file is believed: a write that adds or changes one takes `admin`, on a
// new concept and on a stored one. An unchanged list passes, and so does
// a removal. Without the rule a token with `write` dressed its own text as
// human-reviewed.
func TestVerifiedIsWrittenByAdminOnly(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	admin := token(t, svc, store.ScopeWrite, store.ScopeAdmin)
	// A new concept with a verification is not a write token's to store.
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "runbooks/restore", reviewedFile)
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "verified")
	// The refusal names the scope and nothing else: it is not the bundle's.
	// (Until 2026-12-03 it read "token may not access this bundle: a
	// verified event is added or changed, …".)
	assert.Equal(t, `capsa: a verified event is added or changed, and only an "admin" token writes one`, err.Error())
	_, err = svc.GetConcept(t.Context(), writer, f.slug, "runbooks/restore")
	require.ErrorIs(t, err, ErrNoBundle, "nothing was stored: not even the bundle, the refusal is inside the write's transaction")

	// An admin's is.
	_, _, err = svc.PutConcept(t.Context(), admin, f.slug, "runbooks/restore", reviewedFile)
	require.NoError(t, err)
	assert.Equal(t, okf.TrustHumanReviewed, mustGet(t, svc, writer, f.slug, "runbooks/restore").TrustTier)

	// On the stored concept: another event, or one more, is refused.
	for name, content := range map[string]string{
		"changed": strings.Replace(reviewedFile, "human:reviewer", "human:mallory", 1),
		"added":   strings.Replace(reviewedFile, "verified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }", "verified: [{ by: human:reviewer, at: 2026-11-10T00:00:00Z }, { by: human:mallory, at: 2026-11-10T00:00:00Z }]", 1),
		"later":   strings.Replace(reviewedFile, "2026-11-10T00:00:00Z }", "2026-11-11T00:00:00Z }", 1),
	} {
		_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "runbooks/restore", content)
		require.ErrorIs(t, err, ErrForbidden, name)
	}
	assert.Equal(t, okf.TrustHumanReviewed, mustGet(t, svc, writer, f.slug, "runbooks/restore").TrustTier, "the badge is as the admin left it")

	// The same events, written another way, are the same events.
	same := strings.Replace(reviewedFile, "verified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }", "verified:\n  by: human:reviewer\n  at: 2026-11-10T00:00:00Z", 1)
	v, _, err := svc.PutConcept(t.Context(), writer, f.slug, "runbooks/restore", same)
	require.NoError(t, err, "the list is unchanged")
	assert.True(t, v.Changed, "the file is another: stored as the token's generation")

	// A removal passes: nobody is made more trusted by it.
	removed := strings.Replace(same, "verified:\n  by: human:reviewer\n  at: 2026-11-10T00:00:00Z\n", "", 1)
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "runbooks/restore", removed)
	require.NoError(t, err)
	assert.Equal(t, okf.TrustUnverified, mustGet(t, svc, writer, f.slug, "runbooks/restore").TrustTier)
}

// A put whose text differs from the stored file while `generated.at` did
// not move is a new generation capsa authors: it stamps generated.at, and
// the concept reads as unverified until a person confirms it again. An
// identical re-put is a no-op and keeps the badge; a re-publish that only
// moved the stamp is stored as sent, not stamped again; a caller that moved
// the stamp forward declared the generation itself; a file without
// `verified` is never stamped; an admin's changed text loses the badge as
// anyone's does.
func TestAChangedPutUnverifies(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	admin := token(t, svc, store.ScopeWrite, store.ScopeAdmin)
	_, _, err := svc.PutConcept(t.Context(), admin, f.slug, "runbooks/restore", reviewedFile)
	require.NoError(t, err)
	const stamp = "2026-11-09T13:47:00Z"

	// An identical re-put: nothing changes, the badge stays.
	v, _, err := svc.PutConcept(t.Context(), writer, f.slug, "runbooks/restore", reviewedFile)
	require.NoError(t, err)
	assert.False(t, v.Changed)
	assert.Equal(t, okf.TrustHumanReviewed, v.TrustTier)

	// The same frontmatter, one paragraph replaced: a new generation.
	v, _, err = svc.PutConcept(t.Context(), writer, f.slug, "runbooks/restore", strings.Replace(reviewedFile, "Stop the service first.", "Start the service first.", 1))
	require.NoError(t, err)
	require.True(t, v.Changed)
	assert.Equal(t, okf.TrustUnverified, v.TrustTier, "text no person read is not human-reviewed")
	assert.NotEqual(t, stamp, generatedAt(t, v), "capsa moved the stamp")
	assert.Contains(t, v.Content, "verified: { by: human:reviewer, at: 2026-11-10T00:00:00Z }", "the event is kept: it is history")

	// A re-publish of the exported file that only moved the stamp: stored
	// as sent, and not stamped again.
	republished := strings.Replace(v.Content, generatedAt(t, v), "2027-01-01T00:00:00Z", 1)
	require.NotEqual(t, v.Content, republished)
	v, _, err = svc.PutConcept(t.Context(), admin, f.slug, "runbooks/restore", republished)
	require.NoError(t, err)
	require.True(t, v.Changed, "the file differs")
	assert.Equal(t, "2027-01-01T00:00:00Z", generatedAt(t, v), "the sender's stamp stands")

	// A caller that moves the stamp forward declares the generation: its
	// stamp stands.
	declared := strings.Replace(reviewedFile, stamp, "2026-12-01T00:00:00Z", 1)
	declared = strings.Replace(declared, "Stop the service first.", "Start the service first.", 1)
	v, _, err = svc.PutConcept(t.Context(), admin, f.slug, "runbooks/restore", declared)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-01T00:00:00Z", generatedAt(t, v), "the caller's stamp, not capsa's")
	assert.Equal(t, okf.TrustUnverified, v.TrustTier, "the event is before the generation")

	// A file without verified events is not stamped: nothing to un-verify.
	plain := "---\ntype: Note\n---\nfirst\n"
	_, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/plain", plain)
	require.NoError(t, err)
	v, _, err = svc.PutConcept(t.Context(), writer, f.slug, "notes/plain", plain+"second\n")
	require.NoError(t, err)
	assert.NotContains(t, v.Content, "generated:", "no stamp on a file nobody verified")

	// An admin's own changed text loses the badge too.
	_, _, err = svc.PutConcept(t.Context(), admin, f.slug, "runbooks/other", reviewedFile)
	require.NoError(t, err)
	v, _, err = svc.PutConcept(t.Context(), admin, f.slug, "runbooks/other", strings.Replace(reviewedFile, "Stop the service first.", "Start the service first.", 1))
	require.NoError(t, err)
	assert.Equal(t, okf.TrustUnverified, v.TrustTier)
}
