package capsa

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// The digest of the database's image is one in every file that names it. The
// value is the registry's — the digest of the index of
// ghcr.io/svetlovtech/capsa-pg (PostgreSQL 17 with pgvector and
// pg_textsearch, linux/amd64 and linux/arm64) as the registry answered the
// day a line was pinned — and no test says what it is: this one holds six
// lines together, and the two shapes of TestComposeDatabaseImagePinnedByDigest
// stand beside it. The lines are the compose file's `capsa-db` service, the
// smoke script's and the load script's defaults, the eval workflow's
// EVAL_PG_IMAGE, and the all-in-one's Dockerfile — its FROM and the label
// that names its base. A digest moves in one commit: a commit that
// moves one of the lines alone is red here, and every file is named.
func TestDatabaseDigestIsOneInEveryFile(t *testing.T) {
	const hex = `[0-9a-f]{64}`
	const image = `ghcr\.io/svetlovtech/capsa-pg@sha256:(` + hex + `)`

	const dockerfile = "docker/standalone/Dockerfile"
	const from = `(?m)^FROM ` + image + `$`
	const label = `(?m)^ARG CAPSA_PG_DIGEST=sha256:(` + hex + `)$`

	read := func(path string) string {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(raw)
	}
	digestIn := func(path, pattern, line string) string {
		found := regexp.MustCompile(pattern).FindStringSubmatch(read(path))
		require.NotNil(t, fmt.Sprintf("%s no longer pins ghcr.io/svetlovtech/capsa-pg by its digest where this test reads it (%s); the test reads the tree's own files, and moves with them", path, line),
			path, pattern)
		return found[1]
	}

	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &compose))
	service := regexp.MustCompile(`^` + image + `$`).FindStringSubmatch(compose.Services["capsa-db"].Image)
	require.NotNil(t, "docker-compose.yml no longer pins ghcr.io/svetlovtech/capsa-pg by its digest where this test reads it (the capsa-db service's image)")

	// The Dockerfile names the digest of its base twice — FROM and the label
	// — and no more: a third line would stand outside this test.
	require.Len(t, regexp.MustCompile(`sha256:`+hex).FindAllString(read(dockerfile), -1), 2,
		"%s names the digest of its base in its FROM and in ARG CAPSA_PG_DIGEST alone", dockerfile)

	places := []struct{ where, digest string }{
		{"docker-compose.yml, the capsa-db service's image", service[1]},
		{"scripts/smoke.sh, SMOKE_DATABASE_IMAGE's default", digestIn("scripts/smoke.sh", `SMOKE_DATABASE_IMAGE:-`+image, "DB_IMAGE")},
		{"scripts/load.sh, LOAD_DATABASE_IMAGE's default", digestIn("scripts/load.sh", `LOAD_DATABASE_IMAGE:-`+image, "DB_IMAGE")},
		{".github/workflows/eval.yml, EVAL_PG_IMAGE", digestIn(".github/workflows/eval.yml", `EVAL_PG_IMAGE: `+image, "EVAL_PG_IMAGE")},
		{dockerfile + ", FROM", digestIn(dockerfile, from, "FROM")},
		{dockerfile + ", ARG CAPSA_PG_DIGEST (the label's value)", digestIn(dockerfile, label, "ARG CAPSA_PG_DIGEST")},
	}

	var lines strings.Builder
	for _, place := range places {
		fmt.Fprintf(&lines, "\n  %s: sha256:%s", place.where, place.digest)
	}
	for _, place := range places[1:] {
		require.Equal(t, places[0].digest, place.digest,
			"the digest of ghcr.io/svetlovtech/capsa-pg is not one in every file that names it — the lines move in one commit:%s", lines.String())
	}
}
