package okf

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// proseWords are the vocabulary of the benchmark's bundle: ordinary prose, with the words an assignment reads
// (api, key, token) and no literal a key holds.
var proseWords = strings.Fields(`the agent reads a task from the queue and stores what it learned before the session
ends a token is sent in the authorization header and the api answers with a page of results through the client
every write carries its audit row under the same condition a read drops nothing and writes nothing the search asks
the vector and the word legs at once and fuses the two by rank a page takes its cursor from the answer before`)

// proseBundle writes a bundle — the count of concepts, the count of prose lines in each, the words taken in turn —
// and scans it once.
func proseBundle(b *testing.B, concepts, lines int) *Bundle {
	b.Helper()
	const words = 12 // a line's
	root := b.TempDir()
	n := 0
	for i := range concepts {
		var sb strings.Builder
		sb.WriteString("---\ntype: Playbook\ntitle: Note ")
		sb.WriteString(strconv.Itoa(i))
		sb.WriteString("\ndescription: Prose.\n---\n\n# Note\n\n")
		for j := range lines {
			if j > 0 && j%4 == 0 {
				sb.WriteByte('\n')
			}
			for range words {
				if n > 0 {
					sb.WriteByte(' ')
				}
				sb.WriteString(proseWords[n%len(proseWords)])
				n++
			}
			sb.WriteByte('\n')
		}
		if err := os.WriteFile(filepath.Join(root, "c"+strconv.Itoa(i)+".md"), []byte(sb.String()), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	bd, err := ScanBundleWith(root, ScanBundleOptions{Lenient: true})
	if err != nil {
		b.Fatal(err)
	}
	return bd
}

// BenchmarkLintBundle is the lint over a bundle of prose: 300 concepts of 40 lines, no finding of the secret rule.
func BenchmarkLintBundle(b *testing.B) {
	bd := proseBundle(b, 300, 40)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := LintBundle(bd, LintOptions{Now: lintNow}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSecretIn is the secret rule over one line: a line of prose, and one that holds a key.
func BenchmarkSecretIn(b *testing.B) {
	prose := "The token is sent in the Authorization header, and api_key names the setting in the environment file."
	key := "ghp_" + fakeTail
	for _, c := range []struct{ name, line string }{{"prose", prose}, {"prose_with_a_name", "A token: " + fakeTail}, {"key", key}} {
		b.Run(c.name+"_gated", func(b *testing.B) {
			for range b.N {
				secretAt(c.line)
			}
		})
		b.Run(c.name+"_ungated", func(b *testing.B) {
			for range b.N {
				secretIn(c.line, false)
			}
		})
	}
}
