package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// RelinkSource is a concept whose links are to be made again: what names it,
// the version its file was read at, and the file — the caller parses the
// links from it.
type RelinkSource struct {
	ID      int64  `json:"id"`
	Key     string `json:"key"`
	Path    string `json:"path"`
	Version int    `json:"version"`
	Content string `json:"content"`
}

// The properties of a relink's rows: a candidate's link paths, and a
// source's file.
var (
	linkPathProps = []string{propID, propKey, propPath, propVersion, "link_paths"}
	relinkProps   = []string{propID, propKey, propPath, propVersion, propContent}
)

// RelinkSources lists the concepts of the bundle that are to be linked
// again, in path order, each with its file. path "" is every concept of the
// bundle — the pass after a lint fix, and a maintenance pass; otherwise the
// concepts whose link_paths name path: the ones that linked to it while it
// was missing, to be linked now that it is stored. The membership is Go's:
// the engine has no predicate over an array property, so the bundle's link
// paths are paged and read here.
func (r *Repo) RelinkSources(ctx context.Context, slug, path string) ([]RelinkSource, error) {
	if path == "" {
		return r.allRelinkSources(ctx, slug)
	}
	sources, err := r.relinkCandidates(ctx, slug, path)
	if err != nil || len(sources) == 0 {
		return nil, err
	}
	return r.sourcesWithFiles(ctx, sources)
}

// allRelinkSources lists every concept of the bundle, in path order, each
// with its file: the pass after a lint fix, and a maintenance pass.
func (r *Repo) allRelinkSources(ctx context.Context, slug string) ([]RelinkSource, error) {
	l := bundleListing[RelinkSource]{
		page: func() *Page { return NewPage(helixdb.LabelConcept).Asc(propKey).Props(relinkProps...) },
		size: contentPage,
		of:   sourceOf,
	}
	out, err := l.read(ctx, r, slug, "", "", 0)
	if err != nil {
		return nil, opErr("relink sources", err)
	}
	return out, nil
}

// relinkCandidates is the concepts whose link_paths name path: the ones
// that linked to it while it was missing. The membership is Go's: the
// engine has no predicate over an array property, so the bundle's link
// paths are paged and read here, in key order from the bundle's first key,
// until the walk leaves the bundle or the page is the last.
func (r *Repo) relinkCandidates(ctx context.Context, slug, path string) ([]RelinkSource, error) {
	prefix := slug + "/"
	var sources []RelinkSource
	after := ""
	for ended := false; !ended; {
		rows, err := r.Rows(ctx, NewPage(helixdb.LabelConcept).
			After(propKey, prefix+after).Asc(propKey).Limit(listingPage).Props(linkPathProps...))
		if err != nil {
			return nil, opErr("relink sources", err)
		}
		for i := range rows {
			if !strings.HasPrefix(rows[i].Str(propKey), prefix) {
				ended = true // the walk left the bundle
				break
			}
			after = rows[i].Str(propPath)
			if err := rows[i].Err(); err != nil {
				return nil, opErr("relink sources", err)
			}
			if slices.Contains(rows[i].Strs("link_paths"), path) {
				sources = append(sources, RelinkSource{ID: rows[i].ID(), Key: rows[i].Str(propKey), Path: after, Version: rows[i].Int(propVersion)})
			}
		}
		if len(rows) < listingPage {
			ended = true
		}
	}
	return sources, nil
}

// sourcesWithFiles is the candidates with their files: one request, by
// their ids. A source whose file did not come back keeps an empty one, as
// before.
func (r *Repo) sourcesWithFiles(ctx context.Context, sources []RelinkSource) ([]RelinkSource, error) {
	// The files of the candidates, in one request.
	ids := make([]int64, len(sources))
	for i := range sources {
		ids[i] = sources[i].ID
	}
	q := helix.ReadQuery("relink_files")
	found := q.ParamArray("ids", ids, helix.ParamTypeI64())
	q.VarAs("files", helix.G().N(helix.NodeParam(found.Name)).ValueMap(propID, propContent))
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("files"), &out); err != nil {
		return nil, opErr("relink sources", err)
	}
	files, err := Rows(out["files"])
	if err != nil {
		return nil, opErr("relink sources", err)
	}
	content := make(map[int64]string, len(files))
	for i := range files {
		content[files[i].ID()] = files[i].Str(propContent)
		if err := files[i].Err(); err != nil {
			return nil, opErr("relink sources", err)
		}
	}
	for i := range sources {
		sources[i].Content = content[sources[i].ID]
	}
	return sources, nil
}

