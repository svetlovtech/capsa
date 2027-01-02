package service

import (
	"encoding/json"
	"slices"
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
		"a reason of two lines":      {bobs, toBob.Path, okf.ReceiptDeclined, "one\ntwo", ErrInvalidTask},
		"a reason with a return":     {bobs, toBob.Path, okf.ReceiptDeclined, "one\rtwo", ErrInvalidTask},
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
	assert.True(t, slices.Contains(store.ChangeKinds(), store.ActionTaskReceipt), "the feed shows a receipt")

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

// The whole-document write of a Task is asked the addressee's rule the line edit meets by refusing the keys: the
// receipt is compared with the STORED task's. Another account's token — and the installation's — changes it and is
// refused, the file unchanged and no row written; the same token leaves both as they stand and its write of the
// body lands; the addressee's token changes it and it lands; a task addressed to nobody takes none; a line edit
// writes no addressee.
func TestTaskReceiptOnTheWholeDocumentWrite(t *testing.T) {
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
	adas := token(t, svc, store.ScopeWrite)
	adas.UserLogin = "ada"

	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	const lines = okf.ReceiptKey + ": " + okf.ReceiptDeclined + "\n" + okf.ReceiptReasonKey + ": no time\n"
	withReceipt := strings.Replace(stored.Content, okf.AssignKey+": bob\n", okf.AssignKey+": bob\n"+lines, 1)
	require.NotEqual(t, stored.Content, withReceipt, "the file names the addressee's line")
	rows := len(auditEntries(t, f.repo))

	// Another account's token, and the installation's: refused, the file unchanged, no row.
	for name, tok := range map[string]*store.Token{"another account's": adas, "the installation's": writer} {
		_, _, err := svc.PutConcept(t.Context(), tok, "kb", toBob.Path, withReceipt)
		require.ErrorIs(t, err, ErrForbidden, name)
	}
	after, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Equal(t, stored.Content, after.Content, "nothing is written")
	assert.Len(t, auditEntries(t, f.repo), rows, "and no row")

	// A task addressed to nobody takes no receipt by this door either.
	anyone, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for anyone"})
	require.NoError(t, err)
	file, err := svc.GetConcept(t.Context(), writer, "kb", anyone.Path)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), bobs, "kb", anyone.Path, strings.Replace(file.Content, "\n---\n", "\n"+lines+"---\n", 1))
	require.ErrorIs(t, err, ErrInvalidTask)

	// The addressee's token: it lands.
	v, _, err := svc.PutConcept(t.Context(), bobs, "kb", toBob.Path, withReceipt)
	require.NoError(t, err)
	assert.Equal(t, okf.ReceiptDeclined, v.Receipt)
	assert.Equal(t, "no time", v.ReceiptReason)

	// Another writer edits the body, the receipt as it stands: the write lands. The reason changed: refused.
	changed := strings.Replace(withReceipt, okf.ReceiptReasonKey+": no time", okf.ReceiptReasonKey+": never", 1)
	_, _, err = svc.PutConcept(t.Context(), adas, "kb", toBob.Path, changed)
	require.ErrorIs(t, err, ErrForbidden)
	v, _, err = svc.PutConcept(t.Context(), adas, "kb", toBob.Path, withReceipt+"A line of the body.\n")
	require.NoError(t, err)
	assert.Equal(t, "no time", v.ReceiptReason, "the receipt stands as it was")

	// A line edit writes no addressee: on a Task every line edit is refused whole before a key is judged — the
	// body's rule — and the key stands beside the receipt's among the model's (refuseModelKey).
	v, _, err = svc.PutConcept(t.Context(), bobs, "kb", toBob.Path, withReceipt+"A line of the body.\n")
	require.NoError(t, err)
	_, _, err = svc.EditConcept(t.Context(), bobs, "kb", toBob.Path, &Edit{Set: map[string]string{okf.AssignKey: "ada"}}, ExpectVersion(v.Version))
	require.ErrorIs(t, err, ErrTaskBody)
	kept, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Contains(t, kept.Content, okf.AssignKey+": bob\n", "the addressee is written by no line edit")
}

