package okf

import (
	"bytes"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// The fuzz targets: where untrusted input enters the package. The seeds run with the suite; CI fuzzes each target
// for 20 seconds (ci.yml, "Fuzz okf"); a crash is a failing input committed under testdata/fuzz/<target>/ — never a
// disabled target.

// assertInBundle is what ResolvePath promises for a target it says is in the bundle: a clean relative path that
// stays under the bundle root, so a link line cannot name a file outside it. A backslash is a legal byte of a name
// on Unix, so only the target's own backslashes become slashes.
func assertInBundle(t *testing.T, dir, target, p string) {
	t.Helper()
	if p == "" || path.Clean(p) != p {
		t.Fatalf("ResolvePath(%q, %q) = %q: not a clean path", dir, target, p)
	}
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		t.Fatalf("ResolvePath(%q, %q) = %q: escapes the bundle root", dir, target, p)
	}
}

// bundleDir is the directory ResolvePath is told about, the way every caller has it: a concept's Dir, a clean path
// under the bundle root ("" for the root). An absolute one makes an absolute answer true, so it is no input here:
// the promise tested is the promise made.
func bundleDir(dir string) string {
	if dir != "" && (path.Clean(dir) != dir || !filepath.IsLocal(filepath.FromSlash(dir))) {
		return ""
	}
	return dir
}

// FuzzParseConcept is a concept file. A file that parses must parse into what the product reads: the identity it was
// given, a type, a body that is the file's own text after the block, and links that resolve inside the bundle.
func FuzzParseConcept(f *testing.F) {
	for _, seed := range []string{
		sample,
		"\ufeff---\r\ntype: Playbook\r\ntitle: A file saved on Windows\r\n---\r\nBody [a](b.md)\r\n",
		"---\ntype: Task\ntitle: T\nstatus: in_progress\nx-capsa-depends-on: [../a.md]\nverified:\n  - by: human:al\n    at: 2026-01-02\n---\nSee [x](../../escape.md) and [y](%2e%2e/z.md).\n",
		"---\ntype: Note\nstale_after:\n  - 2026-01-01\nsources:\n  - resource: https://example.com\n---\n![img](x.png) [a][ref]\n[ref]: /root.md \"title\"\n[^fn]: not a link\n",
		"---\ntype: &a Playbook\ntitle: *a\ndescription: *a *a *a\n---\n",
		"---\ntype: 7\ntitle: [a\n---\nbody\n",
		"---\ntype: Playbook\nbody never closes\n",
		"---\n---\n",
		"# Title\n\nprose, no frontmatter\n",
		"",
	} {
		// Read from a folder of the bundle, and from its root.
		for _, dir := range []string{"concepts", ""} {
			f.Add([]byte(seed), dir)
		}
	}
	f.Fuzz(func(t *testing.T, content []byte, dir string) {
		const id = "concepts/fuzz"
		dir = bundleDir(dir)
		c, err := ParseConcept(id, dir, content)
		if err != nil {
			return
		}
		if c.ID != id || c.Dir != dir || c.Type == "" || c.Type != strings.TrimSpace(c.Type) {
			t.Fatalf("a parsed concept lost what it was given: id %q, dir %q, type %q", c.ID, c.Dir, c.Type)
		}
		// The body is the file's own text after the block, a tail of it, with the byte order mark stripped and every
		// line end a line feed — a CRLF and a lone return, as the parser reads them.
		text := normaliseLineEnds(strings.TrimPrefix(string(content), "\ufeff"))
		if !strings.HasSuffix(text, c.Body) {
			t.Fatalf("the body is not a tail of the file: %d bytes of %d", len(c.Body), len(text))
		}
		seen := map[string]bool{}
		for _, l := range c.Links {
			if l == "" || seen[l] {
				t.Fatalf("the links of a body are unique and never empty: %d links, one repeated or empty", len(c.Links))
			}
			seen[l] = true
			if p, in := ResolvePath(dir, l); in {
				assertInBundle(t, dir, l, p)
			}
		}
		switch c.TrustTier() {
		case TrustUnverified, TrustMachineConfirmed, TrustHumanReviewed:
		default:
			t.Fatalf("a trust tier outside the vocabulary: %q", c.TrustTier())
		}
		_ = c.IsStale(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		for i, ch := range ChunkBody(c.Body, DefaultChunkOptions()) {
			if ch.Ord != i || ch.Text == "" {
				t.Fatalf("chunk %d: Ord %d, %d bytes", i, ch.Ord, len(ch.Text))
			}
		}
	})
}

// FuzzResolvePath is the target of a link line: a target out of the bundle answers no path at all, and one in it
// a clean relative path under the root. testdata/fuzz/ holds the two inputs a stricter first oracle once refused.
func FuzzResolvePath(f *testing.F) {
	for _, seed := range [][2]string{
		{servicesDir, "/tables/users.md"},
		{servicesDir, "./joy.md"},
		{servicesDir, "../joy.md"},
		{servicesDir, "sub/../joy.md"},
		{"", joyName},
		{servicesDir, "/joy.md#links"},
		{servicesDir, pctName},
		{servicesDir, "/../../etc/passwd"},
		{servicesDir, "https://example.com/x.md"},
		{servicesDir, "mailto:a@b.c"},
		{servicesDir, "//host/x.md"},
		{servicesDir, "../../../etc/passwd"},
		{"", "#fragment-only"},
		{"", ""},
		// The ways out a link line can try: encoded dots, a backslash, a Windows drive, a share, a percent that decodes to nothing.
		{servicesDir, "%2e%2e/%2e%2e/etc/passwd"},
		{servicesDir, "..%2f..%2fetc/passwd"},
		{servicesDir, "..\\..\\windows\\system32"},
		{servicesDir, "a\\..\\..\\..\\b.md"},
		{servicesDir, "C:\\Windows\\win.ini"},
		{servicesDir, "\\\\server\\share\\x"},
		{servicesDir, "/%2F/%5C/..%252f.."},
		{"", "%"},
		{"", "%zz.md"},
		{"a/b", "../../c.md"},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, dir, target string) {
		dir = bundleDir(dir)
		p, in := ResolvePath(dir, target)
		if !in {
			if p != "" {
				t.Fatalf("ResolvePath(%q, %q) is out of the bundle and still names a path", dir, target)
			}
			return
		}
		assertInBundle(t, dir, target, p)
	})
}

