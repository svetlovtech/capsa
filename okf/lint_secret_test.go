package okf

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixtures below are invented: a pattern's shape and nothing more. A
// tail is four symbols over and over — no scanner reads it as a key — and a
// prefix is joined to its tail at run time, so that this file holds no key's
// shape whole.
const (
	fakeTail         = "A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
	fakeHex64        = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	secretKindKey    = "an API key"
	secretKindPEM    = "a private key"
	secretKindJWT    = "a signed token (a JWT)"
	secretKindAssign = "a secret assigned to a name"
)

// secretLines are the lines that look like a secret, a kind each: the
// vendors' prefixes, a private key's block, a JWT, an assignment.
func secretLines() map[string]string {
	return map[string]string{
		"-----BEGIN " + "PRIVATE KEY-----":                              secretKindPEM,
		"-----BEGIN " + "ENCRYPTED PRIVATE KEY-----":                    secretKindPEM,
		"ey" + "J" + fakeTail + ".ey" + "J" + fakeTail + "." + fakeTail: secretKindJWT,
		"sk-or-v1-" + fakeHex64:                                         secretKindKey,
		"AIza" + strings.Repeat("A1b2", 8) + "A1b":                      secretKindKey,
		"AKIA" + strings.Repeat("AB12", 4):                              secretKindKey,
		"ASIA" + strings.Repeat("AB12", 4):                              secretKindKey,
		"xoxb-111-222-333-" + strings.Repeat("ab12", 4):                 secretKindKey,
		"xapp-1-" + fakeTail:                                            secretKindKey,
		"sk-ant-api01-" + fakeTail:                                      secretKindKey,
		"sk-ant-admin01-" + fakeTail:                                    secretKindKey,
		"ghp_" + fakeTail:                                               secretKindKey,
		"github_pat_" + fakeTail:                                        secretKindKey,
		"gho_" + fakeTail:                                               secretKindKey,
		"glpat-" + fakeTail:                                             secretKindKey,
		"gloas-" + fakeTail:                                             secretKindKey,
		"hf_" + fakeTail:                                                secretKindKey,
		"sk-proj-" + fakeTail:                                           secretKindKey,
		"password: " + fakeTail:                                         secretKindAssign,
		"export API_KEY=" + fakeTail:                                    secretKindAssign,
		`"client_secret": "` + fakeTail + `"`:                           secretKindAssign,
		"aws_secret_access_key: " + strings.Repeat("ab12", 10):          secretKindAssign,
	}
}

// secretFindingsOf lints content and lists the rule's findings as
// "line:kind".
func secretFindingsOf(t *testing.T, content []byte) []string {
	t.Helper()
	var out []string
	for _, f := range LintContent("s", "", content, LintOptions{}) {
		if f.Rule == RuleSecret {
			out = append(out, strconv.Itoa(f.Line)+":"+SecretKind(&f))
		}
	}
	return out
}

// Every kind fires on its line — in the frontmatter, in the body and in a
// fenced block alike — as a warning that offers no fix.
func TestSecretRuleNamesEachKind(t *testing.T) {
	for line, kind := range secretLines() {
		body := "# Keys\n\n" + line + "\n\n```sh\n" + line + "\n```\n"
		content := "---\ntype: Note\nx-example: '" + line + "'\n---\n" + body
		assert.Equal(t, []string{"3:" + kind, "7:" + kind, "10:" + kind}, secretFindingsOf(t, []byte(content)), kind)
		rep, err := LintBundle(mustScan(t, map[string]string{"a.md": content}), LintOptions{})
		require.NoError(t, err)
		var mine []Finding
		for _, f := range rep.Findings {
			if f.Rule == RuleSecret {
				mine = append(mine, f)
			}
		}
		require.Len(t, mine, 3, kind)
		for _, f := range mine {
			assert.Equal(t, Finding{Rule: RuleSecret, Severity: SeverityWarning, Path: "a.md", Line: f.Line, Message: secretMessage(kind)}, f, "no fix, and the message is the kind's")
		}
	}
}

