package httpx

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rule of an address: every way of not being on the public Internet by its name, and a public address.
func TestNotPublic(t *testing.T) {
	cases := []struct {
		ip  string
		why string
	}{
		{"127.0.0.1", "loopback"},
		{"::1", "loopback"},
		{"10.0.0.1", "in a private range"},
		{"172.16.0.1", "in a private range"},
		{"192.168.1.1", "in a private range"},
		{"fd00::1", "in a private range"},
		{"169.254.169.254", "link-local"},
		{"fe80::1", "link-local"},
		{"0.0.0.0", "the unspecified address"},
		{"::", "the unspecified address"},
		{"224.0.0.1", "multicast"},
		{"ff02::1", "multicast"},
		{"100.64.0.1", "in a range kept in reserve"},
		{"240.0.0.1", "in a range kept in reserve"},
		{"64:ff9b::a9fe:a9fe", "in a range kept in reserve"},
		{"2002:0a00:0001::1", "in a range kept in reserve"},
		{"::ffff:100.64.0.1", "in a range kept in reserve"},
		{"fe80::1%eth0", "link-local"},
		{"1.1.1.1", ""},
		{"8.8.8.8", ""},
		{"93.184.216.34", ""},
		{"2606:4700::1111", ""},
		{"2a00:1450:4001:81b::200e", ""},
	}
	for _, tc := range cases {
		t.Run(tc.ip, func(t *testing.T) {
			assert.Equal(t, tc.why, NotPublic(netip.MustParseAddr(tc.ip)))
		})
	}
}

// The list the rule reads is the one every door is asked of: the shared address space and IPv6's ways of carrying
// an address of IPv4 are in it, and the rule refuses every range of it — its second address, since the first two
// of two of them are the unspecified address and the loopback. The answer is a copy: an edit of it moves no rule.
func TestReservedRanges(t *testing.T) {
	ranges := ReservedRanges()
	for _, want := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "::/96",
		"64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16"} {
		assert.Contains(t, ranges, netip.MustParsePrefix(want))
	}
	for _, p := range ranges {
		ip := p.Addr().Next().Next()
		require.True(t, p.Contains(ip), p.String())
		assert.Equal(t, "in a range kept in reserve", NotPublic(ip), p.String())
	}
	ranges[0] = netip.MustParsePrefix("203.0.113.0/24")
	assert.Equal(t, "in a range kept in reserve", NotPublic(netip.MustParsePrefix("0.0.0.0/8").Addr().Next().Next()),
		"the answer was a copy: the rule still refuses its own first range")
}
