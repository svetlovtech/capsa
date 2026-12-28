package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// cutter is a provider that, when asked to, cancels the caller's context and answers with its
// error — a pass cut short by the one that asked for it. refusals is how many calls more are
// answered first, as a refusal of the Fake's class.
type cutter struct {
	*embedtest.Fake
	cancel   context.CancelFunc
	cut      bool
	refusals int
}

func (c *cutter) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	if c.refusals > 0 {
		c.refusals--
		return c.Fake.Embed(ctx, texts, kind)
	}
	if c.cut && c.cancel != nil {
		c.cancel()
		return nil, ctx.Err()
	}
	return c.Fake.Embed(ctx, texts, kind)
}

// The pass leaves behind the class of its first failure, for the status: a class alone, in memory
// alone. Nothing is kept before a pass has run; a pass whose provider refused everything keeps its
// class, and the next pass's class replaces it; a pass that refused one chunk and stored the rest
// names the class too, though the pass itself did not fail; a pass that embedded everything it tried
// clears it; and a pass the caller cut short says nothing — what was kept stays — unless it refused a
// chunk before the cut: that refusal was the provider's, and its class is kept.
func TestIndexPassKeepsTheClassOfItsFirstFailure(t *testing.T) {
	provider := &cutter{Fake: embedtest.NewFake(store.VectorDim)}
	svc, _ := newService(t, provider)
	root := writeFiles(t, map[string]string{
		fileNameA: "---\ntype: Note\ntitle: A\n---\n" + strings.Repeat(paragraph(t, "")+"\n", 4),
		fileNameB: "---\ntype: Note\ntitle: B\n---\n" + strings.Repeat(paragraph(t, "")+"\n", 4),
	})
	_, err := svc.ImportBundle(t.Context(), "import", root, "kb", false, false)
	require.NoError(t, err)
	assert.Equal(t, embed.FailureClass(""), svc.ProviderFailure(), "until a pass has run in this process")

	// The provider refuses everything it is asked: each class in turn, and
	// the last pass's class is the one kept.
	for i, class := range []embed.FailureClass{embed.ClassUnauthorized, embed.ClassUnreachable, embed.ClassTimeout, embed.ClassRefused, embed.ClassOther} {
		provider.Class = class
		pass, err := svc.IndexPass(t.Context(), 10)
		require.Error(t, err, string(class))
		assert.Equal(t, class, pass.class(), "the first failure's class, as the result says of it")
		assert.Equal(t, class, svc.ProviderFailure(), "pass %d: the last pass's class is kept", i+1)
	}

	// The model takes everything now: the pass embeds it all, and clears it.
	provider.Class = ""
	pass, err := svc.IndexPass(t.Context(), 10)
	require.NoError(t, err)
	assert.Positive(t, pass.Embedded, "the chunks that waited are stored")
	assert.Equal(t, embed.FailureClass(""), pass.class(), "nothing refused")
	assert.Equal(t, embed.FailureClass(""), svc.ProviderFailure(), "a clean pass clears it")

	// Nothing waits: the pass has nothing to try, and says nothing.
	_, err = svc.IndexPass(t.Context(), 10)
	require.NoError(t, err)
	assert.Equal(t, embed.FailureClass(""), svc.ProviderFailure())

	// A pass cut short by its caller: a new concept waits, the provider
	// refuses it, and that class is kept — then the next pass is cut.
	provider.Class = embed.ClassRefused
	writer := token(t, svc, store.ScopeWrite)
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "cut", "---\ntype: Note\ntitle: cut\n---\n"+strings.Repeat(paragraph(t, "")+"\n", 3))
	require.NoError(t, err, "a write whose chunks the provider refuses is stored: the chunks wait")
	_, err = svc.IndexPass(t.Context(), 10)
	require.Error(t, err)
	require.Equal(t, embed.ClassRefused, svc.ProviderFailure())

	ctx, cancel := context.WithCancel(t.Context())
	provider.cancel, provider.cut = cancel, true
	_, err = svc.IndexPass(ctx, 10)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, embed.ClassRefused, svc.ProviderFailure(), "a pass the caller cut short keeps what was kept")

	// A pass that refused a chunk — the batch, then the first chunk alone —
	// and was cut after it: the refusal was the provider's, and it is kept.
	provider.cut = false
	_, _, err = svc.PutConcept(t.Context(), writer, "kb", "cut-again", "---\ntype: Note\ntitle: cut again\n---\n"+strings.Repeat(paragraph(t, "")+"\n", 3))
	require.NoError(t, err, "a second concept whose chunks wait: more than one is pending")
	provider.Class, provider.refusals, provider.cut = embed.ClassUnauthorized, 2, true
	ctx, cancel = context.WithCancel(t.Context())
	provider.cancel = cancel
	cut, err := svc.IndexPass(ctx, 10)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, cut.Failed, "the chunk refused alone before the cut is counted")
	assert.Equal(t, embed.ClassUnauthorized, cut.class())
	assert.Equal(t, embed.ClassUnauthorized, svc.ProviderFailure(), "a refusal the pass made before the cut is kept: the earlier class is not stale")

	// A probe the caller cut short: the breaker open and its pause over, the pass's one batch is the probe —
	// the cut is no verdict of the provider's, the state stands as it was, and what was kept stays.
	provider.Class, provider.refusals, provider.cut = "", 0, true
	b := svc.breakers()
	b.failures.Store(1)
	b.last.Store(time.Now().Add(-2 * providerPause).UnixNano())
	ctx, cancel = context.WithCancel(t.Context())
	provider.cancel = cancel
	_, err = svc.IndexPass(ctx, 10)
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, embed.ClassUnauthorized, svc.ProviderFailure(), "a probe the caller cut short keeps what was kept")
	assert.Equal(t, breakerOpen, svc.Embeddings().Breaker, "the cut is no verdict: the breaker stands as it was")
}

// A pass that stores what it takes and refuses one chunk did not fail — its error is nil — and
// still names why: the class of the first chunk refused. The clean pass after it clears the class.
func TestAPassThatRefusedOneChunkNamesTheClass(t *testing.T) {
	picky := &picky{Fake: embedtest.NewFake(store.VectorDim)}
	svc, _ := newService(t, picky)
	poisonBundle(t, svc)

	pass, err := svc.IndexPass(t.Context(), 3)
	require.NoError(t, err, "a refused chunk is no failure of the pass")
	assert.Equal(t, 1, pass.Failed)
	// picky refuses with a plain error: a class read off it is ClassOther —
	// never one guessed from its message.
	assert.Equal(t, embed.ClassOther, pass.class())
	assert.Equal(t, embed.ClassOther, svc.ProviderFailure(), "the status says why a chunk still waits")

	picky.off = true
	_, err = svc.IndexPass(t.Context(), 3)
	require.NoError(t, err)
	assert.Equal(t, embed.FailureClass(""), svc.ProviderFailure(), "the chunk is stored: nothing is named")
}
