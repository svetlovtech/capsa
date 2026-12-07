package store

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	helix "github.com/helixdb/helix-db/sdks/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The lanes of a write, as the probes measured them (godump/wshape): a
// lookup that finds nothing lets the create lane through and refuses it the
// next time; an update lane holds the rows at the version the read saw; a
// stale lane is empty and writes nothing; a projection inside the request
// reads what the entries before it wrote.
func TestWriteLanes(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	key := "kb/notes/a"

	put := func() *writeBatch {
		w := newWrite("put")
		k := w.Str("_key", key)
		w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, k)
		w.Create("n", "c", helixdb.LabelConcept, helix.Props{
			helix.Prop(conceptKeyProp, k), helix.Prop(extraVersion, helix.ExprVal(int64(1))),
			helix.Prop("title", helix.ExprVal("one")), helix.Prop("created_at", helix.ExprTimestamp()),
		})
		return w
	}
	ans := mustSend(t, r, put())
	assert.False(t, ans.Has("c"), "nothing was there")
	assert.True(t, ans.Has("n"), "the create lane wrote")
	id, ok := ans.ID("n")
	require.True(t, ok)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept))

	ans = mustSend(t, r, put())
	assert.True(t, ans.Has("c"), "the lookup found it")
	assert.False(t, ans.Has("n"), "the create lane is refused")
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept), "and nothing changed")

	update := func(expected, next int64) *writeBatch {
		w := newWrite("update")
		w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, w.Str("_key", key))
		w.When("u", "c", Of("c", helix.PredEq(extraVersion, w.I64("_expected", expected))))
		w.Set("s", "u", "u", helix.Props{
			helix.Prop("title", w.Str("_title", textTwo)), helix.Prop(extraVersion, w.I64("_new", next)),
			helix.Prop("updated_at", helix.ExprTimestamp()),
		})
		// The read inside the request sees the set: what an answer is read from.
		w.Project("v", "u", "$id", extraVersion, "title")
		return w
	}
	ans = mustSend(t, r, update(1, 2))
	require.True(t, ans.Has("u"))
	assert.True(t, ans.Has("s"))
	row, found, err := ans.Row("v")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, id, row.ID())
	assert.Equal(t, int64(2), row.Int64(extraVersion), "read back after the set, in the same request")
	assert.Equal(t, textTwo, row.Str("title"))
	require.NoError(t, row.Err())

	ans = mustSend(t, r, update(1, 3))
	assert.False(t, ans.Has("u"), "a stale version: the lane is empty")
	assert.False(t, ans.Has("s"))
	assert.Equal(t, 0, ans.Len("v"))
	stored, found, err := r.One(ctx, helixdb.LabelConcept, conceptKeyProp, key, extraVersion, "title")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(2), stored.Int64(extraVersion), "nothing was written over it")
	assert.Equal(t, textTwo, stored.Str("title"))
}

