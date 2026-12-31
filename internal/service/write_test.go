package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// oneLine carries what the request wrote — a path, an error's text — into a
// warning of the log on one line: a line break in either would forge a line.
// Every carriage return and every line feed is replaced, so "\r\n" is two
// spaces — that keeps the two strings.ReplaceAll the sanitizer's shape.
func TestOneLinePutsAValueOnOneLine(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"a path untouched", "tasks/write-a-file.md", "tasks/write-a-file.md"},
		{"a path with a line feed", "tasks/one\ntwo.md", "tasks/one two.md"},
		{"a path with a carriage return and a line feed", "tasks/one\r\ntwo.md", "tasks/one  two.md"},
		{"an empty string", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, oneLine(tt.in))
		})
	}
}

// refusedStore stands for a database of the indexing: it lists pending chunks — a concept's own, or a
// batch's — and answers the vectors it is given with a refusal.
type refusedStore struct {
	countedStore
	pending []store.PendingChunk
	refusal error
	asks    int // how many times the vectors were asked to be stored
}

func (r *refusedStore) ListPendingChunksOf(context.Context, int64, string) ([]store.PendingChunk, error) {
	return r.pending, nil
}

func (r *refusedStore) ListPendingChunksAfter(context.Context, int, string, store.ChunkKey) ([]store.PendingChunk, error) {
	return r.pending, nil
}

func (r *refusedStore) SetChunkEmbeddings(context.Context, int64, int, string, []int, [][]float32) (int, error) {
	r.asks++
	return 0, r.refusal
}

// conceptPending is what a write lists for a concept of two chunks.
var conceptPending = []store.PendingChunk{
	{ConceptID: 7, Ord: 0, Version: 3, Text: "the first chunk"},
	{ConceptID: 7, Ord: 1, Version: 3, Text: "the second chunk"},
}

// The embedding of a concept after a write asks for its chunks' vectors once, together, and when the store
// refuses them the error names the concept around the pass's own word.
func TestAConceptsEmbeddingIsAskedOnceAndNamesTheStoreRefusal(t *testing.T) {
	st := &refusedStore{pending: conceptPending, refusal: errors.New("the write was refused")}
	svc := &Service{repo: st, embed: embedtest.NewFake(store.VectorDim)}
	err := svc.indexConcept(t.Context(), st, 7)
	require.EqualError(t, err, "index concept: store embeddings: the write was refused")
	assert.Equal(t, 1, st.asks, "a concept's chunks are stored together")
}

// shortProvider is a provider that answers fewer vectors than texts.
type shortProvider struct{ *embedtest.Fake }

func (*shortProvider) Embed(context.Context, []string, embed.Kind) ([][]float32, error) {
	return [][]float32{make([]float32, store.VectorDim)}, nil
}

// A provider that answers fewer vectors than texts is refused before the store is asked, with the pass's
// words: its count is the write's too.
func TestAConceptsEmbeddingRefusesAShortAnswerBeforeTheStore(t *testing.T) {
	st := &refusedStore{pending: conceptPending}
	svc := &Service{repo: st, embed: &shortProvider{embedtest.NewFake(store.VectorDim)}}
	err := svc.indexConcept(t.Context(), st, 7)
	require.EqualError(t, err, "index concept: store embeddings: 1 vectors for 2 chunks")
	assert.Zero(t, st.asks, "nothing is asked of the store")
}

// A pass that meets a store refusing the vectors of its batch ends with the store's refusal under the
// pass's own word, once.
func TestAPassNamesAStoreRefusalOnce(t *testing.T) {
	st := &refusedStore{pending: conceptPending, refusal: errors.New("the write was refused")}
	svc := &Service{repo: st, embed: embedtest.NewFake(store.VectorDim)}
	n, err := svc.IndexPending(t.Context(), 8)
	require.EqualError(t, err, "store embeddings: the write was refused")
	assert.Zero(t, n.Embedded)
}

// The one-concept form of the deprecation refuses a Task as the filter form does: a task's status is
// the task tools' to write. Nothing is written: the status and the version stand, and no
// concept.deprecate row.
func TestDeprecateByPathLeavesATaskAlone(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, taskPathA, "---\ntype: Task\ntitle: A\nstatus: open\n---\ndo it\n")
	require.NoError(t, err)
	before := len(auditEntries(t, repo))

	_, err = svc.DeprecateConcept(t.Context(), writer, f.slug, taskPathA, "")
	require.ErrorIs(t, err, errInvalidDeprecate)
	assert.Contains(t, err.Error(), "a task's status is the task tools' to write",
		"the sentence the filter form answers for a Task")

	v := mustGet(t, svc, writer, f.slug, taskPathA)
	assert.Equal(t, 1, v.Version, "a Task is never deprecated")
	assert.Equal(t, okf.TaskOpen, v.Status, "the status it stands at")
	assert.Equal(t, before, len(auditEntries(t, repo)), "a refused write writes no audit row")
	assert.Nil(t, auditOf(auditEntries(t, repo), store.ActionConceptDeprecate, taskPathA))
}
