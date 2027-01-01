package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store/postgres"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The `config` command, the keys of the check's database answer, and the settings the tests set.
const (
	cmdConfig           = "config"
	keyURL              = "url"
	envDatabaseURL      = "CAPSA_DATABASE_URL"
	envDatabases        = "CAPSA_DATABASES"
	envHTTPAddr         = "CAPSA_HTTP_ADDR"
	envLogLevel         = "CAPSA_LOG_LEVEL"
	envLogFormat        = "CAPSA_LOG_FORMAT"
	envEmbeddingsAPIKey = "CAPSA_EMBEDDINGS_API_KEY"
	envEmbeddingsModel  = "CAPSA_EMBEDDINGS_MODEL"
	envRerankAPIKey     = "CAPSA_RERANK_API_KEY"
	envAdminPassword    = "CAPSA_ADMIN_PASSWORD"
	envInstructionsFile = "CAPSA_INSTRUCTIONS_FILE"
	envWarmQueriesFile  = "CAPSA_WARM_QUERIES_FILE"
	envTools            = "CAPSA_TOOLS"
	envPlugins          = "CAPSA_PLUGINS"
	msgUnknownCommand   = `unknown command "extra"`
)

// markers names the secrets a test configuration carries; only their absence is asserted.
type markers struct {
	urlPassword, embeddingsKey, rerankKey, adminPassword string
}

func (m markers) all() []string {
	return []string{m.urlPassword, m.embeddingsKey, m.rerankKey, m.adminPassword}
}

// configured sets every setting the loader reads to a value of its own, the
// hostile ones included, and names the secrets it set. No reachable server is needed.
func configured(t *testing.T) markers {
	t.Helper()
	m := markers{urlPassword: "MARKER-url-password", embeddingsKey: "MARKER-embed \"key\" $HOME", rerankKey: "MARKER-rerank \\key",
		adminPassword: "MARKER-admin password"}
	instructions := filepath.Join(t.TempDir(), "instructions.md")
	require.NoError(t, os.WriteFile(instructions, []byte("Pick a tool before you guess.\n"), 0o600))
	warm := filepath.Join(t.TempDir(), "warm.txt")
	require.NoError(t, os.WriteFile(warm, []byte("# the frequent questions\nhow is a token scoped\n"), 0o600))
	for k, v := range map[string]string{
		envDatabaseURL:                       "postgres://u:" + m.urlPassword + "@127.0.0.1:5440/db",
		"CAPSA_ADMIN_LOGIN":                  "ops-root",
		"CAPSA_ADMIN_PASSWORD":               m.adminPassword,
		envHTTPAddr:                          "10.9.8.7:9000",
		envLogLevel:                          "debug",
		envLogFormat:                         "json",
		"CAPSA_EMBEDDINGS_BASE_URL":          "http://127.0.0.1:11434/v1",
		envEmbeddingsAPIKey:                  m.embeddingsKey,
		envEmbeddingsModel:                   "bge-m3",
		"CAPSA_EMBEDDINGS_DIM":               "1024",
		"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION": "Instruct: \"find\" \\ $HOME # à\nQuery: ",
		"CAPSA_EMBEDDINGS_DOC_PREFIX":        "passage: 'quoted' $x \\y",
		"CAPSA_EMBEDDINGS_INPUT_TYPE":        "false",
		"CAPSA_EMBEDDINGS_DATA_COLLECTION":   "deny",
		"CAPSA_INDEX_INTERVAL_SECONDS":       "30",
		"CAPSA_TASK_LEASE_SECONDS":           "60",
		"CAPSA_QUERYLOG_RETENTION_DAYS":      "45",
		"CAPSA_VERSIONS_KEEP":                "7",
		"CAPSA_EMBEDDINGS_USD_PER_MTOK":      "0.02",
		"CAPSA_RERANK_USD_PER_MTOK":          "0",
		"CAPSA_RERANK_BASE_URL":              "https://api.voyageai.com/v1",
		envRerankAPIKey:                      m.rerankKey,
		"CAPSA_RERANK_MODEL":                 "rerank-3-lite",
		"CAPSA_RERANK_CANDIDATES":            "5",
		"CAPSA_RERANK_MIN_SCORE":             "0.85",
		envInstructionsFile:                  instructions,
		envWarmQueriesFile:                   warm,
		"CAPSA_MCP_MAX_RESULT_BYTES":         "4096",
		"CAPSA_MCP_UNCHANGED_MIN":            "0",
		envTools:                             "memory,tasks",
		envPlugins:                           "tasks",
		"CAPSA_TRUSTED_PROXIES":              "10.0.0.0/8, 192.0.2.4",
		"CAPSA_UPDATE_CHECK":                 "on",
	} {
		t.Setenv(k, v)
	}
	return m
}

// assertAbsent fails when a secret reached an output or a file it must not.
func assertAbsent(t *testing.T, m markers, outs ...string) {
	t.Helper()
	for _, secret := range m.all() {
		for i, out := range outs {
			assert.NotContains(t, out, secret, "output %d carries a secret", i)
		}
	}
}

// warningsOf is a report's warnings as the JSON they were printed as.
func warningsOf(t *testing.T, report map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(report["warnings"])
	require.NoError(t, err)
	return string(raw)
}

// namesOf turns the JSON array a command printed back into names.
func namesOf(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var names []string
	require.NoError(t, json.Unmarshal(raw, &names), "not a list of names: %v", v)
	return names
}

