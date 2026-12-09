package store

import (
	"context"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// SearchGrep returns the chunks whose text carries needle as it is written,
// whatever the case: a literal match through the engine's substring index
// (EnsureSubstring builds it), on the same walk as the two searches — the
// token's restriction is the traversal's start. Nothing ranks: the rows come
// as the engine found them. No search of the product calls this.
func (r *Repo) SearchGrep(ctx context.Context, needle string, f *Filter, limit int) ([]Hit, error) {
	if needle == "" || limit <= 0 {
		return nil, nil
	}
	return r.search(ctx, f, limit, grepMode(needle), "grep")
}

// grepMode is the literal lookup: the grep step over a chunk's text, the
// pattern a parameter — no syntax of ours reaches a parser — bounded by k.
func grepMode(needle string) searchMode {
	return searchMode{
		score: "$match_count",
		rank: func(chunks *helix.Traversal, q *helix.ReadQueryBuilder, k helix.ParamRef) *helix.Traversal {
			q.ParamString("needle", needle)
			return chunks.GrepNodesWithin(helixdb.LabelChunk, propText, helix.GrepLiteralParam("needle").CaseInsensitive()).Limit(k)
		},
	}
}

// EnsureSubstring builds the engine's substring index over a chunk's text;
// helixdb.SubstringIndex says why the product's start does not.
func (r *Repo) EnsureSubstring(ctx context.Context) error {
	return r.client.EnsureSubstring(ctx) //nolint:wrapcheck // its error is the doctor's own, as Ensure's
}