// The guard compares the two keys as the files carry them, not as the views read them: a reason beside a seen
// receipt, or beside none, is a value it sees. Another account's token — and the installation's — adds the line
// to a seen task or to one with no receipt, or changes a reason that stands there: refused with ErrForbidden, the
// file, its version and the audit log as they were; the addressee's same write lands; another writer's edit of the
// body that leaves both as they stand still lands. The views keep their rule: the reason shows with a decline
// alone.
func TestTaskReceiptGuardSeesTheReasonAsTheFileCarriesIt(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	for _, login := range []string{"bob", "ada"} {
		_, err := svc.console.AddUser(t.Context(), "cli:user", login, testPassword)
		require.NoError(t, err)
	}
	bobs := token(t, svc, store.ScopeWrite)
	bobs.UserLogin = "bob" // the token was made for the addressee's account
	adas := token(t, svc, store.ScopeWrite)
	adas.UserLogin = "ada"
	const line = okf.ReceiptReasonKey + ": later\n"
	withLine := func(content string) string { return strings.Replace(content, "\n---\n", "\n"+line+"---\n", 1) }
	asStored := func(t *testing.T, path string) *store.Concept {
		t.Helper()
		c, err := f.repo.GetConceptOf(t.Context(), f.base(t), path)
		require.NoError(t, err)
		return c
	}

	for _, tc := range []struct {
		title, name string
		seen        bool
	}{
		{"a seen task", "for bob, seen", true},
		{"a task with no receipt", "for bob, unseen", false},
	} {
		t.Run(tc.title, func(t *testing.T) {
			task, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: tc.name, Assign: "bob"})
			require.NoError(t, err)
			want := ""
			if tc.seen {
				_, err = svc.ReceiptTask(t.Context(), bobs, "kb", task.Path, okf.ReceiptSeen, "")
				require.NoError(t, err)
				want = okf.ReceiptSeen
			}
			file, err := svc.GetConcept(t.Context(), writer, "kb", task.Path)
			require.NoError(t, err)
			adding := withLine(file.Content)
			require.NotEqual(t, file.Content, adding, "the file names the frontmatter's end")

			// Another account's token, and the installation's: the line added — refused, nothing written.
			before := asStored(t, task.Path)
			rows := len(auditEntries(t, f.repo))
			for whose, tok := range map[string]*store.Token{"another account's": adas, "the installation's": writer} {
				_, _, err := svc.PutConcept(t.Context(), tok, "kb", task.Path, adding)
				require.ErrorIs(t, err, ErrForbidden, whose)
			}
			after := asStored(t, task.Path)
			assert.Equal(t, before.Content, after.Content, "the file as it was")
			assert.Equal(t, before.Version, after.Version, "its version too")
			assert.Len(t, auditEntries(t, f.repo), rows, "and no row")

			// The addressee's same write lands; the views read the reason with a decline alone.
			v, _, err := svc.PutConcept(t.Context(), bobs, "kb", task.Path, adding)
			require.NoError(t, err)
			assert.Equal(t, want, v.Receipt)
			assert.Empty(t, v.ReceiptReason, "the views keep their rule")

			// A reason stands beside the kind now, or beside no kind: another account changes it — refused.
			before = asStored(t, task.Path)
			rows = len(auditEntries(t, f.repo))
			_, _, err = svc.PutConcept(t.Context(), adas, "kb", task.Path, strings.Replace(adding, line, okf.ReceiptReasonKey+": never\n", 1))
			require.ErrorIs(t, err, ErrForbidden)
			after = asStored(t, task.Path)
			assert.Equal(t, before.Content, after.Content, "the reason as it stands")
			assert.Equal(t, before.Version, after.Version)
			assert.Len(t, auditEntries(t, f.repo), rows)

			// Another writer edits the body, both as they stand: it lands.
			_, _, err = svc.PutConcept(t.Context(), adas, "kb", task.Path, adding+"A line of the body.\n")
			require.NoError(t, err)
			assert.Contains(t, asStored(t, task.Path).Content, line, "the reason stands")
		})
	}
}

// A receipt goes with the addressee it answered: Bob declines, the task is reassigned to Ada — the file carries no
// receipt and Ada's listing shows no reason; a cleared addressee takes it too; the same addressee written again
// keeps it.
func TestAssignTakesTheReceiptWithTheAddressee(t *testing.T) {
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
	bobs.UserLogin = "bob"
	_, err = svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptDeclined, "no time")
	require.NoError(t, err)

	// The same addressee again: the receipt stands.
	v, err := svc.AssignTask(t.Context(), writer, "kb", toBob.Path, "bob")
	require.NoError(t, err)
	assert.Equal(t, okf.ReceiptDeclined, v.Receipt)
	assert.Equal(t, "no time", v.ReceiptReason)

	// Reassigned to Ada: a new ask — the file carries no receipt, and her listing shows no reason.
	v, err = svc.AssignTask(t.Context(), writer, "kb", toBob.Path, "ada")
	require.NoError(t, err)
	assert.Empty(t, v.Receipt)
	assert.Empty(t, v.ReceiptReason)
	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.NotContains(t, stored.Content, okf.ReceiptKey, "no line of the receipt")
	assert.NotContains(t, stored.Content, "no time", "and no reason")
	rows, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Status: "all", Assignee: "ada"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Empty(t, rows[0].Receipt, "Ada has not answered")

	// The former addressee's answer is not his to give now; Ada's is. A cleared addressee takes hers too.
	_, err = svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptSeen, "")
	require.ErrorIs(t, err, ErrForbidden)
	adas := token(t, svc, store.ScopeWrite)
	adas.UserLogin = "ada"
	_, err = svc.ReceiptTask(t.Context(), adas, "kb", toBob.Path, okf.ReceiptDeclined, "later")
	require.NoError(t, err)
	v, err = svc.AssignTask(t.Context(), writer, "kb", toBob.Path, "")
	require.NoError(t, err)
	assert.Empty(t, v.Receipt)
	assert.Empty(t, v.ReceiptReason)
}

