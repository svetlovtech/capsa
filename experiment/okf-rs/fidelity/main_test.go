package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Every string reads alike only to itself: the escapes, a control byte, a character outside ASCII, and the
// byte that is not UTF-8 beside the replacement character it would have become.
func TestQuoteKeepsEveryByte(t *testing.T) {
	cases := map[string]string{
		"":                 `""`,
		"notes/a.md":       `"notes/a.md"`,
		"a\tb\nc\rd\"e\\f": `"a\tb\nc\rd\"e\\f"`,
		"\x01\x1f":         `"\u0001\u001f"`,
		"caf\u00e9":        `"café"`,
		"\xe6":             `"\xe6"`,
		"ok\xe6":           `"ok\xe6"`,
		"[\xc3":            `"[\xc3"`,
		"\xf0\x9f\x98\x80": `"😀"`,
		"\xef\xbf\xbd":     "\"\ufffd\"",
		"\xe6\xef\xbf\xbd": "\"\\xe6\ufffd\"",
	}
	for in, want := range cases {
		require.Equal(t, want, quote(in), "%q", in)
	}

	// A byte alone, and a byte beside a byte of every class of a UTF-8 sequence's first byte.
	const tail = "A\xe6\xef\xc3\x80\xbf\xf0"
	forms := map[string]string{}
	for a := range 256 {
		for _, b := range append([]byte{0}, []byte(tail)...) {
			in := string([]byte{byte(a), b})
			q := quote(in)
			other, ok := forms[q]
			require.False(t, ok, "%q and %q read alike: %s", in, other, q)
			forms[q] = in
		}
	}
}

// The three names of a fact are written back as they were, and what no dumper wrote does not read.
func TestKeyNameRoundTrips(t *testing.T) {
	for _, n := range []string{"", "concepts/joy.md", "notes/a\nb.md", "notes/a\tb.md", "notes/a\rb.md", "a%20b", "%", "\t\n\r%\t\n\r%"} {
		back, err := unkey(key(n))
		require.NoError(t, err)
		require.Equal(t, n, back)
	}
	require.Equal(t, "concepts/joy.md", key("concepts/joy.md"), "an ordinary name is written as it is")
	require.Equal(t, "%25%09%0A%0D", key("%\t\n\r"))
	for text, want := range map[string]string{"a%0ab": "a\nb", "%25": "%", "a%0Ab": "a\nb"} {
		back, err := unkey(text)
		require.NoError(t, err)
		require.Equal(t, want, back)
	}
	for _, text := range []string{"a%20b", "a%2", "a%", "a%g1", "%ff"} {
		_, err := unkey(text)
		require.ErrorIs(t, err, errBadKey, "%q", text)
	}
}

// A file whose name holds a line feed or a tab is one fact with its own name in the dump, and names that
// would have run into one another stay apart.
func TestAFactWithOddNamesReadsBack(t *testing.T) {
	var buf bytes.Buffer
	d := &dumper{w: bufio.NewWriter(&buf)}
	d.bundle = "bun%dle"
	d.fact("notes/a\nb.md", "fm.a\tb", `s:"x"`)
	d.fact("notes/a", "b.md\tfm.a", `s:"y"`)
	d.fact("notes/a\nb.md\tfm.a", "b", `s:"z"`)
	require.NoError(t, d.err)
	require.NoError(t, d.w.Flush())
	require.Equal(t, "bun%25dle\tnotes/a%0Ab.md\tfm.a%09b\ts:\"x\"\n"+
		"bun%25dle\tnotes/a\tb.md%09fm.a\ts:\"y\"\n"+
		"bun%25dle\tnotes/a%0Ab.md%09fm.a\tb\ts:\"z\"\n", buf.String())

	file := filepath.Join(t.TempDir(), "go.txt")
	require.NoError(t, os.WriteFile(file, buf.Bytes(), 0o600))
	got, err := readDump(file)
	require.NoError(t, err)
	require.Len(t, got, 3)
	require.Equal(t, []string{`s:"x"`}, got[factKey{"bun%dle", "notes/a\nb.md", "fm.a\tb"}])
	require.Equal(t, []string{`s:"y"`}, got[factKey{"bun%dle", "notes/a", "b.md\tfm.a"}])
	require.Equal(t, []string{`s:"z"`}, got[factKey{"bun%dle", "notes/a\nb.md\tfm.a", "b"}])
}

