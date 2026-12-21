package capsa

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

// The compose file passes the server only what the server reads; without the
// `local-embeddings` profile the embeddings model is the binary's own default.
func TestComposePassesWhatTheServerReads(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			// A list, not a map: an entry with no `=` is unset in the container unless the
			// host sets it (docker compose v2.40.3, 2026-12-03), as the query instruction needs.
			Environment []string `yaml:"environment"`
			CapDrop     []string `yaml:"cap_drop"`
			SecurityOpt []string `yaml:"security_opt"`
			ReadOnly    bool     `yaml:"read_only"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	for _, name := range []string{"capsa-db", "capsa"} {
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
	// The model is not named here: empty is the binary's default, the operator's variable first, the profile's second.
	assert.True(t, strings.HasPrefix(env["CAPSA_EMBEDDINGS_MODEL"], "${CAPSA_EMBEDDINGS_MODEL:-${COMPOSE_PROFILES:+"),
		"the operator's model first, the profile's second, nothing without the profile: %s", env["CAPSA_EMBEDDINGS_MODEL"])
	assert.NotContains(t, "${"+defaultEmbeddingsModel, env["CAPSA_EMBEDDINGS_MODEL"],
		"a name written twice drifts apart: the compose default is the binary's own")
	// An unset value is off, not a default written there: for the reranker, the
	// embeddings, and the settings that only pass through. The base URL has the profile's value as its second default.
	for _, k := range []string{envRerankBaseURL, envTools,
		envEmbeddingsFallbackURL, envEmbeddingsFallbackAPIKey, envEmbeddingsDataCollection,
		envEmbeddingsTimeoutSeconds} {
		assert.Equal(t, "${"+k+":-}", env[k], "%s passes through, and an unset value is off, not a default written here", k)
	}
	// No setting takes a key.
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY")
	assert.NotContains(t, env, "CAPSA_CONTENT_KEY_FILE")
	// The instruction is the one setting an empty value does not mean the default
	// for (unset, the server sends the named model its own; empty, none), and the
	// recipe and the width are bare so that no default is written here twice.
	var bareNames []string
	for k, isBare := range bare {
		if isBare {
			bareNames = append(bareNames, k)
		}
	}
	slices.Sort(bareNames)
	assert.Equal(t, []string{
		envEmbeddingsDim, "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", envEmbeddingsRecipe,
	}, bareNames, "no default here, not even an empty one")
}

// profileDefault cuts the default out of `${NAME:-<default>}`; found is false when the entry does not carry the variable.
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

// The engine has no authentication of its own, so its network holds capsa
// alone: the embeddings service shares `tools` with capsa and reaches the
// engine through nothing but it.
func TestComposeNetworks(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Networks []string `yaml:"networks"`
		} `yaml:"services"`
		Networks map[string]struct{} `yaml:"networks"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	assert.Len(t, doc.Networks, 2)
	assert.Equal(t, []string{"db"}, doc.Services["capsa-db"].Networks, "the database's network holds capsa alone")
	assert.Equal(t, []string{"db", "tools"}, doc.Services["capsa"].Networks, "capsa alone is on both")
	assert.Equal(t, []string{"tools"}, doc.Services["embeddings"].Networks, "never on the database's network")

	// Every service of the file, not three: one added and given `db` fails here.
	var onDB []string
	for name, svc := range doc.Services {
		if slices.Contains(svc.Networks, "db") {
			onDB = append(onDB, name)
		}
	}
	slices.Sort(onDB)
	assert.Equal(t, []string{"capsa", "capsa-db"}, onDB, "the database and capsa alone name the database's network")
}

