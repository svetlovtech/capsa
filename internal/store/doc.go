// Package store is capsa's store on HelixDB: OKF bundles and concepts with
// their chunks and links, search (vector and by words), agent tokens, the
// consolidation queue, and the audit and query logs. It stores plaintext.
//
// It is the only package that speaks to the graph. Above it the service
// decides and the transports answer; below it only internal/helixdb, the
// client of one server. Every request is built with the SDK, never written
// by hand as JSON, and nothing is sent that was not measured first (the
// probes of docs/helixdb.md, 2026-12-04).
//
// # The graph
//
// One label per node, one type per edge. The property table — every label,
// every property, every index — is the contract's one home, in the package
// comment of internal/helixdb/schema.go; this package defines no label and
// no index. A property that is absent is not there (never null): a pending
// chunk has no `embedding`, a free task has no `lease_until`. A node that
// belongs to a bundle carries it twice, `bundle` (its slug, for the key and
// for people) and `bundle_id` (its uuid, for the service and the tokens'
// restrictions); the equality indexes are on the ids. A concept's key is
// `slug + "/" + path`: unique, and ranged for the listing — a bundle's keys
// are contiguous because `/` sorts before every letter and digit.
//
// # The twelve rules
//
// Every file of this package follows them. Each was measured on the engine
// (docs/helixdb.md §3–6).
//
//  1. A page is a native read: a label-scoped source with the range
//     predicate on ONE sort property, then `order_by`, `limit`, `value_map`
//     (page.go). Never a Cypher `ORDER BY … LIMIT` with a projection — it
//     walks to the end of the index. One bound only, the cursor's: two
//     bounds walk the whole range. An ascending index is read backwards
//     natively too: one bound from the low end and `order_by desc` is a
//     newest-first page (1.1 ms at 6,000 rows, the same as forward); a
//     whole label sorted in memory is 15 ms there and grows with the label.
//
//  2. Every property a page or a lookup filters by has an equality index
//     (`type`, `status`, `bundle_id`, `pending`, a key, a hash). Without
//     one the walk goes on until n rows pass — and `/v2/diagnostics` names
//     the filter (`queries.missing_indexes`). A page never filters with
//     `not`. A membership is exact and is always a typed array parameter: an
//     empty literal list is refused as invalid JSON, an empty parameter
//     answers no rows.
//
//  3. A write is one native request (write.go): its entries run in order
//     and each is conditional on the lane before it. The audit row is the
//     last entry, under the same lane: a refused write writes no row. What
//     hangs under a concept is written in the concept's own request.
//
//  4. The counter is the order. Every audit row and every episode takes its
//     number from a counter node read and grown inside the write's own
//     request; so the numbers follow commits and have no gap, and a feed is
//     a prefix read. The server's add makes an f64 (`20.0`), and the first
//     counter is made as one, so every `seq` is one type; in Go it is an
//     int64 (decode.go). An i64 cursor bound reads f64 keys in a range
//     index. A feed's cursor is the last row shown; an absent `since` is a
//     baseline at the head, the counter's value. The price is contention:
//     writers to different concepts conflict on the counter and send again
//     (rule 9).
//
//  5. The client does the arithmetic on versions. A content write is
//     read–decide–write: the read gives the stored version and the chunks
//     whose text did not change; the request carries `expected` and `new`
//     as i64 parameters and a stale lane is sent again after a new read, a
//     bounded number of times.
//
//  6. Time is the server's, in epoch milliseconds. Every instant in the
//     graph is an i64 of milliseconds since the epoch, set with
//     `helix.ExprTimestamp()` or sent as an i64 parameter — never a
//     parameter of the client's clock when the server must judge it. In Go
//     it is a time.Time at millisecond precision, UTC (`Millis`, `TimeAt`).
//     A native request cannot add a duration to a datetime (`datetime() +
//     5` is `invalid_query`), and the lease needs exactly that:
//     `ExprTimestamp().Add(ms)`. The request's clock is read once: two
//     `ExprTimestamp()` of one request are the same millisecond. A
//     `date_time` parameter — an RFC 3339 string typed as DateTime — is for
//     a stored datetime, and nothing of capsa writes one any more: it
//     compares with a datetime and never with an integer (no rows, no
//     error). An instant that is absent is an absent property, never a zero
//     time. No index of a time is in the contract: the first row at or
//     after an instant is found by a binary search over the counter
//     (`seek.go`), because a filter on a time reads the whole label and a
//     range index on it moves the plan of other reads (docs/helixdb.md,
//     "The seek by a time", measured 2026-12-08).
//
//  7. An edge is created inside the `for_each` body, from the lane's node to
//     the row's node, bound in the body before it. A variable bound in the
//     body is not a list of the iteration outside it, and its answer is the
//     last row's alone. `ForEachParam` over an empty array writes nothing
//     and the next entry still runs. Every field the body references must be
//     present in every row — a null one is "parameter not bound" — so an
//     optional property is two arrays and two passes, never a nullable
//     field.
//
//  8. `Drop()` removes a node with its relationships: `Out(HAS_CHUNK).Drop()`
//     on the lane's node is how a concept's chunks are replaced, by what
//     exists at that moment and never by ids from an earlier read. It
//     answers nothing, whatever it dropped. An EDGE is removed alone with
//     `OutE(label).Drop()` — `Drop()` over `Out(label)` deletes the nodes at
//     the other end (internal/helixdb/live_test.go,
//     TestLiveDropEdgeRemovesTheEdgeAlone). Cypher `DELETE` of a connected
//     node is refused.
//
//  9. A conflict commits nothing, and the whole request is sent again. The
//     write sender (repo.go) resends on `transaction_conflict` — 409, a
//     bounded number of times with backoff, thirty-two sends; a claim by
//     time instead, while the context allows and 30 s has not run out
//     — and answers `ErrConflict` when the server keeps
//     saying it: nothing was written, and the same request can be sent
//     again. Nothing else is sent again: a
//     `unique_constraint_violation` is an unguarded create, a caller's bug
//     (a `UniqueViolationError` names the index); an unknown outcome (408, a
//     fenced 503) may have committed. A resend leaves nothing in the graph,
//     so the sender counts it itself (`Repo.Resends`: the requests, the
//     resends, the exhausted — per process, never a property of a request;
//     `capsa stats` and the admin API's stats read it). A variable a
//     value_map projected is a
//     scalar stream: never read it as nodes later in the request — a lookup
//     is a node stream, and its projection is a variable of its own.
//
//  10. Ids are the nodes' (`$id`, u64 → int64): a concept, a chunk, a
//     version, an episode, a file. Tokens, bundles and users keep their uuid
//     strings (`id`, under an equality index). A lookup is by an indexed
//     property or by `$id`: `N(NodeParam ids)` takes an i64 array.
//
//  11. Content is never logged (AGENTS.md rule 1): no body, chunk text, query
//     or token in a log line, an error or a response. The server's own
//     unique-violation text hashes the value it refused. A token is looked
//     up by the SHA-256 of what the caller sent.
//
//  12. Tests: `-race`, testify, table-driven, no network beyond the test
//     server, no timing, no randomness. `testdb.New(t)` per test gives an
//     empty graph with every index; the tests of a binary run one at a time
//     on it. `testdb.Another(t, testdb.FlushEvery(…))` gives a test a second
//     server of its own, with another flush interval.
//
// # A sequence of requests
//
// An import, a relink pass, an indexer's pass: many requests in a row. Each
// awaited write costs one flush interval of the write-ahead log (about
// 100 ms at the server's default); unawaited it costs about a millisecond,
// and one awaited write makes the earlier unawaited ones durable with it.
// So a sequence is sent with `Unawaited()` and ends with ONE awaited write —
// the last request of a sequence is always awaited (the import's audit row).
// The mode is a per-call option of the write sender, never a flag of the
// package: a request sent alone is awaited. One exception: *a write that
// records use — a query-log row, a token's touch — is never awaited.* It is
// not knowledge: a search answers what the store holds and records that it
// was asked, and the record is in the write-ahead log's buffer when the
// call returns, durable at the next flush — one interval later at most, or
// with any awaited write of any caller before it. What reads it is
// statistics (`QueryStats`, the console's listings); no tool and no write
// path does. A sequence's knowledge is durable before its caller is told
// so, as before.
//
// # The size of one request
//
// The server takes at most 16 MiB in a body, and the SDK's JSON encoder
// writes a control character and `<`, `>`, `&` as six bytes. The write
// sender marshals the request before anything is sent and answers
// `ErrRequestTooLarge` above 15 MiB; what the service accepts can be too
// much on the wire. A write batch above about 1,435 steps exhausts the
// planner (`internal_planner_error`): an import is many requests.
//
// # The lease
//
// A lease is four properties on the task's own node — `lease_token`,
// `lease_holder`, `lease_claimed_at`, `lease_until` — absent when nobody
// holds it. Its predicates have one home, lease.go, in two pairs that must
// not be confused: a claim's view (is the task free, is a lease live, is it
// another token's) and the lease rule's pair for the lane of a CHANGED write (a
// token's write is refused by a lease of another token, ran out or not; a
// writer with no token of its own is refused only by a live lease). An
// unchanged write is never refused by a lease.
//
// # How this package is written
//
// One file per family (bundles, concepts, chunks, links, search, audit,
// querylog, tokens, tasks, episodes) and the core they share:
// repo.go (`Repo`, the errors, the senders, `mapErr`, `opErr`), write.go
// (`writeBatch`, the lanes, `CounterIf`, `AuditIf`), page.go (`Page`), and
// decode.go (`Row`, `Decode`). types.go is frozen. A new write path records its audit row last, in its own request,
// under its own lane (AGENTS.md §4).
package store
