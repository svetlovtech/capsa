package eval

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The sums of a session: the bytes of every answer, their sum, the turns and the tokens — the estimates in
// whole tokens, up: 36 bytes are ten tokens of English and seventeen of Russian. No server: the calls are
// the fixture's.
func sessionFixture() *SessionProfile {
	p := &SessionProfile{Profile: ProfileReader, Slug: "smoke", Calls: []SessionCall{
		{Tool: "memory_whoami", Call: `{}`, Status: "ok", Bytes: 247},
		{Tool: "memory_search", Call: `{"bundle":"smoke","query":"harbor"}`, Status: "ok", Bytes: 3600},
		{Tool: "memory_get", Call: `{"bundle":"smoke","items":[{"path":"concepts/deploys"}]}`, Status: "ok", Bytes: 2200},
	}}
	p.Sum()
	return p
}

func TestSessionSum(t *testing.T) {
	p := sessionFixture()
	assert.Equal(t, 6047, p.Bytes)
	assert.Equal(t, 3, p.Turns)
	assert.Equal(t, SessionTokens{English: 1680, Russian: 2749}, p.Tokens)
	assert.Equal(t, SessionNote, p.Note)
	// The estimates are the bytes over the token's, in whole tokens up.
	for _, tc := range []struct{ size, en, ru int }{{0, 0, 0}, {1, 1, 1}, {36, 10, 17}, {359, 100, 164}, {360, 100, 164}, {361, 101, 165}, {2200, 612, 1000}} {
		assert.Equal(t, tc.en, TokensEnglish(tc.size), "english tokens of %d bytes", tc.size)
		assert.Equal(t, tc.ru, TokensRussian(tc.size), "russian tokens of %d bytes", tc.size)
		if tc.size > 0 {
			assert.InDelta(t, tc.size, float64(tc.en)*3.6, 3.6, "the estimate stays within a token of 3.6 bytes a token")
			assert.True(t, math.Abs(float64(tc.size)-float64(tc.ru)*2.2) < 2.2+1e-9, "the estimate stays within a token of 2.2 bytes a token")
		}
	}
	// A sum is made again from the calls as they stand.
	p.Calls = append(p.Calls, SessionCall{Tool: "memory_list", Call: `{"bundle":"smoke"}`, Status: "ok", Bytes: 1400})
	p.Sum()
	assert.Equal(t, 7447, p.Bytes)
	assert.Equal(t, 4, p.Turns)
}

func TestParseProfile(t *testing.T) {
	for _, name := range []string{ProfileReader, ProfileCurator} {
		got, err := ParseProfile(name)
		require.NoError(t, err)
		assert.Equal(t, name, got)
	}
	_, err := ParseProfile("writer")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reader or curator")
}

