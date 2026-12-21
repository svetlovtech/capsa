package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A base's move into a database of its own carries its connections with their secrets and its assets — each as it
// stood, under the ids it had — and the home holds none of them after it: the other base's stand there still. The
// ids the moved rows had are nobody's else in the base's database: the next connection and the next asset written
// there take a number above them.
func TestAMoveCarriesTheConnectionsTheirSecretsAndTheAssets(t *testing.T) {
	s, homeDB, dsn, name, open := migrateFixture(t)
	ctx := t.Context()
	b := &store.Bundle{ID: "b1", Slug: "one"}
	other := &store.Bundle{ID: "b2", Slug: "two"}
	aConnection := func(bundleID, title string) *store.Connection {
		return &store.Connection{BundleID: bundleID, Provider: "gdrive", Title: title, Root: "folder-" + title,
			MaxMB: 20, NextPassAt: time.Now().Add(time.Hour), State: store.ConnectionActive}
	}
	anAsset := func(r store.Store, bundle *store.Bundle, path string, connectionID int64, externalID string) {
		_, err := r.UpsertConceptIn(ctx, &store.Concept{BundleID: bundle.ID, Path: path, Type: "Asset", Title: path, Status: "stable",
			Frontmatter: []byte(`{"type":"Asset"}`), Content: "---\ntype: Asset\n---\n", ContentHash: path}, bundle, "worker:connections",
			store.WriteOptions{Asset: &store.AssetInput{ConnectionID: connectionID, ExternalID: externalID, Kind: store.AssetConnection,
				Name: path, Path: "folder/" + path, MediaType: "application/pdf", Size: 12, State: store.AssetPending}})
		require.NoError(t, err)
	}
	made, err := s.CreateConnection(ctx, aConnection(b.ID, "Papers"), `{"refresh_token":"fixture-one"}`,
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	// The other base's connection takes the number after it, and stays.
	_, err = s.CreateConnection(ctx, aConnection(other.ID, "Other"), `{"refresh_token":"fixture-two"}`,
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	// An asset of the base under its connection, written as a pass writes one: the concept's own write.
	anAsset(s, b, "files/one", made.ID, "ext-1")
	// The connection's cursor is where a pass left it.
	landed, err := s.ConnectionSynced(ctx, made.ID, "", "page-3", time.Now().Add(time.Hour), nil, nil)
	require.NoError(t, err)
	require.True(t, landed)

	moved, err := s.MigrateBase(ctx, b, dsn, open, store.AuditRow{Actor: "cli:migrate", Action: store.ActionBundleMigrate})
	require.NoError(t, err)
	for _, table := range []string{"connections", "connection_secrets", "assets"} {
		assert.Equal(t, int64(1), moved.Rows[table], "the move counts %s among the rows it carried", table)
	}

	// The home: none of the base's, and the other base's whole.
	for table, query := range map[string]string{
		"connections": `SELECT count(*) FROM connections WHERE bundle_id = 'b1'`,
		"connection_secrets": `SELECT count(*) FROM connection_secrets
			WHERE connection_id NOT IN (SELECT id FROM connections WHERE bundle_id = 'b2')`,
		"assets": `SELECT count(*) FROM assets`,
	} {
		var n int64
		require.NoError(t, homeDB.QueryRowContext(ctx, query).Scan(&n), table)
		assert.Zero(t, n, "the home holds none of the base's %s", table)
	}
	for table, query := range map[string]string{
		"connections":        `SELECT count(*) FROM connections WHERE bundle_id = 'b2'`,
		"connection_secrets": `SELECT count(*) FROM connection_secrets`,
	} {
		var n int64
		require.NoError(t, homeDB.QueryRowContext(ctx, query).Scan(&n), table)
		assert.Equal(t, int64(1), n, "the other base's %s stands in the home", table)
	}

	// The base's database answers each as the home did: the row under its id and without its secret, the cursor where
	// the pass left it, the secret by its one read, the asset by the connection and the provider's id of it.
	base, err := open(ctx, name)
	require.NoError(t, err)
	list, err := base.ListConnections(ctx, b.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, made.ID, list[0].ID, "the row keeps its id")
	assert.Equal(t, "Papers", list[0].Title)
	assert.Equal(t, "page-3", list[0].Cursor)
	secret, err := base.ConnectionSecret(ctx, made.ID)
	require.NoError(t, err)
	assert.JSONEq(t, `{"refresh_token":"fixture-one"}`, secret, "the secret moved with its connection")
	asset, path, version, err := base.AssetByExternal(ctx, made.ID, "ext-1")
	require.NoError(t, err)
	assert.Equal(t, "files/one", path)
	assert.Equal(t, 1, version)
	assert.Equal(t, store.AssetPending, asset.State)
	none, err := base.ListConnections(ctx, other.ID)
	require.NoError(t, err)
	assert.Empty(t, none, "the other base's connection is not there")

	// The moved ids are taken: the next rows written in the base's database stand above them.
	next, err := base.CreateConnection(ctx, aConnection(b.ID, "Later"), `{"refresh_token":"fixture-three"}`,
		store.AuditRow{Actor: "admin:ada", Action: store.ActionConnectionCreate})
	require.NoError(t, err)
	assert.Equal(t, made.ID+1, next.ID, "a connection's serial stands one past the greatest id moved")
	anAsset(base, b, "files/two", next.ID, "ext-2")
	written, _, _, err := base.AssetByExternal(ctx, next.ID, "ext-2")
	require.NoError(t, err)
	assert.Equal(t, asset.ID+1, written.ID, "an asset's serial stands one past the greatest id moved")
}
