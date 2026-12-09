package testdb

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

// probeLabel is a label of the tests' own: no index, nothing of the schema.
const probeLabel = "TestdbProbe"

// writeProbe stores one node, by key.
func writeProbe(ctx context.Context, tb testing.TB, c *helixdb.Client, key string) {
	tb.Helper()
	_, err := c.Cypher(ctx, "probe_write", "CREATE (n:"+probeLabel+" {key: $key})", map[string]any{"key": key})
	require.NoError(tb, err)
}

// countProbe is how many nodes of the label the graph holds.
func countProbe(ctx context.Context, tb testing.TB, c *helixdb.Client) int64 {
	tb.Helper()
	res, err := c.Cypher(ctx, "probe_count", "MATCH (n:"+probeLabel+") RETURN count(n) AS n", nil)
	require.NoError(tb, err)
	require.Len(tb, res.Rows, 1)
	n, ok := res.Rows[0][0].(json.Number)
	require.True(tb, ok, "%T came back, not a number", res.Rows[0][0])
	out, err := n.Int64()
	require.NoError(tb, err)
	return out
}

// The graph is the test's alone: what one test wrote, the next one does not
// see. Two tests in a row, each through New.
func TestEachTestGetsAnEmptyGraph(t *testing.T) {
	var first *helixdb.Client
	t.Run("the first writes", func(t *testing.T) {
		first = New(t)
		require.Zero(t, countProbe(context.Background(), t, first), "an empty graph to begin with")
		writeProbe(context.Background(), t, first, "one")
		writeProbe(context.Background(), t, first, "two")
		require.Equal(t, int64(2), countProbe(context.Background(), t, first))
	})
	t.Run("the second sees none of it", func(t *testing.T) {
		second := New(t)
		require.Zero(t, countProbe(context.Background(), t, second), "the first test's nodes were removed")
		writeProbe(context.Background(), t, second, "three")
		require.Equal(t, int64(1), countProbe(context.Background(), t, second))
	})
	_ = first
}

// NewDim builds the two vector indexes at another width, and the next New
// puts them back at DefaultDim. What says so is Ensure: a width that is
// there answers "already active" (nothing built), another one a conflict.
func TestNewDimPutsTheVectorsBack(t *testing.T) {
	ctx := context.Background()
	narrow := NewDim(t, 3)
	built, err := narrow.Ensure(ctx, 3)
	require.NoError(t, err)
	require.Empty(t, built, "the vector indexes are at 3")
	_, err = narrow.Ensure(ctx, DefaultDim)
	var conflict *helixdb.DefinitionConflictError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, helixdb.IdxChunkVector, conflict.Index)

	wide := New(t)
	built, err = wide.Ensure(ctx, DefaultDim)
	require.NoError(t, err)
	require.Empty(t, built, "every index is there, the vector ones at the default width")
	_, err = wide.Ensure(ctx, 3)
	require.ErrorAs(t, err, &conflict, "3 is no longer there")
}

// The indexes are built once for the binary and found at every test: Ensure
// answers that nothing was built, however often it is asked.
func TestEnsureIsIdempotent(t *testing.T) {
	c := New(t)
	for range 2 {
		built, err := c.Ensure(context.Background(), DefaultDim)
		require.NoError(t, err)
		require.Empty(t, built)
	}
}

// The server keeps the graph in memory: a crash loses everything and nobody
// cares — and nothing a test empties was ever meant to stay.
func TestInMemoryStorage(t *testing.T) {
	c := New(t)
	checks, err := c.Diagnostics(context.Background())
	require.NoError(t, err)
	require.True(t, inMemory(checks), "the diagnostics do not say the storage is in memory: %+v", checks)
	require.False(t, inMemory([]helixdb.Check{{ID: "storage.durability", Summary: "Data is kept on a volume"}}))
	require.False(t, inMemory(nil), "a report that says nothing is not a server to empty")
}