// show prints every setting with its effective value; never a secret itself.
func TestConfigShow(t *testing.T) {
	clearSettings(t)
	m := configured(t)
	code, out := runArgs(t, cmdConfig, "show")
	require.Equal(t, exitOK, code, out.stderr)
	for _, k := range configSettings {
		assert.Regexp(t, `(?m)^`+k.name+`\s+\S`, out.stdout, "%s is shown", k.name)
	}
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_API_KEY\s+set$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_ADMIN_LOGIN\s+ops-root$`, out.stdout, "the login is shown")
	assert.Regexp(t, `(?m)^CAPSA_ADMIN_PASSWORD\s+set$`, out.stdout, "the password is masked")
	assert.NotContains(t, out.stdout, "CAPSA_CONTENT_KEY", "the content key is no setting: it has no row")
	assert.Regexp(t, `(?m)^CAPSA_DATABASE_URL\s+postgres://\*\*\*@127\.0\.0\.1:5440$`, out.stdout, "by its scheme and its host")
	assert.Regexp(t, `(?m)^CAPSA_HTTP_ADDR\s+10\.9\.8\.7:9000$`, out.stdout, "a local setting is shown too")
	assert.Regexp(t, `(?m)^CAPSA_RERANK_MIN_SCORE\s+0\.85$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_USD_PER_MTOK\s+0\.02$`, out.stdout, "a price is shown as it was named")
	assert.Regexp(t, `(?m)^CAPSA_RERANK_USD_PER_MTOK\s+0$`, out.stdout, "zero is a price")
	assert.Regexp(t, `(?m)^CAPSA_RERANK_BASE_URL\s+https://api\.voyageai\.com$`, out.stdout, "a path is not shown")
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_BASE_URL\s+http://127\.0\.0\.1:11434$`, out.stdout, "an address without user information is shown by its scheme and its host")
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_QUERY_INSTRUCTION\s+Instruct: "find" \\ \$HOME # à\\nQuery: $`, out.stdout,
		"a line break inside a value is written, so the row stays a row; the trailing space is part of the value and is written")
	assert.Len(t, strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n"), len(configSettings)+1, "one line per setting, and the env file that was read")
	assertAbsent(t, m, out.stdout, out.stderr)

	code, out = runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	require.Len(t, got, len(configSettings)+1, "the settings, and the env file that was read")
	assert.NotContains(t, got, "CAPSA_CONTENT_KEY")
	assert.Equal(t, "set", got[envEmbeddingsAPIKey])
	assert.Equal(t, "set", got[envRerankAPIKey])
	assert.Equal(t, "set", got["CAPSA_ADMIN_PASSWORD"])
	assert.Equal(t, "ops-root", got["CAPSA_ADMIN_LOGIN"])
	assert.Equal(t, "postgres://***@127.0.0.1:5440", got[envDatabaseURL])
	assert.Equal(t, "memory,tasks", got[envTools])
	assert.Equal(t, "tasks", got[envPlugins])
	assert.Equal(t, "false", got["CAPSA_EMBEDDINGS_INPUT_TYPE"])
	assert.Equal(t, "on", got["CAPSA_UPDATE_CHECK"], "the release check is on until it is turned off")
	assert.Equal(t, "10.0.0.0/8,192.0.2.4", got["CAPSA_TRUSTED_PROXIES"], "the list is no secret: shown as it is read")
	assert.Equal(t, "30", got["CAPSA_INDEX_INTERVAL_SECONDS"])
	assert.Equal(t, "45", got["CAPSA_QUERYLOG_RETENTION_DAYS"])
	assert.Equal(t, "7", got["CAPSA_VERSIONS_KEEP"], "how many versions of a concept are kept")
	assert.Equal(t, "passage: 'quoted' $x \\y", got["CAPSA_EMBEDDINGS_DOC_PREFIX"], "a value with a dollar, a quote and a backslash, as it is")
	assert.Equal(t, "none — the environment alone", got[envFileKey], "the last row names the file that was read and its rule")
	assertAbsent(t, m, out.stdout, out.stderr)

	code, _ = runArgs(t, cmdConfig, "show", "-j")
	assert.Equal(t, exitOK, code, "the shorthand")

	// No secret configured: empty, and nothing to mask — the database's address carries no user information.
	clearSettings(t)
	t.Setenv(envDatabaseURL, "postgres://127.0.0.1:5440/db")
	code, out = runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "empty", got[envEmbeddingsAPIKey])
	assert.Equal(t, "empty", got["CAPSA_ADMIN_PASSWORD"])
	assert.Equal(t, "admin", got["CAPSA_ADMIN_LOGIN"], "the default login is shown")
	assert.Equal(t, "postgres://127.0.0.1:5440", got[envDatabaseURL], "no user information: the scheme and the host")

	// A configuration that does not load is an error, not a partial table.
	t.Setenv(envDatabaseURL, "")
	code, out = runArgs(t, cmdConfig, "show")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL is required")
	assert.Empty(t, out.stdout)
	code, out = runArgs(t, cmdConfig)
	assert.Equal(t, exitOK, code)
	assert.Contains(t, out.stdout, usageHeader)
}

// The table is the server's settings and nothing else: every key of
// .env.example is in it, once, under one scope.
func TestSettingsTableMatchesEnvExample(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", ".env.example"))
	require.NoError(t, err)
	listed := map[string]bool{}
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if key, _, found := strings.Cut(line, "="); found {
			listed[key] = true
		}
	}
	in := map[string]int{}
	for _, k := range configSettings {
		in[k.name]++
		assert.Contains(t, listed, k.name, "%s is not in .env.example", k.name)
		assert.NotEqual(t, readinessAddrEnvName, k.name, "READINESS_ADDR is not a server setting")
		if strings.HasSuffix(k.name, "_API_KEY") {
			assert.True(t, k.secret, "%s is a secret", k.name)
		}
		if strings.HasSuffix(k.name, "_URL") {
			assert.True(t, k.address, "%s is an address: its password is masked as the database's is", k.name)
		}
	}
	for key := range listed {
		assert.Equal(t, 1, in[key], "%s is in the table %d times", key, in[key])
	}
	assert.NotContains(t, listed, readinessAddrEnvName)
	for _, name := range keysOf(shared) {
		assert.NotContains(t, leftOutKeys(), name, "%s is both shared and local", name)
	}
	for _, name := range keysOf(local) {
		assert.NotContains(t, keysOf(shared), name)
	}
	assert.Equal(t, []string{envInstructionsFile, envWarmQueriesFile}, keysOf(byFile))
	assert.Subset(t, keysOf(shared), []string{envDatabaseURL, envEmbeddingsModel, envTools, envPlugins})
	for _, c := range []struct {
		plugins []string
		want    string
	}{
		{nil, ""},
		{[]string{}, "none"},
		{[]string{"tasks"}, "tasks"},
	} {
		assert.Equal(t, c.want, pluginsOf(&capsa.Config{Plugins: c.plugins}), "CAPSA_PLUGINS of %v", c.plugins)
	}
	for _, gone := range []string{"CAPSA_CONTENT_KEY", "CAPSA_CONTENT_KEY_FILE"} {
		assert.NotContains(t, listed, gone, "%s is no setting and no template line", gone)
		assert.NotContains(t, in, gone, "%s has no row of the table", gone)
	}
	assert.Subset(t, leftOutKeys(), []string{envHTTPAddr, envLogLevel, envLogFormat, "READINESS_ADDR"})
}

// A usage error is answered before any configuration is read.
func TestConfigExportUsage(t *testing.T) {
	clearSettings(t)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no --out and no --redact", []string{cmdConfig, cmdExport}, "config export needs --out FILE"},
		{"--force without --out", []string{cmdConfig, cmdExport, "--redact", "--force"}, "--force replaces the file named by --out"},
		{"an unknown format", []string{cmdConfig, cmdExport, "--redact", flagFormat, "yaml"}, `--format is env or json, got "yaml"`},
		{"a stray argument", []string{cmdConfig, cmdExport, argExtra}, msgUnknownCommand},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out := runArgs(t, tt.args...)
			assert.Equal(t, exitUsage, code, out.stderr)
			assert.Contains(t, out.stderr, tt.want)
			assert.Contains(t, out.stderr, "run `capsa --help` for usage")
			assert.Empty(t, out.stdout, "nothing is printed as a result")
			assert.NotContains(t, out.stderr, "CAPSA_DATABASE_URL is required", "the configuration was not read")
		})
	}
}

