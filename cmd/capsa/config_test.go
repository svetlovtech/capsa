package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joho/godotenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa"
)

// The `config` command, the two keys of the check's database answer, and the
// CAPSA_* settings the tests below set and read back.
const (
	cmdConfig           = "config"
	keyURL              = "url"
	envHelixURL         = "CAPSA_HELIX_URL"
	envHelixAPIKey      = "CAPSA_HELIX_API_KEY"
	envHTTPAddr         = "CAPSA_HTTP_ADDR"
	envLogLevel         = "CAPSA_LOG_LEVEL"
	envLogFormat        = "CAPSA_LOG_FORMAT"
	envEmbeddingsAPIKey = "CAPSA_EMBEDDINGS_API_KEY"
	envEmbeddingsModel  = "CAPSA_EMBEDDINGS_MODEL"
	envRerankAPIKey     = "CAPSA_RERANK_API_KEY"
	envInstructionsFile = "CAPSA_INSTRUCTIONS_FILE"
	envTools            = "CAPSA_TOOLS"
	msgUnknownCommand   = `unknown command "extra"`
)

// secretsOf names the secrets a configuration of the tests below carries.
// The values are never asserted as such — only their absence is.
type markers struct {
	urlPassword, embeddingsKey, rerankKey string
}

func (m markers) all() []string {
	return []string{m.urlPassword, m.embeddingsKey, m.rerankKey}
}

// configured sets every setting the loader reads to a value of its own — the
// hostile ones included: spaces, quotes, a dollar, a hash, a newline — and
// names the secrets it set. The configuration needs no reachable server. The
// content key is not among them: it is no longer a setting at all.
func configured(t *testing.T) markers {
	t.Helper()
	m := markers{urlPassword: "MARKER-url-password", embeddingsKey: "MARKER-embed \"key\" $HOME", rerankKey: "MARKER-rerank \\key"}
	instructions := filepath.Join(t.TempDir(), "instructions.md")
	require.NoError(t, os.WriteFile(instructions, []byte("Pick a tool before you guess.\n"), 0o600))
	for k, v := range map[string]string{
		envHelixURL:                          "http://u:" + m.urlPassword + "@127.0.0.1:5440/db?x=1",
		envHelixAPIKey:                       "MARKER-helix-proxy-key",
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
		"CAPSA_RERANK_BASE_URL":              "https://api.voyageai.com/v1",
		envRerankAPIKey:                      m.rerankKey,
		"CAPSA_RERANK_MODEL":                 "rerank-3-lite",
		"CAPSA_RERANK_CANDIDATES":            "5",
		"CAPSA_RERANK_MIN_SCORE":             "0.85",
		envInstructionsFile:                  instructions,
		"CAPSA_MCP_MAX_RESULT_BYTES":         "4096",
		envTools:                             "memory,tasks",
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

// ---------------------------------------------------------------------------
// config show
// ---------------------------------------------------------------------------

// show prints every setting with its effective value; a secret as set or
// empty, the database password masked; never a secret itself.
func TestConfigShow(t *testing.T) {
	clearSettings(t)
	m := configured(t)
	code, out := runArgs(t, cmdConfig, "show")
	require.Equal(t, exitOK, code, out.stderr)
	for _, k := range configSettings {
		assert.Regexp(t, `(?m)^`+k.name+`\s+\S`, out.stdout, "%s is shown", k.name)
	}
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_API_KEY\s+set$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_HELIX_API_KEY\s+set$`, out.stdout)
	assert.NotContains(t, out.stdout, "CAPSA_CONTENT_KEY", "the content key is no setting: it has no row")
	assert.Regexp(t, `(?m)^CAPSA_HELIX_URL\s+http://u:\*\*\*@127\.0\.0\.1:5440/db\?x=1$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_HTTP_ADDR\s+10\.9\.8\.7:9000$`, out.stdout, "a local setting is shown too")
	assert.Regexp(t, `(?m)^CAPSA_RERANK_MIN_SCORE\s+0\.85$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_RERANK_BASE_URL\s+https://api\.voyageai\.com/v1$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_QUERY_INSTRUCTION\s+Instruct: "find" \\ \$HOME # à\\nQuery: $`, out.stdout,
		"a line break inside a value is written, so the row stays a row; the trailing space is part of the value and is written")
	assert.Len(t, strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n"), len(configSettings), "one line per setting")
	assertAbsent(t, m, out.stdout, out.stderr)

	code, out = runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	require.Len(t, got, len(configSettings))
	assert.NotContains(t, got, "CAPSA_CONTENT_KEY")
	assert.Equal(t, "set", got[envEmbeddingsAPIKey])
	assert.Equal(t, "set", got[envRerankAPIKey])
	assert.Equal(t, "http://u:***@127.0.0.1:5440/db?x=1", got[envHelixURL])
	assert.Equal(t, "memory,tasks", got[envTools])
	assert.Equal(t, "false", got["CAPSA_EMBEDDINGS_INPUT_TYPE"])
	assert.Equal(t, "30", got["CAPSA_INDEX_INTERVAL_SECONDS"])
	assert.Equal(t, "45", got["CAPSA_QUERYLOG_RETENTION_DAYS"])
	assert.Equal(t, "passage: 'quoted' $x \\y", got["CAPSA_EMBEDDINGS_DOC_PREFIX"], "a value with a dollar, a quote and a backslash, as it is")
	assertAbsent(t, m, out.stdout, out.stderr)

	code, _ = runArgs(t, cmdConfig, "show", "-j")
	assert.Equal(t, exitOK, code, "the shorthand")

	// No secret configured: empty, and nothing to mask.
	clearSettings(t)
	t.Setenv(envHelixURL, "http://u@127.0.0.1:5440/db")
	code, out = runArgs(t, cmdConfig, "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "empty", got[envEmbeddingsAPIKey])
	assert.Equal(t, "http://u@127.0.0.1:5440/db", got[envHelixURL], "no password: nothing masked")

	// A configuration that does not load is an error, not a partial table;
	// the group itself prints help.
	t.Setenv(envHelixURL, "")
	code, out = runArgs(t, cmdConfig, "show")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_HELIX_URL is required")
	assert.Empty(t, out.stdout)
	code, out = runArgs(t, cmdConfig)
	assert.Equal(t, exitOK, code)
	assert.Contains(t, out.stdout, usageHeader)
}

// The table is the server's settings and nothing else: every key of
// .env.example is in it, once, under one scope; every shared key is a key
// the server reads (that file is bound to the loader by
// TestEnvExampleListsOnlyWhatTheServerReads); a key named like a secret is
// one; and the machine's own are not the shared ones.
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
	assert.Equal(t, []string{envInstructionsFile}, keysOf(byFile))
	assert.Subset(t, keysOf(shared), []string{envHelixURL, envEmbeddingsModel, envTools})
	for _, gone := range []string{"CAPSA_CONTENT_KEY", "CAPSA_CONTENT_KEY_FILE"} {
		assert.NotContains(t, listed, gone, "%s is no setting and no template line", gone)
		assert.NotContains(t, in, gone, "%s has no row of the table", gone)
	}
	assert.Subset(t, leftOutKeys(), []string{envHTTPAddr, envLogLevel, envLogFormat, "READINESS_ADDR"})
}

// ---------------------------------------------------------------------------
// config export
// ---------------------------------------------------------------------------

// A usage error is answered before any configuration is read: with no
// database configured, the invocation is what is wrong.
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
			assert.NotContains(t, out.stderr, "CAPSA_HELIX_URL is required", "the configuration was not read")
		})
	}
}