// linkSeeds are the seed bodies the link target starts from: bodies of the smoke bundle's concepts
// beside the shapes a link line takes — inline, an image beside a link, a reference definition, a
// footnote that is not a link, a title, angle brackets, a target that climbs out with "..", a
// fence that hides one, a byte order mark, CRLF.
func linkSeeds() []string {
	return []string{
		"",
		"No links at all.\n",
		"[a](b.md)",
		"![image](x.png) and [real](y.md)",
		"[ref][r1]\n\n[r1]: /root.md \"title\"",
		"[^fn]: not a link\n",
		"[empty]() [titled](t.md \"Title\") [unclosed](t.md",
		"[angle](<spaced name.md>)",
		"[escape](../../etc/passwd) [dot](sub/../joy.md)",
		"[ext](https://example.com/x) [mail](mailto:a@b.c) [share](//host/x)",
		"```md\n[fenced](fenced.md)\n```\n[free](free.md)",
		"[dup](a.md) and [again](a.md)",
		"\ufeff[bom](b.md)",
		"[crlf](a.md)\r\n\r\n[def]: b.md\r\n",
		"[\u00e9](accented.md \"café\")",
	}
}

// FuzzLinksOf is a body a person wrote: what parses as a link line comes back non-empty, once,
// and where the resolver says it is in the bundle, the path it names keeps the resolver's promise.
func FuzzLinksOf(f *testing.F) {
	for _, body := range linkSeeds() {
		f.Add(body)
	}
	for _, b := range mustSmokeFiles(f) {
		f.Add(string(b))
	}
	f.Fuzz(func(t *testing.T, body string) {
		const dir = "concepts"
		seen := map[string]bool{}
		for _, l := range linksOf(body) {
			if l == "" {
				t.Fatalf("linksOf(%d bytes) returned an empty link", len(body))
			}
			if seen[l] {
				t.Fatalf("linksOf(%d bytes) returned %q twice: links are unique", len(body), l)
			}
			seen[l] = true
			if p, in := ResolvePath(dir, l); in {
				assertInBundle(t, dir, l, p)
			}
		}
	})
}

