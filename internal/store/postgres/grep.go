package postgres

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// The grep: a literal lookup over a chunk's text, for `capsa eval` alone.

// EnsureSubstring answers nil and changes nothing. On the graph it built the engine's substring index; here the
// grep is one statement over the text, and no index is built for it: a trigram index would be a third extension
// for an administrator to install, and the cost is a scan of the chunks the filter keeps. The method stays for its
// caller, which asks for the index before a grep.
func (s *Store) EnsureSubstring(context.Context) error { return nil }

// SearchGrep returns the chunks whose text carries needle as it is written, whatever the case: a literal substring,
// on the same filter as the two searches — the token's restriction holds as on every read. Nothing ranks: the hits
// come in the order of the concepts' keys and the chunks' places, as many as the limit. No search of the product
// calls this: `capsa eval` does.
func (s *Store) SearchGrep(ctx context.Context, needle string, f *store.Filter, limit int) ([]store.Hit, error) {
	if needle == "" || limit <= 0 {
		return nil, nil
	}
	allowed, ok := allowedBundles(f)
	if !ok {
		return nil, nil
	}
	return grepStatement(needle, f, allowed, limit).hits(ctx, s.db, "grep")
}

// grepStatement is the statement of the grep: the chunks whose text carries the needle, whatever the case, on the
// filter, in the order of the concepts' keys and the chunks' places. Nothing ranks: every score is zero.
func grepStatement(needle string, f *store.Filter, allowed []string, limit int) *stmt {
	q := &stmt{}
	n := q.param(needle)
	q.sql = hitColumns + `0` + hitFrom + ` WHERE strpos(lower(k.text), lower(` + n + `)) > 0`
	q.filter(f, allowed)
	q.add(` ORDER BY c.key, k.ord LIMIT ` + q.param(limit))
	return q
}