// The `local-embeddings` profile is opt-in: one service more, and capsa pointed
// at it by the interpolation, which sees COMPOSE_PROFILES and not `--profile`.
// The profile's model is written once for both services.
func TestComposeLocalEmbeddingsProfile(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Image       string    `yaml:"image"`
			Profiles    []string  `yaml:"profiles"`
			Command     yaml.Node `yaml:"command"`
			Environment []string  `yaml:"environment"`
			CapDrop     []string  `yaml:"cap_drop"`
			SecurityOpt []string  `yaml:"security_opt"`
			Ports       []string  `yaml:"ports"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	embeddings, capsa := doc.Services["embeddings"], doc.Services["capsa"]
	require.Contains(t, doc.Services, "embeddings")
	assert.Equal(t, []string{"local-embeddings"}, embeddings.Profiles, "under the profile alone")
	assert.Empty(t, doc.Services["capsa-db"].Profiles)
	assert.Empty(t, capsa.Profiles)

	// What runs without a profile asks for nothing it did not ask for.
	assert.Regexp(t, `^ghcr\.io/huggingface/text-embeddings-inference:cpu-[0-9]+\.[0-9]+\.[0-9]+$`,
		embeddings.Image, "pinned to a release, never a moving tag")
	assert.Contains(t, embeddings.CapDrop, "ALL")
	assert.Contains(t, embeddings.SecurityOpt, "no-new-privileges:true")
	for _, port := range embeddings.Ports {
		assert.True(t, strings.HasPrefix(port, "127.0.0.1:"), "published on loopback only: %s", port)
	}

	// capsa's entries: the operator's variable, then the profile's value, then nothing.
	env := map[string]string{}
	for _, entry := range capsa.Environment {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	assert.Equal(t, "${CAPSA_EMBEDDINGS_BASE_URL:-${COMPOSE_PROFILES:+http://embeddings:8080/v1}}", env[envEmbeddingsBaseURL])
	assert.Contains(t, capsa.Environment, envEmbeddingsDim,
		"the width is a bare entry: no default written here, capsa's own (1024) is the model's")
	assert.Equal(t, "${CAPSA_EMBEDDINGS_MODEL:-${COMPOSE_PROFILES:+${CAPSA_LOCAL_EMBEDDINGS_MODEL:-BAAI/bge-m3}}}", env["CAPSA_EMBEDDINGS_MODEL"])

	// One model for the server and for capsa: a name written twice must not drift apart.
	var servedCommand string
	require.NoError(t, embeddings.Command.Decode(&servedCommand), "the profile's command is one string")
	assert.Contains(t, servedCommand, "--model-id ${CAPSA_LOCAL_EMBEDDINGS_MODEL:-")
	served, okServed := profileDefault("CAPSA_LOCAL_EMBEDDINGS_MODEL", servedCommand)
	asked, okAsked := profileDefault("CAPSA_LOCAL_EMBEDDINGS_MODEL", env["CAPSA_EMBEDDINGS_MODEL"])
	require.True(t, okServed && okAsked)
	assert.Equal(t, served, asked, "the service serves the model capsa asks for")
	// Three flags the image's defaults need: the server listens on the published
	// port, and its warm-up batch is bounded to the client's 64 texts, since at the
	// image's default it was killed at a 4,000 MiB limit.
	const published = "127.0.0.1:${CAPSA_EMBEDDINGS_PORT:-8081}:"
	require.Len(t, embeddings.Ports, 1)
	require.True(t, strings.HasPrefix(embeddings.Ports[0], published), "published on loopback: %s", embeddings.Ports[0])
	servedPort := strings.TrimPrefix(embeddings.Ports[0], published)
	assert.Contains(t, servedCommand, "--port "+servedPort, "the server listens where the port publishes it")
	assert.Contains(t, env[envEmbeddingsBaseURL], "http://embeddings:"+servedPort+"/v1", "and where capsa asks")
	assert.Contains(t, servedCommand, "--max-client-batch-size 64")
	assert.Regexp(t, `--max-batch-tokens [1-9][0-9]*\b`, servedCommand)
	// The profile's model needs no query instruction of its own: a model outside the Qwen family expects none.
	assert.Empty(t, queryInstructionOf(served), "the profile's model needs no query instruction of its own")
}

// composeTestEnv is the least a command of a test runs with: no variable of
// the host's reaches Compose's interpolation.
func composeTestEnv() []string {
	return []string{"PATH=" + os.Getenv("PATH")}
}

// composePlugin probes for the compose plugin once; the rendering below needs it and not the daemon.
var composePlugin = sync.OnceValue(func() error {
	return exec.Command("docker", "compose", "version").Run()
})

// composeConfig runs `docker compose config` with the given variables and nothing
// else in the environment, and answers the capsa service's resolved environment:
// nil for a bare name whose variable is unset. It skips where the plugin is not installed.
func composeConfig(t *testing.T, vars ...string) map[string]*string {
	t.Helper()
	return composeResolved(t, []string{"docker-compose.yml"}, vars...).Environment
}

// resolvedService is the capsa service as `docker compose config` writes it: every variable resolved.
type resolvedService struct {
	NetworkMode string `yaml:"network_mode"`
	// The long syntax, once resolved: the port on the host (`published`) and the
	// container's (`target`). Empty where nothing is published.
	Ports []struct {
		HostIP    string `yaml:"host_ip"`
		Target    int    `yaml:"target"`
		Published string `yaml:"published"`
	} `yaml:"ports"`
	ReadOnly    bool       `yaml:"read_only"`
	CapDrop     []string   `yaml:"cap_drop"`
	SecurityOpt []string   `yaml:"security_opt"`
	User        string     `yaml:"user"`
	Volumes     []struct { // the long syntax, once resolved
		Type   string `yaml:"type"`
		Source string `yaml:"source"`
		Target string `yaml:"target"`
	} `yaml:"volumes"`
	// The resolved file carries the environment as a map; a bare name whose variable is unset resolves to null.
	Environment map[string]*string `yaml:"environment"`
}

// composeResolved is composeConfig over the given files, in order, and answers the whole service.
func composeResolved(t *testing.T, files []string, vars ...string) resolvedService {
	t.Helper()
	return composeResolvedService(t, "capsa", files, vars...)
}

// composeResolvedService is composeResolved for the service that is named.
func composeResolvedService(t *testing.T, service string, files []string, vars ...string) resolvedService {
	t.Helper()
	if err := composePlugin(); err != nil {
		t.Skipf("docker compose is not available: %v", err)
	}
	args := make([]string, 0, 2*len(files)+5)
	for _, file := range files {
		abs, err := filepath.Abs(file)
		require.NoError(t, err)
		args = append(args, "-f", abs)
	}
	args = append([]string{"compose", "--project-directory", t.TempDir()}, args...)
	cmd := exec.Command("docker", append(args, "config")...)
	// The database's service refuses to start, and a file that names it refuses
	// to render, without a password: every resolved render carries one, and a
	// test that names its own passes it in vars.
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "CAPSA_DATABASE_PASSWORD=compose-test-password"}, vars...)
	out, err := cmd.Output()
	require.NoError(t, err)
	var doc struct {
		Services map[string]resolvedService `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(out, &doc))
	svc, ok := doc.Services[service]
	require.True(t, ok, "the %s service is in the resolved file", service)
	return svc
}

