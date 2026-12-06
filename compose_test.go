package capsa

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// The compose file is the first run most people make: it passes the server
// only what the server reads, its default for the embeddings model is the
// binary's own — a name written twice must not drift apart — and an unset
// value is off, not a default written there.
func TestComposePassesWhatTheServerReads(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			// A list, not a map: an entry with no `=` is unset in the
			// container unless the host sets it (docker compose v2.40.3,
			// 2026-12-03), which is what the query instruction needs.
			Environment []string `yaml:"environment"`
			CapDrop     []string `yaml:"cap_drop"`
			SecurityOpt []string `yaml:"security_opt"`
			ReadOnly    bool     `yaml:"read_only"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	for _, name := range []string{"helix", "capsa"} {
		assert.Contains(t, doc.Services[name].CapDrop, "ALL", name)
		assert.Contains(t, doc.Services[name].SecurityOpt, "no-new-privileges:true", name)
	}
	assert.True(t, doc.Services["capsa"].ReadOnly)
	entries := doc.Services["capsa"].Environment
	require.NotEmpty(t, entries)
	env, bare := map[string]string{}, map[string]bool{}
	for _, entry := range entries {
		name, value, assigned := strings.Cut(entry, "=")
		assert.NotContains(t, env, name, "%s is passed once", name)
		env[name], bare[name] = value, !assigned
	}

	for k := range env {
		assert.Contains(t, settings, k, "docker-compose.yml passes %s, which the server does not read", k)
	}
	assert.Equal(t, "${CAPSA_EMBEDDINGS_MODEL:-"+defaultEmbeddingsModel+"}", env["CAPSA_EMBEDDINGS_MODEL"],
		"the compose default of the embeddings model is the binary's")
	// An unset value is off, not a default written there — for the reranker
	// and the embeddings, and for the settings that only ever pass through:
	// the tool groups, the fallback endpoint and the data-collection request.
	for _, k := range []string{"CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_RERANK_BASE_URL", "CAPSA_TOOLS",
		"CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "CAPSA_EMBEDDINGS_DATA_COLLECTION",
		"CAPSA_EMBEDDINGS_TIMEOUT_SECONDS"} {
		assert.Equal(t, "${"+k+":-}", env[k], "%s passes through, and an unset value is off, not a default written here", k)
	}
	// No setting takes a key: capsa stores plaintext, and nothing reads one.
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY")
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY_FILE")
	// The instruction is the one setting an empty value does not mean the
	// default for: unset, the server sends the named model its own; empty,
	// it sends none. So it is a bare entry. The recipe and the width are bare
	// for the other reason (docker compose v2.40.3, 2026-12-06): a bare name
	// takes the host's value — the .env beside the compose file included —
	// and stays unset without one, so neither default is written here twice,
	// and a restored graph comes up under the identity its vectors were made
	// with once the operator sets the two.
	var bareNames []string
	for k, isBare := range bare {
		if isBare {
			bareNames = append(bareNames, k)
		}
	}
	slices.Sort(bareNames)
	assert.Equal(t, []string{"CAPSA_EMBEDDINGS_DIM", "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_RECIPE"}, bareNames,
		"no default here, not even an empty one")
}

// One HelixDB image everywhere it exists: the compose file's server, the CI
// test job's and the smoke script's default are the same pinned tag, so a run
// on one machine is a run on another — and no image of the store that
// stood before the graph is named anywhere in the wiring's files.
func TestOneHelixImageEverywhere(t *testing.T) {
	const image = "ghcr.io/helixdb/helixdb:v0.0.21"
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &compose))
	assert.Equal(t, image, compose.Services["helix"].Image, "docker-compose.yml")
	// The needles are written in two parts: the tree is grepped for the old
	// store's names, and a test that pins their absence may not be a hit.
	assert.NotContains(t, compose.Services, "post"+"gres", "the old database service has gone")
	assert.NotContains(t, string(raw), "parade"+"db/"+"parade"+"db", "no old database image anywhere in the compose file")

	ci, err := os.ReadFile(".github/workflows/ci.yml")
	require.NoError(t, err)
	assert.Contains(t, string(ci), "docker create --name helix-extract "+image,
		"the test job copies the server out of the pinned image")
	assert.NotContains(t, string(ci), "parade"+"db/"+"parade"+"db", "no old database image anywhere in ci.yml")

	smoke, err := os.ReadFile("scripts/smoke.sh")
	require.NoError(t, err)
	assert.Contains(t, string(smoke), "SMOKE_HELIX_IMAGE:-"+image,
		"the smoke script's default server image is the pinned one")
	assert.NotContains(t, string(smoke), "parade"+"db/"+"parade"+"db", "no old database image anywhere in scripts/smoke.sh")
}

// A fresh named volume is root's, and the image runs as its own user (65532):
// with the volume mounted at /data the server could not create db/manifest in
// it (Permission denied) and retried forever — `docker compose up -d helix`
// never became ready (image v0.0.21, 2026-12-05). The volume is mounted where
// the image holds its own directory, and the server is told that path.
func TestComposeMountsTheVolumeWhereTheImageOwnsIt(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Environment []string `yaml:"environment"`
			Volumes     []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	helix := doc.Services["helix"]
	require.Contains(t, helix.Environment, "HELIX_DATA_DIR=/var/lib/helix")
	require.NotEmpty(t, helix.Volumes)
	for _, mount := range helix.Volumes {
		_, target, found := strings.Cut(mount, ":")
		require.True(t, found, "a mount is source:target")
		assert.Equal(t, "/var/lib/helix", target, "the directory the image owns")
	}
}