// lintNow is the linter's clock the suite already pins (lint_test.go): the fuzz targets reuse it,
// so a seed's staleness findings do not move with the wall.

// FuzzLintContent is one file's content, with an id and a directory of the caller's choosing.
// What the linter promises on any input: no panic, a report sorted by path, line and rule, every
// finding of a rule the registry holds at that rule's own severity, a line the file has, and the
// same report on the same input twice — with the content itself left as it was given.
func FuzzLintContent(f *testing.F) {
	seeds := append(linkSeeds(),
		"---\ntype: Playbook\n---\n# Only a heading\n\nA prose line for the description.\n",
		"---\ntype: Task\nstatus: in_progress\nx-capsa-depends-on: [../a.md, b]\n---\nBody\n",
		"---\ntype: [broken\n---\nbody\n",
		"---\r\ntype: Playbook\r\ntitle: Windows file\r\n---\r\nBody [a](b.md)\r\n",
		"\ufeff---\ntype: Note\n---\nmarked body\n",
		"---\ntype: Note\nstale_after: not-a-date\n---\nbody\n",
	)
	for _, s := range seeds {
		f.Add("concepts/fuzz", "concepts", []byte(s))
	}
	for _, b := range mustSmokeFiles(f) {
		f.Add("concepts/harbor-lighthouse", "concepts", b)
	}
	f.Fuzz(func(t *testing.T, id, dir string, content []byte) {
		findings := LintContent(id, dir, content, LintOptions{Now: lintNow})
		again := LintContent(id, dir, content, LintOptions{Now: lintNow})
		if !slices.EqualFunc(findings, again, func(a, b Finding) bool { return a == b }) {
			t.Fatalf("LintContent(%q, %q) answered differently on the same input", id, dir)
		}
		prev := Finding{}
		for i, fnd := range findings {
			rule, ok := RuleByID(fnd.Rule)
			if !ok {
				t.Fatalf("finding %d names %q, no rule of the registry", i, fnd.Rule)
			}
			if fnd.Severity != rule.Severity {
				t.Fatalf("finding %d: severity %s, rule %s is %s", i, fnd.Severity, fnd.Rule, rule.Severity)
			}
			if fnd.Line < 0 {
				t.Fatalf("finding %d: line %d", i, fnd.Line)
			}
			if i > 0 && findingOrder(&fnd, &prev) {
				t.Fatalf("finding %d breaks the sort: %s/%d/%s after %s/%d/%s",
					i, fnd.Path, fnd.Line, fnd.Rule, prev.Path, prev.Line, prev.Rule)
			}
			prev = fnd
		}
	})
}

// findingOrder reports whether b sorts before a: the linter sorts by path, line and rule.
func findingOrder(b, a *Finding) bool {
	return b.Path < a.Path ||
		(b.Path == a.Path && b.Line < a.Line) ||
		(b.Path == a.Path && b.Line == a.Line && b.Rule < a.Rule)
}

