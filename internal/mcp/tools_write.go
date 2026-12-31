package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

type putInput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Content string `json:"content"`
	// ExpectedVersion is nil when absent (no check), 0 for create-only, n for
	// the stored version the write expects.
	ExpectedVersion *int `json:"expected_version"`
	// Items is the list: up to maxStoreItems concepts stored in one request, all or nothing. Nil when
	// absent — a call gives the list or the single shape, never both.
	Items []putItemInput `json:"items"`
}

// putItemInput is one concept of memory_store's list, named as the single shape names one.
type putItemInput struct {
	Path            string `json:"path"`
	Content         string `json:"content"`
	ExpectedVersion *int   `json:"expected_version"`
}

// putStored is one stored concept as memory_store answers its write: the single shape's answer, and — the
// bundle said once for the list — an item of a list's.
type putStored struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	Created   bool   `json:"created"`
	Status    string `json:"status"`
	TrustTier string `json:"trust_tier"`
	// Changed is false when the write stored nothing — the same content put again, a retried write
	// whose answer was lost: a success, not a conflict.
	Changed bool `json:"changed"`
	// Lint counts what the linter found in what was stored, errors and warnings; absent when it found
	// neither. A warning costs the write nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
	// Near is the mirror of a create: the concepts of the bundle nearest to the new one, so a writer
	// updates one instead of writing beside it. Absent when the write updated, when the bundle holds
	// nothing near, and never on a write that changed nothing.
	Near *nearView `json:"near,omitempty"`
	// Warning stands beside near when a concept of it is at the bound of a near-duplicate or closer in the vector
	// mode alone: the ids and the scores of those, the nearest first, and a sentence. A warning, never a refusal:
	// the write is stored.
	Warning *storeWarning `json:"warning,omitempty"`
	// BundleCreated is true when the write made the bundle — it stood nowhere before the write; absent where
	// the bundle stood.
	BundleCreated bool `json:"bundle_created,omitempty"`
	// DanglingLinks is the paths the links of the content name that lead nowhere — no concept of the base stands at
	// them, as the relink pass resolves them; absent when every link resolves. The write is stored: a missing target
	// is the linter's to count — an info, or a warning where a mapped field names it — never a refusal.
	DanglingLinks []string `json:"dangling_links,omitempty"`
}

type putOutput struct {
	Bundle string `json:"bundle"`
	putStored
	// Stored is the answer of a list: each concept as the single write answers one. Absent on the single
	// shape, whose answer is as it was.
	Stored []putStored `json:"stored,omitempty"`
	// Truncated says the byte budget left something out. On a list, its last items: every item is stored, and
	// memory_get names the version of one the answer does not. On the single shape, the last paths of its
	// dangling_links: the write is stored, and okf_lint names every target.
	Truncated bool `json:"truncated,omitempty"`
}

// editInput mirrors the service's Edit field by field, in snake_case.
type editInput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Section string `json:"section"`
	Content string `json:"content"`
	Append  bool   `json:"append"`
	Delete  bool   `json:"delete"`
	Rename  string `json:"rename"`
	// Find substitutes a literal text inside the section; it takes ReplaceWith alone.
	Find string `json:"find"`
	// ReplaceWith is nil when absent — refused beside Find; an empty string removes the text.
	ReplaceWith *string `json:"replace_with"`
	// All replaces every occurrence of Find.
	All bool `json:"all"`
	// Set gives one key of the frontmatter its value, as the caller wrote it; nil when absent.
	Set map[string]string `json:"set"`
	// Clear removes the key of the frontmatter it names; empty: absent.
	Clear string `json:"clear"`
	// Move carries the section's block up, down or — with Under — under another parent; empty: absent.
	Move string `json:"move"`
	// Under is the new parent's heading, as Section names one; it goes with Move "under" alone; empty: absent.
	Under string `json:"under"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
	// Items is the batch: up to maxEditItems edits in one call, each one edit as the single form takes it, each
	// its own write. Nil when absent — a call gives the list or the single shape, never both.
	Items []editItemInput `json:"items"`
}

// editItemInput is one item of memory_edit's batch: one edit exactly as the single form takes it, the bundle
// said once for the batch.
type editItemInput struct {
	Path            string            `json:"path"`
	Section         string            `json:"section"`
	Content         string            `json:"content"`
	Append          bool              `json:"append"`
	Delete          bool              `json:"delete"`
	Rename          string            `json:"rename"`
	Find            string            `json:"find"`
	ReplaceWith     *string           `json:"replace_with"`
	All             bool              `json:"all"`
	Set             map[string]string `json:"set"`
	Clear           string            `json:"clear"`
	Move            string            `json:"move"`
	Under           string            `json:"under"`
	ExpectedVersion *int              `json:"expected_version"`
}

// input is the item as the single form takes an edit: the same arguments under the batch's bundle, so the single
// form's own checks, refusal and write read them.
func (it *editItemInput) input(bundle string) editInput {
	return editInput{Bundle: bundle, Path: it.Path, Section: it.Section, Content: it.Content, Append: it.Append, Delete: it.Delete,
		Rename: it.Rename, Find: it.Find, ReplaceWith: it.ReplaceWith, All: it.All, Set: it.Set, Clear: it.Clear,
		Move: it.Move, Under: it.Under, ExpectedVersion: it.ExpectedVersion}
}

// editOutput is what an edit answers: where it landed, the version after
// it, and whether anything changed — an edit that re-applies the text
// already there writes nothing and says so.
type editOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Version int    `json:"version"`
	Changed bool   `json:"changed"`
	// Op is what was done: replace, append, delete, rename, substitute, frontmatter or move.
	Op string `json:"op"`
	// Replaced is how many occurrences a substitute changed, one or more; absent on the other operations.
	Replaced int `json:"replaced,omitempty"`
	// Renamed is what a move answered: the heading paths that changed, the moved section first and its
	// subsections after; absent on the other operations and on a move that changed no path.
	Renamed []service.RenamedPath `json:"renamed,omitempty"`
	// Key is the frontmatter's key a set or a clear addressed; absent on the other operations.
	Key string `json:"key,omitempty"`
	// Lint is as on memory_store: what the linter found in the file as the
	// edit left it, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
	// Edited is the answer of a batch: one entry per item, in the items' order. Absent on the single shape,
	// whose answer is as it was.
	Edited []editEntryOutput `json:"edited,omitempty"`
	// Truncated says the byte budget left entries out, from the end: every item was made as it was asked, and
	// memory_get reads a path the answer does not name.
	Truncated bool `json:"truncated,omitempty"`
}

// editEntryOutput is one item of memory_edit's batch as it is answered: the path, the version after the edit,
// whether anything changed and what was done — or, on an item the single form refuses, its path and the refusal's
// text as the single form words it, with changed false and no version and no op: nothing was written.
type editEntryOutput struct {
	Path    string `json:"path"`
	Version int    `json:"version,omitzero"`
	Changed bool   `json:"changed"`
	Op      string `json:"op,omitzero"`
	Error   string `json:"error,omitzero"`
}

// deprecateInput is the tool's two forms: one concept — path, with superseded_by and expected_version — or a filter,
// memory_search's choosing arguments under their own names, with confirm. The handler reads which form a call takes.
type deprecateInput struct {
	Bundle       string `json:"bundle"`
	Path         string `json:"path"`
	SupersededBy string `json:"superseded_by"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int     `json:"expected_version"`
	Type            string   `json:"type"`
	Tags            []string `json:"tags"`
	// TagsMatch names how Tags keeps: all — every tag of the list; absent or any — one of them is enough.
	TagsMatch       string            `json:"tags_match"`
	PathPrefix      string            `json:"path_prefix"`
	Stale           store.StaleFilter `json:"stale"`
	CreatedAfter    *string           `json:"created_after"`
	CreatedBefore   *string           `json:"created_before"`
	UpdatedAfter    *string           `json:"updated_after"`
	UpdatedBefore   *string           `json:"updated_before"`
	ExcludePrefixes []string          `json:"exclude_path_prefixes"`
	Source          *string           `json:"source"`
	GeneratedAfter  *string           `json:"generated_after"`
	GeneratedBefore *string           `json:"generated_before"`
	Where           map[string]string `json:"where"`
	Confirm         bool              `json:"confirm"`
}

