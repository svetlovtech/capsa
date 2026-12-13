package service

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// sourceDocument is a Document's file naming a source by its hash: what an export writes of a file the door
// stored. The source stands under files/<sum>, which the directory may not hold.
func sourceDocument(title, sum string) string {
	return "---\ntype: Document\ntitle: " + title + "\n" + okf.SourceSHAKey + ": " + sum + "\n" + okf.SourceReaderKey + ": txt\n---\nthe text that was read\n"
}

// What the second of two imports is to the change feed when its Documents stand unchanged. A run that stores
// a source is a change: its row is written, the feed names it, and the export by --since after the cursor
// read before it is a whole window that carries the source. A run that stores nothing writes no row. A run
// that fails after it stored one keeps its row, complete:false.
func TestAnImportThatStoresASourceIsAChangeTheFeedNames(t *testing.T) {
	source := []byte("the file a Document was read from")
	sum := sumOf(source)
	// other names a file whose bytes are not the ones its name says: the store refuses it whole.
	other := sumOf([]byte("another file"))
	cases := []struct {
		name string
		// beside is a second Document of the directory, at both runs.
		beside map[string]string
		// files is what the directory holds under files/ at its second run.
		files map[string]string
		// refused says the second run fails after it stored a source.
		refused bool
		// stored is how many sources the second run stored, and rows how many of the import's rows stand
		// after it.
		stored, rows int
		// complete is what the last row says of its run.
		complete bool
		// fed is what the change feed names since the cursor, and carried the files the window writes.
		fed     []string
		carried []string
	}{
		{name: "the source comes beside an unchanged Document",
			files:  map[string]string{SourceName(sum): string(source)},
			stored: 1, rows: 2, complete: true,
			fed: []string{auditBundleImport}, carried: []string{SourceName(sum)}},
		{name: "the source is nowhere again",
			rows: 1, complete: true},
		{name: "a source is stored and a later one is refused",
			beside:  map[string]string{"b.md": sourceDocument("B", other)},
			files:   map[string]string{SourceName(sum): string(source), SourceName(other): "bytes its name does not say"},
			refused: true,
			stored:  1, rows: 2, complete: false,
			fed: []string{auditBundleImport}, carried: []string{SourceName(sum)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo := rowService(t)
			ctx := t.Context()
			files := map[string]string{"a.md": sourceDocument("A", sum)}
			maps.Copy(files, tc.beside)
			dir := writeFiles(t, files)
			_, err := svc.ImportBundle(ctx, "import", dir, "kb", false, false)
			require.NoError(t, err)
			assertImportRows(t, svc, repo, 1)

			// A folder kept in step with the bundle, and the cursor its next export starts from.
			mirror := t.TempDir()
			_, err = svc.ExportBundle(ctx, "kb", mirror, false)
			require.NoError(t, err)
			before := treeOf(t, mirror)
			cursor, err := svc.FeedHead(ctx, "kb")
			require.NoError(t, err)

			// The sources come beside the unchanged Documents, and the same import runs again.
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "files"), 0o700))
			for rel, data := range tc.files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(data), 0o600))
			}
			st, err := svc.ImportBundle(ctx, "import", dir, "kb", false, false)
			require.NotNil(t, st)
			if tc.refused {
				require.ErrorIs(t, err, store.ErrBlobHash)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.stored, st.SourcesStored)
			assert.Zero(t, st.changed(), "no concept was stored")
			assert.Equal(t, tc.complete, st.Complete)
			assertImportRows(t, svc, repo, tc.rows)

			// The last of the import's rows says what its run did: identifiers and counts.
			var last *store.AuditEntry
			entries := auditEntries(t, repo)
			for i := range entries {
				if entries[i].Action == auditBundleImport && (last == nil || entries[i].ID > last.ID) {
					last = &entries[i]
				}
			}
			require.NotNil(t, last, "the first run's row stands")
			var detail struct {
				Complete      bool `json:"complete"`
				SourcesStored int  `json:"sources_stored"`
			}
			require.NoError(t, json.Unmarshal(last.Detail, &detail))
			assert.Equal(t, tc.complete, detail.Complete, "the row says whether its run is complete")
			assert.Equal(t, tc.stored, detail.SourcesStored)

			since := cursor
			page, err := svc.Changes(ctx, systemToken("cli:import"), &since, "kb", MaxChangesLimit)
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.fed, kinds(page), "the feed since the cursor")

			d, err := svc.ExportBundleSince(ctx, "kb", mirror, cursor, true)
			require.NoError(t, err)
			assert.Equal(t, cursor, d.Since)
			assert.Zero(t, d.Changed, "an import's row names no concept: the window is whole, or empty")
			assert.Equal(t, tc.rows > 1, d.Whole)
			assert.ElementsMatch(t, tc.carried, written(t, mirror, before), "the files the window carries")
		})
	}
}

// Through the door a source is stored with its Document in one request. The feed names the Document's
// write — a concept.put row with its path — and never the blob's own row; an export by --since carries the
// Document's file and the source.
func TestAFileStoredThroughTheDoorIsNamedByTheFeed(t *testing.T) {
	f := newServiceFixture(t)
	ctx := t.Context()
	_, err := f.svc.CreateBundle(ctx, "test", f.slug, "Knowledge", "")
	require.NoError(t, err)
	mirror := t.TempDir()
	_, err = f.svc.ExportBundle(ctx, f.slug, mirror, false)
	require.NoError(t, err)
	before := treeOf(t, mirror)
	cursor, err := f.svc.FeedHead(ctx, f.slug)
	require.NoError(t, err)

	content := []byte("# Deploy flow\n\nEverything deploys from the repo root.\n")
	file, err := putFile(f, "docs/deploy.txt", "text/plain", "The deploy flow", content, bytes.NewReader(content))
	require.NoError(t, err)

	since := cursor
	page, err := f.svc.Changes(ctx, systemToken("cli:import"), &since, f.slug, MaxChangesLimit)
	require.NoError(t, err)
	require.Len(t, page.Changes, 1, "one write: the Document's")
	assert.Equal(t, store.ActionConceptPut, page.Changes[0].Kind)
	assert.Equal(t, "docs/deploy", page.Changes[0].Path)
	assert.Equal(t, "agent", page.Changes[0].Actor)
	assert.NotNil(t, auditOf(auditEntries(t, f.repo), store.ActionBlobPut, file.SHA256), "the blob's row is in the audit log")

	d, err := f.svc.ExportBundleSince(ctx, f.slug, mirror, cursor, true)
	require.NoError(t, err)
	assert.False(t, d.Whole, "a concept's row names a concept, not the whole bundle")
	assert.Equal(t, 1, d.Changed)
	assert.ElementsMatch(t, []string{"docs/deploy.md", filepath.FromSlash(SourceName(file.SHA256))}, written(t, mirror, before))
	raw, err := os.ReadFile(filepath.Join(mirror, filepath.FromSlash(SourceName(file.SHA256))))
	require.NoError(t, err)
	assert.Equal(t, content, raw, "the source as it was written")
}
