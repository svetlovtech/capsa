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
	"github.com/svetlovtech/capsa/internal/store"
)

// secretsOf names the secrets a configuration of the tests below carries.
// The values are never asserted as such — only their absence is.
type markers struct {
	dsnPassword, contentKey, embeddingsKey, rerankKey string
}

func (m markers) all() []string {
	return []string{m.dsnPassword, m.contentKey, m.embeddingsKey, m.rerankKey}
}

// configured sets every setting the loader reads to a value of its own — the
// hostile ones included: spaces, quotes, a dollar, a hash, a newline — and
// names the secrets it set. The configuration needs no database.
func configured(t *testing.T) markers {
	t.Helper()
	m := markers{dsnPassword: "MARKER-db-password", contentKey: contentKey("MARKER content key"),
		embeddingsKey: "MARKER-embed \"key\" $HOME", rerankKey: "MARKER-rerank \\key"}
	instructions := filepath.Join(t.TempDir(), "instructions.md")
	require.NoError(t, os.WriteFile(instructions, []byte("Pick a tool before you guess.\n"), 0o600))
	keyFile := filepath.Join(t.TempDir(), "content.key")
	require.NoError(t, os.WriteFile(keyFile, []byte(m.contentKey+"\n"), 0o600))
	for k, v := range map[string]string{
		"CAPSA_DATABASE_URL":                 "postgres://u:" + m.dsnPassword + "@127.0.0.1:5440/db?sslmode=disable&x=1",
		"CAPSA_HTTP_ADDR":                    "10.9.8.7:9000",
		"CAPSA_LOG_LEVEL":                    "debug",
		"CAPSA_LOG_FORMAT":                   "json",
		"CAPSA_EMBEDDINGS_BASE_URL":          "http://127.0.0.1:11434/v1",
		"CAPSA_EMBEDDINGS_API_KEY":           m.embeddingsKey,
		"CAPSA_EMBEDDINGS_MODEL":             "bge-m3",
		"CAPSA_EMBEDDINGS_DIM":               "1024",
		"CAPSA_EMBEDDINGS_QUERY_INSTRUCTION": "Instruct: \"find\" \\ $HOME # à\nQuery: ",
		"CAPSA_EMBEDDINGS_DOC_PREFIX":        "passage: 'quoted' $x \\y",
		"CAPSA_EMBEDDINGS_INPUT_TYPE":        "false",
		"CAPSA_EMBEDDINGS_DATA_COLLECTION":   "deny",
		"CAPSA_INDEX_INTERVAL_SECONDS":       "30",
		"CAPSA_TASK_LEASE_SECONDS":           "60",
		"CAPSA_RERANK_BASE_URL":              "https://api.voyageai.com/v1",
		"CAPSA_RERANK_API_KEY":               m.rerankKey,
		"CAPSA_RERANK_MODEL":                 "rerank-3-lite",
		"CAPSA_RERANK_CANDIDATES":            "5",
		"CAPSA_RERANK_MIN_SCORE":             "0.85",
		"CAPSA_CONTENT_KEY_FILE":             keyFile,
		"CAPSA_INSTRUCTIONS_FILE":            instructions,
		"CAPSA_MCP_MAX_RESULT_BYTES":         "4096",
		"CAPSA_TOOLS":                        "memory,tasks",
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
	code, out := runArgs(t, "config", "show")
	require.Equal(t, exitOK, code, out.stderr)
	for _, k := range configSettings {
		assert.Regexp(t, `(?m)^`+k.name+`\s+\S`, out.stdout, "%s is shown", k.name)
	}
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_API_KEY\s+set$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_CONTENT_KEY\s+set$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_DATABASE_URL\s+postgres://u:\*\*\*@127\.0\.0\.1:5440/db\?sslmode=disable&x=1$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_HTTP_ADDR\s+10\.9\.8\.7:9000$`, out.stdout, "a local setting is shown too")
	assert.Regexp(t, `(?m)^CAPSA_RERANK_MIN_SCORE\s+0\.85$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_RERANK_BASE_URL\s+https://api\.voyageai\.com/v1$`, out.stdout)
	assert.Regexp(t, `(?m)^CAPSA_EMBEDDINGS_QUERY_INSTRUCTION\s+Instruct: "find" \\ \$HOME # à\\nQuery: $`, out.stdout,
		"a line break inside a value is written, so the row stays a row; the trailing space is part of the value and is written")
	assert.Len(t, strings.Split(strings.TrimSuffix(out.stdout, "\n"), "\n"), len(configSettings), "one line per setting")
	assertAbsent(t, m, out.stdout, out.stderr)

	code, out = runArgs(t, "config", "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	require.Len(t, got, len(configSettings))
	assert.Equal(t, "set", got["CAPSA_CONTENT_KEY"])
	assert.Equal(t, "set", got["CAPSA_EMBEDDINGS_API_KEY"])
	assert.Equal(t, "set", got["CAPSA_RERANK_API_KEY"])
	assert.Equal(t, "postgres://u:***@127.0.0.1:5440/db?sslmode=disable&x=1", got["CAPSA_DATABASE_URL"])
	assert.Equal(t, "memory,tasks", got["CAPSA_TOOLS"])
	assert.Equal(t, "false", got["CAPSA_EMBEDDINGS_INPUT_TYPE"])
	assert.Equal(t, "30", got["CAPSA_INDEX_INTERVAL_SECONDS"])
	assert.Equal(t, "passage: 'quoted' $x \\y", got["CAPSA_EMBEDDINGS_DOC_PREFIX"], "a value with a dollar, a quote and a backslash, as it is")
	assertAbsent(t, m, out.stdout, out.stderr)

	code, _ = runArgs(t, "config", "show", "-j")
	assert.Equal(t, exitOK, code, "the shorthand")

	// No secret configured: empty, and nothing to mask.
	clearSettings(t)
	t.Setenv("CAPSA_DATABASE_URL", "postgres://u@127.0.0.1:5440/db")
	code, out = runArgs(t, "config", "show", "--json")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "empty", got["CAPSA_CONTENT_KEY"])
	assert.Equal(t, "empty", got["CAPSA_EMBEDDINGS_API_KEY"])
	assert.Equal(t, "postgres://u@127.0.0.1:5440/db", got["CAPSA_DATABASE_URL"], "no password: nothing masked")
	assert.Equal(t, "", got["CAPSA_CONTENT_KEY_FILE"])

	// A configuration that does not load is an error, not a partial table;
	// the group itself prints help.
	t.Setenv("CAPSA_DATABASE_URL", "")
	code, out = runArgs(t, "config", "show")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_DATABASE_URL is required")
	assert.Empty(t, out.stdout)
	code, out = runArgs(t, "config")
	assert.Equal(t, exitOK, code)
	assert.Contains(t, out.stdout, "Usage:")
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
		if strings.HasSuffix(k.name, "_API_KEY") || k.name == "CAPSA_CONTENT_KEY" {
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
	assert.Equal(t, []string{"CAPSA_INSTRUCTIONS_FILE"}, keysOf(byFile))
	assert.Subset(t, keysOf(shared), []string{"CAPSA_DATABASE_URL", "CAPSA_CONTENT_KEY", "CAPSA_EMBEDDINGS_MODEL", "CAPSA_TOOLS"})
	assert.Subset(t, leftOutKeys(), []string{"CAPSA_HTTP_ADDR", "CAPSA_LOG_LEVEL", "CAPSA_LOG_FORMAT", "READINESS_ADDR"})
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
		{"no --out and no --redact", []string{"config", "export"}, "config export needs --out FILE"},
		{"--force without --out", []string{"config", "export", "--redact", "--force"}, "--force replaces the file named by --out"},
		{"an unknown format", []string{"config", "export", "--redact", "--format", "yaml"}, `--format is env or json, got "yaml"`},
		{"a stray argument", []string{"config", "export", "extra"}, `unknown command "extra"`},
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

	code, out := runArgs(t, "config", "export", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	file := string(raw)
	assert.Contains(t, file, "CAPSA_CONTENT_KEY=\""+m.contentKey+"\"", "the key file's value: the file is self-contained")
	assert.Contains(t, file, "CAPSA_DATABASE_URL=\"postgres://u:"+m.dsnPassword+"@")
	assert.Contains(t, file, "Made by capsa "+version+" on ")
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
	for _, k := range []string{"CAPSA_HTTP_ADDR", "CAPSA_LOG_LEVEL", "CAPSA_LOG_FORMAT", readinessAddrEnvName} {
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
	assert.Equal(t, []string{"CAPSA_INSTRUCTIONS_FILE"}, namesOf(t, got["commented"]))
	assert.Equal(t, leftOutKeys(), namesOf(t, got["left_out"]))

	// The file alone loads to the same shared configuration.
	assertSameShared(t, &before, path)
	configured(t) // the round trip ran in an empty environment

	// An existing file is refused; --force replaces it, 0600 again.
	code, out = runArgs(t, "config", "export", "--out", path)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "exists: pass --force to replace it")
	assert.Empty(t, out.stdout)
	require.NoError(t, os.Chmod(path, 0o644))
	code, out = runArgs(t, "config", "export", "--out", path, "--force")
	require.Equal(t, exitOK, code, out.stderr)
	info, err = os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o600), info.Mode().Perm(), "a replaced file is private again")
	entries, err := os.ReadDir(filepath.Dir(path))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the temporary file is gone")

	// The JSON format is the same settings as one object.
	other := filepath.Join(t.TempDir(), "shared.json")
	code, out = runArgs(t, "config", "export", "--format", "json", "--out", other)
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
	assert.Equal(t, version, doc.Export.Version)
	assert.Len(t, doc.Settings, len(keysOf(shared)))
	assert.Equal(t, m.contentKey, doc.Settings["CAPSA_CONTENT_KEY"])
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
	code, out := runArgs(t, "config", "export", "--redact")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Contains(t, out.stdout, "# Redacted: <set>, <empty> and <password> stand for the secrets")
	assert.Contains(t, out.stdout, "CAPSA_CONTENT_KEY=\"<set>\"\n")
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_API_KEY=\"<set>\"\n")
	assert.Contains(t, out.stdout, `CAPSA_DATABASE_URL="postgres://u:<password>@127.0.0.1:5440/db?sslmode=disable&x=1"`)
	assert.Contains(t, out.stdout, "CAPSA_EMBEDDINGS_MODEL=\"bge-m3\"\n", "what is not a secret is written as it is")
	assert.Contains(t, out.stderr, fmt.Sprintf("%d keys to stdout, %d redacted", len(keysOf(shared)), 5))
	assertAbsent(t, m, out.stdout, out.stderr)

	path := filepath.Join(t.TempDir(), "shared.env")
	code, out = runArgs(t, "config", "export", "--redact", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["redacted"])
	assert.Equal(t, []string{"CAPSA_DATABASE_URL", "CAPSA_EMBEDDINGS_API_KEY", "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", "CAPSA_RERANK_API_KEY", "CAPSA_CONTENT_KEY"}, namesOf(t, got["redacted_keys"]))
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assertAbsent(t, m, string(raw))

	code, out = runArgs(t, "config", "export", "--redact", "--format", "json", "--out", path, "--force")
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
	assert.Equal(t, "<set>", doc.Settings["CAPSA_CONTENT_KEY"])
	assertAbsent(t, m, string(raw), out.stdout)
}

