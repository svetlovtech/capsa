package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A receipt is the addressee's answer to an assign: seen, or declined with a reason — two lines of the file's
// frontmatter, a new version through the one write, one audit row of identifiers alone; a second receipt is a new
// version with the last in the file; the views that carry the addressee carry the receipt and its reason.
func TestTaskReceiptIsTheAddresseesAnswer(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	for _, login := range []string{"bob", "ada"} {
		_, err := svc.console.AddUser(t.Context(), "cli:user", login, testPassword)
		require.NoError(t, err)
	}
	toBob, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for bob", Assign: "bob"})
	require.NoError(t, err)
	bobs := token(t, svc, store.ScopeWrite)
	bobs.UserLogin = "bob" // the token was made for the addressee's account

	// The addressee's token alone answers: the installation's token, another account's, and a malformed receipt
	// are refused before anything is written.
	const reason = "I hold no grant on the base this needs"
	for name, tc := range map[string]struct {
		tok       *store.Token
		path      string
		kind, why string
		want      error
	}{
		"the installation's token":   {writer, toBob.Path, okf.ReceiptSeen, "", ErrForbidden},
		"another account's token":    {token(t, svc, store.ScopeWrite), toBob.Path, okf.ReceiptSeen, "", ErrForbidden},
		"a decline without a reason": {bobs, toBob.Path, okf.ReceiptDeclined, "  ", ErrInvalidTask},
		"a decline past the bound":   {bobs, toBob.Path, okf.ReceiptDeclined, strings.Repeat("r", taskReasonMax+1), ErrInvalidTask},
		"a seen with a reason":       {bobs, toBob.Path, okf.ReceiptSeen, reason, ErrInvalidTask},
		"a kind that is not one":     {bobs, toBob.Path, "accepted", "", ErrInvalidTask},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.ReceiptTask(t.Context(), tc.tok, "kb", tc.path, tc.kind, tc.why)
			require.ErrorIs(t, err, tc.want)
		})
	}
	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Equal(t, toBob.Version, stored.Version, "a refused receipt writes no version")
	assert.NotContains(t, stored.Content, okf.ReceiptKey, "and no line")

	// Seen: the line in the file, a new version, the status untouched, one row of identifiers.
	v, err := svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptSeen, "")
	require.NoError(t, err)
	assert.Equal(t, okf.ReceiptSeen, v.Receipt)
	assert.Empty(t, v.ReceiptReason)
	assert.Equal(t, okf.TaskOpen, v.Status, "the status is not the receipt's to move")
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Equal(t, toBob.Version+1, stored.Version, "a receipt is a new version")
	assert.Contains(t, stored.Content, okf.ReceiptKey+": "+okf.ReceiptSeen+"\n")
	assert.NotContains(t, stored.Content, okf.ReceiptReasonKey)
	row := mustAudit(t, f.repo, store.ActionTaskReceipt, toBob.Path)
	assert.Contains(t, string(row.Detail), `"receipt": "seen"`, "the row carries the kind alone")

	// Declined with a reason: the reason in the file, and in no row of the audit log.
	v, err = svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptDeclined, " "+reason+" ")
	require.NoError(t, err)
	assert.Equal(t, okf.ReceiptDeclined, v.Receipt)
	assert.Equal(t, reason, v.ReceiptReason, "trimmed as the file keeps it")
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Equal(t, toBob.Version+2, stored.Version, "the last stands in the file")
	assert.Contains(t, stored.Content, okf.ReceiptKey+": "+okf.ReceiptDeclined+"\n")
	assert.Contains(t, stored.Content, okf.ReceiptReasonKey+": "+reason+"\n")
	for _, e := range auditEntries(t, f.repo) {
		assert.NotContains(t, string(e.Detail), reason, "the reason reaches no audit row")
	}
	assert.True(t, slicesContains(store.ChangeKinds(), store.ActionTaskReceipt), "the feed shows a receipt")

	// The listing of the addressee shows the receipt and its reason; another task carries neither.
	anyone, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for anyone"})
	require.NoError(t, err)
	rows, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	byPath := map[string]TaskView{}
	for _, r := range rows {
		byPath[r.Path] = r
	}
	assert.Equal(t, okf.ReceiptDeclined, byPath[toBob.Path].Receipt)
	assert.Equal(t, reason, byPath[toBob.Path].ReceiptReason, "the assigner reads the answer where the task stands")
	assert.Empty(t, byPath[anyone.Path].Receipt)

	// A task addressed to nobody takes no receipt.
	_, err = svc.ReceiptTask(t.Context(), bobs, "kb", anyone.Path, okf.ReceiptSeen, "")
	require.ErrorIs(t, err, ErrInvalidTask)

	// A retried receipt of unchanged content is the no-op success a retried write is.
	v, err = svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptDeclined, reason)
	require.NoError(t, err)
	assert.Equal(t, toBob.Version+2, v.Version, "no version for the same content")
}

// A receipt stands under the rule of the lease as every write of a Task does: a live lease of ANOTHER token — the
// same account's too — refuses it and leaves the lease untouched; the addressee's own live lease allows it.
func TestTaskReceiptUnderTheLease(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	_, err := svc.console.AddUser(t.Context(), "cli:user", "bob", testPassword)
	require.NoError(t, err)
	toBob, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for bob", Assign: "bob"})
	require.NoError(t, err)
	bobs := token(t, svc, store.ScopeWrite)
	bobs.UserLogin = "bob" // the token was made for the addressee's account
	other := token(t, svc, store.ScopeWrite)
	other.UserLogin = "bob" // another token of the same account

	_, err = svc.ClaimTask(t.Context(), bobs, "kb", toBob.Path, "")
	require.NoError(t, err, "the addressee's claim is as any claim")
	_, err = svc.ReceiptTask(t.Context(), other, "kb", toBob.Path, okf.ReceiptSeen, "")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "held by another token", "the refusal is the lease's own sentence")
	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.NotContains(t, stored.Content, okf.ReceiptKey, "nothing is written")
	rows, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].Lease, "the lease stands")

	// The holder's own receipt is written under its live lease; the status in progress survives it.
	v, err := svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptDeclined, "not before the fix lands")
	require.NoError(t, err)
	assert.Equal(t, okf.ReceiptDeclined, v.Receipt)
	assert.Equal(t, okf.TaskInProgress, v.Status, "the status in progress survives the receipt")
}

func slicesContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
