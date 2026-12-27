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

// A new task may name its addressee: the login of an account the installation has, stored under x-capsa-assign and
// read back as the task's. An account the installation has not, or another form, is refused before anything is
// written — no bundle, no version — with ErrInvalidTask; a blank is no addressee.
func TestTaskCreateNamesItsAddressee(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	_, err := svc.console.AddUser(t.Context(), "cli:user", "bob", testPassword)
	require.NoError(t, err)

	for name, tc := range map[string]struct{ assign, names string }{
		"an account the installation has not": {"nobody", "nobody"},
		"another form":                        {"two words", ""},
		"a list under the key":                {"bob, ada", ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "x", Assign: tc.assign})
			require.ErrorIs(t, err, ErrInvalidTask)
			if tc.names != "" {
				assert.Contains(t, err.Error(), tc.names, "the refusal names the login")
			}
		})
	}
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	assert.Empty(t, bundles, "a refused task creates no bundle")

	// A file that carries the key in another form than one login as the accounts are named is refused by every write
	// of a Task — the linter's rule (okf.TaskAssignMalformed) is the write's: nothing is stored.
	for name, value := range map[string]string{
		"a list":                          "[bob, ada]",
		"a second line":                   "bob\n  ada",
		"a mapping":                       "{login: bob}",
		"an upper-case letter":            "Ada",
		"a space inside":                  "ada lovelace",
		"a space around in quotes":        "' ada '",
		"a character outside the grammar": "ada+l",
		"past the grammar's length":       strings.Repeat("a", 65),
	} {
		t.Run(name, func(t *testing.T) {
			content := "---\ntype: Task\nstatus: open\n" + okf.AssignKey + ": " + value + "\n---\ndo it\n"
			_, _, err := svc.PutConcept(t.Context(), writer, "kb", "tasks/malformed", content)
			require.ErrorIs(t, err, ErrBadTaskAssign)
		})
	}
	// The lookup is by the key the write would have stored under — the bundle's slug and the path —, so the
	// check reads that place and not another bundle's.
	_, err = f.repo.GetConceptOf(t.Context(), &store.Bundle{Slug: f.slug}, "tasks/malformed")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is stored under the key a malformed write would have used")

	v, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for bob", Assign: " Bob "})
	require.NoError(t, err)
	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), v.Path)
	require.NoError(t, err)
	assert.Equal(t, "bob", stored.Assignee, "the addressee as the accounts are named: lower-case, trimmed")
	assert.True(t, strings.Contains(stored.Content, okf.AssignKey+": bob\n"), "the file names it under the key")
	toBob, err := f.repo.ListConceptsByType(t.Context(), f.slug, okf.TaskType, store.TypedQuery{Assignee: "bob"})
	require.NoError(t, err)
	require.Len(t, toBob, 1)
	assert.Equal(t, v.Path, toBob[0].Path)

	// A file is judged as written: an upper-case letter is outside the grammar of a login (okf.ValidLogin), and the
	// write refuses it as the linter warns — the column never keeps a form the queue's account would not match.
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "tasks/from-a-file", "---\ntype: Task\nstatus: open\n"+okf.AssignKey+": Ada\n---\ndo it\n")
	require.ErrorIs(t, err, ErrBadTaskAssign, "the file's addressee is one login as the accounts are named")
	_, err = f.repo.GetConceptOf(t.Context(), f.base(t), "tasks/from-a-file")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is stored")

	// A file the tools wrote carries the login lower-case: an export imports back, and the column keeps the login.
	exported := stored.Content
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "tasks/imported", exported)
	require.NoError(t, err)
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), "tasks/imported")
	require.NoError(t, err)
	assert.Equal(t, "bob", stored.Assignee, "an exported file imports back with its addressee")

	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for anyone", Assign: "  "})
	require.NoError(t, err)
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), "tasks/for-anyone")
	require.NoError(t, err)
	assert.Empty(t, stored.Assignee, "a blank is no addressee")
	assert.False(t, strings.Contains(stored.Content, okf.AssignKey+":"), "and the file carries no key")
}

