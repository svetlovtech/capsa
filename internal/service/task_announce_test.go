package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// leaseAt moves a task's lease in time so that share of its length stands: the length stays what the claim gave,
// and the start is moved back — the lease was taken a while ago, and share of it is left. The server's clock
// reads the rest.
func (f serviceFixture) leaseAt(t *testing.T, conceptPath string, length time.Duration, share float64) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(),
		`UPDATE concepts SET lease_until = now() + $2::double precision * $3::double precision * interval '1 millisecond',
			lease_claimed_at = now() - (1 - $2::double precision) * $3::double precision * interval '1 millisecond' WHERE key = $1`,
		f.slug+"/"+conceptPath, share, length.Milliseconds())
	require.NoError(t, err)
}

// leaseSoonRows counts the feed's rows task.lease_soon — the announcement is a row of the feed and nothing else.
func leaseSoonRows(t *testing.T, repo store.Store) int {
	t.Helper()
	n := 0
	for _, e := range auditEntries(t, repo) {
		if e.Action == store.ActionTaskLeaseSoon {
			n++
		}
	}
	return n
}

func announcedOf(t *testing.T, f serviceFixture, conceptPath string) (has, announced bool) {
	t.Helper()
	l, has := f.lease(t, conceptPath)
	return has, has && l.Announced
}

// A lease is announced once, inside its last third: at two fifths left nothing is written; at a third one row of
// the feed stands and the lease carries its stamp; the pass again writes no second row; a renewal clears the stamp
// and the renewed lease earns its own third; a release leaves the rows as they are.
func TestLeaseSoonIsAnnouncedOnce(t *testing.T) {
	f := newServiceFixture(t)
	worker := token(t, f.svc, store.ScopeWrite)
	for _, p := range []string{taskPathA, taskPathB} {
		_, err := f.svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: p, Title: "a"})
		require.NoError(t, err)
	}
	claimed, err := f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathA, "")
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathB, "")
	require.NoError(t, err)
	length := claimed.LeaseExpiresAt.Sub(claimed.ClaimedAt)
	require.Positive(t, length)

	f.leaseAt(t, taskPathA, length, 0.4)
	f.leaseAt(t, taskPathB, length, 0.3)
	n, err := f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	require.Zero(t, n, "nothing ran out")
	assert.Equal(t, 1, leaseSoonRows(t, f.repo), "one row: the lease at a third, not the one at two fifths")
	_, aAnnounced := announcedOf(t, f, taskPathA)
	_, bAnnounced := announcedOf(t, f, taskPathB)
	assert.False(t, aAnnounced, "two fifths left: no stamp")
	assert.True(t, bAnnounced, "a third left: the stamp")

	// The page reads the stamp, and the task's version did not move: the announcement is not a write.
	views, _, err := f.svc.ListTasks(t.Context(), worker, f.slug, TaskFilter{})
	require.NoError(t, err)
	for _, v := range views {
		switch v.Path {
		case taskPathA:
			require.NotNil(t, v.Lease)
			assert.False(t, v.Lease.Warned)
		case taskPathB:
			require.NotNil(t, v.Lease)
			assert.True(t, v.Lease.Warned)
		}
	}
	assert.Equal(t, f.get(t, taskPathB).Status, "in_progress")

	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, leaseSoonRows(t, f.repo), "once: the pass again writes no second row")

	_, err = f.svc.RenewTask(t.Context(), worker, f.slug, taskPathB)
	require.NoError(t, err)
	_, bAnnounced = announcedOf(t, f, taskPathB)
	assert.False(t, bAnnounced, "a renewal clears the stamp")
	f.leaseAt(t, taskPathB, length, 0.3)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, leaseSoonRows(t, f.repo), "a renewed lease earns its own third")

	_, err = f.svc.ReleaseTask(t.Context(), worker, f.slug, taskPathA)
	require.NoError(t, err)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 2, leaseSoonRows(t, f.repo), "a released task has no lease to announce")
	has, _ := announcedOf(t, f, taskPathA)
	assert.False(t, has, "the release took the lease, its stamp with it")
}

