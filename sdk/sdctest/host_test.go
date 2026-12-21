package sdctest_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
	"github.com/svetlovtech/capsa/sdk"
	"github.com/svetlovtech/capsa/sdk/sdctest"
)

// An unleased stored type under a seated lease is refused exactly when the incoming file's type
// parses to a leased type. The stored type has a rule of its own — unleased — so the stored type's
// guard keeps out of the way, and the rule that decides is the incoming file's, read by
// okf.ParseConcept: a comment beside the key and a quoted key leave it the leased type. The last
// case replaces the stored concept with an unleased type and stands: the seated lease alone
// refuses nothing, so every refusal is the parsed type's rule and nothing else.
func TestTheFakeRefusesTheIncomingLeasedTypeUnderASeatedLease(t *testing.T) {
	const path = "note/one"
	b := sdctest.Bundles()[0]
	x := sdk.Caller{ID: "tok-x", Name: "x", Scopes: []string{"read", "write"}}
	y := sdk.Caller{ID: "tok-y", Name: "y", Scopes: []string{"read", "write"}}

	// seed is the case's ground: a concept of an unleased type stored under the caller's own write,
	// and a lease of another caller seated on its path. Every case runs on ground of its own, so one
	// refusal never stands on another's.
	seed := func(t *testing.T) (*sdctest.Host, int) {
		t.Helper()
		h := sdctest.NewHost([]sdk.TypeRule{
			{Type: okf.TaskType, Statuses: []string{okf.TaskOpen, okf.TaskDone}, Current: false, Leased: true},
			{Type: "Note", Statuses: []string{"stable"}, Current: true},
		})
		stored := "---\ntype: Note\ntitle: a note\nstatus: stable\n---\nthe stored body\n"
		_, err := h.Put(t.Context(), x, b, okf.Concept{ID: path, Type: "Note", Content: stored}, sdk.WriteOptions{})
		require.NoError(t, err)
		stood := len(h.Rows())
		h.Lease(b.ID, path, y.ID)
		return h, stood
	}

	forms := []struct{ name, file string }{
		{"a comment beside the key", "---\ntype: " + okf.TaskType + " # a comment beside the key\nstatus: " + okf.TaskOpen + "\n---\nthe commented body\n"},
		{"a quoted key", "---\n\"type\": \"" + okf.TaskType + "\"\nstatus: " + okf.TaskOpen + "\n---\nthe quoted key body\n"},
		{"a quoted value", "---\ntype: \"" + okf.TaskType + "\"\nstatus: " + okf.TaskOpen + "\n---\nthe quoted value body\n"},
	}
	for _, f := range forms {
		t.Run(f.name, func(t *testing.T) {
			h, stood := seed(t)
			in := okf.Concept{ID: path, Type: okf.TaskType, Content: f.file}
			_, err := h.Put(t.Context(), x, b, in, sdk.WriteOptions{})
			require.ErrorIs(t, err, sdctest.ErrRefused, "the incoming type's rule is the file's, under another caller's lease")
			require.Len(t, h.Rows(), stood, "a refused write writes no row")
		})
	}

	t.Run("an unleased type stands", func(t *testing.T) {
		h, stood := seed(t)
		note := "---\ntype: Note\ntitle: a note\nstatus: stable\n---\nthe replaced body\n"
		res, err := h.Put(t.Context(), x, b, okf.Concept{ID: path, Type: "Note", Content: note}, sdk.WriteOptions{})
		require.NoError(t, err, "an unleased incoming type stands under the seated lease")
		require.True(t, res.Changed)
		require.Len(t, h.Rows(), stood+1, "the write that stands is one row")
	})
}
