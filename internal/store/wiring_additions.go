package store

// The wiring's additions to the store (step W1a): what the service needs and
// no family built.

import "context"

// UpsertConceptInSeq is UpsertConceptIn sent the way a sequence sends its
// requests — Unawaited, like every request of a sequence but its last
// (doc.go, "A sequence of requests"). An import writes a concept a request;
// awaited, each costs one flush interval of the write-ahead log (about
// 100 ms at the server's default). The sequence's LAST request is awaited —
// an import's audit row — and makes these durable with it. Without an
// option it is UpsertConceptIn. The read–decide–write is the store's own,
// whatever the mode: a lane that went stale is read again and sent again in
// the same mode.
//
//nolint:gocritic // hugeParam: a WriteOptions travels by value everywhere, as the frozen signatures take it
func (r *Repo) UpsertConceptInSeq(ctx context.Context, c *Concept, b *Bundle, actor string, o WriteOptions, opts ...SendOption) (UpsertConceptResult, error) {
	return r.writeConcept(ctx, c, b, true, actor, o, opts...)
}
