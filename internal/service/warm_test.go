package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
)

// counting is the fake behind the cache, counting what the cache asks it: the warm-up fills the cache a search
// reads, so the provider's calls are what is measured, not the service's. failOn names a line the call fails
// on — the chunk that carries it is lost, the chunks before it stand warmed; the Fake's own Err fails every
// call, as a provider down does.
type counting struct {
	*embedtest.Fake
	calls, texts, last int
	kinds              []embed.Kind
	failOn             string
	chunkErr           error
}

func (c *counting) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	c.calls++
	c.texts += len(texts)
	c.last = len(texts)
	c.kinds = append(c.kinds, kind)
	if c.failOn != "" && c.chunkErr != nil && slices.Contains(texts, c.failOn) {
		return nil, c.chunkErr
	}
	return c.Fake.Embed(ctx, texts, kind)
}

// The parse of the warm-up file: a line a query, trimmed; the empty and the `#` lines skipped; a line asked
// twice warmed once; the two caps — a line's bytes and the file's lines — leave out what is over them and
// count it. A pure function: no server, no provider.
func TestParseWarmQueries(t *testing.T) {
	long := strings.Repeat("я", WarmQueriesMaxLineBytes) // two bytes a character: over the cap of a line
	var over = make([]string, 0, WarmQueriesMaxLines+2)
	for i := range WarmQueriesMaxLines + 2 {
		over = append(over, fmt.Sprintf("q%d", i)) // a line its own: a line asked twice would be warmed once
	}
	tests := []struct {
		name    string
		file    string
		want    []string
		skipped int
	}{
		{"an empty file", "", nil, 0},
		{"a comment alone", "# nothing to warm\n\n   \n", nil, 0},
		{"the lines trimmed, in the file's order", "  how is a token scoped \r\nwho may write\t\n", []string{"how is a token scoped", "who may write"}, 0},
		{"a comment by a line, indented", "# the header\n  # more\na query\n#after", []string{"a query"}, 0},
		{"a line asked twice is warmed once", "same\n other \nsame\n", []string{"same", "other"}, 0},
		{"a byte-order mark is not the query's", "\ufefffirst\n", []string{"first"}, 0},
		{"a line over its cap is left out and counted", "short\n" + long + "\n" + long + "\nagain\n", []string{"short", "again"}, 2},
		{"the lines past the file's cap are left out and counted", strings.Join(over, "\n"), over[:WarmQueriesMaxLines], 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, skipped := ParseWarmQueries([]byte(tt.file))
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.skipped, skipped)
		})
	}
}

// The warm-up asks the provider for the file's lines as queries — the kind a search asks with — and a line
// the cache holds costs no call: the same file again asks nothing, a changed file asks for its new line alone.
// With no provider nothing is sent; a failing provider's error carries no line of the file. A unit test: the
// fake behind the cache, no store, no server.
func TestWarmQueriesFillsTheCacheASearchReads(t *testing.T) {
	p := &counting{Fake: embedtest.NewFake(8)}
	svc := New(nil, embed.NewCached(p, 64), slog.New(slog.DiscardHandler), Config{})
	file := "# the frequent questions\nhow is a token scoped\nwho may write\n"
	ctx := context.Background()

	r, err := svc.WarmQueries(ctx, []byte(file))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{Lines: 2, Embedded: 2}, r)
	assert.Equal(t, 1, p.calls, "one call: the lines in the client's batch")
	assert.Equal(t, 2, p.texts)
	assert.Equal(t, []embed.Kind{embed.Query}, p.kinds, "the query's kind: the cache a search reads")

	r, err = svc.WarmQueries(ctx, []byte(file))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{Lines: 2, Embedded: 2}, r, "answered: every line stands in the cache")
	assert.Equal(t, 1, p.calls, "the same file asks the provider nothing")

	r, err = svc.WarmQueries(ctx, []byte(file+"a third, new\n"))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{Lines: 3, Embedded: 3}, r)
	assert.Equal(t, 2, p.calls, "a changed file asks for its new line alone")
	assert.Equal(t, 3, p.texts)

	// A search's ask of a warmed line is the cache's: the key is the text with its white space collapsed.
	vecs, err := svc.embedProvider().Embed(ctx, []string{"how  is a token scoped"}, embed.Query)
	require.NoError(t, err)
	require.Len(t, vecs, 1)
	assert.Equal(t, 2, p.calls, "the cache's key is the text normalised: the search's ask is answered from it")

	// No line: nothing is sent, whatever the file holds of comments.
	r, err = svc.WarmQueries(ctx, []byte("# only a comment\n"))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{}, r)
	assert.Equal(t, 2, p.calls)

	// A failing provider: the error is the call's and carries no line of the file.
	p.Err = errors.New("embeddings request: connection refused")
	r, err = svc.WarmQueries(ctx, []byte(file+"the line never logged\n"))
	require.ErrorContains(t, err, "warming the queries' vectors: embeddings request: connection refused")
	assert.Equal(t, WarmResult{Lines: 3, Embedded: 0}, r)
	assert.NotContains(t, err.Error(), "never logged", "no line of the file reaches an error")

	// No provider: nothing is warmed and nothing fails.
	none := New(nil, nil, slog.New(slog.DiscardHandler), Config{})
	r, err = none.WarmQueries(ctx, []byte(file))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{Lines: 2}, r)
}

