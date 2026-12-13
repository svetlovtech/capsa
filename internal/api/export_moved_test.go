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

// An export over HTTP with since, from a cursor below the move of its base into a database of its own, is refused as
// the directory's is: 409, one line naming the remedy, and no archive begun. Before, the route read on and passed what
// changed before the move without writing the file. A cursor at the move's number goes on.
func TestAnExportOverHTTPBelowABaseMoveIsRefused(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	standTemplate(t, db, dsn)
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
	head, err := older.FeedHead(ctx)
	require.NoError(t, err)
	_, _, err = older.PutConcept(ctx, writer, "older", "notes/one", one+"\nChanged before the move.\n")
	require.NoError(t, err)
	svc := service.New(home, nil, logger, service.Config{DatabasePerBase: true, OpenDatabase: baseOpener(t, dsn), HomeURL: dsn})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	_, err = svc.MigrateBases(ctx, "cli:migrate-bases", []string{"older"}, true)
	require.NoError(t, err)
	mux := http.NewServeMux()
	NewHandler(svc).Register(mux)
	h := http.Handler(mux)
	reader, _, err := svc.CreateToken(ctx, "agent", "export-reader", []string{store.ScopeRead}, nil)
	require.NoError(t, err)

	out := callBytes(t, h, http.MethodGet, V1Prefix+"/bundles/older/export?since="+strconv.FormatInt(head, 10), reader, "", nil)
	require.Equal(t, http.StatusConflict, out.status, "status %d, %s", out.status, out.contentType)
	assert.Contains(t, string(out.body), "export the whole base once")
	assert.Contains(t, string(out.body), "into an empty directory")
	assert.NotEqual(t, mimeGzip, out.contentType, "no archive is begun")

	after, err := svc.FeedHead(ctx)
	require.NoError(t, err)
	kept := callBytes(t, h, http.MethodGet, V1Prefix+"/bundles/older/export?since="+strconv.FormatInt(after, 10), reader, "", nil)
	require.Equal(t, http.StatusOK, kept.status, string(kept.body))
	assert.Equal(t, mimeGzip, kept.contentType, "a cursor at or above the move goes on")
}
