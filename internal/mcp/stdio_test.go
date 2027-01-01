package mcp

// The door's reach to the stdio bindings of internal/mcp/hub: the bridge and the hub started over a
// pipe, their stdout kept line by line. A test that needs the fixture's server starts them by these;
// the bindings' own tests, on stands, are in that package.

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/mcp/hub"
)

// stdinUnread fails the test when it is read: the bridge's probe comes before the first byte of stdin.
type stdinUnread struct{ t *testing.T }

func (u *stdinUnread) Read([]byte) (int, error) {
	u.t.Error("stdin was read before the server answered the ping")
	return 0, io.EOF
}

// stdoutPage is a binding's stdout in a test: what was written, a line a write.
type stdoutPage struct {
	mu    sync.Mutex
	lines []string
}

func (p *stdoutPage) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lines = append(p.lines, strings.TrimRight(string(b), "\n"))
	return len(b), nil
}

// await waits until n lines were written, and says what they were.
func (p *stdoutPage) await(t *testing.T, n int) []string {
	t.Helper()
	lines := func() []string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return append([]string(nil), p.lines...)
	}
	require.Eventually(t, func() bool { return len(lines()) >= n }, 10*time.Second, 5*time.Millisecond,
		"%d lines on stdout", n)
	return lines()
}

// stdioBinding is the bridge or the hub between the client's pipe and its stdout in a test.
type stdioBinding struct {
	t    *testing.T
	in   *io.PipeWriter
	out  *stdoutPage
	over chan error
	// endOnce: end is the test's and the cleanup's; the first call keeps the answer.
	endOnce sync.Once
	err     error
}

// startBridge starts the bridge over a pipe against a server's base address, as the token.
func startBridge(t *testing.T, address, token string) *stdioBinding {
	t.Helper()
	return startBinding(t, func(ctx context.Context, in io.Reader, out io.Writer) error {
		return Bridge(ctx, in, out, BridgeOptions{ServerURL: address, Token: token})
	})
}

// startHub starts the hub over a pipe against servers of the file.
func startHub(t *testing.T, servers ...hubServer) *stdioBinding {
	t.Helper()
	return startBinding(t, func(ctx context.Context, in io.Reader, out io.Writer) error {
		return Hub(ctx, in, out, HubOptions{Servers: servers})
	})
}

// startBinding runs a binding on the pipe and ends it at the test's end: a test that fails before it
// ends the binding leaves it holding a connection of the server's.
func startBinding(t *testing.T, run func(context.Context, io.Reader, io.Writer) error) *stdioBinding {
	t.Helper()
	pr, pw := io.Pipe()
	b := &stdioBinding{t: t, in: pw, out: &stdoutPage{}, over: make(chan error, 1)}
	go func() { b.over <- run(context.Background(), pr, b.out) }()
	t.Cleanup(func() { _ = b.end() })
	return b
}

// say writes the client's lines to stdin.
func (b *stdioBinding) say(lines ...string) {
	b.t.Helper()
	for _, line := range lines {
		_, err := fmt.Fprintln(b.in, line)
		require.NoError(b.t, err)
	}
}

// end closes stdin and waits for the binding.
func (b *stdioBinding) end() error {
	b.t.Helper()
	b.endOnce.Do(func() {
		_ = b.in.Close()
		select {
		case b.err = <-b.over:
		case <-time.After(15 * time.Second):
			b.t.Fatal("the binding did not end at the end of stdin")
		}
	})
	return b.err
}

// The line the bindings read from stdin is bounded by the door's own number: the hub declares it,
// and the door keeps the name as its alias.
func TestTheStdioLineIsBoundedAsTheDoorBoundsABody(t *testing.T) {
	assert.Equal(t, maxRequestBytes, hub.MaxRequestBytes)
}
