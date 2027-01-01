package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// jsonBound is how much of a JSON answer is read.
const (
	renewIn   = time.Minute
	jsonBound = 8 << 20
)

// Grant is what a refresh grant needs: the application's key and secret and the refresh token it was given for
// a scope — the three a provider's token endpoint takes in its form beside grant_type, the name refresh_token at
// every provider read here.
type Grant struct {
	ClientID     string
	ClientSecret string
	RefreshToken string
}

// String says nothing of the grant: its three are secrets, and never reach a log line by a format verb.
func (Grant) String() string { return "source.Grant" }

// RefreshGrant is the refresh grant at a provider's token endpoint — the one step its sources share. The access
// token is exchanged for the refresh token and kept in memory for its lifetime as the answer's expires_in says
// it; the next exchange comes before its end, or at once when the provider refused the one in memory (Drop).
// Nothing here knows a provider: the endpoint's address is given, and the client — the one a test hands, or
// the provider's default.
type RefreshGrant struct {
	endpoint string
	form     url.Values
	client   *http.Client

	mu      sync.Mutex
	access  string
	expires time.Time
	// margin is how long before expires the next exchange comes: renewIn, or half of a shorter lifetime.
	margin time.Duration
	// now is the clock: time.Now, and a test's own.
	now func() time.Time
}

// NewRefreshGrant stands a grant up over the form the endpoint takes. The client is used as it is: nil is
// http.DefaultClient.
func NewRefreshGrant(client *http.Client, endpoint string, g Grant) *RefreshGrant {
	if client == nil {
		client = http.DefaultClient
	}
	return &RefreshGrant{endpoint: endpoint, client: client, form: url.Values{
		"client_id": {g.ClientID}, "client_secret": {g.ClientSecret},
		"grant_type": {"refresh_token"}, "refresh_token": {g.RefreshToken}}}
}

func (g *RefreshGrant) nowOrClock() time.Time {
	if g.now != nil {
		return g.now()
	}
	return time.Now()
}

// String says nothing of the grant: the form it sends is secrets, and never reaches a log line by a format verb.
func (*RefreshGrant) String() string { return "source.RefreshGrant" }

// Token answers the access token. One exchange at a time. The endpoint's refusal of the grant is
// ErrCredential — the refresh token was revoked or invalidated, and only a hand changes the secret; its 429,
// its 5xx and a transport that did not answer are ErrRefused — the last by a TransportError, which says the
// class and keeps the cause. The error's text says the status or the class alone.
func (g *RefreshGrant) Token(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.access != "" && g.nowOrClock().Add(g.margin).Before(g.expires) {
		return g.access, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.endpoint, strings.NewReader(g.form.Encode()))
	if err != nil {
		return "", ErrRefused
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: the token endpoint", &TransportError{Err: err})
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			return "", fmt.Errorf("%w: the token endpoint answered %d", ErrRefused, res.StatusCode)
		}
		return "", fmt.Errorf("%w: the token endpoint answered %d", ErrCredential, res.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, jsonBound)).Decode(&out) != nil || out.AccessToken == "" {
		return "", fmt.Errorf("%w: the token endpoint's answer is not in its shape", ErrCredential)
	}
	// The lifetime is the answer's, never made longer: the next exchange comes renewIn before its end, or
	// half the lifetime before it when that is shorter. An answer that says none keeps the token for no time.
	life := time.Duration(out.ExpiresIn) * time.Second
	g.access, g.expires = out.AccessToken, g.nowOrClock().Add(life)
	g.margin = min(renewIn, life/2)
	return g.access, nil
}

// Drop forgets the access token in memory: the provider refused it, and the next ask exchanges it again.
func (g *RefreshGrant) Drop() {
	g.mu.Lock()
	g.access = ""
	g.mu.Unlock()
}
