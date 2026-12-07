package store

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// vectorWire counts the requests a call sends, and those among them whose
// body or answer carries the name of a chunk's vector — a name, never a
// value (AGENTS.md, rule 1).
type vectorWire struct {
	base http.RoundTripper

	// afterRead, when set, runs once the write's read is answered — the
	// moment between the read and the write — and is unset by that.
	afterRead func()

	mu   sync.Mutex
	reqs int
	vecs int
	rows int // the chunk rows the request bodies carried
}

func (v *vectorWire) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		if body, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	res, err := v.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	back, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(back))
	hook := func() func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		v.reqs++
		v.rows += rowsInBody(body)
		if bytes.Contains(body, []byte(`"embedding"`)) || bytes.Contains(back, []byte(`"embedding"`)) {
			v.vecs++
		}
		if shapeOf(body).name != "concept_read" {
			return nil
		}
		one := v.afterRead
		v.afterRead = nil
		return one
	}()
	if hook != nil {
		hook()
	}
	return res, nil
}

func (v *vectorWire) reset() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reqs, v.vecs, v.rows = 0, 0, 0
}

func (v *vectorWire) counts() (reqs, vecs int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.reqs, v.vecs
}

// chunkRows counts the chunk rows a request body carries: the objects with
// an `ord`, wherever they stand. A count, never a value.
func rowsInBody(body []byte) int {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return -1
	}
	var walk func(any) int
	walk = func(x any) int {
		switch t := x.(type) {
		case map[string]any:
			n := 0
			if _, ok := t["ord"].(float64); ok { // a row's ordinal is a number; a field's type is not
				n++
			}
			for _, y := range t {
				n += walk(y)
			}
			return n
		case []any:
			n := 0
			for _, y := range t {
				n += walk(y)
			}
			return n
		}
		return 0
	}
	return walk(v)
}

// idsOf is the ids of a concept's chunk nodes in the order of their ords.
func nodeIdsOf(rows []Row) []int64 {
	out := make([]int64, len(rows))
	for i := range rows {
		out[i] = rows[i].ID()
	}
	return out
}

// The chunking that is the stored one sends no row: a write that changes the
// body and keeps every chunk where it was carries no chunk row, marks no
// node and drops none — every node stays, with its vector — and no vector
// crosses the wire. The common edit costs its rows alone: a text that
// changed is a new node, its old one goes, and the rest are not named.
func TestTheStoredChunkingSendsNoRow(t *testing.T) {
	base := testdb.New(t)
	wire := &vectorWire{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: wire}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	r := New(client)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putConcept(t, r, kb, "a", "one", "two", "three")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1, 2}, [][]float32{unit(1), unit(2), unit(3)})
	require.NoError(t, err)
	require.Equal(t, 3, n)
	before := chunkNodes(t, r)
	require.Len(t, before, 3)

	same := func(body string, v int) {
		_, err := r.UpsertConceptIf(ctx, concept(kb.ID, "a", body), "agent", WriteOptions{ExpectedVersion: v, Chunks: []ChunkInput{
			{Ord: 0, Heading: "a", Text: "one"}, {Ord: 1, Heading: "a", Text: "two"}, {Ord: 2, Heading: "a", Text: "three"}}})
		require.NoError(t, err)
	}
	wire.reset()
	same("a, edited", 1)
	reqs, vecs := wire.counts()
	assert.Equal(t, 3, reqs, "the bundle's lookup, the read, the write")
	assert.Zero(t, vecs, "no vector crossed the wire, either way")
	assert.Zero(t, wire.rows, "and no chunk row")
	after := chunkNodes(t, r)
	require.Len(t, after, 3)
	assert.Equal(t, nodeIdsOf(before), nodeIdsOf(after), "every node stays")
	for i := range after {
		assert.False(t, after[i].Bool("pending"))
		assert.Equal(t, unit(i+1), after[i].Vec("embedding"))
		assert.Equal(t, i, after[i].Int("ord"))
	}

	// The common edit: `two` is written anew, `four` comes; `one` and
	// `three` are not named — their ordinals are the request's kept list.
	wire.reset()
	_, err = r.UpsertConceptIf(ctx, concept(kb.ID, "a", "a, edited again"), "agent", WriteOptions{ExpectedVersion: 2, Chunks: []ChunkInput{
		{Ord: 0, Heading: "a", Text: "one"}, {Ord: 1, Heading: "a", Text: "two, changed"}, {Ord: 2, Heading: "a", Text: "three"},
		{Ord: 3, Heading: "a", Text: "four"}}})
	require.NoError(t, err)
	reqs, vecs = wire.counts()
	assert.Equal(t, 3, reqs)
	assert.Zero(t, vecs)
	assert.Equal(t, 2, wire.rows, "the two rows that are no stored chunk")
	c := byText(chunkNodes(t, r))
	require.Len(t, c, 4)
	assert.Equal(t, before[0].ID(), c["one"].ID(), "a row that stays is the node it was")
	assert.Equal(t, unit(1), c["one"].Vec("embedding"))
	assert.Equal(t, before[2].ID(), c["three"].ID())
	assert.Equal(t, unit(3), c["three"].Vec("embedding"))
	assert.Nil(t, c["two, changed"].Vec("embedding"), "a text that changed is a new node, pending")
	assert.True(t, c["two, changed"].Bool("pending"))
	assert.Equal(t, 1, c["two, changed"].Int("ord"))
	assert.True(t, c["four"].Bool("pending"))
	assert.Equal(t, 3, c["four"].Int("ord"))

	// A stored text under another ordinal takes its node along: `three`
	// moves to the front, and the rest stay.
	kept := chunkNodes(t, r)
	slices.SortFunc(kept, func(a, b Row) int { return a.Int("ord") - b.Int("ord") })
	wire.reset()
	_, err = r.UpsertConceptIf(ctx, concept(kb.ID, "a", "a, edited anew"), "agent", WriteOptions{ExpectedVersion: 3, Chunks: []ChunkInput{
		{Ord: 0, Heading: "a", Text: "three"}, {Ord: 1, Heading: "a", Text: "one"},
		{Ord: 2, Heading: "a", Text: "two, changed"}, {Ord: 3, Heading: "a", Text: "four"}}})
	require.NoError(t, err)
	reqs, vecs = wire.counts()
	assert.Equal(t, 3, reqs)
	assert.Zero(t, vecs)
	c = byText(chunkNodes(t, r))
	require.Len(t, c, 4)
	assert.Equal(t, before[2].ID(), c["three"].ID(), "the node it was, under its new ordinal")
	assert.Equal(t, 0, c["three"].Int("ord"))
	assert.Equal(t, unit(3), c["three"].Vec("embedding"))
	assert.Equal(t, 1, c["one"].Int("ord"))
	assert.Equal(t, before[0].ID(), c["one"].ID())
}

