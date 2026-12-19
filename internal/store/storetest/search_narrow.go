package storetest

// The suite of the three that narrow the two searches alone — the excluded paths (Filter.ExcludePathPrefixes),
// the frontmatter's source (Source) and the generated range (GeneratedAfter, GeneratedBefore), the document's own
// date — in both modes. The litter's sources and stamps are in its frontmatter, as a write stores them: the store
// reads them where it reads a `where` key, and no door of it takes a document's date.

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// narrowLitter is how many concepts the suite's litter holds, in each of its two bundles.
const narrowLitter = 12

// narrowResources is concept i's `sources` as its frontmatter names them: none (a third of the litter), one
// entry in a bare mapping, or two entries of two hosts — the matching one second.
func narrowResources(i int) []string {
	switch i % 3 {
	case 1:
		return []string{"https://example.org/" + datedPath(i)}
	case 2:
		return []string{"https://example.org/other", "repo://kb/" + datedPath(i)}
	}
	return nil
}

// narrowFrontmatter is concept i's frontmatter as a write stores it: its sources, and `generated` in the shapes
// the suite reads — absent, a text with no time under it, an at that is no time, a full date, and a date-time.
func narrowFrontmatter(i int) map[string]any {
	fm := map[string]any{"type": typeNote}
	if rs := narrowResources(i); len(rs) == 1 {
		fm["sources"] = map[string]any{"resource": rs[0]}
	} else if len(rs) == 2 {
		fm["sources"] = []any{
			map[string]any{"resource": rs[0], "id": "other"},
			map[string]any{"resource": rs[1], "id": "kb"},
		}
	}
	stamped, _ := narrowAt(i)
	switch i {
	case 0:
	case 1:
		fm["generated"] = "capsa"
	case 2:
		fm["generated"] = map[string]any{"by": "ann", "at": "not a time"}
	case 3:
		fm["generated"] = map[string]any{"by": "ann", "at": stamped.Format(time.DateOnly)}
	default:
		fm["generated"] = map[string]any{"by": "ann", "at": stamped.Format(time.RFC3339Nano)}
	}
	return fm
}

// narrowAt is the document's own date concept i carries: a full date from the first second of its day (i is 3),
// a date-time for the rest that carry one. ok is false when the concept carries no time.
func narrowAt(i int) (at time.Time, ok bool) {
	switch {
	case i == 3:
		return datedAt(i, narrowLitter).Truncate(24 * time.Hour), true
	case i >= 4:
		return datedAt(i, narrowLitter), true
	}
	return time.Time{}, false
}

// seedNarrow stores the litter in a bundle, each concept with one chunk made by "m": the vectors put the
// concepts in the order of their paths, and the words tie them there.
func seedNarrow(t *testing.T, r store.Store, b *store.Bundle) {
	t.Helper()
	for i := range narrowLitter {
		c := seedConcept(t, r, b, &concept{path: datedPath(i), typ: typeNote,
			chunks: []store.ChunkInput{{Text: datedChunk(i)}}, frontmatter: narrowFrontmatter(i)})
		seedVectors(t, r, c, "m", datedVec(i, narrowLitter))
	}
}

// narrowKept says whether the filter keeps concept i: the suite's own reading of the three — outside every
// excluded path, a source that starts with the one named, and a document's date inside the range, when each
// is named.
func narrowKept(i int, f *store.Filter) bool {
	if f.PathPrefix != "" && !strings.HasPrefix(datedPath(i), f.PathPrefix) {
		return false
	}
	for _, prefix := range f.ExcludePathPrefixes {
		if strings.HasPrefix(datedPath(i), prefix) {
			return false
		}
	}
	if f.Source != "" {
		found := false
		for _, resource := range narrowResources(i) {
			found = found || strings.HasPrefix(resource, f.Source)
		}
		if !found {
			return false
		}
	}
	if !f.GeneratedAfter.IsZero() || !f.GeneratedBefore.IsZero() {
		at, ok := narrowAt(i)
		if !ok {
			return false
		}
		if !f.GeneratedAfter.IsZero() && at.Before(f.GeneratedAfter) {
			return false
		}
		if !f.GeneratedBefore.IsZero() && at.After(f.GeneratedBefore) {
			return false
		}
	}
	return true
}

// narrowWant is the paths the filter keeps, in each of bundles many bundles, as the vectors answer them: the
// litter's order — by their distance — and once a bundle, the bundle's slug first among rows at one score. Never nil.
func narrowWant(f *store.Filter, bundles int) []string {
	want := []string{}
	for i := range narrowLitter {
		if narrowKept(i, f) {
			for range bundles {
				want = append(want, datedPath(i))
			}
		}
	}
	return want
}

// narrowWantByBundle is narrowWant as the words answer them: every row at one rank, a bundle's litter in its order,
// the bundle's slug first. Never nil.
func narrowWantByBundle(f *store.Filter, bundles int) []string {
	want := []string{}
	for range bundles {
		for i := range narrowLitter {
			if narrowKept(i, f) {
				want = append(want, datedPath(i))
			}
		}
	}
	return want
}

// narrowGroup is the suite's cases under one of the three; narrowCase one of them.
type (
	narrowGroup struct {
		name  string
		cases []narrowCase
	}
	narrowCase struct {
		name string
		f    store.Filter
	}
)