// The export is one env file, mode 0600, with the secrets in it and nowhere
// else; it loads to the same configuration, whatever the values hold.
func TestConfigExportWritesAPrivateFile(t *testing.T) {
	clearSettings(t)
	m := configured(t)
	before, err := capsa.LoadConfig("")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "shared.env")

	code, out := runArgs(t, cmdConfig, cmdExport, "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	info, err := os.Stat(path)
	require.NoError(t, err)
	privateMode(t, "the file is private", info)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	file := string(raw)
	assert.NotContains(t, file, "CAPSA_CONTENT_KEY", "the content key is no setting: the export neither carries nor names it")
	assert.Contains(t, file, "CAPSA_DATABASE_URL=\"postgres://u:"+m.urlPassword+"@")
	assert.Contains(t, file, "Made by capsa "+buildVersion()+" on ")
	assert.Contains(t, file, "never commit it")
	assert.Contains(t, file, "ENV_FILE=/path/to/this-file capsa serve")
	assert.Contains(t, file, "copy the file, then uncomment")
	assert.Contains(t, file, "# CAPSA_INSTRUCTIONS_FILE=")
	assert.NotContains(t, file, "\nCAPSA_INSTRUCTIONS_FILE=", "a path the other machine may not have travels commented out")
	assert.Contains(t, file, "# CAPSA_WARM_QUERIES_FILE=")
	assert.NotContains(t, file, "\nCAPSA_WARM_QUERIES_FILE=", "the warm-up file's path travels commented out too")
	for _, k := range keysOf(shared) {
		assert.Contains(t, file, "\n"+k+"=", "%s is written", k)
	}
	for _, k := range leftOutKeys() {
		assert.NotContains(t, file, "\n"+k+"=", "%s is the machine's own", k)
	}
	for _, k := range []string{envHTTPAddr, envLogLevel, envLogFormat, readinessAddrEnvName} {
		assert.Contains(t, file, k, "and is named as left out")
	}
	assertAbsent(t, m, out.stdout, out.stderr)

	// The summary on stdout.
	got := mustJSON(t, out)
	assert.Equal(t, path, got["path"])
	assert.Equal(t, "0600", got["mode"])
	assert.Equal(t, "env", got["format"])
	assert.Equal(t, false, got["redacted"])
	assert.Equal(t, keysOf(shared), namesOf(t, got["written"]))
	assert.Equal(t, []string{}, namesOf(t, got["redacted_keys"]))
	assert.Equal(t, []string{envInstructionsFile, envWarmQueriesFile}, namesOf(t, got["commented"]))
	assert.Equal(t, leftOutKeys(), namesOf(t, got["left_out"]))

	// The file alone loads to the same shared configuration.
	assertSameShared(t, &before, path)
	configured(t) // the round trip ran in an empty environment

	// An existing file is refused; --force replaces it, 0600 again.
	code, out = runArgs(t, cmdConfig, cmdExport, "--out", path)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "exists: pass --force to replace it")
	assert.Empty(t, out.stdout)
	require.NoError(t, os.Chmod(path, 0o644))
	code, out = runArgs(t, cmdConfig, cmdExport, "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	info, err = os.Stat(path)
	require.NoError(t, err)
	privateMode(t, "a replaced file is private again", info)
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the temporary file is gone")

	// The JSON format is the same settings as one object.
	other := filepath.Join(t.TempDir(), "shared.json")
	code, out = runArgs(t, cmdConfig, cmdExport, flagFormat, "json", "--out", other)
	require.Equal(t, exitOK, code, out.stderr)
	assertAbsent(t, m, out.stdout, out.stderr)
	raw, err = os.ReadFile(other)
	require.NoError(t, err)
	var doc struct {
		Export struct {
			Version string `json:"version"`
		} `json:"export"`
		Settings map[string]string `json:"settings"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Equal(t, buildVersion(), doc.Export.Version)
	assert.Len(t, doc.Settings, len(keysOf(shared)))
	assert.NotContains(t, doc.Settings, "CAPSA_CONTENT_KEY")
}

// assertSameShared fails when a configuration loaded from path differs in any setting but the machine's own.
func assertSameShared(t *testing.T, before *capsa.Config, path string) {
	t.Helper()
	clearSettings(t)
	after, err := capsa.LoadConfig(path)
	require.NoError(t, err)
	for _, c := range []*capsa.Config{before, &after} {
		c.HTTPAddr, c.LogLevel, c.LogFormat, c.InstructionsFile, c.WarmQueriesFile = "", "", "", "", ""
	}
	assert.Equal(t, *before, after, "the export carries every shared setting")
}

// --redact writes placeholders and may go to stdout: no secret reaches it. An address with a path or a query is one
// too: a key travels there as in the user information, and the whole address goes back.
func TestConfigExportRedacted(t *testing.T) {
	clearSettings(t)
	m := configured(t)
	code, out := runArgs(t, cmdConfig, cmdExport, "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "# Redacted: <set> stands for a secret that is set, and for an address that carries a path, a query or a fragment,")
	assert.NotContains(t, out.stdout, "CAPSA_CONTENT_KEY")
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_API_KEY=\"<set>\"\n")
	assert.Contains(t, out.stdout, `CAPSA_DATABASE_URL="<set>"`, "an address with a path: the whole address is one to put back")
	assert.Contains(t, out.stdout, `CAPSA_EMBEDDINGS_BASE_URL="<set>"`)
	assert.NotContains(t, out.stdout, "/v1", "a path is not written")
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_MODEL=\"bge-m3\"\n", "what is not a secret is written as it is")
	assert.NotContains(t, out.stdout, "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "a secret nobody set is not written: <empty> read back as a key")
	assert.NotContains(t, out.stdout, "<empty>")
	assert.Contains(t, out.stderr, fmt.Sprintf("%d keys to stdout, %d redacted", len(keysOf(shared))-1, 6))
	assertAbsent(t, m, out.stdout, out.stderr)

	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["redacted"])
	assert.Equal(t, []string{envDatabaseURL, envAdminPassword, "CAPSA_EMBEDDINGS_BASE_URL", envEmbeddingsAPIKey, "CAPSA_RERANK_BASE_URL", envRerankAPIKey}, namesOf(t, got["redacted_keys"]))
	assert.NotContains(t, namesOf(t, got["written"]), "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "written names what the file holds")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assertAbsent(t, m, string(raw))

	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", flagFormat, "json", "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	var doc struct {
		Export struct {
			Redacted bool `json:"redacted"`
		} `json:"export"`
		Settings map[string]string `json:"settings"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.True(t, doc.Export.Redacted)
	assert.NotContains(t, doc.Settings, "CAPSA_CONTENT_KEY")
	assertAbsent(t, m, string(raw), out.stdout)
}

// A redacted export is completed by hand: of an unset key nothing is written, and what was written loads — once
// the database's address, written as a placeholder, is put back. As it was written the file is refused at load,
// the setting named: a server never runs with a placeholder for an address. A key that is set travels as <set>,
// and the check names it until it is put back.
func TestConfigExportRedactedLoads(t *testing.T) {
	clearSettings(t)
	dsn := scratch(t) // its address carries a role alone, and its database: more than a scheme and a host
	path := filepath.Join(t.TempDir(), "shared.env")
	code, out := runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, []string{envDatabaseURL}, namesOf(t, mustJSON(t, out)["redacted_keys"]), "nothing to put back but the database's address")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), envDatabaseURL+"=\""+placeholderSet+"\"")
	assert.NotContains(t, string(raw), "CAPSA_EMBEDDINGS_FALLBACK_API_KEY")

	// As it was written, the file is refused: the placeholder is no address.
	t.Setenv("ENV_FILE", path)
	code, out = runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL")
	assert.Empty(t, out.stdout)

	// The address put back where the placeholder stands: the file loads to the configuration, and nothing is left
	// to fill.
	t.Setenv("ENV_FILE", addressBack(t, raw, dsn))
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	home, _ := httpx.MaskUserInfo(dsn, "***")
	assert.Equal(t, map[string]any{keyURL: home, "reachable": true}, got["database"])
	assert.NotContains(t, warningsOf(t, got), "placeholder", "nothing is left to fill")

	// A key that is set travels as <set>: the check names it. The endpoints are a scheme and a host alone, so the
	// key is the one placeholder.
	key := "MARKER-fallback-api-key"
	t.Setenv("ENV_FILE", "")
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "http://127.0.0.1:9997")
	t.Setenv("CAPSA_EMBEDDINGS_FALLBACK_URL", "http://127.0.0.1:9998")
	t.Setenv("CAPSA_EMBEDDINGS_FALLBACK_API_KEY", key)
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `CAPSA_EMBEDDINGS_FALLBACK_API_KEY="<set>"`)
	assert.Contains(t, string(raw), `CAPSA_EMBEDDINGS_BASE_URL="http://127.0.0.1:9997"`, "an address that is a scheme and a host is written as it stands")
	assert.NotContains(t, string(raw)+out.stdout+out.stderr, key, "the key itself never leaves the machine")

	t.Setenv("ENV_FILE", addressBack(t, raw, dsn))
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Contains(t, warningsOf(t, got), placeholderWarning("CAPSA_EMBEDDINGS_FALLBACK_API_KEY"))
	assert.NotContains(t, out.stdout+out.stderr, key)
}

