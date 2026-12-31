package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
)

// getStand is a stored smoke bundle and the CLI's service over its database: the reads the command
// prints are set against the service's own.
func getStand(t *testing.T) (svc *service.Service, smoke string) {
	t.Helper()
	clearSettings(t)
	t.Setenv(envDatabaseURL, scratch(t))
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "")
	t.Setenv("ENV_FILE", filepath.Join(t.TempDir(), "none.env"))
	var err error
	smoke, err = filepath.Abs("../../testdata/smoke")
	require.NoError(t, err)
	code, out := runArgs(t, cmdImport, flagDir, smoke, flagSlug, slugSmoke)
	require.Equal(t, exitOK, code, out.stderr)
	c := &cli{}
	require.NoError(t, c.load())
	svc, err = c.service()
	require.NoError(t, err)
	t.Cleanup(c.close)
	return svc, smoke
}

// getMints makes a token through the command and sets it in the environment: what the command reads.
func getMints(t *testing.T, name, scopes string, bundles ...string) string {
	t.Helper()
	args := []string{cmdToken, cmdTokenCreate, flagName, name, "--scopes", scopes}
	if len(bundles) > 0 {
		args = append(args, "--bundles", strings.Join(bundles, ","))
	}
	code, out := runArgs(t, args...)
	require.Equal(t, exitOK, code, out.stderr)
	plain, _ := mustJSON(t, out)[cmdToken].(string)
	require.NotEmpty(t, plain)
	t.Setenv(tokenEnv, plain)
	return plain
}

// `capsa get` prints several files one after another, each under its line naming the path and the
// version; a path not found is exit 1 with the others printed and the path named on stderr; the
// text is the service's read; --json is the service's read as JSON, in the order asked.
func TestGetPrintsSeveralConcepts(t *testing.T) {
	svc, _ := getStand(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), getMints(t, "reader", "read"))
	require.NoError(t, err)

	paths := []string{"concepts/deploys.md", "concepts/telemetry-pipeline", "concepts/harbor-lighthouse.md"}
	file := make(map[string]string, len(paths))
	for _, p := range paths {
		v, err := svc.GetConcept(t.Context(), tok, slugSmoke, p)
		require.NoError(t, err)
		file[v.Path] = "# ---- " + v.Path + " (v" + itoa(v.Version) + ") ----\n" + v.Content
	}
	joined := func(names ...string) string {
		var s strings.Builder
		for _, n := range names {
			s.WriteString(file[n])
		}
		return s.String()
	}

	code, out := runArgs(t, "get", slugSmoke, paths[0], paths[1], paths[2])
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, joined("concepts/deploys", "concepts/telemetry-pipeline", "concepts/harbor-lighthouse"), out.stdout,
		"three files, each after its line, the path as stored")
	assert.Empty(t, out.stderr)

	// One wrong path among three: the two others are printed, the exit is 1, the path is named on stderr.
	code, out = runArgs(t, "get", slugSmoke, paths[0], "concepts/gone.md", paths[2])
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "concepts/gone.md: not found")
	assert.Equal(t, joined("concepts/deploys", "concepts/harbor-lighthouse"), out.stdout, "the others printed, in the order asked")

	// --json is the service's read, a path an element, in the order asked.
	code, out = runArgs(t, "get", "--json", slugSmoke, paths[1], paths[0])
	require.Equal(t, exitOK, code, out.stderr)
	elems := mustJSONArray(t, out)
	require.Len(t, elems, 2)
	for i, p := range []string{paths[1], paths[0]} {
		v, err := svc.GetConcept(t.Context(), tok, slugSmoke, p)
		require.NoError(t, err)
		assert.Equal(t, asAny(t, v), asAny(t, elems[i]), "the JSON form equals the service's read")
	}
	// A path not found keeps its place in the array.
	code, out = runArgs(t, "get", "--json", slugSmoke, "concepts/gone.md", paths[0])
	assert.Equal(t, exitFail, code)
	elems = mustJSONArray(t, out)
	require.Len(t, elems, 2)
	assert.Equal(t, "not found", elems[0]["error"])
	assert.Equal(t, "smoke", elems[0]["bundle"])
	assert.Equal(t, "concepts/gone", elems[0]["path"])
	assert.Contains(t, elems[1]["content"], "# Rollout convention")
}

