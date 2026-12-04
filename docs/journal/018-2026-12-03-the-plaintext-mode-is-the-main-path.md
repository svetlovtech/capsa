# 018. The plaintext mode is the main path; sealed search is not built (2026-12-03)

## Context

capsa sold itself as an encrypted memory: the README opened on "encrypted",
the landing page sealed a concept in its first figure, and sealing was
described as what stands between a dump and the knowledge. Two research notes
read on 2026-12-03 said that was more than the code does. The inversion
research (embedding-inversion.md, §2.3, §6, §8) measured what a sealed dump
still hands over and what "encrypt Postgres" can mean; the retrieval research
(retrieval-cost-and-quality.md, §3.K) measured the one design that would close
the gap. The same evening the owner set the direction: *"The plaintext mode is
the main path."* His words: *"let's maybe not encrypt — then full-text search
over the content is available too."*

## Decision

**The plaintext mode is the main path, and it is an honest position.** Without
a content key, PostgreSQL holds everything in the clear and capsa is *as safe
as your PostgreSQL* — anyone who can `SELECT` from the tables reads
everything. What that is worth is the database's: loopback or a Unix socket,
SCRAM, a dedicated role, an encrypted volume, TLS when capsa and the database
are not on one host, and **encrypted backups first** — because neither of the
two usual tools encrypts by default (pgBackRest's `repo-cipher-type` is `none`
unless set, `aes-256-cbc` the other value; WAL-G: "By default, no encryption is
used" — both read on 2026-12-03, the day their latest releases were 2.60.1 and
v3.0.10). The recipe is in the README; `SECURITY.md` says what it does not
cover.

**Sealing stays an option for the text, described as it is.** With a key the
text is sealed per value and search runs on vectors only — the full-text index
is off, which makes the embeddings endpoint a hard dependency — and a dump
still shows the structure and the vectors. That is what it gives; the texts
say no more.

**Sealed search is not built.** Three designs were on the table and each was
measured against what it would buy:

- *An in-memory index over sealed vectors in the capsa process* (design A of
  the inversion research): exact search with nothing vector-like at rest, for
  a second search implementation beside the SQL one, a filter evaluated twice,
  a coherence protocol that does not exist today (every search reads committed
  SQL; a memory copy must learn of a deprecation before its next answer), about
  a second to open every vector at start (0.8 s on one thread for 10⁵, 2 KB a
  vector) and 400 MB of RAM per 100,000 chunks per replica in float32 (4.1 GB
  per million), with a scan of 0.17–0.8 s per query at 10⁶ chunks on four
  cores — measured on a slow shared VM on 2026-12-03, so lower bounds for a
  modern core. The two-stage variant (a binary sketch, the top few hundred
  re-ranked exactly) cuts the RAM 16× and keeps 99.0 % of the exact top-10
  from a pool of 128 on the benchmark bundle, 80.7 % on a corpus of
  near-copies.
- *A keyed orthogonal turn of the vectors, one per bundle*: cosine is
  preserved and pgvector stays. But it is an obfuscation, not encryption: with
  50 known chunks an attacker ranked the right document in the top 10 for
  92.5 % of probes and with 100 found it at rank 1 (Kurilenko, arXiv
  2606.27976, Tables 5 and 7, measured at width 192), and with 1 000 known
  chunks a learned alignment reconstructs text nearly as well as with no turn
  at all (ALGEN, arXiv 2502.11308). Every chunk whose source is public or
  guessable is a known chunk — a README, a public document, anything the
  writing agent kept.
- *A keyed fingerprint* (an HMAC under the content key) so `content_hash`
  stops confirming a guess: it bought little beside the vectors, and it would
  have taken the no-op re-import with it.

None is built. The owner's rule that no language is named in the code came the
same day, with its measured price: the fallback finds 24 % R@5 on the
benchmark corpus where the configuration it replaced found 31 %
([`eval/fts_neutral.md`](../eval/fts_neutral.md)).

**Why "encrypt Postgres" is not the way out.** Every meaning of it encrypts
the *storage*; the server decrypts to answer a query, so a role with SQL
access — the leaked password, the DBA, `pg_dump` — reads plaintext. PostgreSQL's
manual, "Encryption Options" (read 2026-12-03), says of a mounted encrypted
file system that it "does not protect against attacks while the file system is
mounted", and of `pgcrypto` that "the decrypted data and the decryption key are
present on the server for a brief time". The community build has no transparent
data encryption of its own, and when it has one the server will still decrypt:
the invariant is that the key is either in the server — and SQL reads plaintext
— or outside it, and then the search happens where the key is (Naveed, Kamara
and Wright, CCS 2015). That is why the two coherent positions are "as safe as
your PostgreSQL" and "searched in the capsa process over sealed vectors"; the
sealed mode of today is between them, and is kept as an option rather than
pretended to be the second.

## Consequence

The README, the skill, `SECURITY.md`, design.md and AGENTS.md describe the two
modes as they are and lead with the plaintext one; the landing page follows.
Sealing is never to be promised as more than the text sealed — a vector is
readable towards its text by anyone who runs the model named in the dump
(47.4 % of health-related instructions and 24.5 % of general ones of 60–80
characters recovered exactly from `text-embedding-3-small`, arXiv 2611.05716;
nothing measured on `bge-m3`, Qwen3-Embedding or Russian). A new content column
is still sealed as every one is (`TestContentCoverageCanary`), because an
option kept is an option kept whole. What the direction commits us to: the
hardened-database recipe stays documented with its sources and dates; the
fallback's ranking is the eval's lead (issue #1); and nobody starts an
in-memory index, a rotation or a keyed fingerprint without reversing this entry
with a measurement.

## Evidence

The two research notes (read 2026-12-03): embedding-inversion.md §2.1–§2.4
(the known-plaintext table and its sources), §3.0 (the published inversion
rates), §4.1 and §8 (the designs and the invariant), §8.5 (the two positions);
retrieval-cost-and-quality.md §3.K (the kernels, the RAM, the opening times,
the two-stage variant's recall). The lookups of this entry, all on 2026-12-03:
postgresql.org/docs/current/encryption-options.html (19.0; the research read
the same sentence as 18.8), pgbackrest.org/configuration.html, WAL-G's
`docs/README.md` and `docs/STORAGES.md` at `master` c0b1eed (2026-12-02), and
the two tools' latest releases through the GitHub API. The texts:
[README](../../README.md) "Encryption" and "Security model",
[SECURITY.md](../../SECURITY.md), [design.md](../design.md) §1, §5, §7
("Sealed search is not built"), [AGENTS.md](../../AGENTS.md) §0 and §8.

The option did not outlive the evening: the owner removed encryption in
principle, and [020](020-2026-12-03-encryption-is-removed.md) records it.
