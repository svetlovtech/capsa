package service

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed/embedtest"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The hour a confirmation is written at: a whole second, UTC — and its day, which the event and the renewed
// stale_after are read against.
var confirmNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// confirmEvent is the event a confirmation by "alice" writes at confirmNow.
func confirmEvent() okf.Event {
	return okf.Event{By: "human:alice", At: confirmNow, HasAt: true}
}

// A file is spliced with its verification event and, where it is stale, a stale_after a year ahead: the events the
// key read stand — as a list, a bare mapping or a flow list — and the new one follows; every other line is kept as it
// was, and what the file reads is what it read before, beside the two keys.
func TestConfirmedContent(t *testing.T) {
	cases := []struct {
		name, file, staleAfter string
		stale                  bool
		wantEvents             int
		kept                   []string
	}{
		{name: "no key, not stale", file: "---\ntype: Note\ntitle: T\n---\nbody\n", wantEvents: 1, kept: []string{"type: Note\ntitle: T\n", "---\nbody\n"}},
		{name: "no key, stale by the caller", file: "---\ntype: Note\ntitle: T\n---\nbody\n", stale: true, wantEvents: 1, staleAfter: "2027-12-20",
			kept: []string{"type: Note\n", "title: T\n", "---\nbody\n"}},
		{name: "a block list", file: "---\ntype: Note\nverified:\n  - by: human:bob\n    at: 2026-11-02T10:00:00Z\ntitle: T\n---\nbody\n", wantEvents: 2,
			kept: []string{"type: Note\n", "title: T\n", "---\nbody\n"}},
		{name: "a bare mapping is one event", file: "---\ntype: Note\nverified:\n  by: human:bob\n  at: 2026-11-02T10:00:00Z\ntitle: T\n---\nbody\n", wantEvents: 2,
			kept: []string{"type: Note\n", "title: T\n", "---\nbody\n"}},
		{name: "a flow list", file: "---\ntype: Note\nverified: [{by: human:bob, at: 2026-11-02T10:00:00Z}]\ntitle: T\n---\nbody\n", wantEvents: 2,
			kept: []string{"type: Note\n", "title: T\n", "---\nbody\n"}},
		{name: "an event without at is kept as it reads", file: "---\ntype: Note\nverified:\n  - by: human:bob\n    note: read aloud\ntitle: T\n---\nbody\n", wantEvents: 1,
			kept: []string{"type: Note\n", "title: T\n", "---\nbody\n", "read aloud\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := confirmedContent(c.file, confirmEvent(), c.stale, confirmNow)
			require.NoError(t, err)
			parsed, err := okf.ParseConcept("notes/x", "notes", []byte(out))
			require.NoError(t, err, "the file reads back")
			require.Len(t, parsed.Verified, c.wantEvents)
			last := parsed.Verified[len(parsed.Verified)-1]
			assert.Equal(t, confirmEvent(), okf.Event{By: last.By, At: last.At.UTC(), HasAt: true}, "the new event is the last one")
			assert.Equal(t, "body\n", parsed.Body, "the body is kept byte for byte")
			for _, kept := range c.kept {
				assert.Contains(t, out, kept)
			}
			if c.staleAfter != "" {
				require.NotNil(t, parsed.StaleAfter)
				assert.Equal(t, c.staleAfter, parsed.StaleAfter.Format(time.DateOnly))
			} else {
				assert.Nil(t, parsed.StaleAfter, "a document not stale keeps its stale_after: none here")
			}
			assert.Equal(t, okf.TrustHumanReviewed, parsed.TrustTier(), "a person's event makes the tier, no generation stamped")
		})
	}
}

