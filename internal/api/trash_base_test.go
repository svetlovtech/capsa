package api

import (
	"context"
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

// A base in a database of its own (CAPSA_DATABASE_PER_BASE on): the delete's route and the restore's write the
// base's own log, and the reads answer through it: a concept in the trash is 404, and live again after the
// restore.
func TestTheDeleteAndTheRestoreWriteABaseOfItsOwn(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := service.New(home, nil, logger, service.Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	ctx := t.Context()
	b, err := older.CreateBundle(ctx, "agent", "own", "", "")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.DatabaseName(b.ID, b.Slug)+`" WITH (FORCE)`)
	})
	_, _, err = older.PutConcept(ctx, writer, "own", "notes/one", noteFile("one"))
	require.NoError(t, err)
	svc := service.New(home, nil, logger, service.Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	_, err = svc.MigrateBases(ctx, "cli:migrate-bases", []string{"own"}, true)
	require.NoError(t, err)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	full, _, err := svc.Tokens().CreateToken(ctx, "agent", "full", []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	tok, err := svc.Tokens().Authenticate(ctx, full)
	require.NoError(t, err)

	head, err := svc.FeedHead(ctx, "own")
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, call(t, h, http.MethodDelete, V1Prefix+"/bundles/own/concepts/notes/one", full, "").status)
	assert.Equal(t, http.StatusNotFound, call(t, h, methodGET, V1Prefix+"/bundles/own/concepts/notes/one", full, "").status, "a concept in the trash")
	back := call(t, h, methodPOST, V1Prefix+"/bundles/own/restore/notes/one", full, "")
	require.Equal(t, http.StatusOK, back.status, back.raw)
	assert.EqualValues(t, 2, back.obj()["version"])
	assert.Equal(t, http.StatusOK, call(t, h, methodGET, V1Prefix+"/bundles/own/concepts/notes/one", full, "").status)

	// The base's own log carries the delete and the restore in its feed since the cursor below it, and both rows
	// stand in the audit.
	page, err := svc.Changes(ctx, tok, &head, "own", 0)
	require.NoError(t, err)
	var kinds []string
	for _, c := range page.Changes {
		if c.Path == "notes/one" {
			kinds = append(kinds, c.Kind)
		}
	}
	assert.Equal(t, []string{store.ActionConceptDelete, store.ActionConceptRestore}, kinds)
	// The audit over the logs of the whole installation, from the beginning of every log.
	zero := int64(0)
	audit, err := svc.AuditCursor(ctx, &zero, "", 100)
	require.NoError(t, err)
	var actions []string
	for _, e := range audit.Audit {
		if e.Path == "notes/one" {
			actions = append(actions, e.Action)
		}
	}
	assert.Contains(t, actions, store.ActionConceptDelete)
	assert.Contains(t, actions, store.ActionConceptRestore)
}
