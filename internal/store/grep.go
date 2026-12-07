package store

import (
	"context"

	helix "github.com/helixdb/helix-db/sdks/go"

	"github.com/svetlovtech/capsa/internal/helixdb"
)

// SearchGrep returns the chunks whose text carries needle as it is written —
// a literal match through the engine's substring index
// (helixdb.EnsureSubstring builds it), whatever the case — among the
// concepts Filter allows, on the same walk as the two searches: the token's
// restriction is the traversal's start, never a filter after a whole-index
// read. Nothing ranks: the engine keeps the rows it finds, the one with more
// matches first (its `$match_count`), and the order of the word search's
// ties closes it. No search of the product calls this; a measurement's arm
// does — the word search stays the engine's BM25 and nothing else.
func (r *Repo) SearchGrep(ctx context.Context, needle string, f *Filter, limit int) ([]Hit, error) {
	if needle == "" || limit <= 0 {
		return nil, nil
	}
	return r.search(ctx, f, limit, grepMode(needle), "grep")
}

// grepMode is the literal lookup: the grep step over a chunk's `text`, the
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

// EnsureSubstring builds the engine's substring index over a chunk's text on
// this server: helixdb.SubstringIndex says why the product's start does not.
func (r *Repo) EnsureSubstring(ctx context.Context) error {
	return r.client.EnsureSubstring(ctx) //nolint:wrapcheck // its error is the doctor's own, as Ensure's
}