// envQuote is read back exactly by the loader's parser, whatever the value
// holds; a DSN's password is masked, or replaced, without touching the rest.
func TestEnvQuoteAndDSN(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"plain", "postgres://u:p@h:5432/db?sslmode=disable&x=1"},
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
	assert.Error(t, err, "a trailing backslash escapes the closing quote: the one value an env file cannot carry")
	dsn := "postgres://u:sec%40ret@h:5432/db?sslmode=disable"
	masked, changed := dsnWithPassword(dsn, "***")
	assert.True(t, changed)
	assert.Equal(t, "postgres://u:***@h:5432/db?sslmode=disable", masked)
	redacted, changed := redactDSN(dsn)
	assert.True(t, changed)
	assert.Equal(t, "postgres://u:<password>@h:5432/db?sslmode=disable", redacted)
	_, changed = dsnWithPassword("postgres://u@h/db", "***")
	assert.False(t, changed, "no password to mask")
	assert.Equal(t, "postgres://u@h/db", maskDSN("postgres://u@h/db"))
	assert.Equal(t, "(not a URL)", maskDSN("host=h password=secret"), "a DSN that is not a URL is not echoed: it may hold a password")
	redacted, changed = redactDSN("host=h password=secret")
	assert.True(t, changed)
	assert.Equal(t, "(not a URL)", redacted)
}