// chunkNodes is a concept's chunk nodes as they stand — their ids, in the
// order of their ords.
func chunkNodes(t *testing.T, r *Repo) []Row {
	t.Helper()
	q := helix.ReadQuery("test_chunks")
	q.VarAs("k", helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq("key", helix.ExprVal("kb/a"))).
		Out(helixdb.EdgeHasChunk).ValueMap("$id", "ord", "text", "embedding", "embedding_model", "pending", "queued"))
	var out map[string]json.RawMessage
	require.NoError(t, r.read(t.Context(), q.Returning("k"), &out))
	rows, err := Rows(out["k"])
	require.NoError(t, err)
	slices.SortFunc(rows, func(a, b Row) int { return a.Int("ord") - b.Int("ord") })
	return rows
}

func byText(rows []Row) map[string]*Row {
	out := map[string]*Row{}
	for i := range rows {
		out[rows[i].Str("text")] = &rows[i]
	}
	return out
}

// A write asks for no vector and sends none back: its read sees the concept,
// its files and each chunk's ordinal, heading and text, and the request
// itself takes, for a row with a stored twin, ONE stored chunk of the lane's
// with its heading and text — kept as it stands, vector, model and flag with
// it, under the row's ordinal; a row with none is a new pending node; what
// no row took goes. It was a read of every vector and a write of every
// vector back, 4.2 KB a chunk each way.
func TestAWriteMovesNoVectorAndKeepsTheChunkNodes(t *testing.T) {
	base := testdb.New(t)
	wire := &vectorWire{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: wire}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	r := New(client)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putConcept(t, r, kb, "a", "same", "moved", "gone")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1, 2}, [][]float32{unit(1), unit(2), unit(3)})
	require.NoError(t, err)
	require.Equal(t, 3, n)
	before := chunkNodes(t, r)
	require.Len(t, before, 3)

	// A write's read carries each chunk's ordinal, heading and text, and
	// no vector; a read with them is for a reader.
	rd, err := r.readConceptOf(ctx, "kb/a")
	require.NoError(t, err)
	assert.True(t, rd.found)
	require.Len(t, rd.chunks, 3)
	for _, s := range rd.chunks {
		assert.Nil(t, s.vector)
		assert.Empty(t, s.model)
	}

	// `same` stays, `fresh` comes before `moved`, `gone` goes.
	wire.reset()
	edited, err := r.UpsertConceptIf(ctx, concept(kb.ID, "a", "a, edited"), "agent", WriteOptions{ExpectedVersion: 1, Chunks: []ChunkInput{
		{Ord: 0, Heading: "a", Text: "same"}, {Ord: 1, Heading: "a", Text: "fresh"}, {Ord: 2, Heading: "a", Text: "moved"}}})
	require.NoError(t, err)
	assert.Equal(t, 2, edited.Version)
	reqs, vecs := wire.counts()
	assert.Equal(t, 3, reqs, "the bundle's lookup, the read, the write")
	assert.Zero(t, vecs, "no vector crossed the wire, either way")

	after := chunkNodes(t, r)
	require.Len(t, after, 3)
	c := byText(after)
	assert.Equal(t, before[0].ID(), c["same"].ID(), "a chunk that did not change is the node it was")
	assert.Equal(t, 0, c["same"].Int("ord"))
	assert.Equal(t, unit(1), c["same"].Vec("embedding"))
	assert.Equal(t, "m", c["same"].Str("embedding_model"))
	assert.False(t, c["same"].Bool("pending"))
	assert.False(t, c["same"].Has("queued"), "and it has no place")
	assert.Equal(t, before[1].ID(), c["moved"].ID(), "a chunk that moved is the node it was, under its new ordinal")
	assert.Equal(t, 2, c["moved"].Int("ord"))
	assert.Equal(t, unit(2), c["moved"].Vec("embedding"))
	assert.False(t, c["moved"].Bool("pending"))
	assert.NotContains(t, []int64{before[0].ID(), before[1].ID(), before[2].ID()}, c["fresh"].ID(), "a new text is a new node")
	assert.Equal(t, 1, c["fresh"].Int("ord"))
	assert.Nil(t, c["fresh"].Vec("embedding"))
	assert.True(t, c["fresh"].Bool("pending"))
	assert.Equal(t, "kb/a 000001", c["fresh"].Str("queued"))
	assert.NotContains(t, byText(after), "gone", "a text that left is gone with its node")
	pending := r.mustPendingOf(t, res.ID, "m")
	require.Len(t, pending, 1)
	assert.Equal(t, 1, pending[0].Ord)
	assert.Equal(t, 2, pending[0].Version, "cut from version 2")

	// A kept chunk that stays pending — its vector another model's, flagged
	// at the listing's adoption — keeps that vector and takes its new place.
	n, err = r.SetChunkEmbeddings(ctx, res.ID, 2, "old", []int{1}, [][]float32{unit(4)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	page, err := r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 1, "`fresh` alone is the old model's")
	assert.Equal(t, 1, page[0].Ord)
	moved, err := r.UpsertConceptIf(ctx, concept(kb.ID, "a", "a, edited again"), "agent", WriteOptions{Chunks: []ChunkInput{
		{Ord: 0, Heading: "a", Text: "moved"}, {Ord: 1, Heading: "a", Text: "same"}, {Ord: 2, Heading: "a", Text: "fresh"}}})
	require.NoError(t, err)
	assert.Equal(t, 3, moved.Version)
	c = byText(chunkNodes(t, r))
	require.Len(t, c, 3)
	assert.Equal(t, 2, c["fresh"].Int("ord"))
	assert.True(t, c["fresh"].Bool("pending"), "still to be made again")
	assert.Equal(t, unit(4), c["fresh"].Vec("embedding"), "and it keeps the vector until then")
	assert.Equal(t, "old", c["fresh"].Str("embedding_model"))
	assert.Equal(t, "kb/a 000002", c["fresh"].Str("queued"), "under the ordinal it moved to")
	assert.Equal(t, before[1].ID(), c["moved"].ID(), "the node it was, at the front now")
	assert.Equal(t, 0, c["moved"].Int("ord"))
	assert.Equal(t, unit(2), c["moved"].Vec("embedding"))
	assert.Equal(t, before[0].ID(), c["same"].ID())
	assert.Equal(t, 1, c["same"].Int("ord"))
	page, err = r.ListPendingChunks(ctx, 10, "m")
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, ChunkKey{ConceptID: res.ID, Ord: 2}, ChunkKey{page[0].ConceptID, page[0].Ord})
	assert.Equal(t, 3, page[0].Version)
}

