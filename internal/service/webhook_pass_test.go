package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/teststore"
)

// The delivery over the pinned image: a receiver of the test's own, its loopback address allowed through the
// service's seam — the client a test sets — never by an exception in the rule.

// fixtureWebhookSecret is the secret the tests set beside a webhook: a fixed value of the shown form — 64
// characters of hex — made at run from a plain sentence, so the figures are computed apart from the code and no
// fixture in the tree reads as a credential.
func fixtureWebhookSecret() string {
	return hex.EncodeToString([]byte("test-webhook-signing-secret-32by"))
}

// What a concept carries and no post may: its heading and its text.
const (
	headingMark = "The heading no webhook carries q7"
	bodyMark    = "the text no webhook carries q7"
)

// aPost is one request the receiver was sent.
type aPost struct {
	event     string
	timestamp string
	signature string
	body      string
}

// receiver keeps every post it is sent and answers as its behaviour says — nil answers 204.
type receiver struct {
	srv   *httptest.Server
	mu    sync.Mutex
	posts []aPost
	seen  chan struct{} // one value a post, for a test that waits for one
	act   func(w http.ResponseWriter)
}

func newReceiver(t *testing.T, act func(w http.ResponseWriter)) *receiver {
	t.Helper()
	r := &receiver{seen: make(chan struct{}, 64), act: act}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.posts = append(r.posts, aPost{
			event:     req.Header.Get(headerWebhookEvent),
			timestamp: req.Header.Get(headerWebhookTimestamp),
			signature: req.Header.Get(headerWebhookSignature),
			body:      string(raw),
		})
		act := r.act
		r.mu.Unlock()
		r.seen <- struct{}{}
		if act != nil {
			act(w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// act sets how the receiver answers from the next post on: nil answers 204.
func (r *receiver) setAct(act func(w http.ResponseWriter)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.act = act
}

func (r *receiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.posts)
}

func (r *receiver) at(i int) aPost {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.posts[i]
}

// deliveryFixture is a service over an empty database with its clock and its client set to the test's own, a
// writer and a token with a webhook on the receiver.
type deliveryFixture struct {
	t      *testing.T
	svc    *Service
	repo   store.Store
	writer *store.Token
	hooked *store.Token
	rec    *receiver
	clock  time.Time
}

func newDeliveryFixture(t *testing.T, act func(w http.ResponseWriter)) *deliveryFixture {
	t.Helper()
	repo := teststore.Store(t)
	svc := New(repo, nil, slog.New(slog.DiscardHandler), Config{})
	f := &deliveryFixture{t: t, svc: svc, repo: repo, clock: time.Unix(1_800_000_000, 0).UTC()}
	svc.now = func() time.Time { return f.clock }
	f.rec = newReceiver(t, act)
	svc.webhookClient = f.rec.srv.Client() // the seam: loopback is this test's receiver alone
	f.writer = token(t, svc, store.ScopeRead, store.ScopeWrite)
	return f
}

// withWebhook sets the receiver on the writer's token, restricted to the bundles named when any are.
func (f *deliveryFixture) withWebhook(bundles ...string) *deliveryFixture {
	f.t.Helper()
	tok := f.writer
	if len(bundles) > 0 {
		_, made, err := f.svc.tokens.CreateToken(f.t.Context(), "agent", "hooked-"+tok.Name, []string{store.ScopeRead}, bundles)
		require.NoError(f.t, err)
		tok = made
	}
	_, err := f.repo.SetTokenWebhook(f.t.Context(), tok.ID, f.rec.srv.URL, fixtureWebhookSecret(), nil)
	require.NoError(f.t, err)
	f.hooked = tok
	return f
}

// pass runs one pass and reads the token's row again.
func (f *deliveryFixture) pass() webhookPassStats {
	f.t.Helper()
	st, err := f.svc.WebhookPass(f.t.Context())
	require.NoError(f.t, err)
	return st
}

func (f *deliveryFixture) row() *store.Token {
	f.t.Helper()
	tok, err := f.repo.GetToken(f.t.Context(), f.hooked.ID)
	require.NoError(f.t, err)
	return tok
}

// write stores a concept carrying the marks of a heading and a text.
func (f *deliveryFixture) write(bundle, path string) {
	f.t.Helper()
	_, _, err := f.svc.PutConcept(f.t.Context(), f.writer, bundle, path,
		"---\ntype: Note\n---\n# "+headingMark+"\n\n"+bodyMark+".\n")
	require.NoError(f.t, err)
}

// assertSigned checks one post against the fixture: the signature is the HMAC-SHA256 the test computes itself over
// `<timestamp>.<body>` under the secret, the event is the kind, and the body is the feed's row — seven keys, and
// neither mark of the concept.
func (f *deliveryFixture) assertSigned(p aPost) map[string]any {
	f.t.Helper()
	mac := hmac.New(sha256.New, []byte(fixtureWebhookSecret()))
	mac.Write([]byte(p.timestamp))
	mac.Write([]byte("."))
	mac.Write([]byte(p.body))
	require.Equal(f.t, "sha256="+hex.EncodeToString(mac.Sum(nil)), p.signature, "the signature over <timestamp>.<body>")
	require.Equal(f.t, store.ActionConceptPut, p.event)
	require.Equal(f.t, f.clock.Unix(), jsonInt(p.timestamp), "the timestamp is the clock's unix seconds")
	require.NotContains(f.t, p.body, headingMark)
	require.NotContains(f.t, p.body, bodyMark)
	require.NotContains(f.t, p.body, fixtureWebhookSecret())
	var body map[string]any
	require.NoError(f.t, json.Unmarshal([]byte(p.body), &body))
	require.ElementsMatch(f.t, []string{"cursor", "at", "kind", "actor", "bundle", "path", "version"}, bodyKeys(body))
	return body
}

func bodyKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func jsonInt(s string) int64 {
	var n int64
	_ = json.Unmarshal([]byte(s), &n)
	return n
}

func TestWebhookDelivery(t *testing.T) {
	t.Run("a write in a bundle the token may read is posted once, in order, signed, and the cursor moves", func(t *testing.T) {
		f := newDeliveryFixture(t, nil).withWebhook()
		st := f.pass()
		require.Equal(t, webhookPassStats{Tokens: 1}, st, "no cursor: the head is taken and nothing is posted")
		require.NotNil(t, f.row().WebhookCursor)
		require.Zero(t, f.rec.count())

		f.write(fixtureOps, "notes/one")
		f.write(fixtureOps, "notes/two")
		st = f.pass()
		require.Equal(t, webhookPassStats{Tokens: 1, Posted: 2}, st)
		require.Equal(t, 2, f.rec.count())
		first := f.assertSigned(f.rec.at(0))
		second := f.assertSigned(f.rec.at(1))
		require.Equal(t, "notes/one", first["path"])
		require.Equal(t, "notes/two", second["path"])
		require.Less(t, first["cursor"], second["cursor"], "in order")
		require.Equal(t, fixtureOps, first["bundle"])
		require.Equal(t, float64(1), first["version"])

		row := f.row()
		require.Equal(t, int64(second["cursor"].(float64)), *row.WebhookCursor, "the cursor is the last delivered")
		require.NotNil(t, row.Webhook)
		require.Equal(t, int64(0), row.Webhook.Pending)
		require.True(t, row.Webhook.Secret, "the view says a secret stands")
		require.Equal(t, 204, *row.Webhook.LastStatus)
		require.Equal(t, webhookPassStats{Tokens: 1}, f.pass(), "a pass that finds nothing does nothing")
		require.Equal(t, 2, f.rec.count(), "posted once")
	})

	t.Run("a bundle outside the token's list is never posted", func(t *testing.T) {
		f := newDeliveryFixture(t, nil)
		f.write("other", "notes/before") // the bundle stands before a token names it
		f.withWebhook("other")
		f.pass()
		f.write(fixtureOps, "notes/here")
		require.Equal(t, webhookPassStats{Tokens: 1}, f.pass())
		require.Zero(t, f.rec.count())
		f.write("other", "notes/there")
		require.Equal(t, webhookPassStats{Tokens: 1, Posted: 1}, f.pass())
		body := f.assertSigned(f.rec.at(0))
		require.Equal(t, "other", body["bundle"])
	})

	t.Run("a token without a webhook, and a revoked one, post nothing", func(t *testing.T) {
		f := newDeliveryFixture(t, nil)
		f.write(fixtureOps, "notes/plain")
		require.Equal(t, webhookPassStats{}, f.pass(), "no token names a webhook")
		f.withWebhook()
		f.pass()
		f.write(fixtureOps, "notes/gone")
		require.NoError(t, f.repo.RevokeToken(t.Context(), f.hooked.ID, nil))
		require.Equal(t, webhookPassStats{}, f.pass(), "a revoked token is none of the due")
		require.Zero(t, f.rec.count())
	})

	t.Run("a receiver that fails: the attempts, the backoff, and the fifth failure gives the change up", func(t *testing.T) {
		f := newDeliveryFixture(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }).withWebhook()
		f.pass()
		f.write(fixtureOps, "notes/stubborn")
		f.clock = f.clock.Add(time.Second)

		st := f.pass()
		require.Equal(t, webhookPassStats{Tokens: 1, Failed: 1}, st)
		row := f.row()
		require.Equal(t, 1, row.WebhookAttempts)
		require.Equal(t, 500, *row.WebhookLastStatus)
		require.NotNil(t, row.WebhookFailingSince)
		require.Equal(t, f.clock.Add(time.Minute), *row.WebhookNextAttemptAt, "the second attempt in a minute")

		f.clock = f.clock.Add(30 * time.Second)
		require.Equal(t, webhookPassStats{}, f.pass(), "not due before the backoff: the change is neither posted nor given up")
		require.Equal(t, 1, f.rec.count())

		for i, wait := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute} {
			f.clock = f.clock.Add(wait)
			require.Equal(t, webhookPassStats{Tokens: 1, Failed: 1}, f.pass(), "attempt %d", i+2)
			row = f.row()
			require.Equal(t, i+2, row.WebhookAttempts)
		}
		require.Equal(t, f.clock.Add(time.Hour), *row.WebhookNextAttemptAt, "the fifth attempt in an hour")
		require.Equal(t, 4, f.rec.count())

		f.clock = f.clock.Add(time.Hour)
		require.Equal(t, webhookPassStats{Tokens: 1, Failed: 1, GivenUp: 1}, f.pass(), "the fifth failure gives the change up")
		row = f.row()
		require.Equal(t, 5, f.rec.count(), "five posts, no more")
		require.Equal(t, int64(1), row.WebhookGivenUp)
		require.Nil(t, row.WebhookNextAttemptAt, "nothing waits: the next pass reads past the change")
		var stubborn webhookEvent
		require.NoError(t, json.Unmarshal([]byte(f.rec.at(0).body), &stubborn))
		require.Equal(t, stubborn.Cursor, *row.WebhookCursor, "the cursor moved to the change given up")
		require.Equal(t, webhookPassStats{Tokens: 1}, f.pass(), "nothing more is due")
	})

	t.Run("after a change is given up the next one is delivered", func(t *testing.T) {
		f := newDeliveryFixture(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden) }).withWebhook()
		f.pass()
		f.write(fixtureOps, "notes/lost")
		for i := range webhookMaxAttempts {
			f.clock = f.clock.Add(2 * time.Hour)
			require.Equal(t, 1, f.pass().Failed, "attempt %d", i+1)
		}
		require.Equal(t, int64(1), f.row().WebhookGivenUp)
		f.rec.setAct(nil) // the receiver takes posts again
		f.rec.mu.Lock()
		f.rec.posts = nil
		f.rec.mu.Unlock()
		f.write(fixtureOps, "notes/after")
		st := f.pass()
		require.Equal(t, webhookPassStats{Tokens: 1, Posted: 1}, st, "the change after is posted; nothing is given up again")
		require.Equal(t, 1, f.rec.count())
		body := f.assertSigned(f.rec.at(0))
		require.Equal(t, "notes/after", body["path"])
	})

	t.Run("the pass is bounded by its count", func(t *testing.T) {
		f := newDeliveryFixture(t, nil).withWebhook()
		f.pass()
		const total = webhookPassChanges + 5
		for i := range total {
			f.write(fixtureOps, "notes/many-"+strconv.Itoa(i))
		}
		st := f.pass()
		require.Equal(t, webhookPassChanges, st.Posted)
		require.Equal(t, webhookPassChanges, f.rec.count())
		require.Equal(t, int64(5), f.row().Webhook.Pending, "the rest waits for the next pass")
		st = f.pass()
		require.Equal(t, 5, st.Posted)
		require.Equal(t, total, f.rec.count())
	})

	t.Run("the write's request waits for no post: a blocked receiver holds no write", func(t *testing.T) {
		release := make(chan struct{})
		f := newDeliveryFixture(t, func(http.ResponseWriter) { <-release }).withWebhook()
		f.pass()
		f.write(fixtureOps, "notes/blocking")
		done := make(chan struct{})
		go func() { defer close(done); _, _ = f.svc.WebhookPass(context.Background()) }()
		select {
		case <-f.rec.seen:
		case <-time.After(10 * time.Second):
			t.Fatal("the post never reached the receiver")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		start := time.Now()
		_, _, err := f.svc.PutConcept(ctx, f.writer, fixtureOps, "notes/meanwhile", "---\ntype: Note\n---\n# Meanwhile\n")
		require.NoError(t, err, "the write answers while the receiver holds its post")
		require.Less(t, time.Since(start), 4*time.Second)
		close(release)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the pass did not end")
		}
	})
}

