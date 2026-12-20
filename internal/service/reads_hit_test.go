package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A search's hits carry their reads after the search: each as the concept's route answers them, a concept never read
// with none, and a token restricted to other bundles answered none for a hit outside them. The read writes nothing.
func TestHitReadsAnswerASearchHitsReadsAsTheConceptRouteDoesAndWriteNothing(t *testing.T) {
	svc, repo, reader, ids := readable(t)
	res, err := svc.Search(t.Context(), reader, &Query{Text: "backup", Bundle: "kb", Mode: ModeWord})
	require.NoError(t, err)
	require.NotEmpty(t, res.Hits)
	shown := res.Hits[0].Path
	_, err = svc.OpenConcept(t.Context(), reader, "kb", shown)
	require.NoError(t, err)
	before := readRows(t, repo, ids...)
	head, err := repo.AuditHead(t.Context())
	require.NoError(t, err)

	reads := svc.HitReads(t.Context(), reader, res)
	require.Len(t, reads, len(res.Hits))
	for i := range res.Hits {
		path := res.Hits[i].Path
		if path != shown {
			assert.Nil(t, reads[i], "%s was never read", path)
			continue
		}
		v, err := svc.GetConcept(t.Context(), reader, "kb", path)
		require.NoError(t, err)
		svc.Inspected(t.Context(), v)
		require.NotNil(t, v.Reads, "the concept's route answers the reads")
		assert.Equal(t, v.Reads, reads[i], "%s: the same counters as the concept's route", path)
		assert.Equal(t, int64(1), reads[i].Opened, "the opening among them")
		assert.Equal(t, int64(1), reads[i].ShownWord, "the search's show among them")
		require.NotNil(t, reads[i].LastOpenedAt)
	}
	assert.Equal(t, before, readRows(t, repo, ids...), "the read of the counters grows no count")
	after, err := repo.AuditHead(t.Context())
	require.NoError(t, err)
	assert.Equal(t, head, after, "and writes no audit row")

	// A token given another bundle alone: the hit's bundle is outside it, and its reads are answered none.
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err = svc.PutConcept(t.Context(), writer, "another", "note", "---\ntype: Note\n---\nelsewhere\n")
	require.NoError(t, err)
	stranger := restrictedToken(t, svc, "hit-reads", []string{"another"})
	for i := range res.Hits {
		assert.Nil(t, svc.HitReads(t.Context(), stranger, res)[i], "%s is outside the token's bundles", res.Hits[i].Path)
	}

	// A search that found nothing has nothing to read: an empty answer, never a nil one.
	none := &Result{}
	assert.Empty(t, svc.HitReads(t.Context(), reader, none))
}