// addressBack is the env file of a redacted export with the database's address put back where its placeholder
// stands, the rest as it was written: the file as a person completes it.
func addressBack(t *testing.T, raw []byte, dsn string) string {
	t.Helper()
	filled := filepath.Join(t.TempDir(), "filled.env")
	require.NoError(t, os.WriteFile(filled, []byte(strings.Replace(string(raw), envDatabaseURL+"=\""+placeholderSet+"\"", envDatabaseURL+"="+envQuote(dsn), 1)), 0o600))
	return filled
}

// envQuote is read back exactly, whatever the value holds; of an address a door quotes the scheme and the host,
// the user information under the mark.
func TestEnvQuoteAndDSN(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"plain", "http://u:p@h:6969/db?x=1"},
		{"empty", ""},
		{"spaces and a hash", "a b # not a comment"},
		{"quotes", `he said "hi" and 'bye'`},
		{"dollars", "$HOME ${X} \\$ $$ price $1"},
		{"backslashes", `C:\new\path \\ x`},
		{"newlines and tabs", "Instruct: …\nQuery: \t"},
		{"unicode", "Instrucción: donné ün €"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := godotenv.Parse(strings.NewReader("K=" + envQuote(tt.in) + "\n"))
			require.NoError(t, err)
			assert.Equal(t, tt.in, parsed["K"])
		})
	}

	assert.Equal(t, `"a \$b \\ \"q\" \n"`, envQuote("a $b \\ \"q\" \n"))
	_, err := godotenv.Parse(strings.NewReader("K=" + envQuote("ends with \\") + "\n"))
	require.Error(t, err, "a trailing backslash escapes the closing quote: the one value an env file cannot carry")
	dsn := "http://u:sec%40ret@h:6969"
	masked, changed := httpx.MaskUserInfo(dsn, "***")
	assert.True(t, changed)
	assert.Equal(t, "http://***@h:6969", masked)
	redacted, changed := httpx.MaskUserInfo(dsn, placeholderPassword)
	assert.True(t, changed)
	assert.Equal(t, "http://<password>@h:6969", redacted)
	masked, changed = httpx.MaskUserInfo("http://u@h/db", "***")
	assert.True(t, changed, "a user name alone is masked as a password is: it may be the key")
	assert.Equal(t, "http://***@h", masked)
	masked, _ = httpx.MaskUserInfo("host=h password=secret", "***")
	assert.Equal(t, "(not a URL)", masked, "an address that is not a URL is not echoed: it may hold a password")
	redacted, changed = httpx.MaskUserInfo("host=h password=secret", placeholderPassword)
	assert.True(t, changed)
	assert.Equal(t, "(not a URL)", redacted)
}

// The bytes of an address under the two marks a door uses — *** in what is shown, <password> where a redacted
// export writes an address that is a scheme, a user information and a host — are a script's: every answer here is a
// literal, the scheme and the host as written. A path and a query are never among them.
func TestAddressMaskedToSchemeAndHost(t *testing.T) {
	tests := []struct {
		name     string
		address  string
		masked   string
		redacted string
		// redactedChanged: user information stood to put under the mark.
		redactedChanged bool
	}{
		{"a password with a character the URL escapes", "http://u:sec%40ret@h:6969", "http://***@h:6969", "http://<password>@h:6969", true},
		{"a user without a password", "http://u@h/db", "http://***@h", "http://<password>@h", true},
		{"a user and an empty password", "http://u:@h/db", "http://***@h", "http://<password>@h", true},
		{"not a URL", "host=h password=secret", "(not a URL)", "(not a URL)", true},
		{"empty", "", "", "", false},
		{"a port, a path and a query", "postgres://u:p@h:5432/db?sslmode=disable", "postgres://***@h:5432", "postgres://<password>@h:5432", true},
		{"an IPv6 host in brackets", "postgres://u:p@[::1]:5432/db", "postgres://***@[::1]:5432", "postgres://<password>@[::1]:5432", true},
		{"a user with an escaped @", "http://u%40x:p@h", "http://***@h", "http://<password>@h", true},
		{"a user with an escaped :", "http://u%3Ax:p@h", "http://***@h", "http://<password>@h", true},
		{"a user with an escaped /", "http://u%2Fx:p@h", "http://***@h", "http://<password>@h", true},
		{"a user with an escaped space", "http://u%20x:p@h", "http://***@h", "http://<password>@h", true},
		{"a user with a letter the URL escapes", "http://m%C3%A9:p@h", "http://***@h", "http://<password>@h", true},
		{"a password with an escaped @", "http://u:a%40b@h", "http://***@h", "http://<password>@h", true},
		{"a password that holds ***", "http://u:a***b@h", "http://***@h", "http://<password>@h", true},
		{"a password that is *** escaped", "http://u:%2A%2A%2A@h", "http://***@h", "http://<password>@h", true},
		{"a query that holds *** escaped", "http://u:p@h/db?q=%2A%2A%2A", "http://***@h", "http://<password>@h", true},
		{"a path and no user information", "https://gateway.example/v1", "https://gateway.example", "https://gateway.example", false},
		{"a key in the query", "https://gateway.example/v1?key=made-up-key", "https://gateway.example", "https://gateway.example", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			masked, _ := httpx.MaskUserInfo(tt.address, "***")
			assert.Equal(t, tt.masked, masked)
			redacted, changed := httpx.MaskUserInfo(tt.address, placeholderPassword)
			assert.Equal(t, tt.redacted, redacted)
			assert.Equal(t, tt.redactedChanged, changed)
		})
	}
}

// An address with no scheme is masked as any other: its userinfo follows // alone.
func TestAddressMaskedWithoutAScheme(t *testing.T) {
	masked, _ := httpx.MaskUserInfo("//u:p@h/a://b", "***")
	assert.Equal(t, "//***@h", masked)
	redacted, changed := httpx.MaskUserInfo("//u:p@h/a://b", placeholderPassword)
	assert.True(t, changed)
	assert.Equal(t, "//<password>@h", redacted)
}