// The compare: a tenth passes and one byte beyond it is a growth; a lighter session passes; the deltas are
// named in bytes and in per cent, the calls two by two; two documents of another profile, of another
// bundle or with another sequence are not comparable — the first difference is named.
func TestCompareSessions(t *testing.T) {
	before := sessionFixture()
	at := func(size int) *SessionProfile {
		p := sessionFixture()
		p.Calls[1].Bytes += size - before.Calls[1].Bytes
		p.Sum()
		return p
	}
	tenth := before.Bytes * SessionGrowthPerCent / 100
	pass, err := CompareSessions(before, at(before.Calls[1].Bytes+tenth))
	require.NoError(t, err)
	assert.False(t, pass.Growth, "a tenth passes")
	assert.Equal(t, SessionDelta{Before: 6047, After: 6651, Delta: 604, PerCent: 10}, pass.Bytes)
	assert.Equal(t, 3, len(pass.Calls))
	assert.Equal(t, SessionCallDelta{Tool: "memory_search", Call: `{"bundle":"smoke","query":"harbor"}`, Before: 3600, After: 4204, Delta: 604, PerCent: 17}, pass.Calls[1])
	assert.Contains(t, pass.Text(), "ok: the session's bytes grew by at most 10 per cent")

	over, err := CompareSessions(before, at(before.Calls[1].Bytes+tenth+1))
	require.NoError(t, err)
	assert.True(t, over.Growth, "one byte beyond a tenth is a growth")
	assert.Contains(t, over.Text(), "REGRESSED: the session's bytes grew by more than 10 per cent")

	lighter, err := CompareSessions(before, at(1800))
	require.NoError(t, err)
	assert.False(t, lighter.Growth)
	assert.Negative(t, lighter.Bytes.Delta)
	assert.Equal(t, -30, lighter.Bytes.PerCent)
	assert.Contains(t, lighter.Text(), "memory_search {\"bundle\":\"smoke\",\"query\":\"harbor\"}: 3600 -> 1800 (-1800, -50%)")
	assert.Equal(t, SessionDelta{Before: 3, After: 3}, lighter.Turns, "the sequence is the same: as many turns")

	// A nought before grows on any byte, and not on none.
	empty := sessionFixture()
	for i := range empty.Calls {
		empty.Calls[i].Bytes = 0
	}
	empty.Sum()
	none, err := CompareSessions(empty, empty)
	require.NoError(t, err)
	assert.False(t, none.Growth)
	one, err := CompareSessions(empty, sessionFixture())
	require.NoError(t, err)
	assert.True(t, one.Growth)
	assert.Equal(t, 0, one.Bytes.PerCent, "no per cent of a nought")

	// Not comparable: the profile, the bundle, the count of calls, a call's text.
	other := sessionFixture()
	other.Profile = ProfileCurator
	_, err = CompareSessions(before, other)
	require.ErrorIs(t, err, ErrSessionNotComparable)
	assert.Contains(t, err.Error(), "reader and curator")
	other = sessionFixture()
	other.Slug = "ops"
	_, err = CompareSessions(before, other)
	require.ErrorIs(t, err, ErrSessionNotComparable)
	assert.Contains(t, err.Error(), "the bundles smoke and ops")
	other = sessionFixture()
	other.Calls = other.Calls[:2]
	_, err = CompareSessions(before, other)
	require.ErrorIs(t, err, ErrSessionNotComparable)
	assert.Contains(t, err.Error(), "3 calls and 2")
	other = sessionFixture()
	other.Calls[2].Call = `{"bundle":"smoke","items":[{"path":"concepts/other"}]}`
	_, err = CompareSessions(before, other)
	require.ErrorIs(t, err, ErrSessionNotComparable)
	assert.Contains(t, err.Error(), "call 3 is memory_get")
	other = sessionFixture()
	other.Calls[0].Tool = "memory_health"
	_, err = CompareSessions(before, other)
	require.ErrorIs(t, err, ErrSessionNotComparable)
	assert.True(t, errors.Is(err, ErrSessionNotComparable))

	// The journal's notes are the stand's, not the build's: two curator's documents are not set against each
	// other when a claim carried notes — another number, or the same: a claim reads the journal's head, its
	// newest notes as many as fit, so two journals that fill it answer the same number of other notes, whose
	// bytes differ. Two claims over an empty journal each are.
	curator := func(notes, bytes int) *SessionProfile {
		p := sessionFixture()
		p.Profile = ProfileCurator
		p.Calls = append(p.Calls, SessionCall{Tool: "task_claim", Call: `{"bundle":"smoke","path":"tasks/eval-session-price"}`, Status: SessionOK, Bytes: bytes, Notes: notes})
		p.Sum()
		return p
	}
	_, err = CompareSessions(curator(0, 900), curator(1, 1000))
	require.ErrorIs(t, err, ErrSessionNotComparable)
	assert.Contains(t, err.Error(), "call 4 task_claim carried 0 notes of the task's journal and 1")
	for _, pair := range [][2]int{{1, 1}, {0, 10}, {10, 0}, {10, 10}} {
		_, err = CompareSessions(curator(pair[0], 1540), curator(pair[1], 1560))
		require.ErrorIs(t, err, ErrSessionNotComparable, "%d notes and %d: never a growth of the notes", pair[0], pair[1])
		assert.Contains(t, err.Error(), "measured on a database each", "%d notes and %d", pair[0], pair[1])
	}
	same, err := CompareSessions(curator(0, 900), curator(0, 900))
	require.NoError(t, err, "two claims over an empty journal each")
	assert.False(t, same.Growth)
}

// A document the command did not write is refused by the compare: no profile or one it does not know, no
// bundle, no call — as `{}` and `null` read — for two empty ones would stand as matching and say that
// nothing grew.
func TestCompareSessionsRefusesADocumentTheCommandDidNotWrite(t *testing.T) {
	for name, blank := range map[string]func(p *SessionProfile){
		"no profile":     func(p *SessionProfile) { p.Profile = "" },
		"unknown":        func(p *SessionProfile) { p.Profile = "editor" },
		"no bundle":      func(p *SessionProfile) { p.Slug = " " },
		"no call":        func(p *SessionProfile) { p.Calls = nil },
		"empty and null": func(p *SessionProfile) { *p = SessionProfile{} },
	} {
		p := sessionFixture()
		blank(p)
		require.ErrorIs(t, p.CheckDocument(), ErrSessionNotADocument, name)
		_, err := CompareSessions(p, p)
		require.ErrorIs(t, err, ErrSessionNotADocument, name)
		assert.Contains(t, err.Error(), "the document before", name)
		_, err = CompareSessions(sessionFixture(), p)
		require.ErrorIs(t, err, ErrSessionNotADocument, name)
		assert.Contains(t, err.Error(), "the document after", name)
	}
	assert.NoError(t, sessionFixture().CheckDocument())
}

