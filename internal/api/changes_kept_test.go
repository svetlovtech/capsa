package api

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// changesKept is the answer of the feed's route for a token whose every base lives in the home, as the build before
// the feed took a cursor gave it: it was made by that build, with the setting off, where every base is the home's —
// one log.
const changesKept = "testdata/changes_home.json"

// changesReads are the calls the kept file holds, from the beginning, a baseline and a page a limit cuts.
var changesReads = []struct{ name, path string }{
	{"page", "/api/admin/changes?since=0"},
	{"baseline", "/api/admin/changes"},
	{"cut by a limit", "/api/admin/changes?since=0&limit=1"},
}

// A token whose every base lives in the home is over one log, and the feed's route is to-day's answer: integers, the
// same JSON as the build before the feed took a cursor gave — compared whole, the rows' times and the token's id aside.
func TestAdminChangesIsTheKeptAnswer(t *testing.T) {
	svc, h, admin, _ := loggedAPI(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), admin)
	require.NoError(t, err)
	_, err = svc.CreateBundle(t.Context(), "admin", slugOps, "", "")
	require.NoError(t, err)
	for _, p := range []string{"notes/a", "notes/b", "notes/c"} {
		putNote(t, svc, tok, slugOps, p, "body")
	}
	live := map[string]any{}
	for _, r := range changesReads {
		got := call(t, h, methodGET, r.path, admin, "")
		require.Equal(t, http.StatusOK, got.status, got.raw)
		page := got.obj()
		for _, row := range rowsOf(t, page["changes"]) {
			require.Contains(t, row, "at")
			require.Contains(t, row, "token_id")
			row["at"], row["token_id"] = "<at>", "<token>"
		}
		require.Contains(t, page, "next")
		assert.NotContains(t, page, "next_cursor", "over one log no position is written")
		live[r.name] = page
	}
	if os.Getenv("CAPSA_CHANGES_KEEP") != "" {
		raw, err := json.MarshalIndent(live, "", " ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(changesKept, append(raw, '\n'), 0o644))
		t.Logf("%s is written — commit it", changesKept)
	}
	raw, err := os.ReadFile(changesKept)
	require.NoError(t, err)
	var kept map[string]any
	require.NoError(t, json.Unmarshal(raw, &kept))
	for _, r := range changesReads {
		t.Run(r.name, func(t *testing.T) {
			want, err := json.Marshal(kept[r.name])
			require.NoError(t, err)
			got, err := json.Marshal(live[r.name])
			require.NoError(t, err)
			assert.JSONEq(t, string(want), string(got))
		})
	}
}