// The mark is the caller's, whatever its length: the address is written with it as it is.
func TestAddressMaskedWithAnotherMark(t *testing.T) {
	const address = "http://u:sec%40ret@h:6969"
	for _, tt := range []struct{ mark, want string }{
		{"*", "http://*@h:6969"},
		{"#####", "http://#####@h:6969"},
		{"x", "http://x@h:6969"},
		{"•", "http://•@h:6969"},
		{"a b", "http://a b@h:6969"},
	} {
		t.Run(tt.mark, func(t *testing.T) {
			got, changed := httpx.MaskUserInfo(address, tt.mark)
			assert.True(t, changed)
			assert.Equal(t, tt.want, got)
		})
	}
}

// A list of name=address entries is shown as `config show` shows one, every address as alone, and written by a
// redacted export as it writes one: <set> where the address is more than a scheme, a user information and a host.
// An entry without = stays as it is.
func TestAnAddressListIsMaskedToSchemeAndHost(t *testing.T) {
	tests := []struct {
		name            string
		list            string
		masked          string
		redacted        string
		redactedChanged bool
	}{
		{"one entry", "work=postgres://u:p@h:5432/work", "work=postgres://***@h:5432", "work=<set>", true},
		{"two entries, a role alone in the second", "work=postgres://u:p@h/w,notes=postgresql://n@n/notes", "work=postgres://***@h,notes=postgresql://***@n", "work=<set>,notes=<set>", true},
		{"no entry with user information", "a=postgresql://n.internal/a,b=postgresql://m.internal/b", "a=postgresql://n.internal,b=postgresql://m.internal", "a=<set>,b=<set>", true},
		{"a scheme and a host alone", "a=postgresql://n.internal:5432,b=postgresql://m.internal", "a=postgresql://n.internal:5432,b=postgresql://m.internal", "a=postgresql://n.internal:5432,b=postgresql://m.internal", false},
		{"a user information and no path", "a=postgresql://n@n.internal", "a=postgresql://***@n.internal", "a=postgresql://<password>@n.internal", true},
		{"empty", "", "", "", false},
		{"an entry without =", "notes", "notes=", "notes=", false},
		{"an entry whose address is not a URL", "notes=host=h password=secret", "notes=(not a URL)", "notes=(not a URL)", true},
		{"entries with empty addresses", "work=,notes=", "work=,notes=", "work=,notes=", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			masked, _ := mapAddresses(tt.list, masking("***"))
			assert.Equal(t, tt.masked, masked)
			redacted, changed := mapAddresses(tt.list, redactedAddress)
			assert.Equal(t, tt.redacted, redacted)
			assert.Equal(t, tt.redactedChanged, changed)
		})
	}
}

// check answers one document for every state of the server; a secret never reaches it.
func TestConfigCheck(t *testing.T) {
	smoke := smokeBundle(t) // before any runArgs: those change the directory
	clearSettings(t)
	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
	code, out := runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ok"])
	assert.Equal(t, false, got["database"].(map[string]any)["reachable"])
	assert.Contains(t, got["error"], "server:", "the check that failed, in the doctor's own words")
	assert.Contains(t, out.stderr, "config check failed:")
	assert.NotContains(t, got, "content", "there are no content states any more")

	clearSettings(t)
	url := scratch(t)
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	masked, _ := httpx.MaskUserInfo(url, "***")
	assert.Equal(t, map[string]any{keyURL: masked, "reachable": true}, got["database"])
	assert.NotContains(t, got, "schema_version", "the store has no schema version to name")
	assert.Empty(t, got["indexes_built"], "the harness built them: nothing left to build")
	assert.Contains(t, warningsOf(t, got), "storage:", "the throwaway server keeps its data in memory, and the check says so")
	assert.Equal(t, map[string]any{"base_url": "", "model": "perplexity/pplx-embed-v2-context-0.6b", "dim": float64(capsa.VectorDim), "api_key": "empty",
		"vector_search": false}, got["embeddings"])
	// The diagnostics' warnings depend on the server's lifetime: only the ones always there are named.
	assert.Contains(t, warningsOf(t, got), "records which embedding model made each vector")
	assert.Contains(t, warningsOf(t, got), "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "and what is not recorded is named")
	for _, gone := range []string{"key", "content_key_configured", "sealed_values", "plaintext_values"} {
		assert.NotContains(t, got, gone, "no content state is named: capsa stores plaintext and no setting seals a value")
	}

	// The embeddings key masked, and the search it would serve.
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "http://127.0.0.1:9999/v1")
	t.Setenv(envEmbeddingsAPIKey, "MARKER-embed")
	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "smoke", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "set", got["embeddings"].(map[string]any)["api_key"])
	assert.Equal(t, true, got["embeddings"].(map[string]any)["vector_search"])
	assert.NotContains(t, out.stdout, "MARKER-embed")
}

// dsnPassword is the password of an address a test builds at run: never a literal in one, which reads as a
// credential to the gate of the secrets.
const dsnPassword = "MARKER-" + "notes-password"

// addressPassword is the password the addresses of a setting carry in a test: built as dsnPassword is.
const addressPassword = "MARKER-" + "address-password"

// addressConfig is a configuration whose every address is written with userinfo before its host: a role with its
// password, the placeholder of a redacted export, or none.
func addressConfig(userinfo string) capsa.Config {
	return capsa.Config{
		DatabaseURL:           "postgres://" + userinfo + "db.internal:5432/capsa",
		ServerURL:             "https://" + userinfo + "capsa.internal",
		EmbeddingsBaseURL:     "https://" + userinfo + "embed.internal/v1",
		EmbeddingsFallbackURL: "http://" + userinfo + "mirror.internal:8443/v1",
		RerankBaseURL:         "https://" + userinfo + "rerank.internal/v1",
	}
}

// rowOf is the row of the settings table that carries the name.
func rowOf(t *testing.T, name string) setting {
	t.Helper()
	for _, k := range configSettings {
		if k.name == name {
			return k
		}
	}
	require.FailNow(t, "no setting of that name in the table", name)
	return setting{}
}

