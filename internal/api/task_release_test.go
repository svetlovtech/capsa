package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// releaseDoor is one of the two doors the route of release is mounted on.
type releaseDoor struct {
	name string
	base string
	slug string
	v1   bool
}

// claimedObj is the task of a claim's answer on either door: bare on the
// admin API, under "task" on /api/v1.
func (d releaseDoor) claimedObj(r resp) map[string]any {
	if d.v1 {
		return r.obj()["task"].(map[string]any)
	}
	return r.obj()
}

// versionOf reads the version out of a JSON answer.
func versionOf(m map[string]any) int {
	v, _ := m["version"].(float64)
	return int(v)
}

// handoffPath is the task the story claims, gives back and claims again.
const handoffPath = "tasks/first"

// rowsFor counts the audit rows of the action written for the story's task.
func rowsFor(audit []store.AuditEntry, action string) int {
	n := 0
	for i := range audit {
		if audit[i].Action == action && audit[i].Path == handoffPath {
			n++
		}
	}
	return n
}

// releaseRows counts the rows a release could leave for the task: its own,
// and a note's — which a handoff never writes.
func releaseRows(t *testing.T, svc *service.Service) map[string]int {
	t.Helper()
	audit, err := svc.RecentAudit(t.Context(), 1000)
	require.NoError(t, err)
	return map[string]int{
		"task.release":       rowsFor(audit, "task.release"),
		store.ActionTaskNote: rowsFor(audit, store.ActionTaskNote),
	}
}