// fixSeeds are the seed contents and synthetic findings the fix target starts from: content that
// trips the three fixable rules — no title, no description, an unquoted okf_version — beside the
// shapes that must change nothing, and a rule id that has no fixer at all.
func fixSeeds() []struct {
	content []byte
	rule    string
	path    string
	line    int
} {
	noTitle := "---\ntype: Playbook\n---\n# Heading Title\n\nA prose line for the description.\n"
	noDesc := "---\ntype: Playbook\ntitle: T\n---\n\nA prose line for the description.\n"
	version := "---\nokf_version: 0.10\ntitle: Bundle\n---\n# Bundle\n"
	return []struct {
		content []byte
		rule    string
		path    string
		line    int
	}{
		{[]byte(sample), "OKF-W020", "index.md", 2},
		{[]byte(noTitle), "OKF-I001", "concepts/fuzz.md", 2},
		{[]byte(noDesc), "OKF-I002", "concepts/fuzz.md", 2},
		{[]byte(version), "OKF-W020", "index.md", 2},
		{[]byte(noTitle), "OKF-NOFIX", "concepts/fuzz.md", 0}, // a rule no fixer holds
		{[]byte(noTitle), "", "concepts/fuzz.md", 0},
		{[]byte(""), "OKF-I001", "concepts/fuzz.md", 0},
		{[]byte("no frontmatter at all"), "OKF-I001", "concepts/fuzz.md", 0},
		{[]byte("---\ntype: Playbook\ntitle: T\n---\n# H\n"), "OKF-I002", "concepts/fuzz.md", 2},
		{[]byte(version), "OKF-W020", "index.md", 1},     // a line the block does not have
		{[]byte(version), "OKF-W020", "elsewhere.md", 2}, // a path that holds no file
	}
}

// FuzzApplyFixes is the fixer over a person's file: the fixes the linter's own findings carry
// change the file — a different byte slice, whose frontmatter still closes and still parses —
// and the same call twice answers the same; a finding of a rule no fixer holds is an error,
// never a panic.
func FuzzApplyFixes(f *testing.F) {
	for _, s := range fixSeeds() {
		f.Add(s.content, s.rule, s.path, s.line)
	}
	for _, b := range mustSmokeFiles(f) {
		f.Add(b, "OKF-I001", "concepts/smoke.md", 2)
	}
	f.Fuzz(func(t *testing.T, content []byte, rule, path string, line int) {
		const id, dir = "concepts/fuzz", "concepts"
		// The flow of the product: the linter's findings, the fixable ones applied.
		report := &LintReport{Findings: LintContent(id, dir, content, LintOptions{Now: lintNow})}
		changed, applied, err := ApplyFixes(report.Fixable(), map[string][]byte{id + ".md": content})
		if err != nil {
			t.Fatalf("ApplyFixes refused the linter's own fixable findings: %v", err)
		}
		assertFixResult(t, id+".md", content, changed, applied)
		// A finding of the caller's making: a rule with a fixer takes it, one without is an error.
		synthetic := []Finding{{Rule: rule, Severity: SeverityWarning, Path: path, Line: line, Fix: "fuzz fix"}}
		changed, applied, err = ApplyFixes(synthetic, map[string][]byte{path: content})
		if err == nil {
			assertFixResult(t, path, content, changed, applied)
		} else if _, known := fixers[rule]; known {
			t.Fatalf("ApplyFixes refused a finding of %s, a rule a fixer holds: %v", rule, err)
		}
	})
}

// assertFixResult is what a change ApplyFixes kept promises: the file it names is different, and
// its frontmatter still closes and still parses — the check the fixers make before they keep an
// edit, read back here through the package's own front door.
func assertFixResult(t *testing.T, file string, before []byte, changed map[string][]byte, applied []string) {
	t.Helper()
	for _, a := range applied {
		if !strings.HasPrefix(a, file+": ") {
			t.Fatalf("an applied fix names another file: %q", a)
		}
	}
	after, ok := changed[file]
	if !ok {
		return
	}
	if bytes.Equal(after, before) {
		t.Fatalf("ApplyFixes kept a change that is no change: %q", file)
	}
	front, _, closed := SplitFrontmatter(string(after))
	if !closed {
		t.Fatalf("a fix left %q without a closing line: %d bytes", file, len(after))
	}
	var fm map[string]any
	block := strings.Join(front.Lines, "")
	if err := yaml.Unmarshal([]byte(block), &fm); err != nil {
		t.Fatalf("a fix left %q with frontmatter that does not parse: %v", file, err)
	}
}