// deprecateOneOutput is the one-concept form's answer, as it always was.
type deprecateOneOutput struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	SupersededBy string `json:"superseded_by"`
	Version      int    `json:"version"`
	// Changed is false when the concept was deprecated already.
	Changed bool `json:"changed"`
}

// deprecateOutput is the tool's answer: one concept's — the embedded form, its keys after the bundle — or, by a filter,
// the dry run's (count, the first paths, truncated, cap) or the confirm's (deprecated, already, the first paths written,
// stopped when a write failed). The filter form's keys are pointers: absent in the one-concept form's bytes, and present
// at zero in its own.
type deprecateOutput struct {
	Bundle string `json:"bundle"`
	*deprecateOneOutput
	Count      *int                   `json:"count,omitempty"`
	Paths      *[]string              `json:"paths,omitempty"`
	Truncated  *bool                  `json:"truncated,omitempty"`
	Cap        *int                   `json:"cap,omitempty"`
	Deprecated *int                   `json:"deprecated,omitempty"`
	Already    *int                   `json:"already,omitempty"`
	Stopped    *service.DeprecateStop `json:"stopped,omitempty"`
}

type restoreInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
}

// restoreOutput is the concept as it stands after the restore. It carries no content: the tool answers the
// fact, and memory_get reads the concept.
type restoreOutput struct {
	Bundle  string `json:"bundle"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Version int    `json:"version"`
}

// moveInput is memory_move's input: the bundle, the concept's old path and its new one.
type moveInput struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	To     string `json:"to"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
}

// moveOutput is what a move answers: the old and the new path, the new path's version, and how many other
// documents were written to name the new path.
type moveOutput struct {
	Bundle   string `json:"bundle"`
	From     string `json:"from"`
	To       string `json:"to"`
	Version  int    `json:"version"`
	Relinked int    `json:"relinked"`
	// Lint is as on memory_store: what the linter found in the moved file, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
}

// mergeInput is memory_merge's input: the bundle, the path kept and the path dropped — or `items`, the batch.
type mergeInput struct {
	Bundle string `json:"bundle"`
	Keep   string `json:"keep"`
	Drop   string `json:"drop"`
	// ExpectedVersion is nil when absent; the schema's minimum is 1.
	ExpectedVersion *int `json:"expected_version"`
	// Items is the batch: up to maxMergeItems pairs in one call, each one merge as the single form takes it, each
	// its own sequence of writes. Nil when absent — a call gives the pair or the list, never both.
	Items []mergeItemInput `json:"items"`
}

// mergeItemInput is one pair of memory_merge's batch, named as the single shape names one.
type mergeItemInput struct {
	Keep            string `json:"keep"`
	Drop            string `json:"drop"`
	ExpectedVersion *int   `json:"expected_version"`
}

// input is the pair as the single form takes a merge: the same arguments under the batch's bundle, so the single
// form's own checks, refusals and writes read them.
func (it *mergeItemInput) input(bundle string) mergeInput {
	return mergeInput{Bundle: bundle, Keep: it.Keep, Drop: it.Drop, ExpectedVersion: it.ExpectedVersion}
}

