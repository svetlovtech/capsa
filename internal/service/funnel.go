package service

// The funnel: a bundle's consolidation queue counted for the console — what
// waits, by age, and what came out of it, by outcome and by day. The inbox's
// listing cannot count it: a page holds episodes with their text and is cut
// by a byte budget. Identifiers and counters only — a count, an age, a day,
// an outcome's word — and no model is called.

import (
	"context"
	"fmt"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// The funnel's window and its bound.
const (
	DefaultFunnelDays = 30
	MaxFunnelDays     = 366
	MaxFunnelRows     = 100000 // a queue that holds more is counted on its oldest rows, a log on its newest
	funnelDay         = "2006-01-02"
)

// The four age classes of the waiting episodes, in the order the console
// draws them: under a day, a day to a week, a week to a month, over a month.
// An episode is of the first class its age is under; the last takes every
// age.
var funnelAges = []struct {
	Age   string
	Under time.Duration
}{
	{"under_a_day", 24 * time.Hour},
	{"day_to_week", 7 * 24 * time.Hour},
	{"week_to_month", 30 * 24 * time.Hour},
	{"over_a_month", 0}, // no upper bound
}

// AgeCount is one age class of the waiting episodes: how many are that old.
type AgeCount struct {
	Age   string `json:"age"`
	Count int    `json:"count"`
}

// OutcomeDay is one day of the window, in UTC: how many episodes came out of
// the queue that day, a count an outcome.
type OutcomeDay struct {
	Day      string         `json:"day"`
	Outcomes map[string]int `json:"outcomes"`
	Total    int            `json:"total"`
}

// QueueFunnel is a bundle's queue counted: what waits and what came out of
// it. Ages is the four classes, the first first; Outcomes is the episodes the
// marks took out over the window, a count an outcome (Marks the marks: one
// audit row each); Days is the window's days, oldest first, the empty ones
// among them.
type QueueFunnel struct {
	Bundle   string         `json:"bundle"`
	Waiting  int            `json:"waiting"`
	OldestAt *time.Time     `json:"oldest_at,omitempty"`
	Ages     []AgeCount     `json:"ages"`
	Outcomes map[string]int `json:"outcomes"`
	Marks    int            `json:"marks"`
	From     string         `json:"from"`
	Days     []OutcomeDay   `json:"days"`
	Cut      bool           `json:"cut"`
}

// ageClass is the index of the age class an age falls in: under a day, a day
// to a week, a week to a month, else over a month. A negative age — a clock
// ahead of the server's — is of the first class.
func ageClass(age time.Duration) int {
	if age < 0 {
		age = 0
	}
	for i, class := range funnelAges {
		if class.Under > 0 && age < class.Under {
			return i
		}
	}
	return len(funnelAges) - 1
}

// QueueFunnel counts a bundle's consolidation queue for the console: the
// waiting episodes by age — against now — with when the oldest happened; and
// what came out of it over the window — the days asked, today among them (0:
// DefaultFunnelDays; anything else is clamped to 1..MaxFunnelDays) — from the
// audit rows of `episode.consolidate`: the episodes the marks took out, by
// outcome and by day. A bundle the token may not read answers not found, like
// an unknown one: it is in no count. When more than MaxFunnelRows episodes
// wait, the ages are of the oldest and Cut is true; when the window holds
// more marks than that, the outcomes are of the newest and Cut is true.
func (s *Service) QueueFunnel(ctx context.Context, tok *store.Token, slug string, days int, now time.Time) (*QueueFunnel, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, err
	}
	if days == 0 {
		days = DefaultFunnelDays
	}
	days = min(max(days, 1), MaxFunnelDays)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	since := today.AddDate(0, 0, -(days - 1))
	waiting, cutWaiting, err := s.repo.WaitingTicks(ctx, b.ID, MaxFunnelRows)
	if err != nil {
		return nil, fmt.Errorf("queue funnel: %w", err)
	}
	marks, cutMarks, err := s.repo.MarkTicks(ctx, b.ID, since, MaxFunnelRows)
	if err != nil {
		return nil, fmt.Errorf("queue funnel: %w", err)
	}
	out := &QueueFunnel{
		Bundle: b.Slug, Waiting: len(waiting),
		Ages: make([]AgeCount, len(funnelAges)), Outcomes: map[string]int{},
		Marks: len(marks), From: since.Format(funnelDay),
		Days: make([]OutcomeDay, days), Cut: cutWaiting || cutMarks,
	}
	for i, class := range funnelAges {
		out.Ages[i].Age = class.Age
	}
	byDay := make(map[string]*OutcomeDay, days)
	for i := range out.Days {
		out.Days[i] = OutcomeDay{Day: since.AddDate(0, 0, i).Format(funnelDay), Outcomes: map[string]int{}}
		byDay[out.Days[i].Day] = &out.Days[i]
	}
	for _, at := range waiting {
		out.Ages[ageClass(now.Sub(at))].Count++
	}
	if len(waiting) > 0 {
		oldest := waiting[0].UTC()
		out.OldestAt = &oldest
	}
	for _, m := range marks {
		out.Outcomes[m.Outcome] += m.Episodes
		if d := byDay[m.At.UTC().Format(funnelDay)]; d != nil { // a day the window does not hold is not drawn
			d.Outcomes[m.Outcome] += m.Episodes
			d.Total += m.Episodes
		}
	}
	return out, nil
}
