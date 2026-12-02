package okf

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixFiles lays out a bundle, lints it and applies what can be fixed: the
// report, the changed files and what was applied.
func fixFiles(t *testing.T, files map[string]string) (rep *LintReport, changed map[string][]byte, applied []string) {
	t.Helper()
	root := writeBundle(t, files)
	onDisk := readTree(t, root)
	b, err := ScanBundleWith(root, ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err = LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	changed, applied, err = ApplyFixes(rep.Fixable(), onDisk)
	require.NoError(t, err)
	for p := range changed {
		assert.Equal(t, onDisk[p], readTree(t, root)[p], "%s: the directory is not written", p)
	}
	return rep, changed, applied
}

// readTree reads a directory into path → content.
func readTree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	require.NoError(t, filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = raw
		return nil
	}))
	return files
}

// Every fix is a line edit: a key inserted after `type:` (after `title:`
// for a description), or the value of an empty key set in place. Unknown
// keys, the order of the other lines, the body and the line endings are
// kept byte for byte.
func TestApplyFixes(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		out     string
		applied []string
	}{
		{name: "title from the heading, description from the prose",
			in:      "---\ntype: Playbook\nx-acme-owner: team-a\nstatus: draft\n---\n# Deploy `the` thing: runbook\n\nRun the playbook [x](y.md) first.\n\n```bash\nls\n```\n",
			out:     "---\ntype: Playbook\ntitle: \"Deploy `the` thing: runbook\"\ndescription: Run the playbook [x](y.md) first.\nx-acme-owner: team-a\nstatus: draft\n---\n# Deploy `the` thing: runbook\n\nRun the playbook [x](y.md) first.\n\n```bash\nls\n```\n",
			applied: []string{"a.md: add title from the first heading", "a.md: add description from the first prose line"}},
		{name: "title from the filename when there is no heading",
			in:      "---\ntype: Note\n---\nJust text.\n",
			out:     "---\ntype: Note\ntitle: a\ndescription: Just text.\n---\nJust text.\n",
			applied: []string{"a.md: add title from the filename", "a.md: add description from the first prose line"}},
		{name: "an empty title and an empty description are set in place",
			in:      "---\ntype: Note\ntitle:\ndescription: \"\"\nx: 1\n---\n# H\n\nProse.\n",
			out:     "---\ntype: Note\ntitle: H\ndescription: Prose.\nx: 1\n---\n# H\n\nProse.\n",
			applied: []string{"a.md: add title from the first heading", "a.md: add description from the first prose line"}},
		{name: "a description goes after the title",
			in:      "---\ntype: Note\ntitle: T\n---\n# T\n\nProse.\n",
			out:     "---\ntype: Note\ntitle: T\ndescription: Prose.\n---\n# T\n\nProse.\n",
			applied: []string{"a.md: add description from the first prose line"}},
		{name: "CRLF line endings are kept",
			in:      "---\r\ntype: Note\r\n---\r\n# T\r\n\r\nProse.\r\n",
			out:     "---\r\ntype: Note\r\ntitle: T\r\ndescription: Prose.\r\n---\r\n# T\r\n\r\nProse.\r\n",
			applied: []string{"a.md: add title from the first heading", "a.md: add description from the first prose line"}},
		{name: "a byte order mark is kept",
			in:      "\ufeff---\ntype: Note\n---\n# T\n\nProse.\n",
			out:     "\ufeff---\ntype: Note\ntitle: T\ndescription: Prose.\n---\n# T\n\nProse.\n",
			applied: []string{"a.md: add title from the first heading", "a.md: add description from the first prose line"}},
		{name: "no final newline",
			in:      "---\ntype: Note\n---\n# T\n\nProse.",
			out:     "---\ntype: Note\ntitle: T\ndescription: Prose.\n---\n# T\n\nProse.",
			applied: []string{"a.md: add title from the first heading", "a.md: add description from the first prose line"}},
		{name: "after a block scalar of the anchor",
			in:      "---\ntype: Note\ntitle: |\n  A title\n---\n# T\n\nProse.\n",
			out:     "---\ntype: Note\ntitle: |\n  A title\ndescription: Prose.\n---\n# T\n\nProse.\n",
			applied: []string{"a.md: add description from the first prose line"}},
		{name: "a value that reads as a number is quoted",
			in:      "---\ntype: Note\n---\n# 2026 in review\n\nGrew 1.5 percent more.\n",
			out:     "---\ntype: Note\ntitle: \"2026 in review\"\ndescription: Grew 1.5 percent more.\n---\n# 2026 in review\n\nGrew 1.5 percent more.\n",
			applied: []string{"a.md: add title from the first heading", "a.md: add description from the first prose line"}},
		{name: "nothing to fix",
			in:  concept(cleanFM, "# Deploy\n\nRun the playbook.\n"),
			out: concept(cleanFM, "# Deploy\n\nRun the playbook.\n")},
		{name: "a frontmatter the editor must not touch",
			in:  "{type: Note}\n---\n# T\n\nProse.\n",
			out: "{type: Note}\n---\n# T\n\nProse.\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, changed, applied := fixFiles(t, map[string]string{"a.md": tc.in})
			assert.Equal(t, tc.applied, applied)
			if tc.out == tc.in {
				assert.Empty(t, changed, "nothing changed")
				return
			}
			assert.Equal(t, map[string][]byte{"a.md": []byte(tc.out)}, changed)
		})
	}
}

