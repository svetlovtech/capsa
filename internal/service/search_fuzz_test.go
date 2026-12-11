package service

import (
	"errors"
	"testing"
)

// FuzzParseTimeBound is the text of a created range's bound as a client wrote it (created_after,
// created_before and their updated twins take it): an RFC 3339 stamp with its offset, or a full
// date at its midnight UTC. What the parser promises on any input: no panic, a success that is
// never the zero time — the zero is a filter's open side, never a bound — and a refusal that is
// ErrInvalidTime.
func FuzzParseTimeBound(f *testing.F) {
	for _, seed := range []string{
		"2026-01-02T15:04:05+03:00",
		"2026-01-02T15:04:05Z",
		"2026-01-02T15:04:05.5+03:00",
		"2026-01-02T15:04:05.123456789-08:00",
		"2026-11-01",
		"2024-02-29",           // a leap day
		"2026-01-02T15:04:05",  // no offset: refused
		"2026-11",              // a month alone: refused
		"0001-01-01T00:00:00Z", // the zero time: refused
		"0001-01-01",           // its date: refused
		"",                     // empty: refused
		"yesterday",
		"01/02/2026",
		"2026-13-01",
		"2026-11-01T25:00:00Z",
		"2023-02-29",
		" 2026-01-02 ", // no trimming: refused
		"2026-01-02T15:04:05+99:00",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		at, err := ParseTimeBound(s)
		if err == nil {
			if at.IsZero() {
				t.Fatalf("ParseTimeBound(%q) answered the zero time: a filter's open side, never a bound", s)
			}
			return
		}
		if !errors.Is(err, ErrInvalidTime) {
			t.Fatalf("ParseTimeBound(%q) refused with %v, not ErrInvalidTime", s, err)
		}
	})
}