// mergeOutput is what a merge answers: the two paths, the kept path's version, how many blocks it took, the heading
// paths it already had, and how many other documents were written to name the kept path.
type mergeOutput struct {
	Bundle   string   `json:"bundle"`
	Keep     string   `json:"keep"`
	Drop     string   `json:"drop"`
	Version  int      `json:"version"`
	Sections int      `json:"sections"`
	Standing []string `json:"standing"`
	Relinked int      `json:"relinked"`
	// Lint is as on memory_store: what the linter found in the kept file, absent when nothing.
	Lint *service.LintCounts `json:"lint,omitempty"`
	// Merged is the answer of a batch: one entry per pair, in the items' order. Absent on the single shape,
	// whose answer is as it was.
	Merged []mergeEntryOutput `json:"merged,omitempty"`
	// Truncated says the byte budget left entries out, from the end: every pair was merged as it was asked, and
	// memory_get reads a path the answer does not name.
	Truncated bool `json:"truncated,omitempty"`
}

// mergeEntryOutput is one pair of memory_merge's batch as it is answered: the two paths and what the single form
// answers for them — or, on a pair the single form refuses, its two paths and the refusal's text as the single form
// words it, with no version, no count: nothing was written.
type mergeEntryOutput struct {
	Keep     string              `json:"keep"`
	Drop     string              `json:"drop"`
	Version  int                 `json:"version,omitzero"`
	Sections int                 `json:"sections,omitzero"`
	Standing []string            `json:"standing,omitzero"`
	Relinked int                 `json:"relinked,omitzero"`
	Lint     *service.LintCounts `json:"lint,omitempty"`
	Error    string              `json:"error,omitzero"`
}

// writeOptions is a write's expected_version in the service's terms: absent
// is no check, 0 creates only, n must be the stored version.
func writeOptions(expected *int) ([]service.WriteOption, error) {
	switch {
	case expected == nil:
		return nil, nil
	case *expected < 0:
		return nil, fmt.Errorf("%w: %d; 0 creates only, a stored version is 1 or more", service.ErrInvalidVersion, *expected)
	case *expected == 0:
		return []service.WriteOption{service.MustNotExist()}, nil
	}
	return []service.WriteOption{service.ExpectVersion(*expected)}, nil
}

// maxStoreItems is how many concepts memory_store's list takes: one request, all or nothing.
const maxStoreItems = 16

// put is memory_store: one concept, or a list of them — the single shape's answer is as it was.
func (s *Server) put(ctx context.Context, _ *gomcp.CallToolRequest, in putInput) (*gomcp.CallToolResult, putOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out putOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if in.Items == nil {
		return s.putOne(ctx, tok, &in)
	}
	return s.putMany(ctx, tok, &in)
}

// putOne is memory_store's single shape.
func (s *Server) putOne(ctx context.Context, tok *store.Token, in *putInput) (*gomcp.CallToolResult, putOutput, error) {
	var out putOutput
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_store", "%v", err), out, nil
	}
	if errs := s.lintErrors(in.Path, in.Content); len(errs) > 0 {
		return s.lintRefusal(service.NormalizePath(in.Path), errs, 0, 0), out, nil
	}
	v, created, err := s.svc.PutConcept(ctx, tok, in.Bundle, in.Path, in.Content, opts...)
	if err != nil {
		return orFail(s.missingVersion(ctx, in, err), "memory_store", s.conflict(in.Path, err)), out, nil
	}
	out = putOutput{Bundle: v.Bundle, putStored: s.storedOf(ctx, tok, v, created)}
	s.fitDangling(&out)
	return nil, out, nil
}

// putMany is memory_store's list: each concept prepared as the single write prepares one, all of them
// stored in ONE request — a refused item stores none. The refusal names the item's place in the list
// and its path, and words its reason as the single write words the same one: never a content.
func (s *Server) putMany(ctx context.Context, tok *store.Token, in *putInput) (*gomcp.CallToolResult, putOutput, error) {
	var out putOutput
	var where string // the first item the linter refuses, as itemRefusal words an item
	switch {
	case in.Path != "" || in.Content != "" || in.ExpectedVersion != nil:
		return invalid("memory_store", "items takes the list alone: a concept's path, content and expected_version go in its item"), out, nil
	case len(in.Items) == 0 || len(in.Items) > maxStoreItems:
		return invalid("memory_store", "items takes 1 to %d concepts, not %d", maxStoreItems, len(in.Items)), out, nil
	}
	// The first item the linter answers with an error refuses the list; the errors of the items after it
	// are counted in the refusal and never printed.
	var firstErrs []okf.Finding
	elsewhere, elsewhereN := 0, 0
	list := make([]service.ConceptWrite, 0, len(in.Items))
	for i := range in.Items {
		it := &in.Items[i]
		opts, err := writeOptions(it.ExpectedVersion)
		if err != nil {
			return invalid("memory_store", "item %d of %d (%s): %v", i+1, len(in.Items), it.Path, err), out, nil
		}
		if errs := s.lintErrors(it.Path, it.Content); len(errs) > 0 {
			if firstErrs == nil {
				firstErrs = errs
				where = fmt.Sprintf("item %d of %d (%s)", i+1, len(in.Items), service.NormalizePath(it.Path))
			} else {
				elsewhere, elsewhereN = elsewhere+len(errs), elsewhereN+1
			}
		}
		list = append(list, service.ConceptWrite{Path: it.Path, Content: it.Content, Opts: opts})
	}
	if firstErrs != nil {
		return s.lintRefusal(where, firstErrs, elsewhere, elsewhereN), out, nil
	}
	views, err := s.svc.PutConcepts(ctx, tok, in.Bundle, list)
	if err != nil {
		return fail("memory_store", s.itemRefusal(len(list), err)), out, nil
	}
	out = putOutput{Bundle: views[0].Bundle, Stored: make([]putStored, 0, len(views))}
	for _, v := range views {
		out.Stored = append(out.Stored, s.storedOf(ctx, tok, v, v.Created))
	}
	s.fitList(&out)
	return nil, out, nil
}

// nearCutReason is what near says when the byte budget took its hits: the concepts are stored.
const nearCutReason = "cut by the byte budget"