// A confirmation calls no model: a concept stored with no provider keeps its chunks pending, and the confirmation
// of it asks the provider — which counts — for nothing. The chunks stay pending for the worker.
func TestConfirmCurrentCallsNoModel(t *testing.T) {
	f := newServiceFixture(t)
	writer := token(t, f.svc, store.ScopeWrite)
	_, _, err := f.svc.PutConcept(t.Context(), writer, f.slug, "notes/long", "---\ntype: Note\n---\n"+sectionBody(strings.Repeat("wordtwo ", 100)))
	require.NoError(t, err)
	counting := &countingProvider{Provider: embedtest.NewFake(store.VectorDim)}
	svc := New(f.repo, counting, slog.New(slog.DiscardHandler), Config{})
	admin := token(t, f.svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	before, err := f.repo.CountPendingChunks(t.Context(), "", svc.chunkIdentity())
	require.NoError(t, err)
	require.Positive(t, before, "the chunks wait for a provider")

	v, err := svc.ConfirmCurrent(t.Context(), admin, f.slug, "notes/long", "alice")
	require.NoError(t, err)
	assert.True(t, v.Changed)
	assert.Empty(t, counting.calls, "no call to the provider")
	after, err := f.repo.CountPendingChunks(t.Context(), "", svc.chunkIdentity())
	require.NoError(t, err)
	assert.Equal(t, before, after, "the chunks stay pending for the worker")
}

// The event's instant never predates the generation it verifies: a stamp a second ahead of the clock puts the
// event one second after it, and the tier reads the concept verified; a stamp behind the clock, no stamp at all
// and a file that does not read leave the clock's second.
func TestVerificationAt(t *testing.T) {
	const file = "---\ntype: Note\ngenerated: { by: capsa/agent, at: %s }\n---\nbody\n"
	ahead := confirmNow.Add(time.Second).Format(time.RFC3339)
	at := verificationAt(confirmNow, fmt.Sprintf(file, ahead), "notes")
	assert.Equal(t, confirmNow.Add(2*time.Second), at, "one second after the stamp")
	out, err := confirmedContent(fmt.Sprintf(file, ahead), okf.Event{By: "human:alice", At: at, HasAt: true}, false, confirmNow)
	require.NoError(t, err)
	assert.Equal(t, okf.TrustHumanReviewed, parseOf(t, out).TrustTier(), "the event verifies a generation ahead of the clock")
	under, err := confirmedContent(fmt.Sprintf(file, ahead), okf.Event{By: "human:alice", At: confirmNow, HasAt: true}, false, confirmNow)
	require.NoError(t, err)
	assert.Equal(t, okf.TrustUnverified, parseOf(t, under).TrustTier(), "the clock's second alone would have left it unverified")
	assert.Equal(t, confirmNow, verificationAt(confirmNow, fmt.Sprintf(file, "2026-12-01T10:00:00Z"), "notes"), "a stamp behind the clock: the clock")
	assert.Equal(t, confirmNow, verificationAt(confirmNow, "---\ntype: Note\n---\nbody\n", "notes"), "no stamp: the clock")
	assert.Equal(t, confirmNow, verificationAt(confirmNow, "not a file", "notes"), "a file that does not read: the clock")
}

// A stale_after in the file is renewed where the caller says the document is stale, and kept where not.
func TestConfirmedContentStaleAfter(t *testing.T) {
	const file = "---\ntype: Note\nstale_after: 2020-01-01\ntitle: T\n---\nbody\n"
	kept, err := confirmedContent(file, confirmEvent(), false, confirmNow)
	require.NoError(t, err)
	assert.Contains(t, kept, "stale_after: 2020-01-01\n", "not stale by the caller: as written")

	renewed, err := confirmedContent(file, confirmEvent(), true, confirmNow)
	require.NoError(t, err)
	assert.Contains(t, renewed, "stale_after: 2027-12-20\n")
	assert.NotContains(t, renewed, "2020-01-01")

	malformed, err := confirmedContent("---\ntype: Note\nstale_after: soon\ntitle: T\n---\nbody\n", confirmEvent(), true, confirmNow)
	require.NoError(t, err)
	assert.Contains(t, malformed, "stale_after: 2027-12-20\n", "a value that could not be read is renewed")

	// A block sequence is renewed whole: its items go with the key's line, and the event follows the keys.
	sequence, err := confirmedContent("---\ntype: Note\nstale_after:\n  - 2020-01-01\ntitle: T\n---\nbody\n", confirmEvent(), true, confirmNow)
	require.NoError(t, err)
	assert.Equal(t, "---\ntype: Note\nstale_after: 2027-12-20\ntitle: T\nverified:\n  - by: human:alice\n    at: 2026-12-20T10:00:00Z\n---\nbody\n", sequence,
		"the key's new line stands alone: no item line under it, no old date")
	sequenceCRLF, err := confirmedContent("---\r\ntype: Note\r\nstale_after:\r\n  - 2020-01-01\r\ntitle: T\r\n---\r\nbody\r\n", confirmEvent(), true, confirmNow)
	require.NoError(t, err)
	assert.Equal(t, "---\r\ntype: Note\r\nstale_after: 2027-12-20\r\ntitle: T\r\nverified:\r\n  - by: human:alice\r\n    at: 2026-12-20T10:00:00Z\r\n---\r\nbody\r\n", sequenceCRLF,
		"a CRLF file stays CRLF, the items gone with the key's line")

	crlf, err := confirmedContent("---\r\ntype: Note\r\ntitle: T\r\n---\r\nbody\r\n", confirmEvent(), true, confirmNow)
	require.NoError(t, err)
	assert.Contains(t, crlf, "type: Note\r\nstale_after: 2027-12-20\r\ntitle: T\r\nverified:\r\n  - by: human:alice\r\n    at: 2026-12-20T10:00:00Z\r\n---\r\nbody\r\n",
		"a CRLF file stays CRLF, every line of the splice with it")
}

// A frontmatter the guard cannot keep whole refuses the confirmation, and names the key or the reason — never a text.
// A stale_after the line edit can take — a block sequence, a flow sequence, a key with a comment — is renewed
// (TestConfirmedContentStaleAfter); one it cannot see, the quoted form, is left standing and a second one would not
// read.
func TestConfirmedContentRefused(t *testing.T) {
	cases := []struct{ name, file, reason string }{
		{name: "the key in the quoted form: a second one would not read", file: "---\ntype: Note\n\"verified\": {by: human:bob, at: 2026-11-02T10:00:00Z}\n---\nbody\n", reason: "does not read"},
		{name: "a stale_after in the quoted form: the line edit does not see it, and a second one would not read", file: "---\ntype: Note\n\"stale_after\": 2020-01-01\n---\nbody\n", reason: "read"},
		{name: "no frontmatter", file: "body\n", reason: "not a concept"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := confirmedContent(c.file, confirmEvent(), true, confirmNow)
			require.Error(t, err)
			assert.Empty(t, out)
			assert.Contains(t, strings.ToLower(err.Error()), c.reason)
		})
	}
	_, err := confirmedContent("---\ntype: Note\n\"verified\": [by: human:bob]\n---\nbody\n", confirmEvent(), false, confirmNow)
	require.ErrorIs(t, err, ErrNotVerifiable)
	_, err = confirmedContent("body\n", confirmEvent(), false, confirmNow)
	require.ErrorIs(t, err, ErrInvalidConcept)
}

