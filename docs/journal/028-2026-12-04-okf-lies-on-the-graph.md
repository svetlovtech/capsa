# 028. OKF lies on the graph: the file is the record (2026-12-04)

## Context

[Journal 026](026-2026-12-04-the-storage-is-helixdb-and-capsa-stays-in-go.md)
chose HelixDB for the storage and said the OKF bundle is "laid on the graph".
The owner's next word (2026-12-04): «собери побольше про helixdb и подумай
как можно адаптировать к helixdb наш как OKF». What PostgreSQL held was
twelve tables around one row per file: a concept with its frontmatter as
`jsonb`, its body and its whole content; chunks, versions, links, episodes
and skill files behind foreign keys; tokens, the audit log and the leases
beside them.

What the engine gives was read and measured that day
([docs/helixdb.md](../helixdb.md)): one request is one transaction with no
lock and no transaction across requests; one label per node; uniqueness on
nodes alone; only top-level properties indexed; a node reached through an
edge in 1.5 ms for two hops, twenty concepts fetched by id in 2–5 ms.

## Decision

**1. The file is the record.** A concept is one `Concept` node holding the
whole file — `content`, `body`, and `frontmatter` as one JSON string with
every key as parsed — as the row did. What capsa filters, sorts or guards by
is a **top-level property**
of that node: `bundle`, `path`, `key`, `type`, `title`, `description`,
`tags`, `status`, `stale_after`, `superseded_by`, `depends_on`,
`content_hash`, `version`, `created_by`, the two times. OKF stays a
third-party format and capsa its consumer: the graph is one more storage of
it, as PostgreSQL was, and `capsa export` gives the file back byte for byte.
*Rejected:* a node per frontmatter key or per section — nothing is indexed
that is not top-level, and the file would be reassembled on export.

**2. The key is the bundle's slug and the path**, `key = slug + "/" + path`,
unique, with a range index beside the unique one. One string does the work
of `(bundle_id, path)`: the uniqueness, the lookup of every write and the
listing of a bundle — `/` sorts before every letter and digit, so a bundle's
keys are contiguous and a page is cut to the prefix by the client.
*Rejected:* the bundle's uuid in the key — ids of different lengths
interleave in order.

**3. What hung under a concept hangs behind an edge.** `Chunk` behind
`HAS_CHUNK`, replaced inside the concept's own write; `Version` behind
`HAS_VERSION`, one node appended by each write that changes the content;
`SkillFile` behind `HAS_FILE`, written in the same request as its skill
([journal 014](014-2026-12-03-a-skill-is-a-folder.md)). A chunk keeps its
vector when its `heading` and `text` did not change: the client reads the
stored chunks first and carries their vectors into the write — a vector is
a function of its text, so a stale read costs a re-embedding, never a wrong
vector.

**4. Links are edges between concepts**, `LINKS` with OKF's kind a property
of the edge — `link`, `source`, `resource`, `superseded_by`, `depends_on` —
as `memory_edges` was. **A link is resolved inside the request that writes
its source**: a lookup by key per link, in the same transaction, so a
target that is not there is not an edge — a broken link never was one. The
engine has no unique index on edges (#1352), so **an edge's uniqueness is
its write's**: a concept's outgoing links are replaced by its own write.
What PostgreSQL did with a whole-bundle rebuild under the bundle's lock —
closing the links that pointed at a path while it was missing — is a
second step after a write that **creates** a path: the concepts of the
bundle that name it (a top-level `link_paths` on every concept) are linked,
one small request each. A maintenance pass re-links a bundle the same way.
*Rejected:* a `Path` node beside every concept, so that a broken link could
be an edge — a second node per file, for a link nobody can follow.

**5. Episodes stay what they were:** `Episode` nodes under the bundle, with
`CITES` to the concepts an agent wrote from them. Not OKF, never knowledge,
consolidated by an agent's decision
([journal 016](016-2026-12-03-the-agent-decides-capsa-proposes.md)).

**6. Outside OKF, each a node of its own:** `Token`, `User` and a session
([journal 027](027-2026-12-04-the-admin-console-is-react-behind-a-login-with-a-kanban.md)),
`Audit`, `QueryLog`, `Counter`. **A lease is the task's state on the task's
node** — holder, token, claimed at, until; absent when nobody holds it — and
every write's lookup carries the lease rule in its predicate
([journal 021](021-2026-12-04-the-lease-invariants-doors.md)): the holder's
token, or a lease that has run out, on the server's clock. *Rejected:* a
`Lease` node — a second lookup on every write of a task, a second request
for a listing that shows the holders.

**7. The bundle restriction is a prefilter on every search path** — the
traversal bundle → concepts → chunks — as `Filter.BundleIDs` was on every
read. Measured and **not adopted on this image:** an index partitioned by
bundle, 10.4 ms against 58.8 ms at the same R@5, because the delete of a
record that carries the tenant property without a vector fails an index
check on v0.0.21 (#1327, closed after the image was built) — and a pending
chunk is that record.

## Consequence

**What it gives.** One lookup for a write, one node for a task's whole
state, an edge an answer can walk, and the format untouched: the linter, the
parser and a bundle on disk are the same.

**What it costs.** The service's `InTx` closures — five, each holding a
bundle lock and an audit lock today — become single requests or explicit
read–decide–write steps; `LockBundle` and `FOR UPDATE SKIP LOCKED` have no
counterpart and are replaced by conditions and a bounded resend
([journal 029](029-2026-12-04-a-page-is-a-native-read.md)). An import is
many transactions, and between a content write and the links of a new path
a reader sees no edge for a moment. No schema migration file: the graph's
shape is the indexes capsa ensures at every start, and a new property is
written by the first write that carries it.

**Open, the owner's word:** a task's journal — an agent's notes on the work
— as OKF (`type: TaskNote`, a file linked to its task) or as nodes of their
own behind the task, the way episodes stand beside concepts.

## Evidence

The engine's facts and every number quoted:
[docs/helixdb.md](../helixdb.md), with its dates. The labels and the first
indexes: `internal/helixdb/schema.go` (commit e7d5a6f); the range index on
the key, the equality indexes of a page and the write of §3 land with the
store that carries them. The PostgreSQL schema this maps: `migrations/`,
read on 2026-12-04.