// The line of difference names the bundle, the path and the field, and says of a value its size alone: a
// fact may be a body or a chunk, and content reaches no log (AGENTS.md, rule 1).
func TestTheLineOfDifferenceNamesNoValue(t *testing.T) {
	dir := t.TempDir()
	write := func(name, lines string) string {
		file := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(file, []byte(lines), 0o600))
		return file
	}
	const goBody, goChunk = `s:"BODY-GO"`, `s:"SAME"`
	const goLines = "smoke\tconcepts/a.md\tbody\t" + goBody + "\nsmoke\tconcepts/a.md\tchunk.0.text\t" + goChunk + "\nsmoke\tconcepts/b.md\tbody\ts:\"PENDING\"\n"
	const same = "smoke\tconcepts/a.md\tbody\t" + goBody + "\nsmoke\tconcepts/a.md\tchunk.0.text\t" + goChunk + "\n"
	cases := []struct {
		name, rsLines string
		complete      bool
		wantStatus    int
		wantRow       string
		wantLine      string
	}{
		{
			name:       "a value that differs",
			rsLines:    "smoke\tconcepts/a.md\tbody\ts:\"BODY-RS-SECRET\"\nsmoke\tconcepts/a.md\tchunk.0.text\t" + goChunk + "\n",
			wantStatus: 1,
			wantRow:    "| smoke | 3 | 1 | 1 | 1 | 0 |",
			wantLine:   fmt.Sprintf("First difference — smoke concepts/a.md body: the two sides' values differ (go: %d bytes, rs: %d bytes)", len(goBody), len(`s:"BODY-RS-SECRET"`)),
		},
		{
			name:       "a fact the Rust side prints alone",
			rsLines:    same + "smoke\tconcepts/a.md\ttitle\ts:\"EXTRA-SECRET\"\n",
			wantStatus: 1,
			wantRow:    "| smoke | 3 | 2 | 1 | 0 | 1 |",
			wantLine:   fmt.Sprintf("First difference — smoke concepts/a.md title: the Rust side prints a fact the Go side does not (%d bytes)", len(`s:"EXTRA-SECRET"`)),
		},
		{
			name:       "a pending fact is no difference",
			rsLines:    same,
			wantStatus: 0,
			wantRow:    "| smoke | 3 | 2 | 1 | 0 | 0 |",
		},
		{
			name:       "a pending fact is one when the port must be whole",
			rsLines:    same,
			complete:   true,
			wantStatus: 1,
			wantRow:    "| smoke | 3 | 2 | 1 | 0 | 0 |",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, status := captureStdout(t, func() int {
				return runCompare(write("go.txt", goLines), write("rs.txt", c.rsLines), c.complete)
			})
			require.Equal(t, c.wantStatus, status)
			require.Contains(t, out, c.wantRow+"\n")
			if c.wantLine != "" {
				require.Contains(t, out, c.wantLine+"\n")
			}
			for _, text := range []string{"BODY-GO", "BODY-RS", "PENDING", "EXTRA", "SAME", `s:"`} {
				require.NotContains(t, out, text, "a value in the line of difference")
			}
		})
	}
}

// A fact byDesign names is counted apart, printed with its reason, and is no difference: the port's
// answer differs there on purpose, and the summary says so every time.
func TestADifferenceByDesignIsNamedAndNotFailed(t *testing.T) {
	dir := t.TempDir()
	write := func(name, lines string) string {
		file := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(file, []byte(lines), 0o600))
		return file
	}
	const key = "fuzz\tFuzzParseConcept/df92bd5773d4229b\t"
	goLines := key + "links\ts:\"GO-SECRET\"\n" + key + "chunk.0.text\ts:\"GO-SECRET\"\n"
	rsLines := key + "links\ts:\"RS-SECRET\"\n" + key + "chunk.0.text\ts:\"RS-SECRET\"\n"
	out, status := captureStdout(t, func() int {
		return runCompare(write("go.txt", goLines), write("rs.txt", rsLines), true)
	})
	require.Equal(t, 0, status)
	require.Contains(t, out, "| fuzz | 2 | 0 | 0 | 0 | 0 |\n")
	require.Contains(t, out, "By design — fuzz FuzzParseConcept/df92bd5773d4229b chunk.0.text: an invalid byte in a body")
	require.Contains(t, out, "By design — fuzz FuzzParseConcept/df92bd5773d4229b links: an invalid byte in a body")
	for _, text := range []string{"GO-SECRET", "RS-SECRET", "First difference"} {
		require.NotContains(t, out, text)
	}
	// The same two values under another path are a difference: nothing is excused by its shape.
	const other = "fuzz\tFuzzParseConcept/other\tlinks\t"
	goLines = other + `s:"GO-SECRET"` + "\n"
	rsLines = other + `s:"RS-SECRET"` + "\n"
	_, status = captureStdout(t, func() int {
		return runCompare(write("go.txt", goLines), write("rs.txt", rsLines), true)
	})
	require.Equal(t, 1, status)
}

// captureStdout runs fn with the standard output caught, as the job's log would see it.
func captureStdout(t *testing.T, fn func() int) (out string, status int) {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	saved := os.Stdout
	os.Stdout = w
	status = fn()
	os.Stdout = saved
	require.NoError(t, w.Close())
	var buf bytes.Buffer
	_, err = buf.ReadFrom(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	return buf.String(), status
}
