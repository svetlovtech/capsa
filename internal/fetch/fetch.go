// Package fetch reads a file by its URL, as memory_attach takes one: http and https alone; every address that
// is not on the public Internet is refused unless CAPSA_FETCH_ALLOW lifts the refusal for it; at most three
// redirects, every hop by the same rules; thirty seconds the whole; and the file's bound — a length declared
// over it is refused before a byte is read, and a stream that declared none is counted as it flows and refused
// at the bound. The connection is made to the address that was checked, never to the name again. No model is
// called and nothing is summarised: the bytes are the caller's.
package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
	"github.com/svetlovtech/capsa/internal/store"
)

const (
	// EnvAllow names the setting whose list of ranges and addresses lifts the refusal of the private ones.
	EnvAllow = "CAPSA_FETCH_ALLOW"

	// Timeout is the time a fetch takes at most when the options name none: from the first byte to the last,
	// the redirects between.
	timeout = 30 * time.Second

	// MaxRedirects is how many redirects a fetch follows; a fourth is refused.
	maxRedirects = 3

	// connectTimeout is how long one connection may take to be made.
	connectTimeout = 10 * time.Second

	// handshakeTimeout is how long a TLS handshake may take.
	handshakeTimeout = 10 * time.Second

	// maxHeaderBytes is the bound of an answer's head: a head is never a file.
	maxHeaderBytes = 64 << 10

	// userAgent is what a fetch says it is.
	userAgent = "capsa"
)

var (
	// ErrScheme marks a URL whose scheme is neither http nor https.
	errScheme = errors.New("capsa: the URL is neither http nor https")

	// ErrUserInfo marks a URL that carries a user and a password: refused, and never sent.
	errUserInfo = errors.New("capsa: a URL with a user and a password is refused")

	// ErrRedirects marks a fetch that would follow a fourth redirect.
	errRedirects = errors.New("capsa: more than three redirects")

	// ErrTimeout marks a fetch that ran out of its time.
	errTimeout = errors.New("capsa: the fetch ran out of its time")

	// ErrNoName marks a URL whose path names no file.
	errNoName = errors.New("capsa: the URL's path names no file")

	// reserved are ranges that are neither private nor link-local and are not on the public Internet either:
	// this network, the shared address space (a carrier's NAT, an overlay network's), benchmarking, the block
	// kept in reserve, and IPv6's ways of carrying an address of IPv4 — compatible, NAT64 and 6to4.
	reserved = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/96"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("2001::/32"),
		netip.MustParsePrefix("2002::/16"),
	}
)

// AddressError is a refused address: the host asked, the address it resolved to and why it is not on the public
// Internet. The text names the host and the rule alone, never the address: an answer is read in the transcript,
// where the text that named the host reads too, and the address maps the network behind the server for it. Addr
// stays on the struct for an operator's line.
type addressError struct {
	Host string
	Addr netip.Addr
	Why  string
}

func (e *addressError) Error() string {
	return e.Host + " resolves to an address that is " + e.Why + " and is refused; " + EnvAllow +
		" names the ranges and addresses the refusal lifts for"
}

// StatusError is an answer whose status is not 200: a file is what a 200 answers, and nothing else is read.
type statusError struct {
	Code int
}

func (e *statusError) Error() string {
	return "the server answered " + strconv.Itoa(e.Code) + ", not 200"
}

// Options is what a fetch is asked with. Allow is CAPSA_FETCH_ALLOW as the configuration read it; MaxBytes is
// the file's bound (CAPSA_FILE_MAX_MB), zero for none; timeout zero is timeout. Lookup resolves a host to its
// addresses: a test's seam, and the system's resolver when nil.
type Options struct {
	Allow    httpx.TrustedProxies
	MaxBytes int64
	Timeout  time.Duration
	Lookup   func(ctx context.Context, host string) ([]netip.Addr, error)
}

// Result is a file fetched: its bytes as a stream under the bound, which the caller closes, and what the answer
// said of them.
type result struct {
	Body        io.ReadCloser
	URL         string // the address at the end of the redirects
	Name        string // the file's name: the last segment of the address's path
	ContentType string
	Declared    int64 // Content-Length; −1 when the answer declared none
}