// An assign sets or clears the addressee of a task, under the lease's rule, with one audit row that carries the
// login alone; the listing keeps the tasks addressed to one account and names each row's addressee; a claim by
// path of a task addressed to another account is refused naming the addressee, and its addressee's claim is as
// any claim.
func TestTaskAssignAndListByAddressee(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	for _, login := range []string{"bob", "ada"} {
		_, err := svc.console.AddUser(t.Context(), "cli:user", login, testPassword)
		require.NoError(t, err)
	}
	anyone, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for anyone"})
	require.NoError(t, err)
	toBob, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for bob", Assign: "bob"})
	require.NoError(t, err)

	// The listing by the addressee, as the accounts are named; a row names its addressee.
	rows, next, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Assignee: " BOB ", Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, toBob.Path, rows[0].Path)
	assert.Equal(t, "bob", rows[0].Assign, "the row names its addressee")
	assert.Empty(t, next)
	rows, _, err = svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Empty(t, rows[0].Assign, "a task addressed to nobody carries no assign")
	_, _, err = svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Assignee: "two words"})
	require.ErrorIs(t, err, ErrInvalidTask)

	// An assign to an account the installation has not is refused before anything is written.
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "nobody")
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Contains(t, err.Error(), "nobody", "the refusal names the login")
	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), anyone.Path)
	require.NoError(t, err)
	assert.Empty(t, stored.Assignee, "nothing is written")

	// A claim by path of a task addressed to another account is refused, the addressee named: a token of the
	// installation has no account.
	_, err = svc.ClaimTask(t.Context(), writer, "kb", toBob.Path, "")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "bob", "the refusal names the addressee")
	bobs := token(t, svc, store.ScopeWrite)
	bobs.UserLogin = "bob" // the token was made for the addressee's account
	_, err = svc.ClaimTask(t.Context(), bobs, "kb", toBob.Path, "")
	require.NoError(t, err, "the addressee's claim is as any claim")

	// A claimed task is its holder's alone to assign: the refusal is the lease's own sentence.
	_, err = svc.AssignTask(t.Context(), writer, "kb", toBob.Path, "ada")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "held by another token")
	_, err = svc.AssignTask(t.Context(), bobs, "kb", toBob.Path, " Ada ")
	require.NoError(t, err)
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), toBob.Path)
	require.NoError(t, err)
	assert.Equal(t, "ada", stored.Assignee)
	assert.Contains(t, stored.Content, okf.AssignKey+": ada\n")
	assert.NotContains(t, stored.Content, okf.AssignKey+": bob")
	assert.True(t, strings.Contains(stored.Content, "status: "+okf.TaskInProgress), "the status in progress survives the assign")
	row := mustAudit(t, f.repo, store.ActionTaskAssign, toBob.Path)
	assert.Contains(t, string(row.Detail), `"assign": "ada"`, "the row carries the login alone")

	// An open task is assigned by any writer, and an empty string clears the addressee.
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "bob")
	require.NoError(t, err)
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "")
	require.NoError(t, err)
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), anyone.Path)
	require.NoError(t, err)
	assert.Empty(t, stored.Assignee, "cleared")
	assert.NotContains(t, stored.Content, okf.AssignKey+":", "the file carries no key")
	assert.True(t, slices.Contains(store.ChangeKinds(), store.ActionTaskAssign), "the feed shows an assign")
}

