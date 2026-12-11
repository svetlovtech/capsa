package okf

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// chunkFuzzSeeds are the seed bodies the chunker target starts from: the shapes a person's text
// takes — an empty body, a byte order mark, CRLF line ends, UTF-8 cut inside a rune, a fence that
// never closes, a heading at the bound the suite pins, a link that climbs out of the bundle, an
// oversized line. The smoke bundle's three concepts are added beside them by the target itself.
func chunkFuzzSeeds() []string {
	seeds := []string{
		"",
		"\ufeff# Заголовок\n\nПервый абзац.\n",
		"# H\r\n\r\nPara one.\r\n\r\n## Sub\r\n\r\nPara two.\r\n",
		"x\n" + string([]byte("あいうえお")[:4]), // four bytes of UTF-8, the fourth inside a rune
		"# Title\n\n```bash\n# not a heading\n" + strings.Repeat("x", 3000) + "\n",
		"# T\n\n~~~\n## not heading\nmore",                 // a fence that never closes
		"# " + strings.Repeat("t", queryRunes) + "\n\nx\n", // a heading at the bound the suite pins
		"# Doc\n\nSee [escape](../../etc/passwd) and [ok](a.md).\n",
		"# T\n\n" + strings.Repeat("ы", 2500) + "\n", // an oversized line, no spaces in it
		strings.Repeat("# S\n\ntext\n\n", 200),
		"prose, no heading at all\n",
		"---\ntype: Playbook\ntitle: T\n---\n# After frontmatter\n\nBody.\n",
	}
	return seeds
}

// mustSmokeFiles reads the smoke bundle's three concepts, relative to this package's directory.
func mustSmokeFiles(f *testing.F) [][]byte {
	f.Helper()
	files, err := filepath.Glob(filepath.Join("..", "testdata", "smoke", "concepts", "*.md"))
	if err != nil || len(files) == 0 {
		f.Fatal("the smoke fixtures are missing: ../testdata/smoke/concepts/*.md")
	}
	out := make([][]byte, 0, len(files))
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			f.Fatalf("read %s: %v", p, err)
		}
		out = append(out, b)
	}
	return out
}

// FuzzChunkBody is a body a person wrote, with bounds of the caller's choosing. What the chunker
// promises on any input: no panic, chunks numbered from 0, each with text of its own, and the
// bound the suite pins — a chunk grows past Max + Min/2 of its pieces only when one of its own
// heading lines is to blame, and a heading line is kept whole and never cut.
func FuzzChunkBody(f *testing.F) {
	raw := chunkFuzzSeeds()
	for _, body := range raw {
		f.Add(body, 700, 1400) // the defaults
	}
	for _, body := range mustSmokeFiles(f) {
		f.Add(string(body), 0, 0) // bounds that fall back to the defaults
	}
	f.Add("# Only\n\none small section.\n", 1, 2)
	f.Add("# Deep > Bread\n\n"+strings.Repeat("word ", 200)+"\n", 64, 256)

	f.Fuzz(func(t *testing.T, body string, minSize, maxSize int) {
		opt := ChunkOptions{Min: minSize, Max: maxSize}
		chunks := ChunkBody(body, opt)
		if opt.Min <= 0 || opt.Max <= opt.Min {
			// The bounds the chunker refuses are the defaults': the same chunks come back.
			if !slices.Equal(chunks, ChunkBody(body, DefaultChunkOptions())) {
				t.Fatalf("bounds %d/%d fell back to the defaults and chunked differently", minSize, maxSize)
			}
			opt = DefaultChunkOptions()
		}
		for i, ch := range chunks {
			if ch.Ord != i {
				t.Fatalf("chunk %d carries Ord %d", i, ch.Ord)
			}
			if ch.Text == "" || ch.Text != strings.TrimSpace(ch.Text) {
				t.Fatalf("chunk %d: %d bytes, not a trimmed text of its own", i, len(ch.Text))
			}
			if strings.Contains(ch.Text, "\r\n") || strings.Contains(ch.Heading, "\r\n") {
				t.Fatalf("chunk %d kept a carriage return: CRLF is normalised before the cut", i)
			}
			// The bound, with the heading blame: a heading line is kept whole — its title
			// may reach a chunk's Input through the breadcrumb of the section that starts
			// it — and every other line the chunker writes is cut at its bounds.
			blame := len(ch.Heading)
			for line := range strings.SplitSeq(ch.Text, "\n") {
				if _, _, ok := ATXHeading(strings.TrimSuffix(line, "\r")); ok && len(line) > blame {
					blame = len(line)
				}
			}
			bound := int64(opt.Max) + int64(opt.Min)/2 + 2*int64(blame) + 8
			if int64(len(ch.Heading))+1+int64(len(ch.Text)) > bound {
				t.Fatalf("chunk %d: %d+%d bytes is past %d (Max %d, Min %d, heading blame %d), and no heading line that long is in it",
					i, len(ch.Heading), len(ch.Text), bound, opt.Max, opt.Min, blame)
			}
		}
	})
}