// A whole-file write cannot carry a receipt onto a new addressee: a reassign clears the receipt with the
// addressee it answered, so the addressee's own token putting a file that changes x-capsa-assign beside a
// receipt — kept, or changed — is refused, and nothing is written. The same addressee written again with
// the receipt as it stands still lands.
func TestAWholeFileReassignCarriesNoReceipt(t *testing.T) {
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
	const reason = "no time"
	_, err = svc.ReceiptTask(t.Context(), bobs, "kb", toBob.Path, okf.ReceiptDeclined, reason)
	require.NoError(t, err)

	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	require.Contains(t, stored.Content, okf.ReceiptKey+": "+okf.ReceiptDeclined+"\n")
	rows := len(auditEntries(t, f.repo))

	// The addressee's own token reassigns the file to Ada with his receipt kept: refused — his answer is
	// not hers to stand under her name.
	reassigned := strings.Replace(stored.Content, okf.AssignKey+": bob\n", okf.AssignKey+": ada\n", 1)
	require.NotEqual(t, stored.Content, reassigned, "the file names the addressee's line")
	_, _, err = svc.PutConcept(t.Context(), bobs, "kb", toBob.Path, reassigned)
	require.ErrorIs(t, err, ErrInvalidTask)

	// The same reassign with the receipt changed is no better: no write puts any receipt beside a new addressee.
	rewritten := strings.Replace(reassigned,
		okf.ReceiptKey+": "+okf.ReceiptDeclined+"\n"+okf.ReceiptReasonKey+": "+reason+"\n",
		okf.ReceiptKey+": "+okf.ReceiptSeen+"\n", 1)
	require.NotEqual(t, reassigned, rewritten, "the file names the receipt's lines")
	_, _, err = svc.PutConcept(t.Context(), bobs, "kb", toBob.Path, rewritten)
	require.ErrorIs(t, err, ErrInvalidTask)

	after, err := f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Equal(t, stored.Version, after.Version, "nothing is written")
	assert.Equal(t, stored.Content, after.Content, "the file as it was")
	assert.Len(t, auditEntries(t, f.repo), rows, "and no row")
	adas, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Status: "all", Assignee: "ada"})
	require.NoError(t, err)
	assert.Empty(t, adas, "Ada carries no answer she never gave")

	// The same addressee written again, the receipt as it stands: the write lands, as it did before the guard.
	v, _, err := svc.PutConcept(t.Context(), bobs, "kb", toBob.Path, stored.Content)
	require.NoError(t, err)
	assert.Equal(t, stored.Version, v.Version, "a retried write of unchanged content is a no-op")
}

// A view's receipt is okf's reader over the stored row — the JSON the write keeps: on the same decoded frontmatter
// receiptOf answers what (*okf.Concept).TaskReceipt answers: seen, declined with its reason, nothing without a
// receipt and nothing for a value that is not one of the two. The rule is stated in okf alone.
func TestTheViewsReceiptIsOkfsReader(t *testing.T) {
	for name, tc := range map[string]struct {
		fm           map[string]any
		kind, reason string
	}{
		"seen":                     {map[string]any{okf.ReceiptKey: "seen"}, okf.ReceiptSeen, ""},
		"declined with its reason": {map[string]any{okf.ReceiptKey: "declined", okf.ReceiptReasonKey: "no time"}, okf.ReceiptDeclined, "no time"},
		"no receipt":               {map[string]any{okf.AssignKey: "bob"}, "", ""},
		"a value that is not one":  {map[string]any{okf.ReceiptKey: "accepted", okf.ReceiptReasonKey: "no time"}, "", ""},
		"a reason beside a seen":   {map[string]any{okf.ReceiptKey: "seen", okf.ReceiptReasonKey: "no time"}, okf.ReceiptSeen, ""},
	} {
		t.Run(name, func(t *testing.T) {
			row, err := json.Marshal(tc.fm) // as conceptRow keeps a row's frontmatter
			require.NoError(t, err)
			var m map[string]any
			require.NoError(t, json.Unmarshal(row, &m))
			wantKind, wantReason := (&okf.Concept{Type: okf.TaskType, Frontmatter: m}).TaskReceipt()

			kind, reason := receiptOf(row)
			assert.Equal(t, wantKind, kind, "as okf reads the row")
			assert.Equal(t, wantReason, reason)
			assert.Equal(t, tc.kind, kind)
			assert.Equal(t, tc.reason, reason)
		})
	}
}
