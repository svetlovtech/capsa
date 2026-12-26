package storetest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// listingWait bounds a listing of the pool's test: a few statements on the test's own server. The deadline is on
// what must not happen — a listing waiting for a connection its own rows hold — so no machine is too slow for it.
const listingWait = 10 * time.Second

// The literals of the webhook's suite: two public addresses, a secret shaped as the service mints one, and the
// actions of a change the feed shows.
const (
	webhookURL      = "https://hooks.example.test/capsa"
	webhookOtherURL = "https://other.example.test/capsa"
	actionWebhook   = "token.webhook"
)

// webhookSecret is shaped as the service mints one — 64 characters of hex — and made here, never written.
var webhookSecret = strings.Repeat("0f", 32)

// webhookChange writes one change of the feed into a bundle: a concept's put that changed something.
func webhookChange(t *testing.T, r store.Store, b *store.Bundle, path string) {
	t.Helper()
	require.NoError(t, r.Audit(t.Context(), "", actorAnn, actionConceptPut, b.ID, path, json.RawMessage(`{"changed":true,"version":2}`)))
}

// Webhook is the suite of a token's webhook: set and cleared in a request with its row, answered by the host of
// its address alone and never by the secret, and the delivery's state behind a cursor the worker's pass moves.
func Webhook(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("a token made before has no webhook, and no answer of it carries the property", func(t *testing.T) {
		r := newStore(t)
		made, err := r.CreateToken(t.Context(), "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		assert.False(t, made.HasWebhook())
		assert.Nil(t, made.Webhook)
		raw, err := json.Marshal(made)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "webhook")
	})

	t.Run("a webhook is set on a live token alone, with its row, and answered by its host alone", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		made, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)

		set, err := r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, &store.AuditRow{Actor: actorAnn, Action: actionWebhook, Extra: map[string]any{"host": "hooks.example.test"}})
		require.NoError(t, err)
		assert.True(t, set.HasWebhook())
		require.NotNil(t, set.Webhook)
		assert.Equal(t, "hooks.example.test", set.Webhook.Host)
		assert.True(t, set.Webhook.Secret, "a secret stands beside the address")
		assert.Nil(t, set.WebhookCursor, "not placed: the first pass puts the cursor at the head")
		assert.Zero(t, set.Webhook.Pending)
		assert.Nil(t, set.Webhook.LastStatus)
		assert.Nil(t, set.Webhook.FailingSince)
		assert.Zero(t, set.WebhookGivenUp)

		for name, get := range map[string]func() (*store.Token, error){
			caseByID:   func() (*store.Token, error) { return r.GetToken(ctx, made.ID) },
			caseByName: func() (*store.Token, error) { return r.GetTokenByName(ctx, "agent-1") },
			"by hash":  func() (*store.Token, error) { return r.GetTokenByHash(ctx, "hash-1") },
			"by list": func() (*store.Token, error) {
				tokens, err := r.ListTokens(ctx)
				if err != nil {
					return nil, fmt.Errorf("list tokens: %w", err)
				}
				return &tokens[0], nil
			},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := get()
				require.NoError(t, err)
				require.NotNil(t, got.Webhook)
				assert.Equal(t, "hooks.example.test", got.Webhook.Host)
				assert.True(t, got.Webhook.Secret)
				raw, err := json.Marshal(got)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), webhookSecret, "the secret is in no answer")
				assert.NotContains(t, string(raw), webhookURL, "the address whole is in no answer: the host alone")
				assert.Contains(t, string(raw), `"webhook":{"host":"hooks.example.test","secret":true,"pending":0,"given_up":0}`)
			})
		}

		// The row of the feed names the token and the action; the tokens' rows are the audit's and not a change.
		after, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, head+1, after)
		entries, err := r.AuditAfter(ctx, head, 1)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, actionWebhook, entries[0].Action)
		assert.Equal(t, actorAnn, entries[0].Actor)
		changes, _, err := r.Changes(ctx, 0, 10, nil)
		require.NoError(t, err)
		assert.Empty(t, changes, "a webhook set is no change of the feed")

		// A revoked token takes none; an unknown id is not found; nothing is written for either.
		require.NoError(t, r.RevokeToken(ctx, made.ID, nil))
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookOtherURL, webhookSecret, nil)
		assert.ErrorIs(t, err, store.ErrNotFound)
		_, err = r.SetTokenWebhook(ctx, "nobody", webhookURL, webhookSecret, nil)
		assert.ErrorIs(t, err, store.ErrNotFound)
		got, err := r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Equal(t, "hooks.example.test", got.Webhook.Host, "the address stands as it was")
	})

	t.Run("the delivery moves behind a cursor: placed, delivered, failed with a backoff, given up", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		made, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, []string{alpha.ID}, nil)
		require.NoError(t, err)
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
		require.NoError(t, err)

		// Nothing is pending before the first pass places the cursor.
		n, err := r.ChangesPending(ctx, 0, nil)
		require.NoError(t, err)
		assert.Zero(t, n)
		due, err := r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		require.Len(t, due, 1)
		assert.False(t, due[0].HasWebhook() && due[0].WebhookCursor != nil, "no cursor before the first pass")

		webhookChange(t, r, alpha, pathAMD)
		webhookChange(t, r, alpha, pathNotesA)
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		require.NoError(t, r.WebhookPlaced(ctx, made.ID, head))
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		require.Len(t, due, 1)
		require.NotNil(t, due[0].WebhookCursor)
		assert.Equal(t, head, *due[0].WebhookCursor)
		got, err := r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Zero(t, got.Webhook.Pending, "placed at the head: nothing waits")

		// A change after the cursor waits; delivered, the cursor moves to it and the status is the receiver's.
		webhookChange(t, r, alpha, pathAMD)
		head, err = r.AuditHead(ctx)
		require.NoError(t, err)
		got, err = r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(1), got.Webhook.Pending)
		require.NoError(t, r.WebhookDelivered(ctx, made.ID, head, 204))
		got, err = r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		require.NotNil(t, got.WebhookCursor)
		assert.Equal(t, head, *got.WebhookCursor)
		require.NotNil(t, got.Webhook.LastStatus)
		assert.Equal(t, 204, *got.WebhookLastStatus)
		assert.Nil(t, got.Webhook.FailingSince)
		assert.Zero(t, got.Webhook.Pending)
		assert.Zero(t, got.WebhookAttempts)
		assert.Nil(t, got.WebhookNextAttemptAt)

		// A failure keeps the cursor and sets the next attempt: not due before it, due after it.
		webhookChange(t, r, alpha, pathAMD)
		head, err = r.AuditHead(ctx)
		require.NoError(t, err)
		next := time.Now().Add(time.Minute).UTC().Truncate(time.Millisecond)
		require.NoError(t, r.WebhookFailed(ctx, made.ID, head, 503, 1, &next))
		got, err = r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Equal(t, head-1, *got.WebhookCursor, "the cursor waits at the change")
		assert.Equal(t, 1, got.WebhookAttempts)
		require.NotNil(t, got.WebhookLastStatus)
		assert.Equal(t, 503, *got.WebhookLastStatus)
		assert.Equal(t, next, *got.WebhookNextAttemptAt)
		require.NotNil(t, got.WebhookFailingSince)
		assert.Equal(t, int64(1), got.Webhook.Pending)
		due, err = r.WebhookDue(ctx, next.Add(-time.Second))
		require.NoError(t, err)
		assert.Empty(t, due)
		due, err = r.WebhookDue(ctx, next.Add(time.Second))
		require.NoError(t, err)
		require.Len(t, due, 1)
		// The second failure keeps the first moment of failing.
		require.NoError(t, r.WebhookFailed(ctx, made.ID, head, 503, 2, &next))
		got2, err := r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Equal(t, *got.WebhookFailingSince, *got2.WebhookFailingSince)
		assert.Equal(t, 2, got2.WebhookAttempts)

		// The fifth gives the change up: the cursor moves past it and the count grows.
		require.NoError(t, r.WebhookFailed(ctx, made.ID, head, 503, 5, nil))
		got, err = r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		require.NotNil(t, got.WebhookCursor)
		assert.Equal(t, head, *got.WebhookCursor)
		assert.Equal(t, int64(1), got.WebhookGivenUp)
		assert.Equal(t, 5, got.WebhookAttempts)
		assert.Nil(t, got.WebhookNextAttemptAt, "no attempt waits after the fifth")
		// A repeated fifth for the same change counts it once: the cursor stands at it, and moves nowhere.
		require.NoError(t, r.WebhookFailed(ctx, made.ID, head, 503, 5, nil))
		got, err = r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Equal(t, head, *got.WebhookCursor, "the cursor moves to the same number")
		assert.Equal(t, int64(1), got.WebhookGivenUp, "one change given up, counted once")
		assert.Equal(t, 5, got.WebhookAttempts)
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		require.Len(t, due, 1, "the next change is due at once")
	})

	t.Run("the changes pending are the feed's rows after the cursor in the token's bundles alone", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		beta := seedBundle(t, r, "beta")
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		webhookChange(t, r, alpha, pathAMD)
		webhookChange(t, r, beta, pathAMD)
		webhookChange(t, r, alpha, pathNotesA)
		require.NoError(t, r.Audit(ctx, "", actorAnn, actionConceptPut, alpha.ID, pathAMD, json.RawMessage(`{"changed":false,"version":3}`)))
		n, err := r.ChangesPending(ctx, head, nil)
		require.NoError(t, err)
		assert.Equal(t, int64(3), n, "a write that changed nothing is no change")
		n, err = r.ChangesPending(ctx, head, []string{alpha.ID})
		require.NoError(t, err)
		assert.Equal(t, int64(2), n)
		n, err = r.ChangesPending(ctx, head, []string{beta.ID})
		require.NoError(t, err)
		assert.Equal(t, int64(1), n)
	})

	t.Run("a webhook cleared is gone with its state; a second clear and an unknown id write nothing", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		made, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
		require.NoError(t, err)
		require.NoError(t, r.WebhookPlaced(ctx, made.ID, 7))
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)

		require.NoError(t, r.ClearTokenWebhook(ctx, made.ID, &store.AuditRow{Actor: actorAnn, Action: actionWebhook}))
		got, err := r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.False(t, got.HasWebhook())
		assert.Nil(t, got.Webhook)
		assert.Empty(t, got.WebhookSecret)
		assert.Nil(t, got.WebhookCursor)
		after, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, head+1, after)
		due, err := r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		assert.Empty(t, due)

		require.NoError(t, r.ClearTokenWebhook(ctx, made.ID, &store.AuditRow{Actor: actorAnn, Action: actionWebhook}))
		after, err = r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, head+1, after, "a token with no webhook writes no second row")
		assert.ErrorIs(t, r.ClearTokenWebhook(ctx, "nobody", nil), store.ErrNotFound)

		// A post that ends under a cleared webhook writes nothing and is not found.
		assert.ErrorIs(t, r.WebhookDelivered(ctx, made.ID, 8, 204), store.ErrNotFound)
		assert.ErrorIs(t, r.WebhookFailed(ctx, made.ID, 8, 503, 1, nil), store.ErrNotFound)
	})

	t.Run("two clears of one webhook at once: one writes its row, the other reads what it left and writes none", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		const withWebhook = 4
		ids := make([]string, 0, withWebhook)
		for i := range withWebhook {
			made, err := r.CreateToken(ctx, fmt.Sprintf("agent-%d", i+1), fmt.Sprintf("hash-%d", i+1), "mem_", []string{store.ScopeRead}, nil, nil)
			require.NoError(t, err)
			_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
			require.NoError(t, err)
			ids = append(ids, made.ID)
		}
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)

		// Two clears of every token, released together: each pair meets at the token's row.
		start := make(chan struct{})
		errs := make(chan error, 2*withWebhook)
		for _, id := range ids {
			for range 2 {
				go func() {
					<-start
					errs <- r.ClearTokenWebhook(ctx, id, &store.AuditRow{Actor: actorAnn, Action: actionWebhook})
				}()
			}
		}
		close(start)
		for range 2 * withWebhook {
			require.NoError(t, <-errs)
		}
		for _, id := range ids {
			got, err := r.GetToken(ctx, id)
			require.NoError(t, err)
			assert.Nil(t, got.Webhook, "the webhook is gone")
		}
		after, err := r.AuditHead(ctx)
		require.NoError(t, err)
		assert.Equal(t, head+withWebhook, after, "a row a token: the second clear of a pair writes none")
	})
	t.Run("a cursor a log: placed, failed and delivered on its own, due by its own backoff, and gone with the webhook", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		made, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 3), "no webhook: no row, and no error")
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
		require.NoError(t, err)
		due, err := r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		require.Len(t, due, 1)
		require.Empty(t, due[0].WebhookCursors, "no row stood before the webhook")

		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_b", 9))
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 3))
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		cursors := due[0].WebhookCursors
		require.Len(t, cursors, 2)
		require.NotNil(t, cursors[0].Cursor)
		assert.Equal(t, int64(3), *cursors[0].Cursor, "by the database's name")
		assert.Equal(t, made.ID, cursors[0].TokenID)
		assert.Equal(t, "db_b", cursors[1].Database)
		assert.Zero(t, cursors[0].Attempts)
		assert.Nil(t, cursors[0].NextAttemptAt)

		// A failure on one log: its backoff is its own, and the view sums the logs.
		home, base := time.Now().Add(10*time.Minute), time.Now().Add(time.Minute)
		other := time.Now().Add(2 * time.Minute)
		require.NoError(t, r.WebhookPlaced(ctx, made.ID, 5))
		require.NoError(t, r.WebhookFailed(ctx, made.ID, 5, 503, 1, &home))
		require.NoError(t, r.WebhookCursorFailed(ctx, made.ID, "db_a", 4, 502, 1, &base))
		require.NoError(t, r.WebhookCursorFailed(ctx, made.ID, "db_b", 10, 500, 1, &other))
		due, err = r.WebhookDue(ctx, time.Now().Add(30*time.Second))
		require.NoError(t, err)
		assert.Empty(t, due, "every log waits: the token is not due")
		due, err = r.WebhookDue(ctx, time.Now().Add(90*time.Second))
		require.NoError(t, err)
		require.Len(t, due, 1, "one log's backoff ended while the home's stands: the token is due")
		cursors = due[0].WebhookCursors
		require.Len(t, cursors, 2)
		assert.Equal(t, 1, cursors[0].Attempts)
		require.NotNil(t, cursors[0].LastStatus)
		assert.Equal(t, 502, *cursors[0].LastStatus)
		assert.Equal(t, 1, cursors[1].Attempts)
		got, err := r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		require.NotNil(t, got.Webhook)
		assert.Zero(t, got.Webhook.GivenUp)
		require.NotNil(t, got.Webhook.FailingSince)

		// The fifth failure gives the change up on that log alone, counted once; a delivery clears the other.
		require.NoError(t, r.WebhookCursorFailed(ctx, made.ID, "db_a", 4, 502, 5, nil))
		require.NoError(t, r.WebhookCursorFailed(ctx, made.ID, "db_a", 4, 502, 5, nil))
		require.NoError(t, r.WebhookCursorDelivered(ctx, made.ID, "db_b", 12, 204))
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		cursors = due[0].WebhookCursors
		assert.Equal(t, int64(1), cursors[0].GivenUp, "one change given up, counted once")
		assert.Equal(t, 5, cursors[0].Attempts)
		assert.Nil(t, cursors[0].NextAttemptAt)
		require.NotNil(t, cursors[0].Cursor)
		assert.Equal(t, int64(4), *cursors[0].Cursor, "the cursor moved past the change given up")
		assert.NotNil(t, cursors[0].FailingSince, "a failure keeps the moment it began; a delivery clears it")
		assert.Equal(t, int64(12), *cursors[1].Cursor)
		assert.Equal(t, 204, *cursors[1].LastStatus)
		assert.Zero(t, cursors[1].Attempts)
		got, err = r.GetToken(ctx, made.ID)
		require.NoError(t, err)
		assert.Equal(t, int64(1), got.Webhook.GivenUp, "the view sums the logs")

		// A set starts the delivery over on every log and keeps the count; a clear takes the rows away.
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookOtherURL, webhookSecret, nil)
		require.NoError(t, err)
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		cursors = due[0].WebhookCursors
		require.Len(t, cursors, 2)
		assert.Nil(t, cursors[0].Cursor, "not placed again")
		assert.Equal(t, int64(1), cursors[0].GivenUp)
		require.NoError(t, r.ClearTokenWebhook(ctx, made.ID, nil))
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		assert.Empty(t, due)
		assert.ErrorIs(t, r.WebhookCursorDelivered(ctx, made.ID, "db_b", 13, 204), store.ErrNotFound)
		assert.ErrorIs(t, r.WebhookCursorFailed(ctx, made.ID, "db_a", 4, 502, 1, nil), store.ErrNotFound)
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
		require.NoError(t, err)
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		assert.Empty(t, due[0].WebhookCursors)
	})

	t.Run("a placed cursor is not placed again: a second pass's head moves it nowhere, and a log the set stood unplaced takes one", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		made, err := r.CreateToken(ctx, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil)
		require.NoError(t, err)
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
		require.NoError(t, err)
		theCursor := func(t *testing.T) *store.WebhookCursor {
			t.Helper()
			due, err := r.WebhookDue(ctx, time.Now())
			require.NoError(t, err)
			require.Len(t, due, 1)
			require.Len(t, due[0].WebhookCursors, 1, "one row, the log's")
			return &due[0].WebhookCursors[0]
		}
		standsAt := func(t *testing.T, want int64) {
			t.Helper()
			c := theCursor(t)
			require.NotNil(t, c.Cursor)
			assert.Equal(t, want, *c.Cursor)
		}

		// Two servers' passes saw the log unplaced and each read a head: the first places, and the second's — ahead
		// of the first's — is not written over it.
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 3))
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 9))
		standsAt(t, 3)

		// The first pass's deliveries move the cursor; a late placement ahead of it moves it nowhere, and the state
		// of the delivery stands with it.
		require.NoError(t, r.WebhookCursorDelivered(ctx, made.ID, "db_a", 5, 200))
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 9))
		standsAt(t, 5)
		c := theCursor(t)
		require.NotNil(t, c.LastStatus)
		assert.Equal(t, 200, *c.LastStatus)

		// The slow reader read its head before the first pass placed, and places it after: behind the cursor, it
		// moves the cursor nowhere — what was delivered is not posted again.
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 4))
		standsAt(t, 5)

		// The set stands the cursors unplaced — the row stays, its cursor NULL — and the next pass places the log.
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookOtherURL, webhookSecret, nil)
		require.NoError(t, err)
		assert.Nil(t, theCursor(t).Cursor)
		require.NoError(t, r.WebhookCursorPlaced(ctx, made.ID, "db_a", 11))
		standsAt(t, 11)
	})

	t.Run("a due token comes with the account it is made for as it stands at the read, cut by nothing in the store", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		beta := seedBundle(t, r, "beta")
		ada, err := r.CreateUserAs(ctx, "ada", "held", store.RoleUser,
			[]store.Grant{{ID: alpha.ID, Level: store.LevelRead}, {ID: beta.ID, Level: store.LevelWrite}}, nil)
		require.NoError(t, err)
		made, err := r.CreateTokenFor(ctx, ada.ID, "agent-1", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil, nil, nil)
		require.NoError(t, err)
		_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
		require.NoError(t, err)

		due, err := r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		require.Len(t, due, 1)
		require.NotNil(t, due[0].Account, "the account is read in the same statement as the token")
		assert.Equal(t, "ada", due[0].UserLogin)
		assert.Equal(t, store.RoleUser, due[0].Account.Role)
		assert.False(t, due[0].Account.Disabled)
		assert.ElementsMatch(t, []store.Grant{{ID: alpha.ID, Slug: "alpha", Level: store.LevelRead}, {ID: beta.ID, Slug: "beta", Level: store.LevelWrite}},
			due[0].Account.Grants, "the account's grants, by the base's id")
		assert.Nil(t, due[0].BundleIDs, "the token's own rights are answered as they are stored: the cut is the service's")

		// The grants of the next read are the account's to-day.
		require.NoError(t, r.SetUserBundles(ctx, ada.ID, []store.Grant{{ID: beta.ID, Level: store.LevelRead}}, nil))
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
		due, err = r.WebhookDue(ctx, time.Now())
		require.NoError(t, err)
		require.Len(t, due, 1, "the store lists it; whether it is served is the service's")
		require.NotNil(t, due[0].Account)
		assert.True(t, due[0].Account.Disabled)
		assert.Equal(t, []store.Grant{{ID: beta.ID, Slug: "beta", Level: store.LevelRead}}, due[0].Account.Grants)
	})
}

