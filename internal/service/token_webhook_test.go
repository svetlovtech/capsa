package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token's webhook at its making and at its change, over the pinned image: the rule before anything is
// written, the secret answered once and in no other answer, the rows, and who may set and clear one.

const webhookAddress = "https://hooks.example.com/incoming"

// secretForm is the shape of a webhook's secret as shown: 64 characters of hex.
var secretForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

// publicResolver answers the test's host with a public address, and the other names a test asks by the
// addresses a rule refuses.
func publicResolver() stubResolver {
	return stubResolver{addrs: map[string][]string{"hooks.example.com": {"93.184.216.34"}, "inside.example.com": {"192.168.1.2"},
		"local.example.com": {"127.0.0.1"}}}
}

// toReceiver carries every post to a receiver of the test's own whatever address it was sent to — the seam
// a test sets in place of the production's client, so the address stands under the rule and the post still
// arrives.
type toReceiver struct{ base *url.URL }

func (tr toReceiver) RoundTrip(r *http.Request) (*http.Response, error) {
	r.URL.Scheme, r.URL.Host = tr.base.Scheme, tr.base.Host
	return http.DefaultTransport.RoundTrip(r)
}

// details are the parsed details of the audit rows of one action.
func details(t *testing.T, svc *Service, action string) []map[string]any {
	t.Helper()
	entries, err := svc.repo.RecentAudit(t.Context(), 50)
	require.NoError(t, err)
	var out []map[string]any
	for _, e := range entries {
		if e.Action != action {
			continue
		}
		var detail map[string]any
		require.NoError(t, json.Unmarshal(e.Detail, &detail))
		out = append(out, detail)
	}
	return out
}

func TestATokenIsMintedWithItsWebhook(t *testing.T) {
	svc, repo := newService(t, nil)
	svc.webhookLookup = publicResolver()
	ctx := t.Context()
	_, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)

	plain, tok, err := svc.tokens.MintToken(ctx, nil, "cli", &MintRequest{Name: "hooked", Bundles: []string{"ops"}, Webhook: " " + webhookAddress + " "})
	require.NoError(t, err)
	assert.True(t, plain != "")
	require.NotNil(t, tok.Webhook, "the token answered names its webhook")
	assert.Equal(t, &store.TokenWebhook{Host: "hooks.example.com", Secret: true}, tok.Webhook)
	require.True(t, secretForm.MatchString(tok.WebhookSecret), "the secret is answered beside the value, in the shown form")

	row, err := repo.GetToken(ctx, tok.ID)
	require.NoError(t, err)
	assert.Equal(t, webhookAddress, row.WebhookURL, "trimmed, as it stands on the row")
	assert.Equal(t, tok.WebhookSecret, row.WebhookSecret)

	// No answer but the mint's carries the secret: not the token's JSON, not a listing's.
	shown, err := json.Marshal(tok)
	require.NoError(t, err)
	assert.NotContains(t, string(shown), tok.WebhookSecret)
	assert.Contains(t, string(shown), `"webhook":{"host":"hooks.example.com","secret":true,"pending":0,"given_up":0}`)
	listed, err := svc.tokens.ListTokens(ctx)
	require.NoError(t, err)
	shown, err = json.Marshal(listed)
	require.NoError(t, err)
	assert.NotContains(t, string(shown), tok.WebhookSecret)

	// Two rows: the token's and the webhook's — the host alone, never the address whole nor the secret.
	rows := details(t, svc, store.ActionTokenWebhook)
	require.Len(t, rows, 1)
	assert.Equal(t, map[string]any{"host": "hooks.example.com"}, rows[0])
	all, err := svc.repo.RecentAudit(ctx, 50)
	require.NoError(t, err)
	for _, e := range all {
		assert.NotContains(t, string(e.Detail), tok.WebhookSecret)
		assert.NotContains(t, string(e.Detail), "/incoming")
	}

	// The secret shown at the mint is the one the first post is signed with: the test verifies it itself.
	rec := newReceiver(t, nil)
	base, err := url.Parse(rec.srv.URL)
	require.NoError(t, err)
	svc.webhookClient = &http.Client{Transport: toReceiver{base: base}, Timeout: webhookTimeout}
	clock := time.Unix(1_800_000_000, 0).UTC()
	svc.now = func() time.Time { return clock }
	_, err = svc.WebhookPass(ctx) // places the cursor at the head: what stood before is not its news
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "ops", "notes/one", "---\ntype: Note\n---\n# "+headingMark+"\n\n"+bodyMark+".\n")
	require.NoError(t, err)
	st, err := svc.WebhookPass(ctx)
	require.NoError(t, err)
	assert.Equal(t, webhookPassStats{Tokens: 1, Posted: 1}, st)
	require.Equal(t, 1, rec.count())
	post := rec.at(0)
	mac := hmac.New(sha256.New, []byte(tok.WebhookSecret))
	mac.Write([]byte(post.timestamp))
	mac.Write([]byte("."))
	mac.Write([]byte(post.body))
	assert.Equal(t, "sha256="+hex.EncodeToString(mac.Sum(nil)), post.signature)
	assert.Equal(t, store.ActionConceptPut, post.event)
	assert.NotContains(t, post.body, headingMark)
	assert.NotContains(t, post.body, bodyMark)
}