// The resolved file is what the container gets: the profile's server and its
// model when COMPOSE_PROFILES names the profile, the operator's variables over
// them, and a width of the operator's reaching the container with the profile on and off.
func TestComposeConfigResolvesTheEntries(t *testing.T) {
	const url = "CAPSA_EMBEDDINGS_BASE_URL=https://example.test/v1"

	// The profile on, nothing else set: the local server, its model, and no width with a value.
	env := composeConfig(t, "COMPOSE_PROFILES=local-embeddings")
	require.NotNil(t, env[envEmbeddingsBaseURL])
	assert.Equal(t, "http://embeddings:8080/v1", *env[envEmbeddingsBaseURL])
	require.NotNil(t, env["CAPSA_EMBEDDINGS_MODEL"])
	assert.Equal(t, "BAAI/bge-m3", *env["CAPSA_EMBEDDINGS_MODEL"])
	assert.Nil(t, env[envEmbeddingsDim], "no default written in the compose file")

	// The profile off, the operator's URL alone: the endpoint passes, no model and no width with it.
	env = composeConfig(t, url)
	require.NotNil(t, env[envEmbeddingsBaseURL])
	assert.Equal(t, "https://example.test/v1", *env[envEmbeddingsBaseURL])
	require.NotNil(t, env["CAPSA_EMBEDDINGS_MODEL"])
	assert.Empty(t, *env["CAPSA_EMBEDDINGS_MODEL"])
	assert.Nil(t, env[envEmbeddingsDim])

	// A width of the operator's reaches the container, the profile off and on.
	env = composeConfig(t, url, "CAPSA_EMBEDDINGS_DIM=768")
	require.NotNil(t, env[envEmbeddingsDim])
	assert.Equal(t, "768", *env[envEmbeddingsDim])
	env = composeConfig(t, "COMPOSE_PROFILES=local-embeddings", url, "CAPSA_EMBEDDINGS_DIM=512")
	require.NotNil(t, env[envEmbeddingsDim])
	assert.Equal(t, "512", *env[envEmbeddingsDim])
}