// What hangs under a concept is replaced inside its write: the old children
// are dropped through the relationship stream of the lane's node, the new
// ones are written by a for_each with the edge inside its body. An empty
// array writes nothing and the entry after it still runs; a lane that is
// empty writes no children either.
func TestChildrenReplacedInsideTheWrite(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	w := newWrite("concept")
	w.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{helix.Prop(conceptKeyProp, helix.ExprVal("kb/a")), helix.Prop(extraVersion, helix.ExprVal(int64(1)))}))
	mustSend(t, r, w)

	chunks := func(name string, texts ...string) *writeBatch {
		w := newWrite(name)
		rows := make([]map[string]any, len(texts))
		for i, text := range texts {
			rows[i] = map[string]any{chunkOrdProp: int64(i), chunkHeadingProp: "", chunkTextProp: text}
		}
		w.Rows("_chunks", rows, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{
			chunkOrdProp: helix.ParamTypeI64(), chunkHeadingProp: helix.ParamTypeString(), chunkTextProp: helix.ParamTypeString(),
		}))
		w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/a"))
		w.Children("_chunks", "c", helixdb.LabelChunk, helixdb.EdgeHasChunk, helix.Props{
			helix.Prop(chunkOrdProp, helix.ExprParam(chunkOrdProp)), helix.Prop(chunkHeadingProp, helix.ExprParam(chunkHeadingProp)), helix.Prop(chunkTextProp, helix.ExprParam(chunkTextProp)),
		})
		return w
	}
	mustSend(t, r, chunks(textThree, "first", "second", "third"))
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelChunk))
	assert.Equal(t, int64(3), countEdges(ctx, t, r, helixdb.EdgeHasChunk))

	// Replaced: the old ones dropped through the lane's node FIRST — the
	// entries run in order, and a drop takes what exists when it runs —
	// then the new ones written, in the same request.
	w = newWrite("replaced")
	w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/a"))
	w.DropChildren("_old", "c", "c", helixdb.EdgeHasChunk)
	w.Rows("_chunks", []map[string]any{{chunkOrdProp: int64(0), chunkHeadingProp: "", chunkTextProp: "second"}, {chunkOrdProp: int64(1), chunkHeadingProp: "", chunkTextProp: "fourth"}},
		helix.ParamTypeObjectFields(map[string]helix.QueryParamType{chunkOrdProp: helix.ParamTypeI64(), chunkHeadingProp: helix.ParamTypeString(), chunkTextProp: helix.ParamTypeString()}))
	w.Children("_chunks", "c", helixdb.LabelChunk, helixdb.EdgeHasChunk, helix.Props{
		helix.Prop(chunkOrdProp, helix.ExprParam(chunkOrdProp)), helix.Prop(chunkHeadingProp, helix.ExprParam(chunkHeadingProp)), helix.Prop(chunkTextProp, helix.ExprParam(chunkTextProp)),
	})
	mustSend(t, r, w)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelChunk), "three gone, two written")
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeHasChunk))
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept), "the concept stays")

	// An empty array: nothing written, and the entry after it still runs.
	w = chunks("none")
	w.Set("_touched", "c", "c", helix.Props{helix.Prop("title", helix.ExprVal("touched"))})
	mustSend(t, r, w)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelChunk))
	touched, found, err := r.One(ctx, helixdb.LabelConcept, conceptKeyProp, "kb/a", "title")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "touched", touched.Str("title"))

	// A lane that found nothing writes no children — the for_each's source
	// is empty, and its body adds nothing.
	w = newWrite("refused")
	w.Rows("_chunks", []map[string]any{{chunkOrdProp: int64(0), chunkHeadingProp: "", chunkTextProp: "fifth"}},
		helix.ParamTypeObjectFields(map[string]helix.QueryParamType{chunkOrdProp: helix.ParamTypeI64(), chunkHeadingProp: helix.ParamTypeString(), chunkTextProp: helix.ParamTypeString()}))
	w.Lookup("c", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/nowhere"))
	w.Children("_chunks", "c", helixdb.LabelChunk, helixdb.EdgeHasChunk, helix.Props{helix.Prop(chunkTextProp, helix.ExprParam(chunkTextProp))})
	mustSend(t, r, w)
	assert.Equal(t, int64(2), countNodes(ctx, t, r, helixdb.LabelChunk))
}

