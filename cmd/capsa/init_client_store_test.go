package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testToken stands for the agent token in a test: a word, never a key.
const testToken = "the-agent-token"

// assertOwnerOnly says a file is its owner's alone to read and write; Windows has no such mode.
func assertOwnerOnly(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "%s", path)
}

// A settings file keeps what it held, as it was written, with CAPSA_TOKEN added to its env: the order of
// the keys, each value as written, the indentation and the last line's end. Nothing stood, and the file
// is the variable alone.
func TestSettingsWithEnv(t *testing.T) {
	const made = "{\n  \"env\": {\n    \"CAPSA_TOKEN\": \"" + testToken + "\"\n  }\n}\n"
	for _, tc := range []struct{ name, old, want string }{
		{"nothing stood", "", made},
		{"a blank file", " \n", made},
		{"keys stand as they were written, without a last newline",
			"{\n  \"model\": \"opus\",\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls)\"\n    ]\n  }\n}",
			"{\n  \"model\": \"opus\",\n  \"permissions\": {\n    \"allow\": [\n      \"Bash(ls)\"\n    ]\n  },\n  \"env\": {\n    \"CAPSA_TOKEN\": \"" + testToken + "\"\n  }\n}"},
		{"an env is kept, its variables first, a number as written",
			"{\n  \"env\": {\n    \"FOO\": \"1\"\n  },\n  \"z\": 1.0\n}\n",
			"{\n  \"env\": {\n    \"FOO\": \"1\",\n    \"CAPSA_TOKEN\": \"" + testToken + "\"\n  },\n  \"z\": 1.0\n}\n"},
		{"a token that stood is changed where it stood",
			"{\n  \"env\": {\n    \"CAPSA_TOKEN\": \"an-older-one\"\n  }\n}\n",
			"{\n  \"env\": {\n    \"CAPSA_TOKEN\": \"" + testToken + "\"\n  }\n}\n"},
		{"a file on one line stays on one line, its text not escaped anew",
			`{"env": {"CAPSA_TOKEN": "an-older-one", "FOO": "<a>&"}}`,
			`{"env":{"CAPSA_TOKEN":"` + testToken + `","FOO":"<a>&"}}`},
		{"an env that is null", `{"env": null}`, `{"env":{"CAPSA_TOKEN":"` + testToken + `"}}`},
		{"the indentation of the file, four spaces", "{\n    \"a\": 1\n}",
			"{\n    \"a\": 1,\n    \"env\": {\n        \"CAPSA_TOKEN\": \"" + testToken + "\"\n    }\n}"},
		{"an empty line after the brace", "{\n\n    \"a\": 1\n\n}",
			"{\n    \"a\": 1,\n    \"env\": {\n        \"CAPSA_TOKEN\": \"" + testToken + "\"\n    }\n}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := settingsWithEnv([]byte(tc.old), testToken)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}

	// What is not one JSON object in strict JSON, or whose env is no object, is refused: nothing is
	// written over it.
	for _, old := range []string{"{// a comment}", "{\"a\": 1,}", "[]", `{"env": "x"}`, "{} {}", `{"a": `, `"text"`} {
		_, err := settingsWithEnv([]byte(old), testToken)
		require.Error(t, err, old)
		assert.NotContains(t, err.Error(), testToken, "the error says the file, never the token")
	}
	_, err := settingsWithEnv([]byte(`{"env": "x"}`), testToken)
	assert.ErrorContains(t, err, "env is not an object")
}

// Claude Code's settings are settings.json in CLAUDE_CONFIG_DIR, else in .claude under the home.
func TestClaudeSettingsAt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	path, err := claudeSettingsAt()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".claude", "settings.json"), path)

	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "elsewhere"))
	path, err = claudeSettingsAt()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, "elsewhere", "settings.json"), path)
}

// The token goes into Claude Code's settings file, and the file ends the owner's alone. A file that
// cannot be read or is not strict JSON is an error naming the path, left as it stood; a link to the file
// stays a link.
func TestPutClaudeToken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "claude")
	path := filepath.Join(dir, "settings.json")

	// Nothing stands: the directory and the file are made.
	require.NoError(t, putClaudeToken(path, testToken))
	assert.Equal(t, "{\n  \"env\": {\n    \"CAPSA_TOKEN\": \""+testToken+"\"\n  }\n}\n", stubFile(t, path))
	assertOwnerOnly(t, path)

	// A file of the client's, readable by others: its other keys stand, and it ends the owner's alone.
	require.NoError(t, os.WriteFile(path, []byte("{\n  \"model\": \"opus\"\n}"), 0o644))
	require.NoError(t, putClaudeToken(path, testToken))
	assert.Equal(t, "{\n  \"model\": \"opus\",\n  \"env\": {\n    \"CAPSA_TOKEN\": \""+testToken+"\"\n  }\n}", stubFile(t, path))
	assertOwnerOnly(t, path)

	// Not strict JSON: said with the path as the file resolves — on Windows the long form of a short one
	// — and what the file is not, the file as it stood, nothing left beside it.
	require.NoError(t, os.WriteFile(path, []byte("{\n  // my own\n}"), 0o644))
	shown, err := filepath.EvalSymlinks(path)
	require.NoError(t, err)
	err = putClaudeToken(path, testToken)
	require.ErrorContains(t, err, shown+": not strict JSON: invalid character '/'")
	assert.Equal(t, "{\n  // my own\n}", stubFile(t, path))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "no temporary file is left")

	// A path that cannot be read as a file: the directory itself.
	require.Error(t, putClaudeToken(dir, testToken))

	if runtime.GOOS != "windows" {
		// Through a link: the file it names is written, and the link stands.
		link := filepath.Join(t.TempDir(), "settings.json")
		require.NoError(t, os.WriteFile(path, []byte("{\n  \"a\": 1\n}"), 0o644))
		require.NoError(t, os.Symlink(path, link))
		require.NoError(t, putClaudeToken(link, testToken))
		target, err := os.Readlink(link)
		require.NoError(t, err)
		assert.Equal(t, path, target)
		assert.Contains(t, stubFile(t, path), `"CAPSA_TOKEN": "`+testToken+`"`)
	}
}
