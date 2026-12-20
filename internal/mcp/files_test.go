package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image"
	"image/png"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The tests of memory_file: the read of a file memory_attach stored as an asset — its facts, its text under the
// byte budget, and the way to its bytes.

// fileServer is the fixture's server over the file store the fixture was given.
func (f *fixture) fileServer(t *testing.T, budget int) *endpoint {
	t.Helper()
	srv, _ := f.attachServer(t, "", t.TempDir())
	if budget > 0 {
		srv = New(f.svc, &Options{Version: testVersion, MaxResultBytes: budget})
	}
	return &endpoint{t: t, url: served(t, srv), token: f.plain[tokenWriter]}
}

// sumOf is the SHA-256 of the bytes, as the store names them.
func sumOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// A text stored as an asset is answered whole: the asset's row under `asset`, the text as memory_get gives the
// concept, and under `bytes` the way to the bytes — the hash, the size, the mime type and the path of the
// HTTP door that serves them. The path is asked as memory_attach named it, with the extension, and answered as
// the concept's.
func TestFileAnswersAnAsset(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	f.svc.SetFileDir(t.TempDir())
	e := f.fileServer(t, 0)
	e.must(toolAttach, `{"bundle":"`+testCompany+`","path":"harbour/notes.txt","content_base64":"`+
		base64.StdEncoding.EncodeToString(attachBytes)+`","mime_type":"text/plain","title":"The notes"}`)
	hash := sumOf(attachBytes)

	// The path is the concept's, as memory_attach answered it: the file's name is refused, and the nearest
	// path stands in the answer — the way in for a name mistyped.
	text := e.fails(toolFile, `{"bundle":"`+testCompany+`","path":"harbour/notes.txt"}`)
	assert.Contains(t, text, "not found: "+testCompany+"/harbour/notes.txt; nearest: harbour/notes")
	got := e.must(toolFile, `{"bundle":"`+testCompany+`","path":"harbour/notes"}`)
	assert.Equal(t, testCompany, got["bundle"])
	assert.Equal(t, "harbour/notes", got["path"], "the path is the concept's, .md left out")
	assert.EqualValues(t, 1, got["version"])
	row, ok := got["asset"].(map[string]any)
	require.True(t, ok, "the answer carries the asset's row: %v", got)
	assert.Equal(t, hash, row["sha256"])
	assert.Equal(t, store.AssetRead, row["state"])
	assert.Equal(t, store.AssetUpload, row["kind"])
	assert.Equal(t, "text/plain", row["media_type"])
	assert.Equal(t, "notes.txt", row["name"])
	assert.EqualValues(t, len(attachBytes), row["size"])
	assert.Equal(t, string(attachBytes), got["content"], "the text is the reader's: the body, and no frontmatter")
	assert.Equal(t, false, got["truncated"], "a short text is whole")
	way, ok := got["bytes"].(map[string]any)
	require.True(t, ok, "the answer carries the way to the bytes: %v", got)
	assert.Equal(t, hash, way["sha256"])
	assert.EqualValues(t, len(attachBytes), way["size"])
	assert.Equal(t, "text/plain", way["mime_type"])
	assert.Equal(t, "/api/v1/bundles/"+testCompany+"/assets/harbour/notes", way["url"], "the door's path, under the base address the server is reached at")

	// The same concept by memory_get is the one file, and the opening memory_file counted stands on its reads.
	c, err := f.svc.GetConcept(t.Context(), f.token(t, tokenWriter), testCompany, "harbour/notes")
	require.NoError(t, err)
	assert.Equal(t, okf.AssetType, c.Type)
	f.svc.Inspected(t.Context(), c)
	require.NotNil(t, c.Reads)
	assert.EqualValues(t, 1, c.Reads.Opened, "memory_file is a read at a door: its opening is counted once")
}