// Every setting whose value is an address is treated alike: shown by its scheme and its host, the user information —
// a role with its password, or a key as the user name — under *** in `config show`; written by a redacted export as
// <set> where it carries a path, and elsewhere with the placeholder where its user information stood, which names the
// setting as one to put back; carried as configured by an export that is not redacted. The server's address is among
// them on a configuration built by hand: the loader refuses a user information in it.
func TestEveryAddressOfASettingIsMasked(t *testing.T) {
	with, plain, held := addressConfig("u:"+addressPassword+"@"), addressConfig(""), addressConfig(placeholderPassword+"@")
	set := addressConfig("")
	set.DatabaseURL, set.ServerURL, set.EmbeddingsBaseURL, set.EmbeddingsFallbackURL, set.RerankBaseURL = placeholderSet, placeholderSet, placeholderSet, placeholderSet, placeholderSet
	names := make([]string, 0, 5)
	for _, tt := range []struct {
		name, address, shown, redacted string
		// plainShown is `config show` without the user information; plainRedacted what a redacted export writes then,
		// and plainPutBack whether that is one to put back.
		plainShown, plainRedacted string
		plainPutBack              bool
	}{
		{envDatabaseURL, "postgres://db.internal:5432/capsa", "postgres://***@db.internal:5432", placeholderSet, "postgres://db.internal:5432", placeholderSet, true},
		{"CAPSA_SERVER_URL", "https://capsa.internal", "https://***@capsa.internal", "https://<password>@capsa.internal", "https://capsa.internal", "https://capsa.internal", false},
		{"CAPSA_EMBEDDINGS_BASE_URL", "https://embed.internal/v1", "https://***@embed.internal", placeholderSet, "https://embed.internal", placeholderSet, true},
		{"CAPSA_EMBEDDINGS_FALLBACK_URL", "http://mirror.internal:8443/v1", "http://***@mirror.internal:8443", placeholderSet, "http://mirror.internal:8443", placeholderSet, true},
		{"CAPSA_RERANK_BASE_URL", "https://rerank.internal/v1", "https://***@rerank.internal", placeholderSet, "https://rerank.internal", placeholderSet, true},
	} {
		names = append(names, tt.name)
		t.Run(tt.name, func(t *testing.T) {
			k := rowOf(t, tt.name)
			assert.Equal(t, tt.shown, shownValue(k, &with), "the user information is not shown, nor a path")
			v, placeholder, written := exportValue(k, &with, true)
			require.True(t, written)
			assert.True(t, placeholder, "a redacted export names the setting as one to put back")
			assert.Equal(t, tt.redacted, v)
			v, placeholder, written = exportValue(k, &with, false)
			require.True(t, written)
			assert.False(t, placeholder)
			assert.Equal(t, k.value(&with), v, "an export that is not redacted carries the address as configured")

			assert.Equal(t, tt.plainShown, shownValue(k, &plain), "no user information: the scheme and the host")
			v, placeholder, written = exportValue(k, &plain, true)
			require.True(t, written)
			assert.Equal(t, tt.plainPutBack, placeholder)
			assert.Equal(t, tt.plainRedacted, v)
		})
	}
	assert.ElementsMatch(t, names, placeholders(&held), "the check names each address that holds a placeholder")
	assert.ElementsMatch(t, names, placeholders(&set))
	assert.Empty(t, placeholders(&with))
	assert.Empty(t, placeholders(&plain))
}

// An address whose user information is a user name alone is masked as one with a password is: a key is written
// as the user name (https://<key>@host) as often as the password, and nothing in an address tells the two apart.
// `config show` prints *** where the user information stood, a redacted export writes the placeholder there and
// names the setting as one to put back, and an export that is not redacted carries the address as configured.
func TestAnAddressWhoseKeyIsTheUserNameIsMasked(t *testing.T) {
	const key = "MARKER-" + "key-as-the-user-name"
	for _, tt := range []struct {
		name     string
		address  string
		shown    string
		redacted string
	}{
		{"a key as the user name", "https://" + key + "@gateway.example", "https://***@gateway.example", "https://<password>@gateway.example"},
		{"a user name and a key as the password", "https://alice:" + key + "@gateway.example", "https://***@gateway.example", "https://<password>@gateway.example"},
		{"no user information", "https://gateway.example", "https://gateway.example", "https://gateway.example"},
		{"no scheme", "//" + key + "@gateway.example", "//***@gateway.example", "//<password>@gateway.example"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := capsa.Config{EmbeddingsBaseURL: tt.address}
			k := rowOf(t, "CAPSA_EMBEDDINGS_BASE_URL")
			shown := shownValue(k, &c)
			assert.Equal(t, tt.shown, shown, "config show")

			redacted, sum, err := renderExport(&c, exportEnv, true, time.Unix(0, 0).UTC())
			require.NoError(t, err)
			assert.Equal(t, `CAPSA_EMBEDDINGS_BASE_URL="`+tt.redacted+`"`, lineOf(redacted, "CAPSA_EMBEDDINGS_BASE_URL"), "a redacted export writes the placeholder")
			if tt.redacted == tt.address {
				assert.Empty(t, sum.RedactedKeys, "nothing to put back")
			} else {
				assert.Equal(t, []string{"CAPSA_EMBEDDINGS_BASE_URL"}, sum.RedactedKeys, "a redacted export names the setting as one to put back")
			}
			assert.NotContains(t, shown+redacted, key)

			unredacted, sum, err := renderExport(&c, exportEnv, false, time.Unix(0, 0).UTC())
			require.NoError(t, err)
			assert.Equal(t, `CAPSA_EMBEDDINGS_BASE_URL="`+tt.address+`"`, lineOf(unredacted, "CAPSA_EMBEDDINGS_BASE_URL"), "an export that is not redacted carries the address as configured")
			assert.Empty(t, sum.RedactedKeys)
		})
	}

	// Through the commands: the key reaches no answer and no file but the export that is not redacted.
	clearSettings(t)
	t.Setenv("CAPSA_SERVER_URL", "https://capsa.example.com")
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "https://"+key+"@gateway.example")
	const line = "CAPSA_EMBEDDINGS_BASE_URL"
	for _, args := range [][]string{{cmdConfig, "show"}, {cmdConfig, "show", "--json"}} {
		code, out := runArgs(t, args...)
		require.Equal(t, exitOK, code, out.stderr)
		assert.Contains(t, out.stdout, "https://***@gateway.example")
		assert.NotContains(t, out.stdout+out.stderr, key)
	}
	code, out := runArgs(t, cmdConfig, cmdExport, "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, line+`="https://<password>@gateway.example"`, lineOf(out.stdout, line), "a redacted export writes the placeholder")
	assert.Contains(t, out.stderr, "1 redacted")
	assert.NotContains(t, out.stdout+out.stderr, key)
	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, line+`="https://`+key+`@gateway.example"`, lineOf(string(raw), line), "an export that is not redacted carries the address as configured")
	assert.Empty(t, namesOf(t, mustJSON(t, out)["redacted_keys"]))
}

// A key travels in the query of an address as it does in its user information, and nothing in the address tells it
// from a parameter: no door quotes a path or a query — the scheme and the host alone. Through the three doors that
// show an address: `config show`, `config check` and a redacted `config export`, in both its formats. queryMarker
// stands for the key in the fixture.
const queryMarker = "MARKER-" + "what-the-query-carries"

