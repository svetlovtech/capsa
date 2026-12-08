package service

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The triage names, with no model: an episode whose text is a chunk of a
// candidate concept (case, whitespace and punctuation aside), one whose
// text is an older waiting episode's, and a thin note; an episode unlike
// anything has none. Without a provider there are no candidates, so a
// chunk is not named and the rest is.
func TestInboxTriageNamesADuplicateAndAThinNote(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	_, _, err := svc.PutConcept(ctx, writer, "kb", "notes/harbor", "---\ntype: Note\nstatus: draft\n---\n"+harborNote+"\n")
	require.NoError(t, err)
	ofChunk := remember(t, svc, writer, "kb", "Harbor  Lighthouse, registry: instance — HEALTH!")
	fresh := remember(t, svc, writer, "kb", rentNote)
	ofNote := remember(t, svc, writer, "kb", rentNote)
	thin := remember(t, svc, writer, "kb", "test")
	thinner := remember(t, svc, writer, "kb", "ok")

	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	items := itemsByID(page)
	assert.Equal(t, &EpisodeTriage{Kind: "duplicate", Of: "kb/notes/harbor", Score: 1}, items[ofChunk].Triage)
	assert.Nil(t, items[fresh].Triage, "unlike a chunk and unlike an older episode")
	assert.Equal(t, &EpisodeTriage{Kind: "duplicate", Of: strconv.FormatInt(fresh, 10), Score: 1}, items[ofNote].Triage)
	assert.Equal(t, &EpisodeTriage{Kind: "thin", Score: 0.5}, items[thin].Triage)
	assert.Equal(t, &EpisodeTriage{Kind: "thin", Score: 0.25}, items[thinner].Triage)

	plain, _ := newService(t, nil)
	plainWriter := token(t, plain, store.ScopeRead, store.ScopeWrite)
	_, _, err = plain.PutConcept(ctx, plainWriter, "plain", "notes/harbor", "---\ntype: Note\nstatus: draft\n---\n"+harborNote+"\n")
	require.NoError(t, err)
	unnamed := remember(t, plain, plainWriter, "plain", harborNote)
	older := remember(t, plain, plainWriter, "plain", rentNote)
	younger := remember(t, plain, plainWriter, "plain", rentNote)
	little := remember(t, plain, plainWriter, "plain", "привет")

	page, err = plain.Inbox(ctx, plainWriter, "plain", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "time", page.Mode)
	items = itemsByID(page)
	assert.Nil(t, items[unnamed].Triage, "no candidates without a provider: a chunk is not named")
	assert.Nil(t, items[older].Triage)
	assert.Equal(t, &EpisodeTriage{Kind: "duplicate", Of: strconv.FormatInt(older, 10), Score: 1}, items[younger].Triage)
	assert.Equal(t, &EpisodeTriage{Kind: "thin", Score: 0.75}, items[little].Triage, "letters of any script count")
}
