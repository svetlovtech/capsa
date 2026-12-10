# HelixDB: what capsa's store stands on

Every number on this page is a number of its day, read from the engine's
documentation or measured on its server image. The engine moves between point
releases, so whatever decides a design is looked up and measured again before
it is relied on (AGENTS.md §0).

**The engine.** `ghcr.io/helixdb/helixdb:v0.0.21`: `latest` on GHCR, created
2026-12-02T11:34Z, 87.7 MB, distroless, user `65532:65532`, HTTP on `8080`.
CLI 3.9.0, Go SDK `v0.5.0`. Apache-2.0 (GitHub, read 2026-12-04). A
self-hosted server has no authentication and no TLS: it stays on loopback, on
a private network or behind an authenticating proxy
([hardening.md](hardening.md)).

**The sources, a line a one:**

- Read 2026-12-04: the 134 pages of docs.helix-db.com, the repository's
  codebase map and the docker-image README.
- Measured 2026-12-03/04 on that image, over HTTP, in the Go SDK's wire form
  (the client `internal/helixdb` uses): the benchmark corpus (897 concepts,
  5,758 chunks of 1024-d vectors, 534 links) and two synthetic labels of
  20,000 rows.
- Measured 2026-12-08 on the pinned image's binary, in memory,
  `HELIX_WAL_FLUSH_INTERVAL_MS=1`, on a loopback port of its own, on a host
  other work shared: the seek by a time (section 3).
- Latencies are p50 unless said.

## 1. The model

- One label per node and per edge type, fixed at creation. A multigraph: two
  edges of one type between two nodes are two edges.
