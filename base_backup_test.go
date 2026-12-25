package capsa

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/store/postgres"
)

// With the setting on, through the wiring the server runs: an installation with two bases in databases of their own
// is backed up under the home alone — the registry names its bases — and another installation, an empty home on a
// server that has neither the template nor a base's database, is restored from the file: the template is stood, each
// database is made, and the export of each base gives the bytes the first gave; the token of the first answers on the
// second.
func TestWithTheSettingOnABackupAndARestoreSpanEveryBase(t *testing.T) {
	s := ownBaseOf(t)
	svc, home, p := s.svc, s.home, s.p
	ctx := t.Context()
	for _, slug := range []string{"one", "two"} {
		_, err := svc.ImportBundleWith(ctx, "cli:import", "testdata/smoke", slug, service.ImportOptions{})
		require.NoError(t, err)
		b, err := home.GetBundle(ctx, slug)
		require.NoError(t, err)
		require.NotEmpty(t, b.Database, "the registry's row names the database of %s", slug)
	}
	secret, tok, err := svc.Tokens().CreateToken(ctx, "cli:test", "kept", []string{store.ScopeRead, store.ScopeWrite}, []string{"one"})
	require.NoError(t, err)

	// The archive is written under the home alone: what the registry names follows.
	path := filepath.Join(t.TempDir(), "capsa.bak")
	out, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	m, err := postgres.Backup(ctx, out, postgres.About{Build: postgres.Build{Version: "test"}},
		[]postgres.Source{{Name: postgres.HomeName, URL: p.URL}})
	require.NoError(t, err)
	require.NoError(t, out.Close())
	require.Len(t, m.Databases, 3, "the home and the two bases' databases")
	marked := make([]bool, 0, len(m.Databases))
	for _, d := range m.Databases {
		marked = append(marked, d.Base)
	}
	assert.Equal(t, []bool{false, true, true}, marked)
	first := map[string]map[string]string{"one": exportedFiles(t, svc, "one"), "two": exportedFiles(t, svc, "two")}

	// The names are given back: the source's bases are gone, and the template with them.
	require.NoError(t, svc.CloseBaseStores())
	dropDatabases(t, p, `b\_%`)
	dropDatabases(t, p, `capsa_template`)

	// Another installation: an empty home with the two extensions, and nothing else.
	to := bareDoorDatabase(t)
	t.Cleanup(func() {
		dropDatabases(t, to, `b\_%`)
		dropDatabases(t, to, `capsa_template`)
	})
	in, err := os.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = in.Close() })
	restored, err := postgres.Restore(ctx, in, []postgres.Source{{Name: postgres.HomeName, URL: to.URL}},
		postgres.RestoreOptions{PerBase: true})
	require.NoError(t, err)
	assert.Equal(t, m, restored)

	on := doorConfig(to.URL)
	on.DatabasePerBase = true
	second, _, _, err := on.NewStore(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = second.Close() })
	again, err := on.NewService(second, nil, slog.Default())
	require.NoError(t, err)
	t.Cleanup(func() { _ = again.CloseBaseStores() })
	for slug, files := range first {
		assert.Equal(t, files, exportedFiles(t, again, slug), "the export of %s", slug)
		b, err := second.GetBundle(ctx, slug)
		require.NoError(t, err)
		assert.NotEmpty(t, b.Database, "the registry of the restored home names the database of %s", slug)
	}
	kept, err := again.Tokens().Authenticate(ctx, secret)
	require.NoError(t, err)
	assert.Equal(t, tok.ID, kept.ID)
	assert.Equal(t, tok.Scopes, kept.Scopes)
}