// The database's image is capsa-pg, pinned by its digest — never a moving tag.
func TestComposeDatabaseImagePinnedByDigest(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &compose))
	assert.Regexp(t, `^ghcr\.io/svetlovtech/capsa-pg@sha256:[0-9a-f]{64}$`, compose.Services["capsa-db"].Image,
		"docker-compose.yml runs the repository's database image, pinned by its digest")

	smoke, err := os.ReadFile("scripts/smoke.sh")
	require.NoError(t, err)
	assert.Regexp(t, `SMOKE_DATABASE_IMAGE:-ghcr\.io/svetlovtech/capsa-pg@sha256:[0-9a-f]{64}`, string(smoke),
		"the smoke script's default database is the repository's image, pinned by its digest")
}

// The database's service: the preload line on the server's command — the
// three libraries, and the guard beside them — the extensions made by the
// init script of the first start, a password with no default, and capsa
// pointed at it. pg_textsearch cannot be created before the server preloads
// it, and CREATE EXTENSION is a superuser's — the container does both, so a
// hand is wanted for nothing on this way. auto_explain's default writes every
// parameter of a slow statement into the server's log, and a parameter of
// capsa's is content: the library is never preloaded without its guard, and
// it is loaded and off (log_min_duration = -1): a plan it logs carries the
// values of a custom plan.
func TestComposeDatabaseService(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Image       string    `yaml:"image"`
			Command     yaml.Node `yaml:"command"`
			Environment []string  `yaml:"environment"`
			Volumes     []string  `yaml:"volumes"`
			Ports       []string  `yaml:"ports"`
			Networks    []string  `yaml:"networks"`
			SecurityOpt []string  `yaml:"security_opt"`
			CapDrop     []string  `yaml:"cap_drop"`
			CapAdd      []string  `yaml:"cap_add"`
			Restart     string    `yaml:"restart"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	db, capsa := doc.Services["capsa-db"], doc.Services["capsa"]
	require.Contains(t, doc.Services, "capsa-db")
	assert.Equal(t, []string{"dbdata:/var/lib/postgresql/data"}, db.Volumes,
		"the named volume, where the image has its own directory")
	assert.Equal(t, []string{"127.0.0.1:${CAPSA_DATABASE_PORT:-5432}:5432"}, db.Ports,
		"published on loopback only, on the operator's port")
	assert.Equal(t, []string{"db"}, db.Networks)
	assert.Contains(t, db.SecurityOpt, "no-new-privileges:true")
	assert.Contains(t, db.CapDrop, "ALL")
	assert.Equal(t, "unless-stopped", db.Restart)

	var commandLines []string
	require.NoError(t, db.Command.Decode(&commandLines), "the database's command is a list of lines")
	command := strings.Join(commandLines, " ")
	assert.Contains(t, command, "docker-entrypoint.sh postgres", "the preload goes on the server's command")
	assert.Contains(t, command, "-c shared_preload_libraries=pg_textsearch,pg_stat_statements,auto_explain",
		"the three libraries are preloaded, by this one name")
	assert.Contains(t, command, "-c pg_stat_statements.track_utility=off",
		"a utility statement's text is kept as it was written, and capsa init names a role's password in one")
	assert.Contains(t, command, "-c auto_explain.log_parameter_max_length=0",
		"the guard, for the day an administrator turns the module on")
	assert.Contains(t, command, "-c auto_explain.log_min_duration=-1",
		"auto_explain is loaded and off: PostgreSQL's own default, written out")
	assert.Contains(t, command, "docker-entrypoint-initdb.d", "the init script goes where the first start runs it")
	assert.Contains(t, command, "CREATE EXTENSION IF NOT EXISTS vector;")
	assert.Contains(t, command, "CREATE EXTENSION IF NOT EXISTS pg_textsearch;")
	assert.Contains(t, command, "CREATE EXTENSION IF NOT EXISTS pg_stat_statements;")

	// The password has no default here: `${VAR:?}` makes the service refuse to
	// start until the operator names one, so an empty password can never stand.
	assert.Contains(t, db.Environment,
		"POSTGRES_PASSWORD=${CAPSA_DATABASE_PASSWORD:?set CAPSA_DATABASE_PASSWORD to the database's password}")
	assert.Contains(t, db.Environment, "POSTGRES_USER=${CAPSA_DATABASE_USER:-capsa}")
	assert.Contains(t, db.Environment, "POSTGRES_DB=${CAPSA_DATABASE_DB:-capsa}")

	// capsa points at the service by its name on the compose network, and the
	// operator's own CAPSA_DATABASE_URL (an existing instance) wins over it.
	env := map[string]string{}
	for _, entry := range capsa.Environment {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	assert.Equal(t,
		"${CAPSA_DATABASE_URL:-postgres://${CAPSA_DATABASE_USER:-capsa}:${CAPSA_DATABASE_PASSWORD:?set CAPSA_DATABASE_PASSWORD to the database's password}@capsa-db:5432/${CAPSA_DATABASE_DB:-capsa}?sslmode=disable}",
		env[envDatabaseURL])
	assert.NotContains(t, env, "CAPSA_HE"+"LIX_URL")
}

// The capsa service runs the image the release publishes, never a build. The
// default tag is read from server.json: a bump of the one without the other fails here.
func TestComposeRunsThePublishedImage(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Image string    `yaml:"image"`
			Build yaml.Node `yaml:"build"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	for name, svc := range doc.Services {
		assert.Zero(t, svc.Build, "%s carries no build: the file runs alone, from an empty directory", name)
	}
	release, err := os.ReadFile("server.json")
	require.NoError(t, err)
	var published struct {
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(release, &published))
	require.NotEmpty(t, published.Version)
	assert.Equal(t, "ghcr.io/svetlovtech/capsa-server:${CAPSA_IMAGE_TAG:-"+published.Version+"}", doc.Services["capsa"].Image,
		"the published image, and the release this tree is as the tag's default")
}