func TestAnAddressIsShownByItsSchemeAndHostAlone(t *testing.T) {
	const (
		line    = "CAPSA_EMBEDDINGS_BASE_URL"
		address = "https://gateway.example/v1?key=" + queryMarker
		shown   = "https://gateway.example"
	)
	clearSettings(t)
	t.Setenv(envDatabaseURL, "postgres://nobody@127.0.0.1:1/capsa")
	t.Setenv(line, address)
	for _, args := range [][]string{{cmdConfig, "show"}, {cmdConfig, "show", "--json"}} {
		code, out := runArgs(t, args...)
		require.Equal(t, exitOK, code, out.stderr)
		assert.NotContains(t, out.stdout+out.stderr, queryMarker, "the key in the query is not shown")
	}
	code, out := runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, shown, mustJSON(t, out)[line], "by its scheme and its host")

	// The check answers its document from a database it cannot reach too.
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitFail, code, out.stderr)
	assert.Equal(t, shown, mustJSON(t, out)["embeddings"].(map[string]any)["base_url"])
	assert.NotContains(t, out.stdout+out.stderr, queryMarker, "the key in the query is not shown")

	// A redacted export writes the whole address as a placeholder: what it cuts the other machine needs, so the
	// address is one to put back, and the load refuses the file until it is put back.
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, line+`="<set>"`, lineOf(out.stdout, line), "a redacted export writes a placeholder for the address")
	assert.NotContains(t, out.stdout+out.stderr, queryMarker, "the key in the query is not written")

	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, namesOf(t, mustJSON(t, out)["redacted_keys"]), line, "the summary names the setting as one to put back")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, line+`="<set>"`, lineOf(string(raw), line))
	assert.NotContains(t, string(raw)+out.stdout+out.stderr, queryMarker, "the key in the query is not written")

	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", flagFormat, "json", "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"`+line+`": "<set>"`)
	assert.NotContains(t, string(raw)+out.stdout+out.stderr, queryMarker, "the key in the query is not written")
}

// lineOf is the line an export's env file writes for a key, KEY="value"; "" when the key is not written.
func lineOf(text, key string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, key+"=") {
			return line
		}
	}
	return ""
}

// addressedAddresses are the four addresses the loader takes with a user information — the database's and the
// three providers' — each a role with its password.
func addressedAddresses() map[string]string {
	return map[string]string{
		envDatabaseURL:                  "postgres://u:" + addressPassword + "@127.0.0.1:1/capsa",
		"CAPSA_EMBEDDINGS_BASE_URL":     "https://u:" + addressPassword + "@embed.internal/v1",
		"CAPSA_EMBEDDINGS_FALLBACK_URL": "http://u:" + addressPassword + "@mirror.internal:8443/v1",
		"CAPSA_RERANK_BASE_URL":         "https://u:" + addressPassword + "@rerank.internal/v1",
	}
}

// addressed is `configured` with a userinfo in the four addresses the loader takes with one and no other secret:
// the database's and the three providers'. It names the password.
func addressed(t *testing.T) markers {
	t.Helper()
	m := configured(t)
	for k, v := range map[string]string{
		envAdminPassword:    "",
		envEmbeddingsAPIKey: "",
		envRerankAPIKey:     "",
	} {
		t.Setenv(k, v)
	}
	for k, v := range addressedAddresses() {
		t.Setenv(k, v)
	}
	m.urlPassword = addressPassword
	return m
}

// addressesBack is the env file of a redacted export with each of the four addresses put back where its placeholder
// stands, the rest as it was written: the file as a person completes it.
func addressesBack(raw string) string {
	for k, v := range addressedAddresses() {
		raw = strings.Replace(raw, k+"=\""+placeholderSet+"\"", k+"="+envQuote(v), 1)
	}
	return raw
}

// The commands on a configuration whose addresses carry a role and a password: `config show` prints each by its
// scheme and its host, the user information under ***, `config check` names the embeddings' address the same way,
// and a redacted export writes the placeholder for each — with a path, the whole address is one to put back — and
// names each setting so; the file is refused at load until the addresses are back, and then loads to the same
// configuration.
func TestConfigMasksAnAddressOfASetting(t *testing.T) {
	clearSettings(t)
	m := addressed(t)
	const (
		maskedDatabase   = "postgres://***@127.0.0.1:1"
		maskedEmbeddings = "https://***@embed.internal"
		maskedMirror     = "http://***@mirror.internal:8443"
		maskedRerank     = "https://***@rerank.internal"
	)
	redacted := []string{envDatabaseURL, "CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_EMBEDDINGS_FALLBACK_URL", "CAPSA_RERANK_BASE_URL"}
	code, out := runArgs(t, cmdConfig, "show")
	require.Equal(t, exitOK, code, out.stderr)
	for name, want := range map[string]string{
		envDatabaseURL:                  regexp.QuoteMeta(maskedDatabase),
		"CAPSA_EMBEDDINGS_BASE_URL":     regexp.QuoteMeta(maskedEmbeddings),
		"CAPSA_EMBEDDINGS_FALLBACK_URL": regexp.QuoteMeta(maskedMirror),
		"CAPSA_RERANK_BASE_URL":         regexp.QuoteMeta(maskedRerank),
	} {
		assert.Regexp(t, `(?m)^`+name+`\s+`+want+`$`, out.stdout)
	}
	assertAbsent(t, m, out.stdout, out.stderr)

	code, out = runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, maskedDatabase, got[envDatabaseURL])
	assert.Equal(t, maskedEmbeddings, got["CAPSA_EMBEDDINGS_BASE_URL"])
	assert.Equal(t, maskedMirror, got["CAPSA_EMBEDDINGS_FALLBACK_URL"])
	assert.Equal(t, maskedRerank, got["CAPSA_RERANK_BASE_URL"])
	assertAbsent(t, m, out.stdout, out.stderr)

	// A redacted export: the placeholder in each — each carries a path — and each named as one to put back.
	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, redacted, namesOf(t, got["redacted_keys"]))
	written := len(namesOf(t, got["written"]))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, name := range redacted {
		assert.Equal(t, name+`="<set>"`, lineOf(string(raw), name), "an address with a path is written as a placeholder, whole")
	}
	assertAbsent(t, m, string(raw), out.stdout, out.stderr)
	asJSON := filepath.Join(t.TempDir(), "redacted.json")
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", flagFormat, "json", "--out", asJSON)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(asJSON)
	require.NoError(t, err)
	var doc struct {
		Settings map[string]string `json:"settings"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	for _, name := range redacted {
		assert.Equal(t, placeholderSet, doc.Settings[name])
	}
	assertAbsent(t, m, string(raw), out.stdout, out.stderr)
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_BASE_URL=\"<set>\"\n")
	assert.Contains(t, out.stderr, fmt.Sprintf("%d keys to stdout, %d redacted", written, len(redacted)))
	assertAbsent(t, m, out.stdout, out.stderr)

	// An export that is not redacted carries the addresses as configured, into its private file.
	asConfigured := filepath.Join(t.TempDir(), "clear.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--out", asConfigured)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(asConfigured)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `CAPSA_EMBEDDINGS_BASE_URL="https://u:`+addressPassword+`@embed.internal/v1"`+"\n")
	assert.Empty(t, namesOf(t, mustJSON(t, out)["redacted_keys"]))

	// The check's document names the embeddings' address as the show does, and asks the database as configured.
	code, out = runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code, "nothing answers at the database's address")
	assert.Contains(t, out.stderr, "config check failed:")
	emb, ok := mustJSON(t, out)["embeddings"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, maskedEmbeddings, emb["base_url"])
	assert.Equal(t, true, emb["vector_search"], "the address is set: the search it would serve is named")
	assertAbsent(t, m, out.stdout, out.stderr)

	// A file with a placeholder in an address is refused at load, the setting named: the database's address goes
	// back before anything is asked, then each provider's.
	t.Setenv("ENV_FILE", path)
	code, out = runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, envDatabaseURL)
	assert.Empty(t, out.stdout)
	assertAbsent(t, m, out.stdout, out.stderr)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	homeBack := filepath.Join(t.TempDir(), "home-back.env")
	require.NoError(t, os.WriteFile(homeBack, []byte(strings.Replace(string(raw),
		envDatabaseURL+`="`+placeholderSet+`"`, envDatabaseURL+"="+envQuote(addressedAddresses()[envDatabaseURL]), 1)), 0o600))
	t.Setenv("ENV_FILE", homeBack)
	code, out = runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_EMBEDDINGS_BASE_URL must be an http(s) URL")
	assert.Empty(t, out.stdout)
	assertAbsent(t, m, out.stdout, out.stderr)

	// The addresses put back where their placeholders stand: the file loads to the same configuration.
	clearSettings(t)
	addressed(t)
	before, err := capsa.LoadConfig("")
	require.NoError(t, err)
	filled := filepath.Join(t.TempDir(), "filled.env")
	require.NoError(t, os.WriteFile(filled, []byte(addressesBack(string(raw))), 0o600))
	assertSameShared(t, &before, filled)

	// The server's address as the loader takes it: no user information, shown and exported as written.
	clearSettings(t)
	t.Setenv("CAPSA_SERVER_URL", "https://capsa.example.com")
	code, out = runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, "https://capsa.example.com", mustJSON(t, out)["CAPSA_SERVER_URL"])
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, `CAPSA_SERVER_URL="https://capsa.example.com"`+"\n")
	assert.Contains(t, out.stderr, "0 redacted,")
	// A user information in it is refused before anything is shown: its row is masked on the configuration built
	// by hand above.
	t.Setenv("CAPSA_SERVER_URL", "https://u:"+addressPassword+"@capsa.example.com")
	code, out = runArgs(t, cmdConfig, "show")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_SERVER_URL must not carry user information")
	assert.Empty(t, out.stdout)
	assert.NotContains(t, out.stderr, addressPassword)
}