// sourceOf is a relink's row as the pass answers it.
func sourceOf(row *Row) (RelinkSource, error) {
	s := RelinkSource{ID: row.ID(), Key: row.Str(propKey), Path: row.Str(propPath), Version: row.Int(propVersion), Content: row.Str(propContent)}
	return s, row.Err()
}

// RelinkTo makes a concept's links again from links: its LINKS edges are
// dropped, and every link whose target is stored — looked up by its key,
// `bundle + "/" + path` — becomes an edge of its kind; a target that is not
// there is not an edge. A link of the kind has_note is no LINKS edge: the
// concept's incoming HAS_NOTE edges go, and the one from the task the link
// names — a Task of the bundle at that key, and nothing else — is made
// again, from the task to the concept. The request is the concept's lane at
// the version the file was read at: a concept rewritten meanwhile made its
// own links, and nothing is written (relinked false). The node is touched
// too — its link_paths are set again — so two link writers conflict and one
// is sent again, instead of duplicating an edge. No audit row, no lease: the
// pass draws what the stored files say. edges is how many LINKS edges the
// concept has now — what CountLinks counts over a bundle; the task's
// HAS_NOTE edge is none of the answer.
//
// A pass over many sources is a sequence of requests (doc.go): every request
// but the last Unawaited, the last awaited. RelinkBundle sends one so.
func (r *Repo) RelinkTo(ctx context.Context, src RelinkSource, links []LinkInput, opts ...SendOption) (edges int, relinked bool, err error) {
	// A link twice is one edge; link_paths is what they name, each path once.
	seen := make(map[LinkInput]bool, len(links))
	named := make(map[string]bool, len(links))
	rows := make([]map[string]any, 0, len(links))
	task := "" // the task the file names; "" when it names none
	for _, l := range links {
		if !seen[l] {
			seen[l] = true
			switch {
			case l.Kind != okf.EdgeHasNote:
				rows = append(rows, map[string]any{propKind: l.Kind, propKey: src.bundleKey(l.Path)})
			case task == "":
				task = l.Path // one edge, of the first task named
			}
		}
		named[l.Path] = true
	}
	paths := slices.Sorted(maps.Keys(named))
	w := newWrite("relink")
	w.Lookup("c", helixdb.LabelConcept, propKey, w.Str("_source_key", src.Key))
	w.When("u", "c", Of("c", helix.PredEq(propVersion, w.I64("_expected", int64(src.Version)))))
	w.DropEdges("old", "u", "u", helixdb.EdgeLinks)
	// The edge of the task the file named before goes; it is made again below when it names one.
	w.When("old_notes", "u", helix.G().N(helix.NodeVar("u")).InE(helixdb.EdgeHasNote).Drop())
	w.Set("t", "u", "u", helix.Props{helix.Prop("link_paths", w.Strs("_link_paths", paths))})
	w.Rows("links", rows, helix.ParamTypeObjectFields(map[string]helix.QueryParamType{
		propKind: helix.ParamTypeString(), propKey: helix.ParamTypeString(),
	}))
	w.Each("links", func(b *writeBody) {
		b.Bind("t", helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq(propKey, helix.ExprParam(propKey))))
		b.When("e", "t", helix.G().N(helix.NodeVar("u")).AddE(helixdb.EdgeLinks, helix.NodeVar("t"),
			helix.Props{helix.Prop(propKind, helix.ExprParam(propKind))}))
	})
	if task != "" {
		// The task the file names is a Task at that key, alone: another type there is a dangling target.
		w.When("tk", "u", helix.G().NWithLabelWhere(helixdb.LabelConcept, helix.SourceEq(propKey, w.Str("_task_key", src.bundleKey(task)))).
			Where(helix.PredEq(propType, okf.TaskType)))
		w.When("note_edge", "tk", helix.G().N(helix.NodeVar("tk")).AddE(helixdb.EdgeHasNote, helix.NodeVar("u"), nil))
		// The node's own id orders the journal, newest last: set as the entry first gains its edge, kept after.
		w.When("nid", "tk", Of("u", helix.PredNot(helix.PredHasKey("nid"))))
		w.When("nid_set", "nid", helix.G().N(helix.NodeVar("nid")).SetProperty("nid", helix.ExprID()))
	}
	// The links the concept has now: as many rows as there are edges. The
	// task's HAS_NOTE edge is made above and is none of the answer: it is no
	// LINKS edge, and the answer measures what CountLinks measures, so an
	// import that changed nothing finds the same count before the pass.
	w.Bind("made", helix.G().N(helix.NodeVar("u")).Out(helixdb.EdgeLinks).ValueMap(propID))
	ans, err := r.Send(ctx, w, opts...)
	if err != nil {
		return 0, false, fmt.Errorf("relink %s: %w", src.Path, err)
	}
	if !ans.Has("u") {
		return 0, false, nil // a source rewritten meanwhile: its own write made its links
	}
	return ans.Len("made"), true, nil
}