// The event of this day is told from the file: the same actor and the same day is a no-op, another actor or another
// day is not, and a file that does not parse has none.
func TestVerifiedToday(t *testing.T) {
	const file = "---\ntype: Note\nverified:\n  - by: human:alice\n    at: 2026-12-20T00:00:00Z\n  - by: human:bob\n    at: 2026-12-20T10:00:00Z\n---\nbody\n"
	assert.True(t, verifiedToday(file, "", "human:alice", confirmNow), "the same day, an earlier hour")
	assert.False(t, verifiedToday(file, "", "human:alice", confirmNow.AddDate(0, 0, 1)), "the next day")
	assert.False(t, verifiedToday(file, "", "human:carol", confirmNow), "another actor")
	assert.False(t, verifiedToday("---\ntype: Note\nverified:\n  - by: human:alice\n---\nbody\n", "", "human:alice", confirmNow), "an event without at is none")
	assert.False(t, verifiedToday("body\n", "", "human:alice", confirmNow))
}

// A generation stamped the second before midnight and a clock two seconds behind it: the event lands one second
// after the stamp, on the next day. The retry made to-day finds it — a second after the stamp of to-day — so neither
// a second event nor a conflict; on the next day it stands on the request's day, and the first confirmation is again
// the day's no-op; the noon of the day after is a new event.
func TestVerifiedTodayAcrossMidnight(t *testing.T) {
	const file = "---\ntype: Note\ngenerated: { by: capsa/agent, at: 2026-12-20T23:59:59Z }\n---\nbody\n"
	clock := time.Date(2026, 12, 20, 23, 59, 58, 0, time.UTC)
	out, err := confirmedContent(file, okf.Event{By: "human:alice", At: verificationAt(clock, file, "notes"), HasAt: true}, false, clock)
	require.NoError(t, err)
	assert.Contains(t, out, "at: 2026-12-21T00:00:00Z", "the event lands on the next day")
	assert.True(t, verifiedToday(out, "", "human:alice", clock.Add(time.Second)), "the retry to-day is the day's no-op: a second after to-day's stamp")
	assert.False(t, verifiedToday(out, "", "human:bob", clock.Add(time.Second)), "for another actor it is none")
	assert.True(t, verifiedToday(out, "", "human:alice", clock.Add(12*time.Hour)), "and on the day it landed on it is that day's no-op: it stands on the request's day")
	assert.False(t, verifiedToday(out, "", "human:alice", clock.Add(36*time.Hour)), "the noon of the day after is a new event")

	// The day's first second after a stamp at the day's last: the request is made on the new day, and its event stands
	// at 00:00:00 — the clock's second and the stamp's second after are one — the same event a request made at 23:59:58
	// leaves. The file carries `by` and `at` alone and nothing in it tells the two requests apart: the event is read
	// both ways at once, and the retry on the new day — the stamp is yesterday's — finds it on its own day.
	first := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	again, err := confirmedContent(file, okf.Event{By: "human:alice", At: verificationAt(first, file, "notes"), HasAt: true}, false, first)
	require.NoError(t, err)
	assert.Equal(t, out, again, "the same event as a request made the second before midnight leaves")
	assert.True(t, verifiedToday(again, "", "human:alice", first.Add(time.Second)), "the retry on the new day is the day's no-op: the event stands on the request's day")
	assert.True(t, verifiedToday(again, "", "human:alice", first.Add(12*time.Hour)), "and at that day's noon")
	assert.False(t, verifiedToday(again, "", "human:alice", first.Add(36*time.Hour)), "the noon of the day after is a new event")
	assert.False(t, verifiedToday(again, "", "human:bob", first.Add(time.Second)), "for another actor it is none")
}