// mustScan lays one file out and scans it.
func mustScan(t *testing.T, files map[string]string) *Bundle {
	t.Helper()
	b, err := ScanBundleWith(writeBundle(t, files), ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	return b
}

// A placeholder, a short value, a sentence with the word token, a hash-like
// identifier in a link: none is a finding.
func TestSecretRuleIsSilentOn(t *testing.T) {
	for _, line := range []string{
		"api_key: <your-key-here>",
		"api_key: YOUR_API_KEY_0123456789Abcdefgh",
		"password: " + "ReplaceMe" + "BeforeYouShip0123456789",
		"token: xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
		"password: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		"AKIAIOSFODNN7EXAMPLE",
		"password: A1b2A1b2",
		"sk-ant-A1b2A1b2",
		"The token is sent in the Authorization header, and api_key names the setting in the environment file.",
		"See [the run](https://example.org/o/r/commit/0123456789abcdef0123456789abcdef01234567) for the build.",
		"[the digest](digests/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.md)",
		"sk-this-is-a-plain-lowercase-slug",
		"tokenizer_max_length: 200000",
		"token_endpoint: https://auth.example.com/token",
	} {
		assert.Nil(t, secretFindingsOf(t, []byte(concept(cleanFM, "# T\n\n"+line+"\n"))), line)
	}
}

// The finding names the line and the kind, and never the value; SecretsOf
// carries the same three and nothing else; SecretKind knows no other rule.
func TestSecretFindingCarriesNoValue(t *testing.T) {
	line := "ghp_" + fakeTail
	rep, err := LintBundle(mustScan(t, map[string]string{"a.md": concept(cleanFM, "# T\n\n"+line+"\n")}), LintOptions{})
	require.NoError(t, err)
	got := SecretsOf(rep)
	require.Len(t, got, 1)
	assert.Equal(t, SecretFinding{Path: "a.md", Line: 11, Kind: secretKindKey}, got[0])
	for _, f := range rep.Findings {
		assert.NotContains(t, f.Message, fakeTail)
		assert.NotContains(t, f.Message, "ghp_")
	}
	assert.Equal(t, secretMessage(secretKindKey), rep.Findings[len(rep.Findings)-1].Message)
	assert.Equal(t, "", SecretKind(&Finding{Rule: ruleW006, Message: secretMessage(secretKindKey)}), "another rule's finding")
	assert.Equal(t, "", SecretKind(&Finding{Rule: RuleSecret, Message: "made up"}), "a message that names no kind")
	assert.Nil(t, SecretsOf(nil))
	assert.Nil(t, SecretsOf(&LintReport{}))
}

// The rule needs no neighbours: LintContent, the check before a memory_put,
// names the line too.
func TestSecretRuleRunsOnLintContent(t *testing.T) {
	assert.Equal(t, []string{"6:" + secretKindAssign}, secretFindingsOf(t, []byte(concept("type: Note\n", "# T\n\npassword: "+fakeTail+"\n"))))
}

// The repository's own documents and test data trip nothing: the
// maintainers' bundle imports without the flag. A wrapped document stands in
// for a file that carries no type.
func TestRepositoryTripsNoSecret(t *testing.T) {
	root := ".."
	var paths []string
	for _, p := range []string{"README.md", "AGENTS.md", "SECURITY.md", "CONTRIBUTING.md"} {
		paths = append(paths, filepath.Join(root, p))
	}
	for _, dir := range []string{"docs", "skills", "testdata"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".md") {
				paths = append(paths, p)
			}
			return err
		}))
	}
	require.Greater(t, len(paths), 20, "the walk found the tree")
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		require.NoError(t, err)
		got := secretFindingsOf(t, append([]byte("---\ntype: Document\n---\n"), raw...))
		if assert.Empty(t, got, "%s", filepath.ToSlash(strings.TrimPrefix(p, root+"/"))) {
			continue
		}
		for _, g := range got {
			t.Logf("%s:%s", filepath.ToSlash(strings.TrimPrefix(p, root+"/")), g)
		}
	}
}

