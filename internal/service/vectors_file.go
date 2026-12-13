package service

// The sidecar of an export — `.capsa/vectors.jsonl.gz`: the vectors the
// configured identity made, beside the files, so that an import into a database
// that has none stores them instead of embedding the whole bundle again.
// JSON Lines under gzip; a header on the first line, then one line a
// concept. It carries no text: a path, two hashes and vectors. The format
// is ruled so that two binaries agree on it (vectorsHeader).

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
)

// VectorsFile is the sidecar's place under an export's directory. The
// scanner skips every name that begins with a dot (okf/bundle.go): it is
// never linted, never scanned for secrets, never pruned, never a concept.
const VectorsFile = ".capsa/vectors.jsonl.gz"

// vectorsFormat and vectorsVersion are what a reader demands of the header:
// another format or another version is refused whole, and said so.
const (
	vectorsFormat  = "capsa-vectors"
	vectorsVersion = 1
)

// The reader's refusals. ErrNoVectorsFile: the directory holds no sidecar — an
// export made without --vectors. ErrVectorsFormat: another format or version —
// nothing is taken. ErrVectorsRefused: a line that does not parse, or a vector
// that cannot be stored; the reading ended there, and what came before is the
// caller's to take.
var (
	ErrNoVectorsFile  = errors.New("capsa: no vectors file")
	ErrVectorsFormat  = errors.New("capsa: another vectors format")
	ErrVectorsRefused = errors.New("capsa: a vectors line refused")
)

// vectorsHeader is the sidecar's first line: the format, its version, the
// identity the vectors were recorded with (service.VectorIdentity, as
// stored), the width, and the counts — of concepts and of chunks.
type vectorsHeader struct {
	Format   string `json:"format"`
	Version  int    `json:"version"`
	Identity string `json:"identity"`
	Dim      int    `json:"dim"`
	Concepts int    `json:"concepts"`
	Chunks   int    `json:"chunks"`
}

// vectorRecord is one chunk of a concept's line: its ordinal, the hash of
// the text the chunk was embedded as (Service.inputHash) and the vector —
// base64 of the float32 values, little-endian.
type vectorRecord struct {
	Ord       int    `json:"ord"`
	InputHash string `json:"input"`
	V         string `json:"v"`
	// vec is V decoded, set by the reader: a line carries its vectors.
	vec []float32
}

// conceptVectors is one line of the sidecar: a concept's path, the hash of
// its content as exported, and its chunks by ordinal.
type conceptVectors struct {
	Path   string         `json:"path"`
	Hash   string         `json:"hash"`
	Chunks []vectorRecord `json:"chunks"`
}

// encodeVector is the sidecar's spelling of a vector: the float32 values,
// little-endian, in base64.
func encodeVector(v []float32) string {
	buf := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(x))
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// decodeVector reads encodeVector's spelling back; a text that is not
// base64 of dim float32 values is an error.
func decodeVector(s string, dim int) ([]float32, error) {
	buf, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("a vector is not base64: %w", err)
	}
	if len(buf) != dim*4 {
		return nil, fmt.Errorf("a vector of %d bytes for the width %d", len(buf), dim)
	}
	v := make([]float32, dim)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[4*i:]))
	}
	return v, nil
}

// vectorsWriter collects a sidecar's lines and writes the file at its end:
// the header carries the counts, so it is written once they are known. The
// lines are held in memory until then — a base64 vector, about 5.5 KB a
// chunk at the width 1024.
type vectorsWriter struct {
	lines    bytes.Buffer
	concepts int
	chunks   int
}

// add appends a concept's line, in the order the caller gives it.
func (w *vectorsWriter) add(c *conceptVectors) error {
	c.Chunks = slices.Clone(c.Chunks) // the caller's slice is not kept
	b, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("write the vectors of %s: %w", c.Path, err)
	}
	w.lines.Write(b)
	w.lines.WriteByte('\n')
	w.concepts++
	w.chunks += len(c.Chunks)
	return nil
}