// fitList brings a list's answer within the byte budget: near goes first, from the last item that has
// one — a mirror of a create, never the write's own answer — and under a budget no list of that size
// fits, the items from the end, which truncated says.
func (s *Server) fitList(out *putOutput) {
	for i := len(out.Stored) - 1; i >= 0 && !s.fits(out); i-- {
		if n := out.Stored[i].Near; n != nil && len(n.Related) > 0 {
			*out.Stored[i].Near = nearView{Mode: n.Mode, Fallback: nearCutReason, Related: []nearHit{}}
			out.Stored[i].Warning = nil // the warning is the mirror's: it goes with the hits it was read from
		}
	}
	if !s.fits(out) {
		whole := out.Stored
		out.Stored = fitRows(s, whole, func(kept []putStored) any { c := *out; c.Stored = kept; return &c })
		out.Truncated = len(out.Stored) < len(whole)
	}
}

// fitDangling brings the single shape's answer within the byte budget when its dangling links are what is over
// it: the paths go from the end — the longest prefix whose answer fits, in the order of the file — and truncated
// says that paths went, so the ones kept are never read as the whole. Nothing else of the answer is cut: each of
// its other parts is bounded on its own.
func (s *Server) fitDangling(out *putOutput) {
	if s.fits(out) || len(out.DanglingLinks) == 0 {
		return
	}
	whole := out.DanglingLinks
	// The answer is measured with its truncated in place: a cut one carries the key, and is the larger for it.
	out.DanglingLinks = fitRows(s, whole, func(kept []string) any {
		c := *out
		c.DanglingLinks, c.Truncated = kept, len(kept) < len(whole)
		return &c
	})
	out.Truncated = len(out.DanglingLinks) < len(whole)
}

// itemRefusal words the refusal of one item of a list: its place in the list (the first is 1) and its
// path, then the reason as the single write words the same refusal. An error no item owns is the list's own.
func (s *Server) itemRefusal(of int, err error) error {
	var item *service.ItemError
	if !errors.As(err, &item) || item.Index < 0 || item.Index >= of {
		return err
	}
	reason := s.conflict(item.Path, item.Err)
	if strings.HasPrefix(reason.Error(), item.Path+" ") {
		return fmt.Errorf("item %d of %d: %w", item.Index+1, of, reason) // the reason names the path itself
	}
	return fmt.Errorf("item %d of %d (%s): %w", item.Index+1, of, item.Path, reason)
}

// storedOf is one stored concept as memory_store answers it: the view, the lint counts, and near on a
// created path.
func (s *Server) storedOf(ctx context.Context, tok *store.Token, v *service.ConceptView, created bool) putStored {
	st := putStored{Path: v.Path, Version: v.Version, Created: created, Status: v.Status, TrustTier: v.TrustTier, Changed: v.Changed}
	st.Lint = s.lintCounts(v)
	st.BundleCreated, st.DanglingLinks = v.BundleCreated, v.Dangling
	if created {
		st.Near, st.Warning = s.storeNear(ctx, tok, v)
	}
	return st
}

func (s *Server) deprecate(ctx context.Context, req *gomcp.CallToolRequest, in deprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out deprecateOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	keys := suppliedOf(req)
	if res := deprecateFormRefused(keys); res != nil {
		return res, out, nil
	}
	if !keys["path"] {
		return s.deprecateByFilter(ctx, tok, &in)
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_deprecate", "%v", err), out, nil
	}
	v, err := s.svc.DeprecateConcept(ctx, tok, in.Bundle, in.Path, in.SupersededBy, opts...)
	if err != nil {
		return orFail(s.notFound(ctx, "memory_deprecate", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err), "memory_deprecate", s.conflict(in.Path, err)), out, nil
	}
	out = deprecateOutput{Bundle: v.Bundle, deprecateOneOutput: &deprecateOneOutput{Path: v.Path, Status: v.Status, SupersededBy: v.SupersededBy, Version: v.Version, Changed: v.Changed}}
	return nil, out, nil
}