// The root index is fixed too: its version is quoted as written.
func TestApplyFixesVersion(t *testing.T) {
	rep, changed, applied := fixFiles(t, map[string]string{
		"index.md": "---\nokf_version: 0.10 # when\n---\n# KB\n",
		"c.md":     concept(cleanFM, "# Deploy\n\nRun.\n"),
	})
	assert.Equal(t, []string{"index.md: quote okf_version"}, applied)
	assert.Equal(t, "---\nokf_version: \"0.10\" # when\n---\n# KB\n", string(changed["index.md"]))
	assert.Equal(t, "index.md", repFind(rep, "OKF-W020").Path)

	_, changed, applied = fixFiles(t, map[string]string{"index.md": "---\nokf_version: \"0.10\"\n---\n# KB\n", "c.md": concept(cleanFM, "# T\n")})
	assert.Empty(t, applied)
	assert.Empty(t, changed, "a quoted version is left alone, whatever it says")
}

func repFind(rep *LintReport, id string) Finding {
	for _, f := range rep.Findings {
		if f.Rule == id {
			return f
		}
	}
	return Finding{}
}

// Each fix is idempotent: a fixed file lints to no fixable finding, and
// fixing it again changes nothing.
func TestFixIdempotent(t *testing.T) {
	files := map[string]string{
		"index.md": "---\nokf_version: 0.3\n---\n# KB\n- [a](a.md)\n",
		"a.md":     "---\ntype: Note\nx-keep: me\n---\n# A: title\n\nProse with [link](b.md) and `code`.\n",
		"b.md":     "---\r\ntype: Note\r\n---\r\n# Use when: testing\r\n\r\nRun the tests.\r\n",
	}
	root := writeBundle(t, files)
	before := readTree(t, root)
	b, err := ScanBundleWith(root, ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	rep, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	changed, applied, err := ApplyFixes(rep.Fixable(), before)
	require.NoError(t, err)
	require.Len(t, changed, 3)
	require.Len(t, applied, 5)
	for p := range changed {
		assert.Equal(t, before[p], readTree(t, root)[p], "%s: ApplyFixes writes nothing and does not touch files", p)
	}

	// The fixed files lint to nothing fixable, and the same findings applied
	// again change nothing.
	fixed := writeBundle(t, map[string]string{})
	for p, c := range changed {
		require.NoError(t, os.WriteFile(filepath.Join(fixed, filepath.FromSlash(p)), c, 0o644))
	}
	b, err = ScanBundleWith(fixed, ScanBundleOptions{Lenient: true})
	require.NoError(t, err)
	again, err := LintBundle(b, LintOptions{Now: lintNow})
	require.NoError(t, err)
	assert.Empty(t, again.Fixable(), "nothing left to fix")
	assert.Zero(t, again.Errors)
	assert.Equal(t, []string{"a.md:1:OKF-I003", "b.md:1:OKF-I003", "b.md:1:OKF-I010", "index.md:0:OKF-I008", "index.md:5:OKF-I009"},
		keysOf(again), "only what no fixer repairs is left: no generated, CRLF, the index")
	once, applied2, err := ApplyFixes(rep.Fixable(), changed)
	require.NoError(t, err)
	assert.Empty(t, once)
	assert.Empty(t, applied2)

	// The second pass produced no new finding of any kind: the fixes repair
	// and do not introduce.
	var introduced []string
	for _, k := range keysOf(again) {
		if !slices.Contains(keysOf(rep), k) {
			introduced = append(introduced, k)
		}
	}
	assert.Empty(t, introduced)

	// The body of each concept is byte for byte what it was.
	for p, c := range changed {
		body := func(s []byte) []byte {
			i := bytes.Index(s, []byte("\n---\n"))
			if j := bytes.Index(s, []byte("\n---\r\n")); j >= 0 && (i < 0 || j < i) {
				return s[j+len("\n---\r\n"):]
			}
			return s[i+len("\n---\n"):]
		}
		assert.True(t, bytes.Equal(body(before[p]), body(c)), "%s: the body is untouched", p)
	}
	assert.Contains(t, string(changed["a.md"]), "x-keep: me\n", "the unknown key survives")
	assert.Equal(t, "---\r\ntype: Note\r\ntitle: \"Use when: testing\"\r\ndescription: Run the tests.\r\n---\r\n# Use when: testing\r\n\r\nRun the tests.\r\n", string(changed["b.md"]), "CRLF throughout, the block scalar untouched")
}

// What cannot be fixed is refused, not forced.
func TestFixRefuses(t *testing.T) {
	files := map[string][]byte{"a.md": []byte(concept("type: x\n", "# T\n\nP.\n"))}
	_, _, err := ApplyFixes([]Finding{{Rule: "OKF-I001", Path: "nope.md", Fix: "x"}}, files)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nope.md")
	_, _, err = ApplyFixes([]Finding{{Rule: "OKF-W006", Path: "a.md", Fix: "make it up"}}, files)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "OKF-W006")
	_, _, err = ApplyFixes([]Finding{{Rule: "OKF-I001", Path: "a.md", Line: 99, Fix: "x"}}, files)
	require.NoError(t, err)

	// A finding without a fix is skipped, and a fix that is not possible
	// changes nothing instead of inventing a value.
	changed, applied, err := ApplyFixes([]Finding{
		{Rule: "OKF-W006", Path: "a.md"},
		{Rule: "OKF-I002", Path: "b.md", Fix: fixDescription}, // no prose to take it from
	}, map[string][]byte{"b.md": []byte(concept("type: x\ntitle: T\n", "# T\n\n| a |\n|---|\n"))})
	require.NoError(t, err)
	assert.Empty(t, changed)
	assert.Empty(t, applied)
}