// The port capsa is published on is the operator's, CAPSA_HTTP_PORT: a host whose
// 8116 is taken runs the same file. The container's own listener does not move with it.
// This reads the entries as written; the resolution is TestComposePublishedPortResolved.
func TestComposePublishedPort(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]struct {
			Ports       []string `yaml:"ports"`
			Environment []string `yaml:"environment"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	capsa := doc.Services["capsa"]
	assert.Equal(t, []string{"127.0.0.1:${CAPSA_HTTP_PORT:-8116}:8116"}, capsa.Ports,
		"published on loopback, on the operator's port, to the container's 8116")
	assert.Contains(t, capsa.Environment, "CAPSA_HTTP_ADDR=:8116",
		"the container's own listener does not move with the host's port")
}

// The same through `docker compose config`: with the variable the host's port alone moves.
func TestComposePublishedPortResolved(t *testing.T) {
	files := []string{"docker-compose.yml"}
	one := func(vars ...string) resolvedService {
		t.Helper()
		svc := composeResolved(t, files, vars...)
		require.Len(t, svc.Ports, 1, "one port is published for capsa")
		assert.Equal(t, "127.0.0.1", svc.Ports[0].HostIP, "published on loopback only")
		assert.Equal(t, 8116, svc.Ports[0].Target, "the container's port is the image's")
		require.NotNil(t, svc.Environment["CAPSA_HTTP_ADDR"])
		assert.Equal(t, ":8116", *svc.Environment["CAPSA_HTTP_ADDR"])
		return svc
	}
	assert.Equal(t, "8116", one().Ports[0].Published, "the default port on the host")
	assert.Equal(t, "18116", one("CAPSA_HTTP_PORT=18116").Ports[0].Published, "the operator's port on the host")
}

// Behind the port the first file publishes, the browser's request arrives from
// the Docker bridge's gateway and the console answers 404: docker-compose.host.yml
// puts capsa on the host's network. This reads the file as written; the merge is TestComposeHostFileResolved.
func TestComposeHostFile(t *testing.T) {
	raw, err := os.ReadFile("docker-compose.host.yml")
	require.NoError(t, err)
	var doc struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	require.Len(t, doc.Services, 1, "the file writes the capsa service alone")
	capsa, ok := doc.Services["capsa"]
	require.True(t, ok)
	var keys []string
	for i := 0; i+1 < len(capsa.Content); i += 2 {
		keys = append(keys, capsa.Content[i].Value)
	}
	slices.Sort(keys)
	assert.Equal(t, []string{"environment", "network_mode", "networks", "ports"}, keys,
		"only what host networking changes is written here")
	var svc struct {
		NetworkMode string    `yaml:"network_mode"`
		Ports       yaml.Node `yaml:"ports"`
		Networks    yaml.Node `yaml:"networks"`
		Environment []string  `yaml:"environment"`
	}
	require.NoError(t, capsa.Decode(&svc))
	assert.Equal(t, "host", svc.NetworkMode)
	assert.Equal(t, "!reset", svc.Ports.Tag, "the first file's 8116 is taken back: a service on the host's network publishes nothing")
	// A service on the host's network is on none of the first file's: Compose refuses the two together.
	assert.Equal(t, "!reset", svc.Networks.Tag, "the first file's networks are taken back: a service on the host's network stands on no other")
	assert.Equal(t, []string{
		"CAPSA_DATABASE_URL=${CAPSA_DATABASE_URL:-postgres://${CAPSA_DATABASE_USER:-capsa}:${CAPSA_DATABASE_PASSWORD:?set CAPSA_DATABASE_PASSWORD to the database's password}@127.0.0.1:${CAPSA_DATABASE_PORT:-5432}/${CAPSA_DATABASE_DB:-capsa}?sslmode=disable}",
		// Bound to loopback on the host, on the port the first file publishes.
		"CAPSA_HTTP_ADDR=127.0.0.1:${CAPSA_HTTP_PORT:-8116}",
		// The profile's entry as the first file writes its own: the operator's variable first, the profile's when COMPOSE_PROFILES names one.
		"CAPSA_EMBEDDINGS_BASE_URL=${CAPSA_EMBEDDINGS_BASE_URL:-${COMPOSE_PROFILES:+http://127.0.0.1:${CAPSA_EMBEDDINGS_PORT:-8081}/v1}}",
	}, svc.Environment)
	for _, entry := range svc.Environment {
		name, _, _ := strings.Cut(entry, "=")
		assert.Contains(t, settings, name, "docker-compose.host.yml passes %s, which the server does not read", name)
	}
}

// The merged service as the two files write it: on the host's network, no port,
// bound to loopback, and what the first file gives the service: the read-only
// root, the capabilities dropped, the staging volume, and every entry of its environment list.
func TestComposeHostFileResolved(t *testing.T) {
	// The first file and the host file beside it.
	files := []string{"docker-compose.yml", "docker-compose.host.yml"}
	const operatorURL = "CAPSA_EMBEDDINGS_BASE_URL=https://example.test/v1"
	svc := composeResolved(t, files, "COMPOSE_PROFILES=local-embeddings")
	assert.Equal(t, "host", svc.NetworkMode)
	assert.Empty(t, svc.Ports, "nothing is published")
	assert.True(t, svc.ReadOnly)
	assert.Contains(t, svc.CapDrop, "ALL")
	assert.Contains(t, svc.SecurityOpt, "no-new-privileges:true")
	require.Len(t, svc.Volumes, 1)
	assert.Equal(t, "/tmp", svc.Volumes[0].Target, "the staging volume")
	// Under the profile: the profile's server where the first file publishes it, and its model.
	env := svc.Environment
	require.NotNil(t, env[envDatabaseURL])
	assert.Equal(t, "postgres://capsa:compose-test-password@127.0.0.1:5432/capsa?sslmode=disable",
		*env[envDatabaseURL], "the database container where the first file publishes it")
	require.NotNil(t, env["CAPSA_HTTP_ADDR"])
	assert.Equal(t, "127.0.0.1:8116", *env["CAPSA_HTTP_ADDR"], "bound to loopback on the host")
	require.NotNil(t, env[envEmbeddingsBaseURL])
	assert.Equal(t, "http://127.0.0.1:8081/v1", *env[envEmbeddingsBaseURL])
	require.NotNil(t, env["CAPSA_EMBEDDINGS_MODEL"])
	assert.Equal(t, "BAAI/bge-m3", *env["CAPSA_EMBEDDINGS_MODEL"])
	// Every entry of the first file's list is still there.
	raw, err := os.ReadFile("docker-compose.yml")
	require.NoError(t, err)
	var first struct {
		Services map[string]struct {
			Environment []string `yaml:"environment"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &first))
	for _, entry := range first.Services["capsa"].Environment {
		name, _, _ := strings.Cut(entry, "=")
		assert.Contains(t, env, name, "%s of the first file is kept", name)
	}
	assert.Len(t, env, len(first.Services["capsa"].Environment), "no entry twice and none added")

	// The ports are the operator's, and nothing is published for capsa either way.
	svc = composeResolved(t, files,
		"COMPOSE_PROFILES=local-embeddings", "CAPSA_DATABASE_PORT=7969", "CAPSA_EMBEDDINGS_PORT=9081", "CAPSA_HTTP_PORT=18116")
	assert.Empty(t, svc.Ports, "nothing is published, on the operator's port either")
	env = svc.Environment
	require.NotNil(t, env[envDatabaseURL])
	assert.Equal(t, "postgres://capsa:compose-test-password@127.0.0.1:7969/capsa?sslmode=disable", *env[envDatabaseURL])
	require.NotNil(t, env[envEmbeddingsBaseURL])
	assert.Equal(t, "http://127.0.0.1:9081/v1", *env[envEmbeddingsBaseURL])
	require.NotNil(t, env["CAPSA_HTTP_ADDR"])
	assert.Equal(t, "127.0.0.1:18116", *env["CAPSA_HTTP_ADDR"], "bound to loopback on the host, on the operator's port")
	// Without the profile the endpoint is off, as in the first file.
	env = composeResolved(t, files).Environment
	require.NotNil(t, env[envEmbeddingsBaseURL])
	assert.Empty(t, *env[envEmbeddingsBaseURL])
	// Under the profile the operator's endpoint wins.
	env = composeResolved(t, files, "COMPOSE_PROFILES=local-embeddings", operatorURL).Environment
	require.NotNil(t, env[envEmbeddingsBaseURL])
	assert.Equal(t, "https://example.test/v1", *env[envEmbeddingsBaseURL])
}

