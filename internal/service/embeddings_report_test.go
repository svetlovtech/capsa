package service

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
)

// The object of a run names the endpoint as an answer reads it and the model as the provider does, with the
// caller's counts; with no endpoint it says so and counts nothing. The address as written — its userinfo —
// never leaves the service.
func TestEmbeddingsOfNamesTheEndpointAndTheCounts(t *testing.T) {
	fake := embedtest.NewFake(8)
	away := New(nil, fake, slog.New(slog.DiscardHandler), Config{EmbeddingsBaseURL: "https://u:p@api.example.com/v1"})
	pass := IndexResult{Sent: 8, Embedded: 5, Failed: 1, Images: 1}
	got := away.EmbeddingsOf(&pass, 2)
	require.NotNil(t, got.Endpoint)
	assert.Equal(t, "https://***@api.example.com", *got.Endpoint)
	assert.Equal(t, fake.Name(), got.Model, "the model is the provider's name")
	require.NotNil(t, got.Sent)
	assert.Equal(t, 8, *got.Sent, "what the pass handed the provider: the count is the pass's own, not a sum of what became of it")
	require.NotNil(t, got.Failed)
	assert.Equal(t, 1, *got.Failed)
	require.NotNil(t, got.Pending)
	assert.Equal(t, 2, *got.Pending)
	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.JSONEq(t, `{"endpoint":"https://***@api.example.com","model":`+quoted(fake.Name())+`,"sent":8,"failed":1,"pending":2}`, string(b))
	assert.NotContains(t, string(b), ":p@")

	// A pass whose vectors none of the store took — a write moved the concepts on meanwhile — handed its
	// chunks all the same: they left this host, and the count says so.
	handed := IndexResult{Sent: 3}
	sent := away.EmbeddingsOf(&handed, 3)
	require.NotNil(t, sent.Sent)
	assert.Equal(t, 3, *sent.Sent, "handed, though nothing was stored")

	none := New(nil, nil, slog.New(slog.DiscardHandler), Config{})
	b, err = json.Marshal(none.EmbeddingsOf(&pass, 2))
	require.NoError(t, err)
	assert.JSONEq(t, `{"endpoint":null,"note":"none set - search is by words alone; nothing left this host"}`, string(b))

	// An address that is not an http(s) URL with a host is not echoed.
	odd := New(nil, fake, slog.New(slog.DiscardHandler), Config{EmbeddingsBaseURL: "api.example.com:443/v1"})
	got = odd.EmbeddingsOf(&pass, 2)
	assert.Nil(t, got.Endpoint)
	assert.NotEmpty(t, got.Note)
}

// The object names the fallback's host only once it answered: a fallback set and never asked is not named, nor one
// asked and refused — nothing came back from it — and one that answered is named by its host alone. The count is the
// service's own, grown by the provider's telling under `New`: no store is asked.
func TestEmbeddingsOfNamesTheFallbackWhenItAnswered(t *testing.T) {
	down := newAnswering(t, 0)
	base := down.URL
	down.Close() // a connection error: the fallback is asked
	refusing := newAnswering(t, http.StatusInternalServerError)
	primary, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: base, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	cfg := Config{EmbeddingsBaseURL: "https://u:p@api.example.com/v1"}
	texts := []string{"a text"}

	// A fallback that refuses the batch: asked, not answered — absent.
	second, err := embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: refusing.URL, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	asked := New(nil, embed.NewFailover(primary, second, "mirror.example"), slog.New(slog.DiscardHandler), cfg)
	got := asked.EmbeddingsOf(nil, 0)
	assert.Nil(t, got.Fallback, "set, and never asked: not named")
	_, err = asked.embed.Embed(t.Context(), texts, embed.Document)
	require.Error(t, err, "the fallback refused it")
	got = asked.EmbeddingsOf(nil, 0)
	assert.Nil(t, got.Fallback, "asked and refused: not named")
	assert.True(t, asked.FallbackAsked())

	// One that answers: named, by its host alone; the first address stays as it is.
	answering := newAnswering(t, 0)
	second, err = embed.NewOpenAI(&embed.OpenAIConfig{BaseURL: answering.URL, Model: "m", Dim: store.VectorDim, Attempts: 1})
	require.NoError(t, err)
	answered := New(nil, embed.NewFailover(primary, second, "mirror.example:8443"), slog.New(slog.DiscardHandler), cfg)
	got = answered.EmbeddingsOf(nil, 0)
	require.NotNil(t, got.Endpoint)
	assert.Equal(t, "https://***@api.example.com", *got.Endpoint, "the first address stays as it is")
	assert.Nil(t, got.Fallback, "until the fallback answers, it is not named")
	_, err = answered.embed.Embed(t.Context(), texts, embed.Document)
	require.NoError(t, err, "the fallback answered")
	got = answered.EmbeddingsOf(&IndexResult{Sent: 1}, 0)
	require.NotNil(t, got.Fallback)
	assert.Equal(t, "mirror.example:8443", *got.Fallback)
	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Contains(t, string(b), `"fallback":"mirror.example:8443"`)
	assert.NotContains(t, string(b), ":p@", "the userinfo never")

	// A name that is not a host alone — the rest of an address stands in it, a userinfo may — is not echoed.
	for _, host := range []string{"u:q@mirror.example", "mirror.example/v1", "mirror.example?key=a", ""} {
		odd := New(nil, embed.NewFailover(primary, second, host), slog.New(slog.DiscardHandler), cfg)
		_, err = odd.embed.Embed(t.Context(), texts, embed.Document)
		require.NoError(t, err)
		b, err = json.Marshal(odd.EmbeddingsOf(nil, 0))
		require.NoError(t, err)
		assert.NotContains(t, string(b), "fallback", host)
	}

	// No fallback at all: no key, with or without a pass.
	plain := New(nil, embedtest.NewFake(8), slog.New(slog.DiscardHandler), Config{EmbeddingsBaseURL: "https://api.example.com/v1"})
	b, err = json.Marshal(plain.EmbeddingsOf(&IndexResult{Sent: 1}, 0))
	require.NoError(t, err)
	assert.NotContains(t, string(b), "fallback")
}

// quoted is a name as JSON writes it.
func quoted(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