// A row takes one stored chunk: a text the new file has twice, stored once,
// keeps the stored node under one row and makes the other a new pending node
// — never the same node under two rows.
func TestARowTakesOneStoredChunkOnce(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putConcept(t, r, kb, "a", "one", "two", "three")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1}, [][]float32{unit(1), unit(2)})
	require.NoError(t, err)
	require.Equal(t, 2, n)
	before := chunkNodes(t, r)
	require.Len(t, before, 3)

	// `three` goes; `two` stands twice.
	_, err = r.UpsertConceptIf(ctx, concept(kb.ID, "a", "a, edited"), "agent", WriteOptions{Chunks: []ChunkInput{
		{Ord: 0, Heading: "a", Text: "one"}, {Ord: 1, Heading: "a", Text: "two"}, {Ord: 2, Heading: "a", Text: "two"}}})
	require.NoError(t, err)
	rows := chunkNodes(t, r)
	require.Len(t, rows, 3)
	assert.Equal(t, before[0].ID(), rows[0].ID(), "`one` is the node it was")
	kept, fresh := rows[1], rows[2]
	assert.Equal(t, before[1].ID(), kept.ID(), "the first row of `two` takes the stored chunk")
	assert.Equal(t, unit(2), kept.Vec("embedding"))
	assert.False(t, kept.Bool("pending"))
	assert.False(t, kept.Has("queued"))
	assert.NotEqual(t, kept.ID(), fresh.ID(), "the second row of it is another node")
	assert.Nil(t, fresh.Vec("embedding"), "a new one: pending, with a place")
	assert.True(t, fresh.Bool("pending"))
	assert.Equal(t, "kb/a 000002", fresh.Str("queued"))
	pending := r.mustPendingOf(t, res.ID, "m")
	require.Len(t, pending, 1)
	assert.Equal(t, 2, pending[0].Ord)
}

