package bearer

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// The trusted proxies: the peers whose X-Forwarded-For names the client to the login's throttle. One setting
// moves one thing, the key the throttle counts a caller by. Loopback, LoopbackHost and SameOrigin read the TCP
// peer as they always did, and the bearer reads no header of the kind. The list is a leaf's (httpx.TrustedProxies):
// the fetch's allow-list is the same list, read from its own setting.

// EnvTrustedProxies names the list of the proxies whose word of the client's address is taken (CAPSA_TRUSTED_PROXIES).
const EnvTrustedProxies = "CAPSA_TRUSTED_PROXIES"

// forwardedFor is the header a proxy names the addresses a request came through: the client's first, then one
// entry for each proxy that sent it on, each having appended the peer it saw.
const forwardedFor = "X-Forwarded-For"

// ClientAddr is the address the login's throttle counts a caller by. It is the peer, and for a peer in the
// trusted proxies alone it is what X-Forwarded-For names: the header is read from the right, past every address
// that is itself trusted, and the first outside the list is the client. Nothing to the left of it is read: a
// browser may have written that itself. The header's lines are one chain, so a proxy that adds a line of its
// own is read the same as one that joins. A header that is absent, that holds an entry which is not an address,
// or that names trusted addresses alone leaves the peer as the key, and a peer outside the list has its header
// never read.
//
// Peer stays the TCP peer for everything else: the rule of the loopback-only routes, the origin check and the
// bearer never ask this.
func ClientAddr(r *http.Request, trusted httpx.TrustedProxies) string {
	peer := Peer(r)
	if !trusted.Trusted(peer) {
		return peer
	}
	lines := r.Header.Values(forwardedFor)
	for _, line := range slices.Backward(lines) {
		for {
			cut := strings.LastIndexByte(line, ',')
			addr, ok := headerAddr(strings.TrimSpace(line[cut+1:]))
			if !ok {
				return peer
			}
			if !trusted.Trusted(addr.String()) {
				return addr.String()
			}
			if cut < 0 {
				break
			}
			line = line[:cut]
		}
	}
	return peer
}

// headerAddr reads one entry of the header as the list reads an address: an IPv4 address in IPv6's dress is the
// IPv4 address it carries, and an address with a zone is not an address. The list is asked of the address by its
// text, so a client found outside the list is answered as the list would have kept it.
func headerAddr(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}
