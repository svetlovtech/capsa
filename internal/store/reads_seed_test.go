package store

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// The seeds of the reads' tests: a concept, a chunk, a link and a tag stored
// the way the writes store them — stand-ins for the concepts family, not
// ways into the store.

// conceptSpec is a concept as the tests store it: what the listings and the
// searches read of a node, and its file.
type conceptSpec struct {
	path, typ, status    string
	title, description   string
	content, frontmatter string
	tags, linkPaths      []string
	version              int64
	staleMalformed       bool
	trustTier            string
}

// seedFull stores a concept under the bundle's edge — its key, its bundle by
// slug and uuid, the properties a listing or a search filters by, its file —
// and gives the node's id. A missing status is stable, a missing version 1.
func seedFull(t *testing.T, r *Repo, b *Bundle, s *conceptSpec) int64 {
	t.Helper()
	if s.version == 0 {
		s.version = 1
	}
	if s.status == "" {
		s.status = "stable"
	}
	w := newWrite("seed_concept_full")
	w.Lookup("_b", helixdb.LabelBundle, "id", w.Str("_bid", b.ID))
	props := helix.Props{
		helix.Prop("key", helix.ExprVal(b.Slug+"/"+s.path)), helix.Prop("bundle", helix.ExprVal(b.Slug)),
		helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop("path", helix.ExprVal(s.path)),
		helix.Prop("type", helix.ExprVal(s.typ)), helix.Prop("status", helix.ExprVal(s.status)),
		helix.Prop("title", helix.ExprVal(s.title)), helix.Prop("description", helix.ExprVal(s.description)),
		helix.Prop("content", helix.ExprVal(s.content)), helix.Prop("tags", w.Strs("_tags", s.tags)),
		helix.Prop("link_paths", w.Strs("_links", s.linkPaths)), helix.Prop("version", helix.ExprVal(s.version)),
		helix.Prop("trust_tier", helix.ExprVal(s.trustTier)), helix.Prop("stale_malformed", helix.ExprVal(s.staleMalformed)),
		helix.Prop("created_at", helix.ExprTimestamp()), helix.Prop("updated_at", helix.ExprTimestamp()),
	}
	if s.frontmatter != "" {
		// An absent frontmatter is an absent property, as a write leaves it.
		props = append(props, helix.Prop("frontmatter", helix.ExprVal(s.frontmatter)))
	}
	w.Bind("c", helix.G().AddN(helixdb.LabelConcept, props))
	w.Bind("e", helix.G().N(helix.NodeVar("_b")).AddE(helixdb.EdgeHasConcept, helix.NodeVar("c"), nil))
	ans := mustSend(t, r, w)
	id, ok := ans.ID("c")
	require.True(t, ok)
	return id
}

// seedBatch is how many concepts seedMany puts in one request: two entries a
// concept, well under the planner's budget for one batch.
const seedBatch = 200

// seedMany stores n plain concepts of the bundle, each under the bundle's
// edge, named by pathOf.
func seedMany(t *testing.T, r *Repo, b *Bundle, n int, pathOf func(i int) string) {
	t.Helper()
	for lo := 0; lo < n; lo += seedBatch {
		w := newWrite("seed_many")
		w.Lookup("_b", helixdb.LabelBundle, "id", w.Str("_bid", b.ID))
		for i := lo; i < min(lo+seedBatch, n); i++ {
			path := pathOf(i)
			name := fmt.Sprintf("c%d", i)
			w.Bind(name, helix.G().AddN(helixdb.LabelConcept, helix.Props{
				helix.Prop("key", helix.ExprVal(b.Slug+"/"+path)), helix.Prop("bundle", helix.ExprVal(b.Slug)),
				helix.Prop("bundle_id", helix.ExprVal(b.ID)), helix.Prop("path", helix.ExprVal(path)),
				helix.Prop("type", helix.ExprVal("Note")), helix.Prop("status", helix.ExprVal("draft")),
				helix.Prop("title", helix.ExprVal(path)), helix.Prop("version", helix.ExprVal(int64(1))),
			}))
			w.Bind("e"+name, helix.G().N(helix.NodeVar("_b")).AddE(helixdb.EdgeHasConcept, helix.NodeVar(name), nil))
		}
		mustSend(t, r, w)
	}
}

// linkConcepts makes a link of the kind from one concept to another.
func linkConcepts(t *testing.T, r *Repo, from, to int64, kind string) {
	t.Helper()
	w := newWrite("seed_link")
	w.Bind("a", ByID(w.I64s("_a", []int64{from})))
	w.Bind("b", ByID(w.I64s("_b", []int64{to})))
	w.Bind("e", helix.G().N(helix.NodeVar("a")).AddE(helixdb.EdgeLinks, helix.NodeVar("b"), helix.Props{helix.Prop("kind", helix.ExprVal(kind))}))
	mustSend(t, r, w)
}
