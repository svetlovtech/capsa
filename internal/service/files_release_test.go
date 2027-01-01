package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/filestore"
	"github.com/svetlovtech/capsa/internal/filestore/filestoretest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// A file's bytes are content-addressed, and a blob goes when no row cites it: the three doors that end a
// citation — a file replaced, a concept purged from the trash, a base deleted — take the bytes out of the
// store after the row, and never a blob another row still cites. The store's directory is the fixture's.

// blobHeld says whether the store's directory holds the bytes under a hash.
func blobHeld(t *testing.T, dir, sum string) bool {
	t.Helper()
	fs, err := filestore.NewLocal(dir, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = fs.Close() })
	_, err = fs.Stat(t.Context(), sum)
	if errors.Is(err, store.ErrNotFound) {
		return false
	}
	require.NoError(t, err)
	return true
}

// ageBlob moves a blob's time a day back. The store takes no blob put a moment ago — a write stands between
// its Put and its row — and a test's blob was put one: the file is the store's own, under its hash.
func ageBlob(t *testing.T, dir, sum string) {
	t.Helper()
	old := time.Now().Add(-24 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, sum[:2], sum[2:4], sum), old, old))
}

var (
	deployFlow  = []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	deployPipe  = []byte("# Deploy flow\n\nEverything deploys from the pipeline.\n")
	releaseNote = []byte("# Release\n\nCut a release every second Tuesday.\n")
)

// A file uploaded again over its asset under other bytes: the bytes of the first leave the store — no row
// cites them — and the second's stand.
func TestAReplacedAssetsOldBytesLeaveTheStore(t *testing.T) {
	f, ctx, _, dir := assetFixture(t)
	a, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	ageBlob(t, dir, a.Asset.SHA256)

	b, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployPipe, &countingReader{r: bytes.NewReader(deployPipe)})
	require.NoError(t, err)
	require.NotEqual(t, a.Asset.SHA256, b.Asset.SHA256)
	assert.False(t, blobHeld(t, dir, a.Asset.SHA256), "the bytes no row cites left the store")
	assert.True(t, blobHeld(t, dir, b.Asset.SHA256), "the bytes the asset cites stand")
}