- One request is one transaction, under serializable snapshot isolation: a
  write batch commits whole or not at all. No transaction spans requests and
  there is no lock; a condition guards a write inside one request
  ([§4](#4-the-write-path)).
- A Cypher statement that writes is one transaction; Cypher has no batch type.
  A request mixes no graph mutation with index DDL.
- Node and edge ids are two `u64` sequences, and an id is not commit-ordered: a
  poller at the largest id skipped 124 of 500 nodes (2026-12-03). A total order
  is a counter node ([§4](#4-the-write-path)).
- Uniqueness is a unique node equality index; an edge has none (issue #1352,
  open on 2026-12-03).
- Properties are scalars, typed arrays or nested objects; only top-level
  properties are indexed. Cypher refuses to store a map ("stored properties
  must be scalars or homogeneous scalar lists"); the native API stores a typed
  object.
- Datetimes are stored as datetimes since v0.0.17; a datetime compared with
  text matches nothing. `date_time` is a parameter type.

## 2. Errors, and what a write does with them

| Answer | Meaning | The store |
|---|---|---|
| 409 `transaction_conflict` (retryable) | Nothing committed: another request wrote what this one had read | Send the whole request again, a bounded number of times, with backoff |
| 409 `unique_constraint_violation` | Nothing committed; the same request fails again | An unguarded create: a bug in the caller |
| 429 `resource_limit`, `query_memory_limit_exceeded` | Nothing written; the same request fails again | Split the batch |
| 429 `index_backpressure` (retryable) | Nothing committed; unpublished index work is over its limit | Send it again unchanged, with backoff |
| 408 `query_deadline_exceeded` | The outcome is unknown: a durable write may have been applied and may still become durable | Read the state back before sending anything |
| 503 `writer_fenced_commit_outcome_unknown` | Another server opened the storage as writer | Never send again blind; stop the fenced server |
| 400 `constraint_verification_failed` | A Cypher `DELETE` of a node that has relationships | `DETACH DELETE`, or the native `Drop()` |

"A transaction may commit after the caller stops waiting once commit
completion has taken ownership" (the codebase map): a cancelled or timed-out
context is not a rollback.

## 3. Reading in order — the cursor of every listing

A page is a native read: a label-scoped source with the range predicate on
the sort property, then `order_by`, `limit`, `value_map`.

```
nodes_where($label = L and sort > $after) → order_by(sort) → limit(n) → value_map(…)
```

Measured 2026-12-03/04 on the image, over 20,000 rows with 50–100 rows asked:

| Shape | p50 |
|---|---|
| Native, integer key, at depth 0 / 10,000 / 19,900 | 4.6 / 7.4 / 5.8 ms |
| Native, string key; datetime (a descending index) | 5.3 ms; 4.7 ms |
| Native, 800 rows | 42 ms |
| Cypher with a projection: `RETURN a.seq … LIMIT 50`, depth 10,000 | 586–717 ms |
| Cypher with a projection, depth 0; LIMIT 800 at depth 10,000 | 1,188 ms; 590 ms |
| Cypher, the bare node: `RETURN a … LIMIT 50` | 5.1 ms |
| Two bounds: `k >= lo AND k < hi`, 1,000 / 20,000 in range | 67 / 340 ms (829 ms with the lower bound near the end) |
| Traversal from one node, then `order_by` (a bundle of 20,000) | 48–52 ms, whatever the limit |

The rules these numbers stand on:

- No page, feed or listing is a Cypher `ORDER BY … LIMIT` with a projection:
  it walks every index entry from the cursor to the end (about 55 µs each) and
  cuts afterwards, so its cost follows the cursor's depth, not the page.
- A page takes one bound: two bounds walk the whole range between them.
- A node without the indexed property is not in a range index. A page on that
  index hands such nodes back first in one run and leaves them out in another
  (v0.0.21, 2026-12-05: `ORDER BY rank` with no bound), so an unbound page is
  never read as "all", a sort property is never left absent, and what must
  find the nodes that lack one pages on `key` and filters with `not has`.
- A filter beside the range needs an equality index on the filtered property:
  4.7–6.3 ms with one; without it the walk goes on until `n` rows pass (23 ms
  at one row in seven, 535–900 ms when the matches are far). `not` never uses
  an index (876 ms). A membership is exact: no such value or an empty list
  gives no row; case and prefixes do not match.
- The listing of one bundle is a keyset on the prefixed key — `key` is
  `slug + "/" + path`, and `/` sorts before every letter and digit: `LIMIT
  n + 1`, cut to the prefix by the client. A traversal from the bundle node
  sorts the whole bundle on every page.
- Fetch by a list of ids takes the native id parameter: 2–5 ms for 20–100
  concepts with their text (a Cypher literal list 6–12 ms, `UNWIND $ids … WHERE
  id(n) = i` 170–650 ms). A concept with its counts is 3.8 ms, its chunks
  3.5 ms, two hops of links 1.5 ms.

**The exact lookups are index hits** (measured 2026-12-06 on v0.0.21). Every
read of `internal/store` by a full key was sent as the Repo sends it, to an
in-memory server holding the benchmark corpus as `capsa import --wrap` stores
it without an embeddings provider (898 concepts, 5,758 chunks, all pending),
then again after 20,000 rows of a label the graph does not use were written
beside it, with no index on it. p50 / p95 in ms over 200 sends each
(`BenchmarkST1Lookups`; run with `-bench` alone):

| The lookup — the Repo method | Its statement | What serves it | The corpus | Beside 20,000 rows |
|---|---|---|---|---|
| a bundle by its slug — `GetBundle` | a page with one equality filter (`Repo.Lookup`) | `bundle.slug`, unique | 0.63 / 0.86 | 0.65 / 0.85 |
| a concept by its bundle and path — `GetConcept` | two requests: the bundle by its id, then the concept by its key | `bundle.id`; `concept.key`, unique — the bundle's slug and the path in one string | 3.21 / 4.23 | 3.28 / 4.28 |
| a write's pre-read — `readConceptOf` | `Concept WHERE key = $v`, its chunks in the same request | `concept.key`, unique | 2.48 / 3.46 | 2.39 / 3.12 |
| a chunk by its id — `OneByID` | `N($ids)`, the native id parameter | the node's own id | 0.45 / 0.61 | 0.50 / 0.61 |
| a version by its number — `GetVersion` | the node by its id, `Out(HAS_VERSION)`, `version = $n` | the node's own id; the filter runs over one concept's versions | 0.51 / 0.64 | 0.49 / 0.77 |
| the lease of a task — `GetTaskLease` | the node by its id, a predicate on it | the node's own id; no index on a lease property (the token is asked of one looked-up node alone, never of a label — `TestLeaseReadsNameNoMissingIndex`) | 0.61 / 0.78 | 0.62 / 0.91 |
| a token by its hash and by its id — `GetTokenByHash`, `GetToken` | a page with one equality filter | `token.hash`, unique; `token.id` | 0.54 / 0.70; 0.52 / 0.63 | 0.52 / 0.71; 0.50 / 0.60 |
| a session by its hash — `GetSession` | `Session WHERE hash = $v` and an expiry later than the server's clock | `session.hash`, unique | 0.77 / 1.00 | 0.71 / 0.87 |
| a user by the login — `GetUserByLogin` | a page with one equality filter | `user.login`, unique | 0.49 / 0.61 | 0.51 / 0.63 |

The largest move of a p50 beside the 20,000 rows is +9.5 % (a chunk by its
id); the rest are within 9 % either way, and after the 4,000 sends
`queries.missing_indexes` was `pass` ("No missing index in 8234 recent
queries"). `TestExactLookupsAreIndexHits` reads the engine's two checks after
each lookup on a server of its own; `TestExactLookupLatency` (the pinned image,
`HELIX_BIN`) keeps the p50 of each under 20 ms on a stand where the same
lookups answered 0.38–0.98 ms p50. The lookups keep no memory
(`VmRSS`, 2026-12-06): 392 MiB after the import, 388 MiB after 2,000 lookups,
422 MiB with the 20,000 rows (about 1.7 kB a row) and 401 MiB after 2,000
more.

**The seek by a time (measured 2026-12-08).** No index of a time is in the
contract. `Repo.FirstChangeSince` (`internal/store/seek.go`) finds the
first row at or after an instant by a binary search over the counter. Conditions of every number to the end of this
section: the server of the sources above, and synthetic rows through the
graph's own indexes, in batches of 2,000 — 100,000 `Audit` rows (a tenth
hidden from the feed), their times over a year back from the run, nine tenths
over the first eleven months and a tenth over the last month — written as the
product writes them, an i64 of milliseconds. p50 / p95 in ms at three points
of the year.

Without an index (15 calls a point). A filter on a time reads every row of
the label, whatever the point and however many rows match: about 35 µs a row.

| The request | Beginning | Middle | Last month |
|---|---|---|---|
| the first change: `at ≥ T`, `ORDER BY seq`, one row | 4492 / 6060 | 3760 / 4248 | 3816 / 4136 |
| the same filter, no order (a label scan) | 4.4 / 8.0 | 1764 / 1852 | 3800 / 5588 |

With a range index on the time — `audit.at`, ascending, created as `Ensure` creates every index (50 calls a point). The
build over the seeded rows took 3.58 s and 2.76 s over 101,000 audit rows; a
read went out every 100 ms meanwhile and every one was answered, the slowest
in 9 ms.

| The request | Beginning | Middle | Last month |
|---|---|---|---|
| the first change: `at ≥ T`, `ORDER BY at` — the seek | 0.72 / 1.04 | 0.69 / 1.40 | 0.72 / 2.96 |
| the first change: `at ≥ T`, `ORDER BY seq` — not served (one point, 15 calls) | 4725 / 5569 | — | — |

The second way (50 searches a point): the smallest `seq` whose `at` is at or
after T, by ⌈log₂ N⌉ probes — `seq ≥ mid`, ordered by `seq`, one row, a hit
of the `seq` index: 17 requests and 13.3 / 13.2 / 13.8 ms a search at the
beginning, the middle and the last month (0.78 ms a request), every search
finding the row the index seek answers. The store reads the head first (one
row, backwards) and sends one landing request when the last probe was not the
row.

**The ruling (2026-12-08): the binary search, and no index.** The search
needs no index, no build and no schema, and the plan of no other read moves.
An index costs the first start of every process one build — 3.6 s over
100,000 rows (36 µs a row). The writes cost nothing measurable with the
index (1,000 one-row writes, p50 1.9 ms, p95 2.9–3.9 ms with and without).
`ExprTimestamp()` stores an i64 of milliseconds and a datetime constant stores
a datetime; a bound of one type never matches a row of the other, and no build
says so. `audit.at` is the one index worth adding when a seek must be one
request.

**What the read assumes.** The seek assumes that `seq` and the server's
clock rise together. A feed opened at a time rests on it: after the clock
stepped back, a change written before the step, at a time at or after the
bound, stays below the cursor and is skipped, and a change from before the
time, written after the step, is shown. The tests beside
`internal/store/seek.go` pin each answer; none of it is measured on the
engine's own clock.

The feed narrowed to one concept (measured 2026-12-09, `BenchmarkAuditPath`,
the pinned image's binary in memory, 21 calls a point). `memory_changes` with
`path` filters the audit rows by the concept's path beside the feed's own
filters. At 5,000 audit rows of one bundle, twenty of them the concept's:

| The page | p50 / p95, no index on `path` | p50 / p95, `audit.path` equality |
|---|---|---|
| one concept, 20 rows | 327.9 / 370.0 | 18.5 / 23.2 |
| the whole bundle, 100 rows | 19.1 / 25.4 | 17.8 / 21.1 |

Without the index the page of one concept costs seventeen times the bundle's,
and `/v2/diagnostics` names `Audit.path (node equality)` under
`queries.missing_indexes`; with it both pages cost the same. So `audit.path`
is in the schema, and `Ensure` builds it at the next start.

## 4. The write path

One write is one native request, and its entries run in order:

```
1  c    lookup: the concept under the key
2  n|u  create, only when c is empty | update, only the row at the expected version
3      for_each chunks: a node per row, an edge from the lane's node to it — the create
         lane; on the update lane, a row that no stored chunk answers
3' m   the update lane, when the new chunking is not the stored one: the stored chunks
         nobody keeps are marked (ord = -1); a row with a stored twin takes ONE of them
         by its heading and text and keeps it as it stands — vector, model, flag; the
         marked ones no row took are dropped, last
4  ctr  the counter, +1 — only when a lane was taken
5  a    the audit row, from the counter's new value — only when a lane was taken
```

No vector crosses a write: the read asks a chunk for its ordinal, heading and
text, and the client sets the new chunking against the stored one.

- The chunking that is the stored one sends no chunk row, marks no node and
  drops none: every node stays, with its vector.
- A row on the ordinal of a stored chunk that keeps its heading and text is
  not sent. The others are: one with a stored twin elsewhere takes that node
  (`ord = -1 AND heading AND text`, the first one left), one with none is a
  new pending node, and what no row took is dropped.
- The match is a scan of the concept's chunks a row, so a chunking that moves
  every chunk of a large concept pays it for each row; the common edit (a text
  changed, a section added) names its own rows alone. An indexed match — a
  fingerprint property on `Chunk` with an equality index — closes a full move;
  it is a change of the schema and is not built.

**A property of the node a request looked up is carried into its add**
(measured 2026-12-09 on the test server the suite starts, in memory, by
`TestASessionCarriesItsUsersLogin`). In an `AddN` from a node variable, a
property whose value is an expression — `Expr::Property("login")` on the
wire — is read from the node the add starts from, the one the lookup
answered. `CreateSession` writes a session's `user_login` from its user in
that request and reads it back in its projection; the session's one read
answers it. No second request, no index.

The times on this shape (`BenchmarkH1UsagePreread`, 2026-12-05, in memory, a
vector on every chunk, one run; p50 / p95 ms):

| chunks | the stored chunking, no version expected | under an expected version | the common edit |
|---|---|---|---|
| 3 | 7.6 / 9.6 | 7.9 / 10.2 | 14.3 / 16.6 |
| 300 | 16.3 / 22.5 | 14.6 / 17.4 | 27.2 / 33.4 |
| 1,000 | 24.8 / 28.0 | 24.5 / 28.5 | 73.5 / 76.5 |

Upper bounds from the same benchmark with the create lane carried in every
request (2026-12-05): the stored chunking 19.2 / 23.1 at 100 chunks, 124.9 /
169.6 at 2,000, 204.1 / 232.3 at 4,000 and 408.1 / 456.0 at 8,000; the common
edit 24.1 / 29.9, 284.1 / 343.1, 743.2 / 750.3 and 2,309.5 / 2,427.6. A
chunking that moves every chunk: 13.6 / 17.6 at 3 chunks, 724.7 / 858.4 at 300
and 8,995.9 / 9,634.7 at 1,000.

Where the time goes (2026-12-05):

- The create lane is carried only when the read found nothing: with both
  lanes in one request the engine walks every row of the stored chunking (48 KB
  at 300 chunks, 134 KB at 1,000). The stored chunking sends 8.4 KB at 300
  chunks, and a concept removed between the read and the write is read again
  and made then, one round more.
- The pre-read is 0.7 ms at three chunks, 4.2 at 300 and 10.0 at 1,000 (about
  12 µs a chunk), and it is the margin by which a write of 300 chunks stands
  at about twice one of three: 2.14 with no version expected, 1.85 under one.
- A full move is the scan squared: 725 ms at 300 chunks, 9.0 s at 1,000.
- The common edit marks with the kept list and drops, two walks of the
  concept's chunks: 11 ms over the stored chunking at 300 chunks, 49 at 1,000.

Measured through the Go SDK on the image (2026-12-04):

- A concept with no chunks is written with its audit row in both lanes. In
  Cypher the same statement ends at `UNWIND []`: the node commits, the audit
  row and the `RETURN` are skipped.
- A refused write changes nothing and answers with an empty lane: a create
  over an existing key, a stale version, a missing concept.
- Twelve rounds of four writers on one key: exactly one write each, with its
  chunks, its edges and its audit row; creates answered 12 written / 10
  "exists" / 26 `transaction_conflict`, updates 12 / 8 / 28. The audit
  sequence was 1…12 and 1…24: distinct, without a gap.
- A plain `CREATE` under a unique index, four clients: one node each round.

The rules:

- The edge goes inside the `for_each` body. A variable bound in the body is
  not a list of the iteration outside it: five chunks, one edge; an empty
  array makes it "not bound" and the request fail.
- The client does the arithmetic. The server's `add` makes an `f64`
  (`expected + 1` is stored as `2.0`); the new version is sent as an `i64`.
- The counter is the order. Every write that records a row reads and grows
  one node, so no two committed writes share a sequence number and the feed's
  reads are prefix reads. The price is contention: writers to different
  concepts conflict too, and send again.
- A request body is at most 16 MiB, and a write batch above 1,435 steps (5,975
  entries) exhausts the planner's budget (`internal_planner_error`, issue
  #1361, open on 2026-12-03), so an import is many requests.
- The largest concept is the body's, not the chunks': a `for_each` is one step
  whatever its rows — a concept of 8,000 new chunks is written in one request,
  879 ms, a body of 997 KB (2026-12-05, in memory). Above 15 MiB of body
  `Repo.Send` answers `ErrRequestTooLarge` before anything is sent, a typed
  error and nothing written; a request over MCP is refused earlier, at its
  own 4 MiB.
- Edges in batches: 20,000 edges in one Cypher statement answer
  `resource_limit` "query live buffers exceed the memory budget", nothing
  written; 2,000 per statement is fine.
- Mass deletes in one Cypher statement work: 5,758 chunks 1.07 s, 899 concepts
  0.35 s, 20,000 rows 1.61 s, a whole graph 5.33 s. Memory is not returned
  until compaction.

Cypher, for one-off fixes and for tests:

- No `MERGE`, `UNION`, variable-length paths, subqueries, `FOREACH` or
  `substring`. `ORDER BY` needs its `RETURN`.
- `UNWIND []` ends the statement: what came before is written, what follows is
  skipped.
- A lookup keyed by an `UNWIND` variable scans the label per row: `UNWIND $rows
  AS r MATCH (a:X {seq: r.seq}) SET …` runs into the 30 s deadline. Use
  `head(e)`/`last(e)`, or the native id parameter.
- A deleted node's row survives `DETACH DELETE` inside the same statement: five
  old chunks made twenty new ones a hundred. `WITH DISTINCT c` right after.
- `DELETE` of a connected node is refused; the native `Drop()` removes a node
  with its relationships (measured 2026-12-04).
- Returning a variable the request never bound: `internal_planner_error`,
  "return variable `u` has no executable binding".

**The vectors' sidecar (2026-12-08).** `capsa export --vectors` reads a
bundle's vectors in pages of 100 concepts, one native read each. `capsa
import` stores a sidecar in requests of 200 vectors at most, sent unawaited,
the last awaited. Measured with `BenchmarkVectorsSidecar` on the test suite's
server binary (`HELIX_BIN`), its graph in memory, the fake embeddings provider
at the width 1024, without `-race`:

| What | Size | Time |
|---|---|---|
| the export's page: 50 concepts, 1,050 vectors | 1 request, 6290 KiB answered | 718 ms |
| the file, gzip | 162 KiB: the fake's vectors compress; a model's are about 4.1 KiB a vector | — |
| the import: 1,050 vectors taken, 0 pending after | 10 requests, 3464 KiB; the largest 693 KiB, and the engine took it | 2.559 s |
| the indexer's pass on the same chunks, the same fake provider | 90 requests, 3460 KiB; the largest 69 KiB | 4.001 s |

The last row is for the order of magnitude only: what a real provider costs
is not measured here. The page is bounded by concepts, not by vectors: a
concept of many chunks makes one large answer.

**An import's base (2026-12-09).** Before it writes, an import reads which
stored concept differs from its file and what the last import stored of each:
two requests, for the changed files alone. A prune reads the base of every
concept of the bundle. Measured with `BenchmarkImportBase` on the test
suite's server binary (`HELIX_BIN`), its graph in memory, without `-race`, on
a host other work shared: one bundle of 1,000 concepts, a file each, no
links; 21 sends a read, after 2 that are not timed. p50 / p95 in ms.

| The read | Requests | p50 / p95 | Bytes answered |
|---|---|---|---|
| `StoredHashes`: the paths and content hashes of the 1,000 concepts | 1 | 11.7 / 17.2 | 115,641 |
| `ImportBases`: the base of the 100 whose file changed | 1 | 8.5 / 13.5 | 15,916 |
| `ImportBases`: the base of all 1,000, a prune's | 1 | 63.6 / 85.7 | 161,917 |
| `MissingConcepts`, 900 paths kept: what a prune would take | 3 | 76.1 / 101.5 | 223,746 |

The import that asked the first two reads — 100 files changed of 1,000 —
sent 2,016 reads and 2,002 writes in 6.8 s: the base is two requests of
4,018 and 20.2 ms of its time. The first import of the same files sent 2,016
reads and 2,001 writes in 12.7 s. A file that did not change is sent again
and changes nothing, so a second import sends what the first does, however
few files changed.

## 5. Search

On the benchmark corpus, through the engine and not through the product (a
spike's own loader): 75 questions, the product's own vectors.

| Arm | p50 | R@5 | MRR |
|---|---|---|---|
| Vector, whole index | 13.0 ms | 75.7 % | 0.594 |
| Vector, prefiltered by the traversal bundle → concepts → chunks | 58.8 ms (p95 96.1) | 75.7 % | 0.594 |
| The same with the status and model filters | 112.1 ms | 75.7 % | 0.594 |
| Vector, an index partitioned by bundle (a tenant index) | 10.4 ms (p95 18.0) | 75.7 % | 0.594 |
| BM25, whole index | 7.4 ms | 58.6 % | 0.419 |
| BM25, prefiltered by the traversal | 42.6 ms | 58.6 % | 0.419 |

- No search shape moved a number. The restriction is a prefilter — traversal,
  then exact scoring of the candidates — never a filter after a whole-index
  search. A vector prefilter is exact up to 800 candidates, or 8,192 whose
  vectors total 24 MiB; the whole-index result cap is 800, and `k = 800` works
  prefiltered too.
- A tenant-partitioned index gives the whole index's speed with the isolation:
  built in 12.2 s over the corpus, serial; an unknown tenant is no hits and no
  error; a record without the tenant property is not indexed. It is not the
  default: dropping a record that has the tenant property but no vector fails
  an index check on this image (issue #1327, closed 2026-12-03, after the
  image was built), and a pending chunk is exactly such a record. It is
  adopted with an image that carries the fix.
- The text index is BM25 (k1 1.2, b 0.75) over lowercased runs of Unicode
  letters and digits. `_`, `-`, `@`, `.`, `:` separate terms, so
  `backend_runet_ip` is found by `backend`; there is no stemming; a run of Han
  or kana characters is one term, so Chinese and Japanese are not searchable
  by word; camelCase is not split. A string-array property is one document;
  terms are ORed; there is no phrase, prefix or fuzzy match. A BM25 score is read
  through a named binding (a `ValueMap` names no `$score`; 2026-12-06).
- The vector index has one dimension and one metric, stored as `f32`. A record
  without the property is not indexed, and a wrong dimension, a NaN, a zero or
  a null fails the write; a pending chunk has no `embedding` property. HNSW
  with `m = 16` and `ef = max(k, 100)`: two builds over one data differ in the
  tail (top-20 identical on 73 of 75 questions).
- No fusion and no reranking in the engine: the application fuses and reranks
  ([design.md](design.md)).

A path prefix and a stale filter on a search (`path_prefix` and `stale` in
[mcp.md](mcp.md) §6). Measured 2026-12-09 on a throwaway server of the
pinned image, one process, without `-race`, through the store's two
searches: one bundle of 300 concepts in 10 folders of 30, one chunk each
with a unit vector of 1024 dimensions from a fixed seed; `limit = 20`; 15
runs after 2 warm-ups. With a prefix that keeps every concept, the top 20
are the search's own, in order, in both modes
(`TestAPrefixThatKeepsEveryConceptChangesNoHit`).

| Prefix | Concepts kept | Vector, p50 | Word, p50 | Hits outside the prefix |
|---|---|---|---|---|
| none | 300 | 10.2 ms | 7.1 ms | — |
| `f` | 300 | 12.2 ms | 7.5 ms | 0 |
| `f03` | 30 | 5.7 ms | 5.5 ms | 0 |

- The prefix is a filter on the concept's `path` inside the traversal, and
  `path` has no index: the engine's diagnostics name no scan of it.
- One bound on the key alone is not exact. The same day, three bundles of
  300 concepts and a prefix that keeps a tenth: 17 of the 20 hits sorted
  after the prefix. A filter on the path needs no bundle's slug.

The stale filter reads the candidates four times the limit wide. The same
day and server: 200 concepts with one chunk each, the vectors of the test
provider, `limit = 8` through the service, first with every concept fresh,
then with every one stale.

| The bundle's concepts | `stale` | Hits | `filtered` | p50 |
|---|---|---|---|---|
| fresh | none | 8 | 0 | 16.0 ms |
| fresh | `exclude` | 8 | 0 | 16.3 ms |
| fresh | `only` | 0 | 32 | 16.5 ms |
| stale | none | 8 | 0 | 17.0 ms |
| stale | `exclude` | 0 | 32 | 17.8 ms |
| stale | `only` | 8 | 0 | 18.3 ms |

The wider read costs nothing measurable: every row is within the spread of
the runs.

A created range on a search (`created_after` and `created_before` in
[mcp.md](mcp.md) §6): two comparisons on the concept's `created_at`, the time
of its first write, inside the traversal and in both modes. The lower bound is
a `>` of the bound less a millisecond: for a property of whole milliseconds
it keeps the bound's own instant. Measured 2026-12-09 on a throwaway server of the
pinned image, one process, without `-race`, through the store's two searches:
one bundle of 300 concepts and one of 3,000, one chunk each with a vector of
1024 dimensions the test makes from the concept's index; `created_at` is
written by the test's own hand, each concept at the year's share
`(7i mod n) / n`; `limit = 20`; 15 runs after 2 warm-ups
(`TestCreatedRangeCostOf300Concepts`, `TestCreatedRangeCostOf3000Concepts`).

| Range | Concepts kept | Vector, p50 / p95 | Word, p50 / p95 | Hits outside the range |
|---|---|---|---|---|
| none | 300 | 13.6 / 18.0 ms | 10.3 / 19.6 ms | — |
| every concept | 300 | 14.2 / 27.1 ms | 11.1 / 24.0 ms | 0 |
| a tenth | 30 | 9.3 / 28.5 ms | 6.7 / 9.9 ms | 0 |
| since the middle, one bound | 150 | 10.1 / 16.6 ms | 8.9 / 17.6 ms | 0 |
| before the middle, one bound | 150 | 11.9 / 19.2 ms | 8.3 / 15.0 ms | 0 |
| none | 3,000 | 79.2 / 102.0 ms | 38.9 / 52.3 ms | — |
| every concept | 3,000 | 81.8 / 133.6 ms | 54.8 / 70.1 ms | 0 |
| a tenth | 300 | 25.9 / 34.2 ms | 21.8 / 39.5 ms | 0 |
| since the middle, one bound | 1,500 | 49.0 / 84.7 ms | 31.1 / 41.8 ms | 0 |
| before the middle, one bound | 1,500 | 52.2 / 61.9 ms | 31.8 / 40.5 ms | 0 |

- Under every range, in both modes, the answer is the exact order of the
  concepts in range, and the recall at 5 against that order is 5 of 5. A range
  that keeps every concept answers the search's own 20 rows, in order
  (`TestARangeThatKeepsEveryConceptChangesNoHit`); no hit falls outside a range
  (`TestASearchIsNarrowedToTheCreatedRange`).
- `created_at` is under no index, and none is added: the engine's diagnostics
  name the range `Concept.created_at (node range)`.

A concept's nearest concepts, for the near edges ([design.md](design.md), "Near
edges"). Measured 2026-12-09 on a throwaway server of the pinned image, one
process, without `-race`: one bundle of 1,500 concepts and 6,000 chunks, every
chunk a unit vector of 1024 dimensions from a fixed seed, `k = 13`
(`BenchmarkNearEdges`, `internal/store/near_bench_test.go`).

A vector search is keyed by a parameter alone: a stored chunk's vector cannot
key one inside the request, wherever its source is bound. The engine answers
`Query error: vector search query expression must evaluate to a numeric array,
got Null`. A concept's neighbours are two requests in the store: its vectors
read (86,761 bytes for four), then sent back as the keys of its searches. The
service never sees a vector.

| What keys a concept's search | p50 | p95 | Time per 1,000 concepts | The answer |
|---|---|---|---|---|
| Its four chunks, four searches in one request | 607.9 ms | 685.5 ms | 613.3 s | 3,152 bytes |
| Its first chunk | 160.1 ms | 196.5 ms | 164.1 s | 788 bytes |
| The mean of its four vectors | 158.3 ms | 186.1 ms | 160.3 s | 801 bytes |

- Four searches in one request take four times one.
- Three `NEAR` edges a concept, 4,500 in all, 16 concepts' a request (94 pages,
  the last awaited): the unawaited pages 1.428 s, the awaited write 12 ms.
- The bundle graph with the edges as a fifth answer: 480 ms and 340,923 bytes
  against 331 ms and 171,254 bytes. One read each, not a median.
- After a page's write one read asks its targets for their versions, 48 ids a
  page: p50 1.56 ms, p95 2.91 ms, 1,233 bytes, 95 reads on the same corpus
  (2026-12-09).

A search answers a concept's own chunk count plus 13 rows: its own chunks
come first, and 13 other rows stand behind them at any count. One search by
the mean, 200 concepts a `k` on the same corpus (2026-12-09):

| `k` | p50 | p95 |
|---|---|---|
| 13 | 171.3 ms | 207.6 ms |
| 29 | 165.3 ms | 192.4 ms |
| 141 | 175.5 ms | 207.5 ms |
| 525 | 190.4 ms | 221.6 ms |

There is no cap: at 525 a search costs what it costs at 13.

## 6. Durability and operations

Measured on throwaway containers, 2026-12-04, and read from the release notes
of v0.0.13–v0.0.21, unless a line says its own day.

- A durable write costs one WAL interval plus 1–2 ms. The interval is
  `HELIX_WAL_FLUSH_INTERVAL_MS`, 1–60000, 100 by default: 100.9 ms at 100,
  20.7 at 20, 11 at 10, 6 at 5, 2.3–3.3 at 1. With `X-Helix-Await-Durable:
  false` a write answers in about 1 ms, and a crash before the next upload
  loses the writes since it, a suffix of the write order (250–298 of 300 lost,
  killed at once). One awaited write makes the earlier unawaited ones durable
  (12 of 12 and 10 of 10 runs).
- A sequence ends with one awaited write — an import's is its audit row.
  Counted through the product on 2026-12-05 (`capsa import` of a bundle that
  does not exist yet, three concepts, `--index=false`, behind a proxy that
  notes `X-Helix-Await-Durable` on every request): 51 requests — 31 index
  checks at the process's start, then the import's 20: 13 reads and 7 writes,
  6 unawaited and the row awaited. Forty imports through the CLI, each its own
  new bundle, a fresh in-memory server of v0.0.21 a run (2026-12-05; p50 / p95
  in ms):

  | `HELIX_WAL_FLUSH_INTERVAL_MS` | two awaited writes | one awaited write |
  |---|---|---|
  | 1 | 101 / 136 | 89 / 122 |
  | 100 — the engine's default | 383 / 579 | 283 / 385 |

  The 194 ms between the two intervals at p50 is the one awaited write, about
  one interval; the rest is the process's start. At 100 ms the index checks of
  a start (`Config.NewRepo` → `helixdb.Ensure`) wait on the server's flush
  cycle when a process wrote just before: 219–311 ms for the checks of one
  start (two or three of the first eleven wait a flush, 79–92 ms or 100 ms
each), against 31–45 ms at 1 ms and at 5, and sent unawaited they gained
  nothing. At 5 ms a start costs about 36 ms of 33 round trips
  (`TestEnsureSendsTheChecksOfAStart` pins the count).

  A start after a write (2026-12-05, a durable server of v0.0.21 with
  `HELIX_DATA_DIR` on an ext4 volume; 40 starts of `capsa stats` through the
  CLI; p50 / p95 in ms):

  | `HELIX_WAL_FLUSH_INTERVAL_MS` | a start after a write | a start on a quiet server |
  |---|---|---|
  | 1 | 40.2 / 50.6 | 32.0 / 43.2 |
  | 5 — the recipe's | 40.7 / 51.7 | 38.0 / 50.2 |
  | 100 — the engine's default | 233.7 / 322.8 | 33.2 / 47.0 |

- The interval the recipe names is 5 ms. An awaited write — every put, every
  claim, an import's audit row — returns at the next flush, so the interval is
  what a write costs beyond its own work. `docker-compose.yml` sets
  `HELIX_WAL_FLUSH_INTERVAL_MS=5` on the server it starts; an operator who
  runs `helix-server` as a plain process sets it on the server
  ([the setup skill](../skills/capsa-setup/SKILL.md), path C), for capsa does
  not set an engine's variable on a server it does not start. Measured
  2026-12-05 on one durable server of v0.0.21 (`HELIX_DATA_DIR` on an ext4
  volume of one Linux host, through `/mcp`; p50 / p95 in ms):

  | `HELIX_WAL_FLUSH_INTERVAL_MS` | a put | the server's CPU a put¹ | idle, 5 s | the WAL in 60 s |
  |---|---|---|---|---|
  | 1 | 19.9 / 25.9 | 38.5 ms | 170 ms | +16.3 MiB |
  | 5 — the recipe's | 22.3 / 28.9 | 38.1 ms | 90 ms | +15.6 MiB |
  | 10 | 23.7 / 36.2 | 37.2 ms | 60 ms | +15.4 MiB |
  | 20 | 35.8 / 43.4 | 36.8 ms | 40 ms | +14.7 MiB |
  | 100 — the engine's default | 70.3 / 80.1 | 30.1 ms | 20 ms | +7.6 MiB |

  ¹ A put every 100 ms, each its own concept: the server's CPU (utime +
  stime) over the window, divided by the puts that fitted it. Another disk was
  not measured. A search waits for no flush — its two writes record use and go
  unawaited: 13.8 / 21.4 at 5 ms and 13.3 / 19.1 at 100 (the same day).
- Without the header a success means durable — on a volume (`HELIX_DATA_DIR`)
  or S3-compatible storage, GCS or Azure. In memory, the default, everything
  is lost at the stop.
- A restart on a volume with 20,000 nodes: about 0.31 s to `/readyz`, the
  first count 120 ms, 36.6 MiB. Start-up follows the interval: ready in 2.2 s
  at 100 ms, 0.07–0.13 s at 1 ms.
- Memory is the caches'. The corpus — 23.6 MB of vectors — takes the server
  from 178 MiB after the load to 462 MiB with two indexes and 741 MiB after
  150 searches; the cache budgets total 960 MiB of a 1.3 GiB limit. An index
  build while a dropped generation awaits compaction was OOM-killed at a 900
  MiB limit; 1,300 MiB held.
- Telemetry is on by default: nothing in the logs, but the server connects to
  `telemetry.helix-db.com:443` after its first queries.
  `HELIX_TELEMETRY_LEVEL=off` or `DO_NOT_TRACK=1` turns it off; a server capsa
  starts itself — the compose file, the smoke test — is started with one of
  them.
- The storage format moves one way: version 8 on v0.0.19's first open, 9 with
  the first substring index (v0.0.20); v0.0.21 and v0.0.20 can be mixed. An
  older image started as writer on upgraded storage fences the running writer
  before it refuses. The data is copied before an upgrade.
- The grep step is a literal (`GrepNodesWithin`, CLI 3.9.0; measured
  2026-12-06 on v0.0.21 by `TestLiveGrepIsLiteralAndAnIndexHit`): a dot, a
  parenthesis and a star match themselves, the case is folded only when asked,
  and `$match_count` and `$matches` bind after it. capsa builds no substring
  index — with one, a read of the chunks was no faster (5,000 chunks, a needle
  that matches nothing: 30–46 ms both ways, 2026-12-06) — so the storage format
  stays where it is. `memory_grep` sends no grep: it walks the stored source
  of a bundle's concepts, a native page of 128 behind one bound of the key
  index, the needle looked for in the store (`internal/store/literal.go`).
  Measured through the tool on the eval corpus (898 concepts, 5,758 chunks; a
  throwaway server of the pinned image on a rotational disk; 2026-12-06): a
  page filled by the first concepts answers in 31 ms p50 and 38–42 ms p95
  (case-sensitive / folded); a needle that is rare (48–52 lines) walks most of
  the bundle — p50 507 / 778 ms, p95 585 / 956 ms — and one that is absent
  walks it whole: p50 570 / 666 ms, p95 722 / 864 ms.
- No built-in backup or point-in-time recovery.
- `GET /v2/diagnostics` names a filter that scans without an index and a
  dropped generation that waits for compaction; `helix doctor --url <URL>` is
  the same report from the CLI, exit 1 on a failure. `capsa doctor` reads it
  too.
  - `queries.unbounded_scans` names a query shape by the label it read whole
    («every Bundle node: 5 queries, last seen 2 min ago»), never by a request
    (measured 2026-12-07 on v0.0.21). A limit bounds a read of a whole label
    only when it stands first (`Limit(1)`, `Limit(5)` and `Limit(10001)`
    alike); an order before the limit is named whatever the limit is; a range
    on `slug` or on `name` is a scan without an index, for a unique index
    alone serves no range. So both listings take `Limit(10001)` before their
    order and refuse past 10,000 (`internal/store/listing.go`). The reads of
    the product that still read a whole label are on one list with their
    reasons (`store.WholeLabelReads`): a line of the engine's on the list is
    `ok` with its reason, a line of any other label a `warn` that keeps the
    engine's lines. The test of the product's paths reads the same list.
  - `queries.missing_indexes` names a filter by the label and the property it
    read («Audit.at (node range): 90 queries, last seen 7 s ago»), never by a
    request (measured 2026-12-08 on v0.0.21), and `capsa doctor` answers a
    `warn` that keeps the engine's lines. A line whose label and property the
    contract indexes names the index and what builds it — the next start of a
    process, or `capsa doctor --fix` at once; any other line is repeated and
    names nothing to run, as `Audit.at` does
    (section 3, "The seek by a time").
- The query log: counters for the statistics, a retention for the rows
  (measured 2026-12-05, `BenchmarkH1QueryLog`, `BenchmarkH1SearchRows`,
  `BenchmarkH1StatsAfterFold` and `BenchmarkH1Prune` in the tree). Every
  search writes one `QueryLog` row — about 1 ms unawaited and about 3.3 MiB of
  the server's memory a thousand rows: 1,000 searches a day are 1.2 GiB a
  year. An aggregate over the label is linear, 16.4 µs a row (1.6 s at
  100,000), so the statistics are counters: a fold takes a page of rows after a
  watermark into a counter a tool, off the search's path
  (`Service.FoldQueryLog`), and `QueryStats` reads the counters and the
  unfolded tail. `Stats` is 4.8 / 7.1 ms p50 / p95 at 100,000 folded rows and
  5.3 s with none folded; the fold clears 100,000 in 90 pages, 74 ms a page.
  The retention deletes the folded rows older than a bound, a page of 1,000 in
  one request (`Repo.PruneQueryLog`), and `Service.PruneQueryLog` is the
  janitor's pass, ten pages at most; a row no fold counted is never deleted. A
  delete's page costs more than a read's, and more as the label is large: 56
  ms behind 1,000 rows, 64.5 / 78.7 ms p50 / p95 behind 10,000, 204.8 /
  319.7 ms behind 100,000. A delete gives no memory back at once: the server's
  resident set was 160 MiB before a prune of 9,000 rows and 207 after, 327
  before 90,000 and 436 after. The worker folds one page of 1,000 rows at
  start and every `CAPSA_INDEX_INTERVAL_SECONDS`, and prunes on the first pass
  and then once an hour — `CAPSA_QUERYLOG_RETENTION_DAYS`, 30 by default and 0
  to keep every row (the fold still runs).
- The keys a logged search keep (measured 2026-12-08,
  `BenchmarkQueryLogHits`). A `QueryLog` row stores the keys (`slug/path`) of
  at most eight concepts its search answered, in the answer's order. The fold's
  page does not pay for them: a page of 100 rows behind 10,000, 21 pages a run
  and three runs on a host other work shared — 13.8–16.1 ms p50 without the
  keys and 13.8–15.8 ms with eight on every row; the p95 18.9–25.4 ms without
  them and 18.2–40.6 ms with. One row is 184 bytes without the keys and 353
  with eight of 16–19 characters.
- The usage rows: a row grown in one request (measured 2026-12-09 on the test
  server, v0.0.21, `TestTwoWritersGrowingOneRowLeaveTheSum` in the tree). A
  flush sends one request: per delta a lookup by the row's `key`, an `Unless`
  that adds the node with the delta, and a `When` that sets each count to its
  old value plus the delta. Two writers growing one row — two requests in
  flight together, released as one every round, 60 rounds each — sent 120
  writes, 14 of them again after a conflict and none exhausted; the row holds
  120 calls, the sum. The counts are stored as `f64`, as the server's `add`
  leaves them. The route reads one page: the range index on `day` from the day
  before the first day asked, the newest first, cut to its bound.
- A concept's reads: four properties grown in one request (measured
  2026-12-10 on the test server, v0.0.21,
  `TestTwoWritersGrowingOneConceptLeaveTheSum` in the tree). A flush sends
  one request per hundred concepts: per concept a lookup by its `id` and, for
  each figure the process holds, a `When` that sets the property to its old
  value plus the read — through a `Case`, which writes the read alone where
  the property is absent — and one that stamps `read_last_at` with the
  server's clock. Two writers growing one concept — two requests in flight
  together, released as one every round, 60 rounds each, a figure of
  `{1, 2, 3}` a request — sent 120 writes, of them 10 to 19 again after a
  conflict from one run to the next, and none exhausted; the node holds
  `{120, 240, 360}`, the sum. The figures are stored as `f64`, as the server's
  `add` leaves them. Nothing else is written: no audit row, no counter, so
  the change feed never shows a read. A request that fails after an earlier
  one grew its part names the rest, and the meter holds that alone: a part a
  request grew is not sent again, while one whose request's outcome is unknown
  is held and sent again — it may count twice; a part with no figure to grow
  sends no request.
- The listing by use: one page of 500 concepts with their properties a
  request and no index, ordered in the process (measured 2026-12-10 on the
  test server, v0.0.21, `BenchmarkListingByUse` in the tree, without
  `-race`, the server's graph in memory, a host other work shared). At 1,000
  concepts, 3 requests a call: the most answered first p50 40.9 / p95 50.0 ms,
  the never-returned p50 40.7 / p95 45.6 ms, the bundle's two counts p50 29.4
  / p95 35.5 ms. At 5,000 concepts, 11 requests a call: 327.4 / 386.5 ms,
  333.1 / 390.5 ms and 234.4 / 293.4 ms. The seed of the benchmark is apart
  from its figures: 1,000 concepts written one request each in 11.1 s and
  5,000 in 67.2 s; their figures grown in 0.4 s and 2.7 s.

## 7. Known issues that touch capsa (GitHub, read 2026-12-03)

| Issue | State | What it means here |
|---|---|---|
| #1361 | open | A write batch of 1,436 guarded entries fails the planner; an import is many requests |
| #1327 | closed 2026-12-03, after the image | The delete under a tenant vector index; the tenant index waits for the next image |
| #1352 | open | No unique index on edges: an edge's uniqueness is its write's |
| #1065, #1066 | open | Range-index key order for values with NUL, and for floats; judged no effect on server-written indexes |
| v0.0.17 | done | Stored RFC 3339 strings became datetimes, one way; a property a text or vector index covers keeps its strings |

## 8. Not measured

- The seek by a time (section 3): the binary search on a real graph; many rows
  sharing one millisecond (an import's batch); a million rows with the index on
  disk; two processes building one index at a start; v0.0.20 on a graph
  holding it. A clock that stepped back is not measured on the engine's own
  clock: what the seek answers over rows seeded out of order is pinned by the
  tests beside `internal/store/seek.go`, under "What the read assumes",
  section 3.
- The product's own numbers on a corpus of another size. Measured 2026-12-05
  through the product on the graph (5,758 chunks): the vectors 80.0 % R@5 and
  MRR@10 0.641, 90.0 % / 0.761 with `rerank-3-lite`, the word search 58.6 % /
  0.419 — [the benchmark](benchmark.md).
- A second bundle's weight in BM25: with one tenant partition per bundle the
  term statistics are the bundle's; on the corpus of one bundle there is
  nothing to compare.
- The planner's walk with a filter that matches nothing on a label of a
  million rows, and the feed of a token restricted to a bundle among many.
- Contention on the audit counter under a real load: four writers at one key
  is measured, forty writers over forty concepts are not.
- The near edges (section 5): which key finds the neighbours a reader would
  pick — the vectors were random, not a model's; how many distinct concepts
  stand behind a concept's own chunks when chunks of one concept are near each
  other; a bundle of another size; a search past `k = 525`.