// The data file beside the first two: the server's data is a bind mount on the
// directory the operator named, in place of the named volume, and the service
// runs as the operator's user.
func TestComposeDataFileResolved(t *testing.T) {
	files := []string{"docker-compose.yml", "docker-compose.host.yml", "docker-compose.data.yml"}
	db := composeResolvedService(t, "capsa-db", files, "CAPSA_DATA_DIR=/srv/capsa-data", "CAPSA_DATA_UID=1000", "CAPSA_DATA_GID=1001")
	assert.Equal(t, "1000:1001", db.User, "the operator's own uid and gid")
	require.Len(t, db.Volumes, 1, "the named volume is replaced, not doubled")
	assert.Equal(t, "bind", db.Volumes[0].Type)
	assert.Equal(t, "/srv/capsa-data", db.Volumes[0].Source)
	assert.Equal(t, "/var/lib/postgresql/data", db.Volumes[0].Target, "where the image has its directory")

	// Without the directory the data file is refused: it is never used alone.
	if err := composePlugin(); err != nil {
		t.Skipf("docker compose is not available: %v", err)
	}
	cmd := exec.Command("docker", "compose", "--project-directory", t.TempDir(), "-f", files[2], "config")
	cmd.Env = append(composeTestEnv(), "CAPSA_DATA_UID=1000", "CAPSA_DATA_GID=1001")
	out, err := cmd.CombinedOutput()
	require.Error(t, err)
	assert.Contains(t, string(out), "CAPSA_DATA_DIR names the directory")
}