// An edge is removed alone — and the other form deletes the nodes it led
// to, which is the trap the write names (doc.go, rule 8). A link whose
// target is not stored is not an edge.
func TestEdgesAreRemovedAlone(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	w := newWrite("concepts")
	for _, key := range []string{"kb/a", "kb/b", "kb/c"} {
		w.Bind("n"+key[len("kb/"):], helix.G().AddN(helixdb.LabelConcept, helix.Props{helix.Prop(conceptKeyProp, helix.ExprVal(key)), helix.Prop(extraVersion, helix.ExprVal(int64(1)))}))
	}
	mustSend(t, r, w)

	link := func() {
		w := newWrite("links")
		w.Lookup("a", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/a"))
		w.Rows("_links", []map[string]any{
			{conceptKeyProp: "kb/b", kindProp: kindLink}, {conceptKeyProp: "kb/c", kindProp: kindSource}, {conceptKeyProp: "kb/nowhere", kindProp: kindLink},
		}, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{conceptKeyProp: helix.ParamTypeString(), kindProp: helix.ParamTypeString()}))
		w.Each("_links", func(b *writeBody) {
			b.Bind("t", helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq(conceptKeyProp, helix.ExprParam(conceptKeyProp))))
			b.When("e", "t", helix.G().N(helix.NodeVar("a")).AddE(helixdb.EdgeLinks, helix.NodeVar("t"),
				helix.Props{helix.Prop(kindProp, helix.ExprParam(kindProp))}))
		})
		mustSend(t, r, w)
	}
	link()
	assert.Equal(t, int64(2), countEdges(ctx, t, r, helixdb.EdgeLinks), "two targets stored, one not: two edges")
	kinds, err := r.client.Cypher(ctx, "kinds", "MATCH ()-[r:"+helixdb.EdgeLinks+"]->() RETURN r.kind AS kind ORDER BY kind", nil)
	require.NoError(t, err)
	require.Len(t, kinds.Rows, 2)

	w = newWrite("drop_edges")
	w.Lookup("a", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/a"))
	w.DropEdges("_old", "a", "a", helixdb.EdgeLinks)
	ans := mustSend(t, r, w)
	assert.True(t, ans.Has("a"))
	assert.Equal(t, "[]", string(ans.raw["_old"]), "a drop answers nothing")
	assert.Zero(t, countEdges(ctx, t, r, helixdb.EdgeLinks))
	assert.Equal(t, int64(3), countNodes(ctx, t, r, helixdb.LabelConcept), "the neighbours stay")

	// The trap, on purpose: Drop() over the relationship deletes the target.
	link()
	w = newWrite("the_trap")
	w.Lookup("a", helixdb.LabelConcept, conceptKeyProp, helix.ExprVal("kb/a"))
	w.DropChildren("_gone", "a", "a", helixdb.EdgeLinks)
	mustSend(t, r, w)
	assert.Equal(t, int64(1), countNodes(ctx, t, r, helixdb.LabelConcept), "b and c are gone with the edges")
}

// A body above 15 MiB is answered before anything is sent: the server takes
// 16, and the encoder writes `<` as six bytes.
func TestAWriteTooLargeIsNotSent(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	w := newWrite("huge")
	w.Bind("n", helix.G().AddN(helixdb.LabelConcept, helix.Props{
		helix.Prop(conceptKeyProp, helix.ExprVal("kb/huge")), helix.Prop("body", w.Str("_body", strings.Repeat("<", 4<<20))),
	}))
	_, err := r.Send(ctx, w)
	require.ErrorIs(t, err, ErrRequestTooLarge)
	require.ErrorContains(t, err, "24.0 MiB of at most 15")
	assert.Zero(t, countNodes(ctx, t, r, helixdb.LabelConcept), "nothing reached the server")

	// What measures is the body on the wire, not the value: the same four
	// mebibytes of a plain character are under the line.
	w = newWrite("plain")
	w.Bind("n", helix.G().AddN(helixdb.LabelConcept, helix.Props{helix.Prop(conceptKeyProp, helix.ExprVal("kb/plain")), helix.Prop("body", w.Str("_body", strings.Repeat("a", 4<<20)))}))
	req, err := w.request()
	require.NoError(t, err)
	body, err := helix.MarshalRequest(req)
	require.NoError(t, err)
	assert.Less(t, len(body), maxRequestBytes)
}

// A building mistake is the caller's: it is named before anything is sent.
func TestABuildingMistakeIsNotSent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	c, err := helixdb.New(srv.URL)
	require.NoError(t, err)
	r := New(c)

	for name, build := range map[string]func(w *writeBatch){
		"a variable bound twice": func(w *writeBatch) {
			w.Bind("n", helix.G().AddN(helixdb.LabelConcept, helix.Props{}))
			w.Bind("n", helix.G().AddN(helixdb.LabelConcept, helix.Props{}))
		},
		"a parameter declared twice": func(w *writeBatch) {
			w.Str("id", "one")
			w.Str("id", textTwo)
		},
		"an audit row without its counter": func(w *writeBatch) {
			w.AuditIf("u", AuditRow{}, nil, "", nil)
		},
		"an audit row under another lane": func(w *writeBatch) {
			w.Lookup("_t", helixdb.LabelToken, "id", helix.ExprVal("x"))
			w.CounterIf("_t", helixdb.AuditCounter)
			w.AuditIf(slugOther, AuditRow{}, nil, "", nil)
		},
		"no traversal": func(w *writeBatch) {
			w.Bind("n", nil)
		},
		"a detail that does not marshal": func(w *writeBatch) {
			w.CounterIf("", helixdb.AuditCounter)
			w.AuditIf("", AuditRow{}, nil, "", map[string]any{"made": make(chan int)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWrite("mistake")
			build(w)
			_, err := r.Send(t.Context(), w)
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrRequestTooLarge)
		})
	}
	assert.Zero(t, hits.Load(), "no request left the client")
}