// WebhookListingUnderThePool is the suite of a listing made over the pool at its own size — given by the
// implementation's test file, through the opener the server uses: a count of the changes pending never waits for
// a connection a listing's own rows hold.
func WebhookListingUnderThePool(t *testing.T, newStore Factory) {
	t.Helper()

	t.Run("more listings at once than the pool holds connections each answer well inside their context", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		alpha := seedBundle(t, r, "alpha")
		const withWebhook = 3
		ids := make([]string, 0, withWebhook)
		for i := range withWebhook {
			made, err := r.CreateToken(ctx, fmt.Sprintf("agent-%d", i+1), fmt.Sprintf("hash-%d", i+1), "mem_", []string{store.ScopeRead}, []string{alpha.ID}, nil)
			require.NoError(t, err)
			_, err = r.SetTokenWebhook(ctx, made.ID, webhookURL, webhookSecret, nil)
			require.NoError(t, err)
			ids = append(ids, made.ID)
		}
		head, err := r.AuditHead(ctx)
		require.NoError(t, err)
		for _, id := range ids {
			require.NoError(t, r.WebhookPlaced(ctx, id, head))
		}
		webhookChange(t, r, alpha, pathAMD)
		webhookChange(t, r, alpha, pathNotesA)

		// Every listing asks a count a token, and the pool's connections are fewer than the listings: a listing
		// holding one while it waits for another would wait for good.
		const listings = 8
		start := make(chan struct{})
		errs := make(chan error, listings)
		for range listings {
			go func() {
				<-start
				ctx, cancel := context.WithTimeout(t.Context(), listingWait)
				defer cancel()
				list, err := r.ListTokens(ctx)
				if err != nil {
					errs <- err
					return
				}
				if len(list) != withWebhook {
					errs <- fmt.Errorf("%d tokens, and %d were made", len(list), withWebhook)
					return
				}
				for i := range list {
					tok := &list[i]
					if tok.Webhook == nil || tok.Webhook.Pending != 2 {
						errs <- fmt.Errorf("a token without its two changes pending: %s", tok.Name)
						return
					}
				}
				errs <- nil
			}()
		}
		close(start)
		for range listings {
			require.NoError(t, <-errs)
		}
	})
}
