package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/okf"
)

// seedConcept stores a Concept node with the properties the listings and
// the searches filter by.
func seedConcept(t *testing.T, r *Repo, b *Bundle, path, typ, status string, version int64) int64 {
	t.Helper()
	w := newWrite("seed_concept")
	w.Bind("c", helix.G().AddN(helixdb.LabelConcept, helix.Props{
		helix.Prop(conceptKeyProp, w.Str("_key", b.Slug+"/"+path)), helix.Prop("bundle", w.Str("_bundle", b.Slug)),
		helix.Prop("bundle_id", w.Str("_bundle_id", b.ID)), helix.Prop("path", w.Str("_path", path)),
		helix.Prop("type", w.Str("_type", typ)), helix.Prop("status", w.Str("_status", status)),
		helix.Prop("title", w.Str("_title", path)), helix.Prop(extraVersion, helix.ExprVal(version)),
		helix.Prop("created_at", helix.ExprTimestamp()),
	}))
	ans := mustSend(t, r, w)
	id, ok := ans.ID("c")
	require.True(t, ok)
	return id
}

func keys(t *testing.T, r *Repo, p *Page) []string {
	t.Helper()
	rows, err := r.Rows(t.Context(), p)
	require.NoError(t, err)
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Str(conceptKeyProp)
		require.NoError(t, rows[i].Err())
	}
	return out
}

// A page is a keyset on the key, in byte order — the engine's string order
// is Go's: case-sensitive, `/` before letters and digits — so a bundle's keys
// are contiguous and the listing is cut to its prefix by the caller. The
// filters beside the range take a typed list; an empty one is no rows, never
// an error. No limit is every row.
func TestPageByKeyInByteOrder(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	alpha := seedBundle(t, r, "alpha")
	beta := seedBundle(t, r, "beta")
	for _, c := range []struct{ path, typ, status string }{
		{"notes/b", typeNote, okf.StatusDraft}, {pathNotesA, typeNote, okf.StatusDraft}, {pathTasksT, okf.TaskType, okf.TaskOpen}, {"skills/s", "Skill", okf.StatusStable},
		{"Notes/upper", typeNote, okf.StatusDraft}, {"нот", typeNote, okf.StatusDraft}, {"x_y", typeNote, okf.StatusDeprecated}, {"x-y", typeNote, okf.StatusDraft},
	} {
		seedConcept(t, r, alpha, c.path, c.typ, c.status, 1)
	}
	seedConcept(t, r, beta, "zz", typeNote, okf.StatusDraft, 1)

	all := keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "").Asc(conceptKeyProp).Limit(0).Props(conceptKeyProp))
	require.Equal(t, []string{"alpha/Notes/upper", pathAlphaNotesA, pathAlphaNotesB, "alpha/skills/s", pathAlphaTasksT, "alpha/x-y", "alpha/x_y", "alpha/нот", pathBetaZZ}, all)

	// The listing of one bundle: pages to the limit, cut in Go at the first key outside the prefix.
	var listed []string
	after := ""
	for {
		page := keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, alpha.Slug+"/"+after).Asc(conceptKeyProp).Limit(3).Props(conceptKeyProp))
		require.NotEmpty(t, page, "the walk went past the bundle's end")
		for _, key := range page {
			if key[:len(alpha.Slug)+1] != alpha.Slug+"/" {
				page = nil
				break
			}
			listed = append(listed, key)
			after = key[len(alpha.Slug)+1:]
		}
		if len(page) < 3 {
			break
		}
	}
	assert.Equal(t, all[:8], listed)

	// Filters beside the range — and the lower bound of a bundle's page is
	// no upper bound: the next bundle's rows come until the caller cuts.
	assert.Equal(t, []string{"alpha/Notes/upper", pathAlphaNotesA, pathAlphaNotesB, "alpha/x-y", "alpha/нот", pathBetaZZ},
		keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Asc(conceptKeyProp).Limit(0).In("status", []string{okf.StatusDraft}).Props(conceptKeyProp)))
	assert.Equal(t, []string{pathAlphaTasksT}, keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Limit(0).Eq("type", okf.TaskType).Props(conceptKeyProp)))
	assert.Empty(t, keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Limit(0).In("status", nil).Props(conceptKeyProp)), "an empty list is no rows")
	assert.Empty(t, keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Limit(0).In("status", []string{}).Props(conceptKeyProp)))
	assert.Empty(t, keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Limit(0).Eq("type", "nope").Props(conceptKeyProp)))
	assert.Equal(t, []string{pathBetaZZ}, keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "").Limit(0).In("bundle_id", []string{beta.ID}).Props(conceptKeyProp)),
		"a restriction is on the bundle's id")

	// A page takes one bound: a second is refused before anything is sent.
	two := NewPage(helixdb.LabelConcept).After(conceptKeyProp, "a").Before(conceptKeyProp, "z")
	_, err := r.Rows(ctx, two)
	require.ErrorContains(t, err, "one bound")
}

