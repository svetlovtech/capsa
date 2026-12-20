package service

// The rule of a webhook's address, the secret and the signature: unit tests, no server — the resolver is the
// service's own seam.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// stubResolver answers what a test names for a host: the addresses, or an error — a name that does not resolve.
type stubResolver struct {
	addrs map[string][]string
	err   error
}

func (r stubResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.addrs[host], nil
}

func webhookService(t *testing.T, resolver webhookResolver) *Service {
	t.Helper()
	s := New(nil, nil, nil, Config{})
	s.webhookLookup = resolver
	return s
}

func TestWebhookAddressRule(t *testing.T) {
	public := stubResolver{addrs: map[string][]string{
		"hooks.example.test": {"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"},
	}}
	for name, tc := range map[string]struct {
		raw      string
		resolver webhookResolver
		refused  bool
	}{
		"https with a host":                    {raw: "https://hooks.example.test/capsa", resolver: public},
		"https with a host and no path":        {raw: "https://hooks.example.test", resolver: public},
		"https on 443, named":                  {raw: "https://hooks.example.test:443/capsa?x=1", resolver: public},
		"a public literal address":             {raw: "https://93.184.216.34/hook"},
		"a public literal address in v6":       {raw: "https://[2606:2800:220:1:248:1893:25c8:1946]/hook"},
		"spaces around":                        {raw: "  https://hooks.example.test/hook ", resolver: public},
		"http":                                 {raw: "http://hooks.example.test/hook", resolver: public, refused: true},
		"another scheme":                       {raw: "ftp://hooks.example.test/hook", refused: true},
		"no scheme and a host-looking word":    {raw: "hooks.example.test/hook", refused: true},
		"no host":                              {raw: "https:///hook", refused: true},
		"nothing":                              {raw: "", refused: true},
		"userinfo":                             {raw: "https://user@hooks.example.test/hook", resolver: public, refused: true},
		"a fragment":                           {raw: "https://hooks.example.test/hook#frag", resolver: public, refused: true},
		"another port":                         {raw: "https://hooks.example.test:8443/hook", resolver: public, refused: true},
		"localhost by name":                    {raw: "https://localhost/hook", refused: true},
		"localhost under a name":               {raw: "https://capsa.localhost/hook", refused: true},
		"the v4 loopback":                      {raw: "https://127.0.0.1/hook", refused: true},
		"the v4 loopback's other end":          {raw: "https://127.255.255.254:443/hook", refused: true},
		"the v6 loopback":                      {raw: "https://[::1]/hook", refused: true},
		"the v6 loopback in v4's clothing":     {raw: "https://[::ffff:127.0.0.1]/hook", refused: true},
		"RFC 1918, ten":                        {raw: "https://10.0.0.1/hook", refused: true},
		"RFC 1918, twelve bits":                {raw: "https://172.16.0.1/hook", refused: true},
		"RFC 1918, the outside of twelve bits": {raw: "https://172.32.0.1/hook"},
		"RFC 1918, a hundred ninety-two":       {raw: "https://192.168.1.1/hook", refused: true},
		"link-local":                           {raw: "https://169.254.169.254/latest/meta-data", refused: true},
		"v6 link-local":                        {raw: "https://[fe80::1]/hook", refused: true},
		"unique-local":                         {raw: "https://[fc00::1]/hook", refused: true},
		"unique-local, the other half":         {raw: "https://[fd12:3456:789a::1]/hook", refused: true},
		"unspecified":                          {raw: "https://0.0.0.0/hook", refused: true},
		"multicast":                            {raw: "https://224.0.0.1/hook", refused: true},
		"a public name that resolves to a private address":         {raw: "https://hooks.example.test/hook", resolver: stubResolver{addrs: map[string][]string{"hooks.example.test": {"10.1.2.3"}}}, refused: true},
		"a public name with one private address among public ones": {raw: "https://hooks.example.test/hook", resolver: stubResolver{addrs: map[string][]string{"hooks.example.test": {"93.184.216.34", "192.168.0.2"}}}, refused: true},
		"a name that resolves to the loopback":                     {raw: "https://hooks.example.test/hook", resolver: stubResolver{addrs: map[string][]string{"hooks.example.test": {"::1"}}}, refused: true},
		"a name that does not resolve":                             {raw: "https://nx.example.test/hook", resolver: stubResolver{err: errors.New("no such host")}, refused: true},
		"a name that resolves to nothing":                          {raw: "https://hooks.example.test/hook", resolver: stubResolver{addrs: map[string][]string{"hooks.example.test": {}}}, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := webhookService(t, tc.resolver)
			u, err := s.validWebhook(t.Context(), tc.raw)
			if tc.refused {
				require.ErrorIs(t, err, ErrInvalidWebhook)
				assert.NotContains(t, err.Error(), "example.test", "the refusal names the rule, never the value")
				assert.NotContains(t, err.Error(), "10.1.2.3")
				assert.Nil(t, u)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, u)
			assert.Equal(t, "https", u.Scheme)
		})
	}
}