// A write whose read found the concept carries no create lane when no version
// is expected: the lane would stand beside the update one and be refused, and
// the engine walked its rows — every row of the stored chunking — for
// nothing. So the stored chunking sends no row with or without an expected
// version, and a write on a bundle the caller holds is two requests. A
// concept removed between the read and the write is read again and made by
// the create lane then: one round more, every chunk a new pending node.
func TestNoCreateLaneOnceTheReadFoundTheConcept(t *testing.T) {
	base := testdb.New(t)
	wire := &vectorWire{base: http.DefaultTransport}
	client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: wire}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	r := New(client)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	res := putConcept(t, r, kb, "a", "one", "two", "three")
	n, err := r.SetChunkEmbeddings(ctx, res.ID, 1, "m", []int{0, 1, 2}, [][]float32{unit(1), unit(2), unit(3)})
	require.NoError(t, err)
	require.Equal(t, 3, n)
	before := chunkNodes(t, r)
	require.Len(t, before, 3)
	stored := []ChunkInput{
		{Ord: 0, Heading: "a", Text: "one"}, {Ord: 1, Heading: "a", Text: "two"}, {Ord: 2, Heading: "a", Text: "three"}}

	// No version expected: the read and the write, no row, no vector.
	wire.reset()
	out, err := r.UpsertConceptIn(ctx, concept(kb.ID, "a", "a, edited"), kb, "agent", WriteOptions{Chunks: stored})
	require.NoError(t, err)
	assert.False(t, out.Created)
	assert.True(t, out.Changed)
	assert.Equal(t, 2, out.Version)
	reqs, vecs := wire.counts()
	assert.Equal(t, 2, reqs, "the read and the write: no bundle's page for a bundle the caller holds")
	assert.Zero(t, vecs, "no vector crossed the wire, either way")
	assert.Zero(t, wire.rows, "and no chunk row: the request carries no create lane")
	after := chunkNodes(t, r)
	require.Len(t, after, 3)
	assert.Equal(t, nodeIdsOf(before), nodeIdsOf(after), "every node stays")
	for i := range after {
		assert.False(t, after[i].Bool("pending"))
		assert.Equal(t, unit(i+1), after[i].Vec("embedding"))
		assert.Equal(t, i, after[i].Int("ord"))
	}

	// Removed between the read and the write: the write binds no lane, the
	// concept is read again — nothing there — and made by the create lane.
	plain, err := helixdb.New(base.URL())
	require.NoError(t, err)
	t.Cleanup(func() { _ = plain.Close() })
	other := New(plain)
	wire.reset()
	wire.afterRead = func() {
		gone, kept, err := other.DeleteConceptsNotIn(ctx, kb.ID, nil, nil)
		require.NoError(t, err)
		assert.EqualValues(t, 1, gone)
		assert.Zero(t, kept)
	}
	made, err := r.UpsertConceptIn(ctx, concept(kb.ID, "a", "a, edited anew"), kb, "agent", WriteOptions{Chunks: stored})
	require.NoError(t, err)
	assert.True(t, made.Created, "made by the create lane, on the second read")
	assert.Equal(t, 1, made.Version)
	reqs, vecs = wire.counts()
	assert.Equal(t, 4, reqs, "a read and a write, twice")
	assert.Zero(t, vecs)
	assert.Equal(t, 3, wire.rows, "the three rows of the create lane alone")
	fresh := chunkNodes(t, r)
	require.Len(t, fresh, 3)
	for i := range fresh {
		assert.Equal(t, i, fresh[i].Int("ord"))
		assert.True(t, fresh[i].Bool("pending"), "a new node: nothing of the old ones stays")
		assert.Nil(t, fresh[i].Vec("embedding"))
	}
}