// Two servers run on one host at once: the binary's and another's, each on
// ports of its own — the HTTP port and the gRPC one, which is what a second
// server trips over when it is left to its default.
func TestTwoServersOnOneHost(t *testing.T) {
	ctx := context.Background()
	one := New(t)
	two := Another(t)
	require.NotEqual(t, one.URL(), two.URL(), "two servers, two addresses")

	h, err := one.Reach(ctx)
	require.NoError(t, err)
	require.True(t, h.Ready)
	h, err = two.Reach(ctx)
	require.NoError(t, err)
	require.True(t, h.Ready, "the second server answers too")

	// Two graphs: what one holds, the other never heard of.
	writeProbe(ctx, t, one, "one")
	writeProbe(ctx, t, two, "two")
	require.Equal(t, int64(1), countProbe(ctx, t, one))
	require.Equal(t, int64(1), countProbe(ctx, t, two))

	// And a third, started the way the harness starts one: the start takes
	// its ports and the singleton only remembers its own server. A server
	// that was adopted has no binary to start; the copy serves then.
	bin := sharedBin(t)
	if bin == "" {
		t.Skip("no server binary to start a third server from")
		return
	}
	p, err := freePorts(ctx)
	require.NoError(t, err)
	third, err := spawn(ctx, bin, p, settings{flushEvery: defaultFlush})
	require.NoError(t, err)
	t.Cleanup(func() { third.stop(context.Background()) })
	h, err = helixdbMust(t, third.url).Reach(ctx)
	require.NoError(t, err)
	require.True(t, h.Ready)
	require.NotContains(t, []string{one.URL(), two.URL()}, third.url)
}

// sharedBin is the binary the binary's server runs, or the one to copy when
// it was adopted: "" where neither is possible.
func sharedBin(t *testing.T) string {
	t.Helper()
	shared, err := sharedServer()
	require.NoError(t, err)
	if shared.bin != "" {
		return shared.bin
	}
	if runtime.GOOS != "linux" {
		return ""
	}
	bin, err := cached(context.Background())
	if err != nil {
		return ""
	}
	return bin
}

