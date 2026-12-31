package eval

import (
	"errors"
	"math"
	"testing"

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
}