// --section prints the text under the heading, as the service reads it; --frontmatter=false the body
// alone; --limit-bytes cuts each file on a character's end and says so on stderr.
func TestGetSectionFrontmatterAndLimit(t *testing.T) {
	svc, _ := getStand(t)
	tok, err := svc.Tokens().Authenticate(t.Context(), getMints(t, "reader", "read"))
	require.NoError(t, err)

	_, sec, err := svc.ConceptSection(t.Context(), tok, slugSmoke, "concepts/deploys", "Rollback", 0)
	require.NoError(t, err)
	code, out := runArgs(t, "get", "--section", "Rollback", slugSmoke, "concepts/deploys.md")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "# ---- concepts/deploys (v1) ----\n"+strings.TrimSuffix(sec.Content, "\n")+"\n", out.stdout)
	assert.Contains(t, out.stdout, "A rollback is a deploy of the previous build")
	assert.NotContains(t, out.stdout, "type: Convention", "the section is the body's text")
	assert.NotContains(t, out.stdout, "Every Harbor component ships as a canary", "the text before the heading is not printed")

	// A heading the file has not: exit 1, named on stderr, nothing on stdout.
	code, out = runArgs(t, "get", "--section", "Nowhere", slugSmoke, "concepts/deploys.md")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "no such section")
	assert.Empty(t, out.stdout)

	// --json carries the section read beside the concept.
	code, out = runArgs(t, "get", "--json", "--section", "Rollback", slugSmoke, "concepts/deploys.md")
	require.Equal(t, exitOK, code, out.stderr)
	elems := mustJSONArray(t, out)
	require.Len(t, elems, 1)
	assert.Equal(t, "Rollback", elems[0]["section"])
	assert.Equal(t, "concepts/deploys", elems[0]["path"])
	assert.Equal(t, sec.Content, elems[0]["content"])

	v, err := svc.GetConcept(t.Context(), tok, slugSmoke, "concepts/deploys")
	require.NoError(t, err)
	code, out = runArgs(t, "get", "--frontmatter=false", slugSmoke, "concepts/deploys.md")
	require.Equal(t, exitOK, code, out.stderr)
	assert.True(t, strings.HasPrefix(out.stdout, "# ---- concepts/deploys (v1) ----\n# Rollout convention\n"), "the body alone: %q", out.stdout)
	assert.NotContains(t, out.stdout, "type: Convention")
	assert.Less(t, len(out.stdout), len(v.Content), "the frontmatter block is away")

	code, out = runArgs(t, "get", "--limit-bytes", "20", slugSmoke, "concepts/deploys.md")
	require.Equal(t, exitOK, code, out.stderr, "a cut file is printed whole of what was asked")
	assert.Equal(t, "# ---- concepts/deploys (v1) ----\n"+v.Content[:20]+"\n", out.stdout)
	assert.Contains(t, out.stderr, "cut at 20 bytes")
}

// The read is the token's: none in the environment is a usage error, a token that is not active or
// has no read scope is refused before anything is printed, and a bundle outside the token's
// restriction answers as an unknown one.
func TestGetReadsAsTheToken(t *testing.T) {
	_, smoke := getStand(t)
	code, out := runArgs(t, "get", slugSmoke, "concepts/deploys.md")
	assert.Equal(t, exitUsage, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, tokenEnv+" is not set")

	// A wrong invocation: the bundle alone, and a negative limit.
	t.Setenv(tokenEnv, "mem_not_a_token")
	code, _ = runArgs(t, "get", slugSmoke)
	assert.Equal(t, exitUsage, code)
	code, _ = runArgs(t, "get", "--limit-bytes", "-1", slugSmoke, "concepts/deploys.md")
	assert.Equal(t, exitUsage, code)

	code, out = runArgs(t, "get", slugSmoke, "concepts/deploys.md")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "is not an active token")

	getMints(t, "writer", "write")
	code, out = runArgs(t, "get", slugSmoke, "concepts/deploys.md")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "has no read scope")

	// A token restricted to another bundle: the bundle asked answers as an unknown one.
	code, out = runArgs(t, cmdImport, flagDir, smoke, flagSlug, "other")
	require.Equal(t, exitOK, code, out.stderr)
	getMints(t, "elsewhere", "read", "other")
	code, out = runArgs(t, "get", slugSmoke, "concepts/deploys.md")
	assert.Equal(t, exitFail, code, out.stderr)
	assert.Empty(t, out.stdout)
	assert.Contains(t, out.stderr, "not found")
	code, out = runArgs(t, "get", "other", "concepts/deploys.md")
	assert.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "# ---- concepts/deploys (v1) ----")
}

// asAny is a value through JSON, so a struct and a map of the same document compare equal.
func asAny(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var out any
	require.NoError(t, json.Unmarshal(b, &out))
	return out
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