// answer is what the fake server answers to one request.
type answer struct {
	status  int
	code    string
	msg     string // the server's text; "fake: <code>" when empty
	durable string // the value of X-Helix-Await-Durable the request carried; "-" when none
}

// fakeServer answers POST /v2/query with the answers in order, then with a
// success, and records what each request carried.
func fakeServer(t *testing.T, answers ...answer) (*helixdb.Client, *[]answer) {
	t.Helper()
	var mu sync.Mutex
	var seen []answer
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/query" {
			http.NotFound(w, r)
			return
		}
		durable := r.Header.Get("X-Helix-Await-Durable")
		if durable == "" {
			durable = "-"
		}
		mu.Lock()
		i := len(seen)
		seen = append(seen, answer{durable: durable})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if i >= len(answers) {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if answers[i].code == "" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(answers[i].status)
		msg := answers[i].msg
		if msg == "" {
			msg = "fake: " + answers[i].code
		}
		body, _ := json.Marshal(map[string]any{"error": answers[i].code, "msg": msg, "retryable": answers[i].code == codeTransactionConflict})
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	c, err := helixdb.New(srv.URL)
	require.NoError(t, err)
	return c, &seen
}

func tokenWrite() *writeBatch {
	w := newWrite("fake_token")
	w.Bind("_t", helix.G().AddN(helixdb.LabelToken, helix.Props{helix.Prop("id", w.Str("_id", newUUID())), helix.Prop("name", w.Str("_name", actorAgent))}))
	return w
}

// The write sender sends the whole request again while the server answers a
// transaction conflict, and nothing else; a conflict that outlives the
// attempts is a ConflictError (ErrConflict); a unique violation is a
// UniqueViolationError naming its index; and only Unawaited sends the header.
func TestSendRetriesAConflictAlone(t *testing.T) {
	ctx := t.Context()
	conflict := answer{status: http.StatusConflict, code: codeTransactionConflict}
	// What the server writes (v0.0.21): the value is hashed in its text.
	duplicate := answer{status: http.StatusConflict, code: "unique_constraint_violation",
		msg: "db error: Unique constraint violated for " + helixdb.LabelToken + ".name on value <hashed secondary value>: existing node 6018, attempted node 6019"}

	t.Run("two conflicts, then a success: three sends", func(t *testing.T) {
		c, seen := fakeServer(t, conflict, conflict)
		r := New(c)
		r.retry = helixdb.RetryPolicy{Attempts: 5, Base: time.Millisecond, Max: 2 * time.Millisecond}
		_, err := r.Send(ctx, tokenWrite())
		require.NoError(t, err)
		assert.Len(t, *seen, 3, "sent again after each conflict, and no more")
	})
	t.Run("a conflict that outlives the attempts", func(t *testing.T) {
		answers := make([]answer, 10)
		for i := range answers {
			answers[i] = conflict
		}
		c, seen := fakeServer(t, answers...)
		r := New(c)
		r.retry = helixdb.RetryPolicy{Attempts: 4, Base: time.Millisecond, Max: 2 * time.Millisecond}
		_, err := r.Send(ctx, tokenWrite())
		var ce *ConflictError
		require.ErrorAs(t, err, &ce)
		require.ErrorIs(t, err, ErrConflict)
		assert.Equal(t, 4, ce.Attempts)
		assert.Len(t, *seen, 4, "sent the bounded number of times, and no more")
		assert.True(t, helixdb.IsConflict(ce.Err), "the server's text is kept")
	})
	t.Run("a unique violation is typed, and names the index", func(t *testing.T) {
		c, seen := fakeServer(t, duplicate)
		r := New(c)
		w := tokenWrite()
		_, err := r.Send(ctx, w)
		var uv *UniqueViolationError
		require.ErrorAs(t, err, &uv)
		assert.Equal(t, helixdb.IdxTokenName, uv.Index)
		assert.Len(t, *seen, 1, "never sent again: it fails again unchanged")
		assert.ErrorContains(t, err, "the index token.name refused a value that is already there")
	})
	t.Run("a server failure is not sent again", func(t *testing.T) {
		c, seen := fakeServer(t, answer{status: http.StatusInternalServerError, code: "internal_error"})
		r := New(c)
		_, err := r.Send(ctx, tokenWrite())
		require.Error(t, err)
		assert.False(t, helixdb.IsConflict(err))
		assert.Len(t, *seen, 1)
	})
	t.Run("awaited by default; unawaited only when asked", func(t *testing.T) {
		c, seen := fakeServer(t)
		r := New(c)
		_, err := r.Send(ctx, tokenWrite())
		require.NoError(t, err)
		_, err = r.Send(ctx, tokenWrite(), Unawaited())
		require.NoError(t, err)
		_, err = r.Send(ctx, tokenWrite())
		require.NoError(t, err)
		require.Len(t, *seen, 3)
		assert.Equal(t, []string{"true", "false", "true"}, []string{(*seen)[0].durable, (*seen)[1].durable, (*seen)[2].durable})
	})
}

