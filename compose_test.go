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
// only what the server reads, without the `local-embeddings` profile its
// default for the embeddings model is the binary's own — the name is written
// once, in the binary — and an unset value is off, not a default written
// there. The profile itself is TestComposeLocalEmbeddingsProfile.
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
	// The model is not named here at all: empty is the binary's default
	// (envOr), under the operator's variable first, the profile's second.
	assert.True(t, strings.HasPrefix(env["CAPSA_EMBEDDINGS_MODEL"], "${CAPSA_EMBEDDINGS_MODEL:-${COMPOSE_PROFILES:+"),
		"the operator's model first, the profile's second, nothing without the profile: %s", env["CAPSA_EMBEDDINGS_MODEL"])
	assert.NotContains(t, "${"+defaultEmbeddingsModel, env["CAPSA_EMBEDDINGS_MODEL"],
		"a name written twice drifts apart: the compose default is the binary's own")
	// An unset value is off, not a default written there — for the reranker
	// and the embeddings, and for the settings that only ever pass through:
	// the tool groups, the fallback endpoint and the data-collection request.
	// The base URL and the width pass through the same way, with the profile's
	// value as the second default (TestComposeLocalEmbeddingsProfile).
	for _, k := range []string{"CAPSA_RERANK_BASE_URL", "CAPSA_TOOLS",
		"CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "CAPSA_EMBEDDINGS_DATA_COLLECTION",
		"CAPSA_EMBEDDINGS_TIMEOUT_SECONDS"} {
		assert.Equal(t, "${"+k+":-}", env[k], "%s passes through, and an unset value is off, not a default written here", k)
	}
	// No setting takes a key: capsa stores plaintext, and nothing reads one.
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY")
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY_FILE")
	// The instruction is the one setting an empty value does not mean the
	// default for: unset, the server sends the named model its own; empty,
	// it sends none. So it is a bare entry. The recipe is bare for the other
	// reason (docker compose v2.40.3, 2026-12-06): a bare name takes the
	// host's value — the .env beside the compose file included — and stays
	// unset without one, so no default is written here twice, and a restored
	// graph comes up under the identity its vectors were made with once the
	// operator sets the recipe. The width is not bare: it carries the
	// profile's value as its second default, because the profile's model has
	// a width of its own (TestComposeLocalEmbeddingsProfile).
	var bareNames []string
	for k, isBare := range bare {
		if isBare {
			bareNames = append(bareNames, k)
		}
	}
	slices.Sort(bareNames)
	assert.Equal(t, []string{"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "CAPSA_EMBEDDINGS_RECIPE"}, bareNames,
		"no default here, not even an empty one")
}

// profileDefault cuts the default out of `${NAME:-<default>}`; found is
// false when the entry does not carry the variable.
func profileDefault(name, entry string) (value string, found bool) {
	i := strings.Index(entry, "${"+name+":-")
	if i < 0 {
		return "", false
	}
	rest := entry[i+len(name)+4:]
	value, _, closed := strings.Cut(rest, "}")
	if !closed {
		return "", false
	}
	return value, true
}