// Two equalities fit one page: Eq names its parameter through p.name("eq"),
// numbered as it comes, as In does — the fixed bug made every Eq "eq", and
// the page's request was refused: "eq: duplicate parameter".
func TestPageTwoEqualities(t *testing.T) {
	r := newRepo(t)
	alpha := seedBundle(t, r, "alpha")
	seedConcept(t, r, alpha, pathNotesA, typeNote, okf.StatusDraft, 1)
	seedConcept(t, r, alpha, "notes/b", typeNote, okf.StatusStable, 1)
	seedConcept(t, r, alpha, pathTasksT, okf.TaskType, okf.StatusDraft, 1)
	seedConcept(t, r, alpha, "skills/s", "Skill", okf.StatusStable, 1)

	assert.Equal(t, []string{pathAlphaNotesA},
		keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Eq("type", typeNote).Eq("status", okf.StatusDraft).Props(conceptKeyProp)))
	assert.Equal(t, []string{pathAlphaNotesB},
		keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Eq("type", typeNote).Eq("status", okf.StatusStable).Props(conceptKeyProp)))
	assert.Empty(t, keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Eq("type", typeNote).Eq("status", okf.TaskOpen).Props(conceptKeyProp)))

	// Two Eqs alone, no bound, and numbered as they come beside a list:
	// eq1, in2, eq3.
	assert.Equal(t, []string{pathAlphaTasksT},
		keys(t, r, NewPage(helixdb.LabelConcept).Eq("type", okf.TaskType).Eq("status", okf.StatusDraft).Props(conceptKeyProp)))
	assert.Equal(t, []string{pathAlphaTasksT},
		keys(t, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "alpha/").Eq("type", okf.TaskType).In("status", []string{okf.StatusDraft, okf.TaskOpen}).Eq("bundle_id", alpha.ID).Props(conceptKeyProp)))
	assert.Empty(t, keys(t, r, NewPage(helixdb.LabelConcept).Eq("type", okf.TaskType).Eq("bundle_id", alpha.ID).In("status", nil).Props(conceptKeyProp)))
}

// The ascending index is read backwards natively: one bound from the low end
// and order_by desc is a newest-first page; an upper bound works too.
func TestPageReadsBackwards(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	// Seven audit-like nodes, numbered 1…7 as the counter numbers rows — a
	// page's rows, seeded without the audit family.
	w := newWrite("rows")
	for i := int64(1); i <= 7; i++ {
		w.Bind(fmt.Sprintf("a%d", i), helix.G().AddN(helixdb.LabelAudit, helix.Props{helix.Prop(auditSeqProp, helix.ExprVal(i))}))
	}
	mustSend(t, r, w)
	seqs := func(p *Page) []int64 {
		rows, err := r.Rows(ctx, p)
		require.NoError(t, err)
		out := make([]int64, len(rows))
		for i := range rows {
			out[i] = rows[i].Int64(auditSeqProp)
		}
		return out
	}
	assert.Equal(t, []int64{7, 6, 5}, seqs(NewPage(helixdb.LabelAudit).After(auditSeqProp, 0).Desc(auditSeqProp).Limit(3).Props(auditSeqProp)))
	assert.Equal(t, []int64{7, 6, 5, 4}, seqs(NewPage(helixdb.LabelAudit).After(auditSeqProp, 3).Desc(auditSeqProp).Limit(4).Props(auditSeqProp)))
	assert.Equal(t, []int64{3, 2, 1}, seqs(NewPage(helixdb.LabelAudit).Before(auditSeqProp, int64(4)).Desc(auditSeqProp).Props(auditSeqProp)))
	assert.Equal(t, []int64{1, 2, 3, 4}, seqs(NewPage(helixdb.LabelAudit).Before(auditSeqProp, int64(5)).Asc(auditSeqProp).Props(auditSeqProp)))
	assert.Equal(t, []int64{7, 6, 5, 4, 3, 2, 1}, seqs(NewPage(helixdb.LabelAudit).After(auditSeqProp, 0).Desc(auditSeqProp).Props(auditSeqProp)), "no limit: to the start")
}

