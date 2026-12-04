package capsa

import (
	"os"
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
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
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
	// and the embeddings, and for the settings a compose run had no way to
	// reach before 0.2.0: the tool groups, the fallback endpoint, the
	// data-collection request and the index's width.
	for _, k := range []string{"CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_RERANK_BASE_URL", "CAPSA_TOOLS",
		"CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "CAPSA_EMBEDDINGS_DATA_COLLECTION", "CAPSA_VECTOR_EF_SEARCH",
		"CAPSA_EMBEDDINGS_TIMEOUT_SECONDS"} {
		assert.Equal(t, "${"+k+":-}", env[k], "%s passes through, and an unset value is off, not a default written here", k)
	}
	// The content key is no setting: `capsa decrypt` reads it alone, and
	// every other command refuses while it is set.
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY")
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY_FILE")
	// The instruction is the one setting an empty value does not mean the
	// default for: unset, the server sends the named model its own; empty,
	// it sends none. So it is the one bare entry.
	var bareNames []string
	for k, isBare := range bare {
		if isBare {
			bareNames = append(bareNames, k)
		}
	}
	assert.Equal(t, []string{"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION"}, bareNames, "no default here, not even an empty one")
}

// One ParadeDB image everywhere: the compose file's database, the two
// services of the CI workflow and the container the smoke test starts all
// name the same pinned tag, so a run on one machine is a run on another.
// The requirement the binary checks is a version (pg_search 0.27+); the tag
// is what capsa itself is tested on.
func TestOneParadeDBImageEverywhere(t *testing.T) {
	const tag = "paradedb/paradedb:0.27.1-pg17"
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &compose))
	assert.Equal(t, tag, compose.Services["postgres"].Image, "docker-compose.yml")

	workflow, err := os.ReadFile(".github/workflows/ci.yml")
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(string(workflow), "image: "+tag), "the test and smoke services of ci.yml")
	assert.NotContains(t, string(workflow), "pgvector/pgvector", "no second database image in CI")

	smoke, err := os.ReadFile("scripts/smoke.sh")
	require.NoError(t, err)
	assert.Contains(t, string(smoke), `PG_IMAGE="${SMOKE_PG_IMAGE:-`+tag+`}"`, "scripts/smoke.sh's throwaway container")
}
