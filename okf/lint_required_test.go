package okf

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runFM is cleanFM under the type Run: the type the manifest of these bundles names.
var runFM = strings.Replace(cleanFM, "type: Playbook", "type: Run", 1)

// requiredIndex is baseBundle's root index.md with a manifest that states required: the value of x-capsa-required.
func requiredIndex(required string) string {
	return string(index("okf_version: \"0.3\"\n" + ManifestRequiredKey + ": " + required + "\n"))
}

// requiredKeys lists CAPSA-W012's findings as "path:line", in report order.
func requiredKeys(rep *LintReport) []string {
	var out []string
	for _, f := range rep.Findings {
		if f.Rule == "CAPSA-W012" {
			out = append(out, f.Path+":"+strconv.Itoa(f.Line))
		}
	}
	return out
}

// CAPSA-W012 over a directory: the scan reads the key out of the root index.md. The finding is on the line of
// `type`, one a field a concept lacks; a field present with an empty value is present, and so is one a YAML merge
// key brings — presence is what the frontmatter decodes to, as a consumer reads it — and a type the bundle has no
// concept of is no finding. The rule is a warning and offers no fix.
func TestLintTypeFieldMissing(t *testing.T) {
	cases := []struct {
		name     string
		required string // the value of x-capsa-required; "" — the bundle has no key
		fm       string // the frontmatter of c.md
		want     []string
	}{
		{name: "a concept missing one of two required fields", required: "{ Run: [owner, service] }",
			fm: runFM + "owner: alice\n", want: []string{"c.md:2"}},
		{name: "a concept missing both", required: "{ Run: [owner, service] }", fm: runFM, want: []string{"c.md:2", "c.md:2"}},
		{name: "every required field present", required: "{ Run: [owner, service] }",
			fm: runFM + "owner: alice\nservice: billing\n"},
		{name: "a field present with an empty value", required: "{ Run: [owner, service] }",
			fm: runFM + "owner:\nservice: \"\"\n"},
		{name: "a field present with a null value", required: "{ Run: [owner, service] }",
			fm: runFM + "owner: null\nservice: billing\n"},
		{name: "a field a YAML merge key brings", required: "{ Run: [owner, service] }",
			fm: runFM + "x-defaults: &defaults { owner: null }\n<<: *defaults\nservice: billing\n"},
		{name: "a merge key whose anchor lacks the field", required: "{ Run: [owner] }",
			fm:   runFM + "x-defaults: &defaults { service: billing }\n<<: *defaults\n",
			want: []string{"c.md:2"}},
		{name: "a type the manifest does not name", required: "{ Run: [owner] }", fm: cleanFM},
		{name: "a bundle with no manifest key", fm: runFM},
		{name: "a type the bundle has no concept of", required: "{ Nothing: [owner], Run: [owner] }",
			fm: runFM + "owner: alice\n"},
		{name: "a field the list names twice is one finding", required: "{ Run: [owner, owner] }",
			fm: runFM, want: []string{"c.md:2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := baseBundle()
			if tc.required != "" {
				files[indexName] = requiredIndex(tc.required)
			}
			files[cName] = concept(tc.fm, "# Deploy\n\nRun the playbook.\n")
			rep := lintFiles(t, files, LintOptions{Now: lintNow})
			assert.Equal(t, tc.want, requiredKeys(rep))
			assert.Zero(t, rep.Errors, "the rule is never an error")
			for _, f := range rep.Findings {
				if f.Rule == "CAPSA-W012" {
					assert.Equal(t, SeverityWarning, f.Severity)
					assert.Empty(t, f.Fix, "--fix offers nothing")
				}
			}
		})
	}
}

// The finding names the type and the field, and never a value of the frontmatter.
func TestLintTypeFieldMissingNamesNoValue(t *testing.T) {
	files := baseBundle()
	files[indexName] = requiredIndex("{ Run: [owner, service] }")
	files[cName] = concept(runFM+"owner: quiet-wolf-73\n", "# Deploy\n\nRun the playbook.\n")
	rep := lintFiles(t, files, LintOptions{Now: lintNow})
	assert.Equal(t, []string{"c.md:2"}, requiredKeys(rep))
	require.Len(t, rep.Fixable(), 0)
	for _, f := range rep.Findings {
		if f.Rule == "CAPSA-W012" {
			assert.Contains(t, f.Message, "Run")
			assert.Contains(t, f.Message, "service")
			assert.NotContains(t, f.Message, "quiet-wolf-73")
		}
	}
}

// The rule needs the bundle's manifest: the check before a memory_store — one file, no bundle — never reports it.
func TestLintContentRequiresNoField(t *testing.T) {
	got := LintContent("c", "", []byte(concept(runFM+"owner: alice\n", "# Deploy\n\nRun the playbook.\n")), LintOptions{Now: lintNow})
	assert.NotEmpty(t, got, "the file is linted all the same")
	for _, f := range got {
		assert.NotEqual(t, "CAPSA-W012", f.Rule)
	}
}

// The stored door: the manifest the bundle's settings keep is the one the lint checks. A bundle built in memory
// has no root index.md, so the key comes from nowhere else.
func TestLintStoredBundleRequiresFields(t *testing.T) {
	parse := func(p, fm, body string) *Concept {
		t.Helper()
		c, err := ParseConcept(p, "", []byte(concept(fm, body)))
		require.NoError(t, err)
		return c
	}
	a := parse("a", runFM, "# A\n\nSee [b](/b.md).\n")
	b := parse("b", runFM+"owner: ops\nservice: billing\n", "# B\n\nSee [a](/a.md).\n")

	rep, err := LintBundle(&Bundle{Version: "0.3", Concepts: []*Concept{a, b},
		Manifest: Manifest{Required: map[string][]string{"Run": {"owner", "service"}}}}, LintOptions{Now: lintNow})
	require.NoError(t, err)
	assert.Equal(t, []string{"a.md:2", "a.md:2"}, requiredKeys(rep), "a lacks both, b carries both; the line is that of `type`")
	assert.Zero(t, rep.Errors)

	rep, err = LintBundle(&Bundle{Version: "0.3", Concepts: []*Concept{a, b}}, LintOptions{Now: lintNow})
	require.NoError(t, err)
	assert.Empty(t, requiredKeys(rep), "a manifest stored without the key is the default")
}
