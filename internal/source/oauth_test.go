package source

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// grantClient is the client the tests hand the refresh grant: bound to a minute, so an endpoint that
// never answers ends its test instead of holding it.
var grantClient = &http.Client{Timeout: time.Minute}

// tokenServer is the provider's token endpoint: the form is checked, the status is the test's, and the answer
// carries the access token and a lifetime.
type tokenServer struct {
	URL    string
	mu     sync.Mutex
	calls  int
	status int
	body   string
}

func newTokenServer(t *testing.T) *tokenServer {
	t.Helper()
	s := &tokenServer{body: `{"access_token":"at-1","expires_in":7200,"token_type":"bearer"}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		v, err := url.ParseQuery(string(body))
		if r.Method != http.MethodPost || r.URL.Path != "/token" ||
			r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || err != nil ||
			v.Get("grant_type") != "refresh_token" || v.Get("refresh_token") != "r-1" ||
			v.Get("client_id") != "i-1" || v.Get("client_secret") != "s-1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls++
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		_, _ = io.WriteString(w, s.body)
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL + "/token"
	return s
}

func (s *tokenServer) set(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.body, s.calls = status, body, 0
}

func (s *tokenServer) asked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestRefreshGrantKeepsTheTokenForItsLifetime(t *testing.T) {
	srv := newTokenServer(t)
	g := NewRefreshGrant(grantClient, srv.URL, Grant{ClientID: "i-1", ClientSecret: "s-1", RefreshToken: "r-1"})
	for range 3 {
		at, err := g.Token(context.Background())
		if err != nil {
			t.Fatalf("Token: %v", err)
		}
		assert.Equal(t, "at-1", at)
	}
	assert.Equal(t, 1, srv.asked(), "one exchange for the three asks")

	g.Drop()
	if _, err := g.Token(context.Background()); err != nil {
		t.Fatalf("Token after Drop: %v", err)
	}
	assert.Equal(t, 2, srv.asked(), "a dropped token is exchanged again: the second ask of the endpoint")
}

func TestRefreshGrantTellsTheEndpointsRefusalsApart(t *testing.T) {
	srv := newTokenServer(t)
	g := NewRefreshGrant(grantClient, srv.URL, Grant{ClientID: "i-1", ClientSecret: "s-1", RefreshToken: "r-1"})
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
		not    error
	}{
		{"the grant refused", http.StatusBadRequest, `{"error":"invalid_grant"}`, ErrCredential, ErrRefused},
		{"the client refused", http.StatusUnauthorized, `{"error":"invalid_client"}`, ErrCredential, ErrRefused},
		{"an answer in no known shape", http.StatusOK, `{"token":"at-2"}`, ErrCredential, ErrRefused},
		{"rate limited", http.StatusTooManyRequests, "", ErrRefused, ErrCredential},
		{"the endpoint down", http.StatusServiceUnavailable, "", ErrRefused, ErrCredential},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv.set(tc.status, tc.body)
			g.Drop()
			_, err := g.Token(context.Background())
			assert.ErrorIs(t, err, tc.want)
			assert.NotErrorIs(t, err, tc.not)
			assert.NotContains(t, err.Error(), "at-", "no token in the error")
			assert.NotContains(t, err.Error(), "r-1", "no refresh token in the error")
			assert.NotContains(t, err.Error(), "invalid_grant", "the body is not carried")
		})
	}
}

func TestRefreshGrantATransportThatDidNotAnswerKeepsTheCause(t *testing.T) {
	// A listener closed before the request: the transport refuses the connection.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback port: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	g := NewRefreshGrant(grantClient, "http://"+addr+"/token", Grant{ClientID: "i-1", ClientSecret: "s-1", RefreshToken: "r-1"})
	_, err = g.Token(t.Context())
	assert.ErrorIs(t, err, ErrRefused)
	assert.NotErrorIs(t, err, ErrCredential, "a transport that did not answer is not the grant's refusal")
	assert.ErrorIs(t, err, syscall.ECONNREFUSED, "the transport's error is kept for errors.Is")
	assert.Equal(t, "capsa: the source did not answer: the token endpoint", err.Error(),
		"the transport's error — an address in it — is not the text")
	assert.Equal(t, ClassUnreachable, ClassOf(err))

	// An endpoint that holds the request until the caller's time runs out: the cause is the deadline's. The
	// body is drained first — a server sees a client's going away only while it reads.
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	slow, endSlow := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer endSlow()
	g = NewRefreshGrant(grantClient, srv.URL, Grant{ClientID: "i-1", ClientSecret: "s-1", RefreshToken: "r-1"})
	_, err = g.Token(slow)
	assert.ErrorIs(t, err, ErrRefused)
	assert.ErrorIs(t, err, context.DeadlineExceeded, "the cause travels: errors.Is reads it")
	assert.Equal(t, "capsa: the source did not answer in time: the token endpoint", err.Error())
	assert.Equal(t, ClassTimeout, ClassOf(err))
}

// TestRefreshGrantKeepsTheTokenForTheLifetimeTheEndpointSaid pins a short one: ten seconds are ten — the
// margin shrinks to half of them instead of the lifetime growing — and the next exchange comes before the end.
func TestRefreshGrantKeepsTheTokenForTheLifetimeTheEndpointSaid(t *testing.T) {
	srv := newTokenServer(t)
	srv.set(0, `{"access_token":"at-1","expires_in":10}`)
	g := NewRefreshGrant(grantClient, srv.URL, Grant{ClientID: "i-1", ClientSecret: "s-1", RefreshToken: "r-1"})
	clock := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	g.now = func() time.Time { return clock }
	ask := func() {
		t.Helper()
		if _, err := g.Token(context.Background()); err != nil {
			t.Fatalf("Token: %v", err)
		}
	}
	ask()
	assert.Equal(t, 1, srv.asked())
	assert.Equal(t, clock.Add(10*time.Second), g.expires, "the token expires at ten seconds: the lifetime is the endpoint's")

	clock = clock.Add(4 * time.Second)
	ask()
	assert.Equal(t, 1, srv.asked(), "nine seconds short of ten: the token stands")

	clock = clock.Add(2 * time.Second)
	ask()
	assert.Equal(t, 2, srv.asked(), "eleven seconds short of ten: exchanged again, before the end")
	assert.Equal(t, clock.Add(10*time.Second), g.expires)
}
