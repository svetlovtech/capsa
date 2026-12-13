package service

import (
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// rawVectors writes a sidecar of the given lines under gzip — the header
// among them, as a file on disk spells it.
func rawVectors(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "vectors.jsonl.gz")
	f, err := os.Create(p)
	require.NoError(t, err)
	z := gzip.NewWriter(f)
	for _, l := range lines {
		_, err = z.Write([]byte(l + "\n"))
		require.NoError(t, err)
	}
	require.NoError(t, z.Close())
	require.NoError(t, f.Close())
	return p
}

func headerLine(h vectorsHeader) string {
	b, err := json.Marshal(h)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// TestVectorsFileRoundTrip writes a sidecar and reads it back: the header
// with its counts, a concept of three chunks, each vector as it was written.
func TestVectorsFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer func() { _ = root.Close() }()
	v1 := []float32{1, 0, 0, 0}
	v2 := []float32{0.5, -0.25, 1e-8, 3}
	v3 := []float32{0, 0, 0, 1}
	w := &vectorsWriter{}
	require.NoError(t, w.add(&conceptVectors{Path: "guide/print-run.md", Hash: "h1", Chunks: []vectorRecord{
		{Ord: 0, InputHash: "a", V: encodeVector(v1)}, {Ord: 1, InputHash: "b", V: encodeVector(v2)}, {Ord: 2, InputHash: "c", V: encodeVector(v3)},
	}}))
	require.NoError(t, w.add(&conceptVectors{Path: "guide/z.md", Hash: "h2", Chunks: []vectorRecord{{Ord: 0, InputHash: "d", V: encodeVector(v3)}}}))
	n, err := w.write(root, "fake@v2", 4)
	require.NoError(t, err)
	require.Equal(t, 4, n)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, ".capsa/ alone is made under the directory")
	require.Equal(t, VectorsFile, filepath.Join(entries[0].Name(), "vectors.jsonl.gz"))

	vr, err := openVectors(filepath.Join(dir, VectorsFile))
	require.NoError(t, err)
	defer func() { _ = vr.Close() }()
	require.Equal(t, vectorsHeader{Format: "capsa-vectors", Version: 1, Identity: "fake@v2", Dim: 4, Concepts: 2, Chunks: 4}, vr.header)
	c, err := vr.Next()
	require.NoError(t, err)
	require.Equal(t, "guide/print-run.md", c.Path)
	require.Equal(t, "h1", c.Hash)
	require.Equal(t, []int{0, 1, 2}, []int{c.Chunks[0].Ord, c.Chunks[1].Ord, c.Chunks[2].Ord})
	require.Equal(t, []string{"a", "b", "c"}, []string{c.Chunks[0].InputHash, c.Chunks[1].InputHash, c.Chunks[2].InputHash})
	require.Equal(t, [][]float32{v1, v2, v3}, [][]float32{c.Chunks[0].vec, c.Chunks[1].vec, c.Chunks[2].vec}, "a line carries its vectors")
	c, err = vr.Next()
	require.NoError(t, err)
	require.Equal(t, "guide/z.md", c.Path)
	require.Equal(t, [][]float32{v3}, [][]float32{c.Chunks[0].vec})
	_, err = vr.Next()
	require.ErrorIs(t, err, io.EOF)
	require.Equal(t, 0, vr.refused)
}