// sessionFake is the profile's caller: every call answers its text, in error or not.
type sessionFake map[string]struct {
	text   string
	failed bool
}

func (f sessionFake) Call(_ context.Context, tool string, _ map[string]any) (text string, failed bool, err error) {
	a := f[tool]
	return a.text, a.failed, nil
}

// A run whose listing and search answer in error ends in ErrSessionCallFailed with its document — the
// three lines, each naming its error — never in the error of a bundle with no concept to read; that one
// is for a bundle whose calls answered and named nothing.
func TestRunSessionKeepsTheCallsThatFailed(t *testing.T) {
	o := &SessionOptions{Profile: ProfileReader, Slug: "smoke"}
	refused := sessionFake{
		"memory_whoami": {text: `{"bundles":["smoke"]}`},
		"memory_list":   {text: `the bundle smoke is not stored here`, failed: true},
		"memory_search": {text: `no provider: the words did not answer`, failed: true},
	}
	p, err := RunSession(t.Context(), refused, o, time.Unix(0, 0))
	require.ErrorIs(t, err, ErrSessionCallFailed)
	require.NotNil(t, p, "the document of the calls that failed is answered")
	assert.Equal(t, []string{"memory_whoami", "memory_list", "memory_search"}, tools(p.Calls))
	assert.Equal(t, SessionOK, p.Calls[0].Status)
	assert.Equal(t, "the bundle smoke is not stored here", p.Calls[1].Status)
	assert.Equal(t, "no provider: the words did not answer", p.Calls[2].Status)
	assert.Equal(t, 3, p.Turns)
	assert.Equal(t, p.Calls[0].Bytes+p.Calls[1].Bytes+p.Calls[2].Bytes, p.Bytes)

	empty := sessionFake{
		"memory_whoami": {text: `{"bundles":["smoke"]}`},
		"memory_list":   {text: `{"concepts":[]}`},
		"memory_search": {text: `{"mode":"word","hits":[]}`},
	}
	p, err = RunSession(t.Context(), empty, o, time.Unix(0, 0))
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrSessionCallFailed)
	assert.Contains(t, err.Error(), "the bundle smoke has no concept to read")
	assert.Nil(t, p)
}

// A curator's run records on its claim's line how many notes of the task's journal the answer carried: one
// over the note a run left behind, none over an empty journal — and the line of none is as it was, with no
// notes named. The other lines carry none.
func TestRunSessionRecordsTheClaimsNotes(t *testing.T) {
	caller := func(claim string) sessionFake {
		return sessionFake{
			"memory_whoami": {text: `{"bundles":["smoke"]}`},
			"memory_list":   {text: `{"concepts":[{"path":"concepts/deploys"}]}`},
			"memory_search": {text: `{"mode":"word","hits":[{"path":"concepts/deploys"}]}`},
			"memory_get":    {text: `{}`},
			"task_claim":    {text: claim},
			"task_note":     {text: `{}`},
			"task_update":   {text: `{}`},
		}
	}
	o := &SessionOptions{Profile: ProfileCurator, Slug: "smoke"}
	p, err := RunSession(t.Context(), caller(`{"task":{"path":"tasks/eval-session-price","status":"in_progress","version":3,"notes":[{"id":7,"text":"measured"}]}}`), o, time.Unix(0, 0))
	require.NoError(t, err)
	require.Len(t, p.Calls, 7)
	assert.Equal(t, 1, p.Calls[4].Notes, "the claim carried the note a run left behind")
	assert.Equal(t, "task_claim", p.Calls[4].Tool)

	p, err = RunSession(t.Context(), caller(`{"task":{"path":"tasks/eval-session-price","status":"in_progress","version":1}}`), o, time.Unix(0, 0))
	require.NoError(t, err)
	for _, call := range p.Calls {
		assert.Zero(t, call.Notes, call.Tool)
	}
	raw, err := json.Marshal(p.Calls[4])
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "notes", "a claim over an empty journal names none")
}

// tools is the names of the calls, in their order.
func tools(calls []SessionCall) []string {
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		names = append(names, call.Tool)
	}
	return names
}
