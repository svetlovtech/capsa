package storetest

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// linksOfLine is the suite's parser for the relink pass — the store reads no
// OKF, the caller does: the links of a file are the paths on its `links:`
// line, each a plain link; a file without the line has none.
func linksOfLine(src store.RelinkSource) ([]store.LinkInput, error) {
	_, after, found := strings.Cut(src.Content, yamlDivider+"\nlinks: ")
	if !found {
		return nil, nil
	}
	var out []store.LinkInput
	for p := range strings.FieldsSeq(after) {
		out = append(out, store.LinkInput{Kind: kindLink, Path: p})
	}
	return out, nil
}

// Links is the suite of the links through the store: the neighbours, the
// dependencies of the tasks and the relink pass. Every link is the one
// write's: a source is written after its targets, and a link it gains later
// is a new version of its file.
func Links(t *testing.T, newStore Factory) {
	t.Helper()

	// The neighbours of a concept are the concepts one link away, both ways:
	// an edge that leaves it is Out, one that reaches it is not; a link to
	// itself is both. In path order, then by kind, then by direction.
	t.Run("the neighbours are one link away, both ways", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		seedConcept(t, r, kb, &concept{path: pathC, typ: typeNote, content: "c\n"})
		d := seedConcept(t, r, kb, &concept{path: pathD, typ: typeNote, title: "D of the suite", content: "d\n"})
		a := seedConcept(t, r, kb, &concept{path: pathA, typ: typeNote, content: "---\ntype: Note\n---\n[c](c) [d](d)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathC}, {Kind: kindSource, Path: pathD}}})

		// The file of c is written again, with a link back to a.
		c := seedConcept(t, r, kb, &concept{path: pathC, typ: typeNote, content: "---\ntype: Note\n---\n[a](a)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathA}}})

		nb, err := r.ListNeighbors(ctx, a.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{{Path: pathC, Type: typeNote, Kind: kindLink, Out: false}, {Path: pathC, Type: typeNote, Kind: kindLink, Out: true},
			{Path: pathD, Type: typeNote, Title: "D of the suite", Kind: kindSource, Out: true}}, nb)
		nb, err = r.ListNeighbors(ctx, c.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{{Path: pathA, Type: typeNote, Kind: kindLink, Out: false}, {Path: pathA, Type: typeNote, Kind: kindLink, Out: true}}, nb)

		// The file of a is written again, with a link to itself.
		a = seedConcept(t, r, kb, &concept{path: pathA, typ: typeNote, content: "---\ntype: Note\n---\n[c](c) [d](d) [a](a)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathC}, {Kind: kindSource, Path: pathD}, {Kind: kindLink, Path: pathA}}})
		nb, err = r.ListNeighbors(ctx, a.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{
			{Path: pathA, Type: typeNote, Kind: kindLink, Out: false}, {Path: pathA, Type: typeNote, Kind: kindLink, Out: true},
			{Path: pathC, Type: typeNote, Kind: kindLink, Out: false}, {Path: pathC, Type: typeNote, Kind: kindLink, Out: true}, {Path: pathD, Type: typeNote, Title: "D of the suite", Kind: kindSource, Out: true},
		}, nb, "a link to itself is both ways")

		nb, err = r.ListNeighbors(ctx, d.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{{Path: pathA, Type: typeNote, Kind: kindSource, Out: false}}, nb, "the link that reaches d, from a")
		nb, err = r.ListNeighbors(ctx, goneID)
		require.NoError(t, err)
		assert.Empty(t, nb, "an unknown concept has no neighbours")
	})

	// A page of a concept's links is the same edges in the order a cursor walks: the links that leave
	// the concept, by kind then by the path they lead to, and after them those that reach it. The
	// direction keeps one way or both; total is what the direction names, wherever the page starts;
	// a page starts after the position, and never returns a link twice.
	t.Run("a page of a concept's links is ordered and walked by a position", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		seedConcept(t, r, kb, &concept{path: pathC, typ: typeNote, title: "C of the suite", content: "c\n"})
		seedConcept(t, r, kb, &concept{path: pathD, typ: typeNote, content: "d\n"})
		seedConcept(t, r, kb, &concept{path: pathB, typ: typeNote, content: "b\n"})
		a := seedConcept(t, r, kb, &concept{path: pathA, typ: typeNote, content: "---\ntype: Note\n---\n[b](b) [c](c) [d](d)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathC}, {Kind: kindSource, Path: pathD}, {Kind: kindLink, Path: pathB}}})
		// The file of c is written again, with a link back to a.
		seedConcept(t, r, kb, &concept{path: pathC, typ: typeNote, title: "C of the suite", content: "---\ntype: Note\n---\n[a](a)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathA}}})
		toB := store.Neighbor{Path: pathB, Type: typeNote, Kind: kindLink, Out: true}
		toD := store.Neighbor{Path: pathD, Type: typeNote, Kind: kindSource, Out: true}
		toC := store.Neighbor{Path: pathC, Type: typeNote, Title: "C of the suite", Kind: kindLink, Out: true}
		fromC := store.Neighbor{Path: pathC, Type: typeNote, Title: "C of the suite", Kind: kindLink, Out: false}

		rows, total, err := r.ListLinks(ctx, a.ID, store.LinksBoth, nil, 10)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{toB, toC, toD, fromC}, rows, "those that leave by kind, then by path; then those that reach")
		assert.Equal(t, 4, total, "both ways")
		rows, total, err = r.ListLinks(ctx, a.ID, store.LinksOut, nil, 10)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{toB, toC, toD}, rows, "the links that leave alone")
		assert.Equal(t, 3, total)
		rows, total, err = r.ListLinks(ctx, a.ID, store.LinksIn, nil, 10)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{fromC}, rows, "the links that reach alone")
		assert.Equal(t, 1, total)

		rows, total, err = r.ListLinks(ctx, a.ID, store.LinksBoth, nil, 2)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{toB, toC}, rows, "a page is at most its limit")
		assert.Equal(t, 4, total, "and total is what the direction names, before the page")
		afterC := &store.LinkPos{Out: true, Kind: kindLink, Path: pathC}
		rows, total, err = r.ListLinks(ctx, a.ID, store.LinksBoth, afterC, 10)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{toD, fromC}, rows, "the page after a position of the same way: past its kind and path, and the other way")
		assert.Equal(t, 4, total, "wherever the page starts")
		rows, total, err = r.ListLinks(ctx, a.ID, store.LinksBoth, &store.LinkPos{Out: false, Kind: kindLink, Path: pathC}, 10)
		require.NoError(t, err)
		assert.Empty(t, rows, "nothing stands after the last link")
		assert.Equal(t, 4, total)

		lonely := seedConcept(t, r, kb, &concept{path: "lonely", typ: typeNote, content: "no links here\n"})
		rows, total, err = r.ListLinks(ctx, lonely.ID, store.LinksBoth, nil, 10)
		require.NoError(t, err)
		assert.Empty(t, rows, "a concept with no links has an empty page")
		assert.Equal(t, []store.Neighbor{}, rows)
		assert.Zero(t, total)
		rows, total, err = r.ListLinks(ctx, goneID, store.LinksBoth, nil, 10)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{}, rows, "a concept gone has an empty page")
		assert.Zero(t, total)
	})

	// The dependencies of tasks are their depends_on links alone, each with
	// the status of the task it waits for — the reverse `blocks` edge is
	// derived from them and never stored — in the order of the source's
	// path, then the target's. No ids is no request.
	t.Run("the dependencies name the status of each target", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		other := seedBundle(t, r, "zz")
		// Three tasks are stored first, each with its status.
		seedConcept(t, r, kb, &concept{path: pathTasksB, typ: okf.TaskType, status: okf.TaskOpen, content: "b\n"})
		seedConcept(t, r, kb, &concept{path: pathTasksC, typ: okf.TaskType, status: okf.TaskDone, content: "c\n"})
		seedConcept(t, r, kb, &concept{path: pathTasksA, typ: okf.TaskType, status: okf.TaskInProgress, content: "a\n"})
		x := seedConcept(t, r, other, &concept{path: pathTasksX, typ: okf.TaskType, status: okf.TaskOpen, content: "x\n"})
		// The files are written again, each with its link: c links to a, b
		// says a blocks it, and a waits for both.
		c := seedConcept(t, r, kb, &concept{path: pathTasksC, typ: okf.TaskType, status: okf.TaskDone, content: "---\ntype: Task\n---\n[a](a)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathA}}})
		b := seedConcept(t, r, kb, &concept{path: pathTasksB, typ: okf.TaskType, status: okf.TaskOpen, content: "---\ntype: Task\n---\n[a](a)\n",
			links: []store.LinkInput{{Kind: kindBlocks, Path: pathA}}})
		a := seedConcept(t, r, kb, &concept{path: pathTasksA, typ: okf.TaskType, status: okf.TaskInProgress,
			content: "---\ntype: Task\nx-capsa-depends-on: [b, c]\n---\na\n",
			links:   []store.LinkInput{{Kind: kindDependsOn, Path: pathTasksC}, {Kind: kindDependsOn, Path: pathTasksB}}})

		deps, err := r.ListDependsOn(ctx, []int64{b.ID, a.ID})
		require.NoError(t, err)
		assert.Equal(t, []store.DependencyEdge{
			{SrcPath: pathTasksA, DstPath: pathTasksB, DstStatus: okf.TaskOpen},
			{SrcPath: pathTasksA, DstPath: pathTasksC, DstStatus: okf.TaskDone},
		}, deps, "only depends_on, with the status of each target")
		deps, err = r.ListDependsOn(ctx, []int64{c.ID, x.ID})
		require.NoError(t, err)
		assert.Empty(t, deps, "a link of another kind is not a dependency; neither bundle is named")
		deps, err = r.ListDependsOn(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, deps)
		deps, err = r.ListDependsOn(ctx, []int64{goneID})
		require.NoError(t, err)
		assert.Empty(t, deps, "an unknown id is no row")
	})

	// A board reads a task's dependencies in the order of its sources.
	t.Run("a task's dependencies are read by the ids given", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		b := seedBundle(t, r, "kb")
		seedConcept(t, r, b, &concept{path: pathTasksB, typ: okf.TaskType, status: okf.TaskOpen, content: "b\n"})
		seedConcept(t, r, b, &concept{path: pathTasksC, typ: okf.TaskType, status: okf.TaskDone, content: "c\n"})
		seedConcept(t, r, b, &concept{path: pathTasksA, typ: okf.TaskType, status: okf.TaskInProgress, content: "a\n"})
		// The files of b and a are written again, each with its link.
		taskB := seedConcept(t, r, b, &concept{path: pathTasksB, typ: okf.TaskType, status: okf.TaskOpen,
			content: "---\ntype: Task\n---\n[a](a)\n", links: []store.LinkInput{{Kind: kindBlocks, Path: pathTasksA}}})
		a := seedConcept(t, r, b, &concept{path: pathTasksA, typ: okf.TaskType, status: okf.TaskInProgress,
			content: "---\ntype: Task\nx-capsa-depends-on: [b, c]\n---\na\n",
			links:   []store.LinkInput{{Kind: kindDependsOn, Path: pathTasksB}, {Kind: kindDependsOn, Path: pathTasksC}}})

		deps, err := r.ListDependsOn(ctx, []int64{a.ID, taskB.ID})
		require.NoError(t, err)
		assert.Equal(t, []store.DependencyEdge{
			{SrcPath: pathTasksA, DstPath: pathTasksB, DstStatus: okf.TaskOpen},
			{SrcPath: pathTasksA, DstPath: pathTasksC, DstStatus: okf.TaskDone},
		}, deps, "only the depends_on edges, with the status of each dependency")
		deps, err = r.ListDependsOn(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, deps)
		deps, err = r.ListDependsOn(ctx, []int64{goneID})
		require.NoError(t, err)
		assert.Empty(t, deps, "an unknown id is no row")
	})

	// The relink pass links every concept of a bundle again from its file: a
	// link to a target stored meanwhile becomes an edge, and a pass of many
	// sources ends with one awaited write.
	t.Run("the relink pass is a pass over the bundle", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		// a named b before b was stored, and b named c before c was: neither
		// link is an edge until the pass.
		seedConcept(t, r, kb, &concept{path: pathA, typ: typeNote, content: "---\ntype: Note\n---\nlinks: b nowhere\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathB}, {Kind: kindLink, Path: pathNowhere}}})
		b := seedConcept(t, r, kb, &concept{path: pathB, typ: typeNote, content: "---\ntype: Note\n---\nlinks: c\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathC}}})
		c := seedConcept(t, r, kb, &concept{path: pathC, typ: typeNote, content: "---\ntype: Note\n---\nno links here\n"})
		n, err := r.CountLinks(ctx, kb.ID)
		require.NoError(t, err)
		assert.Zero(t, n, "a link to a path not stored is no edge")

		edges, err := r.RelinkBundle(ctx, "kb", "", linksOfLine)
		require.NoError(t, err)
		assert.Equal(t, 2, edges, "a to b, b to c: nowhere is not an edge, c has no link")
		nb, err := r.ListNeighbors(ctx, c.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{{Path: pathB, Type: typeNote, Kind: kindLink, Out: false}}, nb, "only b reaches c: nowhere is no concept")
		nb, err = r.ListNeighbors(ctx, b.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Neighbor{{Path: pathA, Type: typeNote, Kind: kindLink, Out: false}, {Path: pathC, Type: typeNote, Kind: kindLink, Out: true}}, nb)

		edges, err = r.RelinkBundle(ctx, "kb", pathC, linksOfLine)
		require.NoError(t, err)
		assert.Equal(t, 1, edges, "only b names c")
		_, err = r.RelinkBundle(ctx, "kb", "", func(store.RelinkSource) ([]store.LinkInput, error) {
			return nil, errors.New("a parser that fails")
		})
		require.ErrorContains(t, err, "relink a: a parser that fails", "the pass stops at the first source that does not parse")
	})

	// CountLinks is the edges that leave a bundle's concepts, and only its
	// own: made again, they are the same number. The listing counts them the
	// same way, a bundle's row in the same request as its other counts: an
	// edge is its source's, and a bundle without links has none.
	t.Run("the links of a bundle are its own concepts' edges", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		other := seedBundle(t, r, "zz")
		seedBundle(t, r, "empty")
		seedConcept(t, r, kb, &concept{path: pathB, typ: typeNote, content: "b\n"})
		seedConcept(t, r, kb, &concept{path: pathA, typ: typeNote, content: "---\ntype: Note\n---\nlinks: b\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathB}}})
		seedConcept(t, r, other, &concept{path: "y", typ: typeNote, content: "y\n"})
		seedConcept(t, r, other, &concept{path: "x", typ: typeNote, content: "x\n",
			links: []store.LinkInput{{Kind: kindSource, Path: "y"}}})

		n, err := r.CountLinks(ctx, kb.ID)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "a to b; the other bundle's edge is not counted")
		list, err := r.ListBundles(ctx, "")
		require.NoError(t, err)
		assert.Equal(t, []string{"empty", "kb", "zz"}, bundleSlugs(list), "by slug")
		assert.Equal(t, []int64{0, 1, 1}, bundleCounts(list, func(b store.BundleWithCount) int64 { return b.Links }),
			"a bundle's links are the edges that leave its own concepts, whoever made them; an empty bundle has none")
		for i := range list {
			n, err := r.CountLinks(ctx, list[i].ID)
			require.NoError(t, err)
			assert.Equal(t, int64(n), list[i].Links, "%s: the listing's count is CountLinks'", list[i].Slug)
		}
		edges, err := r.RelinkBundle(ctx, "kb", "", linksOfLine)
		require.NoError(t, err)
		assert.Equal(t, 1, edges, "the pass answers the links that are edges")
		n, err = r.CountLinks(ctx, kb.ID)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "made again, they are as many: the pass made none")
	})

	// The linkers of a concept are the live concepts whose edges reach it, each once by the kind of its edge, in path order
	// then by kind, with the version and the file the read saw; a concept in the trash links nothing.
	t.Run("the linkers of a concept are the live concepts whose edges reach it", func(t *testing.T) {
		r := newStore(t)
		ctx := t.Context()
		kb := seedBundle(t, r, "kb")
		c := seedConcept(t, r, kb, &concept{path: pathC, typ: typeNote, content: "c\n"})
		d := seedConcept(t, r, kb, &concept{path: pathD, typ: typeNote, content: "d\n", links: []store.LinkInput{{Kind: kindLink, Path: pathC}}})
		gone := seedConcept(t, r, kb, &concept{path: "e", typ: typeNote, content: "e\n", links: []store.LinkInput{{Kind: kindLink, Path: pathC}}})
		a := seedConcept(t, r, kb, &concept{path: pathA, typ: typeNote, content: "---\ntype: Note\n---\n[c](c)\n",
			links: []store.LinkInput{{Kind: kindLink, Path: pathC}, {Kind: kindSource, Path: pathC}}})
		_, err := r.TrashConcept(ctx, kb.ID, "e", store.WriteOptions{}, store.AuditRow{Actor: actorAnn, Action: store.ActionConceptDelete})
		require.NoError(t, err)

		rows, err := r.LinkersTo(ctx, c.ID)
		require.NoError(t, err)
		assert.Equal(t, []store.Inbound{
			{ID: a.ID, Path: pathA, Version: 1, Kind: kindLink, Content: "---\ntype: Note\n---\n[c](c)\n"},
			{ID: a.ID, Path: pathA, Version: 1, Kind: kindSource, Content: "---\ntype: Note\n---\n[c](c)\n"},
			{ID: d.ID, Path: pathD, Version: 1, Kind: kindLink, Content: "d\n"},
		}, rows, "a twice by its two kinds, then d; e in the trash is left out")
		rows, err = r.LinkersTo(ctx, gone.ID)
		require.NoError(t, err)
		assert.Empty(t, rows, "a concept in the trash is linked by nobody: its linkers are read of a live one")
	})
}