// A concept with an asset purged from the trash: its bytes leave the store with it.
func TestAPurgedAssetsBytesLeaveTheStore(t *testing.T) {
	f, ctx, _, dir := assetFixture(t)
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	a, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	require.NoError(t, f.svc.TrashConcept(ctx, writer, f.slug, a.Path))
	_, err = f.db.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() - interval '31 days' WHERE key = $1`, f.slug+"/"+a.Path)
	require.NoError(t, err)
	ageBlob(t, dir, a.Asset.SHA256)

	_, _, err = f.svc.PurgeTrash(ctx, time.Now().Add(-30*24*time.Hour))
	require.NoError(t, err)
	assert.False(t, blobHeld(t, dir, a.Asset.SHA256), "the purged asset's bytes left the store")
}

// The same bytes as two assets: one purged, the blob stands for the other and the other reads it; both
// purged, it goes.
func TestASharedBlobStandsWhileAnAssetCitesIt(t *testing.T) {
	f, ctx, _, dir := assetFixture(t)
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	first, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	second, err := putAsset(ctx, f, "runbook/deploy.md", "text/markdown", "The deploy flow, again", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	require.Equal(t, first.Asset.SHA256, second.Asset.SHA256, "one blob, cited twice")
	ageBlob(t, dir, first.Asset.SHA256)

	require.NoError(t, f.svc.TrashConcept(ctx, writer, f.slug, first.Path))
	_, err = f.db.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() - interval '31 days' WHERE key = $1`, f.slug+"/"+first.Path)
	require.NoError(t, err)
	_, _, err = f.svc.PurgeTrash(ctx, time.Now().Add(-30*24*time.Hour))
	require.NoError(t, err)
	assert.True(t, blobHeld(t, dir, first.Asset.SHA256), "the other asset cites the blob: it stands")
	_, rc, err := f.svc.OpenAsset(ctx, writer, f.slug, second.Path)
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, deployFlow, got, "the other asset reads its bytes")

	require.NoError(t, f.svc.TrashConcept(ctx, writer, f.slug, second.Path))
	_, err = f.db.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() - interval '31 days' WHERE key = $1`, f.slug+"/"+second.Path)
	require.NoError(t, err)
	_, _, err = f.svc.PurgeTrash(ctx, time.Now().Add(-30*24*time.Hour))
	require.NoError(t, err)
	assert.False(t, blobHeld(t, dir, first.Asset.SHA256), "nothing cites the blob any more: it goes")
}

// A base deleted: the bytes of its assets leave the store, and those of a base that stands stay.
func TestADeletedBasesBytesLeaveTheStore(t *testing.T) {
	f, ctx, _, dir := assetFixture(t)
	_, err := f.svc.CreateBundle(ctx, "test", "notes", "Notes", "")
	require.NoError(t, err)
	inBase, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	standing, err := f.svc.PutAsset(ctx, &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}, "notes",
		"release.md", "The release", "text/markdown", int64(len(releaseNote)), bytes.NewReader(releaseNote))
	require.NoError(t, err)
	ageBlob(t, dir, inBase.Asset.SHA256)

	require.NoError(t, f.svc.DeleteBundle(ctx, "agent", f.slug))
	assert.False(t, blobHeld(t, dir, inBase.Asset.SHA256), "the deleted base's bytes left the store")
	assert.True(t, blobHeld(t, dir, standing.Asset.SHA256), "a base that stands keeps its bytes")
}

// A blob put a moment ago is never taken, at a door or by the sweep: a write stands between its Put and its row,
// and a Put of a hash the store holds moves the blob's time. The sweep takes it once it is old — and what no door
// named, a write that failed after its Put.
func TestAYoungBlobStandsUntilTheSweepTakesItOld(t *testing.T) {
	f, ctx, _, dir := assetFixture(t)
	a, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	ageBlob(t, dir, a.Asset.SHA256)
	fs, err := filestore.NewLocal(dir, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = fs.Close() })
	// A write of the same bytes begins: its Put moves the blob's time, and its row is not written yet.
	require.NoError(t, fs.Put(ctx, a.Asset.SHA256, int64(len(deployFlow)), bytes.NewReader(deployFlow)))

	// The asset is replaced: the door frees the hash, and leaves the blob — young.
	b, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployPipe, &countingReader{r: bytes.NewReader(deployPipe)})
	require.NoError(t, err)
	assert.True(t, blobHeld(t, dir, a.Asset.SHA256), "a young blob stands: a write may be between its Put and its row")
	n, err := f.svc.SweepFiles(ctx)
	require.NoError(t, err)
	assert.Zero(t, n, "the sweep leaves a young blob too")

	// An hour past for both, and a blob no row ever cited — a write that failed after its Put.
	orphanText := "a file whose write failed after its Put"
	orphan := sumOf([]byte(orphanText))
	require.NoError(t, fs.Put(ctx, orphan, int64(len(orphanText)), strings.NewReader(orphanText)))
	for _, sum := range []string{a.Asset.SHA256, orphan} {
		ageBlob(t, dir, sum)
	}
	n, err = f.svc.SweepFiles(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, n, "the freed hash and the orphan go; the asset's bytes stand")
	assert.False(t, blobHeld(t, dir, a.Asset.SHA256))
	assert.False(t, blobHeld(t, dir, orphan))
	assert.True(t, blobHeld(t, dir, b.Asset.SHA256), "a blob a row cites is never taken")
}

// refusingTake is a file store whose Delete refuses — the store went away between the question and the take —
// and answers every other call as the store it wraps.
type refusingTake struct {
	filestore.Store
}

func (refusingTake) Delete(context.Context, string) error {
	return errors.New("the store refused the delete")
}

// A take that fails is one line by the hash and by the door, never a failed door: the row is gone, the bytes
// stand, and the sweep takes them once the store answers.
func TestATakeThatFailsIsLoggedByHashAndTheSweepComesBack(t *testing.T) {
	local, err := filestore.NewLocal(filepath.Join(t.TempDir(), "files"), 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = local.Close() })
	var logs bytes.Buffer
	st, _, _ := teststore.StoreOnDB(t)
	svc := New(st, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	svc.SetFileStore(refusingTake{local})
	_, err = svc.CreateBundle(t.Context(), "test", "kb", "Knowledge", "")
	require.NoError(t, err)
	f := serviceFixture{svc: svc, repo: st, slug: "kb"}
	a, err := putAsset(t.Context(), f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	ageBlob(t, local.Dir(), a.Asset.SHA256)

	require.NoError(t, svc.DeleteBundle(t.Context(), "agent", "kb"), "the door itself does not fail: the row is gone, the bytes stand")
	assert.True(t, blobHeld(t, local.Dir(), a.Asset.SHA256), "the bytes stand: the store refused")
	var line string
	for l := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(l, a.Asset.SHA256) {
			line = l
		}
	}
	require.NotEmpty(t, line, "one line names the hash")
	assert.Contains(t, line, `door="a deleted base"`, "and the door")
	assert.Contains(t, line, "step=take", "and the step that failed")
	assert.NotContains(t, line, "deploy", "and never a path or a byte")

	svc.SetFileStore(local)
	n, err := svc.SweepFiles(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the sweep comes back for what stands")
	assert.False(t, blobHeld(t, local.Dir(), a.Asset.SHA256))
}

// The sweep over a bucket: an object no row cites and an hour old goes, and one an asset cites stands.
func TestTheSweepTakesFromABucketWhatNoRowCites(t *testing.T) {
	f := newServiceFixture(t)
	_, err := f.svc.CreateBundle(t.Context(), "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	bucket := filestoretest.NewS3(t)
	f.svc.SetFileStore(bucket.Store(t))
	ctx := t.Context()
	a, err := putAsset(ctx, f, "docs/deploy.md", "text/markdown", "The deploy flow", deployFlow, &countingReader{r: bytes.NewReader(deployFlow)})
	require.NoError(t, err)
	orphan := sumOf(releaseNote)
	fs := bucket.Store(t)
	require.NoError(t, fs.Put(ctx, orphan, int64(len(releaseNote)), bytes.NewReader(releaseNote)))
	old := time.Now().Add(-24 * time.Hour)
	bucket.Age(a.Asset.SHA256, old)
	bucket.Age(orphan, old)

	n, err := f.svc.SweepFiles(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	_, held := bucket.Object(orphan)
	assert.False(t, held, "the orphan went")
	got, held := bucket.Object(a.Asset.SHA256)
	require.True(t, held, "the asset's bytes stand")
	assert.Equal(t, deployFlow, got)
}

// The same bytes as assets of two bases, each in a database of its own. One is purged: the blob stands — the
// other database cites it. A database that cannot be opened ends the question, and nothing is taken: the other base
// is deleted while a third's database cannot be opened, and the blob stands until the sweep, with every database
// asked, takes it.
func TestASharedBlobIsAskedOfEveryDatabase(t *testing.T) {
	home, db, dsn := teststore.StoreOnDB(t)
	teststore.StandTemplate(t, db, dsn)
	opener := teststore.BaseOpener(t, dsn)
	refused := ""
	svc := New(home, nil, slog.New(slog.DiscardHandler), Config{DatabasePerBase: true,
		OpenDatabase: func(ctx context.Context, database string) (store.Store, error) {
			if database == refused {
				return nil, errors.New("the database was dropped by hand")
			}
			return opener(ctx, database)
		}})
	t.Cleanup(func() { _ = svc.CloseBaseStores() })
	ctx := t.Context()
	dir := t.TempDir()
	svc.SetFileDir(dir)
	writer := &store.Token{Name: "agent", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	own, err := svc.CreateBundle(ctx, "agent", "own", "", "")
	require.NoError(t, err)
	_, err = svc.CreateBundle(ctx, "agent", "second", "", "")
	require.NoError(t, err)
	broken, err := svc.CreateBundle(ctx, "agent", "broken", "", "")
	require.NoError(t, err)
	a, err := svc.PutAsset(ctx, writer, "own", "docs/deploy.md", "The deploy flow", "text/markdown", int64(len(deployFlow)), bytes.NewReader(deployFlow))
	require.NoError(t, err)
	b, err := svc.PutAsset(ctx, writer, "second", "docs/deploy.md", "The deploy flow", "text/markdown", int64(len(deployFlow)), bytes.NewReader(deployFlow))
	require.NoError(t, err)
	require.Equal(t, a.Asset.SHA256, b.Asset.SHA256, "one blob, cited from two databases")
	ageBlob(t, dir, a.Asset.SHA256)

	// Purged in the first base: the second's row cites the blob, and it stands.
	require.NoError(t, svc.TrashConcept(ctx, writer, "own", a.Path))
	ownDB, err := sql.Open("pgx", mustInDatabase(t, dsn, store.DatabaseName(own.ID, own.Slug)))
	require.NoError(t, err)
	t.Cleanup(func() { _ = ownDB.Close() })
	_, err = ownDB.ExecContext(ctx, `UPDATE concepts SET deleted_at = now() - interval '40 days' WHERE key = $1`, "own/"+a.Path)
	require.NoError(t, err)
	_, _, err = svc.PurgeTrash(ctx, time.Now().Add(-30*24*time.Hour))
	require.NoError(t, err)
	assert.True(t, blobHeld(t, dir, a.Asset.SHA256), "cited from the other base's database")

	// The third base's database can no longer be opened: the question cannot be asked of it, and nothing is taken.
	svc.baseStores.closeNamed(broken.Database)
	refused = broken.Database
	require.NoError(t, svc.DeleteBundle(ctx, "agent", "second"))
	assert.True(t, blobHeld(t, dir, a.Asset.SHA256), "a database that could not be asked: a row there may cite the hash")

	// With the third base gone from the registry every database is asked, and the sweep takes the blob.
	require.NoError(t, home.DeleteBundle(ctx, "broken", nil))
	n, err := svc.SweepFiles(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.False(t, blobHeld(t, dir, a.Asset.SHA256))
}
