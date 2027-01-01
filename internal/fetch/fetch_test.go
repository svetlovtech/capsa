package fetch

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store"
)

// A fixture of this package is a server of the test's own on the loopback. The loopback is refused by default,
// so a fetch of it takes the fixture's address in CAPSA_FETCH_ALLOW's place.

// kib is the bound of a fetch in the tests: a file of a kibibyte is read whole, one over it is refused.
const kib = 1 << 10

// fixture starts a server of the test's own on the loopback.
func fixture(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

// address is the fixture's: its host and its port.
func address(t *testing.T, s *httptest.Server) (host, port string) {
	t.Helper()
	host, port, err := net.SplitHostPort(s.Listener.Addr().String())
	require.NoError(t, err)
	return host, port
}

// allow is CAPSA_FETCH_ALLOW as the configuration reads it.
func allow(t *testing.T, list string) httpx.TrustedProxies {
	t.Helper()
	a, err := httpx.ParseTrustedProxies(list)
	require.NoError(t, err)
	return a
}

// allowed is the options of a fetch of the fixture: its address lifts the refusal of the loopback, the bound is
// a kibibyte and the time is ample.
func allowed(t *testing.T, s *httptest.Server) Options {
	t.Helper()
	host, _ := address(t, s)
	return Options{Allow: allow(t, host), MaxBytes: kib, Timeout: 10 * time.Second}
}

// hello answers "hello" to every request, and counts the requests.
func hello(hits *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "hello")
	})
}

// withPassword is an address of the fixture with a user and a password in it.
func withPassword(u string) string {
	return "http://alice:private-word@" + u[len("http://"):]
}

// refusedBy is the answer of a fetch that was refused for its address, when it was; "" when it was not.
func refusedBy(t *testing.T, err error) *addressError {
	t.Helper()
	var refused *addressError
	require.ErrorAs(t, err, &refused, "the fetch is refused for an address")
	assert.ErrorContains(t, err, EnvAllow, "a refused address names the setting")
	return refused
}

func TestPrivateAddressesAreRefused(t *testing.T) {
	var hits atomic.Int32
	s := fixture(t, hello(&hits))
	_, port := address(t, s)
	cases := []struct{ name, url, addr, why string }{
		{"loopback", s.URL + "/spec.txt", "127.0.0.1", "loopback"},
		{"the IPv6 loopback", "http://[::1]:" + port + "/spec.txt", "::1", "loopback"},
		{"a private range", "http://10.1.2.3/spec.txt", "10.1.2.3", "in a private range"},
		{"link-local, a cloud's metadata address among it", "http://169.254.169.254/latest/meta-data", "169.254.169.254", "link-local"},
		{"the unspecified address", "http://0.0.0.0:" + port + "/spec.txt", "0.0.0.0", "the unspecified address"},
		{"multicast", "http://224.0.0.1/spec.txt", "224.0.0.1", "multicast"},
		{"loopback in IPv6's dress", "http://[::ffff:127.0.0.1]:" + port + "/spec.txt", "127.0.0.1", "loopback"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Fetch(context.Background(), tc.url, Options{MaxBytes: kib, Timeout: 10 * time.Second})
			require.Nil(t, res)
			refused := refusedBy(t, err)
			assert.Equal(t, tc.addr, refused.Addr.String())
			assert.Equal(t, tc.why, refused.Why)
		})
	}
	assert.Zero(t, hits.Load(), "no refused address was connected to: the unspecified one reaches the fixture")
}

// literal is an address as a URL's host spells it: an IPv6 one between brackets.
func literal(ip string) string {
	if netip.MustParseAddr(ip).Is6() {
		return "[" + ip + "]"
	}
	return ip
}

// The fetch refuses by its door every range the rule keeps in reserve: the rows are read from the rule itself, the
// list a webhook's tests are asked of too (internal/service), so the two doors cannot refuse apart. Nothing is
// dialed: the refusal comes before the connection.
func TestTheReservedRangesAreRefused(t *testing.T) {
	for _, p := range httpx.ReservedRanges() {
		ip := p.Addr().Next().Next()
		t.Run(p.String(), func(t *testing.T) {
			res, err := Fetch(context.Background(), "http://"+literal(ip.String())+"/spec.txt",
				Options{MaxBytes: kib, Timeout: 10 * time.Second})
			require.Nil(t, res)
			refused := refusedBy(t, err)
			assert.Equal(t, ip.String(), refused.Addr.String())
			assert.Equal(t, "in a range kept in reserve", refused.Why)
		})
	}
}

