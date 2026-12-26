package postgres

import (
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

// A reader that fails: Read answers its error as it is, and the accessor answers the same error — the copy names
// the archive's damage and not the driver's error. A reader that ends with io.EOF: Read answers io.EOF — the
// stream's end, which the copy must read — and the accessor answers nil: the stream's end is not damage. Before a
// read the accessor answers nil too. This is a unit test: a reader, no server, no timing.
func TestAKeptErrorReaderKeepsWhatItsReaderAnswered(t *testing.T) {
	damaged := errors.New("the table's bytes: an unexpected end")
	cases := map[string]struct {
		away error // what the reader answers
		kept error // what the accessor answers: nil where no error is kept
	}{
		"a reader that fails": {away: damaged, kept: damaged},
		"a reader that ends":  {away: io.EOF},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := &keptErrorReader{Reader: oneErrorReader{c.away}}
			_, err := r.Read(make([]byte, 8))
			require.ErrorIs(t, err, c.away, "as it is")
			require.ErrorIs(t, r.keptErr(), c.kept)
		})
	}
	t.Run("a reader not read yet", func(t *testing.T) {
		require.NoError(t, (&keptErrorReader{Reader: oneErrorReader{damaged}}).keptErr())
	})
}

// oneErrorReader answers its error and no byte.
type oneErrorReader struct{ err error }

func (r oneErrorReader) Read([]byte) (int, error) { return 0, r.err }