// write makes `.capsa/` under root and writes the sidecar there, through
// the root as every file of an export is written. An earlier sidecar is
// replaced. It answers how many chunks were written.
func (w *vectorsWriter) write(root *os.Root, identity string, dim int) (int, error) {
	if err := root.MkdirAll(path.Dir(VectorsFile), 0o750); err != nil {
		return 0, fmt.Errorf("create the vectors directory: %w", err)
	}
	f, err := root.OpenFile(VectorsFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	h, err := json.Marshal(vectorsHeader{Format: vectorsFormat, Version: vectorsVersion, Identity: identity, Dim: dim,
		Concepts: w.concepts, Chunks: w.chunks})
	if err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	if _, err := z.Write(h); err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	if _, err := z.Write([]byte("\n")); err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	if _, err := z.Write(w.lines.Bytes()); err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	if err := z.Close(); err != nil {
		return 0, fmt.Errorf("write the vectors file: %w", err)
	}
	return w.chunks, nil
}

// vectorsReader streams a sidecar: the header once, then one concept a line.
type vectorsReader struct {
	f *os.File
	z *gzip.Reader
	r *bufio.Reader
	// line is the line being read, the header's the first.
	line int
	// done is set when the reading ended on a refusal: nothing follows.
	done bool
	// refused counts what the reading could not take — a line that does not
	// parse as one, a vector as one — and note says why it ended.
	refused int
	note    string
	// header is the file's first line, read by openVectors.
	header vectorsHeader
}

// openVectors opens the sidecar at path and reads its header. A file that
// is not there is ErrNoVectorsFile; another format or version is
// ErrVectorsFormat; neither is a file to take anything from.
func openVectors(name string) (*vectorsReader, error) {
	f, err := os.Open(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoVectorsFile
		}
		return nil, fmt.Errorf("open the vectors file: %w", err)
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: not gzip", ErrVectorsFormat)
	}
	vr := &vectorsReader{f: f, z: z, r: bufio.NewReaderSize(z, 64<<10)}
	first, err := vr.readLine()
	if err != nil {
		// A file that ends before its header does — cut, or not this format:
		// nothing of it is taken, and the import goes on.
		_ = vr.Close()
		return nil, fmt.Errorf("%w: no header that can be read: %w", ErrVectorsFormat, err)
	}
	if err := json.Unmarshal(first, &vr.header); err != nil || vr.header.Format != vectorsFormat || vr.header.Version != vectorsVersion {
		_ = vr.Close()
		return nil, fmt.Errorf("%w: %q version %d", ErrVectorsFormat, vr.header.Format, vr.header.Version)
	}
	if vr.header.Dim <= 0 {
		_ = vr.Close()
		return nil, fmt.Errorf("%w: the width %d", ErrVectorsFormat, vr.header.Dim)
	}
	return vr, nil
}

// readLine is the next line without its newline; io.EOF at the end.
func (vr *vectorsReader) readLine() ([]byte, error) {
	b, err := vr.r.ReadBytes('\n')
	vr.line++
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	if err != nil && (!errors.Is(err, io.EOF) || len(b) == 0) {
		return nil, fmt.Errorf("read the vectors file: %w", err)
	}
	return b, nil
}

// Next is the next line of the sidecar, its vectors decoded onto its
// records. io.EOF at the end. A line that does not parse, or a vector of
// another width than the header's or one that cannot be stored (NaN, Inf,
// all zero), ends the reading at that line and is never an error: the
// line's records before the bad one are answered (a line that does not
// parse answers none: nil), Refused counts the ones not taken (a line as
// one), Note says why, and every later call is io.EOF — as after a file
// that cannot be read to its end.
func (vr *vectorsReader) Next() (c *conceptVectors, err error) {
	if vr.done {
		return nil, io.EOF
	}
	b, err := vr.readLine()
	if err != nil {
		vr.done = true
		if errors.Is(err, io.EOF) {
			return nil, err
		}
		// A file that cannot be read to its end: the reading stops there,
		// and what came before is the caller's — never an error.
		vr.end("the reading failed: %v", err)
		return nil, io.EOF
	}
	// A record is one only with a chunk: a page is bounded by its vectors,
	// and records without chunks would pass through that bound uncounted.
	c, ok := parseVectorsLine(b)
	if !ok || len(c.Chunks) == 0 {
		vr.refused++
		vr.end("line %d does not parse", vr.line)
		return nil, nil // nothing of the line is answered
	}
	for i := range c.Chunks {
		v, err := decodeVector(c.Chunks[i].V, vr.header.Dim)
		if err == nil && !validSidecarVector(v) {
			err = errors.New("NaN, Inf or all zero")
		}
		if err != nil {
			vr.refused += len(c.Chunks) - i
			vr.end("line %d, chunk %d: %v", vr.line, c.Chunks[i].Ord, err)
			c.Chunks = c.Chunks[:i]
			break
		}
		c.Chunks[i].vec = v
	}
	return c, nil
}

// parseVectorsLine reads a line as a concept's: false when it does not
// parse as one, or names no path.
func parseVectorsLine(b []byte) (*conceptVectors, bool) {
	c := &conceptVectors{}
	if err := json.Unmarshal(b, c); err != nil || c.Path == "" {
		return nil, false
	}
	return c, true
}

// end is a refusal: the reading is over, and Note says where and why —
// identifiers and counts, never a text.
func (vr *vectorsReader) end(format string, args ...any) {
	vr.done = true
	vr.note = fmt.Sprintf("the vectors file: "+format+"; the rest of it is not taken", args...)
}

// validSidecarVector is the store's rule for a vector's values, written
// again here: the store's own (usableVector, in internal/store/postgres) is
// a method of the PostgreSQL store, not of its contract. Finite, not all
// zero; the width was checked by decodeVector.
func validSidecarVector(v []float32) bool {
	var norm float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		norm += float64(x) * float64(x)
	}
	return norm > 0
}

// Close closes the file.
func (vr *vectorsReader) Close() error {
	_ = vr.z.Close()
	if err := vr.f.Close(); err != nil {
		return fmt.Errorf("close the vectors file: %w", err)
	}
	return nil
}