func TestTheAllowListLiftsTheRefusal(t *testing.T) {
	var hits atomic.Int32
	s := fixture(t, hello(&hits))
	res, err := Fetch(context.Background(), s.URL+"/notes/spec%20v2.txt", allowed(t, s))
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(body))
	assert.Equal(t, "spec v2.txt", res.Name)
	assert.Equal(t, int64(5), res.Declared)
	assert.Equal(t, "text/plain; charset=utf-8", res.ContentType)
	assert.Equal(t, s.URL+"/notes/spec%20v2.txt", res.URL)
	assert.EqualValues(t, 1, hits.Load())
}

func TestANameIsResolvedOnce(t *testing.T) {
	var hits, lookups atomic.Int32
	s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "hello from "+r.Host)
	}))
	host, port := address(t, s)
	o := allowed(t, s)
	// The name answers the fixture's address at the check, and a private one to every question after it.
	o.Lookup = func(_ context.Context, name string) ([]netip.Addr, error) {
		require.Equal(t, "files.test", name)
		if lookups.Add(1) == 1 {
			return []netip.Addr{netip.MustParseAddr(host)}, nil
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
	}
	res, err := Fetch(context.Background(), "http://files.test:"+port+"/spec.txt", o)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, "hello from files.test:"+port, string(body), "the connection went to the address checked")
	assert.EqualValues(t, 1, lookups.Load(), "never to the name again")
	assert.EqualValues(t, 1, hits.Load())
}

func TestANameToAPrivateAddress(t *testing.T) {
	var hits atomic.Int32
	s := fixture(t, hello(&hits))
	_, port := address(t, s)
	o := allowed(t, s)
	cases := []struct {
		name  string
		addrs []string
	}{
		{"a private one", []string{"10.0.0.1"}},
		{"a public one and a private one", []string{"93.184.216.34", "192.168.1.1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o.Lookup = func(context.Context, string) ([]netip.Addr, error) {
				addrs := make([]netip.Addr, 0, len(tc.addrs))
				for _, a := range tc.addrs {
					addrs = append(addrs, netip.MustParseAddr(a))
				}
				return addrs, nil
			}
			res, err := Fetch(context.Background(), "http://files.test:"+port+"/spec.txt", o)
			require.Nil(t, res)
			refused := refusedBy(t, err)
			assert.Equal(t, "files.test", refused.Host)
			assert.Equal(t, tc.addrs[len(tc.addrs)-1], refused.Addr.String())
		})
	}
	assert.Zero(t, hits.Load())
}

// A refused address is named by its host and the rule alone: the address the resolver answered never reaches
// the text. A refusal is read in the transcript, where the text that asked for the name reads too, and the
// address maps the network behind the server for whoever reads it there; the host and the rule are what the
// caller acts on. The struct keeps the address for an operator's line.
func TestARefusedAddressNamesTheHostAndTheRuleAlone(t *testing.T) {
	cases := []struct{ name, host, addr, why, head string }{
		{"a private range", "db.internal", "10.2.3.4", "in a private range", "10.2.3"},
		{"a cloud's metadata address", "metadata.internal", "169.254.169.254", "link-local", "169.254.169"},
		{"the loopback", "cache.internal", "127.0.0.1", "loopback", "127.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := Options{MaxBytes: kib, Timeout: 10 * time.Second}
			o.Lookup = func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(tc.addr)}, nil
			}
			res, err := Fetch(context.Background(), "http://"+tc.host+"/x.pdf", o)
			require.Nil(t, res)
			refused := refusedBy(t, err)
			assert.Equal(t, tc.host, refused.Host)
			assert.Equal(t, tc.addr, refused.Addr.String(), "the struct keeps the address for an operator's line")
			assert.Equal(t, tc.why, refused.Why)
			text := err.Error()
			assert.Contains(t, text, tc.host, "the host is named")
			assert.Contains(t, text, tc.why, "the rule is named")
			assert.NotContains(t, text, tc.addr, "the resolved address is not in the text")
			assert.NotContains(t, text, tc.head, "nor its first three octets")
		})
	}
}

func TestAResolutionThatFails(t *testing.T) {
	s := fixture(t, hello(&atomic.Int32{}))
	o := allowed(t, s)
	o.Lookup = func(context.Context, string) ([]netip.Addr, error) {
		return nil, errors.New("no such host")
	}
	_, port := address(t, s)
	res, err := Fetch(context.Background(), "http://files.test:"+port+"/spec.txt", o)
	require.Nil(t, res)
	assert.ErrorContains(t, err, `resolve "files.test"`)
	o.Lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, nil }
	res, err = Fetch(context.Background(), "http://files.test:"+port+"/spec.txt", o)
	require.Nil(t, res)
	assert.ErrorContains(t, err, "resolves to no address")
}

