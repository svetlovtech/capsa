package storetest

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// Users is the suite of the users and their sessions, through the store.
func Users(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("six creators of one login leave one user", func(t *testing.T) {
		r := newStore(t)
		const creators = 6
		start := make(chan struct{})
		results := make(chan error, creators)
		var wg sync.WaitGroup
		for range creators {
			wg.Go(func() {
				<-start
				_, err := r.CreateUser(t.Context(), "ada", hashOfAda, nil)
				results <- err
			})
		}
		close(start)
		wg.Wait()
		close(results)
		made, taken := 0, 0
		for err := range results {
			switch {
			case err == nil:
				made++
			case errors.Is(err, store.ErrLoginTaken):
				taken++
			default:
				t.Errorf("a creator answered %v", err)
			}
		}
		assert.Equal(t, 1, made, "one user is made")
		assert.Equal(t, creators-1, taken, "the others are refused")
		_, err := r.CreateUser(t.Context(), "ada", hashOfAda, nil)
		assert.ErrorIs(t, err, store.ErrLoginTaken, "the read alone refuses the next one")
	})
	t.Run("a user is read the same way by id and by login", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		bob := mustUser(t, r, "bob", hashOfBob)
		assert.True(t, isUUID(ada.ID))
		assert.Nil(t, ada.DisabledAt)
		assert.WithinDuration(t, time.Now(), ada.CreatedAt, time.Minute, "the server's clock")

		for name, get := range map[string]func() (*store.User, error){
			caseByID:   func() (*store.User, error) { return r.GetUser(ctx, ada.ID) },
			"by login": func() (*store.User, error) { return r.GetUserByLogin(ctx, "ada") },
		} {
			got, err := get()
			require.NoError(t, err, name)
			assert.Equal(t, ada, got, name)
		}
		users, err := r.ListUsers(ctx)
		require.NoError(t, err)
		require.Len(t, users, 2)
		assert.Equal(t, "ada", users[0].Login, "in login order")
		assert.Equal(t, "bob", users[1].Login)
		assert.Equal(t, *bob, users[1], "bob as he was made")
		assert.Equal(t, hashOfBob, users[1].PasswordHash, "held as it was given")

		for name, get := range map[string]func() (*store.User, error){
			"an unknown id":    func() (*store.User, error) { return r.GetUser(ctx, "00000000-0000-0000-0000-000000000000") },
			"an unknown login": func() (*store.User, error) { return r.GetUserByLogin(ctx, "nobody") },
		} {
			_, err := get()
			require.ErrorIs(t, err, store.ErrNotFound, name)
		}
		raw, err := json.Marshal(ada)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), hashOfAda, "the hash is never JSON")
		assert.NotContains(t, string(raw), "password_hash")
		assert.JSONEq(t, `{"id":"`+ada.ID+`","login":"ada","role":"admin","created_at":"`+ada.CreatedAt.Format(time.RFC3339Nano)+`"}`, string(raw))

		// A password is replaced; with no session to end, the count is zero.
		n, err := r.SetUserPassword(ctx, ada.ID, hashOfBob, false, nil)
		require.NoError(t, err)
		assert.Zero(t, n)
		got, err := r.GetUserByLogin(ctx, "ada")
		require.NoError(t, err)
		assert.Equal(t, hashOfBob, got.PasswordHash)
		assert.Equal(t, ada.CreatedAt, got.CreatedAt, "nothing else moved")
		_, err = r.SetUserPassword(ctx, "nobody", hashOfAda, false, nil)
		require.ErrorIs(t, err, store.ErrNotFound)

		// Disabled once: the time is the server's; a second call moves nothing
		// and writes no row; enabled, the property is gone.
		before := time.Now()
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
		got, err = r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		require.NotNil(t, got.DisabledAt, "a disabled user is returned, with its time")
		assert.False(t, got.DisabledAt.Before(before.Add(-time.Minute)), "the server's clock")
		first := *got.DisabledAt
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
		got, err = r.GetUserByLogin(ctx, "ada")
		require.NoError(t, err)
		require.NotNil(t, got.DisabledAt)
		assert.True(t, first.Equal(*got.DisabledAt), "the first time stays")
		enabled, err := r.ListUsers(ctx)
		require.NoError(t, err)
		require.Len(t, enabled, 2, "a disabled user is listed")
		assert.Nil(t, enabled[1].DisabledAt, "bob is not disabled")
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
		got, err = r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Nil(t, got.DisabledAt)
		require.ErrorIs(t, r.SetUserDisabled(ctx, "nobody", true, nil), store.ErrNotFound)

		// The rows name the user by its id, and carry no hash.
		row := &store.AuditRow{Actor: harnessCLI, Action: "user.password"}
		_, err = r.SetUserPassword(ctx, ada.ID, hashOfAda, true, row)
		require.NoError(t, err)
		row.Action = "user.disable"
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, row))
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 2, "no row for a state the user was in already")
		for _, e := range entries {
			assert.Equal(t, ada.ID, e.Path)
			assert.Equal(t, harnessCLI, e.Actor)
			assert.NotContains(t, string(e.Detail), hashOfAda)
		}
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
	})
	t.Run("a session's two times are the server's", func(t *testing.T) {
		r := newStore(t)
		ada := mustUser(t, r, "ada", hashOfAda)
		var ranOut []string
		for _, tc := range []struct {
			name string
			ttl  time.Duration
		}{
			{"twelve hours", sessionTTL},
			{"a minute and a half", 90 * time.Second},
			{"ran out from its creation", -time.Minute},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := mustSession(t, r, ada, len(ranOut)+1, tc.ttl)
				ranOut = append(ranOut, s.ID)
				assert.True(t, isUUID(s.ID))
				assert.Equal(t, ada.ID, s.UserID)
				assert.Contains(t, []string{sessionHash(1), sessionHash(2), sessionHash(3)}, s.Hash)
				assert.Nil(t, s.LastSeenAt)
				assert.Equal(t, tc.ttl, s.ExpiresAt.Sub(s.CreatedAt), "the length asked, not a clock's rounding")
				assert.WithinDuration(t, time.Now(), s.CreatedAt, time.Minute, "and not this process's clock by hours")
				raw, err := json.Marshal(s)
				require.NoError(t, err)
				assert.NotContains(t, string(raw), s.Hash, "the hash is never JSON")
				assert.NotContains(t, string(raw), "password")
			})
		}
		_, err := r.CreateSession(t.Context(), "00000000-0000-0000-0000-000000000000", sessionHash(9), sessionTTL, nil)
		require.ErrorIs(t, err, store.ErrNotFound, "an unknown user gets no session")
	})
	t.Run("a session carries its user's login", func(t *testing.T) {
		r := newStore(t)
		ada := mustUser(t, r, "ada", hashOfAda)
		bob := mustUser(t, r, "bob.lovelace", hashOfBob)
		for i, user := range []*store.User{ada, bob} {
			s := mustSession(t, r, user, i+1, sessionTTL)
			assert.Equal(t, user.Login, s.UserLogin, "answered by the request that made it")
			got, err := r.GetSession(t.Context(), s.Hash)
			require.NoError(t, err)
			assert.Equal(t, user.Login, got.UserLogin, "in the session's one read")
			assert.Equal(t, s, got)
			raw, err := json.Marshal(got)
			require.NoError(t, err)
			assert.Contains(t, string(raw), `"user_login":"`+user.Login+`"`, "a login is an identifier")
		}
	})
	t.Run("GetSession judges live on the server's clock", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		mustUser(t, r, "bob", hashOfBob) // a second admin: the last one who can sign in is never disabled
		live := mustSession(t, r, ada, 1, sessionTTL)
		ranOut := mustSession(t, r, ada, 2, -time.Minute)

		got, err := r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		assert.Equal(t, live, got)

		for name, hash := range map[string]string{
			"a session that ran out": ranOut.Hash,
			"an unknown hash":        sessionHash(3),
		} {
			_, err := r.GetSession(ctx, hash)
			require.ErrorIs(t, err, store.ErrNotFound, name)
		}

		// A disabled user's session is refused in the same read, and answers
		// again once the user is enabled.
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, nil))
		_, err = r.GetSession(ctx, live.Hash)
		require.ErrorIs(t, err, store.ErrUserDisabled)
		require.NotErrorIs(t, err, store.ErrNotFound, "refused is not gone")
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, false, nil))
		got, err = r.GetSession(ctx, live.Hash)
		require.NoError(t, err)
		assert.Equal(t, live, got)
	})
	t.Run("the janitor's page is bounded by limit", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		for i := range 7 {
			mustSession(t, r, ada, 10+i, -time.Minute)
		}
		live := mustSession(t, r, ada, 30, sessionTTL)
		assert.Equal(t, 0, mustExpire(t, r, 0), "no limit, no work")
		for want := 7; want > 0; {
			n := mustExpire(t, r, 3)
			require.LessOrEqual(t, n, 3, "bounded by the limit")
			require.Positive(t, n, "work remains, so a page is taken")
			want -= n
		}
		assert.Equal(t, 0, mustExpire(t, r, 3), "nothing left to expire")
		got, err := r.GetSession(ctx, live.Hash)
		require.NoError(t, err, "the live session was not touched")
		assert.Nil(t, got.LastSeenAt)
	})
	t.Run("a session is deleted by its hash, a user's sessions together", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		bob := mustUser(t, r, "bob", hashOfBob)
		one := mustSession(t, r, ada, 1, sessionTTL)
		two := mustSession(t, r, ada, 2, sessionTTL)
		ranOut := mustSession(t, r, ada, 3, -time.Minute)
		bobs := mustSession(t, r, bob, 4, sessionTTL)

		require.ErrorIs(t, r.DeleteSession(ctx, sessionHash(9), nil), store.ErrNotFound)
		require.NoError(t, r.DeleteSession(ctx, one.Hash, nil))
		_, err := r.GetSession(ctx, one.Hash)
		require.ErrorIs(t, err, store.ErrNotFound)

		// A user's sessions go together — the ran-out one among them — with
		// one row, naming the user; another user's stay.
		row := &store.AuditRow{Actor: harnessCLI, Action: "user.sessions.delete"}
		n, err := r.DeleteUserSessions(ctx, ada.ID, row)
		require.NoError(t, err)
		assert.Equal(t, 2, n)
		for _, hash := range []string{two.Hash, ranOut.Hash} {
			_, err := r.GetSession(ctx, hash)
			require.ErrorIs(t, err, store.ErrNotFound, "deleted, not merely run out")
		}
		got, err := r.GetSession(ctx, bobs.Hash)
		require.NoError(t, err)
		assert.Equal(t, bob.ID, got.UserID)
		n, err = r.DeleteUserSessions(ctx, ada.ID, row)
		require.NoError(t, err)
		assert.Equal(t, 0, n, "nothing to delete is no error")
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1, "one row for the drop, none for the empty page")
		assert.Equal(t, ada.ID, entries[0].Path)
		assert.NotContains(t, string(entries[0].Detail), two.Hash, "no hash in a row")
	})
	t.Run("a password changed ends the user's sessions, in the same transaction", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		bob := mustUser(t, r, "bob", hashOfBob)
		one := mustSession(t, r, ada, 1, sessionTTL)
		two := mustSession(t, r, ada, 2, sessionTTL)
		ranOut := mustSession(t, r, ada, 3, -time.Minute)
		bobs := mustSession(t, r, bob, 4, sessionTTL)

		// The default: every session of the user goes, the ran-out one among them, and
		// another user's stays.
		row := &store.AuditRow{Actor: harnessCLI, Action: "user.password"}
		n, err := r.SetUserPassword(ctx, ada.ID, hashOfBob, false, row)
		require.NoError(t, err)
		assert.Equal(t, 3, n)
		for _, hash := range []string{one.Hash, two.Hash, ranOut.Hash} {
			_, err = r.GetSession(ctx, hash)
			require.ErrorIs(t, err, store.ErrNotFound, "ended, not merely run out")
		}
		_, err = r.GetSession(ctx, bobs.Hash)
		require.NoError(t, err, "another user's session stands")

		// Kept: the session stands, and the count is zero.
		kept := mustSession(t, r, ada, 5, sessionTTL)
		n, err = r.SetUserPassword(ctx, ada.ID, hashOfAda, true, row)
		require.NoError(t, err)
		assert.Zero(t, n)
		_, err = r.GetSession(ctx, kept.Hash)
		require.NoError(t, err)

		// A row that cannot be written takes the hash and the sessions back with it.
		lost := &store.AuditRow{Actor: harnessCLI, Action: "user.password", Extra: map[string]any{"bad": make(chan int)}}
		_, err = r.SetUserPassword(ctx, ada.ID, hashOfBob, false, lost)
		require.Error(t, err)
		u, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		assert.Equal(t, hashOfAda, u.PasswordHash, "the hash of before stands")
		_, err = r.GetSession(ctx, kept.Hash)
		require.NoError(t, err, "the session stands: nothing was written")

		// An unknown user writes nothing and gets no row. The two rows carry the count
		// and the flag, and no hash.
		_, err = r.SetUserPassword(ctx, "nobody", hashOfBob, false, row)
		require.ErrorIs(t, err, store.ErrNotFound)
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 2)
		assert.JSONEq(t, `{"keep_sessions":false,"sessions_ended":3}`, string(entries[1].Detail))
		assert.JSONEq(t, `{"keep_sessions":true,"sessions_ended":0}`, string(entries[0].Detail))
		for _, e := range entries {
			assert.Equal(t, ada.ID, e.Path)
			assert.Equal(t, harnessCLI, e.Actor)
			assert.NotContains(t, string(e.Detail), hashOfBob)
		}
	})
	t.Run("a user disabled twice leaves one row and the first time", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		mustUser(t, r, "bob", hashOfBob) // a second admin: the last one who can sign in is never disabled
		row := &store.AuditRow{Actor: harnessCLI, Action: "user.disable"}
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, row))
		first, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		require.NotNil(t, first.DisabledAt, "a disabled user is returned, with its time")

		// The same state again: no second row, and the time does not move.
		require.NoError(t, r.SetUserDisabled(ctx, ada.ID, true, row))
		again, err := r.GetUser(ctx, ada.ID)
		require.NoError(t, err)
		require.NotNil(t, again.DisabledAt)
		assert.True(t, first.DisabledAt.Equal(*again.DisabledAt), "the first time stays")
		entries, err := r.RecentAudit(ctx, 10)
		require.NoError(t, err)
		require.Len(t, entries, 1, "one row for two calls")
		assert.Equal(t, ada.ID, entries[0].Path)
	})
	t.Run("the janitor takes the session that ended first", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		ada := mustUser(t, r, "ada", hashOfAda)
		hour := mustSession(t, r, ada, 40, -time.Hour)
		minute := mustSession(t, r, ada, 41, -time.Minute)
		second := mustSession(t, r, ada, 42, -time.Second)
		live := mustSession(t, r, ada, 43, sessionTTL)
		assert.Equal(t, 1, mustExpire(t, r, 1))

		// DeleteSession judges nothing, so it tells the three apart: the one it
		// cannot find is the one the janitor took. A live session is never taken.
		for name, s := range map[string]*store.Session{
			"an hour ago":  hour,
			"a minute ago": minute,
			"a second ago": second,
		} {
			err := r.DeleteSession(ctx, s.Hash, nil)
			if s == hour {
				assert.ErrorIs(t, err, store.ErrNotFound, name)
			} else {
				assert.NoError(t, err, name)
			}
		}
		got, err := r.GetSession(ctx, live.Hash)
		require.NoError(t, err, "a live session is never taken")
		assert.Equal(t, live, got)
	})
}
