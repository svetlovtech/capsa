package filetext

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// aPDF is a document's bytes as the first eight bytes name a PDF.
var aPDF = []byte("%PDF-1.4\n1 0 obj\n")

// standIn is the test binary as a PDF's reader: asked by its last argument, it answers in a known way.
func standIn(mode string) []string {
	return []string{os.Args[0], "-test.run=^TestPDFStandIn$", "--", "pdf-stand-in:" + mode}
}

// readPDFBytes reads bytes as a PDF by the reader the options name.
func readPDFBytes(t *testing.T, opts Options, data []byte) (*result, error) {
	t.Helper()
	return New(opts).Read(t.Context(), "note.pdf", "application/pdf", bytes.NewReader(data), int64(len(data)))
}

// TestPDFStandIn is the PDF's reader in a test: the test binary itself, which
// answers by its last argument and ends the process — it is asked for that
// answer alone.
func TestPDFStandIn(_ *testing.T) {
	mode := os.Args[len(os.Args)-1]
	if !strings.HasPrefix(mode, "pdf-stand-in:") {
		return
	}
	in, _ := io.ReadAll(os.Stdin)
	switch strings.TrimPrefix(mode, "pdf-stand-in:") {
	case "upper":
		fmt.Print(strings.ToUpper(string(in)))
	case "scan":
		fmt.Print("\f\n \t")
	case "fail":
		fmt.Fprint(os.Stderr, "secret body")
		os.Exit(3) //nolint:revive // the reader's exit is what the test asks of it
	case "hang":
		time.Sleep(time.Minute)
	}
	os.Exit(0) //nolint:revive // the answer is written; the process is the reader's
}

// A PDF is read by a command: the bytes to its standard input, its text from its standard output.
func TestPDFIsReadByACommand(t *testing.T) {
	res, err := readPDFBytes(t, Options{PDFCommand: standIn("upper")}, aPDF)
	require.NoError(t, err)
	assert.Equal(t, "pdf", res.Reader)
	assert.Equal(t, "pdf", res.Facts.Format)
	assert.Equal(t, "%PDF-1.4\n1 0 OBJ\n", res.Text)
	assert.False(t, res.NoText)
}

// A scan — a PDF no text layer is in — is no text read, never an error.
func TestAScanIsNoTextRead(t *testing.T) {
	res, err := readPDFBytes(t, Options{PDFCommand: standIn("scan")}, aPDF)
	require.NoError(t, err)
	assert.True(t, res.NoText)
	assert.Equal(t, NoTextNote, res.Body())
}

// A reader that fails is an error without a word of the document: what it wrote to its error stream is dropped.
func TestAFailingPDFReaderIsAnErrorWithoutTheDocument(t *testing.T) {
	_, err := readPDFBytes(t, Options{PDFCommand: standIn("fail")}, aPDF)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the PDF reader failed")
	assert.NotContains(t, err.Error(), "secret body")

	_, err = readPDFBytes(t, Options{PDFCommand: []string{"no-such-pdf-reader-0e1f"}}, aPDF)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot start")
}

// A reader is given its size and its time.
func TestAPDFReaderIsBounded(t *testing.T) {
	res, err := readPDFBytes(t, Options{PDFCommand: standIn("upper"), PDFMaxBytes: 6}, aPDF)
	require.NoError(t, err)
	assert.Equal(t, "%PDF-1", res.Text)
	assert.Equal(t, []string{"the reader's text is over the bound of 6 bytes and is cut there"}, res.Warnings)

	_, err = readPDFBytes(t, Options{PDFCommand: standIn("hang"), PDFTimeout: 200 * time.Millisecond}, aPDF)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "time bound of 200ms")
	assert.NotContains(t, err.Error(), "late")
}

// The reader inherits the least environment: the six names of readerEnv and
// none of the server's secrets. The command is a script of the test's own that
// writes its environment to a file; the text it prints is not read beyond
// seeing it come.
func TestThePDFReaderInheritsTheLeastEnvironment(t *testing.T) {
	dir := t.TempDir()
	seen := filepath.Join(dir, "env.txt")
	script := "#!/bin/sh\nenv > " + seen + "\nprintf 'read'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "reader"), []byte(script), 0o755))
	t.Setenv("CAPSA_DATABASE_URL", "a-made-up-value-for-the-test")
	t.Setenv("CAPSA_ADMIN_PASSWORD", "a-made-up-value-for-the-test")

	res, err := readPDFBytes(t, Options{PDFCommand: []string{filepath.Join(dir, "reader")}}, aPDF)
	require.NoError(t, err)
	assert.Equal(t, "read", res.Text)

	env, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.NotContains(t, string(env), "CAPSA_DATABASE_URL", "the server's secrets do not reach the reader")
	assert.NotContains(t, string(env), "CAPSA_ADMIN_PASSWORD")
	assert.Contains(t, string(env), "PATH=", "the reader keeps the names it needs")
}

// Without a command a PDF is read by pdftotext when it is on the path, and
// otherwise said so.
func TestPDFWithoutACommand(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		_, err := readPDFBytes(t, Options{}, aPDF)
		assert.ErrorIs(t, err, ErrNoPDFReader)
		return
	}
	res, err := readPDFBytes(t, Options{}, pdfFixture(t, "blank.pdf"))
	require.NoError(t, err)
	assert.True(t, res.NoText, "a page of no text layer")
	res, err = readPDFBytes(t, Options{}, pdfFixture(t, "hello.pdf"))
	require.NoError(t, err)
	assert.Equal(t, "Hello, PDF", strings.TrimSpace(res.Text))
}

// pdfFixture reads a PDF of testdata.
func pdfFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return data
}

// A Reader told to read no PDF answers ErrNoPDFReader whatever stands on the path; one not so told reads by the
// pdftotext it finds there. The stand-in is a script of the test's own under that name, in a directory of its
// own on the path.
func TestNoPDFReaderWinsOverThePath(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf 'from the path'\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "pdftotext"), []byte(script), 0o755))
	t.Setenv("PATH", dir)

	res, err := readPDFBytes(t, Options{}, aPDF)
	require.NoError(t, err)
	assert.Equal(t, "from the path", res.Text, "pdftotext on the path reads when no option forbids it")

	_, err = readPDFBytes(t, Options{NoPDFReader: true}, aPDF)
	assert.ErrorIs(t, err, ErrNoPDFReader)

	res, err = readPDFBytes(t, Options{NoPDFReader: true, PDFCommand: standIn("upper")}, aPDF)
	require.NoError(t, err)
	assert.Equal(t, "%PDF-1.4\n1 0 OBJ\n", res.Text, "a command the options name wins over NoPDFReader")
}