// The announcement is posted as any change is: the feed's row — seven keys, the kind in the header — to the token
// whose webhook stands and may read the bundle, and to none that may not. Nothing of the task travels.
func TestLeaseSoonIsPostedToAWebhook(t *testing.T) {
	f := newServiceFixture(t)
	rec := newReceiver(t, nil)
	f.svc.webhookClient = rec.srv.Client() // the seam: the loopback of this test's receiver alone
	clock := time.Unix(1_800_000_000, 0).UTC()
	f.svc.now = func() time.Time { return clock }
	hooked := token(t, f.svc, store.ScopeRead)
	_, err := f.repo.SetTokenWebhook(t.Context(), hooked.ID, rec.srv.URL, fixtureWebhookSecret(), nil)
	require.NoError(t, err)
	other := newReceiver(t, nil)
	worker := token(t, f.svc, store.ScopeWrite)
	// A bundle the task's is not: the token restricted to it may not read the task, and is posted nothing of it.
	_, _, err = f.svc.PutConcept(t.Context(), worker, "elsewhere", "notes/there", "---\ntype: Note\n---\n# There\n\nA note elsewhere.\n")
	require.NoError(t, err)
	_, stranger, err := f.svc.tokens.CreateToken(t.Context(), "agent", "hooked-stranger", []string{store.ScopeRead}, []string{"elsewhere"})
	require.NoError(t, err)
	_, err = f.repo.SetTokenWebhook(t.Context(), stranger.ID, other.srv.URL, fixtureWebhookSecret(), nil)
	require.NoError(t, err)
	_, err = f.svc.WebhookPass(t.Context()) // both cursors placed at the head
	require.NoError(t, err)

	_, err = f.svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: taskPathA, Title: "a task no webhook carries the title of"})
	require.NoError(t, err)
	claimed, err := f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathA, "")
	require.NoError(t, err)
	// The claim's row is the first post: the announcement follows it.
	_, err = f.svc.WebhookPass(t.Context())
	require.NoError(t, err)
	f.leaseAt(t, taskPathA, claimed.LeaseExpiresAt.Sub(claimed.ClaimedAt), 0.3)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)

	st, err := f.svc.WebhookPass(t.Context())
	require.NoError(t, err)
	require.Equal(t, WebhookPassStats{Tokens: 2, Posted: 1}, st, "posted once: to the token that may read the bundle")
	require.Zero(t, other.count(), "the stranger's receiver was posted nothing")

	posts := 0
	for i := range rec.count() {
		p := rec.at(i)
		if p.event != store.ActionTaskLeaseSoon {
			continue
		}
		posts++
		body := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(p.body), &body))
		assert.Equal(t, f.slug, body["bundle"])
		assert.Equal(t, taskPathA, body["path"])
		assert.Equal(t, store.ActionTaskLeaseSoon, body["kind"])
		assert.NotContains(t, p.body, "the title of")
		assert.ElementsMatch(t, []string{"cursor", "at", "kind", "actor", "bundle", "path", "version"}, bodyKeys(body), "the payload's shape: seven keys")
	}
	assert.Equal(t, 1, posts, "one post of the announcement")
	require.Equal(t, 3, rec.count(), "the creation, the claim and the announcement, in order")
	require.Equal(t, store.ActionTaskLeaseSoon, rec.at(2).event)
}

// leaseSince moves taskPathA's lease as the clock left it: claimedAgo is the time since the claim, untilIn what
// stands of the lease — a renewal moves its end and keeps its start — and the server's clock reads the rest.
func (f serviceFixture) leaseSince(t *testing.T, claimedAgo, untilIn time.Duration) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(),
		`UPDATE concepts SET lease_claimed_at = now() - $2::double precision * interval '1 second',
			lease_until = now() + $3::double precision * interval '1 second' WHERE key = $1`,
		f.slug+"/"+taskPathA, claimedAgo.Seconds(), untilIn.Seconds())
	require.NoError(t, err)
}

