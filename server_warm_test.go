package capsa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// warmCounting is the fake behind the cache, counting what the cache asks it: the warm-up fills the cache a
// search reads, so the provider's calls are what is measured.
type warmCounting struct {
	*embedtest.Fake
	calls, texts int
}

func (c *warmCounting) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	c.calls++
	c.texts += len(texts)
	return c.Fake.Embed(ctx, texts, kind)
}

// warmServer is a server that started nothing, with the warm-up's needs alone: the file named, a provider
// behind the cache, a service over neither store nor database, and a log to read.
func warmServer(t *testing.T, file string, p embed.Provider) (*server, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	s := &server{cfg: &Config{WarmQueriesFile: file}, embed: p, logger: slog.New(slog.NewTextHandler(&log, nil))}
	s.svc = service.New(nil, embed.NewCached(p, 64), s.logger, service.Config{})
	return s, &log
}

// The warm-up's pass stands in the worker's list when the setting names a file and a provider is there to ask:
// before the indexing, at every tick — the first alone needs no row of its own. Without the file, or without
// a provider, the list is the one it was. A unit test: the list is built from a server that started nothing.
func TestTheWarmUpPassStandsInTheListWhenAFileIsNamed(t *testing.T) {
	file := filepath.Join(t.TempDir(), "warm.txt")
	for _, tt := range []struct {
		name     string
		file     string
		provider bool
		in       bool
	}{
		{"a file and a provider", file, true, true},
		{"no file named", "", true, false},
		{"a file and no provider", file, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &server{cfg: &Config{WarmQueriesFile: tt.file}}
			if tt.provider {
				s.embed = embedtest.NewFake(store.VectorDim)
			}
			for _, first := range []bool{true, false} {
				names := passNames(s.allPasses(first))
				assert.Equal(t, tt.in, slices.Contains(names, "warm-queries"), "the first tick: %v", first)
				if tt.in {
					warm, index := slices.Index(names, "warm-queries"), slices.Index(names, "index")
					require.NotEqual(t, -1, index)
					assert.Less(t, warm, index, "warmed before the indexing")
					p := passNamed(t, s.allPasses(first), "warm-queries")
					assert.Positive(t, p.Bound, "bounded")
					assert.Nil(t, p.Stamp, "a pass of every tick: the file's hash is its cadence")
				}
			}
		})
	}
	assert.False(t, (&server{}).warmQueriesOn(), "a server built by hand names no file")
}

// The pass warms the file's lines once: the same bytes again ask the provider nothing, a changed file asks for
// its new lines alone, a failing provider is asked again at the next pass, and a file that is absent is warmed
// when it appears. The log carries counts and the failure's class, and never a line of the file. A unit test:
// no server, no store — the fake behind the cache.
func TestTheWarmUpPassAsksOnceAFile(t *testing.T) {
	p := &warmCounting{Fake: embedtest.NewFake(store.VectorDim)}
	file := filepath.Join(t.TempDir(), "warm.txt")
	s, log := warmServer(t, file, p)
	ctx := context.Background()

	// Absent: nothing is asked and nothing is said; the pass ends as it should.
	require.NoError(t, s.warmOnce(ctx))
	assert.Zero(t, p.calls)
	assert.Empty(t, log.String())

	const lines = "# the frequent questions\nhow is a token scoped\nwho may write\n"
	require.NoError(t, os.WriteFile(file, []byte(lines), 0o600))
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 1, p.calls, "one call: the lines in the client's batch")
	assert.Equal(t, 2, p.texts)
	assert.Contains(t, log.String(), "the queries' vectors warmed")
	assert.Contains(t, log.String(), "lines=2 embedded=2 skipped=0")
	assert.NotContains(t, log.String(), "token scoped", "no line of the file in the log")
	assert.NotContains(t, log.String(), "who may write")

	// The same file: nothing is asked and nothing is said again.
	log.Reset()
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 1, p.calls)
	assert.Empty(t, log.String())

	// A changed file: its new line alone is asked for, the others answered by the cache.
	require.NoError(t, os.WriteFile(file, []byte(lines+"a third, new\n"), 0o600))
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 2, p.calls)
	assert.Equal(t, 3, p.texts)
	assert.Contains(t, log.String(), "lines=3 embedded=3")

	// A provider that fails: one line of counts and the class, the file's hash not noted — the next pass asks
	// again, and says nothing of the file.
	p.Err = errors.New("embeddings request: connection refused")
	require.NoError(t, os.WriteFile(file, []byte(lines+"the line never logged\n"), 0o600))
	log.Reset()
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 3, p.calls)
	assert.Contains(t, log.String(), "warming the queries' vectors; the next tick tries again")
	assert.Contains(t, log.String(), "lines=3 embedded=0")
	assert.Contains(t, log.String(), "class=*errors.errorString")
	assert.NotContains(t, log.String(), "never logged")
	assert.NotContains(t, log.String(), "connection refused", "the error's text is not the log's: the class is")
	assert.NotZero(t, s.warmed, "the hash of the file that stood warmed is kept")

	// The provider answers again: the same file is warmed now, and its hash noted.
	p.Err = nil
	log.Reset()
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 4, p.calls)
	assert.Equal(t, 5, p.texts, "two at the first file, then the new line alone each time: the cache answers the rest")
	assert.Contains(t, log.String(), "lines=3 embedded=3")
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 4, p.calls, "warmed once: the same file asks nothing more")

	// A file of comments alone warms nothing and is not read for its lines again.
	require.NoError(t, os.WriteFile(file, []byte("# nothing\n"), 0o600))
	log.Reset()
	require.NoError(t, s.warmOnce(ctx))
	assert.Equal(t, 4, p.calls)
	assert.Contains(t, log.String(), "lines=0 embedded=0")
	assert.Equal(t, 1, bytes.Count(log.Bytes(), []byte("\n")), "said once")

	// A file that cannot be read is one line of the failure's, and the pass ends as it should.
	require.NoError(t, os.Remove(file))
	require.NoError(t, os.Mkdir(file, 0o700))
	log.Reset()
	require.NoError(t, s.warmOnce(ctx))
	assert.Contains(t, log.String(), "reading the warm-up file")
}

// failureClass names an error by the type at the end of its chain: a wrapped deadline is the context's, an
// error alone its own type — never its text.
func TestFailureClassNamesTheChainSEnd(t *testing.T) {
	inner := errors.New("a text never logged")
	assert.Equal(t, "*errors.errorString", failureClass(inner))
	assert.Equal(t, "*errors.errorString", failureClass(fmt.Errorf("outer: %w", inner)), "the chain's end, not its wrapper")
	_, err := os.Open(filepath.Join(t.TempDir(), "none"))
	assert.Equal(t, "syscall.Errno", failureClass(err), "a path error's chain ends at the system's")
	assert.Equal(t, "context.deadlineExceededError", failureClass(context.DeadlineExceeded))
}