// A sequence of requests writes unawaited and ends with one awaited write:
// the last makes the earlier ones durable with it. Measured on a server of
// the test's own that flushes its log every 200 ms. An awaited write waits
// for the next flush — anywhere from nothing to a whole interval — so five
// awaited writes in a row span at least four intervals, where a hundred
// unawaited ones followed by one awaited take a few intervals in all: about
// one. The numbers are logged, and the bounds are wide.
func TestAnUnawaitedSequenceEndsInOneInterval(t *testing.T) {
	const interval = 200 * time.Millisecond
	c := testdb.Another(t, testdb.FlushEvery(interval))
	r := New(c)
	ctx := t.Context()

	write := func(opts ...SendOption) time.Duration {
		start := time.Now()
		w := newWrite(auditSeqProp)
		w.Bind("n", helix.G().AddN("TestSequence", helix.Props{helix.Prop(conceptKeyProp, w.Str("_key", newUUID()))}))
		_, err := r.Send(ctx, w, opts...)
		require.NoError(t, err)
		return time.Since(start)
	}
	// The control: every write awaited, each waiting for a flush of its own.
	start := time.Now()
	for range 5 {
		write()
	}
	awaited := time.Since(start)
	t.Logf("five awaited writes: %v in all", awaited)
	require.GreaterOrEqual(t, awaited, 7*interval/2, "four flushes at least pass between five awaited writes")

	// The sequence: a hundred unawaited, then the last one awaited.
	const n = 100
	nodes := int64(5)
	start = time.Now()
	for range n {
		write(Unawaited())
	}
	last := write() // the last request of a sequence is awaited
	total := time.Since(start)
	nodes += n + 1
	t.Logf("%d unawaited writes and one awaited: %v in all (the awaited one alone %v)", n, total, last)
	require.Less(t, total, time.Duration(2*n/5)*interval, "a few intervals in all, not a hundred")
	require.Equal(t, nodes, countNodes(ctx, t, r, "TestSequence"), "every write of the sequence is in the graph")
}

// A touch records use, not knowledge, and is never awaited (doc.go, "A
// sequence of requests" — the exception; step H1b): the header of its one
// request says false.
func TestTouchTokenIsNeverAwaited(t *testing.T) {
	c, seen := fakeServer(t)
	r := New(c)
	require.NoError(t, r.TouchToken(t.Context(), "00000000-0000-0000-0000-000000000000"))
	require.Len(t, *seen, 1)
	assert.Equal(t, "false", (*seen)[0].durable)
}