// A listing by an addressee with no bundle runs over every bundle the token reads — the bundles in the order of
// their slugs, each in path order — one page at a time: the cursor names the bundle the page stopped in and the
// next page goes on from there; a token restricted by base sees its bundles alone.
func TestListTasksAddressedOverEveryBundle(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	_, err := svc.console.AddUser(t.Context(), "cli:user", "bob", testPassword)
	require.NoError(t, err)
	for slug, titles := range map[string][]string{"kb": {"a", "b"}, "aaa": {"c"}} {
		for _, title := range titles {
			_, err := svc.TaskCreate(t.Context(), writer, slug, TaskInput{Title: title, Assign: "bob"})
			require.NoError(t, err)
		}
	}
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for anyone"})
	require.NoError(t, err)

	views, bundle, next, err := svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Assignee: "bob", Limit: 2})
	require.NoError(t, err)
	require.Len(t, views, 2)
	assert.Equal(t, "aaa", views[0].Bundle, "the bundles in the order of their slugs")
	assert.Equal(t, "tasks/c", views[0].Path)
	assert.Equal(t, "bob", views[0].Assign)
	assert.Equal(t, "kb", views[1].Bundle)
	assert.Equal(t, "tasks/a", views[1].Path)
	assert.Equal(t, "kb", bundle)
	assert.Equal(t, "tasks/a", next, "the cursor names the bundle the page stopped in")

	views, bundle, next, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Assignee: "bob", Limit: 2, Cursor: next, CursorBundle: bundle})
	require.NoError(t, err)
	require.Len(t, views, 1, "a task addressed to nobody is not among them")
	assert.Equal(t, "tasks/b", views[0].Path)
	assert.Empty(t, next)
	assert.Empty(t, bundle)

	_, _, _, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{})
	require.ErrorIs(t, err, ErrInvalidTask, "the listing is asked by the addressee")

	// The path a cursor names is its own bundle's alone: the cursor's bundle gone from the listing — here one the
	// token never had, before kb in the order of the slugs —, the next bundle starts at its first row, and no task is
	// cut away by a path that named a place in another bundle.
	views, bundle, next, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Assignee: "bob", Cursor: "tasks/z", CursorBundle: "aaa"})
	require.NoError(t, err)
	require.Len(t, views, 2, "kb's tasks are all answered")
	assert.Equal(t, "tasks/a", views[0].Path)
	assert.Equal(t, "tasks/b", views[1].Path)
	assert.Empty(t, next)
	assert.Empty(t, bundle)

	// A token restricted by base sees its bundles alone.
	_, restricted, err := svc.tokens.CreateToken(t.Context(), "agent", "one-base", []string{store.ScopeRead}, []string{"kb"})
	require.NoError(t, err)
	views, _, _, err = svc.ListTasksAddressed(t.Context(), restricted, &TaskFilter{Assignee: "bob"})
	require.NoError(t, err)
	require.Len(t, views, 2)
	for _, v := range views {
		assert.Equal(t, "kb", v.Bundle, "a bundle outside the restriction is not among them")
	}
}

// A task's column follows its file on a write of the file's own bytes too. A row stored before the column was
// filled — the key in the content, the column empty — takes its addressee from an assign of the login the file
// already names, though no byte changes and no version is made: the task is in the addressee's listing from then,
// and a claim by path of a token of the installation is refused. The repair is a write under the lease's rule: a
// claimed task is its holder's alone.
func TestTaskAssignSetsTheColumnOverUnchangedBytes(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	_, err := svc.console.AddUser(t.Context(), "cli:user", "bob", testPassword)
	require.NoError(t, err)
	v, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for bob", Assign: "bob"})
	require.NoError(t, err)
	key := f.slug + "/" + v.Path
	stage := func() {
		t.Helper()
		_, err := f.db.ExecContext(t.Context(), `UPDATE concepts SET assignee = NULL WHERE key = $1`, key)
		require.NoError(t, err)
	}

	// The row as a task stored before the column was filled stands: the file names the addressee, the column does not.
	stage()
	rows, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Assignee: "bob", Status: "all"})
	require.NoError(t, err)
	require.Empty(t, rows, "the listing reads the column")
	before, err := f.repo.GetConceptOf(t.Context(), f.base(t), v.Path)
	require.NoError(t, err)

	// An assign of the login the file names writes the file's own bytes: no version is made, and the column is set.
	view, err := svc.AssignTask(t.Context(), writer, "kb", v.Path, "bob")
	require.NoError(t, err)
	assert.Equal(t, before.Version, view.Version, "no version is made over unchanged bytes")
	stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), v.Path)
	require.NoError(t, err)
	assert.Equal(t, "bob", stored.Assignee, "the column takes the file's addressee")
	assert.Equal(t, before.Content, stored.Content, "the file is the same")
	rows, _, err = svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Assignee: "bob", Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 1, "the task is in its addressee's listing")
	_, err = svc.ClaimTask(t.Context(), writer, "kb", v.Path, "")
	require.ErrorIs(t, err, ErrForbidden, "a token of the installation cannot claim it by path now")
	assert.Contains(t, err.Error(), "bob", "the refusal names the addressee")

	// Under the lease's rule: a claimed task's column is its holder's alone to set — another token's assign is
	// refused as every write of a claimed task is, and the column stays.
	bobs := token(t, svc, store.ScopeWrite)
	bobs.UserLogin = "bob" // the token was made for the addressee's account
	_, err = svc.ClaimTask(t.Context(), bobs, "kb", v.Path, "")
	require.NoError(t, err)
	stage()
	_, err = svc.AssignTask(t.Context(), writer, "kb", v.Path, "bob")
	require.ErrorIs(t, err, ErrForbidden)
	assert.Contains(t, err.Error(), "held by another token")
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), v.Path)
	require.NoError(t, err)
	assert.Empty(t, stored.Assignee, "a refused write writes nothing")
	_, err = svc.AssignTask(t.Context(), bobs, "kb", v.Path, "bob")
	require.NoError(t, err, "the holder's assign sets it")
	stored, err = f.repo.GetConceptOf(t.Context(), f.base(t), v.Path)
	require.NoError(t, err)
	assert.Equal(t, "bob", stored.Assignee)
}

