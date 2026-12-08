# HelixDB: what capsa's store stands on

Everything on this page was read from the engine's documentation or measured
on its server image, and each block says which and when. A number here is a
number of that day: the engine moves between point releases,
so anything that decides a design is looked up and measured again before it is
relied on (AGENTS.md §0). The probes' scripts and raw outputs are not in the
repository; a measurement that was not made is not claimed.

**The engine.** `ghcr.io/helixdb/helixdb:v0.0.21`, the image capsa is built
against — `latest` on GHCR, created 2026-12-02T11:34Z, 87.7 MB, distroless,
user `65532:65532`, HTTP on `8080`. CLI 3.9.0, Go SDK `v0.5.0`. Apache-2.0
(GitHub, read 2026-12-04). A self-hosted server has no authentication and no
TLS: capsa is the door that has a token, and the server stays on loopback, on
a private network or behind an authenticating proxy.

- **Read 2026-12-04:** the 134 pages of docs.helix-db.com, the repository's
  codebase map and docker-image README.
- **Measured 2026-12-03/04:** on that image, over HTTP — the Go SDK's own wire
  form for the write path, the same client `internal/helixdb` uses; the
  benchmark corpus (897 concepts, 5,758 chunks of 1024-d vectors, 534 links)
  and two synthetic labels of 20,000 rows. Latencies are p50 unless said.

## 1. The model

- One label per node and per edge type, fixed at creation. A multigraph:
  two edges of one type between two nodes are two edges.