// suppliedOf names the arguments a call carries, whatever their values: a form is told by presence — the arguments
// as they were sent, read before anything else. Arguments that cannot be read name none: the call is then the
// filter form without a filter, refused before any write.
func suppliedOf(req *gomcp.CallToolRequest) map[string]bool {
	keys := map[string]bool{}
	if req == nil || req.Params == nil {
		return keys
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(req.Params.Arguments, &raw) != nil {
		return keys
	}
	for name := range raw {
		keys[name] = true
	}
	return keys
}

// deprecateFormRefused says whether a call is neither of the tool's forms, by the keys it supplies and never by
// their values: a concept's path with any argument of the filter or with confirm — true or false —, or the filter
// with a replacement or a version, one concept's alone, an empty string as much as a name. Each is refused before
// anything is read, naming no value. A filter argument whose value narrows nothing is read by the service as no
// filter, and refused there before the listing.
func deprecateFormRefused(keys map[string]bool) *gomcp.CallToolResult {
	if keys["path"] {
		for _, name := range deprecateChoosing {
			if keys[name] {
				return invalid("memory_deprecate", "path takes no filter argument: name one concept, or a filter without a path")
			}
		}
		if keys["confirm"] {
			return invalid("memory_deprecate", "confirm goes with a filter; one concept is deprecated as it is named")
		}
		return nil
	}
	if keys["superseded_by"] || keys["expected_version"] {
		return invalid("memory_deprecate", "a replacement is one concept's; the version is read as each concept stands")
	}
	return nil
}

// deprecateFilter is the filter form's choosing arguments as memory_search's input spells them, so the one reading
// of the search's bounds — searchQuery — reads them: every bound asked again, as the schema enforces none.
func deprecateFilter(in *deprecateInput) searchInput {
	return searchInput{Bundle: in.Bundle, Type: in.Type, Tags: in.Tags, TagsMatch: in.TagsMatch, PathPrefix: in.PathPrefix, Stale: in.Stale,
		CreatedAfter: in.CreatedAfter, CreatedBefore: in.CreatedBefore, UpdatedAfter: in.UpdatedAfter, UpdatedBefore: in.UpdatedBefore,
		ExcludePathPrefixes: in.ExcludePrefixes, Source: in.Source, GeneratedAfter: in.GeneratedAfter, GeneratedBefore: in.GeneratedBefore, Where: in.Where}
}

// deprecateByFilter is the filter form: a dry run, or the confirm's sequence of writes, through the service; the
// refusals are the service's, in its own words. Both answers fit the byte budget on paths — the longest prefix
// whose whole answer fits: the dry run keeps the count, the cap and truncated, true when a path was dropped by the
// twenty or by the budget; the confirm keeps deprecated, already and stopped.
func (s *Server) deprecateByFilter(ctx context.Context, tok *store.Token, in *deprecateInput) (*gomcp.CallToolResult, deprecateOutput, error) {
	var out deprecateOutput
	f := deprecateFilter(in)
	q, res := searchQuery("memory_deprecate", &f, 0)
	if res != nil {
		return res, out, nil
	}
	r, err := s.svc.DeprecateMany(ctx, tok, q, in.Confirm)
	if err != nil {
		return fail("memory_deprecate", err), out, nil
	}
	paths := r.Paths
	if paths == nil {
		paths = []string{}
	}
	out.Bundle = r.Bundle
	if !in.Confirm {
		truncated := true
		kept := fitRows(s, paths, func(rows []string) any {
			return deprecateOutput{Bundle: r.Bundle, Count: &r.Count, Paths: &rows, Truncated: &truncated, Cap: &r.Cap}
		})
		cut := r.Truncated || len(kept) < len(paths)
		out.Count, out.Paths, out.Truncated, out.Cap = &r.Count, &kept, &cut, &r.Cap
		return nil, out, nil
	}
	kept := fitRows(s, paths, func(rows []string) any {
		return deprecateOutput{Bundle: r.Bundle, Deprecated: &r.Deprecated, Already: &r.Already, Paths: &rows, Stopped: r.Stopped}
	})
	out.Deprecated, out.Already, out.Paths, out.Stopped = &r.Deprecated, &r.Already, &kept, r.Stopped
	return nil, out, nil
}

// restore brings a concept back from the trash by the service's door, which writes the audit row itself:
// the tool adds none. A path not in the trash is as an unknown one, and a base the token may not write
// as an unknown one. A path that is live is the write's conflict, in the words a restore leaves room for:
// there is nothing to bring back.
func (s *Server) restore(ctx context.Context, _ *gomcp.CallToolRequest, in restoreInput) (*gomcp.CallToolResult, restoreOutput, error) {
	var out restoreOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	v, err := s.svc.RestoreConcept(ctx, tok, in.Bundle, in.Path)
	if err != nil {
		if res := s.notFound(ctx, "memory_restore", in.Bundle, in.Path, "the trash holds what a delete took; memory_search or memory_list shows the paths of "+in.Bundle, err); res != nil {
			return res, out, nil
		}
		if stored, expected, ok := service.StoredVersion(err); ok && expected == 0 {
			return fail("memory_restore", fmt.Errorf("%s is live, at version %d: nothing to bring back — memory_get reads it", service.NormalizePath(in.Path), stored)), out, nil
		}
		return fail("memory_restore", err), out, nil
	}
	out = restoreOutput{Bundle: v.Bundle, Path: v.Path, Status: v.Status, Version: v.Version}
	return nil, out, nil
}

// move renames a concept by the service's door, which writes every audit row itself: the tool adds none. The old
// path not there is as an unknown one; a version conflict is worded as every write's — the target standing with
// another content as a creation refused; every other refusal is the service's own words: a path that is not a
// concept's, a Task, a document naming the concept by a field a move does not rewrite. A run that stopped after it
// changed something is the service's error too, and the same call again takes the move up.
func (s *Server) move(ctx context.Context, _ *gomcp.CallToolRequest, in moveInput) (*gomcp.CallToolResult, moveOutput, error) {
	var out moveOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_move", "%v", err), out, nil
	}
	r, err := s.svc.MoveConcept(ctx, tok, in.Bundle, in.Path, in.To, opts...)
	if err != nil {
		if res := s.notFound(ctx, "memory_move", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err); res != nil {
			return res, out, nil
		}
		return fail("memory_move", s.moveConflict(in.Path, in.To, err)), out, nil
	}
	out = moveOutput{Bundle: r.Bundle, From: r.From, To: r.To, Version: r.Version, Relinked: r.Relinked}
	out.Lint = s.lintCounts(&service.ConceptView{Path: r.To, Content: r.Content})
	return nil, out, nil
}

// moveConflict words a move's two version conflicts: the old path's as every write's, and the target's — the
// target stands with another content, and memory_get reads it before another path is chosen. Any other error is
// answered as it is.
func (s *Server) moveConflict(from, to string, err error) error {
	conflict, ok := errors.AsType[*store.VersionConflictError](err)
	if !ok {
		return err
	}
	if conflict.MustNotExist {
		return fmt.Errorf("the target %s stands, at version %d; memory_get reads it — name another path", service.NormalizePath(to), conflict.Stored)
	}
	return s.conflict(from, err)
}

// merge joins two documents by the service's door, which writes every audit row itself: the tool adds none. A path
// not there is as an unknown one — the one the service names, read again; a version conflict is worded as every write's;
// every other refusal is the service's own words: a path that is not a concept's, a Task as either side, a document
// naming the dropped concept by a field a merge does not rewrite. A run that stopped after it changed something is the
// service's error too, and the same call again takes the merge up. The scope is asked once, before anything; `items`
// is the batch, each pair through the single form's own door.
func (s *Server) merge(ctx context.Context, _ *gomcp.CallToolRequest, in mergeInput) (*gomcp.CallToolResult, mergeOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out mergeOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if in.Items == nil {
		return s.mergeOne(ctx, tok, &in)
	}
	return s.mergeMany(ctx, tok, &in)
}