// An addressee holds a grant on the task's bundle, or the assign is refused: an account is shown the bases its
// grants give, and a task addressed to an account that holds none on the bundle would never stand in its listing.
// A grant at each of the three levels admits, and an administrator on every base without a row; a bundle the write
// would create has given nobody a grant, so an administrator alone is named there. The caller's right on the
// bundle is judged first: a token that may not write it is refused as to-day and is told nothing of the account's
// grant. The clearing of an addressee asks no grant.
func TestTaskAddresseeHoldsAGrantOnTheBundle(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	anyone, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for anyone"})
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), writer, "other", TaskInput{Title: "elsewhere"})
	require.NoError(t, err)
	// The bundles stand before an account is given them: a grant names a bundle that is.
	for _, a := range []struct{ login, level string }{{"atread", "read"}, {"atwrite", "write"}, {"atowner", "owner"}} {
		_, err := svc.console.AddUserAs(t.Context(), "cli:user", a.login, testPassword, RoleUser, []string{"kb:" + a.level})
		require.NoError(t, err)
	}
	_, err = svc.console.AddUserAs(t.Context(), "cli:user", "outsider", testPassword, RoleUser, []string{"other"})
	require.NoError(t, err)
	_, err = svc.console.AddUser(t.Context(), "cli:user", "root", testPassword) // an administrator, a member of no base
	require.NoError(t, err)

	for _, login := range []string{"atread", "atwrite", "atowner", "root"} {
		v, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for " + login, Assign: login})
		require.NoError(t, err, login)
		stored, err := f.repo.GetConceptOf(t.Context(), f.base(t), v.Path)
		require.NoError(t, err, login)
		assert.Equal(t, login, stored.Assignee, "assigned by task_create: %s", login)
		_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, strings.ToUpper(login))
		require.NoError(t, err, "assigned by an assign: %s", login)
	}
	// An account of the installation that holds no grant on the bundle: refused by ErrInvalidTask, the login and
	// the bundle named, and nothing is written — no task, no version, no row.
	_, err = svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "for outsider", Assign: "outsider"})
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Contains(t, err.Error(), "outsider", "the refusal names the login")
	assert.Contains(t, err.Error(), "kb", "and the bundle")
	_, err = f.repo.GetConceptOf(t.Context(), f.base(t), "tasks/for-outsider")
	require.ErrorIs(t, err, store.ErrNotFound, "nothing is written")
	before, err := f.repo.GetConceptOf(t.Context(), f.base(t), anyone.Path)
	require.NoError(t, err)
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "outsider")
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Contains(t, err.Error(), "outsider")
	assert.Contains(t, err.Error(), "kb")
	after, err := f.repo.GetConceptOf(t.Context(), f.base(t), anyone.Path)
	require.NoError(t, err)
	assert.Equal(t, before.Version, after.Version, "no version is made")
	assert.Equal(t, before.Assignee, after.Assignee, "the addressee is not the outsider's")

	// A bundle the write would create has given nobody a grant: an administrator is addressed there, a user's
	// account is refused with the reason, and the bundle is not left behind empty.
	_, err = svc.TaskCreate(t.Context(), writer, "fresh", TaskInput{Title: "for root", Assign: "root"})
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), writer, "unmade", TaskInput{Title: "for atread", Assign: "atread"})
	require.ErrorIs(t, err, ErrInvalidTask)
	assert.Contains(t, err.Error(), "unmade")
	bundles, err := svc.ListBundles(t.Context())
	require.NoError(t, err)
	slugs := make([]string, 0, len(bundles))
	for _, b := range bundles {
		slugs = append(slugs, b.Slug)
	}
	assert.NotContains(t, slugs, "unmade", "the refused task creates no bundle")

	// The caller's right on the bundle is judged before the grant: a writer given the other base alone is refused
	// as to-day, and the refusal names neither the account nor its grants.
	_, elsewhere, err := svc.tokens.CreateToken(t.Context(), "agent", "task-other-base", []string{store.ScopeRead, store.ScopeWrite}, []string{"other"})
	require.NoError(t, err)
	_, err = svc.TaskCreate(t.Context(), elsewhere, "kb", TaskInput{Title: "for outsider", Assign: "outsider"})
	require.ErrorIs(t, err, ErrNoBundle, "the bundle is refused as unknown")
	assert.NotContains(t, err.Error(), "outsider", "and the caller is told nothing of the account")
	_, err = svc.AssignTask(t.Context(), elsewhere, "kb", anyone.Path, "outsider")
	require.ErrorIs(t, err, ErrNoBundle)

	// The clearing of an addressee asks no grant: the task is set to an account, whose grant is taken off, and cleared.
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "atread")
	require.NoError(t, err)
	err = svc.console.SetUserBundles(t.Context(), "cli:user", "atread", []string{"other"})
	require.NoError(t, err)
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "")
	require.NoError(t, err, "cleared")
	after, err = f.repo.GetConceptOf(t.Context(), f.base(t), anyone.Path)
	require.NoError(t, err)
	assert.Empty(t, after.Assignee)
	// The account's grant gone, it is refused as an addressee of the bundle — a disabled account's grant admits as any.
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "atread")
	require.ErrorIs(t, err, ErrInvalidTask)
	_, err = svc.console.SetUserDisabled(t.Context(), "cli:user", "atwrite", true)
	require.NoError(t, err)
	_, err = svc.AssignTask(t.Context(), writer, "kb", anyone.Path, "atwrite")
	require.NoError(t, err, "a disabled account still an account: its grant admits")
}