// chain answers a redirect from /n to /n+1 while n is under last, and a text at the end; it counts the
// requests it was asked.
func chain(hits *atomic.Int32, last int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		n, err := strconv.Atoi(r.URL.Path[1:])
		if err == nil && n < last {
			http.Redirect(w, r, "/"+strconv.Itoa(n+1), http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "the end")
	})
}

func TestRedirects(t *testing.T) {
	t.Run("three are followed, by the same rules", func(t *testing.T) {
		var hits atomic.Int32
		s := fixture(t, chain(&hits, 3))
		res, err := Fetch(context.Background(), s.URL+"/0", allowed(t, s))
		require.NoError(t, err)
		t.Cleanup(func() { _ = res.Body.Close() })
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, "the end", string(body))
		assert.Equal(t, s.URL+"/3", res.URL)
		assert.Equal(t, "3", res.Name)
		assert.EqualValues(t, 4, hits.Load())
	})
	t.Run("a fourth is refused", func(t *testing.T) {
		var hits atomic.Int32
		s := fixture(t, chain(&hits, 9))
		res, err := Fetch(context.Background(), s.URL+"/0", allowed(t, s))
		require.Nil(t, res)
		require.ErrorIs(t, err, errRedirects)
		assert.EqualValues(t, 4, hits.Load(), "the first and three redirects were asked; the target of the fourth never")
	})
	t.Run("to a private hop", func(t *testing.T) {
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://10.0.0.1/spec.txt", http.StatusFound)
		}))
		res, err := Fetch(context.Background(), s.URL+"/away", allowed(t, s))
		require.Nil(t, res)
		refused := refusedBy(t, err)
		assert.Equal(t, "10.0.0.1", refused.Addr.String())
	})
	t.Run("to another scheme", func(t *testing.T) {
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "ftp://93.184.216.34/spec.txt", http.StatusFound)
		}))
		res, err := Fetch(context.Background(), s.URL+"/away", allowed(t, s))
		require.Nil(t, res)
		require.ErrorIs(t, err, errScheme)
	})
	t.Run("to an address with a password", func(t *testing.T) {
		s := fixture(t, hello(&atomic.Int32{}))
		away := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, withPassword(s.URL+"/x"), http.StatusFound)
		}))
		// The password is the fixture's own, and the answer must not carry it.
		res, err := Fetch(context.Background(), away.URL+"/away", allowed(t, away))
		require.Nil(t, res)
		require.ErrorIs(t, err, errUserInfo)
		assert.NotContains(t, err.Error(), "private-word")
	})
}

// Client is the door for a caller that makes its own requests: asked as the caller asks, a HEAD reaches the
// fixture the setting names; a refused address is the error of the request, and the door's own type is inside
// it; and the redirects are the door's — a fourth is refused, and a hop to an address that is not on the public
// Internet is.
func TestClientIsTheDoor(t *testing.T) {
	head := func(t *testing.T, c *http.Client, raw string) (*http.Response, error) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, raw, http.NoBody)
		require.NoError(t, err)
		resp, err := c.Do(req)
		return resp, err
	}
	t.Run("asked as the caller asks", func(t *testing.T) {
		var hits atomic.Int32
		s := fixture(t, hello(&hits))
		resp, err := head(t, Client(allowed(t, s)), s.URL+"/spec.txt")
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.EqualValues(t, 1, hits.Load())
	})
	t.Run("a refused address is the error of the request", func(t *testing.T) {
		var hits atomic.Int32
		s := fixture(t, hello(&hits))
		resp, err := head(t, Client(Options{MaxBytes: kib}), s.URL+"/spec.txt")
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Nil(t, resp)
		refused := refusedBy(t, err)
		assert.Equal(t, "127.0.0.1", refused.Addr.String())
		assert.Zero(t, hits.Load())
	})
	t.Run("a fourth redirect is refused", func(t *testing.T) {
		var hits atomic.Int32
		s := fixture(t, chain(&hits, 9))
		resp, err := Client(allowed(t, s)).Get(s.URL + "/0")
		// A refused redirect is the client's own answer: the error, and the redirect's response with it.
		require.ErrorIs(t, err, errRedirects)
		if resp != nil {
			_ = resp.Body.Close()
		}
		assert.EqualValues(t, 4, hits.Load(), "the first and three redirects were asked; the target of the fourth never")
	})
	t.Run("a hop to a private address is refused", func(t *testing.T) {
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://10.0.0.1/spec.txt", http.StatusFound)
		}))
		resp, err := Client(allowed(t, s)).Get(s.URL + "/away")
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Nil(t, resp)
		refused := refusedBy(t, err)
		assert.Equal(t, "10.0.0.1", refused.Addr.String())
	})
}