// ---------------------------------------------------------------------------
// config check
// ---------------------------------------------------------------------------

// check answers one document for every state of the database: unreachable;
// empty; plaintext; mixed; sealed with the key that opened it; sealed with
// a wrong key or none — the last two are failures. A secret never reaches it.
func TestConfigCheck(t *testing.T) {
	smoke := smokeBundle(t) // before any runArgs: those change the directory
	clearSettings(t)
	t.Setenv("CAPSA_DATABASE_URL", refusingDSN(t))
	code, out := runArgs(t, "config", "check")
	assert.Equal(t, exitFail, code)
	got := mustJSON(t, out)
	assert.Equal(t, false, got["ok"])
	assert.Equal(t, false, got["database"].(map[string]any)["reachable"])
	assert.Contains(t, got["error"], "open the database:")
	assert.Contains(t, out.stderr, "config check failed:")
	assert.NotContains(t, got, "content", "nothing was found in it")

	clearSettings(t)
	dsn := scratch(t)
	code, out = runArgs(t, "config", "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	assert.Equal(t, map[string]any{"url": maskDSN(dsn), "reachable": true}, got["database"])
	assert.EqualValues(t, schemaVersion(), got["schema_version"])
	assert.Equal(t, "empty", got["content"])
	assert.Equal(t, "unverified", got["key"], "nothing sealed proves nothing about the key")
	assert.Equal(t, false, got["content_key_configured"])
	assert.EqualValues(t, 0, got["sealed_values"], "a zero is printed as one")
	assert.EqualValues(t, 0, got["plaintext_values"])
	assert.Equal(t, map[string]any{"base_url": "", "model": "qwen/qwen3-embedding-8b", "dim": float64(store.VectorDim), "api_key": "empty",
		"vector_search": false}, got["embeddings"])
	assert.Len(t, got["warnings"], 1)
	assert.Contains(t, warningsOf(t, got), "does not record which embedding model")

	// Plaintext, and the embeddings key masked.
	t.Setenv("CAPSA_EMBEDDINGS_API_KEY", "MARKER-embed")
	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "smoke", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, "config", "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "plaintext", got["content"])
	assert.Equal(t, "unverified", got["key"])
	assert.EqualValues(t, 0, got["sealed_values"])
	assert.Greater(t, got["plaintext_values"], float64(0))
	assert.Equal(t, "set", got["embeddings"].(map[string]any)["api_key"])
	assert.NotContains(t, out.stdout, "MARKER-embed")

	// Mixed: the key now set seals what is written from here on, and opens
	// what it sealed.
	t.Setenv("CAPSA_CONTENT_KEY", contentKey("cli key"))
	code, out = runArgs(t, "import", "--dir", smoke, "--slug", "second", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, "config", "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "mixed", got["content"])
	assert.Equal(t, "matches", got["key"])
	assert.Equal(t, true, got["content_key_configured"])
	assert.Greater(t, got["sealed_values"], float64(0))
	assert.Greater(t, got["plaintext_values"], float64(0))
	require.Len(t, got["warnings"], 2)
	assert.Contains(t, warningsOf(t, got), "capsa encrypt --yes")

	// Sealed, and the key that sealed it.
	code, out = runArgs(t, "encrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	code, out = runArgs(t, "config", "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "sealed", got["content"])
	assert.Equal(t, "matches", got["key"])
	assert.EqualValues(t, 0, got["plaintext_values"])
	assert.Len(t, got["warnings"], 1)

	// A key that did not seal the content, and no key at all.
	tests := []struct {
		name  string
		key   string
		want  string
		error string
	}{
		{"a wrong key", contentKey("another key"), "wrong", "does not open"},
		{"no key", "", "missing", "no content key is configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CAPSA_CONTENT_KEY", tt.key)
			code, out := runArgs(t, "config", "check")
			assert.Equal(t, exitFail, code)
			got := mustJSON(t, out)
			assert.Equal(t, false, got["ok"])
			assert.Equal(t, "sealed", got["content"])
			assert.Equal(t, tt.want, got["key"])
			assert.Contains(t, got["error"], tt.error)
			assert.NotContains(t, out.stderr, contentKey("cli key"), "the error never carries a key")
		})
	}
}

// A value that ends with a backslash cannot be written to an env file — the
// loader would read its closing quote as escaped — so the export says so
// and writes nothing; the JSON format has the value.
func TestConfigExportValueAnEnvFileCannotCarry(t *testing.T) {
	clearSettings(t)
	configured(t)
	t.Setenv("CAPSA_EMBEDDINGS_DOC_PREFIX", "passage: \\")
	path := filepath.Join(t.TempDir(), "shared.env")
	code, out := runArgs(t, "config", "export", "--out", path)
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_EMBEDDINGS_DOC_PREFIX ends with a backslash")
	assert.Contains(t, out.stderr, "--format json")
	assert.Empty(t, out.stdout)
	_, err := os.Stat(path)
	assert.ErrorIs(t, err, fs.ErrNotExist, "nothing was written")

	code, out = runArgs(t, "config", "export", "--format", "json", "--out", path)
	require.Equal(t, exitOK, code, out.stderr)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"CAPSA_EMBEDDINGS_DOC_PREFIX": "passage: \\"`)
}