// The export is one env file with every shared setting, mode 0600, refused
// over an existing file without --force; the secrets are in the file — that
// is its purpose — and nowhere else; and the file loads to the same
// configuration, whatever the values hold.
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
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	file := string(raw)
	assert.NotContains(t, file, "CAPSA_CONTENT_KEY", "the content key is no setting: the export neither carries nor names it")
	assert.Contains(t, file, "CAPSA_HELIX_URL=\"http://u:"+m.urlPassword+"@")
	assert.Contains(t, file, "Made by capsa "+buildVersion()+" on ")
	assert.Contains(t, file, "never commit it")
	assert.Contains(t, file, "ENV_FILE=/path/to/this-file capsa serve")
	assert.Contains(t, file, "copy the file, then uncomment")
	assert.Contains(t, file, "# CAPSA_INSTRUCTIONS_FILE=")
	assert.NotContains(t, file, "\nCAPSA_INSTRUCTIONS_FILE=", "a path the other machine may not have travels commented out")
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
	assert.Equal(t, []string{envInstructionsFile}, namesOf(t, got["commented"]))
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
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "a replaced file is private again")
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

// assertSameShared fails when a configuration loaded from path differs from
// before in any setting but the machine's own: the export carries
// everything the loader reads for the database to behave the same.
func assertSameShared(t *testing.T, before *capsa.Config, path string) {
	t.Helper()
	clearSettings(t)
	after, err := capsa.LoadConfig(path)
	require.NoError(t, err)
	for _, c := range []*capsa.Config{before, &after} {
		c.HTTPAddr, c.LogLevel, c.LogFormat, c.InstructionsFile = "", "", "", ""
	}
	assert.Equal(t, *before, after, "the export carries every shared setting")
}

// --redact writes placeholders and may go to stdout: no secret reaches it.
func TestConfigExportRedacted(t *testing.T) {
	clearSettings(t)
	m := configured(t)
	code, out := runArgs(t, cmdConfig, cmdExport, "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "# Redacted: <set> and <password> stand for the secrets")
	assert.NotContains(t, out.stdout, "CAPSA_CONTENT_KEY")
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_API_KEY=\"<set>\"\n")
	assert.Contains(t, out.stdout, `CAPSA_HELIX_URL="http://u:<password>@127.0.0.1:5440/db?x=1"`)
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_MODEL=\"bge-m3\"\n", "what is not a secret is written as it is")
	assert.NotContains(t, out.stdout, "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "a secret nobody set is not written: <empty> read back as a key")
	assert.NotContains(t, out.stdout, "<empty>")
	assert.Contains(t, out.stderr, fmt.Sprintf("%d keys to stdout, %d redacted", len(keysOf(shared))-1, 4))
	assertAbsent(t, m, out.stdout, out.stderr)

	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["redacted"])
	assert.Equal(t, []string{envHelixURL, envHelixAPIKey, envEmbeddingsAPIKey, envRerankAPIKey}, namesOf(t, got["redacted_keys"]))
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

