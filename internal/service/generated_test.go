package service

// The generation stamp's second rule: the stamp is the later of the current
// second and one second after the latest verification's second, so a change
// in a verification's own second leaves the verification before the stamp —
// the badge drops where a whole-second stamp of that second kept it standing.

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

func TestNewStamp(t *testing.T) {
	at := func(s int64, nsec int) time.Time {
		return time.Date(2026, 12, 20, 12, 0, int(s), nsec, time.UTC)
	}
	ver := func(s int64, nsec int) okf.Event {
		return okf.Event{By: "human:bob", At: at(s, nsec), HasAt: true}
	}
	cases := map[string]struct {
		now    time.Time
		events []okf.Event
		want   string
	}{
		"the change in the verification's second": {
			now:    at(0, 900000000),
			events: []okf.Event{ver(0, 500000000)},
			want:   "2026-12-20T12:00:01Z",
		},
		"a verification of an earlier second": {
			now:    at(5, 200000000),
			events: []okf.Event{ver(0, 500000000)},
			want:   "2026-12-20T12:00:05Z",
		},
		"no verification": {
			now:  at(3, 700000000),
			want: "2026-12-20T12:00:03Z",
		},
		"the latest of several, not the last written": {
			now:    at(0, 900000000),
			events: []okf.Event{ver(0, 500000000), ver(0, 200000000)},
			want:   "2026-12-20T12:00:01Z",
		},
		"an event without at is not read": {
			now:    at(0, 900000000),
			events: []okf.Event{{By: "human:bob"}, ver(0, 500000000)},
			want:   "2026-12-20T12:00:01Z",
		},
		"only an event without at": {
			now:    at(0, 900000000),
			events: []okf.Event{{By: "human:bob"}},
			want:   "2026-12-20T12:00:00Z",
		},
		"an offset is read as its instant": {
			now: at(0, 900000000),
			events: []okf.Event{{
				By: "human:bob", HasAt: true,
				At: time.Date(2026, 12, 20, 14, 0, 0, 500000000, time.FixedZone("+offset", 2*3600)),
			}},
			want: "2026-12-20T12:00:01Z",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, newStamp(tc.now, tc.events))
		})
	}
}

