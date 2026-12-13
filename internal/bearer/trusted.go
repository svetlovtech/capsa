package bearer

import (
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// The trusted proxies: the peers whose X-Forwarded-For names the client to the login's throttle. One setting
// moves one thing, the key the throttle counts a caller by. Loopback, LoopbackHost and SameOrigin read the TCP
// peer as they always did, and the bearer reads no header of the kind.

// EnvTrustedProxies names the list of the proxies whose word of the client's address is taken (CAPSA_TRUSTED_PROXIES).
const EnvTrustedProxies = "CAPSA_TRUSTED_PROXIES"

// forwardedFor is the header a proxy names the addresses a request came through: the client's first, then one
// entry for each proxy that sent it on, each having appended the peer it saw.
const forwardedFor = "X-Forwarded-For"

// TrustedProxies is the list CAPSA_TRUSTED_PROXIES names: IP addresses and CIDR ranges, in the order named. Only
// ParseTrustedProxies makes one that is not empty, and the zero value trusts nobody. It is read at a request and
// never written.
type TrustedProxies struct {
	ranges []netip.Prefix // an address is kept as a range of one
}

// ParseTrustedProxies reads the list: IPv4 and IPv6 addresses and CIDR ranges apart by commas, the spaces around
// an entry ignored. Unset or empty trusts nobody. An entry that is neither is refused by name, and a hostname is
// neither: a name would be resolved at every request. An IPv4 address in IPv6's dress (::ffff:127.0.0.1) is the
// IPv4 address it carries, and a range written so is a range of IPv4. The error names the entry alone: the
// setting is named by the one that reads it.
func ParseTrustedProxies(raw string) (TrustedProxies, error) {
	var p TrustedProxies
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		one, ok := trustedRange(entry)
		if !ok {
			return TrustedProxies{}, fmt.Errorf("%q is neither an IP address nor a CIDR range", entry)
		}
		p.ranges = append(p.ranges, one)
	}
	return p, nil
}

// trustedRange reads one entry of the list as a range: a single address as a range of one.
func trustedRange(entry string) (netip.Prefix, bool) {
	if addr, ok := trustedAddr(entry); ok {
		return netip.PrefixFrom(addr, addr.BitLen()), true
	}
	prefix, err := netip.ParsePrefix(entry)
	if err != nil {
		return netip.Prefix{}, false
	}
	if prefix.Addr().Is4In6() {
		// ::ffff:a.b.c.d/n covers a.b.c.d/(n − 96); below 96 it is not a range of IPv4 alone.
		if prefix.Bits() < 96 {
			return netip.Prefix{}, false
		}
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked(), true
}

// trustedAddr reads an address as the list and the header are compared by: an IPv4 address in IPv6's dress is the
// IPv4 address it carries. An address with a zone is not read: a range never names one.
func trustedAddr(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// Trusted tells whether an address — a peer as Peer names it — is in the list. One that does not parse is not.
func (p TrustedProxies) Trusted(addr string) bool {
	ip, ok := trustedAddr(addr)
	return ok && p.has(ip)
}

// has tells whether a parsed address is in the list.
func (p TrustedProxies) has(ip netip.Addr) bool {
	for _, one := range p.ranges {
		if one.Contains(ip) {
			return true
		}
	}
	return false
}

// String is the list as its setting is written: the addresses and the ranges apart by commas, in the order named;
// "" when it is empty.
func (p TrustedProxies) String() string {
	entries := make([]string, 0, len(p.ranges))
	for _, one := range p.ranges {
		if one.Bits() == one.Addr().BitLen() {
			entries = append(entries, one.Addr().String())
			continue
		}
		entries = append(entries, one.String())
	}
	return strings.Join(entries, ",")
}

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
func ClientAddr(r *http.Request, trusted TrustedProxies) string {
	peer := Peer(r)
	if !trusted.Trusted(peer) {
		return peer
	}
	lines := r.Header.Values(forwardedFor)
	for _, line := range slices.Backward(lines) {
		for {
			cut := strings.LastIndexByte(line, ',')
			addr, ok := trustedAddr(strings.TrimSpace(line[cut+1:]))
			if !ok {
				return peer
			}
			if !trusted.has(addr) {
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