// The route of release takes a handoff, on both of its doors: token A
// claims a task and leaves a handoff on release, and token B reads it when
// it claims the same task — first in the journal, and in the claim's own
// answer. A foreign token and a stale release cannot write it: refused, and
// no version, no note and no row; a retry of the release after B claimed the
// task changes nothing. A release without a handoff is the answer of before.
func TestAdminTaskReleaseCarriesAHandoff(t *testing.T) {
	svc, h, admin := adminAPI(t)
	// The story's tokens hold the write scope the route names, and the
	// admin scope the admin API's gate asks for on top of it.
	newToken := func(name string) string {
		t.Helper()
		plaintext, _, err := svc.CreateToken(t.Context(), "agent", name, []string{store.ScopeWrite, store.ScopeAdmin}, nil)
		require.NoError(t, err)
		return plaintext
	}
	a, b, rival := newToken("a"), newToken("b"), newToken("rival")
	const handoff = "Verified steps 1–3; next: the migration in step 4."
	long := strings.Repeat("x", store.MaxTaskNoteText+1)

	for _, door := range []releaseDoor{{name: "admin", base: "/api/admin", slug: slugOps}, {name: "v1", base: "/api/v1", slug: slugBeta, v1: true}} {
		t.Run(door.name, func(t *testing.T) {
			tasks := door.base + "/bundles/" + door.slug + "/tasks"
			// The bundle and the task are created on the admin API; the
			// story runs on the door under test, with tokens of their own.
			require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles", admin, fmt.Sprintf(`{"slug":%q}`, door.slug)).status)
			require.Equal(t, http.StatusCreated, call(t, h, methodPOST, "/api/admin/bundles/"+door.slug+"/tasks", admin, fmt.Sprintf(`{"title":%q}`, titleFirst)).status)
			// The journal and the task are read on the admin API, where
			// their routes are.
			adminBase := "/api/admin/bundles/" + door.slug
			journal := func(t *testing.T) []any {
				t.Helper()
				r := call(t, h, methodGET, adminBase+"/tasks/notes?path="+handoffPath, admin, "")
				require.Equal(t, http.StatusOK, r.status, r.raw)
				return r.obj()["notes"].([]any)
			}
			// untouched is what a refused release leaves: the version
			// stands, the journal is as it was, no row was written.
			untouched := func(t *testing.T, version, notes int, rows map[string]int) {
				t.Helper()
				c := call(t, h, methodGET, adminBase+"/concepts/"+handoffPath, admin, "")
				require.Equal(t, http.StatusOK, c.status, c.raw)
				assert.Equal(t, version, versionOf(c.obj()), "no version")
				assert.Len(t, journal(t), notes, "no note")
				after := releaseRows(t, svc)
				for _, action := range []string{"task.release", store.ActionTaskNote} {
					assert.Equal(t, rows[action], after[action], "no row of "+action)
				}
			}

			// A claims the task.
			r := call(t, h, methodPOST, tasks+"/claim", a, fmt.Sprintf(`{"path":%q}`, handoffPath))
			require.Equal(t, http.StatusOK, r.status, r.raw)
			claim := door.claimedObj(r)
			require.Equal(t, statusInProgress, claim["status"])
			assert.NotContains(t, claim, "notes", "a bare task's claim carries no notes")

			// A foreign token's release with a handoff: refused, and nothing
			// is written — the version, the lease and the journal stand.
			rows := releaseRows(t, svc)
			r = call(t, h, methodPOST, tasks+"/release", rival, fmt.Sprintf(`{"path":%q,"handoff":%q}`, handoffPath, "a foreign word"))
			assert.Equal(t, http.StatusForbidden, r.status, r.raw)
			untouched(t, versionOf(claim), 0, rows)

			// A releases with a handoff: one version, the note in the
			// journal, one row — the release's — and the answer names the
			// note without echoing its text.
			r = call(t, h, methodPOST, tasks+"/release", a, fmt.Sprintf(`{"path":%q,"handoff":%q}`, handoffPath, handoff))
			require.Equal(t, http.StatusOK, r.status, r.raw)
			assert.Equal(t, statusOpen, r.obj()["status"])
			assert.Equal(t, versionOf(claim)+1, versionOf(r.obj()), "one version: the release's")
			note, ok := r.obj()["note"].(map[string]any)
			require.True(t, ok, "the release answers the note it wrote")
			assert.Len(t, note, 2)
			assert.Greater(t, note["id"].(float64), float64(0))
			assert.Contains(t, note["at"], "T")
			assert.NotContains(t, r.raw, handoff, "the text is the caller's own")
			page := journal(t)
			require.Len(t, page, 1)
			assert.Equal(t, handoff, page[0].(map[string]any)["text"])
			after := releaseRows(t, svc)
			assert.Equal(t, rows["task.release"]+1, after["task.release"], "one row: the release's own")
			assert.Equal(t, rows[store.ActionTaskNote], after[store.ActionTaskNote], "the handoff writes no row of its own")

			// B claims the same task: the handoff is first in its answer.
			r = call(t, h, methodPOST, tasks+"/claim", b, fmt.Sprintf(`{"path":%q}`, handoffPath))
			require.Equal(t, http.StatusOK, r.status, r.raw)
			claim = door.claimedObj(r)
			assert.Equal(t, statusInProgress, claim["status"])
			notes, ok := claim["notes"].([]any)
			require.True(t, ok, "the claim reads the journal")
			require.Len(t, notes, 1)
			assert.Equal(t, handoff, notes[0].(map[string]any)["text"], "the handoff, first")

			// Every refused release leaves B's claim as it is.
			rows = releaseRows(t, svc)
			for _, tc := range []struct {
				name, token, handoff string
				want                 int
			}{
				{"A's retry after B claimed", a, "A's late word", http.StatusForbidden},
				{"a foreign token", rival, "a foreign word", http.StatusForbidden},
				{"a blank handoff", b, " \n ", http.StatusBadRequest},
				{"a handoff past the bound", b, long, http.StatusBadRequest},
			} {
				t.Run(tc.name, func(t *testing.T) {
					r := call(t, h, methodPOST, tasks+"/release", tc.token, fmt.Sprintf(`{"path":%q,"handoff":%q}`, handoffPath, tc.handoff))
					assert.Equal(t, tc.want, r.status)
					assert.NotContains(t, r.raw, handoff, "no answer carries a note's text")
					untouched(t, versionOf(claim), 1, rows)
				})
			}

			// B releases without a handoff: the answer of before — no note.
			r = call(t, h, methodPOST, tasks+"/release", b, fmt.Sprintf(`{"path":%q}`, handoffPath))
			require.Equal(t, http.StatusOK, r.status, r.raw)
			assert.Equal(t, statusOpen, r.obj()["status"])
			assert.Equal(t, versionOf(claim)+1, versionOf(r.obj()))
			assert.NotContains(t, r.raw, "note")
			// The same release again — nobody holds the task: a conflict
			// that writes nothing, handoff or not.
			rows = releaseRows(t, svc)
			r = call(t, h, methodPOST, tasks+"/release", b, fmt.Sprintf(`{"path":%q,"handoff":%q}`, handoffPath, "too late"))
			assert.Equal(t, http.StatusConflict, r.status, r.raw)
			untouched(t, versionOf(claim)+1, 1, rows)
			// The body needs the path.
			assert.Equal(t, http.StatusBadRequest, call(t, h, methodPOST, tasks+"/release", b, `{"handoff":"nowhere"}`).status)
		})
	}
}