// The view of a write on a task carries the addressee — every write answers through view, so no transition
// reads it anew — and a concept that is no task carries none. The field is never serialized: a task tool's
// answer says it where it belongs.
func TestTheViewOfAWriteCarriesTheAddressee(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	_, err := svc.console.AddUser(t.Context(), "cli:user", "bob", testPassword)
	require.NoError(t, err)

	v, err := svc.TaskCreate(t.Context(), writer, "kb", TaskInput{Title: "x", Assign: "bob"})
	require.NoError(t, err)
	assert.Equal(t, "bob", v.Assignee, "the create's view names the addressee it stored")
	v, err = svc.AssignTask(t.Context(), writer, "kb", v.Path, "")
	require.NoError(t, err)
	assert.Empty(t, v.Assignee, "an empty assign clears it")
	v, err = svc.AssignTask(t.Context(), writer, "kb", v.Path, "bob")
	require.NoError(t, err)
	assert.Equal(t, "bob", v.Assignee)
	v, err = svc.CancelTask(t.Context(), writer, "kb", v.Path)
	require.NoError(t, err)
	assert.Equal(t, "bob", v.Assignee, "a transition leaves the addressee as it was")

	plain, _, err := svc.PutConcept(t.Context(), writer, "kb", "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	require.NoError(t, err)
	assert.Empty(t, plain.Assignee, "a concept that is no task carries no addressee")
	raw, err := json.Marshal(plain)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "assignee", "a view never answers it")
}

