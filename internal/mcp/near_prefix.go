package mcp

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// nearestPrefixShown is how many near prefixes an answer names at most.
const nearestPrefixShown = 3

// nearPrefixes is the hint of a prefix that left an answer empty: the folders of the bundle nearest to it, with
// the number of concepts under each. The prefix is the one the read took — the read that the answer left empty —
// and the caller fits what is answered under the byte budget, as it fits its rows (tools_list.go; a search
// through fitNearPrefixes).
// Nothing is answered without a bundle named — the hits of a search over
// every bundle span bundles, and no one trie is theirs — without a prefix, or when the answer holds something.
// Nothing is answered when the token may not read the bundle — it is as unknown to it as an unknown one, and no
// folder of it is named — and when the read fails: an empty answer is never made an error by it.
func (s *Server) nearPrefixes(ctx context.Context, tok *store.Token, slug, prefix string, empty bool) []store.NearPrefix {
	if slug == "" || prefix == "" || !empty {
		return nil
	}
	near, err := s.svc.NearestPrefixes(ctx, tok, slug, prefix, nearestPrefixShown)
	if err != nil {
		return nil
	}
	return near
}

// fitNearPrefixes brings a search's hints of a wrong prefix within the byte budget, and says whether the answer
// fits once they do. The hints are the answer's last part and its cheapest loss: a hit outranks a hint, and a
// folder's name is never cut — the least similar go, one at a time, as a page loses its rows. An answer with no
// hint is left as it is and said not to fit: the caller goes on with what else it holds.
func (s *Server) fitNearPrefixes(out *searchOutput) bool {
	if len(out.NearPrefixes) == 0 {
		return false
	}
	out.NearPrefixes = fitRows(s, out.NearPrefixes, func(near []store.NearPrefix) any {
		c := *out
		c.NearPrefixes = near
		return &c
	})
	return s.fits(out)
}
