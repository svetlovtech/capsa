package storetest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// A listing by a filter is the searches' own filter read as rows: the current knowledge alone and never a Task, the
// stale filter and the token's restriction asked of the row, the first limit in byte order and the count of every
// concept the filter keeps; each row with the version, the status and the type the row stands at. Statuses asks the
// same statement for the concepts a status stands at — the deprecated ones, a status outside the vocabulary never.
//
//nolint:thelper // a test run as the body of its own subtest, as the family's lifted tests are
func listConceptPathsIsTheFiltersListing(t *testing.T, newStore Factory) {
	r := newStore(t)
	ctx := t.Context()
	kb := seedBundle(t, r, "kb")
	zz := seedBundle(t, r, "zz")
	for _, spec := range []struct {
		path, typ   string
		tags        []string
		frontmatter map[string]any
	}{
		{"facts/alpha.md", typeNote, []string{"geo"}, map[string]any{"tier": "high"}},
		{"facts/beta.md", typeNote, []string{"geo", "old"}, nil},
		{"howto/run.md", "Playbook", []string{"old"}, nil},
	} {
		seedConcept(t, r, kb, &concept{path: spec.path, typ: spec.typ, title: spec.path, content: "the body", tags: spec.tags, frontmatter: spec.frontmatter})
	}
	// A malformed stale_after is stale, as one that has passed.
	seedConcept(t, r, kb, &concept{path: "facts/stale.md", typ: typeNote, title: "stale", content: "the body", tags: []string{"old"}, staleMalformed: true})
	// A Task, a deprecated concept and a concept of another bundle stand outside every filter that keeps the rest.
	seedConcept(t, r, kb, &concept{path: "tasks/one.md", typ: okf.TaskType, status: "todo", title: "one", content: "the body", tags: []string{"old"}})
	seedConcept(t, r, kb, &concept{path: "facts/gone.md", typ: typeNote, status: okf.StatusDeprecated, title: "gone", content: "the body", tags: []string{"old"}})
	// A status outside the vocabulary is neither current knowledge nor a retirement's count.
	seedConcept(t, r, kb, &concept{path: "facts/odd.md", typ: typeNote, status: "archived", title: "odd", content: "the body", tags: []string{"old"}})
	seedConcept(t, r, zz, &concept{path: "facts/other.md", typ: typeNote, title: "other", content: "the body", tags: []string{"old"}})

	alpha, beta, run, stale := "facts/alpha.md", "facts/beta.md", "howto/run.md", "facts/stale.md"
	cases := []struct {
		name   string
		filter store.Filter
		limit  int
		paths  []string
		count  int
	}{
		{"the bundle alone: its current knowledge, a Task never among it", store.Filter{BundleID: kb.ID}, 0, []string{alpha, beta, stale, run}, 4},
		{"the token's restriction with no bundle named", store.Filter{BundleIDs: []string{kb.ID}}, 0, []string{alpha, beta, stale, run}, 4},
		{"a type under the restriction", store.Filter{BundleIDs: []string{zz.ID}, Type: typeNote}, 0, []string{"facts/other.md"}, 1},
		{"a bundle outside the restriction keeps nothing", store.Filter{BundleID: kb.ID, BundleIDs: []string{zz.ID}}, 0, []string{}, 0},
		{"a type", store.Filter{BundleID: kb.ID, Type: "Playbook"}, 0, []string{run}, 1},
		{"a tag, any of them", store.Filter{BundleID: kb.ID, Tags: []string{"old"}}, 0, []string{beta, stale, run}, 3},
		{"a tag, all of them", store.Filter{BundleID: kb.ID, Tags: []string{"geo", "old"}, TagsAll: true}, 0, []string{beta}, 1},
		{"a prefix with an excluded one", store.Filter{BundleID: kb.ID, PathPrefix: "facts/", ExcludePathPrefixes: []string{"facts/b", "facts/g", "facts/s"}}, 0, []string{alpha}, 1},
		{"the stale alone", store.Filter{BundleID: kb.ID, Stale: store.StaleOnly}, 0, []string{stale}, 1},
		{"the stale left out", store.Filter{BundleID: kb.ID, Stale: store.StaleExclude}, 0, []string{alpha, beta, run}, 3},
		{"a frontmatter key", store.Filter{BundleID: kb.ID, Where: map[string]string{"tier": "high"}}, 0, []string{alpha}, 1},
		{"a limit reads the first paths and counts every one", store.Filter{BundleID: kb.ID}, 2, []string{alpha, beta}, 4},
		{"the not-current asked for is answered", store.Filter{BundleID: kb.ID, IncludeNotCurrent: true}, 0, []string{alpha, beta, "facts/gone.md", "facts/odd.md", stale, run}, 6},
		{"the deprecated alone, by status", store.Filter{BundleID: kb.ID, IncludeNotCurrent: true, Statuses: []string{okf.StatusDeprecated}}, 0, []string{"facts/gone.md"}, 1},
		{"the deprecated alone, under a tag", store.Filter{BundleID: kb.ID, IncludeNotCurrent: true, Statuses: []string{okf.StatusDeprecated}, Tags: []string{"geo"}}, 0, []string{}, 0},
		{"a limit of one reads one row and counts every one of the status", store.Filter{BundleID: kb.ID, IncludeNotCurrent: true, Statuses: []string{okf.StatusDeprecated}}, 1, []string{"facts/gone.md"}, 1},
		{"a status outside the vocabulary", store.Filter{BundleID: kb.ID, IncludeNotCurrent: true, Statuses: []string{"archived"}}, 0, []string{"facts/odd.md"}, 1},
	}
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.name, func(t *testing.T) {
			rows, count, err := r.ListConceptPaths(ctx, &tc.filter, tc.limit)
			require.NoError(t, err)
			paths := make([]string, 0, len(rows))
			for _, row := range rows {
				paths = append(paths, row.Path)
				assert.Equal(t, 1, row.Version, row.Path)
			}
			assert.Equal(t, tc.paths, paths, "paths")
			assert.Equal(t, tc.count, count, "count")
			if n := len(rows); n > 0 {
				// Each row carries the status and the type it stands at, and a listing of the current knowledge never
				// names the rest.
				for _, row := range rows {
					switch row.Path {
					case "facts/gone.md":
						assert.Equal(t, okf.StatusDeprecated, row.Status)
						assert.Equal(t, typeNote, row.Type)
					case "facts/odd.md":
						assert.Equal(t, "archived", row.Status)
						assert.Equal(t, typeNote, row.Type)
					case "howto/run.md":
						assert.Equal(t, "Playbook", row.Type)
						assert.Contains(t, []string{okf.StatusDraft, okf.StatusStable}, row.Status)
					default:
						assert.Contains(t, []string{okf.StatusDraft, okf.StatusStable}, row.Status, row.Path)
						assert.Equal(t, typeNote, row.Type, row.Path)
					}
				}
			}
		})
	}
}