// A file whose frontmatter block never closes is scanned all the same —
// `--wrap` stores it as it is — and the block's own finding stands beside the
// rule's.
func TestSecretRuleScansAFileWhoseBlockNeverCloses(t *testing.T) {
	raw := []byte("---\ntype: Note\ntitle: Never closes\n\n# The block\n\nThe key is ghp_" + fakeTail + ".\n")
	assert.Equal(t, []string{"7:" + secretKindKey}, secretFindingsOf(t, raw))
	var e001 bool
	for _, f := range LintContent("s", "", raw, LintOptions{}) {
		e001 = e001 || f.Rule == "OKF-E001"
	}
	assert.True(t, e001, "the block's own finding stands")
}

// SecretsIn names what the rule finds in bytes an import is about to store —
// the path, the line and the kind — and nothing when there is none.
func TestSecretsIn(t *testing.T) {
	raw := []byte("# T\n\npassword: " + fakeTail + "\n")
	assert.Equal(t, []SecretFinding{{Path: "b.md", Line: 3, Kind: secretKindAssign}}, SecretsIn("b", raw))
	assert.Nil(t, SecretsIn("b", []byte("# T\n\nNothing to find here.\n")))
	assert.Nil(t, SecretsIn("b", nil))
}

// A Slack bot token carries two numbers before its secret and a user token's
// three, and the secret is alphanumeric — the page's hexadecimal example is
// the third here.
func TestSecretRuleNamesBothShapesOfASlackToken(t *testing.T) {
	for line, want := range map[string]string{
		"xoxb-" + strings.Repeat("12", 6) + "-" + strings.Repeat("34", 6) + "-" + fakeTail: secretKindKey,
		"xoxp-111-222-333-" + fakeTail:                   secretKindKey,
		"xoxp-111-222-333-" + strings.Repeat("ab12", 10): secretKindKey,
		"xoxp-111-222-333-444":                           "",
	} {
		assert.Equal(t, want, secretAt(line), line)
	}
}

// A placeholder before a key on the same line hides nothing, and a key that
// starts right after another ends is found: every match of a search is read.
func TestSecretRuleReadsEveryMatchOfALine(t *testing.T) {
	key, example := "AKIA"+strings.Repeat("AB12", 4), "AKIAIOSFODNN7EXAMPLE"
	assert.Equal(t, secretKindKey, secretAt(example+" "+key), "the documented example, then a key")
	assert.Equal(t, secretKindKey, secretAt(key+" "+example), "a key, then the documented example")
	assert.Equal(t, "", secretAt(example+" "+example), "two placeholders are none")
	assert.Equal(t, secretKindAssign, secretAt("password: xxxxxxxxxxxxxxxxxxxxxxxx; password: "+fakeTail))
	assert.Equal(t, secretKindKey, secretAt("ghp_"+"xxxxxxxxxxxxxxxxxxxxxxxxxxxx"+" ghp_"+fakeTail), "a placeholder, then a key")
	assert.Equal(t, secretKindKey, secretAt("ghp_"+fakeTail+" ghp_"+"xxxxxxxxxxxxxxxxxxxxxxxxxxxx"), "a key, then a placeholder")
}

// index.md and log.md are scanned too: the import stores the root index's
// description, and the gate reads the lint's findings.
func TestSecretRuleScansTheReservedFiles(t *testing.T) {
	line := "ghp_" + fakeTail
	b := mustScan(t, map[string]string{
		indexName: "---\nokf_version: \"0.3\"\ndescription: The notes; the key is " + line + "\n---\n# Notes\n",
		"a.md":    concept(cleanFM, "# A\n\nText.\n"),
	})
	rep, err := LintBundle(b, LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, []SecretFinding{{Path: indexName, Line: 3, Kind: secretKindKey}}, SecretsOf(rep))

	b = mustScan(t, map[string]string{
		"log.md": "# Log\n\n- shipped with xoxb-1-2-" + fakeTail + "\n",
		"a.md":   concept(cleanFM, "# A\n\nText.\n"),
	})
	rep, err = LintBundle(b, LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, []SecretFinding{{Path: "log.md", Line: 3, Kind: secretKindKey}}, SecretsOf(rep))
}
