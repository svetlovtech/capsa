package filetext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/svetlovtech/capsa/okf"
)

// The defaults of a PDF's read, when the options name none — the administrator's
// to change through Options.PDFTimeout and Options.PDFMaxBytes:
//
//   - pdfTimeout: pdftotext -layout read a PDF of 194 pages in 4.4 s; the bound
//     is above ten times that, so a book of some hundreds of pages never meets
//     it and a reader gone wrong ends.
//   - pdfMaxOutput: 64 bodies' budget. The text read is cut by that budget, so
//     four books the size of the 194-page one stand under the bound, and a
//     reader that answers more — a page of noise, a loop — is held there.
const (
	pdfTimeout   = 60 * time.Second
	pdfMaxOutput = 64 * okf.GiantBodyBytes
)

// pdftotext is the reader on the path when the options name none: the page's
// layout kept, the bytes read from the standard input, the text written to the
// standard output.
var pdftotext = []string{"pdftotext", "-layout", "-", "-"}

// ErrNoPDFReader is answered when no command is named and pdftotext is not on the path — and for a Reader
// told to read no PDF (Options.NoPDFReader), whatever stands on the path.
var ErrNoPDFReader = errors.New("no PDF reader is configured")

// pdfCommand is the command that reads a PDF: the one the options name, else
// pdftotext when it is on the path and the options forbid none.
func (r *Reader) pdfCommand() ([]string, error) {
	if len(r.opts.PDFCommand) > 0 {
		return r.opts.PDFCommand, nil
	}
	if r.opts.NoPDFReader {
		return nil, ErrNoPDFReader
	}
	if _, err := exec.LookPath(pdftotext[0]); err != nil {
		return nil, ErrNoPDFReader
	}
	return pdftotext, nil
}

// readerEnv is the environment the PDF reader is started with: six names of
// the system — PATH, HOME, LANG, LC_ALL, LC_CTYPE and TMPDIR — in that order,
// each only where the server holds it. A nil Env of os/exec would hand the
// child the server's whole environment, the database's address and the
// providers' keys among it; the reader — the operator's program or the
// package's — is a third party to those.
func readerEnv() []string {
	var env []string
	for _, name := range []string{"PATH", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "TMPDIR"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	return env
}

// readPDF reads a PDF by a command: the bytes go to its standard input and its
// text comes from its standard output, through pipes and never a shell. The
// command has its time and its size of text. What it writes to its error stream
// is dropped — a reader may write the document there — and no word of the
// document is in an error.
func readPDF(ctx context.Context, r *Reader, src *source) (*draft, error) {
	argv, err := r.pdfCommand()
	if err != nil {
		return nil, err
	}
	timeout, limit := r.opts.PDFTimeout, r.opts.PDFMaxBytes
	if timeout <= 0 {
		timeout = pdfTimeout
	}
	if limit <= 0 {
		limit = pdfMaxOutput
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) // #nosec G204 -- the administrator's command, its words apart; never a shell
	cmd.Env = readerEnv()                                 // the reader is a third party: the six names above, none of the server's secrets
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("the PDF reader cannot be started: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("the PDF reader cannot be started: %w", err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the PDF reader cannot start: %w", err)
	}
	// The bytes are written while the text is read: a reader that takes the whole
	// document before it writes its first page would else wait for the last byte
	// behind a pipe that is full.
	given := make(chan error, 1)
	go func() {
		_, err := io.Copy(stdin, bytes.NewReader(src.data))
		given <- errors.Join(err, stdin.Close())
	}()
	text, readErr := io.ReadAll(io.LimitReader(stdout, int64(limit)+1))
	giveErr := <-given
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("the PDF reader ran past its time bound of %s: %w", timeout, ctx.Err())
		}
		return nil, fmt.Errorf("the PDF reader failed: %w", err)
	}
	if readErr != nil {
		return nil, fmt.Errorf("the PDF reader's text cannot be read: %w", readErr)
	}
	// A reader that ended before the last byte is in has cut its own pipe: not an error of the read.
	if giveErr != nil && !errors.Is(giveErr, syscall.EPIPE) && !errors.Is(giveErr, os.ErrClosed) {
		return nil, fmt.Errorf("the bytes cannot be given to the PDF reader: %w", giveErr)
	}
	d := &draft{reader: "pdf", text: string(text)}
	if len(text) > limit {
		text = text[:limit]
		for !utf8.Valid(text) {
			text = text[:len(text)-1]
		}
		d.text, d.warnings = string(text), []string{fmt.Sprintf("the reader's text is over the bound of %d bytes and is cut there", limit)}
	}
	return d, nil
}