// mergeOne is memory_merge's single shape.
func (s *Server) mergeOne(ctx context.Context, tok *store.Token, in *mergeInput) (*gomcp.CallToolResult, mergeOutput, error) {
	var out mergeOutput
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_merge", "%v", err), out, nil
	}
	r, err := s.svc.MergeConcept(ctx, tok, in.Bundle, in.Keep, in.Drop, opts...)
	if err != nil {
		if res := s.mergeNotFound(ctx, in, err); res != nil {
			return res, out, nil
		}
		return fail("memory_merge", s.conflict(service.NormalizePath(in.Keep), err)), out, nil
	}
	out = mergeOutput{Bundle: r.Bundle, Keep: r.Keep, Drop: r.Drop, Version: r.Version, Sections: r.Sections, Standing: r.Standing, Relinked: r.Relinked}
	if out.Standing == nil {
		out.Standing = []string{}
	}
	out.Lint = s.lintCounts(&service.ConceptView{Path: r.Keep, Content: r.Content})
	return nil, out, nil
}

// mergeNotFound words a merge's not-found: the dropped path is read again when the service's error is a not-found, so
// the path that is not there is the one named — the kept one when both stand. Any other error answers nil.
func (s *Server) mergeNotFound(ctx context.Context, in *mergeInput, err error) *gomcp.CallToolResult {
	if !errors.Is(err, service.ErrNotFound) {
		return nil
	}
	missing := in.Keep
	if _, readErr := s.svc.GetConcept(ctx, s.token(ctx), in.Bundle, in.Drop); readErr != nil && errors.Is(readErr, service.ErrNotFound) {
		missing = in.Drop
	}
	return s.notFound(ctx, "memory_merge", in.Bundle, missing, "memory_search or memory_list shows the paths of "+in.Bundle, err)
}

// maxMergeItems is how many pairs memory_merge's `items` takes: each its own sequence of writes.
const maxMergeItems = 16

// mergeMany is memory_merge's batch: each pair one merge as the single form takes it, made in the items' order through
// the single form's own door — its expected_version, its own writes and its own audit rows. A pair the single form
// refuses is refused on its own — its entry carries the refusal's text as the single form words it — and the others
// stand. The answer is one entry per pair, in the items' order; the entries are small, and a batch the byte budget
// still cannot hold loses them from the end, which truncated says.
func (s *Server) mergeMany(ctx context.Context, tok *store.Token, in *mergeInput) (*gomcp.CallToolResult, mergeOutput, error) {
	var out mergeOutput
	switch {
	case in.Keep != "" || in.Drop != "" || in.ExpectedVersion != nil:
		return invalid("memory_merge", "items takes the batch alone: a merge's keep, drop and expected_version go in its item"), out, nil
	case len(in.Items) == 0 || len(in.Items) > maxMergeItems:
		return invalid("memory_merge", "items takes 1 to %d pairs, not %d", maxMergeItems, len(in.Items)), out, nil
	}
	whole := make([]mergeEntryOutput, 0, len(in.Items))
	bundle := in.Bundle // the slug as the caller wrote it, until a merge answers the service's
	for i := range in.Items {
		one := in.Items[i].input(in.Bundle)
		res, done, _ := s.mergeOne(ctx, tok, &one)
		entry := mergeEntryOutput{Keep: service.NormalizePath(one.Keep), Drop: service.NormalizePath(one.Drop)}
		if res != nil {
			entry.Error = resText(res)
		} else {
			entry.Version, entry.Sections, entry.Standing, entry.Relinked, entry.Lint, bundle = done.Version, done.Sections, done.Standing, done.Relinked, done.Lint, done.Bundle
		}
		whole = append(whole, entry)
	}
	out.Bundle = bundle
	out.Merged = fitRows(s, whole, func(kept []mergeEntryOutput) any {
		c := out
		c.Merged, c.Truncated = kept, len(kept) < len(whole)
		return &c
	})
	out.Truncated = len(out.Merged) < len(whole)
	return nil, out, nil
}

// edit replaces, appends, deletes, renames — or substitutes a text inside — one section, moves its block up,
// down or under another parent, or sets or clears one key of the frontmatter. The combinations the schema cannot refuse are refused here, before anything is read.
// The scope is asked once, before anything; `items` is the batch, each item through the single form's own door.
func (s *Server) edit(ctx context.Context, _ *gomcp.CallToolRequest, in editInput) (*gomcp.CallToolResult, editOutput, error) { //nolint:gocritic // the SDK's handler takes the input by value
	var out editOutput
	tok, res := s.require(ctx, store.ScopeWrite)
	if res != nil {
		return res, out, nil
	}
	if in.Items == nil {
		return s.editOne(ctx, tok, &in)
	}
	return s.editMany(ctx, tok, &in)
}

// maxEditItems is how many edits memory_edit's `items` takes: each its own request.
const maxEditItems = 16

// editOne is memory_edit's single shape: one edit, refused whole or made.
func (s *Server) editOne(ctx context.Context, tok *store.Token, in *editInput) (*gomcp.CallToolResult, editOutput, error) {
	var out editOutput
	if res := refuseEdit(in); res != nil {
		return res, out, nil
	}
	opts, err := writeOptions(in.ExpectedVersion)
	if err != nil {
		return invalid("memory_edit", "%v", err), out, nil
	}
	ed := &service.Edit{
		Section: in.Section, Content: in.Content, Append: in.Append, Delete: in.Delete, Rename: in.Rename,
		Find: in.Find, ReplaceWith: in.ReplaceWith, All: in.All, Set: in.Set, Clear: in.Clear,
		Move: in.Move, Under: in.Under,
	}
	v, _, err := s.svc.EditConcept(ctx, tok, in.Bundle, in.Path, ed, opts...)
	if res := s.editFailure(ctx, in, err); res != nil {
		return res, out, nil
	}
	out = editOutput{Bundle: v.Bundle, Path: v.Path, Version: v.Version, Changed: v.Changed, Replaced: ed.Replaced, Key: ed.Key, Renamed: ed.Renamed}
	out.Lint = s.lintCounts(v)
	out.Op = editOperation(in)
	return nil, out, nil
}

