package postgres

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A chunk of a copy's pipe larger than the buffer the destination gave — 65,536 bytes against the 65,531 pgx asks
// for at a time — is answered whole: what does not fit stays with the reader for its next read, every byte comes
// out in order, and the error comes after the chunk's last byte. Before, what did not fit was dropped, and a COPY
// stream was corrupted in a move. This is a unit test: a pipe and a reader, no server.
func TestALookingReaderKeepsWhatDoesNotFit(t *testing.T) {
	chunk := make([]byte, 65_536)
	for i := range chunk {
		chunk[i] = byte(i)
	}
	const asked = 65_531
	stopped := errors.New("the copy ended")

	t.Run("through the pipe", func(t *testing.T) {
		pr, pw := io.Pipe()
		reading := newLookingReader(pr)
		t.Cleanup(func() { close(reading.over) })
		t.Cleanup(func() { _ = pr.CloseWithError(stopped) })
		go func() {
			_, _ = pw.Write(chunk)
			_ = pw.CloseWithError(stopped)
		}()
		got, err := drainChunk(t, reading, asked)
		require.ErrorIs(t, err, stopped)
		// The length is demanded first: a byte dump of a whole chunk is no message to read.
		require.Len(t, got, len(chunk), "every byte comes out")
		assert.True(t, bytes.Equal(chunk, got), "every byte comes out, in order")
	})

	t.Run("a chunk that carries its error", func(t *testing.T) {
		reading := &lookingReader{got: make(chan readChunk, 1), over: make(chan struct{})}
		reading.got <- readChunk{buf: chunk, err: stopped}
		buf := make([]byte, asked)
		n, err := reading.Read(buf)
		require.NoError(t, err, "the error waits for the chunk's last byte")
		assert.Equal(t, chunk[:asked], buf[:n])
		n, err = reading.Read(buf)
		require.ErrorIs(t, err, stopped, "the error comes after it")
		assert.Equal(t, chunk[asked:], buf[:n])
	})
}

// drainChunk reads a chunk whole through buffers of size and answers it with the error that ended it. A read that
// waited and was given nothing is read past a few times: it ends at a bound, so a reader that lost the pipe's end
// fails and never hangs.
func drainChunk(t *testing.T, r io.Reader, size int) ([]byte, error) {
	t.Helper()
	var out []byte
	buf := make([]byte, size)
	for empties := 0; ; {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			return out, err
		}
		if n == 0 {
			empties++
			if empties == 8 {
				t.Fatal("the reader was given nothing eight times: the pipe's end is lost")
			}
		}
	}
}