// TestVectorsFileRefused is what ends a reading: another format, another
// version, a width of nothing, a line that does not parse, a vector of
// another width, one that is NaN or all zero. What came before is answered;
// the rest is not read.
func TestVectorsFileRefused(t *testing.T) {
	good := encodeVector([]float32{1, 0, 0, 0})
	wide := encodeVector([]float32{1, 0, 0, 0, 0})
	nan := encodeVector([]float32{1, 0, 0, float32(math.NaN())})
	zero := encodeVector([]float32{0, 0, 0, 0})
	line := func(chunks ...vectorRecord) string {
		b, err := json.Marshal(conceptVectors{Path: "a.md", Hash: "h", Chunks: chunks})
		require.NoError(t, err)
		return string(b)
	}
	ok := vectorsHeader{Format: "capsa-vectors", Version: 1, Identity: "m", Dim: 4}
	cases := []struct {
		name    string
		lines   []string
		openErr error
		// concepts is how many lines were answered, refused the count, note
		// whether one was written.
		concepts, refused int
		note              bool
	}{
		{name: "another format", lines: []string{headerLine(vectorsHeader{Format: "other", Version: 1, Dim: 4})}, openErr: ErrVectorsFormat},
		{name: "another version", lines: []string{headerLine(vectorsHeader{Format: "capsa-vectors", Version: 2, Dim: 4})}, openErr: ErrVectorsFormat},
		{name: "no width", lines: []string{headerLine(vectorsHeader{Format: "capsa-vectors", Version: 1, Dim: 0})}, openErr: ErrVectorsFormat},
		{name: "no header", lines: nil, openErr: ErrVectorsFormat},
		{name: "a line that does not parse", lines: []string{headerLine(ok), line(vectorRecord{Ord: 0, InputHash: "a", V: good}), "{not json"}, concepts: 1, refused: 1, note: true},
		{name: "a record with no chunks", lines: []string{headerLine(ok), line(vectorRecord{Ord: 0, InputHash: "a", V: good}), line(), line(vectorRecord{Ord: 0, InputHash: "c", V: good})}, concepts: 1, refused: 1, note: true},
		{name: "a record with an empty list of chunks", lines: []string{headerLine(ok), `{"path":"a.md","hash":"h","chunks":[]}`, line(vectorRecord{Ord: 0, InputHash: "c", V: good})}, concepts: 0, refused: 1, note: true},
		{name: "a vector of another width", lines: []string{headerLine(ok), line(vectorRecord{Ord: 0, InputHash: "a", V: good}, vectorRecord{Ord: 1, InputHash: "b", V: wide}), line(vectorRecord{Ord: 0, InputHash: "c", V: good})}, concepts: 1, refused: 1, note: true},
		{name: "a NaN vector", lines: []string{headerLine(ok), line(vectorRecord{Ord: 0, InputHash: "a", V: nan})}, concepts: 1, refused: 1, note: true},
		{name: "a zero vector", lines: []string{headerLine(ok), line(vectorRecord{Ord: 0, InputHash: "a", V: zero})}, concepts: 1, refused: 1, note: true},
		{name: "not base64", lines: []string{headerLine(ok), line(vectorRecord{Ord: 0, InputHash: "a", V: "***"})}, concepts: 1, refused: 1, note: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vr, err := openVectors(rawVectors(t, tc.lines...))
			if tc.openErr != nil {
				require.ErrorIs(t, err, tc.openErr)
				return
			}
			require.NoError(t, err)
			defer func() { _ = vr.Close() }()
			n := 0
			for {
				c, err := vr.Next()
				if err != nil {
					break
				}
				if c == nil {
					continue // a line that does not parse
				}
				n++
				// The records before the bad one stand with their vectors.
				for _, r := range c.Chunks {
					require.Len(t, r.vec, 4)
				}
				if tc.name == "a vector of another width" {
					require.Len(t, c.Chunks, 1)
				}
			}
			require.Equal(t, tc.concepts, n)
			require.Equal(t, tc.refused, vr.refused)
			require.Equal(t, tc.note, vr.note != "")
			if tc.note {
				require.Contains(t, vr.note, "the rest of it is not taken")
			}
		})
	}
}

// TestVectorsFileHeaderCut is a file cut inside its header: another
// format to the reader, never an error of the import.
func TestVectorsFileHeaderCut(t *testing.T) {
	good := encodeVector([]float32{1, 0, 0, 0})
	b, err := json.Marshal(conceptVectors{Path: "a.md", Hash: "h", Chunks: []vectorRecord{{Ord: 0, InputHash: "a", V: good}}})
	require.NoError(t, err)
	p := rawVectors(t, headerLine(vectorsHeader{Format: vectorsFormat, Version: vectorsVersion, Identity: "m", Dim: 4}), string(b))
	require.NoError(t, os.Truncate(p, 20)) // inside the header's compressed bytes

	_, err = openVectors(p)
	require.ErrorIs(t, err, ErrVectorsFormat, "the reason: %v", err)
}

// TestVectorsFileTruncated is a file cut before its end: the lines that
// were read whole are answered, the reading ends with a note saying why,
// and nothing is an error — the files were stored before it was read.
func TestVectorsFileTruncated(t *testing.T) {
	good := encodeVector([]float32{1, 0, 0, 0})
	b, err := json.Marshal(conceptVectors{Path: "a.md", Hash: "h", Chunks: []vectorRecord{{Ord: 0, InputHash: "a", V: good}}})
	require.NoError(t, err)
	p := rawVectors(t, headerLine(vectorsHeader{Format: vectorsFormat, Version: vectorsVersion, Identity: "m", Dim: 4}), string(b), string(b))
	info, err := os.Stat(p)
	require.NoError(t, err)
	require.NoError(t, os.Truncate(p, info.Size()-6)) // into the gzip trailer

	vr, err := openVectors(p)
	require.NoError(t, err)
	defer func() { _ = vr.Close() }()
	n := 0
	for {
		c, err := vr.Next()
		if err != nil {
			require.ErrorIs(t, err, io.EOF, "the end, not the damage: %v", err)
			break
		}
		require.NotNil(t, c)
		require.Len(t, c.Chunks[0].vec, 4)
		n++
	}
	require.Equal(t, 2, n, "the lines that were read whole are answered")
	require.Equal(t, 0, vr.refused, "nothing was known to be left out")
	require.Contains(t, vr.note, "the reading failed")
	_, err = vr.Next()
	require.ErrorIs(t, err, io.EOF)
}

// TestEncodeVector is the sidecar's spelling: little-endian float32 in
// standard base64, four bytes a value.
func TestEncodeVector(t *testing.T) {
	require.Equal(t, "", encodeVector(nil))
	// 1.0 is 0x3f800000: little-endian, the low byte first.
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte{0, 0, 0x80, 0x3f}), encodeVector([]float32{1}))
	v, err := decodeVector(base64.StdEncoding.EncodeToString([]byte{0, 0, 0x80, 0x3f}), 1)
	require.NoError(t, err)
	require.Equal(t, []float32{1}, v)
	_, err = decodeVector("AAAA", 1)
	require.ErrorContains(t, err, "3 bytes for the width 1")
	_, err = decodeVector("****", 1)
	require.Error(t, err)
}
