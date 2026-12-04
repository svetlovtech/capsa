# 023. The word search is BM25 through pg_search, an extension beside pgvector (2026-12-04)

## Context

The product's word search was a `tsvector` built with one text-search
configuration for every script and ranked by `ts_rank_cd` on five-character
prefixes: through `memory_search` on the `agentops-okf` corpus (5,758 chunks,
75 questions) **24 % R@5, MRR 0.142**, under the harness's grep (36 %) and far
under the vectors (87 %). A comparison of stores the owner asked for on
2026-12-04 found one PostgreSQL the right store — the others cannot hold the
transactions behind tasks, skills and the audit feed — and the weak part to be
the ranking, not the database: **a real BM25 over the same texts is worth 2.4
times**, in every engine that has one (Qdrant 57 %, HelixDB 59 %, an offline
prototype of 60 lines 59 %, pg_search 56 % R@5; the owner's run of that day,
the research report behind this entry). It recommended BM25 in capsa's own
code, with no new dependency. The owner decided otherwise — «давай pg_search
поставим всё равно pgvector есть уже».

## Decision

**Word search is BM25 through pg_search (ParadeDB), a required extension
beside pgvector.** `store.SearchFTS` matches the query's text with
`k.text ||| $1` — any term, tokenised by the index's default tokeniser — and
ranks with `pdb.score`, over the one `filterSQL` both modes share. The index
`memory_chunks_search` is built `CONCURRENTLY` at every start, whatever the
table holds: the operator is an error without it, never a scan.

**Why an extension and not BM25 in capsa's code: the owner's choice, at
measured parity.** pg_search found 56 % where the offline BM25 found 59 %.
Three points are two questions of seventy, and what the extension gives for
them is the ranking inside the database, in the write's own transaction
(ParadeDB's "Guarantees": ACID through Postgres' transaction engine, MVCC;
read 2026-12-04) — instead of a term-statistics table, a refresh per index
rebuild and a re-ranking pass of our own. A second store (Qdrant, HelixDB)
stays rejected for the comparison's reasons.

**Rejected on the way.** A hybrid with the vectors: lower than the vectors
alone (RRF 74–79 % against 87 %). Matching the heading too: 57 % against
56 %, MRR 0.420 against 0.390 — one question; the heading is in the index, so
it remains a change to the statement. The key-term boost on BM25 scores: a
cosine-scale correction, and a scratch build with it answered identically.

**Two things the build forced** are the cases below: every connection stays
on a custom plan (`searchPlanMode`), and the wait for the migrations' lock is
a poll (`lockMigrations`).

## Consequence

**What it gives:** 24 % → **56 % R@5** through the product (29 % R@1, MRR
0.390; paired against the `tsvector` search, 26 wins, 40 ties, 4 losses),
above grep's 36 % — [eval/fts_bm25.md](../eval/fts_bm25.md).

**What it costs**, each measured or read on 2026-12-04:

- **PostgreSQL 15+**, where ParadeDB's packages start, and a **second
  extension** that is not trusted: a superuser creates it, and the server must
  preload its library (`shared_preload_libraries`). A managed PostgreSQL that
  does not carry it cannot run capsa; `capsa doctor` names the fix by
  platform, and which managed services carry it was not verified.
- **A covering index**: every column fixed at creation (ParadeDB's
  "Limitations"); 5.0 MB on 5,758 chunks, built in 0.51 s.
- **The statistics are the installation's.** 3,000 decoy chunks carrying the
  questions' words in another bundle moved this corpus from 56 % to 46 % (the
  owner's run). The restriction holds — no foreign row in an answer — but a
  bundle's hits weigh less when other bundles carry the same words. Not fixed;
  said.
- **The tokeniser's rules.** An underscore keeps an identifier one token, and
  its parts no longer find it; no prefix, no stemming (an inflected form is
  another word, though `morph` rose from 7 % to 53 % on IDF alone); text
  without spaces is one token a character. `xling` fell from 40 % to 20 %: a
  word search does not cross a language.
- **Custom plans on every statement**, and the planning time they cost.
- **The Community index is not physically replicated** — a promoted server
  needs a `REINDEX`, ParadeDB's documentation says. capsa builds the index at a
  start that finds none or an invalid one; a replica was not tested.

## Case

**A. The sixth search fails.** The word search answers five times on a
connection and fails on the sixth: SQLSTATE 0A000, "`pdb.score` must be
evaluated by a ParadeDB scan". pgx's statement cache prepares the statement,
PostgreSQL switches to its generic plan after five executions, and under a
generic plan pg_search 0.27.1 projects no score: the parameter null tests of
capsa's filter are not recognised and no scan path with a score is made. It
is paradedb/paradedb #7533, fixed on main by #7536 on 2026-11-20; that fix is
not in v0.27.1, the latest release on 2026-12-04 (GitHub). Fix:
`plan_cache_mode = force_custom_plan` on every pooled connection. Evidence:
`TestSearchFTSKeepsWorkingAfterFiveExecutions` — eight searches in one
transaction pass; the same connection told to plan generically fails.

**B. Starters together never end.** `TestMigrateUpConcurrent`, four starters:
"deadlock detected" on a waiter in one run, a run that went on until its
database was dropped in another. The run ends with `CREATE INDEX
CONCURRENTLY`, which waits for every snapshot older than its own; a session
blocked inside `pg_advisory_lock` holds the snapshot its statement took; the
holder waited for its own waiters — a cycle PostgreSQL breaks by failing a
starter. The vector index, built under the same lock, carried the hazard
unseen below 100,000 chunks. Fix: a poll (`pg_try_advisory_lock`, a 50 ms
pause) holds no snapshot between attempts; the holder's build took 41 ms over
2,000 rows with a poller waiting. Evidence: the test, its package in 8.7 s.

**C. The doctor for the role it recommends.** A dedicated, non-superuser role
made `capsa doctor` fail: `permission denied to examine
"shared_preload_libraries"`. The setting is a superuser's to read; the check
is skipped for a role that may not, and the report says so.

## Evidence

`migrations/000008_pg_search_words.{up,down}.sql`; `internal/store/search.go`
(`SearchFTS`; `fts.go` is gone); `internal/database/database.go`
(`lockMigrations`, `searchPlanMode`, `ensureSearchIndex`) and `search.go` (the
doctor's check, the fixes by platform); `config.go` (`NewRepo`); `testdb`; the
tests named above and `TestWordSearchHoldsTheBundleRestrictionAgainstDecoys`;
[eval/fts_bm25.md](../eval/fts_bm25.md), [eval/agentops_okf.md](../eval/agentops_okf.md)
and `eval/recompute_agentops.py`; README, SECURITY.md, the setup skill.
