package capsa

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// The compose file is the first run most people make: it passes the server
// only what the server reads, and its default for the embeddings model is
// the binary's own — a name written twice must not drift apart.
func TestComposePassesWhatTheServerReads(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	env := doc.Services["capsa"].Environment
	require.NotEmpty(t, env)

	for k := range env {
		assert.Contains(t, settings, k, "docker-compose.yml passes %s, which the server does not read", k)
	}
	assert.Equal(t, "${CAPSA_EMBEDDINGS_MODEL:-"+defaultEmbeddingsModel+"}", env["CAPSA_EMBEDDINGS_MODEL"],
		"the compose default of the embeddings model is the binary's")
	for _, k := range []string{"CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_RERANK_BASE_URL", "CAPSA_CONTENT_KEY_FILE"} {
		assert.Equal(t, "${"+k+":-}", env[k], "%s passes through, and an unset value is off, not a default written here", k)
	}
}
