package store

// What belongs to no one family of files: what the service needs.

import (
	"context"

	helix "github.com/helixdb/helix-db/sdks/go"
)

// From keeps the nodes whose sort property is at least bound: After's
// inclusive twin, for a prefix keyset whose boundary key is a row of its own
// (ClaimNextReadyTask). The resumes keep After: the last candidate's key
// must not come back.
func (p *Page) From(prop string, bound any) *Page {
	return p.rangeOf(helix.SourceGte, prop, bound)
}

// UpsertConceptInSeq is UpsertConceptIn sent Unawaited, as every request of a
// sequence but its last (doc.go, "A sequence of requests"): the sequence's
// awaited last request makes these durable with it. Without an option it is
// UpsertConceptIn; a stale lane is read and sent again in the same mode.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) UpsertConceptInSeq(ctx context.Context, c *Concept, b *Bundle, actor string, o WriteOptions, opts ...SendOption) (UpsertConceptResult, error) {
	return r.writeConcept(ctx, c, b, true, actor, o, opts...)
}