- **One request is one transaction** under serializable snapshot isolation:
  everything in a write batch commits or nothing does. There is no
  transaction across requests, no lock and no `SELECT … FOR UPDATE`: what a
  lock did is a condition inside one request ([§4](#4-the-write-path)).
- A Cypher statement that writes is one transaction; Cypher has no batch
  type. A request mixes no graph mutation with index DDL.
- Node and edge ids are two separate `u64` sequences, and **an id is not
  commit-ordered**: a poller at the largest id skipped 124 of 500 nodes
  (2026-12-03). A total order is a counter node ([§4](#4-the-write-path)).
- Uniqueness is a unique **node** equality index; there is none for edges
  (issue #1352, open on 2026-12-03).
- Properties: scalars, typed arrays, nested objects; only **top-level**
  properties are indexed. Cypher refuses to store a map ("stored properties
  must be scalars or homogeneous scalar lists"); the native API stores a
  typed object.
- Datetimes are stored as datetimes since v0.0.17; a datetime compared with
  text matches nothing. `date_time` is a parameter type.

## 2. Errors, and what a write does with them

| Answer | Meaning | The store |
|---|---|---|
| 409 `transaction_conflict` (retryable) | Nothing committed: another request wrote what this one had read | Send the whole request again, a bounded number of times, with backoff |
| 409 `unique_constraint_violation` | Nothing committed; the same request fails again | An unguarded create: a bug in the caller |
| 429 `resource_limit`, `query_memory_limit_exceeded` | Nothing written; the same request fails again | Split the batch |
| 429 `index_backpressure` (retryable) | Nothing committed; unpublished index work is over its limit | Send it again unchanged, with backoff |
| 408 `query_deadline_exceeded` | **The outcome is unknown**: a durable write may have been applied and may still become durable | Read the state back before sending anything |
| 503 `writer_fenced_commit_outcome_unknown` | Another server opened the storage as writer | Never send again blind; stop the fenced server |
| 400 `constraint_verification_failed` | A Cypher `DELETE` of a node that has relationships | `DETACH DELETE`, or the native `Drop()` |

"A transaction may commit after the caller stops waiting once commit
completion has taken ownership" (the codebase map): a cancelled or timed-out
context is not a rollback.

## 3. Reading in order — the cursor of every listing

**A page is a native read:** a label-scoped source with the range predicate on
the sort property, then `order_by`, `limit`, `value_map`.

```
nodes_where($label = L and sort > $after) → order_by(sort) → limit(n) → value_map(…)
```

| Shape (20,000 rows; 50–100 rows asked) | p50 |
|---|---|
| Native, integer key, at depth 0 / 10,000 / 19,900 | 4.6 / 7.4 / 5.8 ms |
| Native, string key; datetime (a descending index) | 5.3 ms; 4.7 ms |
| Native, 800 rows | 42 ms |
| Cypher with a projection: `RETURN a.seq … LIMIT 50`, depth 10,000 | **586–717 ms** |
| Cypher with a projection, depth 0; LIMIT 800 at depth 10,000 | 1,188 ms; 590 ms |
| Cypher, the bare node: `RETURN a … LIMIT 50` | 5.1 ms |
| Two bounds: `k >= lo AND k < hi`, 1,000 / 20,000 in range | 67 / 340 ms (829 ms with the lower bound near the end) |
| Traversal from one node, then `order_by` (a bundle of 20,000) | 48–52 ms, whatever the limit |

**What Cypher's `LIMIT` does not do.** An index-ordered Cypher read with any
projection but the bare node walks every entry from the cursor to the **end
of the index**, about 55 µs each, and cuts afterwards. Its plan is right —
`range_index`, `iteration: forward`, ordered by the key — and its cost is
bound to the cursor's depth, not to the page. So no page, no feed and no
listing is a Cypher `ORDER BY … LIMIT` with a projection.

**A page takes one bound.** Two bounds walk the whole range between them.

**A node without the indexed property is not in a range index**: a page on
that index never returns it, bound or unbound — so an unbound page is never
read as "all".
Read on v0.0.21, 2026-12-05: a page `ORDER BY rank` with no bound, over
tasks without `rank` beside ranked ones, handed the rank-less nodes back
first in one run and left them out in another of the same setup; which of
the two happens depends on what ran before on that server, and nothing
asserts it (`internal/store/tasks_test.go`, the comment above
`TestFillTaskRanks`). So a sort property is never left to be absent — a
Task's `rank` is given by the write that makes the Task, on every lane — and
what must find the nodes that lack a property pages on `key` and filters
with `not has`.

**A filter beside the range needs an equality index** on the filtered
property: 4.7–6.3 ms with one; without it the walk goes on until `n` rows
pass — 23 ms at one row in seven, 535–900 ms when the matches are far. `not`
never uses an index (876 ms). A membership is exact: no such value → no row,
an empty list → no row, case and prefixes do not match.

**The listing of one bundle** is a keyset on the prefixed key — `key` is
`slug + "/" + path`, and `/` sorts before every letter and digit, so a
bundle's keys are contiguous — with `LIMIT n + 1`, cut to the prefix by the
client: the first row outside the prefix ends the bundle's listing. A
traversal from the bundle node sorts the whole bundle on every page.

**Other reads.** Fetch by a list of ids: the native id parameter, 2–5 ms for
20–100 concepts with their text; a Cypher literal list 6–12 ms; `UNWIND $ids
… WHERE id(n) = i` 170–650 ms. A concept with its counts 3.8 ms, its chunks
3.5 ms, two hops of links 1.5 ms.

**The exact lookups are index hits** (measured 2026-12-06 on v0.0.21). Every
read of `internal/store` by a full key was sent as the Repo sends it — the
statement is the product's own, never a probe's — to an in-memory server
holding the benchmark corpus as `capsa import --wrap` stores it without an
embeddings provider (898 concepts, 5,758 chunks, all pending), then again
after 20,000 rows of a label the graph does not use were written beside it,
with no index on it. p50 / p95 in ms over 200 sends each
(`BenchmarkST1Lookups`, in the tree; run with `-bench` alone):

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

No lookup moved by a fifth — the rule this was measured against: the largest
move of a p50 beside the 20,000 rows is +9.5 % (a chunk by its id), and the
rest are within 9 % either way. The engine says the same: after the 4,000
sends `queries.missing_indexes` was `pass`, "No missing index in 8234 recent
queries". (`queries.unbounded_scans` named two shapes that read every
element of a label — every Bundle node and every Token node, one query each —
which no lookup sends: the two listings. Since 2026-12-07 they read under a
limit that stands first, and the engine names them no more — the rule, and
what the doctor says of a line that stays, are in section 6, under
`GET /v2/diagnostics`.) Nothing in the table had to
be rewritten, and the schema takes no index for it.

Two tests hold it. `TestExactLookupsAreIndexHits` sends each lookup to a
server of its own and reads the two checks right after it: a line about a
label of the graph fails it, and its control — an equality on `$id` laid over
the label's rows, the shape H1f removed — is named by the same server.
`TestExactLookupLatency`, with the server of the pinned image (`HELIX_BIN`;
it skips and says so without it), keeps the p50 of each under 20 ms on a stand
of the corpus' size written by the store's own write (898 concepts of six
small chunks) — six times the slowest lookup of the table, where the same
lookups answered 0.38–0.98 ms p50.

**What the stand held in memory for them** (the same server, `VmRSS`,
2026-12-06): 392 MiB after the import of the corpus without its vectors, the
same 392 MiB once the benchmark's own objects stood in it, and 388 MiB after
2,000 lookups — ten lookups, 200 sends each: a lookup keeps nothing. The
20,000 synthetic rows took it to 422 MiB (about 1.7 kB a row) and 2,000
further lookups left it at 401 MiB.

**The seek by a time (measured 2026-12-08).** The change feed and a window
of the episodes open at an instant, and no index of a time is in the
contract: `Repo.FirstChangeSince` and `Repo.EpisodesInWindow`
(`internal/store/seek.go`) find the first row at or after it by a binary
search over the counter. **Conditions of every number**: v0.0.21 — the pinned
image's binary, in memory, `HELIX_WAL_FLUSH_INTERVAL_MS=1`, on a loopback
port of its own, on a host other work shared. Synthetic rows through the
graph's own indexes, in batches of 2,000: 100,000 `Audit` rows (a tenth
hidden from the feed) and 50,000 `Episode` rows, their times over a year
back from the run — nine tenths over the first eleven months, a tenth over
the last month — written as the product writes them, an i64 of milliseconds.
p50 / p95 in ms at three points of the year.

*Without an index* (15 calls a point):

| The request | Beginning | Middle | Last month |
|---|---|---|---|
| the first change: `at ≥ T`, `ORDER BY seq`, one row | 4492 / 6060 | 3760 / 4248 | 3816 / 4136 |
| the same filter, no order (a label scan) | 4.4 / 8.0 | 1764 / 1852 | 3800 / 5588 |
| episodes: the admin route's shape — on `seq` from the top, the window beside | 2170 / 2549 | 524 / 599 | 9.95 / 13.9 |

A filter on a time reads every row of the label, whatever the point and
however many rows match (the last month has 500): about 35 µs a row. *With a
range index on the time* — `audit.at` and `episode.happened_at`, ascending,
created as `Ensure` creates every index; 50 calls a point. The build over the
seeded rows: 3.58 s and 2.76 s over 101,000 audit rows, 1.33 s over 50,000
episodes; a read went out every 100 ms meanwhile and every one was answered,
the slowest 9 ms.

| The request | Beginning | Middle | Last month |
|---|---|---|---|
| the first change: `at ≥ T`, `ORDER BY at` — the seek | 0.72 / 1.04 | 0.69 / 1.40 | 0.72 / 2.96 |
| the first change: `at ≥ T`, `ORDER BY seq` — not served (one point, 15 calls) | 4725 / 5569 | — | — |
| episodes: two bounds, one day wide | 11.6 / 14.5 | 922 / 1010 | 1836 / 2386 |
| episodes: the seek, then a page on `seq` | 3.62 / 4.63 | 3.69 / 4.51 | 3.58 / 4.36 |
| episodes: the admin route's shape (3 calls) | 1882 / 1883 | 1782 / 1862 | 1795 / 1867 |

Two bounds cost the position of the window, not its width, and the index on
`happened_at` changes the plan of the admin route's own read — 9.95 ms to
1.8 s for a recent window — measured without the route's `bundle_id` filter.
**The ruling (2026-12-08): the binary search, and no index.**
`Episode.happened_at` is held until every read that filters it is a one-bound
seek, measured then with the bundle filter; `audit.at` is the one index worth
adding when a seek must be one request.

*The second way* (50 searches a point): the smallest `seq` whose `at` is at
or after T, by ⌈log₂ N⌉ probes — `seq ≥ mid`, ordered by `seq`, one row, a
hit of the `seq` index — **17 requests and 13.3 / 13.2 / 13.8 ms a search**
at the beginning, the middle and the last month (0.78 ms a request), and
every search found the row the index seek answers. No schema, no build, and
the plan of no other read moves. Its assumption is the feed's own: `seq`
follows commits and `at` is the server's clock inside the same request. The
store adds the head (one row, read backwards) and one landing request when
the last probe was not the row: a gap in the counter is answered by the row
after it.

The writes cost nothing measurable with the index (1,000 one-row writes, p50
1.9 ms, p95 2.9–3.9 ms with and without), and the first start of every
process would wait once for the build — 3.6 s + 1.3 s over 150,000 rows (36
µs a row). **The types:** `ExprTimestamp()` stores an i64 of milliseconds and
a datetime constant stores a datetime; with and without the index an i64
bound matched the i64 rows alone and a datetime bound the datetime rows
alone — a row of the other type in the same label is lost to every seek, and
no build says so. **The diagnostics:** before, `queries.missing_indexes`
warned — «2 filters scan without an index: `Episode.happened_at (node
range)`, 135 queries; `Audit.at (node range)`, 90 queries» — and
`queries.unbounded_scans` passed: the engine does not call these reads
unbounded. `capsa doctor` reads the first line too (section 6).

**The console's page through the seek (measured 2026-12-08).** The admin
route of the episodes answers a window of one bundle's log — newest first,
with the window's total — and read it from the head: a walk on `seq` with
the window beside, and a count, in one request (`ListEpisodeStates`).
`Repo.EpisodeLogInWindow` (`internal/store/episode_log_window.go`) reads
it through the seek: the search opens the window — one seek finds its first
row, a second the first row after `until` — ONE request reads the window's
rows on `seq` above its floor, to the span of the counter between the two
(every bundle's; a foreign bundle's are dropped in the store), and one more
the citations of the page; the filters and the total are Go's over those
rows. **Conditions**: the server and the seeding of the tables above —
50,000 `Episode` rows over a year, in five bundles — and the route's own
shape: one bundle's page of 50, 10,000 of the 50,000 rows; `since` at the
point of the year, `until` a day or a month later; 3 calls a point from the
head, 20 through the seek. The two readings answered the same rows and the
same total at every point. p50 / p95 in ms.

| The window (rows in the label, of the bundle) | The read | Beginning | Middle | Last month |
|---|---|---|---|---|
| a day (134, 27; the last month 167, 34) | from the head | 1158.09 / 1620.65 | 818.65 / 1119.67 | 798.26 / 879.90 |
| | through the seek | 49.78 / 87.77 | 25.96 / 30.58 | 32.14 / 42.95 |
| a month (4,091, 806; the last month 500, 100) | from the head | 856.98 / 1282.18 | 461.16 / 519.79 | 256.94 / 375.89 |
| | through the seek | 161.95 / 180.52 | 121.69 / 136.12 | 45.02 / 64.07 |
| a month, the text (45, 46 and 5 rows) | from the head | 313.19 / 325.92 | 327.64 / 330.72 | 326.57 / 391.52 |
| | through the seek | 118.67 / 132.35 | 134.04 / 202.45 | 40.27 / 55.70 |
| a month, an actor with waiting — no row matches | from the head | 490.39 / 515.73 | 490.50 / 548.85 | 530.40 / 550.21 |
| | through the seek | 118.77 / 139.79 | 122.67 / 140.52 | 37.90 / 59.22 |

From the head a day of one bundle costs about a second wherever it is: it
holds 27–34 rows, fewer than a page, so the walk goes on from the window to
the end of the log, the page and the count together — with the route's
bundle filter a recent window is not the 9.95 ms of the table above, which
was measured without it. A month's page is full, and the cost falls with
the distance from the head: 857, 461 and 257 ms. Through the seek a day
costs 26–50 ms at any point — two searches (about 36 requests a page) and
two reads — and a month costs its rows: 4,091 read, 122–162 ms. Behind the
text the old read pages through the bundle's 10,000 rows — 313–328 ms at
every point; behind a filter no row matches it still costs half a second,
and through the seek the window. **The whole year** (50,000 rows): through
the seek 1213.25 / 1252.88 ms (3 calls), and from the head, no bound given,
174.71 / 219.75 ms (20 calls) — the log's own page stays the read from the
head (`Service.Episodes`): its count filters on the bundle's indexed id
alone and its page is at the head. A first run, a minute before, said the same:
from the head 814–1019 ms for a day (p50) and 259–919 ms for a month;
through the seek 29–35 ms and 43–154 ms. The engine's
`queries.missing_indexes` named the two properties the old read filters on —
`Episode.happened_at (node range)` and `Episode.actor (node equality)` —
and nothing the new read sends, which filters `seq` alone;
`queries.unbounded_scans` passed.

**What the read assumes.** The two searches assume what the seek above
assumes: `seq` and the server's clock rise together. After the clock
stepped back, an episode whose time is inside the window can stand
outside the span the searches found — above the ceiling or below the
floor — and the read does not reach it, where the read from the head
was complete at any cost; the rows it reaches are kept by their own
time, so none outside the window enters it. A feed opened at a time
rests on the same search: after a step, a change written before it, at a
time at or after the bound, stays below the cursor and is skipped, and a
change from before the time, written after the step, is shown. The tests
beside `internal/store/seek.go` and `episode_log_window.go` pin each
answer; none of it is measured on the engine's own clock.

## 4. The write path

**One write is one native request**, and its entries run in order:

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

**No vector crosses a write.** The write's read asks a chunk for its ordinal,
heading and text — never its vector — and the client sets the new chunking
against the stored one:

- the chunking that is the stored one (every chunk under its ordinal, with its
  heading and its text): the request carries no chunk row, marks no node and
  drops none — every node stays, with its vector;
- a row on the ordinal of a stored chunk that keeps its heading and text is not
  sent; the others are: one with a stored twin elsewhere takes that node (the
  match is the request's own: `ord = -1 AND heading AND text`, the first one
  left), one with none is a new pending node; what no row took is dropped.

The match is a scan of the concept's chunks a row, so a chunking that moves
every chunk of a large concept pays it for each row; the common edit (a text
changed, a section added) names its own rows alone. An indexed match (a
fingerprint property on `Chunk` with an equality index) is what closes a full
move; it is a change of the schema and is not built.

**The times on this shape** (`BenchmarkH1UsagePreread`, 2026-12-05, in
memory, a vector on every chunk, p50 / p95 ms; one run, after the create lane
was left out):

| chunks | the stored chunking, no version expected | under an expected version | the common edit |
|---|---|---|---|
| 3 | 7.6 / 9.6 | 7.9 / 10.2 | 14.3 / 16.6 |
| 300 | 16.3 / 22.5 | 14.6 / 17.4 | 27.2 / 33.4 |
| 1,000 | 24.8 / 28.0 | 24.5 / 28.5 | 73.5 / 76.5 |

The same benchmark, the run before the create lane was left out — every
chunk moved sends no row on that lane and is not touched by the change:
13.6 / 17.6 at 3 chunks, 724.7 / 858.4 at 300 and 8,995.9 / 9,634.7 at
1,000. Its other sizes are an upper bound for the two first shapes, the
create lane's rows included: the stored chunking 19.2 / 23.1 at 100 chunks,
124.9 / 169.6 at 2,000, 204.1 / 232.3 at 4,000 and 408.1 / 456.0 at 8,000;
the common edit 24.1 / 29.9, 284.1 / 343.1, 743.2 / 750.3 and
2,309.5 / 2,427.6.

Before, the stored chunking at 300 chunks answered 1.27 MB and took
519.9 / 600.8. The bytes are gone; the time is not the chunks' alone:

- **The create lane is carried only when the read found nothing.** With no
  version expected the request used to carry it beside the update one —
  refused, and the engine walked its rows: every row of the stored chunking,
  48 KB at 300 chunks and 134 KB at 1,000. The write's own request took
  9.2 ms with them and 6.2 without, the whole write 23.4 and 17.7 ms. The
  stored chunking now sends 8.4 KB at 300 chunks, with or without a version;
  a concept removed between the read and the write is read again and made
  then, one round more.
- **The pre-read** is 0.7 ms at three chunks, 4.2 at 300 and 10.0 at 1,000 —
  about 12 µs a chunk for its ordinal, heading and text. A write of 300
  chunks stands at about twice one of three — 2.14 with no version expected,
  1.85 under one, in this run — and this read is the margin: the same index
  that closes a full move closes it.
- **A full move is the scan squared**: 725 ms at 300 chunks, 9.0 s at 1,000.
- **The common edit** marks with the kept list and drops, two walks of the
  concept's chunks: 11 ms over the stored chunking at 300 chunks, 49 at
  1,000.

Measured through the Go SDK on the image (2026-12-04):

- A concept **with no chunks** is written with its audit row, and the answer
  says so, in both lanes. In Cypher the same statement ends at `UNWIND []`:
  the node commits, the audit row and the `RETURN` are skipped.
- A refused write changes nothing and answers with an empty lane: a create
  over an existing key, a stale version, a missing concept.
- Twelve rounds of four writers on one key: exactly one write each, with its
  chunks, its edges and its audit row; creates answered 12 written / 10
  "exists" / 26 `transaction_conflict`, updates 12 / 8 / 28. The audit
  sequence was 1…12 and 1…24: distinct, without a gap.
- A plain `CREATE` under a unique index, four clients: one node each round.

**The rules.**

- **The edge goes inside the `for_each` body.** A variable bound in the body
  is not a list of the iteration outside it: five chunks, one edge; an empty
  array makes it "not bound" and the request fail.
- **The client does the arithmetic.** The server's `add` makes an `f64`
  (`expected + 1` is stored as `2.0`); the new version is sent as an `i64`.
- **The counter is the order.** Every write that records a row reads and
  grows one node, so no two committed writes share a sequence number and the
  feed's reads are prefix reads: the native page after `seq` is 4.6–7.4 ms at
  any depth of 20,000 rows. The price is contention: writers to different
  concepts conflict too, and send again.
- **A request body is at most 16 MiB**, and a write batch above 1,435 steps
  (5,975 entries) exhausts the planner's budget (`internal_planner_error`,
  issue #1361, open on 2026-12-03) — an import is many requests.
- **The largest concept is the body's, not the chunks'.** No number of chunks
  is an edge: a `for_each` is one step whatever its rows, and a concept of
  8,000 new chunks is written in one request — 879 ms, a body of 997 KB
  (2026-12-05, in memory). The edge is `Repo.Send`'s: above **15 MiB** of body
  it answers `ErrRequestTooLarge` before anything is sent, a typed error and
  nothing written. The body carries the file (its content and its body) and
  its chunks' texts, no vector; a request over MCP is refused earlier, at its
  own 4 MiB.
- **Edges in batches.** 20,000 edges in one Cypher statement: `resource_limit`
  "query live buffers exceed the memory budget", nothing written; 2,000 per
  statement is fine.
- **Mass deletes in one Cypher statement work**: 5,758 chunks 1.07 s, 899
  concepts 0.35 s, 20,000 rows 1.61 s, a whole graph 5.33 s. Memory is not
  returned until compaction.

**Cypher, for one-off fixes and for tests.**

- No `MERGE`, `UNION`, variable-length paths, subqueries or `FOREACH`; no
  `substring`. `ORDER BY` needs its `RETURN`.
- `UNWIND []` ends the statement: what came before is written, what follows
  is skipped.
- A lookup keyed by an `UNWIND` variable scans the label per row: `UNWIND
  $rows AS r MATCH (a:X {seq: r.seq}) SET …` runs into the 30 s deadline.
  Use `head(e)`/`last(e)`, or the native id parameter.
- A deleted node's row survives `DETACH DELETE` inside the same statement: five
  old chunks made twenty new ones a hundred. `WITH DISTINCT c` right after.
- `DELETE` of a connected node is refused; the native `Drop()` removes a node
  with its relationships (measured four ways, 2026-12-04).
- Returning a variable the request never bound: `internal_planner_error`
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

## 5. Search

On the benchmark corpus, through the engine and not through the product (a
spike's own loader);
75 questions, the product's own vectors.

| Arm | p50 | R@5 | MRR |
|---|---|---|---|
| Vector, whole index | 13.0 ms | 75.7 % | 0.594 |
| Vector, prefiltered by the traversal bundle → concepts → chunks | 58.8 ms (p95 96.1) | 75.7 % | 0.594 |
| The same with the status and model filters | 112.1 ms | 75.7 % | 0.594 |
| Vector, an index partitioned by bundle (a tenant index) | 10.4 ms (p95 18.0) | 75.7 % | 0.594 |
| BM25, whole index | 7.4 ms | 58.6 % | 0.419 |
| BM25, prefiltered by the traversal | 42.6 ms | 58.6 % | 0.419 |

- **No search shape moved a number.** The restriction is a prefilter —
  traversal, then exact scoring of the candidates — never a filter after a
  whole-index search. Vector prefilter: exact up to 800 candidates, or 8,192
  whose vectors total 24 MiB. The whole-index result cap is 800; `k = 800`
  works prefiltered too.
- **A tenant-partitioned index** gives the whole index's speed with the
  isolation: built in 12.2 s over the corpus, serial; an unknown tenant is
  no hits and no error; a record without the tenant property is not indexed.
  Not the default: dropping a record that has the tenant property but no
  vector fails an index check on this image (issue #1327, closed
  2026-12-03, after the image was built) — and a pending chunk is exactly
  such a record. It is adopted with an image that carries the fix.
- **The text index** is BM25 (k1 1.2, b 0.75) over lowercased runs of Unicode
  letters and digits. `_`, `-`, `@`, `.`, `:` separate terms, so
  `backend_runet_ip` is found by `backend`; there is no stemming; **a run of
  Han or kana characters is one term, so Chinese and Japanese are not
  searchable by word**; camelCase is not split. A string-array property is
  one document. Terms are ORed; there is no phrase, prefix or fuzzy match. A
  second text index is on `Episode.content` (2026-12-06): `memory_inbox` with
  `q` finds the waiting episodes by their words through it — BM25 on the same
  tokeniser, `pending` inside the request, the score read through a named
  binding (a `ValueMap` names no `$score`). It is built at every start like
  every index, and `capsa doctor` names it when it builds it.
- **The vector index** has one dimension and one metric; stored as `f32`; a
  record without the property is not indexed, and a wrong dimension, a NaN,
  a zero or a null fails the write. A pending chunk has no `embedding`
  property. HNSW with `m = 16` and `ef = max(k, 100)`: two builds over one
  data differ in the tail (top-20 identical on 73 of 75 questions).
- **No fusion and no reranking in the engine**: the application fuses and
  reranks ([docs/design.md](design.md)).

## 6. Durability and operations

Measured on throwaway containers, 2026-12-04; read from the release notes of
v0.0.13–v0.0.21.

- **A durable write costs one WAL interval** plus 1–2 ms. The interval is
  `HELIX_WAL_FLUSH_INTERVAL_MS`, 1–60000, 100 by default: 100.9 ms at 100,
  20.7 at 20, 11 at 10, 6 at 5, 2.3–3.3 at 1. With
  `X-Helix-Await-Durable: false` about 1 ms — and a crash before the next
  upload loses the writes since it, a suffix of the write order (250–298 of
  300 lost, killed at once). **One awaited write makes the earlier
  non-awaited ones durable** (12 of 12 and 10 of 10 runs).
- **A sequence ends with one awaited write — an import's is its audit
  row.** Counted through the product on 2026-12-05: `capsa import` of a
  bundle that does not exist yet, three concepts, `--index=false`, the
  binary behind a proxy that notes `X-Helix-Await-Durable` on every
  request. 51 requests: **31 index checks**, the process's start, then the
  import's **20 — 13 reads and 7 writes, 6 of them unawaited and the row
  awaited**.

  | Step of the import | Reads | Writes |
  |---|---|---|
  | The bundle by its slug: not there, so a draft; nothing is written for it | 1 | — |
  | A concept, three times: the bundle by its slug (the draft may stand by now), the concept by its key, then one request — the row, its chunks and its links; the first creates the bundle's node | 6 | 3, unawaited |
  | The draft, read back once a concept created it | 1 | — |
  | The tasks a live lease holds: the bundle's slug by its id, then a page | 2 | — |
  | The relink pass: the bundle's sources with their files, then one request a source | 1 | 3, unawaited |
  | The pending chunks, counted | 1 | — |
  | The audit row `bundle.import`: the bundle's slug by its id, then the row with the counter | 1 | 1, **awaited** |

  Before, the relink pass's last request was awaited too — two awaited
  writes for a new bundle — and so was the metadata refresh of a bundle
  that exists. Measured through the CLI the same day — 40 imports, each
  its own new bundle, a fresh in-memory server of v0.0.21 a run; p50 / p95
  in ms:

  | `HELIX_WAL_FLUSH_INTERVAL_MS` | before | after |
  |---|---|---|
  | 1 | 101 / 136 | 89 / 122 |
  | 100 — the engine's default | 383 / 579 | **283 / 385** |

  One flush less. The difference between the two intervals is 194 ms at
  p50, where the one awaited write is about one interval: the rest is the
  process's start, not the import's requests. At 100 ms the
  `CREATE INDEX IF NOT EXISTS` checks of a start (`Config.NewRepo` →
  `helixdb.EnsureWith`; 31 then, 33 today) wait on the server's flush cycle
  when a process wrote just before: two or three of the first eleven wait
  a flush — 79–92 ms or 100 ms each — 219–311 ms for the checks of one
  start, against 31–45 ms at 1 ms and at 5 — and sent unawaited they gained
  nothing. None carries `x-helix-await-durable`: the server's default awaits
  a write, and a check is one to the server. **A start at the recipe's
  interval** — measured 2026-12-05 on `049b6c6`, a durable server of v0.0.21
  (`HELIX_DATA_DIR` on an ext4 volume), 40 starts of `capsa stats` through
  the CLI, p50 / p95 in ms:

  | `HELIX_WAL_FLUSH_INTERVAL_MS` | a start after a write | a start on a quiet server |
  |---|---|---|
  | 1 | 40.2 / 50.6 | 32.0 / 43.2 |
  | **5 — the recipe's** | **40.7 / 51.7** | 38.0 / 50.2 |
  | 100 — the engine's default | **233.7 / 322.8** | 33.2 / 47.0 |

  The recipe is the remedy, and nothing was built in the client for it: at
  5 ms a start costs what it costs at 1 ms — about 36 ms of 33 round trips,
  a millisecond each (`TestEnsureSendsTheChecksOfAStart` pins the count: a
  thirty-fourth check is a decision, not an accident).
- **The interval the recipe names is 5 ms.** An awaited write — every put,
  every claim, an import's audit row — returns at the next flush, so the
  interval is what a write costs beyond its own work; the engine's default
  is 100. `docker-compose.yml` sets `HELIX_WAL_FLUSH_INTERVAL_MS=5` on the
  server it starts, and an operator who runs `helix-server` as a plain
  process sets it on the server
  ([skills/capsa-setup/SKILL.md](../skills/capsa-setup/SKILL.md), path C):
  capsa does not set an engine's variable on a server it does not start.
  Measured 2026-12-05 on one durable server of v0.0.21 (`HELIX_DATA_DIR` on
  an ext4 volume of one Linux host, through `/mcp`, p50 / p95 in ms):

  | `HELIX_WAL_FLUSH_INTERVAL_MS` | a put | the server's CPU a put¹ | idle, 5 s | the WAL in 60 s |
  |---|---|---|---|---|
  | 1 | 19.9 / 25.9 | 38.5 ms | 170 ms | +16.3 MiB |
  | **5 — the recipe's** | 22.3 / 28.9 | 38.1 ms | 90 ms | +15.6 MiB |
  | 10 | 23.7 / 36.2 | 37.2 ms | 60 ms | +15.4 MiB |
  | 20 | 35.8 / 43.4 | 36.8 ms | 40 ms | +14.7 MiB |
  | 100 — the engine's default | 70.3 / 80.1 | 30.1 ms | 20 ms | +7.6 MiB |

  ¹ A put every 100 ms, each its own concept: the server's CPU (utime +
  stime) over the window, divided by the puts that fitted it. Another disk
  was not measured. A search is not in the table: it waits for no flush —
  its two writes record use and go unawaited
  — 13.8 / 21.4 at 5 ms and 13.3 / 19.1 at 100, the same day.
- **Without the header a success means durable** — on a volume
  (`HELIX_DATA_DIR`) or S3-compatible storage, GCS or Azure. In memory, the
  default, everything is lost at the stop.
- **A restart on a volume** with 20,000 nodes: about 0.31 s to `/readyz`, the
  first count 120 ms, 36.6 MiB. Start-up follows the interval: ready in
  2.2 s at 100 ms, 0.07–0.13 s at 1 ms.
- **Memory is the caches'.** The corpus — 23.6 MB of vectors — takes the
  server from 178 MiB after the load to 462 MiB with two indexes and 741 MiB
  after 150 searches; the cache budgets total 960 MiB of a 1.3 GiB limit. An
  index build while a dropped generation awaits compaction was OOM-killed at
  a 900 MiB limit; 1,300 MiB held.
- **Telemetry is on by default**: nothing in the logs, but the server
  connects to `telemetry.helix-db.com:443` after its first queries.
  `HELIX_TELEMETRY_LEVEL=off` or `DO_NOT_TRACK=1` turns it off; a server
  capsa starts itself — the compose file, the smoke test — is started with
  one of them.
- **The storage format moves one way**: version 8 on v0.0.19's first open, 9
  with the first substring index (v0.0.20); v0.0.21 and v0.0.20 can be
  mixed. An older image started as writer on upgraded storage fences the
  running writer before it refuses. The data is copied before an upgrade.
- **The grep step is a literal** (`GrepNodesWithin`, CLI 3.9.0; measured
  2026-12-06 on v0.0.21 by `TestLiveGrepIsLiteralAndAnIndexHit`): a dot, a
  parenthesis and a star match themselves, the case is folded only when
  asked, and `$match_count` and `$matches` bind after it. Over a label scan
  it is a scan the diagnostics name until the property has a substring
  index. capsa measured another shape — a bundle's concepts from one bound
  of the key index, their chunks, the grep as a filter — which the
  diagnostics called no scan with or without the index and which the index
  did not make faster (5,000 chunks, a needle that matches nothing: 30–46
  ms both ways),
  so **capsa builds no substring index** and the storage format stays where
  it was. `memory_grep` was built on the step until its review of
  2026-12-06: the step named the chunks and the lines were cut from their
  text — and a chunk's text is not the file (a first heading is kept apart
  from it, a concept that is one heading has no chunk, the frontmatter is in
  no chunk). Since then the tool **walks the stored source** of the bundle's
  concepts (`internal/store/literal.go`): a native page of 128 concepts
  behind one bound of the key index with their `content`, the needle looked
  for in the store, line by line; no grep is sent, and the step stays
  measured above for what it is. The figures that follow were taken through
  the tool by the code that walked the chunks' text (2026-12-06, a
  throwaway server of the pinned image on a rotational disk, no substring
  index) and stand for that code alone — the walk
  behind the key bound was the price, about 25–33 µs a chunk: on the eval
  corpus (898 concepts, 5,758 chunks) p50 was 159–187 ms and p95 184–229 ms
  whatever the needle, a page cut well before the end or nothing matching
  at all; on 20,040 synthetic chunks a page filled by the first concepts
  answered in 12–32 ms, and a needle scattered through the bundle or absent
  walked it whole — p50 0.51–0.63 s, p95 up to 1.5 s. The walk over the
  sources is measured on the eval corpus alone, by the same stand and the
  same needles (2026-12-06): a page filled by the
  first concepts answers in 31 ms p50 and 38–42 ms p95 (case-sensitive /
  folded), where the chunks' walk took 174–176 ms; a needle that is rare
  (48–52 lines) walks most of the bundle — p50 507 / 778 ms, p95 585 / 956
  ms — and one that is absent walks it whole: p50 570 / 666 ms, p95 722 /
  864 ms, three to five times the chunks' walk. The diagnostics are as
  they were before the first call: `queries.unbounded_scans` warns from the
  server's start, in both runs. The synthetic corpus was not measured
  again.
- **No built-in backup or point-in-time recovery**.
- **`GET /v2/diagnostics`** names a filter that scans without an index and a
  dropped generation that waits for compaction; `helix doctor --url <URL>`
  is the same report from the CLI, exit 1 on a failure. Its
  `queries.unbounded_scans` names a query shape by the label it read whole —
  «every Bundle node: 5 queries, last seen 2 min ago» — never by a request,
  and after an ordinary day it named two: the listings of the bundles and of
  the tokens, which `capsa doctor` repeated as the operator's, with no query
  of theirs to change (measured 2026-12-07 on v0.0.21). Of the three ways
  the engine names, the limit is a read's own, and it bounds a read of a
  whole label only when it stands **first** — `Limit(1)`, `Limit(5)` and
  `Limit(10001)` on Bundle and on Token alike — while an order before the
  limit is named whatever the limit is (the engine reads the whole label to
  sort it), and a range on `slug` or on `name` is a scan without an index:
  a unique index alone serves no range, and an index there is a schema's
  step. So both listings take `Limit(10001)` before their order and refuse
  past 10,000 (`internal/store/listing.go`). The reads of the product that
  still read a whole label are on one list, with their reasons
  (`store.WholeLabelReads` — today a search over every bundle with
  `include_deprecated`), and `capsa doctor` reads it: every line of the
  engine's on the list is `ok`, with its reason and nothing to run; a line
  of any other label is a `warn` that keeps the engine's lines, the labels
  and their counts. The test of the product's paths reads the same list, so
  a read that comes over a whole label fails it, and a read that leaves the
  list takes its line with it.
  Its `queries.missing_indexes` names a filter by the label and the property
  it read — «Audit.at (node range): 90 queries, last seen 7 s ago» — never
  by a request (measured 2026-12-08 on v0.0.21), and `capsa doctor` reads it
  as it reads the scans: a `warn` that keeps the engine's lines; a line whose
  label and property the contract indexes names the index and what builds it
  — the next start of a process, or `capsa doctor --fix` at once — and any
  other line is repeated and names nothing to run, as `Audit.at` and
  `Episode.happened_at` do (section 3, "The seek by a time").
- **The query log: counters for the statistics, a retention for the rows**
  (measured 2026-12-05, `BenchmarkH1QueryLog`, `BenchmarkH1SearchRows`,
  `BenchmarkH1StatsAfterFold` and `BenchmarkH1Prune` in the tree). Every
  search writes one `QueryLog` row — a thousand searches of the product, a
  thousand rows — at about 1 ms unawaited and about 3.3 MiB of the server's
  memory a thousand rows: 1,000 searches a day are 1.2 GiB a year, and
  nothing gave a row back before the retention. An aggregate over the label
  is linear, 16.4 µs a row (1.6 s at 100,000), so the statistics are
  counters: a fold takes a page of rows after a watermark into a counter a
  tool, off the search's path (`Service.FoldQueryLog`, the janitor's door;
  `Stats` folds a small page before it reads), and `QueryStats` reads the
  counters and the unfolded tail, walked to its end in pages — a backlog
  before the fold is true in the statistics, and costs a page a thousand
  rows of it: `Stats` is 4.8 / 7.1 ms p50 / p95 at 100,000 folded rows and
  5.3 s with none folded (`BenchmarkH1StatsAfterFold`); the fold clears
  100,000 in 90 pages, 74 ms a page. The rows are the retention's:
  `Repo.PruneQueryLog` deletes the folded rows older than a bound — one
  bound on `at`, a page of 1,000 in one request — and
  `Service.PruneQueryLog` is the janitor's pass, ten pages at most; a row
  no fold counted is never deleted, and the statistics do not move when the
  rows go (the counters hold them). A delete's page costs more than a
  read's, and more as the label is large (`BenchmarkH1Prune`, a server of
  the run's own): 56 ms behind 1,000 rows, 64.5 / 78.7 ms p50 / p95 behind
  10,000 (9 pages in 0.6 s), 204.8 / 319.7 ms behind 100,000 (90 pages in
  18.5 s) — ten pages a pass are about 2 s there. **A delete gives no
  memory back at once**: the server's resident set was 160 MiB before a
  prune of 9,000 rows and 207 after, 327 before 90,000 and 436 after — what
  compaction gives back, and when, is not measured, so a retention bounds
  the log's growth and is no cure for a server already large. **The janitor
  is built** (2026-12-07): each pass of the server's worker folds one page
  of 1,000 rows (`Service.FoldQueryLog`), at start and every
  `CAPSA_INDEX_INTERVAL_SECONDS`, and the retention prunes on the first
  pass and then once an hour — `CAPSA_QUERYLOG_RETENTION_DAYS`, 30 by
  default and 0 to keep every row (the fold still runs), ten pages a run
  (`Service.PruneQueryLog`); the rest is the next hour's. Before it,
  nothing folded or pruned but `Stats`.
- **The keys a logged search keeps** (measured 2026-12-08,
  `BenchmarkQueryLogHits`, the method of the fold's small page). A
  `QueryLog` row stores the keys (`slug/path`) of at most eight concepts
  its search answered, in the answer's order — identifiers, for a picture
  of the log that lights what a search found without running it again. The
  fold asks for five properties by name (`tool`, `mode`, `latency_ms`,
  `results`, `at`) and a row's keys are not among them. Timed: a page of
  100 rows behind 10,000, a clock past the grace, 21 pages a run and three
  runs — 13.8–16.1 ms p50 without the keys on any row and 13.8–15.8 ms with
  eight on every row; the p95 was 18.9–25.4 ms without them and 18.2–40.6 ms
  with, one run's tail on a host other work shared. The two graphs are not
  told apart by the page's p50: nothing here says the keys cost the fold,
  and a quieter host would say it better. One row is 184 bytes as the engine
  answers it without the keys and 353 with eight of 16–19 characters.

## 7. Known issues that touch capsa (GitHub, read 2026-12-03)

| Issue | State | What it means here |
|---|---|---|
| #1361 | open | A write batch of 1,436 guarded entries fails the planner; an import is many requests |
| #1327 | closed 2026-12-03, after the image | The delete under a tenant vector index; the tenant index waits for the next image |
| #1352 | open | No unique index on edges: an edge's uniqueness is its write's |
| #1065, #1066 | open | Range-index key order for values with NUL, and for floats; judged no effect on server-written indexes |
| v0.0.17 | done | Stored RFC 3339 strings became datetimes, one way; a property a text or vector index covers keeps its strings |

## 8. Not measured

- The seek by a time (section 3): the binary search on a real graph; a bundle
  with few episodes among many on the page after the seek; many rows sharing
  one millisecond (an import's batch); a million rows with the two indexes on
  disk; two processes building one index at a start; v0.0.20 on a graph
  holding them; the admin route's shape after an index on `happened_at` —
  before the index it is the table of the console's page through the seek,
  measured with the route's `bundle_id` filter, as is a window wider than a
  day (a month, the whole year; section 3, 2026-12-08). A clock that stepped
  back is not measured on the engine's own clock: what the seek answers over
  rows seeded out of order — what a window and the feed at a time do not
  read — is pinned by the tests beside `internal/store/seek.go` and
  `episode_log_window.go`, and written under "What the read assumes",
  section 3.

- The product's own numbers on this store: the 80 % R@5 of the vectors and
  the 56 % of the word search are PostgreSQL's, through `memory_search`. The
  baseline is re-measured through the product before any of it is quoted for
  HelixDB. **Measured 2026-12-05**, through the product on the
  graph: the vectors 80.0 % R@5 and MRR@10 0.641, 90.0 % / 0.761 with
  `rerank-3-lite`, the word search 58.6 % / 0.419 —
  [the benchmark](benchmark.md).
- A second bundle's weight in BM25: with one tenant partition per bundle the
  term statistics are the bundle's; on the corpus of one bundle there is
  nothing to compare.
- The planner's walk with a filter that matches nothing on a label of a
  million rows, and the feed of a token restricted to a bundle among many.
- Contention on the audit counter under a real load: four writers at one key
  is measured, forty writers over forty concepts are not.