// A confirmation on a stable concept: the event names the login and the hour, the version grows by one, the row is
// concept.verify under the token's name, the text under the badge is the same and no generation is stamped — the tier
// is human-reviewed. The same login the same day is a no-op whatever version is named; another login writes again.
func TestConfirmCurrent(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	admin := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	const file = "---\ntype: Note\ntitle: T\nverified:\n  - by: capsa/agent\n    at: 2026-12-10T10:00:00Z\ngenerated: { by: capsa/agent, at: 2026-12-01T10:00:00Z }\n---\nbody\n"
	_, _, err := svc.PutConcept(t.Context(), admin, f.slug, "notes/a", file) // a verified event is an admin's to write
	require.NoError(t, err)
	before := mustGet(t, svc, writer, f.slug, "notes/a")
	assert.Equal(t, okf.TrustMachineConfirmed, before.TrustTier, "the machine's event stands after the badge")
	rows := len(auditEntries(t, repo))

	v, err := svc.ConfirmCurrent(t.Context(), admin, f.slug, "notes/a.md", "alice", ExpectVersion(1))
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	assert.True(t, v.Changed)
	assert.Equal(t, okf.TrustHumanReviewed, v.TrustTier)
	assert.Equal(t, "body\n", textUnderBadge(t, v.Content), "the text under the badge is not changed")
	assert.Contains(t, v.Content, "generated: { by: capsa/agent, at: 2026-12-01T10:00:00Z }", "no generation is stamped")
	parsed := parseOf(t, v.Content)
	require.Len(t, parsed.Verified, 2)
	last := parsed.Verified[1]
	assert.Equal(t, "human:alice", last.By)
	assert.WithinDuration(t, time.Now(), last.At, time.Minute)
	assert.False(t, v.Stale)
	row := mustAudit(t, repo, store.ActionConceptVerify, "notes/a")
	assert.Equal(t, admin.Name, row.Actor)
	assert.Equal(t, "human:alice", mustKey(t, row.Detail, "by"))
	assert.Equal(t, float64(1), mustKey(t, row.Detail, "expected_version"))
	assert.Len(t, auditEntries(t, repo), rows+1, "one row: the write's own")

	// The same login the same day: a no-op, whatever version is named.
	v, err = svc.ConfirmCurrent(t.Context(), admin, f.slug, "notes/a", "alice", ExpectVersion(99))
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	assert.False(t, v.Changed)
	assert.Len(t, auditEntries(t, repo), rows+1, "no second row")
	assert.Len(t, parseOf(t, mustGet(t, svc, writer, f.slug, "notes/a").Content).Verified, 2, "no second event")

	// Another login: a second event, a third version.
	v, err = svc.ConfirmCurrent(t.Context(), admin, f.slug, "notes/a", "dan")
	require.NoError(t, err)
	assert.Equal(t, 3, v.Version)
	assert.Len(t, parseOf(t, v.Content).Verified, 3)

	assert.True(t, slices.Contains(store.ChangeKinds(), store.ActionConceptVerify), "the feed shows a confirmation")
	page, err := svc.Changes(t.Context(), admin, new(int64), f.slug, 100)
	require.NoError(t, err)
	kinds := make([]string, 0, len(page.Changes))
	for _, c := range page.Changes {
		kinds = append(kinds, c.Kind)
	}
	assert.Contains(t, kinds, store.ActionConceptVerify)
}

