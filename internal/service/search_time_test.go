package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A created range's bound is read as memory_changes reads since_time, or as
// a full date — its midnight UTC; anything else is refused.
func TestParseTimeBound(t *testing.T) {
	zone := time.FixedZone("+03", 3*3600)
	for _, tc := range []struct {
		in   string
		want time.Time
	}{
		{"2026-01-02T15:04:05+03:00", time.Date(2026, 1, 2, 15, 4, 5, 0, zone)},
		{"2026-01-02T15:04:05Z", time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)},
		{"2026-01-02T15:04:05.5+03:00", time.Date(2026, 1, 2, 15, 4, 5, 5e8, zone)},
		{"2026-11-01", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
	} {
		got, err := ParseTimeBound(tc.in)
		require.NoError(t, err, tc.in)
		assert.True(t, tc.want.Equal(got), "%s: %s, want %s", tc.in, got, tc.want)
	}
	for _, in := range []string{"", "2026-01-02T15:04:05", "yesterday", "2026-13-01", "01/02/2026", "2026-11-01T25:00:00Z", "2026-11",
		"0001-01-01T00:00:00Z", "0001-01-01"} { // the zero time is the filter's open side: never a bound
		_, err := ParseTimeBound(in)
		require.ErrorIs(t, err, ErrInvalidTime, "%q", in)
	}
}