func TestAMintWithARefusedWebhookWritesNothing(t *testing.T) {
	svc, repo := newService(t, nil)
	svc.webhookLookup = publicResolver()
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	ada, err := repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite}}, nil)
	require.NoError(t, err)
	adaSession := &store.Session{UserID: ada.ID, UserLogin: ada.Login, Role: ada.Role}
	before := len(details(t, svc, store.ActionTokenCreate))

	for _, c := range []struct{ name, address string }{
		{"http", "http://hooks.example.com/incoming"},
		{"private v4", "https://10.0.0.5/incoming"},
		{"loopback v6", "https://[::1]/incoming"},
		{"by name", "https://inside.example.com/incoming"},
		{"localhost", "https://localhost/incoming"},
		{"userinfo", "https://who:what@hooks.example.com/incoming"},
		{"fragment", webhookAddress + "#x"},
		{"port", "https://hooks.example.com:8443/incoming"},
		{"no host", "https:///incoming"},
	} {
		name, address := c.name, c.address
		_, _, err := svc.tokens.MintToken(ctx, nil, "cli", &MintRequest{Name: "refused-" + name, Webhook: address})
		require.ErrorIs(t, err, ErrInvalidWebhook, name)
		assert.NotContains(t, err.Error(), "10.0.0.5")
		assert.NotContains(t, err.Error(), "who:what", "the refusal names the rule, never the value")
		_, err = repo.GetTokenByName(ctx, "refused-"+name)
		assert.ErrorIs(t, err, store.ErrNotFound, "%s: no token was made", name)
	}
	_, _, err = svc.tokens.MintToken(ctx, adaSession, "ada", &MintRequest{Name: "for-ada", Webhook: "https://local.example.com/incoming"})
	require.ErrorIs(t, err, ErrInvalidWebhook, "an account's mint reads the rule the same")
	assert.Len(t, details(t, svc, store.ActionTokenCreate), before, "no row was written")
	assert.Empty(t, details(t, svc, store.ActionTokenWebhook))
}

