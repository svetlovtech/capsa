package httpx

import (
	"fmt"
	"net/netip"
	"strings"
)

// A list of IP addresses and CIDR ranges, read from a setting and asked of an address. Two settings are written
// this way: CAPSA_TRUSTED_PROXIES, the peers whose X-Forwarded-For names the client to the login's throttle, and
// CAPSA_FETCH_ALLOW, the addresses memory_attach may fetch a file from although they are not on the public
// Internet. The list stands in a leaf because its two readers — the gate of the login and the client that fetches
// a file — share nothing else, and neither imports the other for it.

// TrustedProxies is a list of IP addresses and CIDR ranges, in the order a setting names them: CAPSA_TRUSTED_PROXIES
// for the login's throttle, CAPSA_FETCH_ALLOW for the fetch. Only ParseTrustedProxies makes one that is not empty,
// and the zero value trusts nobody. It is read at a request and never written.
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

// trustedAddr reads an address as the list keeps it and compares it by: an IPv4 address in IPv6's dress is the
// IPv4 address it carries. An address with a zone is not read: a range never names one.
func trustedAddr(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// Trusted tells whether an address is in the list — a peer as its host is named, without the port, or an address
// as its text. One that does not parse is not.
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