// A stale document — stale_after passed, or one that could not be read — is renewed for a year; one not stale keeps
// its stale_after as written.
func TestConfirmCurrentStale(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	admin := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	cases := map[string]struct{ staleAfter, want string }{
		"notes/passed":    {staleAfter: "2020-01-01", want: time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)},
		"notes/malformed": {staleAfter: "soon", want: time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)},
		"notes/ahead":     {staleAfter: "2999-01-01", want: "2999-01-01"},
	}
	paths := slices.Sorted(maps.Keys(cases))
	for _, p := range paths {
		_, _, err := svc.PutConcept(t.Context(), writer, f.slug, p, "---\ntype: Note\nstale_after: "+cases[p].staleAfter+"\n---\nbody\n")
		require.NoError(t, err)
	}
	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			v, err := svc.ConfirmCurrent(t.Context(), admin, f.slug, p, "alice")
			require.NoError(t, err)
			require.NotNil(t, v.StaleAfter)
			assert.Equal(t, cases[p].want, v.StaleAfter.Format(time.DateOnly))
			assert.False(t, v.Stale, "current from now")
			assert.Contains(t, v.Content, "stale_after: "+cases[p].want+"\n")
		})
	}
}

// The refusals write nothing: a Task, a token without admin, a restricted token outside its bundles, a version that
// is not the stored one and a 0, a frontmatter the guard cannot keep whole.
func TestConfirmCurrentRefused(t *testing.T) {
	svc, writer, repo, f := newEditor(t)
	admin := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	_, _, err := svc.PutConcept(t.Context(), writer, f.slug, "notes/a", "---\ntype: Note\n---\nbody\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), admin, f.slug, "tasks/t", mergeTaskFile)
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), admin, f.slug, "notes/quoted", "---\ntype: Note\n\"verified\": {by: human:bob, at: 2026-11-02T10:00:00Z}\n---\nbody\n")
	require.NoError(t, err)
	restricted := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	restricted.BundleIDs = []string{f.base(t).ID}
	other := token(t, svc, store.ScopeRead, store.ScopeWrite, store.ScopeAdmin)
	other.BundleIDs = []string{"another-base"}
	rows := len(auditEntries(t, repo))

	cases := []struct {
		name  string
		tok   *store.Token
		path  string
		login string
		opts  []WriteOption
		err   error
	}{
		{name: "a task", tok: admin, path: "tasks/t", login: "alice", err: ErrTaskBody},
		{name: "a token without admin", tok: writer, path: "notes/a", login: "alice", err: ErrForbidden},
		{name: "a restricted token outside its bundles", tok: other, path: "notes/a", login: "alice", err: ErrNoBundle},
		{name: "the version is not the stored one", tok: admin, path: "notes/a", login: "alice", opts: []WriteOption{ExpectVersion(7)}, err: ErrVersionConflict},
		{name: "the version is 0", tok: admin, path: "notes/a", login: "alice", opts: []WriteOption{ExpectVersion(0)}, err: ErrInvalidVersion},
		{name: "the guard cannot keep the frontmatter whole", tok: admin, path: "notes/quoted", login: "alice", err: ErrNotVerifiable},
		{name: "a path that is not there", tok: admin, path: "notes/none", login: "alice", err: store.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := svc.ConfirmCurrent(t.Context(), c.tok, f.slug, c.path, c.login, c.opts...)
			require.ErrorIs(t, err, c.err)
			assert.Nil(t, v)
			assert.Len(t, auditEntries(t, repo), rows, "nothing written")
		})
	}
	for _, p := range []string{"notes/a", "tasks/t", "notes/quoted"} {
		assert.Equal(t, 1, mustGet(t, svc, writer, f.slug, p).Version)
	}

	// A restricted token confirms in its own bundle, and reads a foreign one as unknown.
	v, err := svc.ConfirmCurrent(t.Context(), restricted, f.slug, "notes/a", "alice")
	require.NoError(t, err)
	assert.Equal(t, 2, v.Version)
	_, err = svc.CreateBundle(t.Context(), "admin", "another-slug", "", "")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(t.Context(), admin, "another-slug", "notes/b", "---\ntype: Note\n---\nbody\n")
	require.NoError(t, err)
	_, err = svc.ConfirmCurrent(t.Context(), restricted, "another-slug", "notes/b", "alice")
	require.ErrorIs(t, err, ErrNoBundle)
}

// textUnderBadge is the text under the badge of a file.
func textUnderBadge(t *testing.T, content string) string {
	t.Helper()
	_, body, ok := okf.SplitFrontmatter(content)
	require.True(t, ok)
	return body
}

// parseOf reads a file as a concept, or fails the test.
func parseOf(t *testing.T, content string) *okf.Concept {
	t.Helper()
	c, err := okf.ParseConcept("notes/x", "notes", []byte(content))
	require.NoError(t, err)
	return c
}