// The tasks addressed to nobody are a listing of their own: TaskFilter.Unassigned keeps them alone — in one bundle
// and over every bundle the token reads — while mine and a login answer as they did. An addressee beside the flag is
// the mix the service refuses, ErrInvalidTask naming the rule, before anything is read.
func TestListTasksNamesTheTasksOfNoAddressee(t *testing.T) {
	f := newServiceFixture(t)
	svc := f.svc
	writer := token(t, svc, store.ScopeWrite)
	for _, login := range []string{"bob", "ada"} {
		_, err := svc.console.AddUser(t.Context(), "cli:user", login, testPassword)
		require.NoError(t, err)
	}
	for slug, tasks := range map[string][]TaskInput{
		"kb":  {{Title: "for bob", Assign: "bob"}, {Title: "for anyone"}, {Title: "for ada", Assign: "ada"}},
		"aaa": {{Title: "for whoever asks"}},
	} {
		for _, in := range tasks {
			_, err := svc.TaskCreate(t.Context(), writer, slug, in)
			require.NoError(t, err)
		}
	}

	// In one bundle: the task addressed to nobody alone, its row carrying no addressee; a login and no flag as to-day.
	rows, next, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Unassigned: true, Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 1, "two of the three are addressed")
	assert.Equal(t, "tasks/for-anyone", rows[0].Path)
	assert.Empty(t, rows[0].Assign, "a task addressed to nobody carries no assign")
	assert.Empty(t, next)
	rows, _, err = svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Assignee: "bob", Status: "all"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "tasks/for-bob", rows[0].Path, "a login keeps the tasks addressed to that account alone")
	rows, _, err = svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Status: "all"})
	require.NoError(t, err)
	assert.Len(t, rows, 3, "no addressee and no flag: every task")

	// Over every bundle the token reads: the tasks addressed to nobody, the bundles in the order of their slugs.
	views, bundle, next, err := svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Unassigned: true})
	require.NoError(t, err)
	require.Len(t, views, 2)
	assert.Equal(t, "aaa", views[0].Bundle)
	assert.Equal(t, "tasks/for-whoever-asks", views[0].Path)
	assert.Equal(t, "kb", views[1].Bundle)
	assert.Empty(t, next)
	assert.Empty(t, bundle)
	views, bundle, next, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Unassigned: true, Limit: 1})
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, "aaa", bundle, "the cursor names the bundle the page stopped in")
	assert.Equal(t, "tasks/for-whoever-asks", next)
	views, bundle, next, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Unassigned: true, Limit: 1, Cursor: next, CursorBundle: bundle})
	require.NoError(t, err)
	require.Len(t, views, 1, "the page goes on from where it stopped")
	assert.Equal(t, "kb", views[0].Bundle)
	assert.Equal(t, "tasks/for-anyone", next, "a full page ends with a cursor all the same")
	views, _, next, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Unassigned: true, Limit: 1, Cursor: next, CursorBundle: bundle})
	require.NoError(t, err)
	assert.Empty(t, views, "the page it leads to is the empty one, which ends the listing")
	assert.Empty(t, next)

	// The mix — an addressee beside the flag — is refused naming the rule, and a listing over every bundle is still
	// asked by one of the two.
	for name, call := range map[string]func() error{
		"one bundle": func() error {
			_, _, err := svc.ListTasks(t.Context(), writer, "kb", TaskFilter{Unassigned: true, Assignee: "bob"})
			return err
		},
		"every bundle": func() error {
			_, _, _, err := svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{Unassigned: true, Assignee: "bob"})
			return err
		},
	} {
		require.ErrorIs(t, call(), ErrInvalidTask, name)
		assert.Contains(t, call().Error(), "unassigned alone", name)
	}
	_, _, _, err = svc.ListTasksAddressed(t.Context(), writer, &TaskFilter{})
	require.ErrorIs(t, err, ErrInvalidTask, "no addressee and no flag asks the listing over every bundle by nothing")
}