// The second rule over the server, on every path that stamps: an edit, a
// task's outcome and an admin's put of a changed body. Each seeds a concept a
// person verified in the current second, makes capsa change it, and the badge
// must drop — the stamp stands one second past the verification's second.
func TestGenerationStampDropsTheBadgeInTheVerificationSecond(t *testing.T) {
	svc, writer, _, f := newEditor(t)
	admin := token(t, svc, store.ScopeWrite, store.ScopeAdmin) // a verified file is an admin's to store
	anHourAgo := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	verifiedNow := time.Now().UTC().Format(time.RFC3339Nano)
	verifiedAt, err := time.Parse(time.RFC3339Nano, verifiedNow)
	require.NoError(t, err)

	tests := map[string]struct {
		path   string
		seed   string
		change func(t *testing.T)
	}{
		"an edit in the verification's second": {
			path: "reviewed",
			seed: fmt.Sprintf(`---
type: Playbook
title: Reviewed
description: Read by a person
generated:
  by: human:alice
  at: %s
verified:
  - { by: human:bob, at: %s }
---
# Reviewed

Old text.
`, anHourAgo, verifiedNow),
			change: func(t *testing.T) {
				t.Helper()
				_, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "reviewed", &Edit{Section: "Reviewed", Content: "New text."})
				require.NoError(t, err)
				assert.True(t, changed)
			},
		},
		"a task's outcome in the verification's second": {
			path: "tasks/stamped",
			seed: fmt.Sprintf(`---
type: Task
status: open
title: Stamped
description: A task a person read
generated:
  by: human:alice
  at: %s
verified:
  - { by: human:bob, at: %s }
---
# Stamped

Do the work.
`, anHourAgo, verifiedNow),
			change: func(t *testing.T) {
				t.Helper()
				_, err := svc.ClaimTask(t.Context(), writer, f.slug, "tasks/stamped", "")
				require.NoError(t, err)
				_, err = svc.FailTask(t.Context(), writer, f.slug, "tasks/stamped", "the work did not hold")
				require.NoError(t, err)
			},
		},
		"an admin's put in the verification's second": {
			path: "published",
			seed: fmt.Sprintf(`---
type: Playbook
title: Published
description: Read by a person
generated:
  by: human:alice
  at: %s
verified:
  - { by: human:bob, at: %s }
---
# Published

Old text.
`, anHourAgo, anHourAgo),
			change: func(t *testing.T) {
				t.Helper()
				// The body changes and a fresh verification shares its second;
				// generated.at does not move, so capsa authors the generation.
				changed := fmt.Sprintf(`---
type: Playbook
title: Published
description: Read by a person
generated:
  by: human:alice
  at: %s
verified:
  - { by: human:bob, at: %s }
  - { by: human:carol, at: %s }
---
# Published

New text.
`, anHourAgo, anHourAgo, verifiedNow)
				v, _, err := svc.PutConcept(t.Context(), admin, f.slug, "published", changed)
				require.NoError(t, err)
				assert.True(t, v.Changed)
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := svc.PutConcept(t.Context(), admin, f.slug, tc.path, tc.seed)
			require.NoError(t, err)
			assert.Equal(t, okf.TrustHumanReviewed, mustGet(t, svc, writer, f.slug, tc.path).TrustTier, "the seed is a person's word")

			tc.change(t)

			v := mustGet(t, svc, writer, f.slug, tc.path)
			assert.Equal(t, okf.TrustUnverified, v.TrustTier, "a verification of the change's own second is no longer current")
			c, err := okf.ParseConcept(tc.path, "", []byte(v.Content))
			require.NoError(t, err)
			require.NotNil(t, c.Generated)
			require.True(t, c.Generated.HasAt)
			assert.True(t, c.Generated.At.After(verifiedAt), "the stamp stands one second past the verification's second")
			assert.Equal(t, okf.TrustUnverified, c.TrustTier())
		})
	}

	// An unchanged retry renews nothing: the identical edit is a no-op, and the
	// stamp it wrote stands as it was.
	const retrySeed = `---
type: Playbook
title: Retry
description: Read by a person
generated:
  by: human:alice
  at: 2026-01-01T00:00:00Z
verified:
  - { by: human:bob, at: %s }
---
# Retry

Old text.
`
	seed := fmt.Sprintf(retrySeed, verifiedNow)
	_, _, err = svc.PutConcept(t.Context(), admin, f.slug, "retry", seed)
	require.NoError(t, err)
	v, changed, err := svc.EditConcept(t.Context(), writer, f.slug, "retry", &Edit{Section: "Retry", Content: "New text."})
	require.NoError(t, err)
	require.True(t, changed)
	stamped, err := okf.ParseConcept("retry", "", []byte(v.Content))
	require.NoError(t, err)
	v, changed, err = svc.EditConcept(t.Context(), writer, f.slug, "retry", &Edit{Section: "Retry", Content: "New text."})
	require.NoError(t, err)
	assert.False(t, changed, "an identical edit renews nothing")
	again, err := okf.ParseConcept("retry", "", []byte(v.Content))
	require.NoError(t, err)
	assert.Equal(t, stamped.Generated.At, again.Generated.At, "the stamp stands as it was")

	// A verification written after the stamp is current again: the admin puts
	// the file with generated.at declared forward and a person's word past it,
	// and the badge stands.
	next := stamped.Generated.At.Add(time.Minute)
	confirmed := fmt.Sprintf(`---
type: Playbook
title: Retry
description: Read by a person
generated:
  by: human:alice
  at: %s
verified:
  - { by: human:bob, at: %s }
  - { by: human:carol, at: %s }
---
# Retry

New text.
`, next.Format(time.RFC3339), verifiedNow, stamped.Generated.At.Add(2*time.Minute).Format(time.RFC3339))
	v, _, err = svc.PutConcept(t.Context(), admin, f.slug, "retry", confirmed)
	require.NoError(t, err)
	assert.Equal(t, okf.TrustHumanReviewed, v.TrustTier, "a verification after the stamp keeps the version current")
	assert.Equal(t, next.Format(time.RFC3339), mustGeneratedAt(t, v.Content), "the declared generation is kept as it was written")
}

// mustGeneratedAt reads the generated.at a content carries.
func mustGeneratedAt(t *testing.T, content string) string {
	t.Helper()
	c, err := okf.ParseConcept("", "", []byte(content))
	require.NoError(t, err)
	require.NotNil(t, c.Generated)
	require.True(t, c.Generated.HasAt)
	return c.Generated.At.Format(time.RFC3339)
}