// The lines go in chunks of WarmChunk: a chunk the provider answered stands in the cache before the next is
// asked, so a chunk that fails leaves the ones before it warmed — the count in the answer says so, and the
// next tick asks for none of them again. The cache holds every line (its capacity over the file's cap, as in
// a running process). A unit test: the fake behind the cache, no store, no server.
func TestWarmQueriesAsksInChunksAndKeepsWhatStood(t *testing.T) {
	const n = WarmChunk + 2 // two chunks: WarmChunk lines, then the rest
	var lines strings.Builder
	for i := range n {
		fmt.Fprintf(&lines, "question number %d\n", i)
	}
	p := &counting{Fake: embedtest.NewFake(8)}
	svc := New(nil, embed.NewCached(p, WarmQueriesMaxLines), slog.New(slog.DiscardHandler), Config{})
	ctx := context.Background()

	// The chunk that carries the marked line fails on the first pass: the chunk before it is asked for, stood
	// in the cache, and is counted — the failed chunk's lines are counted by none, and no line of the file
	// reaches the error.
	p.chunkErr, p.failOn = errors.New("embeddings request: connection refused"), "question number 65"
	r, err := svc.WarmQueries(ctx, []byte(lines.String()))
	require.ErrorContains(t, err, "warming the queries' vectors")
	assert.Equal(t, WarmResult{Lines: n, Embedded: WarmChunk}, r, "the chunk that stood is counted, the failed one is not")
	assert.Equal(t, 2, p.calls, "two chunks asked: WarmChunk lines, then the failed rest")
	assert.Equal(t, WarmChunk, p.texts-p.last, "a chunk is no more than WarmChunk lines")
	assert.NotContains(t, err.Error(), "question number")

	// The provider answers again: the failed chunk alone is asked for, the cache paying for the one that stood.
	p.chunkErr, p.failOn = nil, ""
	r, err = svc.WarmQueries(ctx, []byte(lines.String()))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{Lines: n, Embedded: n}, r)
	assert.Equal(t, 3, p.calls, "one call: the failed chunk's two lines, the cache answering the others")
	assert.Equal(t, 2, p.last)
}

// The chunks go through the provider's breaker, as a search's query and an indexing batch do: open, no line is
// asked and the refusal is the call's, carrying no line of the file; a chunk the breaker let through records
// its verdict — a success closes the breaker for every path that reads it. A unit test: the fake behind the
// cache, the breaker's state set by hand.
func TestWarmQueriesAsksThroughTheBreaker(t *testing.T) {
	p := &counting{Fake: embedtest.NewFake(8)}
	svc := New(nil, embed.NewCached(p, 64), slog.New(slog.DiscardHandler), Config{})
	b := svc.breakers()
	require.NotNil(t, b)
	ctx := context.Background()

	// Open, inside its pause: the provider is not asked and nothing is embedded.
	b.last.Store(time.Now().UnixNano())
	b.failures.Store(1)
	r, err := svc.WarmQueries(ctx, []byte("a line never logged\n"))
	require.Error(t, err)
	assert.Equal(t, WarmResult{Lines: 1}, r, "the provider was not asked")
	assert.Zero(t, p.calls)
	assert.NotContains(t, err.Error(), "never logged")

	// The pause is over: the chunk is the probe, its success is recorded, and the breaker stands closed.
	b.last.Store(time.Now().Add(-2 * time.Minute).UnixNano())
	r, err = svc.WarmQueries(ctx, []byte("a line never logged\n"))
	require.NoError(t, err)
	assert.Equal(t, WarmResult{Lines: 1, Embedded: 1}, r)
	assert.Equal(t, 1, p.calls)
	assert.Equal(t, EmbeddingsHealth{Configured: true, Breaker: breakerClosed}, b.state(),
		"the success is the breaker's record: a search's query is let through")
}