// ExcludedPathsSourceAndGenerated is the suite of the excluded paths, the source and the generated range on a
// search: what each keeps, in both modes, and the token's restriction with the three set.
func ExcludedPathsSourceAndGenerated(t *testing.T, open Factory) {
	t.Helper()
	r := open(t)
	kb := seedBundle(t, r, "kb")
	ops := seedBundle(t, r, slugOps)
	seedNarrow(t, r, kb)
	seedNarrow(t, r, ops)
	at := func(i int) time.Time { stamped, _ := narrowAt(i); return stamped }
	day := at(3)

	// The three absent: the whole litter. One excluded prefix takes its concepts out and several take more;
	// with path_prefix both hold — inside the one and outside the others; an excluded prefix everything is
	// under leaves nothing. A source by an exact resource and by a prefix of one; a concept with two entries,
	// one matching; a concept with no entry is outside whenever a source is named. A document's date inside
	// the range, at each bound, outside on each side; a concept without `generated.at`, with one the base
	// cannot read as a time, or with a text under the key, is outside — and the search does not fail. A full
	// date is its midnight UTC.
	groups := []narrowGroup{
		{"the excluded paths", []narrowCase{
			{"the three absent", store.Filter{}},
			{"one excluded prefix", store.Filter{ExcludePathPrefixes: []string{"notes/00001"}}},
			{"several excluded prefixes", store.Filter{ExcludePathPrefixes: []string{"notes/00002", "notes/00010"}}},
			{"inside a path prefix and outside another", store.Filter{PathPrefix: "notes/0000", ExcludePathPrefixes: []string{"notes/00004"}}},
			{"every path excluded", store.Filter{ExcludePathPrefixes: []string{"notes/"}}},
		}},
		{"the source", []narrowCase{
			{"an exact resource", store.Filter{Source: "https://example.org/" + datedPath(1)}},
			{"a prefix of a resource", store.Filter{Source: "https://example.org/" + datedPath(1)[:len(datedPath(1))-2]}},
			{"one of two entries", store.Filter{Source: "repo://kb/"}},
		}},
		{"the generated range", []narrowCase{
			{"generated since a stamp", store.Filter{GeneratedAfter: at(5)}},
			{"generated before a stamp", store.Filter{GeneratedBefore: at(5)}},
			{"generated between two stamps", store.Filter{GeneratedAfter: at(5), GeneratedBefore: at(7)}},
			{"generated on a full date", store.Filter{GeneratedAfter: day, GeneratedBefore: day}},
			{"generated late in the year", store.Filter{GeneratedAfter: at(11).Add(time.Hour)}},
			{"generated in a year nothing was", store.Filter{GeneratedAfter: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}},
		}},
	}
	for _, group := range groups {
		for i := range group.cases {
			c := &group.cases[i]
			t.Run(group.name+": "+c.name, func(t *testing.T) {
				narrowHolds(t, r, &c.f, 2)
			})
		}
	}

	// The three together, each holding beside the others.
	t.Run("the three together", func(t *testing.T) {
		narrowHolds(t, r, &store.Filter{ExcludePathPrefixes: []string{"notes/00006"}, Source: "https://example.org/",
			GeneratedAfter: at(4), GeneratedBefore: at(8)}, 2)
	})

	// The token's bundle restriction holds with the three set: the named bundle alone inside it, and
	// nothing from the one outside.
	for _, m := range datedModes(t, r) {
		three := store.Filter{ExcludePathPrefixes: []string{"notes/00007"}, Source: "https://", GeneratedAfter: at(6), GeneratedBefore: at(10)}
		restricted := three
		restricted.BundleIDs = []string{ops.ID}
		hits, err := m.run(&restricted, 50)
		require.NoError(t, err, m.name)
		require.NotEmpty(t, hits, "%s: the restriction with the three set", m.name)
		assert.Equal(t, narrowWant(&three, 1), hitPaths(hits), "%s: the kept concepts of the allowed bundle alone", m.name)
		for i := range hits {
			assert.Equal(t, slugOps, hits[i].BundleSlug, "%s: the restriction holds with the three set", m.name)
		}
		named := three
		named.BundleID, named.BundleIDs = kb.ID, []string{ops.ID}
		hits, err = m.run(&named, 50)
		require.NoError(t, err, m.name)
		assert.Empty(t, hits, "%s: a bundle named outside the restriction answers as an unknown one", m.name)
	}
}

// narrowHolds runs the filter in both modes over the litter of two bundles: the kept concepts alone, in the order of
// their paths — the words at one rank, a bundle's litter and the bundle's slug first —, and the limit spent on a kept one.
func narrowHolds(t *testing.T, r store.Store, f *store.Filter, bundles int) {
	t.Helper()
	for _, m := range datedModes(t, r) {
		want := narrowWant(f, bundles)
		if m.name != modeVector {
			want = narrowWantByBundle(f, bundles)
		}
		hits, err := m.run(f, 50)
		require.NoError(t, err, m.name)
		assert.Equal(t, want, hitPaths(hits), m.name)
		narrowed, err := m.run(f, 1)
		require.NoError(t, err, m.name)
		if len(want) == 0 {
			assert.Empty(t, narrowed, "%s: nothing kept", m.name)
			continue
		}
		require.Len(t, narrowed, 1, "%s: the limit", m.name)
		assert.Contains(t, want, narrowed[0].Path, "%s: the limit spends itself on a kept concept", m.name)
	}
}