func helixdbMust(t *testing.T, url string) *helixdb.Client {
	t.Helper()
	c, err := helixdb.New(url)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// Without a server, the message names the three ways to give the tests one.
// The start is asked with nothing to find: no HELIX_URL, no HELIX_BIN, no
// Docker on the PATH, and an image whose binary was never copied.
func TestNoServerNamesTheThreeWays(t *testing.T) {
	t.Setenv("HELIX_URL", "")
	t.Setenv("HELIX_BIN", "")
	t.Setenv("HELIX_IMAGE", "example.org/none:v99")
	t.Setenv("PATH", "")
	_, err := start(context.Background())
	require.ErrorIs(t, err, errNoServer)
	for _, way := range []string{"HELIX_URL", "HELIX_BIN", "Docker"} {
		require.Contains(t, err.Error(), way)
	}
}

// A server that does not answer is a failure, not a skip: HELIX_URL was set,
// and the tests that follow would all pass on nothing.
func TestAnUnansweringServerIsFatal(t *testing.T) {
	_, err := adopt(context.Background(), "http://127.0.0.1:1")
	require.Error(t, err)
	require.NotErrorIs(t, err, errNoServer)
}

// A server on a volume is refused: every test empties the graph, and a
// volume is where somebody meant the data to stay.
func TestAServerOnAVolumeIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name    string
		checks  string
		adopted bool
	}{
		{"in memory", `[{"id":"storage.durability","status":"warn","summary":"Data is kept in memory only"}]`, true},
		{"on a volume", `[{"id":"storage.durability","status":"pass","summary":"Data is kept on a volume"}]`, false},
		{"a report that does not say", `[]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/healthz" {
					_, _ = w.Write([]byte(`{"ready":true,"mode":"writer","storage":"open","index_runtime":"ready"}`))
					return
				}
				_, _ = w.Write([]byte(`{"checks":` + tc.checks + `}`))
			}))
			t.Cleanup(srv.Close)
			_, err := adopt(context.Background(), srv.URL)
			if tc.adopted {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, "keeps its data on a volume")
		})
	}
}

// The child's environment is the test binary's without any HELIX_ setting,
// with both addresses, the flush interval and no data directory.
func TestChildEnvironment(t *testing.T) {
	t.Setenv("HELIX_DATA_DIR", "/somewhere/a/volume")
	t.Setenv("HELIX_HTTP_ADDR", "0.0.0.0:8080")
	t.Setenv("DO_NOT_TRACK", "0")
	t.Setenv("CAPSA_TOKEN", "mem_mine")
	env := settings{flushEvery: 100 * time.Millisecond}.environment(ports{http: 7001, grpc: 7002})
	joined := strings.Join(env, "\n")
	require.Contains(t, joined, "CAPSA_TOKEN=mem_mine", "the binary's own settings travel")
	for _, forbidden := range []string{"HELIX_DATA_DIR", "0.0.0.0:8080", "DO_NOT_TRACK=0"} {
		require.NotContains(t, joined, forbidden)
	}
	for _, wanted := range []string{"HELIX_HTTP_ADDR=127.0.0.1:7001", "HELIX_GRPC_ADDR=127.0.0.1:7002", "HELIX_WAL_FLUSH_INTERVAL_MS=100", "DO_NOT_TRACK=1"} {
		require.Contains(t, joined, wanted)
	}
	// A flush interval under the server's minimum is raised to it.
	joined = strings.Join(settings{}.environment(ports{}), "\n")
	require.Contains(t, joined, "HELIX_WAL_FLUSH_INTERVAL_MS=1")
}

// freePorts answers two ports nobody listens on, and two calls do not agree
// on both.
func TestFreePorts(t *testing.T) {
	a, err := freePorts(context.Background())
	require.NoError(t, err)
	require.Positive(t, a.http)
	require.Positive(t, a.grpc)
	require.NotEqual(t, a.http, a.grpc)
	b, err := freePorts(context.Background())
	require.NoError(t, err)
	require.NotEqual(t, a, b, "the first pair was released")
}

// The tail keeps the last lines of a process's output, for a failure's
// message: whole lines, at most as many as asked, a line without its end last.
func TestTailKeepsTheLastLines(t *testing.T) {
	tl := newTail(3)
	for _, chunk := range []string{"one\ntw", "o\nthree\nfour\nfif", "teen\n"} {
		n, err := tl.Write([]byte(chunk))
		require.NoError(t, err)
		require.Equal(t, len(chunk), n)
	}
	// Five lines came ("one", "two", "three", "four", "fifteen"): the last
	// three stay.
	require.Equal(t, "three\nfour\nfifteen", tl.String())
	_, _ = tl.Write([]byte("a line that never ends"))
	require.Equal(t, "three\nfour\nfifteen\na line that never ends", tl.String())
}

// A line that never ends does not grow without bound.
func TestTailCapsAnEndlessLine(t *testing.T) {
	tl := newTail(2)
	chunk := strings.Repeat("x", 1000)
	for range 10 {
		_, _ = tl.Write([]byte(chunk))
	}
	assert.LessOrEqual(t, len(tl.String()), 4096)
}

// cachePath follows the image's tag, and falls back when there is no tag.
func TestCachePath(t *testing.T) {
	for img, tag := range map[string]string{
		"ghcr.io/helixdb/helixdb:v0.0.21": "v0.0.21",
		"ghcr.io/helixdb/helixdb":         "latest",
		"registry:5000/helix/helixdb:dev": "dev",
	} {
		t.Run(img, func(t *testing.T) {
			t.Setenv("HELIX_IMAGE", img)
			assert.Equal(t, tag, imageTag(img))
			assert.Equal(t, filepath.Join("capsa", "helix-server-"+tag), lastTwo(cachePath()))
		})
	}
	t.Setenv("HELIX_IMAGE", "")
	assert.Equal(t, defaultImage, image())
}

// lastTwo is a path's last two members: the part that does not depend on
// the user's cache directory.
func lastTwo(p string) string {
	dir, file := filepath.Split(p)
	return filepath.Join(filepath.Base(dir), file)
}

// The cache is where the binary was copied to, once: the file is there
// already, and nothing is copied again. With HELIX_BIN the harness starts
// the server from the given binary and the cache is never consulted (start):
// the test then asserts that — the given binary is what runs, and no copy
// out of the image is made.
func TestCachedBinaryIsCopiedOnce(t *testing.T) {
	shared, err := sharedServer()
	require.NoError(t, err)
	if shared.bin == "" {
		t.Skip("the binary's server was adopted (HELIX_URL) or runs in a container: no binary was copied")
	}
	if given := os.Getenv("HELIX_BIN"); given != "" {
		require.Equal(t, given, shared.bin, "with HELIX_BIN the server runs the given binary, not a copy out of the image")
		return
	}
	path, err := cached(context.Background())
	require.NoError(t, err)
	require.Equal(t, shared.bin, path)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Positive(t, info.Size())
	require.NotZero(t, info.Mode().Perm()&0o111, "executable")
}

// The pair is two ports: both are held while they are found, so the second
// probe is never handed the first one's port back.
func TestFreePortsAreTwoDifferentPorts(t *testing.T) {
	p, err := freePorts(context.Background())
	require.NoError(t, err)
	assert.Positive(t, p.http)
	assert.Positive(t, p.grpc)
	assert.NotEqual(t, p.http, p.grpc)
}

// A pair of ports is probed and released before the server binds it, and under
// `go test ./...` another test binary's server can take one in that moment. A
// start that finds a port taken is made again on another pair: the first pair
// here is the test's own, held by two listeners from before the first probe, and
// the server comes up on the second — or on the third, when another process
// takes a port of the second in its turn.
func TestAServerWhosePortIsTakenStartsAgainOnAnotherPair(t *testing.T) {
	shared, err := sharedServer()
	if err != nil {
		answer(t, err)
		return
	}
	bin := shared.bin
	if bin == "" {
		if runtime.GOOS != "linux" {
			t.Skip("testdb: the start again needs the server binary, which runs on Linux only")
		}
		if bin, err = cached(context.Background()); err != nil {
			t.Skipf("testdb: the start again needs the server binary: %v", err)
		}
	}
	ctx := context.Background()
	// hold is a port of the loopback the test keeps to its end: no other start binds it meanwhile.
	hold := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = l.Close() })
		return l.Addr().(*net.TCPAddr).Port
	}
	taken := ports{http: hold(), grpc: hold()}
	calls := 0
	probePorts = func(ctx context.Context) (ports, error) {
		calls++
		if calls == 1 {
			return taken, nil
		}
		return freePorts(ctx)
	}
	t.Cleanup(func() { probePorts = freePorts })

	srv, err := spawnFree(ctx, bin, settings{flushEvery: defaultFlush})
	require.NoError(t, err)
	t.Cleanup(func() { srv.stop(ctx) })
	assert.Contains(t, []int{2, 3}, calls, "one start again; twice when another process took a port of the second pair")
	assert.NotEqual(t, "http://127.0.0.1:"+strconv.Itoa(taken.http), srv.url, "not on the pair the test holds")
}

// A pair of ports that cannot be found is not a start that failed: the answer
// comes at once as errPorts — fatal to a test, never a skip — and it is not
// made again.
func TestAPairThatCannotBeFoundIsNotAFailedStart(t *testing.T) {
	calls := 0
	probePorts = func(context.Context) (ports, error) {
		calls++
		return ports{}, errors.New("a port on the loopback: none left")
	}
	t.Cleanup(func() { probePorts = freePorts })

	_, err := spawnFree(context.Background(), t.TempDir(), settings{flushEvery: defaultFlush})
	require.ErrorIs(t, err, errPorts)
	assert.NotErrorIs(t, err, errNoServer)
	assert.Equal(t, 1, calls)
}

// The way a test's server is started takes the container when the binary will
// not run here; a pair that cannot be found is not that: the answer comes back
// as it is, before any container is looked for.
func TestAPairThatCannotBeFoundTakesNoContainerWay(t *testing.T) {
	t.Setenv("PATH", "") // no docker to look for: only the guard can keep errNoServer out of the answer
	t.Cleanup(func() { probePorts = freePorts })
	probePorts = func(context.Context) (ports, error) {
		return ports{}, errors.New("a port on the loopback: none left")
	}

	_, err := spawnOrContainer(context.Background(), t.TempDir())
	require.ErrorIs(t, err, errPorts)
	assert.NotErrorIs(t, err, errNoServer)
}

// A failure that is not a taken port is not made again: the answer comes at
// once, after one pair.
func TestAFailureThatIsNotATakenPortIsNotMadeAgain(t *testing.T) {
	calls := 0
	probePorts = func(ctx context.Context) (ports, error) {
		calls++
		return freePorts(ctx)
	}
	t.Cleanup(func() { probePorts = freePorts })

	_, err := spawnFree(context.Background(), t.TempDir(), settings{flushEvery: defaultFlush})
	require.ErrorIs(t, err, errNoServer, "a directory is no server binary")
	assert.Equal(t, 1, calls)
}
