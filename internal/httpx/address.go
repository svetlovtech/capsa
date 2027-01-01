package httpx

import (
	"net/netip"
	"slices"
)

// reserved are ranges that are neither private nor link-local and are not on the public Internet either: this
// network, the shared address space (a carrier's NAT, an overlay network's), benchmarking, the block kept in
// reserve, and IPv6's ways of carrying an address of IPv4 — compatible, NAT64 and 6to4.
var reserved = []netip.Prefix{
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

// NotPublic is the rule of an address a caller named, as every client capsa sends on one reads it: the fetch of a
// file and a token's webhook, which share nothing else — so the rule stands in this leaf and is written once. It
// is why the address is not on the public Internet — loopback, a private range, link-local, the unspecified
// address, multicast, a range in reserve —; "" for a public one. An address of IPv4 in IPv6's dress, and one with
// a zone, are the address they are.
func NotPublic(ip netip.Addr) string {
	ip = ip.WithZone("").Unmap()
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
	return slices.ContainsFunc(reserved, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// ReservedRanges answers a copy of the ranges kept in reserve. The doors' tests read their rows from it: a range
// added here is asked of every door with no hand, and a caller's edit of the answer moves no rule.
func ReservedRanges() []netip.Prefix {
	return slices.Clone(reserved)
}