func TestTheBound(t *testing.T) {
	t.Run("declared over the bound: no byte read", func(t *testing.T) {
		written := make(chan int, 1)
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(kib+1))
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			// The body waits for a reader: a fetch that read a byte would unblock it.
			<-r.Context().Done()
			written <- 0
		}))
		res, err := Fetch(context.Background(), s.URL+"/big.bin", allowed(t, s))
		require.Nil(t, res)
		var over *store.BlobTooLargeError
		require.ErrorAs(t, err, &over)
		assert.Equal(t, int64(kib+1), over.Size)
		assert.Equal(t, int64(kib), over.Max)
		select {
		case n := <-written:
			assert.Zero(t, n)
		case <-time.After(10 * time.Second):
			t.Fatal("the handler was not released: the fetch kept the body open")
		}
	})
	t.Run("counted as it streams, refused at the bound", func(t *testing.T) {
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush() // no length: the stream is chunked
			_, _ = w.Write(make([]byte, 4*kib))
		}))
		res, err := Fetch(context.Background(), s.URL+"/big.bin", allowed(t, s))
		require.NoError(t, err)
		t.Cleanup(func() { _ = res.Body.Close() })
		assert.Equal(t, int64(-1), res.Declared)
		body, err := io.ReadAll(res.Body)
		require.Error(t, err, "a stream over the bound is refused, never cut and taken for whole")
		var over *store.BlobTooLargeError
		require.ErrorAs(t, err, &over)
		assert.Equal(t, int64(kib+1), over.Size, "the bound and one are the most that are counted")
		assert.Equal(t, int64(kib), over.Max)
		assert.Len(t, body, kib)
	})
	t.Run("a file of the bound's size is whole", func(t *testing.T) {
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			_, _ = w.Write(make([]byte, kib))
		}))
		res, err := Fetch(context.Background(), s.URL+"/edge.bin", allowed(t, s))
		require.NoError(t, err)
		t.Cleanup(func() { _ = res.Body.Close() })
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Len(t, body, kib)
	})
}

func TestTheAnswer(t *testing.T) {
	t.Run("a status that is not 200", func(t *testing.T) {
		s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "gone", http.StatusNotFound)
		}))
		res, err := Fetch(context.Background(), s.URL+"/spec.txt", allowed(t, s))
		require.Nil(t, res)
		var status *statusError
		require.ErrorAs(t, err, &status)
		assert.Equal(t, http.StatusNotFound, status.Code)
	})
	t.Run("a path that names no file", func(t *testing.T) {
		s := fixture(t, hello(&atomic.Int32{}))
		res, err := Fetch(context.Background(), s.URL+"/", allowed(t, s))
		require.Nil(t, res)
		require.ErrorIs(t, err, errNoName)
	})
	t.Run("a scheme that is not http's", func(t *testing.T) {
		for _, raw := range []string{"ftp://93.184.216.34/spec.txt", "file:///etc/hosts", "spec.txt", ""} {
			res, err := Fetch(context.Background(), raw, Options{})
			require.Nil(t, res, raw)
			assert.ErrorIs(t, err, errScheme, raw)
		}
	})
	t.Run("a user and a password", func(t *testing.T) {
		var hits atomic.Int32
		s := fixture(t, hello(&hits))
		res, err := Fetch(context.Background(), withPassword(s.URL+"/spec.txt"), allowed(t, s))
		require.Nil(t, res)
		require.ErrorIs(t, err, errUserInfo)
		assert.NotContains(t, err.Error(), "private-word")
		assert.Zero(t, hits.Load())
	})
	t.Run("a query is not in an error", func(t *testing.T) {
		o := Options{MaxBytes: kib, Timeout: 10 * time.Second}
		res, err := Fetch(context.Background(), "http://127.0.0.1:9/spec.txt?signature=private-word", o)
		require.Nil(t, res)
		assert.NotContains(t, err.Error(), "private-word")
	})
}

func TestTheTimeBound(t *testing.T) {
	release := make(chan struct{})
	s := fixture(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	o := allowed(t, s)
	o.Timeout = 200 * time.Millisecond
	res, err := Fetch(context.Background(), s.URL+"/hang", o)
	require.Nil(t, res)
	require.ErrorIs(t, err, errTimeout)
	assert.ErrorContains(t, err, "200ms")
	close(release)
}

func TestNoBound(t *testing.T) {
	s := fixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, 2*kib))
	}))
	o := Options{MaxBytes: -1}
	o.Allow = allowed(t, s).Allow
	res, err := Fetch(context.Background(), s.URL+"/any.bin", o)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Len(t, body, 2*kib)
}