type keyNode struct {
	ID      int64  `json:"$id"`
	Key     string `json:"key"`
	Path    string `json:"path"`
	Type    string `json:"type"`
	Version int64  `json:"version"`
}

// A page of structs, and the point lookups: by an indexed property, and by
// the node's own id. The first row of a lookup is One; nothing matched is
// found false, and no error.
func TestPageOfAndLookups(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	b := seedBundle(t, r, "kb")
	id := seedConcept(t, r, b, pathNotesA, typeNote, okf.StatusDraft, 3)

	nodes, err := PageOf[keyNode](ctx, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "").Props("$id", conceptKeyProp, "path", "type", extraVersion))
	require.NoError(t, err)
	require.Len(t, nodes, 1)
	assert.Equal(t, keyNode{ID: id, Key: "kb/notes/a", Path: pathNotesA, Type: typeNote, Version: 3}, nodes[0])
	empty, err := PageOf[keyNode](ctx, r, NewPage(helixdb.LabelConcept).After(conceptKeyProp, "zzz").Props("$id"))
	require.NoError(t, err)
	assert.Empty(t, empty)

	rows, err := r.Lookup(ctx, helixdb.LabelConcept, conceptKeyProp, "kb/notes/a", "path", "status")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, pathNotesA, rows[0].Str("path"))
	assert.False(t, rows[0].Has(conceptKeyProp), "only the properties asked")
	row, found, err := r.One(ctx, helixdb.LabelConcept, conceptKeyProp, "kb/nowhere", "path")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Nil(t, row)

	// By the node's own id — through the id parameter (OneByID): a lookup
	// with `$id` is a page on a property no index covers, and the engine's
	// diagnostics name it.
	row, found, err = r.OneByID(ctx, id, conceptKeyProp, extraVersion)
	require.NoError(t, err)
	require.True(t, found, "a lookup by the node's own id")
	assert.Equal(t, "kb/notes/a", row.Str(conceptKeyProp))
	assert.Equal(t, int64(3), row.Int64(extraVersion))
	require.NoError(t, row.Err())
	assert.Empty(t, engineNames(ctx, t, r.client, "Concept.$id"), "a node is read back through the id parameter, not by a page on $id")

	slug, err := r.bundleSlug(ctx, b.ID)
	require.NoError(t, err)
	assert.Equal(t, "kb", slug)
	_, err = r.bundleSlug(ctx, "00000000-0000-0000-0000-000000000000")
	assert.ErrorIs(t, err, ErrNotFound)
}

// A bound and an equality typed as a time are sent as the graph keeps an
// instant: an i64 of epoch milliseconds, exclusive as every bound is. The
// property is under an index (QueryLog.at): a page bound on one that is not
// is a scan the engine's diagnostics name, and the suite leaves none behind.
func TestPageBoundAsATime(t *testing.T) {
	r := newRepo(t)
	ctx := t.Context()
	require.NoError(t, r.QueryLog(ctx, "", toolMemorySearch, "", "", modeFTS, time.Millisecond, 1, nil))
	logged, err := r.Rows(ctx, NewPage(helixdb.LabelQueryLog).Eq("mode", modeFTS).Limit(1).Props("at"))
	require.NoError(t, err)
	require.Len(t, logged, 1, "the row the search's log writes")
	at := logged[0].Time("at")
	names := func(p *Page) []string {
		rows, err := r.Rows(ctx, p)
		require.NoError(t, err)
		out := make([]string, len(rows))
		for i := range rows {
			out[i] = rows[i].Str("tool")
		}
		return out
	}
	assert.Equal(t, []string{toolMemorySearch}, names(NewPage(helixdb.LabelQueryLog).After("at", at.Add(-time.Millisecond)).Props("tool")))
	assert.Empty(t, names(NewPage(helixdb.LabelQueryLog).After("at", at).Props("tool")), "the bound is exclusive, to the millisecond")
	assert.Equal(t, []string{toolMemorySearch}, names(NewPage(helixdb.LabelQueryLog).Before("at", at.Add(time.Millisecond)).Props("tool")))
	assert.Equal(t, []string{toolMemorySearch}, names(NewPage(helixdb.LabelQueryLog).Eq("at", at).Props("tool")))
	assert.Empty(t, engineNames(ctx, t, r.client, "QueryLog.at", "every QueryLog node"),
		"the page's bounds and its equality are on an indexed property, read through the index on mode")
}