// The mint and the set stand under the rule: an address the fetch refuses mints no token and sets nothing — by
// the literal and by what a name resolves to — and writes no row. The table is the rule's own (notPublicRows).
func TestARefusedWebhookAddressIsRefusedAtTheMintAndAtTheSet(t *testing.T) {
	svc, repo := newService(t, nil)
	ctx := t.Context()
	_, plain, err := svc.tokens.CreateToken(ctx, "cli", "plain", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	require.Nil(t, plain.Webhook)

	var refused []string
	for i, row := range notPublicRows() {
		if row.public {
			continue
		}
		svc.webhookLookup = stubResolver{addrs: map[string][]string{"hooks.example.com": {row.ip}}}
		name, byName := fmt.Sprintf("refused-%d", i), fmt.Sprintf("refused-%d-name", i)
		refused = append(refused, name, byName)
		_, _, err := svc.tokens.MintToken(ctx, nil, "cli", &MintRequest{Name: name, Webhook: webhookLiteral(row.ip)})
		assert.ErrorIs(t, err, ErrInvalidWebhook, "%s: at the mint, by the literal", row.name)
		_, _, err = svc.tokens.MintToken(ctx, nil, "cli", &MintRequest{Name: byName, Webhook: "https://hooks.example.com/incoming"})
		assert.ErrorIs(t, err, ErrInvalidWebhook, "%s: at the mint, by what the name resolves to", row.name)
		_, err = svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", plain.ID, webhookLiteral(row.ip))
		assert.ErrorIs(t, err, ErrInvalidWebhook, "%s: at the set, by the literal", row.name)
		_, err = svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", plain.ID, "https://hooks.example.com/incoming")
		assert.ErrorIs(t, err, ErrInvalidWebhook, "%s: at the set, by what the name resolves to", row.name)
	}
	for _, name := range refused {
		_, err := repo.GetTokenByName(ctx, name)
		assert.ErrorIs(t, err, store.ErrNotFound, "%s: no token was made", name)
	}
	row, err := repo.GetToken(ctx, plain.ID)
	require.NoError(t, err)
	assert.False(t, row.HasWebhook(), "no refused address was set")
	assert.Empty(t, details(t, svc, store.ActionTokenWebhook), "no row of a webhook was written")
	assert.Len(t, details(t, svc, store.ActionTokenCreate), 1, "the plain token's row alone: no refused mint wrote one")
}

func TestWhoSetsAndClearsAWebhook(t *testing.T) {
	svc, repo := newService(t, nil)
	svc.webhookLookup = publicResolver()
	ctx := t.Context()
	ops, err := svc.CreateBundle(ctx, "admin", "ops", "", "")
	require.NoError(t, err)
	ada, err := repo.CreateUserAs(ctx, "ada", "held", store.RoleUser, []store.Grant{{ID: ops.ID, Level: store.LevelWrite}}, nil)
	require.NoError(t, err)
	adaSession := &store.Session{UserID: ada.ID, UserLogin: ada.Login, Role: ada.Role}
	_, plain, err := svc.tokens.CreateToken(ctx, "cli", "plain", []string{store.ScopeRead}, nil)
	require.NoError(t, err)
	require.Nil(t, plain.Webhook, "a token made without one names none")

	// A member names none — at the set and at the clear.
	_, err = svc.tokens.SetTokenWebhookAs(ctx, adaSession, "ada", plain.ID, webhookAddress)
	assert.ErrorIs(t, err, ErrForbidden)
	assert.ErrorIs(t, svc.tokens.ClearTokenWebhookAs(ctx, adaSession, "ada", plain.ID), ErrForbidden)
	row, err := repo.GetToken(ctx, plain.ID)
	require.NoError(t, err)
	assert.False(t, row.HasWebhook())

	// An administrator sets it: a new secret, answered here alone, and the row with the host.
	set, err := svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", plain.ID, webhookAddress)
	require.NoError(t, err)
	assert.Equal(t, &store.TokenWebhook{Host: "hooks.example.com", Secret: true}, set.Webhook)
	require.True(t, secretForm.MatchString(set.WebhookSecret))
	shown, err := json.Marshal(set)
	require.NoError(t, err)
	assert.NotContains(t, string(shown), set.WebhookSecret)
	assert.Equal(t, []map[string]any{{"host": "hooks.example.com"}}, details(t, svc, store.ActionTokenWebhook))

	// Changed: a secret of its own — the one shown before signs nothing from now on.
	changed, err := svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", plain.ID, webhookAddress)
	require.NoError(t, err)
	assert.NotEqual(t, set.WebhookSecret, changed.WebhookSecret)

	// An unknown token, and an address the rule refuses: nothing changes.
	_, err = svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", "no-such-id", webhookAddress)
	assert.ErrorIs(t, err, store.ErrNotFound)
	_, err = svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", plain.ID, "https://inside.example.com/incoming")
	assert.ErrorIs(t, err, ErrInvalidWebhook)
	_, err = svc.tokens.SetTokenWebhookAs(ctx, nil, "cli", plain.ID, "")
	assert.ErrorIs(t, err, ErrInvalidWebhook, "an empty address is no set; the clear is its own door")
	row, err = repo.GetToken(ctx, plain.ID)
	require.NoError(t, err)
	assert.Equal(t, changed.WebhookSecret, row.WebhookSecret)
	assert.Len(t, details(t, svc, store.ActionTokenWebhook), 2)

	// Cleared: the view is gone and the row names the host it had; a second clear writes no row.
	require.NoError(t, svc.tokens.ClearTokenWebhookAs(ctx, nil, "cli", plain.ID))
	row, err = repo.GetToken(ctx, plain.ID)
	require.NoError(t, err)
	assert.False(t, row.HasWebhook())
	assert.Empty(t, row.WebhookSecret)
	assert.Equal(t, map[string]any{"cleared": true, "host": "hooks.example.com"}, details(t, svc, store.ActionTokenWebhook)[0], "the newest row")
	require.NoError(t, svc.tokens.ClearTokenWebhookAs(ctx, nil, "cli", plain.ID))
	assert.Len(t, details(t, svc, store.ActionTokenWebhook), 3)
	assert.ErrorIs(t, svc.tokens.ClearTokenWebhookAs(ctx, nil, "cli", "no-such-id"), store.ErrNotFound)
}
