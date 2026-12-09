package mcp

import (
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// The figures of the triage and of file on a litter of sixty episodes, on
// a server of the test's own: ten the text of a concept's chunk, ten the
// text of an older episode, five thin, thirty-five new. No two rows fold:
// the texts of a group differ in punctuation alone. The counts and the
// bytes are asserted; the times are logged and never asserted, so a slow
// machine does not fail here.
func TestInboxTriageFigures(t *testing.T) {
	repo := store.New(testdb.Another(t))
	svc := service.New(repo, embed.NewFake(store.VectorDim), slog.New(slog.NewTextHandler(io.Discard, nil)), service.Config{})
	f := &fixture{svc: svc, plain: map[string]string{}}
	f.srv = New(svc, Options{Version: testVersion})
	plain, _, err := svc.CreateToken(t.Context(), testCompany, tokenWriter, []string{store.ScopeRead, store.ScopeWrite}, nil)
	require.NoError(t, err)
	f.plain[tokenWriter] = plain
	w := f.endpoint(t, plain)
	const chunk = "beacon lantern logbook harbor master"
	f.put(t, opsBundle, "notes/beacon", "---\ntype: Note\nstatus: draft\n---\n"+chunk+"\n")

	ids := make([]int64, 0, 60)
	for i := range 10 { // the concept's chunk, in ten writings
		ids = append(ids, f.remember(t, opsBundle, chunk+strings.Repeat(".", i)))
	}
	const again = "kite silk spool meadow breeze"
	for i := range 10 { // one older episode, in ten writings
		ids = append(ids, f.remember(t, opsBundle, again+strings.Repeat(".", i)))
	}
	older := ids[10]
	for _, thin := range []string{"Hi", "Test", "Ok", "Hmm", "Yo"} {
		ids = append(ids, f.remember(t, opsBundle, thin))
	}
	for i := range 35 {
		ids = append(ids, f.remember(t, opsBundle, fmt.Sprintf("Note number %d on the orchard row and its irrigation schedule", i)))
	}

	// The page: its triage, its bytes with and without it.
	args := `{"bundle":"ops","limit":100}`
	page := w.must(toolMemoryInbox, args)
	rows := page[listingEpisodes].([]any)
	require.Len(t, rows, 60, "one row an episode: nothing is cut, nothing folds")
	assert.EqualValues(t, 60, page["remaining"])
	seen := map[string]int{}
	for _, row := range rows {
		m := row.(map[string]any)
		assert.NotContains(t, m, "duplicates")
		eid := int64(m["id"].(float64))
		tri, _ := m["triage"].(map[string]any)
		switch {
		case eid <= ids[9]:
			assert.Equal(t, map[string]any{"kind": "duplicate", "of": "ops/notes/beacon", "score": float64(1)}, tri, "episode %d repeats the concept's chunk", eid)
			seen["chunk"]++
		case eid <= ids[19] && eid != older:
			assert.Equal(t, map[string]any{"kind": "duplicate", "of": id(older), "score": float64(1)}, tri, "episode %d repeats the older episode", eid)
			seen["older"]++
		case eid >= ids[20] && eid <= ids[24]:
			assert.Equal(t, "thin", tri["kind"], "episode %d", eid)
			seen["thin"]++
		default:
			assert.Nil(t, tri, "episode %d is new: no triage", eid)
			seen["new"]++
		}
	}
	assert.Equal(t, map[string]int{"chunk": 10, "older": 9, "thin": 5, "new": 36}, seen, "the triage on the litter: the first of the older group is the original, so it has none")

	withTriage := compact(t, page)
	for _, row := range rows {
		delete(row.(map[string]any), "triage")
	}
	without := compact(t, page)
	t.Logf("FIGURES page of 60: %d bytes with the triage (%.0f an episode), %d without (%.0f an episode)",
		len(withTriage), float64(len(withTriage))/60, len(without), float64(len(without))/60)

	// The times, logged alone: the page, and the one read the triage adds.
	paths := make([]string, 0, len(page["candidates"].([]any)))
	for _, c := range page["candidates"].([]any) {
		paths = append(paths, opsBundle+"/"+c.(map[string]any)[keyPath].(string))
	}
	keys := make([]string, len(paths))
	copy(keys, paths)
	pageTimes := make([]time.Duration, 0, 7)
	readTimes := make([]time.Duration, 0, 7)
	for range 7 {
		start := time.Now()
		_, err := repo.ChunkTextsOf(t.Context(), keys)
		require.NoError(t, err)
		readTimes = append(readTimes, time.Since(start))
		start = time.Now()
		w.must(toolMemoryInbox, args)
		pageTimes = append(pageTimes, time.Since(start))
	}
	t.Logf("FIGURES page of 60: %s a call over the endpoint (median of 7); the triage's one read of the chunk texts: %s (median of 7)",
		median(pageTimes).Round(time.Millisecond), median(readTimes).Round(time.Millisecond))

	// One file call on the sixty: what became of each, the time, the rows.
	idList := make([]string, len(ids))
	for i, id := range ids {
		idList[i] = strconv.FormatInt(id, 10)
	}
	start := time.Now()
	r := w.must(toolMemoryConsolidate, `{"bundle":"ops","episodes":[`+strings.Join(idList, ",")+`],"outcome":"file"}`)
	took := time.Since(start)
	assert.Len(t, r["marked"], 60)
	outcomes, reasons := map[string]int{}, map[string]int{}
	for _, one := range r["filed"].([]any) {
		m := one.(map[string]any)
		outcomes[m["outcome"].(string)]++
		if m["reason"] != nil {
			reasons[m["reason"].(string)]++
		}
	}
	t.Logf("FIGURES file on 60: the reasons of the left: %v", reasons)
	// The new notes share their words, so after the first draft they are near it: appended.
	assert.Equal(t, map[string]int{"appended": 53, "created": 7}, outcomes)
	kinds := map[string]int{}
	zero := int64(0)
	changes, err := svc.Changes(t.Context(), f.token(t, tokenWriter), &zero, opsBundle, 500)
	require.NoError(t, err)
	for _, c := range changes.Changes {
		kinds[c.Kind]++
	}
	assert.Equal(t, map[string]int{"concept.put": 8, "concept.edit": 53, "episode.consolidate": 1}, kinds, "the fixture's concept and seven drafts put, 53 notes appended, one mark")
	t.Logf("FIGURES file on 60: %s one call over the endpoint; %d audit rows (%d concept writes, one mark)", took.Round(time.Millisecond),
		len(changes.Changes), len(changes.Changes)-1)
}

// median is the middle of seven timings: one slow run moves nothing.
func median(of []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), of...)
	slices.Sort(sorted)
	return sorted[len(sorted)/2]
}
