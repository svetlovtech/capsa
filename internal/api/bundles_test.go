package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/okf"
)

// The three bundles one listing is asked about.
const (
	// slugStated is imported from an index.md that states a manifest.
	slugStated = "stated"
	// slugBare is imported from an index.md that states no key of a manifest.
	slugBare = "bare"
	// slugMade is made through the API, and was never imported.
	slugMade = "made"
)

// The index.md of a bundle directory: the bundle's own keys, then the lines of a manifest.
const (
	indexFront = "---\nokf_version: \"0.3\"\ntitle: \"Runbooks\"\ndescription: \"How a service is rolled back\"\n"
	indexBack  = "---\n\n# Runbooks\n\n- [Roll back](notes/roll-back.md)\n"
	// stated is a manifest as the lines of an index.md: two fields mapped to the kinds of the edges
	// they make, and a bundle that is not to be written into.
	stated = "x-capsa-links:\n  about: about\n  classes: instance_of\nx-capsa-write: read_only\n"
)

// bundleDirectory is a bundle whose index.md carries manifest between the bundle's own keys and the
// end of its frontmatter: "" for an index.md that states none. Its note carries the two fields the
// manifest maps.
func bundleDirectory(t *testing.T, manifest string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range map[string]string{
		"index.md":               indexFront + manifest + indexBack,
		"notes/roll-back.md":     "---\ntype: Note\ntitle: Roll back\ndescription: Take the order service back to its last release.\nabout: ./order-service.md\nclasses: [order-service]\n---\n# Roll back\n\nSteps.\n",
		"notes/order-service.md": "---\ntype: Note\ntitle: Order service\ndescription: The service a runbook is about.\n---\n# Order service\n\nFacts.\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
	}
	return root
}

// The listing answers a bundle's manifest as its import stored it — the pairs and the policy — and
// no `manifest` key at all for a bundle that has none: not null, not an empty object. The console's
// Bundles block reads both shapes from this one answer.
func TestAdminListBundlesAnswersTheManifestAsStored(t *testing.T) {
	svc, h, admin := adminAPI(t)
	_, err := svc.ImportBundle(t.Context(), "import", bundleDirectory(t, stated), slugStated, false, false)
	require.NoError(t, err)
	_, err = svc.ImportBundle(t.Context(), "import", bundleDirectory(t, ""), slugBare, false, false)
	require.NoError(t, err)
	r := call(t, h, methodPOST, "/api/admin/bundles", admin, `{"slug":"made","title":"Made"}`)
	require.Equal(t, http.StatusCreated, r.status, r.raw)

	// The manifest as the bundle holds it, for the listing to answer.
	stored, err := svc.Manifest(t.Context(), slugStated)
	require.NoError(t, err)
	asStored, err := json.Marshal(stored)
	require.NoError(t, err)

	r = call(t, h, methodGET, "/api/admin/bundles", admin, "")
	require.Equal(t, http.StatusOK, r.status, r.raw)
	rows := map[string]map[string]any{}
	for _, row := range rowsOf(t, r.body) {
		slug, _ := row["slug"].(string)
		rows[slug] = row
	}
	require.Len(t, rows, 3, r.raw)

	for _, c := range []struct {
		name string
		slug string
		// want is the manifest the settings answer; nil when they answer no key.
		want map[string]any
	}{
		{"imported with the keys", slugStated, map[string]any{
			"links": map[string]any{"about": "about", "classes": "instance_of"}, "write": okf.WriteReadOnly}},
		{"imported without a key", slugBare, nil},
		{"made through the API", slugMade, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			row := rows[c.slug]
			require.NotNil(t, row, "the bundle is listed: %s", r.raw)
			settings, ok := row["settings"].(map[string]any)
			require.True(t, ok, "settings is an object: %s", r.raw)
			got, has := settings["manifest"]
			if c.want == nil {
				assert.False(t, has, "no manifest key at all: %v", settings)
				return
			}
			require.True(t, has, "the settings carry the manifest: %v", settings)
			assert.Equal(t, c.want, got, "the pairs and the policy")
			raw, err := json.Marshal(got)
			require.NoError(t, err)
			assert.JSONEq(t, string(asStored), string(raw), "as the bundle stores it")
		})
	}
}