// Fetch reads a file by its URL. Every address the host resolves to is checked before one is connected to, and
// the connection goes to that address itself; a redirect is a new request by the same rules, and three are the
// most. A length over the bound is refused before a byte of the body is read; a stream without one is counted
// by the result's body and refused at the bound. The whole takes timeout at most, the body's reading included.
func Fetch(ctx context.Context, raw string, o Options) (*result, error) {
	u, err := parseURL(raw)
	if err != nil {
		return nil, err
	}
	d := &dialer{allow: o.Allow, lookup: o.Lookup, dial: &net.Dialer{Timeout: connectTimeout}}
	tr := d.transport()
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, CheckRedirect: hop, Timeout: o.timeout()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("fetch: the request: %w", err)
	}
	// The bytes as they are: no encoding is asked for, so a declared length is the file's own.
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, fetchError(err, c.Timeout)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &statusError{Code: resp.StatusCode}
	}
	if o.MaxBytes > 0 && resp.ContentLength > o.MaxBytes {
		_ = resp.Body.Close()
		return nil, &store.BlobTooLargeError{Size: resp.ContentLength, Max: o.MaxBytes}
	}
	final := resp.Request.URL
	name := fileName(final)
	if name == "" {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: %s", errNoName, place(final))
	}
	return &result{
		Body:        &boundedBody{rc: resp.Body, max: maxBytesOf(o.MaxBytes), limit: c.Timeout},
		URL:         final.String(),
		Name:        name,
		ContentType: resp.Header.Get("Content-Type"),
		Declared:    resp.ContentLength,
	}, nil
}

// parseURL reads the address a fetch is given: http and https alone, a host, and never a user and a password —
// a secret in an address would reach a log line.
func parseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("fetch: the URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: %q", errScheme, u.Scheme)
	}
	if u.User != nil {
		return nil, errUserInfo
	}
	if u.Host == "" {
		return nil, fmt.Errorf("fetch: the URL names no host: %q", place(u))
	}
	return u, nil
}

// place is an address as an error may name it: the scheme, the host and the path — never a query, which can
// carry a signature.
func place(u *url.URL) string {
	return u.Scheme + "://" + u.Host + u.Path
}

// fileName is the file's name of an address: the last segment of its path, empty when the path names none.
func fileName(u *url.URL) string {
	last := path.Base(u.EscapedPath())
	if last == "" || last == "." || last == "/" {
		return ""
	}
	name, err := url.PathUnescape(last)
	if err != nil {
		return ""
	}
	return name
}

// hop is what a client asks before it follows a redirect: at most three, and each new address by the rules of
// the first — the scheme, and never a user and a password.
func hop(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("%w: the redirect's scheme is %q", errScheme, req.URL.Scheme)
	}
	if req.URL.User != nil {
		return fmt.Errorf("%w: in the redirect's address", errUserInfo)
	}
	if len(via) > maxRedirects {
		return fmt.Errorf("%w: %s", errRedirects, place(req.URL))
	}
	return nil
}

// fetchError words a failure of the exchange: a refused address as it is; one that ran out of time with the
// bound and what to do; the rest without the address's query, which a client's error carries.
func fetchError(err error, limit time.Duration) error {
	if refused, ok := errors.AsType[*addressError](err); ok {
		return refused
	}
	if ue, ok := errors.AsType[*url.Error](err); ok {
		err = ue.Err
	}
	var ne net.Error
	if (errors.As(err, &ne) && ne.Timeout()) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %s is the whole of a fetch; a file nearer or smaller is fetched in time", errTimeout, limit)
	}
	return fmt.Errorf("fetch: %w", err)
}

// timeout is the options' time bound, timeout when none is named.
func (o Options) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return timeout
}

// maxBytesOf is the options' bound; a negative one is none.
func maxBytesOf(bound int64) int64 {
	if bound > 0 {
		return bound
	}
	return 0
}

// boundedBody is a fetched body under the file's bound: a stream that declared no length is counted as it
// flows and refused at the bound — the bytes over it are never given, so a file is never cut and taken for
// whole, and one of the bound's size is read to its end.
type boundedBody struct {
	rc    io.ReadCloser
	n     int64
	max   int64
	limit time.Duration // the time the whole of the fetch takes
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if b.max <= 0 {
		n, err := b.rc.Read(p)
		b.n += int64(n)
		return n, b.timed(err)
	}
	if room := b.max - b.n; room > 0 {
		if int64(len(p)) > room {
			p = p[:room]
		}
		n, err := b.rc.Read(p)
		b.n += int64(n)
		return n, b.timed(err)
	}
	return b.over()
}

