package api

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The route of the trash on both doors: the deleted concepts, the newest deletion first, each with the days left
// to the purge and restorable; a limit cuts the page and the cursor continues it, and another base's cursor is
// refused; a read token is answered; 404 for an unknown base and for one outside a restricted token's list; a
// GET with inspect=true leaves no row in the journal.
func TestTheRouteListsTheTrash(t *testing.T) {
	st, db, _ := teststore.StoreOnDB(t)
	svc := service.New(st, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{TrashDays: 30})
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	// One token for both doors: /api/v1's delete asks the write scope of its own, and the admin door admits it.
	admin, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "admin", []string{store.ScopeRead, store.ScopeWrite, store.ScopeAdmin}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"ops","title":"Operations"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)
	for i := range 3 {
		_, _, err := svc.PutConcept(t.Context(), tok, "ops", "notes/"+string(rune('a'+i)), noteFile(string(rune('a'+i))))
		require.NoError(t, err)
		assert.Equal(t, http.StatusNoContent, call(t, h, http.MethodDelete, "/api/v1/bundles/ops/concepts/notes/"+string(rune('a'+i)), admin, "").status)
	}
	// Three documents deleted on three days: c yesterday, b twenty-nine days ago, a to-day — and the last one is
	// the newest.
	_, err = db.ExecContext(t.Context(), `UPDATE concepts SET deleted_at = now() - interval '29 days' WHERE key = 'ops/notes/b'`)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), `UPDATE concepts SET deleted_at = now() - interval '1 day' WHERE key = 'ops/notes/c'`)
	require.NoError(t, err)
	paths := func(o map[string]any) []string {
		rows, _ := o["concepts"].([]any)
		out := make([]string, 0, len(rows))
		for _, row := range rows {
			m, _ := row.(map[string]any)
			out = append(out, m["path"].(string))
		}
		return out
	}

	for _, door := range []string{"/api/admin", "/api/v1"} {
		r := call(t, h, methodGET, door+"/bundles/ops/trash", admin, "")
		require.Equal(t, http.StatusOK, r.status, r.raw)
		assert.Equal(t, []string{"notes/a", "notes/c", "notes/b"}, paths(r.obj()), "the newest deletion first: %s", door)
		rows, _ := r.obj()["concepts"].([]any)
		first, _ := rows[0].(map[string]any)
		assert.Equal(t, "Note", first["type"])
		assert.EqualValues(t, 1, first["version"], "the version it was deleted at")
		assert.EqualValues(t, 30, first["days_left"], "deleted a moment ago: the setting's days stand")
		assert.Equal(t, true, first["restorable"])
		_, has := first["reason"]
		assert.False(t, has, "no reason when the restore would take it")
		assert.Contains(t, first["deleted_at"], "T", "the instant of the delete")
		third, _ := rows[2].(map[string]any)
		assert.EqualValues(t, 1, third["days_left"], "twenty-nine days old: one day stands")
		// The setting the purge runs by is the server's number, for a door to say and never one of its own.
		assert.EqualValues(t, 30, r.obj()["days"], "CAPSA_TRASH_DAYS as the process holds it")
		_, has = r.obj()["next_cursor"]
		assert.False(t, has, "one page holds all of it")
	}

	// A limit cuts the page and the cursor continues it, once; another base's cursor is refused.
	r = call(t, h, methodGET, "/api/v1/bundles/ops/trash?limit=2", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"notes/a", "notes/c"}, paths(r.obj()))
	next, _ := r.obj()["next_cursor"].(string)
	require.NotEmpty(t, next)
	r = call(t, h, methodGET, "/api/v1/bundles/ops/trash?limit=2&cursor="+next, admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	assert.Equal(t, []string{"notes/b"}, paths(r.obj()), "the page after the cursor")
	_, has := r.obj()["next_cursor"]
	assert.False(t, has, "the last page")
	var other trashCursor
	other.Slug, other.ID = "other", 1
	foreign, _ := json.Marshal(other)
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/v1/bundles/ops/trash?cursor="+base64.RawURLEncoding.EncodeToString(foreign), admin, "").status, "a cursor of another base")
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/v1/bundles/ops/trash?cursor=bm90LWh9", admin, "").status, "a cursor this route did not make")

	// A read token is answered by /api/v1, which asks the read scope alone; an unknown base and one outside a
	// restricted token's list are 404 on both doors, and the token's own base is answered.
	reader, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/v1/bundles/ops/trash", reader, "").status, "a listing: the read scope")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/nowhere/trash", admin, "").status, "an unknown base")
	_, err = svc.CreateBundle(t.Context(), "admin", "elsewhere", "", "")
	require.NoError(t, err)
	narrow, _, err := svc.Tokens().CreateToken(t.Context(), nameTest, "narrow", []string{store.ScopeRead, store.ScopeAdmin}, []string{"elsewhere"})
	require.NoError(t, err)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/v1/bundles/ops/trash", narrow, "").status, "a base outside the token's list: as an unknown one")
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, "/api/admin/bundles/ops/trash", narrow, "").status, "on the admin door too")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/v1/bundles/elsewhere/trash", narrow, "").status, "its own base is answered")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/elsewhere/trash", narrow, "").status)

	// With inspect=true the GET leaves no row in the journal; without it the call is journaled.
	journalRows := func() int {
		page, err := svc.JournalPage(t.Context(), &[]int64{0}[0], "", "", "", 1000)
		require.NoError(t, err)
		n := 0
		for _, row := range page.Journal {
			if len(row.Name) > 6 && row.Name[len(row.Name)-6:] == "/trash" {
				n++
			}
		}
		return n
	}
	had := journalRows()
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/admin/bundles/ops/trash?inspect=true", admin, "").status)
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/v1/bundles/ops/trash?inspect=true", admin, "").status)
	assert.Equal(t, had, journalRows(), "an inspected call leaves no row in the journal")
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, "/api/v1/bundles/ops/trash", admin, "").status)
	assert.Equal(t, had+1, journalRows(), "a call of to-day is journaled")
	assert.Equal(t, http.StatusBadRequest, call(t, h, methodGET, "/api/v1/bundles/ops/trash?inspect=maybe", admin, "").status)
}
