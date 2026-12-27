package mcp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// An addressee at the door. task_create.assign is stored — a row of task_list names it — and a login that is
// no account of the installation is refused, naming it; task_update assigns and clears; task_list by an
// addressee and no bundle reads every bundle the token reads, the bundles in the order of their slugs, its
// cursor bound to the addressee; mine is the login of the account a token was made for, and the empty
// page from a token of the installation — which issues no cursor and refuses one given; task_claim by
// path of a task addressed to another account is refused with the addressee named, and next passes
// over it.
func TestTaskToolsCarryAnAddressee(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	const password = "correct horse battery staple"
	for _, slug := range []string{opsBundle, "other", "zeta"} {
		f.put(t, slug, "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	}
	// Three accounts of the installation: two on both bundles — bob on the third too, which the token made for it is
	// not given —, and a stranger on the first alone; and a token made for bob by an administrator.
	for _, a := range []struct {
		login string
		slugs []string
	}{{"bob", []string{opsBundle, "other", "zeta"}}, {"ada", []string{opsBundle, "other"}}, {"stranger", []string{opsBundle}}} {
		_, err := f.svc.Console().AddUserAs(t.Context(), "cli:user", a.login, password, service.RoleUser, a.slugs)
		require.NoError(t, err)
	}
	_, err := f.svc.Console().AddUser(t.Context(), "cli:user", "admin", password)
	require.NoError(t, err)
	_, admin, err := f.svc.Console().Login(t.Context(), "admin", password, "127.0.0.1")
	require.NoError(t, err)
	bobPlain, _, err := f.svc.Tokens().MintToken(t.Context(), admin, "admin", &service.MintRequest{
		For: "bob", Name: "for-bob", Scopes: []string{store.ScopeRead, store.ScopeWrite}, Bundles: []string{opsBundle, "other"},
	})
	require.NoError(t, err)
	bob := f.endpoint(t, bobPlain)
	rowsOf := func(page map[string]any) map[string]map[string]any {
		rows := map[string]map[string]any{}
		for _, item := range page[keyTasks].([]any) {
			row := item.(map[string]any)
			rows[row[keyPath].(string)] = row
		}
		return rows
	}

	// task_create.assign is stored as the accounts are named: the row and the file carry it. A login that is
	// no account of the installation is refused, naming it, and nothing is written.
	created := e.must(toolTaskCreate, `{"bundle":"ops","title":"For bob","assign":"BOB"}`)
	path, ok := created[keyPath].(string)
	require.True(t, ok)
	assert.Equal(t, "tasks/for-bob", path)
	assert.Equal(t, "bob", rowsOf(e.must(toolTaskList, `{"bundle":"ops"}`))[path]["assign"], "the row names its addressee")
	get := e.must(toolMemoryGet, `{"bundle":"ops","path":"`+path+`"}`)
	assert.Contains(t, get["content"], okf.AssignKey+": bob\n", "the file carries the key, the login as the accounts are named")
	assert.Contains(t, e.fails(toolTaskCreate, `{"bundle":"ops","title":"For nobody","assign":"nobody"}`), "nobody")
	assert.NotContains(t, rowsOf(e.must(toolTaskList, `{"bundle":"ops","status":"all"}`)), "tasks/for-nobody", "nothing was written")

	// task_update assigns and clears: a login sets it, an empty string clears it, an account the installation
	// has not is refused, and the action without its login is an invalid argument.
	e.must(toolTaskCreate, `{"bundle":"other","title":"For anyone","path":"tasks/anyone"}`)
	// An account that holds no grant on the bundle is refused by task_create and by an assign alike, the login
	// and the bundle named, and nothing is written: the task would never stand in that account's listing.
	for _, call := range []struct{ tool, args string }{
		{toolTaskCreate, `{"bundle":"other","title":"For a stranger","assign":"stranger"}`},
		{toolTaskUpdate, `{"bundle":"other","path":"tasks/anyone","action":"assign","assign":"stranger"}`},
	} {
		refused := e.fails(call.tool, call.args)
		assert.Contains(t, refused, "stranger", call.args)
		assert.Contains(t, refused, "bundle other", call.args)
	}
	assert.NotContains(t, rowsOf(e.must(toolTaskList, `{"bundle":"other","status":"all"}`)), "tasks/for-a-stranger", "nothing was written")
	assert.NotContains(t, rowsOf(e.must(toolTaskList, `{"bundle":"other"}`))["tasks/anyone"], "assign", "a task addressed to nobody carries no assign")
	updated := e.must(toolTaskUpdate, `{"bundle":"other","path":"tasks/anyone","action":"assign","assign":"ada"}`)
	assert.Equal(t, "open", updated[keyStatus])
	assert.Equal(t, "ada", rowsOf(e.must(toolTaskList, `{"bundle":"other"}`))["tasks/anyone"]["assign"], "assigned: the row names the new addressee")
	assert.Contains(t, e.fails(toolTaskUpdate, `{"bundle":"other","path":"tasks/anyone","action":"assign","assign":"ghost"}`), "ghost")
	assert.Contains(t, e.fails(toolTaskUpdate, `{"bundle":"other","path":"tasks/anyone","action":"assign"}`), "assign")
	cleared := e.must(toolTaskUpdate, `{"bundle":"other","path":"tasks/anyone","action":"assign","assign":""}`)
	assert.Equal(t, "open", cleared[keyStatus])
	assert.NotContains(t, rowsOf(e.must(toolTaskList, `{"bundle":"other"}`))["tasks/anyone"], "assign", "cleared: the row carries no assign")

	// task_list by an addressee and no bundle: every bundle the token reads, the bundles in the order of their
	// slugs. The token's restriction holds as on every read: a third bundle, the token was not given, stands
	// out of it however its tasks are addressed.
	e.must(toolTaskUpdate, `{"bundle":"other","path":"tasks/anyone","action":"assign","assign":"bob"}`)
	e.must(toolTaskCreate, `{"bundle":"ops","title":"For ada","assign":"ada"}`)
	e.must(toolTaskCreate, `{"bundle":"zeta","title":"Not for this token","assign":"bob"}`)
	page := bob.must(toolTaskList, `{"assignee":"mine"}`)
	rows := page[keyTasks].([]any)
	require.Len(t, rows, 2, "ops, then other; zeta is not the token's")
	assert.Equal(t, opsBundle, rows[0].(map[string]any)["bundle"])
	assert.Equal(t, path, rows[0].(map[string]any)[keyPath])
	assert.Equal(t, "other", rows[1].(map[string]any)["bundle"])
	assert.Empty(t, page["next_cursor"], "one page")
	assert.Equal(t, "tasks/for-ada", rowsOf(bob.must(toolTaskList, `{"assignee":"ada"}`))["tasks/for-ada"][keyPath],
		"a login names the tasks addressed to that account, over every bundle the token reads")
	assert.Contains(t, bob.fails(toolTaskList, `{"assignee":"two words"}`), "two words")
	// mine from a token of the installation, made for no account: the empty page — nothing is addressed to an
	// account the caller has none of —, over every bundle and in one bundle.
	for _, args := range []string{`{"assignee":"mine"}`, `{"assignee":"mine","bundle":"other"}`} {
		none := e.must(toolTaskList, args)
		assert.Empty(t, none[keyTasks], args)
		assert.Empty(t, none["next_cursor"], args)
	}
	// A bundle may stand beside the addressee: the listing is that bundle's alone.
	one := bob.must(toolTaskList, `{"assignee":"mine","bundle":"other"}`)
	require.Len(t, one[keyTasks].([]any), 1)
	assert.Equal(t, "tasks/anyone", one[keyTasks].([]any)[0].(map[string]any)[keyPath])

	// The cursor of the listing over every bundle names the bundle the page stopped in, and is bound to the
	// addressee: another listing's is refused, not continued.
	page = bob.must(toolTaskList, `{"assignee":"bob","limit":1}`)
	next, _ := page["next_cursor"].(string)
	require.NotEmpty(t, next, "a row waits in the next bundle")
	second := bob.must(toolTaskList, `{"assignee":"bob","limit":1,"cursor":`+js(next)+`}`)
	require.Len(t, second[keyTasks].([]any), 1)
	assert.Equal(t, "other", second[keyTasks].([]any)[0].(map[string]any)["bundle"])
	// A full page ends with a cursor all the same — the bundles after the last row's may hold more — and the
	// page it leads to is the empty one, which ends the listing.
	again, _ := second["next_cursor"].(string)
	require.NotEmpty(t, again)
	last := bob.must(toolTaskList, `{"assignee":"bob","limit":1,"cursor":`+js(again)+`}`)
	assert.Empty(t, last[keyTasks], "nothing waits after the last row")
	assert.Empty(t, last["next_cursor"])
	assert.Contains(t, bob.fails(toolTaskList, `{"assignee":"ada","limit":1,"cursor":`+js(next)+`}`), "another listing")
	// That cursor, given beside the mine of a token of the installation, is refused the same way: the empty
	// page issues no cursor, so one given is another listing's — over every bundle and in one bundle alike.
	for _, args := range []string{`{"assignee":"mine","cursor":`, `{"assignee":"mine","bundle":"other","cursor":`} {
		assert.Contains(t, e.fails(toolTaskList, args+js(next)+`}`), "another listing", args)
	}

	// A claim by path of a task addressed to another account is refused, the addressee named — a token of the
	// installation has no account; next passes over it; the addressee's own claims are as any claim.
	refused := e.fails(toolTaskClaim, `{"bundle":"ops","path":"`+path+`"}`)
	assert.Contains(t, refused, "addressed to bob", "the refusal names the addressee")
	e.must(toolTaskCreate, `{"bundle":"ops","title":"For whoever asks","path":"tasks/zzz"}`)
	claim := e.must(toolTaskClaim, `{"bundle":"ops","next":true}`)
	assert.Equal(t, "tasks/zzz", claim["task"].(map[string]any)[keyPath], "next passes over a task addressed to another account")
	idle := e.must(toolTaskClaim, `{"bundle":"other","next":true}`)
	assert.Nil(t, idle["task"], "a task addressed to another account is nobody's next")
	own := bob.must(toolTaskClaim, `{"bundle":"ops","path":"`+path+`"}`)
	assert.Equal(t, path, own["task"].(map[string]any)[keyPath], "the addressee's claim by path is as any claim")
	claim = bob.must(toolTaskClaim, `{"bundle":"other","next":true}`)
	assert.Equal(t, "tasks/anyone", claim["task"].(map[string]any)[keyPath], "the addressee's next is the task addressed to it")
}

// A page with rows of which none fits the byte budget is refused, naming the budget and the row: an empty page
// without a cursor reads as the listing's end, and the tasks after that row would stay out of reach. A title has
// no bound of its own, so the case is a permitted write's.
func TestTaskListRefusesAPageNoRowOfWhichFits(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	f.put(t, opsBundle, "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	e.must(toolTaskCreate, fmt.Sprintf(`{"bundle":%q,"title":%q,"path":"tasks/huge"}`, opsBundle, strings.Repeat("t", 48<<10)))
	e.must(toolTaskCreate, `{"bundle":"ops","title":"Small","path":"tasks/small"}`)
	refused := e.fails(toolTaskList, `{"bundle":"ops"}`)
	assert.Contains(t, refused, "CAPSA_MCP_MAX_RESULT_BYTES", refused)
	assert.Contains(t, refused, "tasks/huge", refused)
}

// A page's cursor is bound to the listing's scope — one named bundle, or every bundle — beside its addressee,
// status and prefix. Over every bundle the cursor names the bundle the page stopped in: a place in that listing,
// which a request naming that one bundle does not continue, as a one-bundle cursor is not carried over every
// bundle. In its own scope the page goes on from where it stopped.
func TestTaskListCursorIsBoundToItsScope(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	for _, slug := range []string{opsBundle, "other"} {
		f.put(t, slug, "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	}
	// An addressee is an account of the installation.
	_, err := f.svc.Console().AddUserAs(t.Context(), "cli:user", "bob", "correct horse battery staple", service.RoleUser, []string{opsBundle, "other"})
	require.NoError(t, err)
	for _, slug := range []string{opsBundle, "other"} {
		for _, path := range []string{"tasks/a", "tasks/b"} {
			e.must(toolTaskCreate, fmt.Sprintf(`{"bundle":%q,"title":"For bob","path":%q,"assign":"bob"}`, slug, path))
		}
	}
	one, _ := e.must(toolTaskList, `{"bundle":"ops","assignee":"bob","limit":1}`)["next_cursor"].(string)
	require.NotEmpty(t, one, "a row waits in ops")
	assert.Contains(t, e.fails(toolTaskList, `{"assignee":"bob","limit":1,"cursor":`+js(one)+`}`), "another listing",
		"a one-bundle cursor is not continued over every bundle")

	page, _ := e.must(toolTaskList, `{"assignee":"bob","limit":1}`)["next_cursor"].(string)
	require.NotEmpty(t, page, "the page stopped in ops")
	second := e.must(toolTaskList, `{"assignee":"bob","limit":1,"cursor":`+js(page)+`}`)
	require.Len(t, second[keyTasks].([]any), 1, "its own scope goes on from where the page stopped")
	assert.Equal(t, "tasks/b", second[keyTasks].([]any)[0].(map[string]any)[keyPath])
	assert.Contains(t, e.fails(toolTaskList, `{"bundle":"ops","assignee":"bob","limit":1,"cursor":`+js(page)+`}`), "another listing",
		"a cursor over every bundle is not continued by the bundle it stopped in")
}

// The tasks addressed to nobody are a listing of their own, asked by assignee unassigned: in one bundle the one task
// of three that is addressed to nobody, its row carrying no assign; with no bundle, over every bundle the token
// reads — from a token of the installation too, for nothing of it is the caller's; its cursor is continued by the
// listing of the unassigned alone and refused by a login's and by the mine of a token of the installation; mine and a
// login answer as they did.
func TestTaskListNamesTheTasksOfNoAddressee(t *testing.T) {
	f := newFixture(t)
	e := f.endpoint(t, f.plain[tokenWriter])
	const password = "correct horse battery staple"
	for _, slug := range []string{opsBundle, "other"} {
		f.put(t, slug, "notes/plain", "---\ntype: Note\n---\nNot a task.\n")
	}
	for _, login := range []string{"bob", "ada"} {
		_, err := f.svc.Console().AddUserAs(t.Context(), "cli:user", login, password, service.RoleUser, []string{opsBundle, "other"})
		require.NoError(t, err)
	}
	_, err := f.svc.Console().AddUser(t.Context(), "cli:user", "admin", password)
	require.NoError(t, err)
	_, admin, err := f.svc.Console().Login(t.Context(), "admin", password, "127.0.0.1")
	require.NoError(t, err)
	bobPlain, _, err := f.svc.Tokens().MintToken(t.Context(), admin, "admin", &service.MintRequest{
		For: "bob", Name: "for-bob", Scopes: []string{store.ScopeRead, store.ScopeWrite}, Bundles: []string{opsBundle, "other"},
	})
	require.NoError(t, err)
	bob := f.endpoint(t, bobPlain)
	pathsOf := func(page map[string]any) []string {
		rows := page[keyTasks].([]any)
		paths := make([]string, 0, len(rows))
		for _, item := range rows {
			paths = append(paths, item.(map[string]any)[keyPath].(string))
		}
		return paths
	}
	// Three tasks in ops — two addressed, one not — and in other one of each kind.
	e.must(toolTaskCreate, `{"bundle":"ops","title":"For bob","assign":"bob"}`)
	e.must(toolTaskCreate, `{"bundle":"ops","title":"For ada","assign":"ada"}`)
	e.must(toolTaskCreate, `{"bundle":"ops","title":"For whoever asks","path":"tasks/for-anyone"}`)
	e.must(toolTaskCreate, `{"bundle":"other","title":"For bob again","assign":"bob"}`)
	e.must(toolTaskCreate, `{"bundle":"other","title":"For whoever asks first","path":"tasks/anyone"}`)

	// One bundle: the task addressed to nobody alone, and no assign on its row.
	page := e.must(toolTaskList, `{"bundle":"ops","assignee":"unassigned"}`)
	assert.Equal(t, []string{"tasks/for-anyone"}, pathsOf(page))
	assert.NotContains(t, page[keyTasks].([]any)[0].(map[string]any), "assign", "a task addressed to nobody carries no assign")
	assert.Empty(t, page["next_cursor"], "one page")
	// The word is judged as mine is — lower case, trimmed — and from an account's token as from the installation's.
	assert.Equal(t, []string{"tasks/for-anyone"}, pathsOf(bob.must(toolTaskList, `{"bundle":"ops","assignee":"UNASSIGNED"}`)))
	// With no bundle: every bundle the token reads, the bundles in the order of their slugs, each row naming its bundle.
	page = e.must(toolTaskList, `{"assignee":"unassigned"}`)
	rows := page[keyTasks].([]any)
	require.Len(t, rows, 2)
	assert.Equal(t, opsBundle, rows[0].(map[string]any)["bundle"])
	assert.Equal(t, "tasks/for-anyone", rows[0].(map[string]any)[keyPath])
	assert.Equal(t, "other", rows[1].(map[string]any)["bundle"])
	assert.Equal(t, "tasks/anyone", rows[1].(map[string]any)[keyPath])
	assert.Empty(t, page["next_cursor"], "one page")

	// The cursor is bound to the scope of the unassigned: continued by the listing of the unassigned alone, over every
	// bundle, and refused by a login's listing and by the mine of a token of the installation — which issues no cursor
	// of its own. A full page ends with a cursor all the same, and the page it leads to is the empty one.
	page = e.must(toolTaskList, `{"assignee":"unassigned","limit":1}`)
	next, _ := page["next_cursor"].(string)
	require.NotEmpty(t, next, "a row waits in the next bundle")
	assert.Equal(t, []string{"tasks/for-anyone"}, pathsOf(page))
	second := e.must(toolTaskList, `{"assignee":"unassigned","limit":1,"cursor":`+js(next)+`}`)
	assert.Equal(t, []string{"tasks/anyone"}, pathsOf(second), "its own listing goes on from where the page stopped")
	again, _ := second["next_cursor"].(string)
	require.NotEmpty(t, again, "a full page ends with a cursor")
	last := e.must(toolTaskList, `{"assignee":"unassigned","limit":1,"cursor":`+js(again)+`}`)
	assert.Empty(t, last[keyTasks], "nothing waits after the last row")
	assert.Empty(t, last["next_cursor"])
	assert.Contains(t, e.fails(toolTaskList, `{"assignee":"bob","limit":1,"cursor":`+js(next)+`}`), "another listing",
		"a login's listing does not continue the unassigned's cursor")
	assert.Contains(t, bob.fails(toolTaskList, `{"assignee":"mine","limit":1,"cursor":`+js(next)+`}`), "another listing",
		"nor does mine")
	assert.Contains(t, e.fails(toolTaskList, `{"bundle":"ops","assignee":"unassigned","limit":1,"cursor":`+js(next)+`}`), "another listing",
		"nor does the listing of one bundle a cursor made over every bundle")

	// mine and a login answer as they did.
	assert.Equal(t, []string{"tasks/for-bob", "tasks/for-bob-again"}, pathsOf(bob.must(toolTaskList, `{"assignee":"mine"}`)))
	assert.Equal(t, []string{"tasks/for-ada"}, pathsOf(e.must(toolTaskList, `{"assignee":"ada"}`)))
	assert.Equal(t, []string{"tasks/for-ada"}, pathsOf(e.must(toolTaskList, `{"assignee":"ada","status":"all"}`)))
	for _, args := range []string{`{"assignee":"mine"}`, `{"assignee":"mine","bundle":"other"}`} {
		none := e.must(toolTaskList, args)
		assert.Empty(t, none[keyTasks], args)
	}
}