// FixContent is the stored form: one file, and the fixes as descriptions.
func TestFixContent(t *testing.T) {
	in := []byte("---\ntype: x\n---\n# Heading\n\nProse.\n")
	fixed, applied, err := FixContent("concepts/a", "concepts", in, LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{fixTitleFromHeading, fixDescription}, applied)
	assert.Equal(t, "---\ntype: x\ntitle: Heading\ndescription: Prose.\n---\n# Heading\n\nProse.\n", string(fixed))

	again, applied2, err := FixContent("concepts/a", "concepts", fixed, LintOptions{})
	require.NoError(t, err)
	assert.Equal(t, fixed, again)
	assert.Empty(t, applied2, "fixing twice changes nothing")

	same, applied3, err := FixContent("a", "", []byte(concept(cleanFM, "# T\n")), LintOptions{Now: time.Now()})
	require.NoError(t, err)
	assert.Empty(t, applied3)
	assert.Equal(t, concept(cleanFM, "# T\n"), string(same))

	same, applied4, err := FixContent("readme", "", []byte("# Readme\n"), LintOptions{})
	require.NoError(t, err)
	assert.Empty(t, applied4)
	assert.Equal(t, "# Readme\n", string(same), "a file that is not a concept is left as it is")
}

func TestYamlScalar(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Deploy a split service", "Deploy a split service"},
		{"Деплой split сервиса", "Деплой split сервиса"},
		{"host: port", `"host: port"`},
		{"2026", `"2026"`},
		{".5", `".5"`},
		{"true", `"true"`},
		{"- item", `"- item"`},
		{"# comment", `"# comment"`},
		{"a # b", `"a # b"`},
		{"", `""`},
		{"trailing ", `"trailing "`},
		{"x:", `"x:"`},
		{"it's", "it's"},
		{"a,b", "a,b"},
		{"Café", "Café"},
	} {
		assert.Equal(t, tc.want, yamlScalar(tc.in), "%q", tc.in)
	}
}