func TestWebhookSecretIsMintedOnceAndShownAsHex(t *testing.T) {
	a, err := mintWebhookSecret()
	require.NoError(t, err)
	b, err := mintWebhookSecret()
	require.NoError(t, err)
	assert.Len(t, a, webhookSecretBytes*2)
	assert.Len(t, b, webhookSecretBytes*2)
	assert.NotEqual(t, a, b, "random, never twice the same")
	_, err = hex.DecodeString(a)
	assert.NoError(t, err, "hex")
}

// The signature is HMAC-SHA256 over `<timestamp>.<body>` under the secret as shown, in the header's form. The
// figures are computed apart from the code: a receiver's own implementation answers the same.
func TestWebhookSignature(t *testing.T) {
	for _, tc := range []struct {
		timestamp int64
		body      string
		want      string
	}{
		{1797756000, `{"cursor":7}`, "sha256=03e4d211a46ce8d482e50b85a6cbe1b1104238aafd8651061f8809cbdc375d6d"},
		{0, "", "sha256=631b016df8da6df7b2be6da465c66731b837e36f786db5c9e887d775e6a7e647"},
	} {
		got := signWebhook("test-secret", tc.timestamp, []byte(tc.body))
		assert.Equal(t, tc.want, got)
		// A receiver's check: the same sum under the same secret, and no other.
		sum := hmac.New(sha256.New, []byte("test-secret"))
		sum.Write([]byte(strconv.FormatInt(tc.timestamp, 10) + "." + tc.body))
		assert.True(t, hmac.Equal([]byte(hex.EncodeToString(sum.Sum(nil))), []byte(got[len("sha256="):])))
		assert.NotEqual(t, got, signWebhook("another-secret", tc.timestamp, []byte(tc.body)))
		assert.NotEqual(t, got, signWebhook("test-secret", tc.timestamp+1, []byte(tc.body)))
	}
}

// The body of a post is the feed's row and nothing more: seven keys, identifiers alone — a title, a text or a
// query has no field to stand in.
func TestWebhookBodyIsTheFeedRowAlone(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(WebhookEvent{Cursor: 42, At: at, Kind: store.ActionConceptPut, Actor: "agent", Bundle: "kb", Path: "notes/a", Version: 3})
	require.NoError(t, err)
	assert.JSONEq(t, `{"cursor":42,"at":"2026-12-20T09:00:00Z","kind":"concept.put","actor":"agent","bundle":"kb","path":"notes/a","version":3}`, string(raw))
	var keys map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &keys))
	assert.Len(t, keys, 7)
	for _, word := range []string{"title", "text", "query", "secret", "token_id", "hash"} {
		assert.NotContains(t, string(raw), word)
	}
}

func TestWebhookHostIsTheHostnameAlone(t *testing.T) {
	assert.Equal(t, "hooks.example.test", webhookHost("https://hooks.example.test:443/capsa?x=1"))
	assert.Equal(t, "93.184.216.34", webhookHost("https://93.184.216.34/hook"))
	assert.Equal(t, "", webhookHost("://no host"))
}