// bundleKey is the key of a link's target: the same bundle as the source's.
func (s RelinkSource) bundleKey(path string) string {
	slug, _, _ := strings.Cut(s.Key, "/")
	return slug + "/" + path
}

// RelinkBundle is the relink pass of a bundle: every source RelinkSources
// lists is linked again from the links that linksOf reads in its file — the
// caller's parser, for the store reads no OKF. edges is how many links
// became edges.
//
// A pass of its own is a sequence (doc.go): every request Unawaited but the
// last, which is awaited and makes them all durable; a pass that stops on an
// error leaves what came before it to the next awaited write of the process.
// A caller whose own sequence goes on — an import, whose last request is its
// audit row — hands Unawaited, and every request of the pass goes unawaited
// under that row.
func (r *Repo) RelinkBundle(ctx context.Context, slug, path string, linksOf func(RelinkSource) ([]LinkInput, error), opts ...SendOption) (edges int, err error) {
	sources, err := r.RelinkSources(ctx, slug, path)
	if err != nil {
		return 0, err
	}
	cfg := sendConfig{await: true}
	for _, opt := range opts {
		opt(&cfg)
	}
	for i, src := range sources {
		links, err := linksOf(src)
		if err != nil {
			return edges, fmt.Errorf("relink %s: %w", src.Path, err)
		}
		var mode []SendOption
		switch {
		case !cfg.await:
			mode = opts // the caller's: Unawaited, on every request
		case i < len(sources)-1:
			mode = []SendOption{Unawaited()}
		}
		n, _, err := r.RelinkTo(ctx, src, links, mode...)
		if err != nil {
			return edges, err
		}
		edges += n
	}
	return edges, nil
}

// CountLinks returns how many LINKS edges leave the concepts of the bundle,
// whoever made them: one count, alone in its request. A read an import makes
// before it links the bundle again, to know how many of the links the pass
// made. An unknown bundle has none.
func (r *Repo) CountLinks(ctx context.Context, bundleID string) (int, error) {
	const op = "count links"
	q := helix.ReadQuery("count_links")
	bundle := q.ParamString("bundle", bundleID)
	q.VarAs("n", helix.G().NWithLabelWhere(helixdb.LabelBundle, helix.SourceEq("id", bundle)).
		Out(helixdb.EdgeHasConcept).OutE(helixdb.EdgeLinks).Count())
	var out map[string]json.RawMessage
	if err := r.read(ctx, q.Returning("n"), &out); err != nil {
		return 0, opErr(op, err)
	}
	n, err := countOf(out["n"])
	if err != nil {
		return 0, fmt.Errorf("%s: %w", op, err)
	}
	return int(n), nil
}