// The `local-embeddings` profile is opt-in and nobody gets it unless they
// name it: one service more, under the profile alone, and the two that ran
// before it run without one. capsa is pointed at it by the interpolation,
// which sees COMPOSE_PROFILES and not `--profile` (docker compose v2.40.3,
// 2026-12-06) — so the entries that carry the profile's values say so, and
// without the profile each of them is empty: off, or the binary's default.
// The profile's model is written once for both services, and it is a model
// the bare entry of the query instruction already serves right: it needs no
// instruction of its own.
func TestComposeLocalEmbeddingsProfile(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Image       string   `yaml:"image"`
			Profiles    []string `yaml:"profiles"`
			Command     string   `yaml:"command"`
			Environment []string `yaml:"environment"`
			CapDrop     []string `yaml:"cap_drop"`
			SecurityOpt []string `yaml:"security_opt"`
			Ports       []string `yaml:"ports"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	embeddings, capsa := doc.Services["embeddings"], doc.Services["capsa"]
	require.Contains(t, doc.Services, "embeddings")
	assert.Equal(t, []string{"local-embeddings"}, embeddings.Profiles, "under the profile alone")
	assert.Empty(t, doc.Services["helix"].Profiles)
	assert.Empty(t, capsa.Profiles)

	// What runs without a profile asks for nothing it did not ask for: the
	// image is not pulled, the model is not downloaded, no key is wanted.
	assert.Regexp(t, `^ghcr\.io/huggingface/text-embeddings-inference:cpu-[0-9]+\.[0-9]+\.[0-9]+$`,
		embeddings.Image, "pinned to a release, never a moving tag")
	assert.Contains(t, embeddings.CapDrop, "ALL")
	assert.Contains(t, embeddings.SecurityOpt, "no-new-privileges:true")
	for _, port := range embeddings.Ports {
		assert.True(t, strings.HasPrefix(port, "127.0.0.1:"), "published on loopback only: %s", port)
	}

	// capsa's entries: the operator's variable, then the profile's value,
	// then nothing.
	env := map[string]string{}
	for _, entry := range capsa.Environment {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	assert.Equal(t, "${CAPSA_EMBEDDINGS_BASE_URL:-${COMPOSE_PROFILES:+http://embeddings:8080/v1}}", env["CAPSA_EMBEDDINGS_BASE_URL"])
	assert.Equal(t, "${CAPSA_EMBEDDINGS_DIM:-${COMPOSE_PROFILES:+${CAPSA_LOCAL_EMBEDDINGS_DIM:-1024}}}", env["CAPSA_EMBEDDINGS_DIM"])
	assert.Equal(t, "${CAPSA_EMBEDDINGS_MODEL:-${COMPOSE_PROFILES:+${CAPSA_LOCAL_EMBEDDINGS_MODEL:-BAAI/bge-m3}}}", env["CAPSA_EMBEDDINGS_MODEL"])

	// One model for the server and for capsa — a name written twice must not
	// drift apart — and one width, the model's own.
	assert.Contains(t, embeddings.Command, "--model-id ${CAPSA_LOCAL_EMBEDDINGS_MODEL:-")
	served, okServed := profileDefault("CAPSA_LOCAL_EMBEDDINGS_MODEL", embeddings.Command)
	asked, okAsked := profileDefault("CAPSA_LOCAL_EMBEDDINGS_MODEL", env["CAPSA_EMBEDDINGS_MODEL"])
	require.True(t, okServed && okAsked)
	assert.Equal(t, served, asked, "the service serves the model capsa asks for")
	// Three flags the image's defaults need. The image listens on 80: the
	// server listens on the port that is published — a server listening
	// where nothing asks is up and never reached. capsa's client sends 64
	// texts in a request (internal/embed's default), and the server's warm-up
	// batch is bounded — at the image's default it was killed at a 4,000 MiB
	// limit.
	const published = "127.0.0.1:${CAPSA_EMBEDDINGS_PORT:-8081}:"
	require.Len(t, embeddings.Ports, 1)
	require.True(t, strings.HasPrefix(embeddings.Ports[0], published), "published on loopback: %s", embeddings.Ports[0])
	servedPort := strings.TrimPrefix(embeddings.Ports[0], published)
	assert.Contains(t, embeddings.Command, "--port "+servedPort, "the server listens where the port publishes it")
	assert.Contains(t, env["CAPSA_EMBEDDINGS_BASE_URL"], "http://embeddings:"+servedPort+"/v1", "and where capsa asks")
	assert.Contains(t, embeddings.Command, "--max-client-batch-size 64")
	assert.Regexp(t, `--max-batch-tokens [1-9][0-9]*\b`, embeddings.Command)
	width, okWidth := profileDefault("CAPSA_LOCAL_EMBEDDINGS_DIM", env["CAPSA_EMBEDDINGS_DIM"])
	require.True(t, okWidth)
	assert.Equal(t, "1024", width, "bge-m3's own width: a model without MRL is not cut")
	// The instruction is the one bare entry: unset, the server sends the named
	// model what it expects — and a model outside the Qwen family expects none.
	assert.Empty(t, queryInstructionOf(served), "the profile's model needs no query instruction of its own")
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