// extendedDatabase is a PostgreSQL database of the tests' own made from nothing, with the two extensions the schema
// needs, as an administrator made them. Its ledger is what the test leaves: none, where the test reads one as a
// start finds it — the stand's template carries the ledger, so this base is not a copy of it.
func extendedDatabase(t *testing.T) *testdb.PG {
	t.Helper()
	p := testdb.BarePG(t)
	db := p.DB(t)
	for _, extension := range []string{postgres.VectorExt, postgres.TextSearchExt} {
		_, err := db.ExecContext(t.Context(), `CREATE EXTENSION IF NOT EXISTS `+extension)
		require.NoError(t, err)
	}
	return p
}

// readyDatabase is extendedDatabase with the ledger at this binary's head: a database as a start leaves it. Its
// connection string is answered.
func readyDatabase(t *testing.T) string {
	t.Helper()
	p := extendedDatabase(t)
	schema, err := postgres.Schema()
	require.NoError(t, err)
	require.NoError(t, postgres.Apply(t.Context(), p.DB(t), schema))
	return p.URL
}

// The table of named databases in `config show` and `config export`: each address by its scheme and its host; the
// export carries the table as a shared setting — under --redact each address as a placeholder, since each carries
// a path — and loads back to the same configuration. A database has no key of its own: its address carries its
// credentials.
func TestConfigShowAndExportNamedDatabases(t *testing.T) {
	table := "work=postgres://10.0.0.2:5432/work,notes=postgresql://u:" + dsnPassword + "@notes.internal:5432/notes?sslmode=verify-full"
	// named sets the table beside the settings `configured` sets, and names the secret of the environment.
	named := func() []string {
		clearSettings(t)
		m := configured(t)
		t.Setenv(envDatabases, table)
		return append(m.all(), dsnPassword)
	}
	secrets := named()
	before, err := capsa.LoadConfig("")
	require.NoError(t, err)

	code, out := runArgs(t, cmdConfig, "show")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Regexp(t, `(?m)^CAPSA_DATABASES\s+work=postgres://10\.0\.0\.2:5432,notes=postgresql://\*\*\*@notes\.internal:5432$`, out.stdout)
	assert.NotContains(t, out.stdout, "CAPSA_HE"+"LIX_API_KEY_", "a database's key is no setting")
	assert.Len(t, strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n"), len(configSettings)+1, "one line per setting, and the env file that was read")
	for _, secret := range secrets {
		assert.NotContains(t, out.stdout+out.stderr, secret)
	}

	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "\n"+envDatabases+"=\""+table+"\"\n")
	assert.NotContains(t, string(raw), "CAPSA_HE"+"LIX_API_KEY_WORK")
	got := mustJSON(t, out)
	assert.Contains(t, namesOf(t, got["written"]), envDatabases)
	assert.Empty(t, namesOf(t, got["redacted_keys"]))
	for _, secret := range secrets {
		assert.NotContains(t, out.stdout+out.stderr, secret, "the summary names keys, never a key")
	}
	assertSameShared(t, &before, path)

	// The JSON format carries the same settings as one object.
	named()
	other := filepath.Join(t.TempDir(), "shared.json")
	code, out = runArgs(t, cmdConfig, cmdExport, flagFormat, "json", "--out", other)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(other)
	require.NoError(t, err)
	var doc struct {
		Settings map[string]string `json:"settings"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	assert.Equal(t, table, doc.Settings[envDatabases])

	// Under --redact each address is a placeholder whole: each carries a path.
	named()
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), envDatabases+"=\"work=<set>,notes=<set>\"")
	got = mustJSON(t, out)
	assert.Contains(t, namesOf(t, got["redacted_keys"]), envDatabases)
	for _, secret := range secrets {
		assert.NotContains(t, string(raw)+out.stdout+out.stderr, secret)
	}
}

// `config check` asks every database of the table, the home first: each is named with what it answered, and one
// that could not be reached, lacks what a start needs or is behind this binary fails the check — with no
// password in the answer.
func TestConfigCheckAsksEveryDatabase(t *testing.T) {
	clearSettings(t)
	home := scratch(t)
	ready := readyDatabase(t)
	fresh := extendedDatabase(t)
	t.Setenv(envDatabases, "work="+ready+",fresh="+fresh.URL+",notes=postgres://u:"+dsnPassword+"@127.0.0.1:"+closedPort(t)+"/notes")
	code, out := runArgs(t, cmdConfig, "check")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ok"])
	maskedHome, _ := httpx.MaskUserInfo(home, "***")
	assert.Equal(t, map[string]any{keyURL: maskedHome, "reachable": true}, got["database"], "the home first, as it answered")
	rows, ok := got["databases"].([]any)
	require.True(t, ok, "databases: %v", got["databases"])
	require.Len(t, rows, 3)
	maskedReady, _ := httpx.MaskUserInfo(ready, "***")
	assert.Equal(t, map[string]any{"name": "work", "url": maskedReady, "reachable": true, "ready": true}, rows[0], "the warnings of the check: %s", warningsOf(t, got))
	freshRow, ok := rows[1].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "fresh", freshRow["name"])
	assert.Equal(t, true, freshRow["reachable"])
	assert.Equal(t, false, freshRow["ready"])
	assert.Contains(t, freshRow["error"], "is behind this binary by")
	assert.Contains(t, freshRow["error"], "capsa doctor --fix")
	notes, ok := rows[2].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "notes", notes["name"])
	assert.Equal(t, false, notes["reachable"])
	assert.Equal(t, false, notes["ready"])
	assert.Contains(t, notes["error"], "does not answer")
	assert.Contains(t, got["error"], "notes: ", "the check names the database that could not be asked")
	assert.Contains(t, got["error"], "fresh: ")
	assert.NotContains(t, out.stdout+out.stderr, dsnPassword)

	// Only the one that is ready: the check passes, and names the database.
	t.Setenv(envDatabases, "work="+ready)
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	rows, ok = got["databases"].([]any)
	require.True(t, ok)
	require.Len(t, rows, 1)
	assert.Equal(t, "work", rows[0].(map[string]any)["name"])

	// No database named: the answer is as it was.
	t.Setenv(envDatabases, "")
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.NotContains(t, got, "databases")
}