// A redacted export is used as it is written: of an installation with no
// fallback key nothing is written for it, the file loads, and `config check`
// passes on it (the acceptance test of 2026-12-06 found `<empty>` read back
// as a key, and the check refusing the file). A key that is set is `<set>`,
// and the check on the other machine names it as the one to fill.
func TestConfigExportRedactedLoads(t *testing.T) {
	clearSettings(t)
	scratch(t)
	path := filepath.Join(t.TempDir(), "shared.env")
	code, out := runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "CAPSA_EMBEDDINGS_FALLBACK_API_KEY")

	t.Setenv("ENV_FILE", path)
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	assert.Equal(t, map[string]any{keyURL: maskDSN(os.Getenv(envHelixURL)), "reachable": true}, got["database"])
	assert.NotContains(t, warningsOf(t, got), "placeholder", "nothing is left to fill")

	// A key that is set travels as <set>: the check names it. The fallback
	// needs a first endpoint beside it.
	key := "MARKER-fallback-api-key"
	t.Setenv("ENV_FILE", "")
	t.Setenv("CAPSA_EMBEDDINGS_BASE_URL", "http://127.0.0.1:9997/v1")
	t.Setenv("CAPSA_EMBEDDINGS_FALLBACK_URL", "http://127.0.0.1:9998/v1")
	t.Setenv("CAPSA_EMBEDDINGS_FALLBACK_API_KEY", key)
	code, out = runArgs(t, cmdConfig, cmdExport, "--redact", "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `CAPSA_EMBEDDINGS_FALLBACK_API_KEY="<set>"`)
	assert.NotContains(t, string(raw)+out.stdout+out.stderr, key, "the key itself never leaves the machine")

	t.Setenv("ENV_FILE", path)
	code, out = runArgs(t, cmdConfig, "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Contains(t, warningsOf(t, got), placeholderWarning("CAPSA_EMBEDDINGS_FALLBACK_API_KEY"))
	assert.NotContains(t, out.stdout+out.stderr, key)
}

// envQuote is read back exactly by the loader's parser, whatever the value
// holds; a server address's password is masked, or replaced, without
// touching the rest.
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
	masked, changed := dsnWithPassword(dsn, "***")
	assert.True(t, changed)
	assert.Equal(t, "http://u:***@h:6969", masked)
	redacted, changed := redactDSN(dsn)
	assert.True(t, changed)
	assert.Equal(t, "http://u:<password>@h:6969", redacted)
	_, changed = dsnWithPassword("http://u@h/db", "***")
	assert.False(t, changed, "no password to mask")
	assert.Equal(t, "http://u@h/db", maskDSN("http://u@h/db"))
	assert.Equal(t, "(not a URL)", maskDSN("host=h password=secret"), "an address that is not a URL is not echoed: it may hold a password")
	redacted, changed = redactDSN("host=h password=secret")
	assert.True(t, changed)
	assert.Equal(t, "(not a URL)", redacted)
}

// ---------------------------------------------------------------------------
// config check
// ---------------------------------------------------------------------------

// check answers one document for every state of the server: unreachable; a
// server this machine can use. A secret never reaches it, and a content key
// is no field of it: the key is no setting at all.
func TestConfigCheck(t *testing.T) {
	smoke := smokeBundle(t) // before any runArgs: those change the directory
	clearSettings(t)
	t.Setenv(envHelixURL, refusingURL(t))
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
	assert.Equal(t, map[string]any{keyURL: maskDSN(url), "reachable": true}, got["database"])
	assert.NotContains(t, got, "schema_version", "the graph has no schema version to name")
	assert.Empty(t, got["indexes_built"], "the harness built them: nothing left to build")
	assert.Contains(t, warningsOf(t, got), "storage:", "the throwaway server keeps its data in memory, and the check says so")
	assert.Equal(t, map[string]any{"base_url": "", "model": "perplexity/pplx-embed-v2-context-0.6b", "dim": float64(capsa.VectorDim), "api_key": "empty",
		"vector_search": false}, got["embeddings"])
	// The diagnostics' query-shape warnings depend on the server's lifetime,
	// not on this test's graph: only the two that are always there are named.
	assert.Contains(t, warningsOf(t, got), "records which embedding model made each vector")
	assert.Contains(t, warningsOf(t, got), "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", "and what is not recorded is named")
	for _, gone := range []string{"key", "content_key_configured", "sealed_values", "plaintext_values"} {
		assert.NotContains(t, got, gone, "the content states have gone with the store that sealed")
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
