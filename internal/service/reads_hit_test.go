package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// errStatement is a read of the counters that failed, as the store answers it.
var errStatement = errors.New("the statement failed")

// noPathReads is the store with one statement that fails: the read of a path's counters.
type noPathReads struct{ store.Store }

func (noPathReads) PathReads(context.Context, string, []string) (map[string]store.Reads, error) {
	return nil, errStatement
}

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

	reads, err := svc.HitReads(t.Context(), reader, res)
	require.NoError(t, err)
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
		// The three the console shows, and no more: the stamps and the rank weight stay on the concept's route.
		assert.Equal(t, HitRead{Opened: v.Reads.Opened, Shown: v.Reads.ShownVector + v.Reads.ShownWord, Use: v.Reads.Use}, *reads[i],
			"%s: the same counters as the concept's route", path)
		assert.Equal(t, int64(1), reads[i].Opened, "the opening among them")
		assert.Equal(t, int64(1), reads[i].Shown, "the search's show among them, by the words")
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
	theirs, err := svc.HitReads(t.Context(), stranger, res)
	require.NoError(t, err, "a hit outside the token's bundles is no error")
	for i := range res.Hits {
		assert.Nil(t, theirs[i], "%s is outside the token's bundles", res.Hits[i].Path)
	}

	// A search that found nothing has nothing to read: an empty answer, never a nil one.
	none := &Result{}
	empty, err := svc.HitReads(t.Context(), reader, none)
	require.NoError(t, err)
	assert.Empty(t, empty)

	// A read that fails is an error and answers no reads — the console says «Counters unavailable», never «never
	// opened» —, is one warn line of how many hits lost their counters, and writes nothing: the counts and the audit
	// head stand as they were.
	var logs bytes.Buffer
	broken := New(&noPathReads{Store: repo}, nil, slog.New(slog.NewTextHandler(&logs, nil)), Config{})
	rows, head := readRows(t, repo, ids...), auditHead(t, repo)
	lost, err := broken.HitReads(t.Context(), reader, res)
	require.ErrorIs(t, err, errStatement)
	assert.Nil(t, lost, "no hit carries its reads")
	assert.Equal(t, 1, bytes.Count(logs.Bytes(), []byte("a hit's reads not answered")), "one line: %s", logs.String())
	assert.Contains(t, logs.String(), fmt.Sprintf("lost=%d", len(res.Hits)), "the count, never a text")
	assert.Equal(t, rows, readRows(t, repo, ids...), "a failed read grows no count")
	assert.Equal(t, head, auditHead(t, repo), "and writes no audit row")
}

// auditHead is the change feed's head.
func auditHead(t *testing.T, repo store.Store) int64 {
	t.Helper()
	head, err := repo.AuditHead(t.Context())
	require.NoError(t, err)
	return head
}
