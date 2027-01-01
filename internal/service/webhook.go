package service

// A token's webhook: the rule of its address, the secret, the body of a post and its signature. The delivery is the
// worker's pass: a write waits for no post.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/httpx"
)

// ErrInvalidWebhook is a webhook no token may take: an address under the rule, or one asked for a token whose
// scopes hold no read — the feed is posted as it is read. The refusal names the rule and never the value.
var ErrInvalidWebhook = errors.New("invalid webhook address")

// webhookResolver resolves a host to its addresses: net.Resolver's own method, so the system's resolver is the
// production's and a test's stub stands in its place.
type webhookResolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// webhookSecretBytes is how many random bytes a webhook's secret is made of: 32, in hex — 64 characters.
const webhookSecretBytes = 32

// mintWebhookSecret is a webhook's signing secret: 32 bytes of the system's randomness in hex, shown once beside
// the token and kept beside the address. Its randomness is the token's own mint's.
func mintWebhookSecret() (string, error) {
	raw := make([]byte, webhookSecretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("webhook secret randomness: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

// WebhookEvent is the body of a post: the feed's own row and nothing more. Identifiers alone — never a title, a
// body, a query or a secret — and every key stands, empty or not, so a receiver reads one shape.
type webhookEvent struct {
	Cursor  int64     `json:"cursor"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Actor   string    `json:"actor"`
	Bundle  string    `json:"bundle"`
	Path    string    `json:"path"`
	Version int       `json:"version"`
}

// The three headers of a post.
const (
	headerWebhookEvent     = "X-Capsa-Event"
	headerWebhookTimestamp = "X-Capsa-Timestamp"
	headerWebhookSignature = "X-Capsa-Signature"
)

// signWebhook is the value of X-Capsa-Signature: `sha256=` and the hex of the HMAC-SHA256 over
// `<timestamp>.<body>`, under the secret as it was shown — its bytes. A receiver verifies with the secret it was
// shown and refuses an old timestamp.
func signWebhook(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// validWebhook reads a webhook's address under the rule and answers it parsed: `https`, a host, a port of 443 or
// none, no userinfo and no fragment — and the host on the public Internet, by the literal address and by the
// addresses it resolves to at this check, under the fetch's rule (httpx.NotPublic): loopback, the private ranges,
// link-local, the unspecified address, multicast and the ranges kept in reserve, the shared address space of an
// overlay network among them. `localhost` is refused by its name. A refusal is ErrInvalidWebhook naming the rule,
// never the value.
func (s *Service) validWebhook(ctx context.Context, raw string) (*url.URL, error) {
	refuse := func(rule string) error { return fmt.Errorf("%w: %s", ErrInvalidWebhook, rule) }
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, refuse("the address must be a URL")
	}
	if u.Scheme != "https" {
		return nil, refuse("the address must be https")
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return nil, refuse("the address must name a host")
	}
	if u.User != nil {
		return nil, refuse("the address must carry no userinfo")
	}
	if u.Fragment != "" {
		return nil, refuse("the address must carry no fragment")
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, refuse("the port must be 443 or none")
	}
	host := u.Hostname()
	if ip, ok := webhookIP(host); ok {
		if httpx.NotPublic(ip) != "" {
			return nil, refuse("an address that is not on the public Internet is refused")
		}
		return u, nil
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return nil, refuse("an address that is not on the public Internet is refused")
	}
	resolver := s.webhookLookup
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupHost(ctx, host)
	if err != nil {
		return nil, refuse("the host must resolve to a public address")
	}
	if len(addrs) == 0 {
		return nil, refuse("the host must resolve to a public address")
	}
	for _, addr := range addrs {
		ip, ok := webhookIP(addr)
		if !ok || httpx.NotPublic(ip) != "" {
			return nil, refuse("the host must not resolve to an address that is not on the public Internet")
		}
	}
	return u, nil
}

// webhookIP is a host as a literal address. A host with a zone is not one: it is left to the resolver, whose answer
// with a zone is refused — a webhook names an address, never an interface's.
func webhookIP(host string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, false
	}
	return ip, true
}

// webhookHost is the host of a webhook's address as every answer names it: the hostname alone, never the port
// nor the path. An address that does not parse names nothing — it never stands on a row.
func webhookHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
