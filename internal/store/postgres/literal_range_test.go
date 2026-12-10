package postgres

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// The literal search is narrowed by the created range, as a filter of its own request: the walk reads the concepts
// in range alone, in the order of their keys, across its pages, and one bound alone keeps its side. The litter —
// concept i first written at the year's share (7i mod n), its needle on the first line — is written straight into
// the table, in the store's own shape: the range is what is asked of, not the write.
func TestALiteralSearchIsNarrowedToTheCreatedRange(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	b, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	const concepts = 300
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	const yearMillis = int64(365 * 24 * time.Hour / time.Millisecond)
	share := func(x int) time.Duration { return time.Duration(yearMillis*int64(x)/concepts) * time.Millisecond }
	paths, ats := make([]string, concepts), make([]time.Time, concepts)
	for i := range concepts {
		paths[i] = fmt.Sprintf("notes/%05d", i)
		ats[i] = base.Add(share((7 * i) % concepts))
	}
	_, err = db.ExecContext(ctx, `INSERT INTO concepts (bundle_id, path, key, type, status, version, content_hash, data, created_at, updated_at)
		SELECT $1, p, 'kb/' || p, 'Note', 'stable', 1, 'h', jsonb_build_object('content', 'строка номер ' || p), at, at
		FROM unnest($2::text[], $3::timestamptz[]) AS x(p, at)`, b.ID, paths, ats)
	require.NoError(t, err)

	mid := base.Add(365 * 24 * time.Hour / 2)
	q := store.LiteralQuery{Needle: "строка"}
	for _, c := range []*struct {
		name string
		f    store.Filter
	}{
		{"a tenth of the year", store.Filter{CreatedAfter: base, CreatedBefore: base.Add(share(concepts/10) - time.Millisecond)}},
		{"written since the year's middle", store.Filter{CreatedAfter: mid}},
		{"written before the year's middle", store.Filter{CreatedBefore: mid}},
		{"a range nothing was written in", store.Filter{CreatedAfter: base.Add(365 * 24 * time.Hour)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := c.f
			in.BundleID = b.ID
			var want [][2]any
			for i := range concepts {
				if keptBy(ats[i], &c.f) {
					want = append(want, [2]any{paths[i], 1})
				}
			}
			var got [][2]any
			pos, pages := store.LiteralPos{}, 0
			for ; ; pages++ {
				require.Less(t, pages, len(want)/7+2, "the walk ends")
				page, err := s.SearchLiteral(ctx, "kb", q, &in, pos, 7)
				require.NoError(t, err)
				for _, m := range page.Matches {
					got = append(got, [2]any{m.Path, m.Line})
				}
				if page.Next == nil {
					break
				}
				pos = *page.Next
			}
			assert.Equal(t, want, got, "the lines of the concepts in range alone, in the order of the keys")
		})
	}
}

// keptBy reports whether the filter's created range keeps a concept first written at at: a bound the filter does
// not name keeps its side open.
func keptBy(at time.Time, f *store.Filter) bool {
	if !f.CreatedAfter.IsZero() && at.Before(f.CreatedAfter) {
		return false
	}
	if !f.CreatedBefore.IsZero() && at.After(f.CreatedBefore) {
		return false
	}
	return true
}

// Two things the key range alone does not make. The bundle clause keeps out a row that stands under the bundle's
// keys and is another bundle's — no write makes one; the clause is there for the day a key stands wrong. And a
// line carries its concept's staleness as its row holds it: stale_after in the past, the malformed flag, and a
// stale_after still to come, which is not stale.
func TestALiteralLineCarriesItsStalenessAndTheBundleClauseAloneKeepsARowOut(t *testing.T) {
	s, db := opened(t)
	ctx := t.Context()
	kb, err := s.UpsertBundle(ctx, "kb", "kb", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	zz, err := s.UpsertBundle(ctx, "zz", "zz", "", "0.3", json.RawMessage(`{}`))
	require.NoError(t, err)
	for path, flag := range map[string]struct {
		name  string
		value any
	}{
		"plain":     {},
		"stale":     {"stale_after", time.Now().Add(-time.Hour).UnixMilli()},
		"later":     {"stale_after", time.Now().Add(time.Hour).UnixMilli()},
		"malformed": {"stale_malformed", true},
	} {
		storedWithLinks(t, s, kb, path, "needle "+path+"\n", "1")
		if flag.name != "" {
			raw, err := json.Marshal(map[string]any{flag.name: flag.value})
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `UPDATE concepts SET data = data || $2::jsonb WHERE key = $1`, "kb/"+path, string(raw))
			require.NoError(t, err, path)
		}
	}
	// A row under kb's keys that is another bundle's.
	storedWithLinks(t, s, zz, "ghost", "needle ghost\n", "1")
	_, err = db.ExecContext(ctx, `UPDATE concepts SET key = 'kb/ghost' WHERE key = 'zz/ghost'`)
	require.NoError(t, err)

	for _, c := range []struct {
		name    string
		allowed []string
		want    []string
		stale   map[string]bool
	}{
		{"the bundle's own lines alone", []string{kb.ID}, []string{"later", "malformed", "plain", "stale"},
			map[string]bool{"plain": false, "later": false, "stale": true, "malformed": true}},
		{"the other bundle's, under the same keys", []string{zz.ID}, []string{"ghost"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			page, err := s.SearchLiteral(ctx, "kb", store.LiteralQuery{Needle: "needle"}, &store.Filter{BundleIDs: c.allowed}, store.LiteralPos{}, 20)
			require.NoError(t, err)
			now := time.Now()
			var got []string
			stale := make(map[string]bool, len(page.Matches))
			for _, m := range page.Matches {
				got = append(got, m.Path)
				stale[m.Path] = m.StaleAt(now)
			}
			assert.Equal(t, c.want, got, "in key order, the bundle asked for and no other")
			if c.stale != nil {
				assert.Equal(t, c.stale, stale, "a line is stale as its concept's row says")
			}
			assert.Nil(t, page.Next)
		})
	}
}