// leaseSoonDetail is what the feed's row of a task's announcement says of the lease: the third it crossed and the
// seconds that stood.
func leaseSoonDetail(t *testing.T, f serviceFixture, conceptPath string) (third, left int64) {
	t.Helper()
	row := auditOf(auditEntries(t, f.repo), store.ActionTaskLeaseSoon, conceptPath)
	require.NotNil(t, row, "the announcement's row")
	var detail struct {
		Third int64 `json:"third"`
		Left  int64 `json:"seconds_left"`
	}
	require.NoError(t, json.Unmarshal(row.Detail, &detail))
	return detail.Third, detail.Left
}

// The third is of the lease's length — the setting's — never of the time since the claim. A lease of 900 s claimed
// a thousand seconds ago and renewed four hundred seconds ago has five hundred left: more than its own third, though
// a third of the time since the claim, and the janitor announces nothing. Inside the renewed lease's own third it is
// announced once, and the row names the third it crossed: three hundred, not five hundred.
func TestLeaseSoonIsAnnouncedByTheLeasesLength(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 900 * time.Second})
	worker := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathA, "")
	require.NoError(t, err)
	_, err = f.svc.RenewTask(t.Context(), worker, f.slug, taskPathA)
	require.NoError(t, err)

	f.leaseSince(t, 1000*time.Second, 500*time.Second)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, leaseSoonRows(t, f.repo), "five hundred left: the time since the claim is not the length")
	_, announced := announcedOf(t, f, taskPathA)
	assert.False(t, announced, "no stamp")

	f.leaseSince(t, 1000*time.Second, 290*time.Second)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, leaseSoonRows(t, f.repo), "inside the renewed lease's own third")
	_, announced = announcedOf(t, f, taskPathA)
	assert.True(t, announced, "the stamp")
	third, left := leaseSoonDetail(t, f, taskPathA)
	assert.Equal(t, int64(300), third, "a third of the setting, not of the time since the claim")
	assert.LessOrEqual(t, left, int64(290))
}

// A lease made under a shorter setting — the process restarted with a longer one — is not announced before its own
// last third: never renewed, its row shows its length exactly, and the third the service passes is capped by it.
// Inside its own third it is announced, and the row's third is its own.
func TestLeaseSoonOfALeaseMadeUnderAShorterSetting(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 900 * time.Second})
	worker := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathA, "")
	require.NoError(t, err)

	// A lease of 300 s claimed a hundred seconds ago: two hundred stand, its own third is a hundred, and two
	// hundred is inside the third of the setting in force — and not inside the lease's.
	f.leaseSince(t, 100*time.Second, 200*time.Second)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Zero(t, leaseSoonRows(t, f.repo), "not before the lease's own last third")

	// The same lease, two hundred and fifty seconds after its claim: fifty stand.
	f.leaseSince(t, 250*time.Second, 50*time.Second)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, leaseSoonRows(t, f.repo), "inside its own third")
	third, _ := leaseSoonDetail(t, f, taskPathA)
	assert.Equal(t, int64(100), third, "the lease's own third, not the setting's")
}

// The page's clock is the server's, never the process's: a process whose clock led the server's by more than the
// third would read every lease as outside its window and announce nothing. The service's clock — the seam a test
// sets — leads the server's, the host's here, by a third and a second; the lease stands on the server's clock and
// is announced inside its third.
func TestLeaseSoonIsJudgedByTheServersClock(t *testing.T) {
	f := newServiceFixtureIn(t, "kb", Config{TaskLease: 900 * time.Second})
	f.svc.now = func() time.Time { return time.Now().Add(300*time.Second + time.Second) }
	worker := token(t, f.svc, store.ScopeWrite)
	_, err := f.svc.TaskCreate(t.Context(), worker, f.slug, TaskInput{Path: taskPathA, Title: "a"})
	require.NoError(t, err)
	_, err = f.svc.ClaimTask(t.Context(), worker, f.slug, taskPathA, "")
	require.NoError(t, err)

	// Two hundred and fifty seconds stand of nine hundred: inside the third.
	f.leaseSince(t, 650*time.Second, 250*time.Second)
	_, err = f.svc.ReleaseExpiredTasks(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, leaseSoonRows(t, f.repo), "announced on the server's clock")
	_, announced := announcedOf(t, f, taskPathA)
	assert.True(t, announced, "the stamp")
}
