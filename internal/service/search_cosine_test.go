package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// A hit's cosine is the vector leg's, before the fusion or the lexical boost changed its score: every
// hit in the vector mode, the vector leg's hits alone in the hybrid — nil for a hit the words alone
// placed — and none in the word mode. The mirror of a create (NearOf) reads it. This test runs on a
// server of its own.
func TestSearchHitCarriesTheCosineOfTheVectorLeg(t *testing.T) {
	fake := embedtest.NewFake(store.VectorDim)
	svc, _ := newService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "kb", fixtureDeploy, "---\ntype: Playbook\n---\nДеплой идёт через ansible\n")
	require.NoError(t, err)
	// This write's chunks stay pending: the provider fails while it is made.
	fake.Err = errors.New("provider down")
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "notes/waiting", "---\ntype: Note\n---\nДеплой идёт через ansible, а этот файл ждёт вектор\n")
	require.NoError(t, err)
	fake.Err = nil

	for _, tc := range []struct {
		asked, answered string
		vectored        string
	}{
		{ModeVector, ModeVector, fixtureDeploy},
		{ModeHybrid, ModeHybrid, fixtureDeploy},
		{ModeWord, modeFTS, ""},
	} {
		res, err := svc.Search(t.Context(), writer, &Query{Text: fixtureDeployAnsibleRu, Bundle: "kb", Mode: tc.asked})
		require.NoError(t, err)
		require.Equal(t, tc.answered, res.Mode)
		require.NotEmpty(t, res.Hits)
		var seen bool
		for _, h := range res.Hits {
			if h.Path == tc.vectored {
				require.NotNil(t, h.Cosine, "%s: %s carries the cosine its leg measured", tc.asked, h.Path)
				assert.LessOrEqual(t, *h.Cosine, float32(1), "a cosine, never above 1")
				seen = true
				continue
			}
			assert.Nil(t, h.Cosine, "%s: %s is not the vector leg's", tc.asked, h.Path)
		}
		if tc.vectored != "" {
			assert.True(t, seen, "%s: the vectored chunk is in the answer", tc.asked)
		}
	}
}
