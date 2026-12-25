package service

import (
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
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

// quoted is a name as JSON writes it.
func quoted(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
