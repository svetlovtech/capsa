package mcp

import (
	"context"

	"github.com/svetlovtech/capsa/internal/store"
)

// nearestPrefixShown is how many near prefixes an answer names at most.
const nearestPrefixShown = 3

// nearPrefixes is the hint of a prefix that left an answer empty: the folders of the bundle nearest to it, with
// the number of concepts under each. The prefix is the one the read took — the read that the answer left empty —
// and the caller fits what is answered under the byte budget, as it fits its rows (tools_list.go, fitSearch).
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