// editMany is memory_edit's batch: each item one edit as the single form takes it, made in the items' order
// through the single form's own door — its cross-field rules, its lease rule and its expected_version, its own
// write and its own audit row. An item the single form refuses is refused on its own — its entry carries the
// refusal's text as the single form words it — and the others stand. The answer is one entry per item, in the
// items' order; the entries are small, and a batch the byte budget still cannot hold loses them from the end,
// which truncated says.
func (s *Server) editMany(ctx context.Context, tok *store.Token, in *editInput) (*gomcp.CallToolResult, editOutput, error) {
	var out editOutput
	switch {
	case in.singleGiven():
		return invalid("memory_edit", "items takes the batch alone: an edit's path, section and the rest go in its item"), out, nil
	case len(in.Items) == 0 || len(in.Items) > maxEditItems:
		return invalid("memory_edit", "items takes 1 to %d edits, not %d", maxEditItems, len(in.Items)), out, nil
	}
	whole := make([]editEntryOutput, 0, len(in.Items))
	bundle := in.Bundle // the slug as the caller wrote it, until an edit answers the service's
	for i := range in.Items {
		one := in.Items[i].input(in.Bundle)
		res, done, _ := s.editOne(ctx, tok, &one)
		entry := editEntryOutput{Path: service.NormalizePath(one.Path)}
		if res != nil {
			entry.Error = resText(res)
		} else {
			entry.Version, entry.Changed, entry.Op, bundle = done.Version, done.Changed, done.Op, done.Bundle
		}
		whole = append(whole, entry)
	}
	out.Bundle = bundle
	out.Edited = fitRows(s, whole, func(kept []editEntryOutput) any {
		c := out
		c.Edited, c.Truncated = kept, len(kept) < len(whole)
		return &c
	})
	out.Truncated = len(out.Edited) < len(whole)
	return nil, out, nil
}

// singleGiven says whether the call carries an edit of the single form beside the batch: any of its arguments,
// as suppliedOf reads a form — by presence, an empty string as much as a name.
func (in *editInput) singleGiven() bool {
	return in.Path != "" || in.Section != "" || in.Content != "" || in.Append || in.Delete || in.Rename != "" || in.Find != "" ||
		in.ReplaceWith != nil || in.All || in.Set != nil || in.Clear != "" || in.Move != "" || in.Under != "" || in.ExpectedVersion != nil
}

// refuseEdit is the answer to an edit the schema cannot refuse — two operations at once, or text
// where there must be none and none where there must be text; nil for an edit that says one thing.
func refuseEdit(in *editInput) *gomcp.CallToolResult {
	if in.moveOp() {
		return refuseEditMove(in)
	}
	if in.frontmatterOp() {
		return refuseEditFrontmatter(in)
	}
	if res := refuseEditOps(in); res != nil {
		return res
	}
	if in.Find != "" {
		return refuseEditFind(in)
	}
	if in.All {
		return invalid("memory_edit", "capsa: invalid section: all replaces every occurrence of a text: name it in find")
	}
	return refuseEditText(in)
}

// frontmatterOp says whether the call carries the frontmatter's operation: a set or a clear.
func (in *editInput) frontmatterOp() bool { return in.Set != nil || in.Clear != "" }

// moveOp says whether the call carries a move: a move or a new parent.
func (in *editInput) moveOp() bool { return in.Move != "" || in.Under != "" }

// refuseEditMove refuses a move the schema cannot refuse — the texts are the service's, so one call answers
// alike on every door: a move without its section, a move that is not one of the three, a new parent beside up
// or down and none beside under, and a move beside the argument of another operation. Nothing is read first.
func refuseEditMove(in *editInput) *gomcp.CallToolResult {
	switch {
	case !notBlank(in.Section):
		return invalid("memory_edit", "capsa: invalid section: a move needs the section's heading in section")
	case in.Move == "":
		return invalid("memory_edit", `capsa: invalid section: under names the parent of move "under": name move`)
	case in.Move != "up" && in.Move != "down" && in.Move != "under":
		return invalid("memory_edit", "capsa: invalid section: move is up, down or under")
	case in.Move != "under" && strings.TrimSpace(in.Under) != "":
		return invalid("memory_edit", `capsa: invalid section: up and down take no under — it names the parent of move "under"`)
	case in.Move == "under" && strings.TrimSpace(in.Under) == "":
		return invalid("memory_edit", `capsa: invalid section: move "under" needs the new parent's heading in under`)
	case notBlank(in.Content) || in.Append || in.Delete || notBlank(in.Rename) || in.Find != "" || in.ReplaceWith != nil || in.All || in.Set != nil || in.Clear != "":
		return invalid("memory_edit", "capsa: invalid section: a move takes no content, append, delete, rename, find, replace_with, set or clear")
	}
	return nil
}

