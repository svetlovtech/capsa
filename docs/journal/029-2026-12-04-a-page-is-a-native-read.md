# 029. A page is a native read: what Cypher's LIMIT does not do (2026-12-04)

## Context

With the graph's shape settled ([journal
028](028-2026-12-04-okf-lies-on-the-graph.md)), the store's reads and writes
had to be shaped on what the engine does. PostgreSQL's store lists by a
keyset on `path` or `id`, feeds the changes from the audit id — commit-ordered
only because every audit row waits on one advisory lock — and takes the next
task with `FOR UPDATE SKIP LOCKED`. None of the three has a counterpart in a
server where a request is one transaction and nothing is held between
requests.

**Measured on the image `ghcr.io/helixdb/helixdb:v0.0.21`, 2026-12-04**
(the numbers are in [docs/helixdb.md](../helixdb.md)):

- A Cypher read in index order with a projection — `WHERE seq > $s ORDER BY
  seq LIMIT 50`, `RETURN seq` — walks every entry from the cursor to the
  **end of the index**, 55 µs each, and cuts afterwards: 717 ms at depth
  10,000 of 20,000 rows, 1,188 ms at depth 0, 10 ms near the end. `LIMIT`
  is not pushed down; only the bare node (`RETURN a`) stops at it.
- The same page as a **native** read — a label-scoped source with the range
  predicate, `order_by`, `limit`, `value_map` — stops at its limit at any
  depth: 3–12 ms for 100 rows, strings and datetimes alike, and only the
  asked properties cross the wire (11 KB for 100 concepts without their
  content, 354 KB with it).
- Two bounds walk the whole range between them (340 ms over 20,000 rows); a
  traversal followed by `order_by` sorts the bundle on every page (50 ms);
  a filter beside the range costs 5 ms with an equality index and up to
  900 ms without one, and `not` never uses an index.
- A native write batch with a guarded lane writes a node **with no chunks**
  together with its audit row; the same statement in Cypher ends at `UNWIND
  []` — the node commits, the audit row does not. Four writers on one key,
  twelve rounds: one write each, the sequence 1…12 without a gap.

## Decision

**1. A page is a native read**, never a Cypher `ORDER BY … LIMIT` with a
projection: the source filters the sort property with **one** bound, the
page asks for `n + 1` rows, and the cursor is the last row's key — opaque,
as `cursor.go` makes it. Two bounds are never sent. *Rejected:* the Cypher
form for pages because it is shorter to write; the bare node and a
projection in Go, which carries every concept's content over the wire.

**2. Every property a page filters by has an equality index** — `type`,
`status`, `bundle`, `pending` — and a page never filters with `not`. A
missing index is not a guess: `GET /v2/diagnostics` names the filter that
scans without one.

**3. The listing of a bundle is a keyset on the prefixed key** with the
client's cut at the bundle's prefix ([journal 028](028-2026-12-04-okf-lies-on-the-graph.md)).

**4. The change feed is one request and its cursor is the last row shown.**
The audit sequence comes from a counter node read and grown inside the
write's own request, so it follows commits and has no gap: a reader that
continues from the last row it saw cannot skip one, and the head is the
counter's value — one small read, where PostgreSQL read the page and the
head in two statements. An absent `since` is still a baseline at the head.
*Rejected:* node ids as the order (not commit-ordered: a poller at the
largest id skipped 124 of 500); the server's clock — a timestamp is taken
while a request runs, and requests commit in another order.

**5. A write is one native request** — the lookup, a create lane or an
update lane guarded by the expected version, the old chunks dropped, the
new ones behind edges, the counter, the audit row last, each step
conditional on the lane before it. A refused write answers with an empty
lane and changes nothing; a conflict (409) is sent again whole, a bounded
number of times; the client does the arithmetic and sends the new version
as an integer. *Rejected:* one Cypher statement per write — it cannot write
a concept without chunks together with its audit row.

**6. `claim next` is a page of candidates, then guarded claims.** The
candidates are the ready tasks in the board's order, a native page; each is
claimed by the guarded request of [journal 021](021-2026-12-04-the-lease-invariants-doors.md),
and a claim that lost a race moves to the next candidate. One claim is one
write; what `SKIP LOCKED` gave — two callers, two rows — costs a conflict
and a resend.

## Consequence

**What it gives.** A page in 3–12 ms at any depth; one request for a write
and one for a page; no lock anywhere, and nothing held between requests.

**What it costs and commits us to.** Two languages in one store: the
operation tree for pages and writes, Cypher for one-off fixes and tests —
and the rule of §1 for both. Every new filter comes with its index. The
audit counter is a serialization point: writers to different concepts
conflict and send again. The service's five `InTx` closures become single
requests or explicit read–decide–write steps, and an import is a sequence
of requests with a record of where it stopped.

**A finding on the way, not reproduced:** `Changes` in the PostgreSQL store
reads the page and the head in two statements, so a row committed between
them, under the head, can be left out (read in the code on 2026-12-04).
The store leaves with 0.2.0's successor; the rule here is what replaces it.

## Evidence

Every number: [docs/helixdb.md](../helixdb.md) §3–4, measured 2026-12-04
through the Go SDK v0.5.0 over HTTP; the scripts are not in the repository.
The client that carries both forms: `internal/helixdb/client.go` (commit
59d78e4). The cursor: `internal/mcp/cursor.go`. The pages, the write and
the counter land with the store that carries them.