// The image is built from a context that .dockerignore narrows to what the build
// needs, and a file the root package embeds is one of them. An allowlist that
// misses one fails the image's build at the embed, and nothing on a developer's machine shows it.
func TestImageContextCarriesTheEmbeddedComposeFiles(t *testing.T) {
	raw, err := os.ReadFile(".dockerignore")
	require.NoError(t, err)
	var patterns []string
	for line := range strings.Lines(string(raw)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			patterns = append(patterns, line)
		}
	}
	for _, name := range []string{"docker-compose.yml", "docker-compose.host.yml", "docker-compose.data.yml"} {
		in := false
		for _, p := range patterns {
			negated := strings.HasPrefix(p, "!")
			if matched, err := filepath.Match(strings.TrimPrefix(p, "!"), name); err == nil && matched {
				in = negated
			}
		}
		assert.True(t, in, ".dockerignore keeps %s out of the image's build context, and the binary embeds it", name)
	}
}

// A package of the module in a directory of its own at the root is built from the context too: the allowlist
// names the directory by itself and by what it holds, and one it does not name fails the image's build at the
// import — the four image legs of #1096 were red on sdk/ (2026-12-20), and nothing on a developer's machine
// showed it. Both images that build the binary are read.
func TestImageContextCarriesEveryPackageDirectory(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	var packages []string
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		err := filepath.WalkDir(e.Name(), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				packages = append(packages, filepath.ToSlash(e.Name())+"/")
				return filepath.SkipAll
			}
			return nil
		})
		require.NoError(t, err)
	}
	require.NotEmpty(t, packages, "no directory of the module holds a Go file: the walk is wrong")
	for _, ignore := range []string{".dockerignore", "docker/standalone/Dockerfile.dockerignore"} {
		raw, err := os.ReadFile(ignore)
		require.NoError(t, err)
		named := map[string]bool{}
		for line := range strings.Lines(string(raw)) {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, "!") {
				named[strings.TrimPrefix(line, "!")] = true
			}
		}
		for _, dir := range packages {
			assert.True(t, named[dir] && named[dir+"**"],
				"%s keeps %s out of the image's build context, and the binary builds a package of it", ignore, dir)
		}
	}
}
