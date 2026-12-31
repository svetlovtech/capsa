package hub

// The address nobody listens on, as the tests need one — a server that is not there — held for the
// test's whole run.

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dead is an address of the loopback that nobody listens on, and that no listener is given while
// the test runs: a TCP socket bound to it and never made to listen. A connection to it is refused as
// to a port nobody holds — a dial's failure, the class the hub and the bridge name a server that is
// not there by ("the call was not carried to it") — and the port stays taken. A closed listener's
// does not: bind(0) walks the odd ports of the lower half of the ephemeral range and passes over a
// port with a TIME_WAIT socket on it — one per answer a server closes, for a minute — so in a suite
// that answers on the loopback the port a test has just released is the first free one from many a
// start of the walk, and the next httptest server stands on the "dead" address, or the port cannot
// be listened on again (TestHubCheck and TestHubServerNotReachedMidRun failed so in 210 of 3,000
// runs beside a port pressure of the loopback's TIME_WAIT sockets, in 14 of 300 by the run's own
// traffic alone; Linux 6.14, 2026-12-31).
// A listener that took the port and dropped every connection would hold it, but a connection ended
// after the request left is another class — "the call's outcome is unknown" — and the tests of a
// server that is not there read the first.
type dead struct {
	// address is host:port, as a listener's would be.
	address string
	// back makes the same socket listen and gives it as a listener: a server that was not there
	// comes back on its address, and the port was nobody's in between. Made once.
	back func() (net.Listener, error)
}

// newDead is an address nobody listens on, dead until the test ends.
func newDead(t *testing.T) *dead {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, syscall.IPPROTO_TCP)
	require.NoError(t, err)
	// The file owns the socket: its Close is the socket's one close. net.FileListener dups it.
	held := os.NewFile(uintptr(fd), "dead")
	t.Cleanup(func() { _ = held.Close() })
	require.NoError(t, syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}), "a port of the loopback")
	sa, err := syscall.Getsockname(fd)
	require.NoError(t, err)
	port, ok := sa.(*syscall.SockaddrInet4)
	require.True(t, ok, "a socket of the loopback: %T", sa)
	return &dead{
		address: net.JoinHostPort("127.0.0.1", strconv.Itoa(port.Port)),
		back: func() (net.Listener, error) {
			if err := syscall.Listen(fd, syscall.SOMAXCONN); err != nil {
				return nil, err
			}
			return net.FileListener(held)
		},
	}
}

// server is the address as a server of the hub's file, by its name.
func (d *dead) server(name string) HubServer {
	return HubServer{Name: name, URL: "http://" + d.address, TokenEnv: "CAPSA_TOKEN_" + strings.ToUpper(name), Token: testBearer}
}

// A dead address is refused as a closed port is — nothing was sent, the dial failed — and it stays
// dead: no listener is given the port while the test runs, and a connection made to it fails as a
// dial. back makes the same socket listen, and a server stands on the address.
func TestADeadAddressStaysDead(t *testing.T) {
	d := newDead(t)
	_, err := net.Listen("tcp", d.address)
	require.Error(t, err, "the port is taken until the test ends")
	_, err = net.Dial("tcp", d.address)
	require.Error(t, err)
	assert.True(t, neverLeft(err), "a dial's failure, as to a port nobody holds: %v", err)

	// As the hub and the bridge go there: refused before anything was sent, and named so.
	client := &http.Client{Timeout: time.Minute}
	req, err := http.NewRequest(http.MethodPost, "http://"+d.address+"/mcp", strings.NewReader(`{}`))
	require.NoError(t, err)
	_, err = client.Do(req) //nolint:bodyclose // a dial fails: no response comes to close
	require.Error(t, err)
	assert.True(t, neverLeft(err), "a dial's failure through the client's error: %v", err)

	// The server comes back on its address, and answers the hub as a spoke does.
	spoke := &spoke{catalog: workCatalog}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(spoke.serve))
	srv.Listener, err = d.back()
	require.NoError(t, err)
	srv.Start()
	t.Cleanup(srv.Close)
	assert.Equal(t, "http://"+d.address, srv.URL)
	req, err = http.NewRequest(http.MethodPost, srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+testBearer)
	resp, err := client.Do(req)
	require.NoError(t, err)
	_ = resp.Body.Close()
	spoke.awaitCalls(t, "ping", 1)
}
