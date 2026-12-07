package okf

import (
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fuzz targets — where untrusted input enters the package: a bundle a
// user imports, and a public package other projects call. The seeds run with
// the suite on every `go test`; CI fuzzes each target for 20 seconds (ci.yml,
// "Fuzz okf"). A crash is a failing input committed under
// testdata/fuzz/<target>/ — never a disabled target.

// assertInBundle is what ResolvePath promises for a target it says is in the
// bundle (okf.go): a clean relative path that stays under the bundle root,
// where a consumer may join it to the root and read. Anything else would let
// a link line name a file outside the bundle. (A backslash is a legal byte
// of a name on Unix, so only the target's own backslashes become slashes.)
func assertInBundle(t *testing.T, dir, target, p string) {
	t.Helper()
	if p == "" || path.Clean(p) != p {
		t.Fatalf("ResolvePath(%q, %q) = %q: not a clean path", dir, target, p)
	}
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		t.Fatalf("ResolvePath(%q, %q) = %q: escapes the bundle root", dir, target, p)
	}
}

// bundleDir is the directory ResolvePath is told about, the way every caller
// of the product has it: a concept's Dir, a clean path under the bundle root
// ("" for the root). A directory that is not one — absolute, or one that
// leaves the bundle — is no input the product has, and an absolute one makes
// an absolute answer (no bundle path) a true one: the target reads it from
// the root instead, so the promise tested is the promise made.
func bundleDir(dir string) string {
	if dir != "" && (path.Clean(dir) != dir || !filepath.IsLocal(filepath.FromSlash(dir))) {
		return ""
	}
	return dir
}

// FuzzParseConcept is a concept file: the frontmatter block and its YAML,
// the body and the links in it, the chunker over the body, and every link
// resolved from the file's directory. A file that parses must parse into
// what the product reads: the identity it was given, a type, a body that is
// the file's own text after the block, and links that resolve inside the
// bundle to a path that cannot leave it.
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
		// The body is the file's own text after the block — a tail of it,
		// with the byte order mark and the CRLF line ends normalised.
		text := strings.ReplaceAll(strings.TrimPrefix(string(content), "\ufeff"), "\r\n", "\n")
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

// FuzzResolvePath is the target of a link line — the text a link names, as
// the file's directory sees it. The contract (okf.go): the bundle root is
// never left. testdata/fuzz/ holds the two inputs a stricter first oracle
// cried wolf on — a directory named with a backslash, and an absolute one. A target out of the bundle answers no path at all, and one in
// it answers a clean relative path under the root.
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
		// The ways out a link line can try: encoded dots, a backslash, a
		// Windows drive, a share, a percent that decodes to nothing.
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
