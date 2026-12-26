package postgres

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gzipMagic opens every stream gzip writes: a table's bytes in the archive start with it.
var gzipMagic = []byte{0x1f, 0x8b}

// storedBytesOf reads a table's bytes of an archive as they stand in its file.
func storedBytesOf(t *testing.T, path string, a *Archive, database, table int) []byte {
	t.Helper()
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	b := a.Bytes[database][table]
	out, err := io.ReadAll(io.NewSectionReader(file, b.Off, b.Len))
	require.NoError(t, err)
	return out
}

// An archive of this capsa holds every table's bytes in gzip: the manifest's entry names it and their length as
// they stand in the file — the word before them —, the digest is over the bytes as the copy wrote them, and the
// archive is smaller than those bytes.
func TestAnArchiveHoldsItsTablesInGzip(t *testing.T) {
	from, _, _, _ := seeded(t)
	path, m := backupOf(t, Source{Name: HomeName, URL: from.URL})
	assert.Equal(t, archiveFormat, m.Format)
	a, err := ReadArchive(mustOpen(t, path))
	require.NoError(t, err)
	d := m.Databases[0]
	var plain int64
	for i, tb := range d.Tables {
		assert.Equal(t, tableGzip, tb.Compression, tb.Name)
		stored := storedBytesOf(t, path, a, 0, i)
		assert.Equal(t, int64(len(stored)), tb.Bytes, tb.Name)
		assert.Equal(t, gzipMagic, stored[:2], tb.Name)
		plain += int64(len(tableBytesOf(t, path, a, 0, i)))
	}
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Less(t, info.Size(), plain, "the archive against the bytes the copy wrote")
	assert.Contains(t, string(manifestBody(t, path)), `"compression":"gzip"`)
}

// asFormatBefore writes the archive as one of the format before (1) stands: every table's bytes as the copy wrote
// them, a manifest whose entries name no compression, and the digest over it all.
func asFormatBefore(t *testing.T, path string) string {
	t.Helper()
	src, err := ReadArchive(mustOpen(t, path))
	require.NoError(t, err)
	m := src.Manifest
	m.Format = archiveFormatBefore
	// The entries are copied before they are changed: src's stay as the archive names them, and read its tables.
	m.Databases = slices.Clone(m.Databases)
	for i := range m.Databases {
		m.Databases[i].Tables = slices.Clone(m.Databases[i].Tables)
		for j := range m.Databases[i].Tables {
			m.Databases[i].Tables[j].Compression, m.Databases[i].Tables[j].Bytes = "", 0
		}
	}
	m.SHA256 = digestZero
	body, err := json.Marshal(m)
	require.NoError(t, err)
	out := filepath.Join(t.TempDir(), "capsa-format1.bak")
	file, err := os.OpenFile(out, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	h := sha256.New()
	var word [lenBytes]byte
	binary.BigEndian.PutUint64(word[:], uint64(len(body)))
	for _, part := range [][]byte{[]byte(archiveMagic), word[:]} {
		_, err = file.Write(part)
		require.NoError(t, err)
	}
	const headLen = len(archiveMagic) + lenBytes
	_, err = file.Write(body)
	require.NoError(t, err)
	_, _ = h.Write(body)
	from := mustOpen(t, path)
	require.NotEmpty(t, src.Bytes[0], "the database holds tables: its sequences stand after them")
	for i := range m.Databases {
		for j := range m.Databases[i].Tables {
			plain := tableBytesOf(t, path, src, i, j)
			binary.BigEndian.PutUint64(word[:], uint64(len(plain)))
			for _, part := range [][]byte{word[:], plain} {
				_, err = file.Write(part)
				require.NoError(t, err)
			}
			_, _ = h.Write(plain)
		}
		// The sequences stand after the database's last table, as many states of nine bytes as the manifest names.
		last := src.Bytes[i][len(src.Bytes[i])-1]
		off := last.Off + last.Len
		_, err = io.Copy(io.MultiWriter(file, h), io.NewSectionReader(from, off, int64(seqBytes*len(src.Sequences[i]))))
		require.NoError(t, err)
	}
	digest := hex.EncodeToString(h.Sum(nil))
	at := bytes.LastIndex(body, []byte(digestZero))
	require.NotEqual(t, -1, at)
	_, err = file.WriteAt([]byte(digest), int64(headLen)+int64(at))
	require.NoError(t, err)
	return out
}

// An archive of the format before — its manifest names no compression — is read as it always was: the length
// words count the bytes as they stand, the digest is verified over them, and a restore writes the rows a restore
// of the compressed archive writes.
func TestAnArchiveOfTheFormatBeforeIsReadAsItWas(t *testing.T) {
	from, db, _, _ := seeded(t)
	path, _ := backupOf(t, Source{Name: HomeName, URL: from.URL})
	old := asFormatBefore(t, path)
	assert.NotContains(t, string(manifestBody(t, old)), "compression")

	a, err := ReadArchive(mustOpen(t, old))
	require.NoError(t, err)
	assert.Equal(t, 1, a.Manifest.Format)
	newer, err := ReadArchive(mustOpen(t, path))
	require.NoError(t, err)
	d := a.Manifest.Databases[0]
	for i, tb := range d.Tables {
		assert.Empty(t, tb.Compression, tb.Name)
		assert.Zero(t, tb.Bytes, tb.Name)
		assert.Equal(t, tableBytesOf(t, path, newer, 0, i), tableBytesOf(t, old, a, 0, i), tb.Name)
	}

	to := emptyWithExtensions(t)
	_, err = restoreOf(t, old, home(to))
	require.NoError(t, err)
	for name, n := range countsOf(t, db, &d) {
		want := n
		if name == "audit_log" {
			want++
		}
		assert.Equal(t, want, countsOf(t, to.DB(t), &d)[name], name)
	}
}

// A byte changed inside a table's compressed bytes, or a stream cut short, is damage: the archive is refused with
// nothing written, by the sums of the stream and of the manifest.
func TestARestoreRefusesACorruptedCompressedTable(t *testing.T) {
	from, _, _, _ := seeded(t)
	path, _ := backupOf(t, Source{Name: HomeName, URL: from.URL})
	a, err := ReadArchive(mustOpen(t, path))
	require.NoError(t, err)
	big := a.Bytes[0][0]
	for _, b := range a.Bytes[0] {
		if b.Len > big.Len {
			big = b
		}
	}
	cases := map[string]func([]byte) []byte{
		"a byte changed": func(raw []byte) []byte { raw[big.Off+big.Len/2] ^= 0xff; return raw },
		"cut inside":     func(raw []byte) []byte { return raw[:big.Off+big.Len-3] },
		"a stream that ends early": func(raw []byte) []byte {
			// The last six bytes of the stream — its two sums — read as the end of a deflate block's fill.
			copy(raw[big.Off+big.Len-8:], make([]byte, 8))
			return raw
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			live := home(emptyWithExtensions(t))
			_, err := restoreOf(t, rewrite(t, path, change), live)
			require.ErrorIs(t, err, ErrDamaged)
			untouched(t, live)
		})
	}
}