// A webhook is a read of the feed, and the feed is read through the read scope at every door. A token whose scopes
// hold no read is given no webhook at the mint — nothing is written — and one that stands with one, stored before
// the mint asked, is skipped by the pass as a token whose life ran out is: no cursor is placed and nothing is
// posted. The rows read the scopes as the doors do, each exact: write alone is refused the feed, and so is admin
// alone.
func TestAWebhookIsAReadOfTheFeed(t *testing.T) {
	for _, c := range []struct {
		name     string
		scopes   []string
		refused  bool // at the mint
		delivers bool // in the pass
	}{
		{"read", []string{store.ScopeRead}, false, true},
		{"read and write", []string{store.ScopeRead, store.ScopeWrite}, false, true},
		{"write alone", []string{store.ScopeWrite}, true, false},
		{"admin alone", []string{store.ScopeAdmin}, true, false},
	} {
		t.Run("a token at "+c.name, func(t *testing.T) {
			t.Run("at the mint", func(t *testing.T) {
				svc, repo := newService(t, nil)
				svc.webhookLookup = publicResolver()
				before := len(details(t, svc, store.ActionTokenCreate))
				_, tok, err := svc.tokens.MintToken(t.Context(), nil, "cli", &MintRequest{Name: "hooked", Scopes: c.scopes, Webhook: webhookAddress})
				if !c.refused {
					require.NoError(t, err)
					assert.True(t, tok.HasWebhook(), "the control: a token with read is made with its webhook")
					return
				}
				require.ErrorIs(t, err, ErrInvalidWebhook)
				assert.ErrorContains(t, err, "a change the token may read", "the refusal names the rule")
				assert.NotContains(t, err.Error(), "hooks.example.com", "the refusal names the rule, never the value")
				_, err = repo.GetTokenByName(t.Context(), "hooked")
				assert.ErrorIs(t, err, store.ErrNotFound, "no token was made")
				assert.Len(t, details(t, svc, store.ActionTokenCreate), before, "no row was written")
				assert.Empty(t, details(t, svc, store.ActionTokenWebhook))

				_, plain, err := svc.tokens.MintToken(t.Context(), nil, "cli", &MintRequest{Name: "unhooked", Scopes: c.scopes})
				require.NoError(t, err, "the same scopes with no webhook name a token as before: nothing else moved")
				assert.False(t, plain.HasWebhook())
			})
			t.Run("in the pass", func(t *testing.T) {
				f := newDeliveryFixture(t, nil)
				f.write(fixtureOps, "notes/before") // a change that stands before any cursor is placed
				// Stored before the mint asked: the token is made with no webhook, and the store sets one.
				_, made, err := f.svc.tokens.CreateToken(t.Context(), "agent", "hooked", c.scopes, nil)
				require.NoError(t, err)
				_, err = f.repo.SetTokenWebhook(t.Context(), made.ID, f.rec.srv.URL, fixtureWebhookSecret(), nil)
				require.NoError(t, err)
				f.hooked = made
				tokens, posted := 0, 0
				if c.delivers {
					tokens, posted = 1, 1
				}
				assert.Equal(t, webhookPassStats{Tokens: tokens}, f.pass(), "the first pass: a cursor is placed for a token that is served alone")
				f.write(fixtureOps, "notes/after")
				assert.Equal(t, webhookPassStats{Tokens: tokens, Posted: posted}, f.pass(), "the second pass")
				assert.Equal(t, posted, f.rec.count(), "the posts the receiver was sent")
				if !c.delivers {
					assert.Nil(t, f.row().WebhookCursor, "no cursor is placed for a token that is posted nothing")
					return
				}
				if !assert.NotZero(t, f.rec.count()) {
					return
				}
				body := f.assertSigned(f.rec.at(0))
				assert.Equal(t, "notes/after", body["path"])
			})
		})
	}

	// An account's mint reads the rule the same.
	t.Run("an account's mint", func(t *testing.T) {
		svc, repo := newService(t, nil)
		svc.webhookLookup = publicResolver()
		ops, err := svc.CreateBundle(t.Context(), "admin", "ops", "", "")
		require.NoError(t, err)
		ada, err := repo.CreateUserAs(t.Context(), "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite}}, nil)
		require.NoError(t, err)
		before := len(details(t, svc, store.ActionTokenCreate))
		adaSession := &store.Session{UserID: ada.ID, UserLogin: ada.Login, Role: ada.Role}
		_, _, err = svc.tokens.MintToken(t.Context(), adaSession, "ada", &MintRequest{Name: "for-ada", Scopes: []string{store.ScopeWrite}, Webhook: webhookAddress})
		require.ErrorIs(t, err, ErrInvalidWebhook)
		assert.Len(t, details(t, svc, store.ActionTokenCreate), before, "no row was written")
	})
}

// The count of attempts is one change's, never a log's: a change that failed four times and was then delivered, and a
// change given up, leave no count to the change after them — it fails at its first attempt, with the backoff's first
// step, on the home's log as on a base's.
func TestAWebhookCountsTheAttemptsOfOneChange(t *testing.T) {
	for _, path := range []struct {
		name  string
		fresh func(t *testing.T) *deliveryFixture
		state func(f *deliveryFixture) (attempts int, next *time.Time, givenUp int64)
	}{
		{"the home's log", func(t *testing.T) *deliveryFixture {
			t.Helper()
			return newDeliveryFixture(t, nil).withWebhook()
		},
			func(f *deliveryFixture) (int, *time.Time, int64) {
				row := f.row()
				return row.WebhookAttempts, row.WebhookNextAttemptAt, row.WebhookGivenUp
			}},
		{"a base's log", func(t *testing.T) *deliveryFixture {
			t.Helper()
			f, _, _ := newDeliveryFixtureOn(t, "ops")
			return f.withWebhook()
		},
			func(f *deliveryFixture) (int, *time.Time, int64) {
				c := f.cursorOf("ops")
				require.NotNil(f.t, c)
				return c.Attempts, c.NextAttemptAt, c.GivenUp
			}},
	} {
		t.Run(path.name+": after a change is delivered on its fifth attempt", func(t *testing.T) {
			f := path.fresh(t)
			failsFor(f, "notes/stubborn")
			f.pass()
			f.write(fixtureOps, "notes/stubborn")
			for range webhookMaxAttempts - 1 {
				f.clock = f.clock.Add(2 * time.Hour)
				require.Equal(t, 1, f.pass().Failed)
			}
			attempts, _, _ := path.state(f)
			require.Equal(t, webhookMaxAttempts-1, attempts)
			f.clock = f.clock.Add(2 * time.Hour)
			f.write(fixtureOps, "notes/after")
			failsFor(f, "notes/after") // the stubborn change is taken from now on; the one after it is not
			st := f.pass()
			require.Equal(t, webhookPassStats{Tokens: 1, Posted: 1, Failed: 1}, st, "the stubborn change is taken; the one after it is not")
			attempts, next, givenUp := path.state(f)
			assert.Equal(t, 1, attempts, "the change after is at its first attempt")
			require.NotNil(t, next)
			assert.Equal(t, f.clock.Add(time.Minute), *next)
			assert.Zero(t, givenUp)
		})
		t.Run(path.name+": after a change is given up", func(t *testing.T) {
			f := path.fresh(t)
			failsFor(f, "notes/lost")
			f.pass()
			f.write(fixtureOps, "notes/lost")
			for range webhookMaxAttempts {
				f.clock = f.clock.Add(2 * time.Hour)
				require.Equal(t, 1, f.pass().Failed)
			}
			f.write(fixtureOps, "notes/after")
			failsFor(f, "notes/after")
			st := f.pass()
			require.Equal(t, webhookPassStats{Tokens: 1, Failed: 1}, st, "nothing given up twice")
			attempts, next, givenUp := path.state(f)
			assert.Equal(t, 1, attempts, "the change after a given-up one is at its first attempt")
			require.NotNil(t, next)
			assert.Equal(t, f.clock.Add(time.Minute), *next)
			assert.Equal(t, int64(1), givenUp)
		})
	}
}

// failsFor makes the receiver answer 502 to every post whose body names the path and 204 to the rest.
func failsFor(f *deliveryFixture, path string) {
	f.t.Helper()
	f.rec.setAct(func(w http.ResponseWriter) {
		if strings.Contains(f.rec.at(f.rec.count()-1).body, `"path":"`+path+`"`) {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// The dial's control refuses what the rule refuses, by the address a dial connects to: the production's client
// never reaches a loopback or a private address even when a name resolved otherwise after the check.
func TestWebhookDialControlRefusesWhatTheRuleRefuses(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "[::1]:443", "10.1.2.3:443", "172.16.0.9:443", "192.168.1.1:443", "169.254.169.254:443", "[fe80::1]:443", "[fc00::1]:443", "0.0.0.0:443"} {
		require.ErrorIs(t, webhookDialControl("tcp", addr, nil), errWebhookDialRefused, addr)
	}
	for _, addr := range []string{"8.8.8.8:443", "[2606:4700::1111]:443", "1.1.1.1:8443"} {
		require.NoError(t, webhookDialControl("tcp", addr, nil), addr)
	}
	require.Error(t, webhookDialControl("tcp", "no-port", nil), "an address no dial gives")
}

// The backoff's ladder: a minute, five, fifteen, sixty, and nothing at the fifth.
func TestNextWebhookAttempt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	for attempts, want := range map[int]time.Duration{1: time.Minute, 2: 5 * time.Minute, 3: 15 * time.Minute, 4: time.Hour} {
		at := nextWebhookAttempt(attempts, now)
		require.NotNil(t, at)
		assert.Equal(t, now.Add(want), *at, "attempt %d", attempts)
	}
	assert.Nil(t, nextWebhookAttempt(5, now))
	assert.Nil(t, nextWebhookAttempt(9, now), "beyond the ladder nothing is scheduled")
}

// The production's client never follows a redirect and its dial refuses a loopback address: a server of the test's
// own, reached through the production's client, is never reached.
func TestProductionWebhookClientRefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, strings.NewReader("{}"))
	require.NoError(t, err)
	res, err := newWebhookClient().Do(req)
	require.Error(t, err, "a loopback address is refused at the dial")
	if res != nil {
		_ = res.Body.Close()
	}
	require.Nil(t, res)
}