// A picture is an asset with one chunk of an empty text: memory_file answers its facts, no text and the way to
// its bytes; its state is read, and its vector is a multimodal model's, not this step's.
func TestFileAnswersAPicture(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	f.svc.SetFileDir(t.TempDir())
	e := f.fileServer(t, 0)
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	picture := buf.Bytes()
	e.must(toolAttach, `{"bundle":"`+testCompany+`","path":"shots/screen.png","content_base64":"`+
		base64.StdEncoding.EncodeToString(picture)+`","mime_type":"image/png"}`)

	got := e.must(toolFile, `{"bundle":"`+testCompany+`","path":"shots/screen"}`)
	assert.Equal(t, "", got["content"], "a picture has no text")
	assert.Equal(t, false, got["truncated"])
	row, ok := got["asset"].(map[string]any)
	require.True(t, ok, "the answer carries the asset's row: %v", got)
	assert.Equal(t, sumOf(picture), row["sha256"])
	assert.Equal(t, "image/png", row["media_type"])
	assert.Equal(t, store.AssetRead, row["state"])
	way, ok := got["bytes"].(map[string]any)
	require.True(t, ok, "the answer carries the way to the bytes: %v", got)
	assert.EqualValues(t, len(picture), way["size"])
	page, err := f.svc.ConceptChunks(t.Context(), f.token(t, tokenWriter), testCompany, "shots/screen", -1, 0)
	require.NoError(t, err)
	assert.Len(t, page.Chunks, 1, "a picture is one chunk")
}

// A path that is not an asset answers the not-found of a concept — a concept of another type is not an asset —
// and a bundle the token may not read is as unknown as an unknown one.
func TestFileRefusesWhatIsNotAnAsset(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	e := f.fileServer(t, 0)
	text := e.fails(toolFile, `{"bundle":"`+testCompany+`","path":"seed/one"}`)
	assert.Contains(t, text, "Error: "+toolFile+": not found: "+testCompany+"/seed/one")
	assert.Contains(t, text, "memory_attach answers the path of a file it stored as an asset")
	text = e.fails(toolFile, `{"bundle":"`+testCompany+`","path":"nowhere/at-all"}`)
	assert.Contains(t, text, "Error: "+toolFile+": not found: "+testCompany+"/nowhere/at-all")
	text = e.fails(toolFile, `{"bundle":"no-such-bundle","path":"shots/screen.png"}`)
	assert.Contains(t, text, "Error: "+toolFile+": "+service.ErrNoBundle.Error())
}

// A long text is fitted to the byte budget: a window of it, truncated named, next_offset where the rest starts
// and content_bytes the whole — and a call at that offset answers the rest, never a whole answer over the budget.
func TestFileFitsTheBudget(t *testing.T) {
	f := newFixture(t)
	f.seed(t)
	f.svc.SetFileDir(t.TempDir())
	const budget = 2048
	e := f.fileServer(t, budget)
	long := []byte(strings.Repeat("The harbour lights are on from the first of November.\n", 200))
	e.must(toolAttach, `{"bundle":"`+testCompany+`","path":"harbour/long.txt","content_base64":"`+
		base64.StdEncoding.EncodeToString(long)+`","mime_type":"text/plain"}`)

	got := e.must(toolFile, `{"bundle":"`+testCompany+`","path":"harbour/long"}`)
	assert.Equal(t, true, got["truncated"], "a long text is cut")
	next, ok := got["next_offset"].(float64)
	require.True(t, ok, "the answer says where the rest starts: %v", got)
	assert.Greater(t, int(next), 0)
	assert.Less(t, int(next), len(long))
	size, ok := got["content_bytes"].(float64)
	require.True(t, ok)
	assert.GreaterOrEqual(t, int(size), len(long), "the whole text's length")
	part, ok := got["content"].(string)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(string(long), part), "the window is the text's beginning")

	rest := e.must(toolFile, `{"bundle":"`+testCompany+`","path":"harbour/long","offset":`+strconv.Itoa(int(next))+`}`)
	assert.Equal(t, true, len(rest["content"].(string)) > 0, "the rest is answered from the offset")
	for _, w := range []map[string]any{got, rest} {
		assert.LessOrEqual(t, jsonBytes(w), budget, "no answer is over the byte budget")
	}
	text := e.fails(toolFile, `{"bundle":"`+testCompany+`","path":"harbour/long","offset":999999}`)
	assert.Contains(t, text, "Error: "+toolFile+": offset 999999 is past the end of the text")
}
