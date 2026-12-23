package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// An export over HTTP with since, from a cursor below the move of its base into a database of its own, goes on: the
// base's own log holds what changed before the move, so the archive carries the file the feed changed. Before, the
// route was refused, and before that it passed what changed before the move without writing the file.
func TestAnExportOverHTTPBelowABaseMoveWritesWhatChangedBeforeTheMove(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	older := service.New(home, nil, logger, service.Config{})
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	ctx := t.Context()
	b, err := older.CreateBundle(ctx, "agent", "older", "", "")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS "`+store.DatabaseName(b.ID, b.Slug)+`" WITH (FORCE)`)
	})
	const one = "---\ntype: Note\n---\n# older notes/one\n\nA note of the home.\n"
	_, _, err = older.PutConcept(ctx, writer, "older", "notes/one", one)
	require.NoError(t, err)
	// The cursor of an earlier export, and a change after it — the file the next export was to write.
	head, err := older.FeedHead(ctx, "older")
	require.NoError(t, err)
	_, _, err = older.PutConcept(ctx, writer, "older", "notes/one", one+"\nChanged before the move.\n")
	require.NoError(t, err)
	svc := service.New(home, nil, logger, service.Config{DatabasePerBase: true, OpenDatabase: teststore.BaseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	_, err = svc.MigrateBases(ctx, "cli:migrate-bases", []string{"older"}, true)
	require.NoError(t, err)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	reader, _, err := svc.Tokens().CreateToken(ctx, "agent", "export-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	after, err := svc.FeedHead(ctx, "older")
	require.NoError(t, err)

	out := callBytes(t, h, http.MethodGet, V1Prefix+"/bundles/older/export?since="+strconv.FormatInt(head, 10), reader, "", nil)
	require.Equal(t, http.StatusOK, out.status, "status %d, %s", out.status, out.contentType)
	require.Equal(t, mimeGzip, out.contentType, "the archive is begun")
	exported, entries := exportHead(t, out.body)
	assert.Equal(t, head, exported.Since)
	assert.Equal(t, after, exported.Cursor, "the cursor is the head of the base's own log")
	assert.False(t, exported.Whole)
	assert.Equal(t, []string{"notes/one.md", "index.md"}, archiveNames(entries), "the changed file and index.md")
	assert.Contains(t, entries[0].data, "Changed before the move.")

	// A cursor at the head's number answers an archive with no file but index.md.
	kept := callBytes(t, h, http.MethodGet, V1Prefix+"/bundles/older/export?since="+strconv.FormatInt(after, 10), reader, "", nil)
	require.Equal(t, http.StatusOK, kept.status, string(kept.body))
	assert.Equal(t, mimeGzip, kept.contentType)
	_, entries = exportHead(t, kept.body)
	assert.Equal(t, []string{"index.md"}, archiveNames(entries))
}
