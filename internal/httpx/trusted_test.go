package httpx

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The list: addresses and ranges apart by commas, an address in IPv6's dress as the IPv4 it carries, and the
// entries that are refused by name.
func TestParseTrustedProxies(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"unset", "", ""},
		{"spaces alone", " , ", ""},
		{"one address", "127.0.0.1", "127.0.0.1"},
		{"spaces around an entry", " 10.0.0.1 , 2001:db8::1 ", "10.0.0.1,2001:db8::1"},
		{"a range is masked, and in the order named", "10.0.0.0/8, 192.0.2.1, 2001:db8::/48", "10.0.0.0/8,192.0.2.1,2001:db8::/48"},
		{"an address in IPv6's dress", "::ffff:127.0.0.1", "127.0.0.1"},
		{"a range in IPv6's dress", "::ffff:10.0.0.0/104", "10.0.0.0/8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTrustedProxies(tc.raw)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.String())
		})
	}
	for _, entry := range []string{"localhost", "proxy.example.test", "10.0.0.0/33", "2001:db8::/129", "fe80::1%eth0",
		"::ffff:10.0.0.0/80", "127.0.0.1:8116", "http://127.0.0.1", "10.0.0.1 10.0.0.2"} {
		got, err := ParseTrustedProxies("127.0.0.1, " + entry)
		require.Error(t, err, entry)
		assert.Equal(t, `"`+entry+`" is neither an IP address nor a CIDR range`, err.Error(), entry)
		assert.Empty(t, got.String(), "a refused list is nobody's")
	}
}

// The list holds an address by a range, as the address itself, and through IPv6's dress; the zero value trusts
// nobody.
func TestTrustedProxiesTrusted(t *testing.T) {
	trusted, err := ParseTrustedProxies("127.0.0.1, 10.0.0.0/8, 2001:db8::/48")
	require.NoError(t, err)
	for _, addr := range []string{"127.0.0.1", "10.1.2.3", "2001:db8::1", "::ffff:127.0.0.1", "::ffff:10.1.2.3"} {
		assert.True(t, trusted.Trusted(addr), addr)
	}
	for _, addr := range []string{"127.0.0.2", "192.0.2.1", "2001:db9::1", "fe80::1%eth0", "", "localhost", "@"} {
		assert.False(t, trusted.Trusted(addr), addr)
		assert.False(t, (TrustedProxies{}).Trusted(addr), "the zero value trusts nobody: %s", addr)
	}
}