// refuseEditFrontmatter refuses a set or a clear the schema cannot refuse — set and clear together, beside the
// text or the flag of a section's operation, a set with no key or with two, a key that is not a plain name and a
// value of more than one line. The texts are the service's, so one call answers alike on every door, and a value
// is echoed nowhere; a key is named only when its quoted form is short: the answer stays inside the byte budget. The
// model's keys and a key the frontmatter lacks are read first: the service refuses them.
func refuseEditFrontmatter(in *editInput) *gomcp.CallToolResult {
	switch {
	case notBlank(in.Clear) && in.Set != nil:
		return invalid("memory_edit", "capsa: invalid section: set and clear take one key each, not both")
	case notBlank(in.Section) || notBlank(in.Content) || in.Append || in.Delete || notBlank(in.Rename) || in.Find != "" || in.ReplaceWith != nil || in.All:
		return invalid("memory_edit", "capsa: invalid section: set or clear changes one key of the frontmatter: it takes no section, content, append, delete, rename, find, replace_with or all")
	case in.Set != nil && len(in.Set) != 1:
		return invalid("memory_edit", "capsa: invalid section: set takes exactly one key of the frontmatter")
	}
	key, value := in.Clear, ""
	if in.Set != nil {
		for k, v := range in.Set {
			key, value = k, v
		}
	}
	if !isPlainKey(key) {
		named := ""
		if quoted := strconv.Quote(key); key != "" && len(quoted) <= maxKeyBytes {
			named = " — " + quoted + " is not one"
		}
		return invalid("memory_edit", "capsa: invalid section: %s%s", plainKeyRule, named)
	}
	if strings.ContainsAny(value, lineBreaks) {
		return invalid("memory_edit", "capsa: invalid section: the value of %s is one line, as you write it; a block is memory_store's", key)
	}
	return nil
}

// maxKeyBytes, plainKeyRule, lineBreaks and isPlainKey are the service's checkFrontmatter's, word for word: the
// bound of a key of the frontmatter, the rule a refusal names, the characters YAML reads as a line break, and the
// plain name a key is — not empty, at most 256 characters, ASCII letters, digits, `_`, `-` and `.` alone, its
// first a letter, a digit or `_`.
const (
	maxKeyBytes  = 256
	plainKeyRule = "a key of the frontmatter is a plain name: letters, digits, underscore, hyphen and dot, its first a letter, a digit or an underscore, at most 256 characters"
	lineBreaks   = "\r\n\u0085\u2028\u2029"
)

func isPlainKey(key string) bool {
	if key == "" || len(key) > maxKeyBytes {
		return false
	}
	for i := range len(key) {
		word := key[i] >= 'a' && key[i] <= 'z' || key[i] >= 'A' && key[i] <= 'Z' || key[i] >= '0' && key[i] <= '9' || key[i] == '_'
		if !word && (key[i] != '-' && key[i] != '.' || i == 0) {
			return false
		}
	}
	return true
}

// refuseEditFind refuses a substitute the schema cannot refuse — the texts are the service's, so one call answers
// alike on every door: find beside the text or the flag of another operation, find without its replacement, and a
// replacement that is the text itself. Nothing is read first.
func refuseEditFind(in *editInput) *gomcp.CallToolResult {
	switch {
	case in.Append || in.Delete || notBlank(in.Content) || notBlank(in.Rename):
		return invalid("memory_edit", "capsa: invalid section: find replaces a text inside the section: it takes replace_with, not content, append, delete or rename")
	case in.ReplaceWith == nil:
		return invalid("memory_edit", "capsa: invalid section: find needs replace_with — an empty string removes the text, an absent key is no edit")
	case *in.ReplaceWith == in.Find:
		return invalid("memory_edit", "capsa: invalid section: the replacement is the text itself")
	}
	return nil
}

// refuseEditOps refuses an edit that carries two operations at once: a
// delete that is a rename too, an append beside a delete or a rename.
func refuseEditOps(in *editInput) *gomcp.CallToolResult {
	renames := notBlank(in.Rename)
	switch {
	case in.Delete && renames:
		return invalid("memory_edit", "a section is deleted or renamed, not both")
	case in.Append && (in.Delete || renames):
		return invalid("memory_edit", "append takes a heading and text, nothing else")
	}
	return nil
}

// refuseEditText refuses an edit whose content is wrong for its one
// operation: a delete or a rename that carries text, an append or a replace
// without it.
func refuseEditText(in *editInput) *gomcp.CallToolResult {
	text := notBlank(in.Content)
	renames := notBlank(in.Rename)
	switch {
	case (in.Delete || renames) && text:
		return invalid("memory_edit", "a delete is section + delete: true, a rename is section + rename: the new heading — neither takes content")
	case in.Append && !text:
		return invalid("memory_edit", "an append needs the new section's text in content")
	case !in.Append && !in.Delete && !renames && !text:
		return invalid("memory_edit", "a replace is section (the heading as memory_get outline shows it) + content (the section's whole new text); a new section is append: true, its heading in section, its text in content")
	}
	return nil
}

// editFailure is the answer to an edit the service refused — a task's body, a concept not there for
// this token, a version conflict in the words the caller needs; nil when the edit was made.
func (s *Server) editFailure(ctx context.Context, in *editInput, err error) *gomcp.CallToolResult {
	switch {
	case errors.Is(err, service.ErrTaskBody):
		if in.frontmatterOp() {
			return invalid("memory_edit", "%s is a task: its frontmatter is written by the task tools (task_update; task_create), not memory_edit", in.Path)
		}
		return invalid("memory_edit", "%s is a task: its body is written by the task tools (task_update; task_create), not memory_edit", in.Path)
	case errors.Is(err, service.ErrNotFound):
		return s.notFound(ctx, "memory_edit", in.Bundle, in.Path, "memory_search or memory_list shows the paths of "+in.Bundle, err)
	case err != nil:
		return fail("memory_edit", s.conflict(in.Path, err))
	}
	return nil
}

// editOperation names what the edit did, for the answer: an append, a
// delete, a rename, a substitute, a frontmatter operation, a move — and a replace, which carries no flag of its own.
func editOperation(in *editInput) string {
	switch {
	case in.moveOp():
		return "move"
	case in.frontmatterOp():
		return "frontmatter"
	case in.Append:
		return "append"
	case in.Delete:
		return "delete"
	case notBlank(in.Rename):
		return "rename"
	case in.Find != "":
		return "substitute"
	default:
		return "replace"
	}
}
