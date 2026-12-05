# 020. Encryption is removed: capsa stores plaintext, and `capsa decrypt` is the way out of 0.1.0 (2026-12-03)

## Context

Journal 018 recorded the first half of an evening's decision: the plaintext
mode is the main path and sealing stays an option, described as it is. The
owner then removed the option itself — *"убрать шифрование впринципе"* —
after reading what the option gave and what it cost. Nothing of 0.2.0 is
pushed, so the removal ships in 0.2.0; only 0.1.0 (tag `v0.1.0`) ever sealed,
and it sealed ten columns: a concept's title, description, frontmatter, body
and content, a version's content, a chunk's heading and text, an episode's
content and a logged query (`git show v0.1.0:internal/store/crypt_rewrite.go`).
The skill files' column arrived after 0.1.0 (migration `000004`): no released
version sealed it.

## Decision

**No write seals anything, and no setting takes a key.** `CAPSA_CONTENT_KEY`
and `CAPSA_CONTENT_KEY_FILE` leave the configuration: `.env.example`,
`capsa config show | export | check` and the server. While either is set,
every command refuses and names the way out. `capsa keygen` and `capsa
encrypt` are gone. What replaces sealing is the database's own protection —
the hardened-PostgreSQL recipe (loopback, SCRAM, a dedicated role, an
encrypted volume, encrypted backups), which stays in the README and
SECURITY.md. capsa is as safe as its PostgreSQL, and says so.

**What sealing protected.** A dump of the files or a backup read without the
key: the text of those ten columns was AES-256-GCM per value, and a DBA or a
storage provider reading the rows saw ciphertext there.

**What it never protected.** The structure — paths, types, tags, statuses,
bundle titles, the link graph, the audit log's identifiers — and the vectors.
A vector is a function of the text, stored as `halfvec(1024)`, the model's
own vector to within a rounding the format gives whatever is done to it
(about 3 × 10⁻⁴ relative; research §2.3), with the model's name in the
bundle's settings. The published rates of reading it back, none of them on
capsa's models: 92.0 % of 32-token inputs exactly, from GTR-base (Morris,
Kuleshov, Shmatikov and Rush, Vec2Text, arXiv 2310.06816, 10 Oct 2023) and
89 % of full names from clinical notes; 47.4 % of health-related
instructions of 60–80 characters from OpenAI's `text-embedding-3-small`,
English only (arXiv 2611.05716, BlackboxNLP 2026); on `multilingual-e5-base`
— XLM-R-based, as `bge-m3` is — 65 % of 32-token Spanish, 54.4 % of French
and 47.4 % of German texts exactly (Chen, Lent and Bjerva, ACL 2024, arXiv
2401.12192), and Cyrillic the most vulnerable script of twelve (Chen, Biswas,
Lent and Bjerva, AAAI 2025, arXiv 2408.11749). **Nothing published measures
`bge-m3`, Qwen3-Embedding or Russian.** Even without inversion a vector
confirms a guess at a cosine near 1.

**What it cost.** No search by words: a sealed row's full-text vector was
NULL by rule (AGENTS.md's rule 6), which made the embeddings endpoint a hard
dependency. A key to lose: a lost key was a lost database. A second path on
every read and write — on `main` (`8c5bbda`) 13 call sites sealed and 32
opened, in nine files — and every content path tested twice: 38 test
functions in 14 files set a key to run a path again sealed.

**Who loses.** An installation that needs its text closed to a DBA with SQL
access. capsa no longer answers that requirement. "Encrypt Postgres" does
not either: every meaning of it encrypts the storage and the server decrypts
to answer a query (018; research §8 — PostgreSQL's manual, "Encryption
Options", of a mounted encrypted file system: it "does not protect against
attacks while the file system is mounted"; Naveed, Kamara and Wright, CCS
2015: an encrypted database "has to be decrypted in memory"). If the
requirement returns, it returns as a design with its own journal — the
in-memory index over sealed vectors that research §4.1 measured the price of
— not as an option on the writes.

## Consequence

**What stays, and why.** The read side: a value 0.1.0 sealed opens with the
key that sealed it (`Box.Open`, the AAD factories), and `internal/store`
stays the only package that opens one. All 32 open call sites stay, across
the same nine files — a legacy row can be met on any read — and for a
plaintext value each is a prefix check and nothing more; they leave when the
last 0.1.0 database has. **`capsa decrypt` is the way out of 0.1.0** and the
last reader of the two variables: it proves the key against the first sealed
value of every table before it touches a row, rewrites every content column
to plaintext in one transaction — a value it cannot open takes the whole run
back, and the count says zero — rebuilds each chunk's full-text vector in the
current shape, is a dry run without `--yes` that exits 1, and its `next` says
to remove the key. The startup check stays and changes its words: a sealed
value refuses the start, with the count and the command; `capsa doctor`
answers `ready: false` with the same.

**TestContentCoverageCanary inverts** into `TestDecryptForgetsNoColumn`: a
marker written through every content write path, sealed into every column it
landed in by a test-only fixture, comes back whole through `DecryptAll`, and
no text or jsonb column of `memory_*` holds a sealed value after — the
columns read from the database's catalogue, never from a list, so a column
the count, the fixture or the walk forgets fails by name. The fixture and
the command's own test seal with code that shares nothing with the store's
`Open` (the command's from the standard library; the store's from v0.1.0's
own `crypt.go`, whose output is pinned as literals: `TestOpenReadsWhat010Wrote`).

**What it commits us to.** Rule 6 is repealed: the full-text vector is never
withheld. A new content column is added to the count and to the walk
(CONTRIBUTING rule 5). The texts say where encryption went — the README's
"Upgrade from 0.1.0" and "Where encryption went", SECURITY.md, the skill —
and never describe sealing as more than it was. The landing page follows in
its own pass.

## Evidence

Counts on `main` = `8c5bbda` (2026-12-03): `git grep -nE '\.seal\(|\.SealJSON\('`
over the non-test Go files gives 13 — `internal/store/store.go` 9,
`skill_files.go` 1, `log.go` 1, `crypt_rewrite.go` 2 — and
`git grep -nE '\.open\(|\.OpenJSON\('` gives 32; the 38 test functions are
those whose body calls `NewBox` or `SetBox`. What 0.1.0 sealed:
`git show v0.1.0:internal/store/crypt_rewrite.go`. The research:
embedding-inversion.md §2.3, §3.0 (the sources above, each read from arXiv
on 2026-12-03), §6 and §8. The code after: `internal/store/crypt.go` (the
Box that opens), `crypt_rewrite.go` (`DecryptAll`), `crypt_check.go`
(`CheckContent`, `ProveContentKey`, `contentColumns`), `cmd/capsa/rewrite.go`.
The tests: `internal/store/crypt_test.go`, `crypt_rewrite_test.go`
(`TestDecryptForgetsNoColumn`), `cmd/capsa/rewrite_test.go`
(`TestDecryptCommand`). The migration `000006` touches `tsv IS NOT NULL`
rows only, so a sealed 0.1.0 chunk keeps its NULL vector until the decrypt
rebuilds it.