// over is the bound reached and the stream not known to be over: one byte more refuses — the bound and one are
// the most that are ever counted —, and an end is an end.
func (b *boundedBody) over() (int, error) {
	var one [1]byte
	n, err := b.rc.Read(one[:])
	b.n += int64(n)
	if n > 0 {
		return 0, &store.BlobTooLargeError{Size: b.n, Max: b.max}
	}
	return 0, b.timed(err)
}

func (b *boundedBody) Close() error {
	if err := b.rc.Close(); err != nil {
		return fmt.Errorf("fetch: close the body: %w", err)
	}
	return nil
}

// timed keeps an end as an end and an error as it is, unless the time ran out: then it says so, naming the bound
// the body ran out of, and what to do.
func (b *boundedBody) timed(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return err
	}
	return fetchError(err, b.limit)
}

// dialer connects a fetch to the address that was checked: a name is resolved once — by the system's resolver,
// or by a test's seam —, every address it answers is checked, and the connection goes to an address itself,
// never to the name again.
type dialer struct {
	allow  httpx.TrustedProxies
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	dial   *net.Dialer
}

// transport is how a fetch connects: by the dialer alone, never through a proxy — the environment's is another
// door —, HTTP/1.1 alone, and no connection kept for a next call: every fetch is checked from its first address,
// and its connection ends with its body. (HTTP/2 would keep one connection for many requests, and an idle one
// outlives the fetch that opened it.)
func (d *dialer) transport() *http.Transport {
	return &http.Transport{
		DialContext:            d.connect,
		Proxy:                  nil,
		DisableKeepAlives:      true,
		TLSNextProto:           map[string]func(string, *tls.Conn) http.RoundTripper{},
		TLSHandshakeTimeout:    handshakeTimeout,
		MaxResponseHeaderBytes: maxHeaderBytes,
	}
}

// connect is the dial of a fetch: the addresses of the host — a literal is its own —, each checked, and the
// connection made to the address itself. A name with one refused address is refused whole.
func (d *dialer) connect(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	addrs, err := d.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range addrs {
		if err := check(host, ip, d.allow); err != nil {
			return nil, err
		}
	}
	var last error
	for _, ip := range addrs {
		conn, err := d.dial.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		last = fmt.Errorf("fetch: connect to %s: %w", ip, err)
	}
	return nil, last
}

// resolve is a host's addresses: a literal address is its own, and a name is asked once — by the seam when the
// options gave one, else by the system's resolver.
func (d *dialer) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	lookup := d.lookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs, err := lookup(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("fetch: resolve %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("fetch: %q resolves to no address", host)
	}
	return addrs, nil
}

// check refuses an address that is not on the public Internet unless the setting's list lifts the refusal for
// it: the error names the host, why, and the setting, and keeps the address off its text.
func check(host string, ip netip.Addr, allow httpx.TrustedProxies) error {
	ip = ip.WithZone("").Unmap()
	why := notPublic(ip)
	if why == "" || allow.Trusted(ip.String()) {
		return nil
	}
	return &addressError{Host: host, Addr: ip, Why: why}
}

// notPublic is why an address is not on the public Internet — loopback, a private range, link-local, the
// unspecified address, multicast, a range in reserve —; empty for a public one. An address of IPv4 in IPv6's
// dress is the address it carries.
func notPublic(ip netip.Addr) string {
	switch {
	case ip.IsLoopback():
		return "loopback"
	case ip.IsPrivate():
		return "in a private range"
	case ip.IsLinkLocalUnicast():
		return "link-local"
	case ip.IsUnspecified():
		return "the unspecified address"
	case ip.IsMulticast(), ip.IsLinkLocalMulticast():
		return "multicast"
	case inReserved(ip):
		return "in a range kept in reserve"
	case !ip.IsGlobalUnicast():
		return "not a public unicast address"
	}
	return ""
}

// inReserved tells whether an address stands in one of the ranges kept in reserve.
func inReserved(ip netip.Addr) bool {
	for _, p := range reserved {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
