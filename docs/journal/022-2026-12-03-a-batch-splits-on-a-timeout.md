# 022. A batch splits on a timeout, down to one text; the request's time is a setting (2026-12-03)

## Context

The embeddings client sent a batch of 64 texts per request and gave a request
30 seconds — a constant of the client, `defaultTimeout`, with no setting. On
a loaded machine with a local model on a CPU that cannot work: 37 chunks took
150–210 s on 2026-12-03 (4.1–5.7 s a chunk), and a CPU-only Ollama with
`bge-m3` measured 4–6 s a chunk the same day (the setup skill's table). A
batch of 64 at that rate needs 256–384 s, so every batch ran out of its 30 s,
was asked again whole — three attempts, 93 s with the backoff — and failed:
`capsa import` ended with `context deadline exceeded` after the bundle was
stored, and the worker's passes ended the same way: nothing was embedded on
such a machine.

## Decision

**A request that runs out of time is not asked again as it was.** The batch
is split in halves and each half is asked on its own, down to one text
(`embedBatch`): the same texts take the same time, and a smaller request may
fit. Depth first — the left half before the right. Rejected: a smaller fixed
batch (eight times the requests on every fast endpoint, for the sake of a
slow one); a setting for the batch size (one more thing to tune, and the size that
fits depends on the model and on the load at that moment); three attempts per
size before the split (three timeouts a level instead of one, before the
first request that fits); handing back the vectors made on the way down (a new
contract on `Provider`; see Consequence).

**Only a deadline splits.** The rule is `errors.Is(err,
context.DeadlineExceeded)` with `ctx.Err() == nil` (`ranOutOfTime`). The
client's own timeout and a request's deadline both answer that predicate on
go1.27.4 — probed on 2026-12-03 for a timeout awaiting the headers, one
reading the body, and a request context's deadline. A dial or a handshake
that timed out does not split: an endpoint that cannot be reached is not
answered faster by a smaller request, and splitting on it would turn one
failing batch into as many as 127, each with its retries. A caller whose own
deadline has passed gets the error at once: every smaller request would fail
alike.

**One text that still runs out of time keeps the three attempts** of any
exchange that did not complete, and the call fails with the timeout, naming
the batch.

**`CAPSA_EMBEDDINGS_TIMEOUT_SECONDS`**: how long one request gets, the whole
exchange. Default 30; at least 1; at most 9 223 372 036, where the seconds
would stop being a `Duration`. A `Config` built by hand may leave it at zero:
the client takes the default. Both endpoints get it — the fallback's client
is built from the first one's configuration. **Its scope is `shared`**, by
the rule of `config export` ("must be the same for the same database to
behave the same"): with a shorter timeout a machine leaves pending the chunks
another one embeds. Rejected `local`: the timeout is how the embeddings
endpoint is talked to, and the endpoint travels with the database (the model,
the instruction, the prefix are shared already).

## Consequence

- A slow model is asked in batches it can answer. The case the skill's
  troubleshooting table recorded — 4–6 s a chunk — fits the default at four
  chunks a request, 16–24 s: arithmetic on the measured rate, not a new
  measurement; no CPU model was run for this change.
- A batch that ran out of time once on a fast endpoint costs one failed
  request and two in its place. A single slow *query* still waits three
  timeouts before the word search answers — unchanged, and a decision for
  v0.3.
- Only a deadline splits: a provider that reports its own timeout as a status
  (a 504) is retried, not split.
- The vectors a split made on the way down are discarded when a leaf fails;
  the caller then retries the batch one text at a time (`IndexPass`, the
  poison-chunk fix of 2026-12-04), which recomputes them singly. Bounded by
  one batch per pass; returning them would be the next step if it mattered.

## Evidence

- Commits `4bb7f86` (the split) and `88d937e` (the setting), merged in
  `9073b7f`.
- `TestOpenAISplitsABatchThatRunsOutOfTime` and
  `TestOpenAISplitsDownToOneText` sleep: never. The endpoint is an
  `http.RoundTripper` — the seam `OpenAIConfig.Client` offers — that answers
  a vector naming its text up to a size and the deadline error above it, at
  once, through the real `http.Client`'s own wrapping. With the split disabled
  both fail.
- The tree, pinned by the first test for 64 texts against a size of 4 — 31
  requests, 15 oversized and 16 answered: `64, 32, 16, 8, 4, 4, 8, 4, 4, 16,
  8, 4, 4, 8, 4, 4, 32, 16, 8, 4, 4, 8, 4, 4, 16, 8, 4, 4, 8, 4, 4`. Down to
  one text: `64, 32, 16, 8, 4, 2, 1, 1, 1`.
- The real clock, once, in a throwaway file since deleted: 64 texts in
  2.699 s against a 200 ms client timeout, with a server taking 20 ms a text —
  seven timeouts of oversized requests, then eight batches of eight at 160 ms.
- The three shapes: a scratch program on go1.27.4, 2026-12-03.
- `TestEmbeddingsTimeoutConfig` (the default, an override, both clients, a
  `Config` built by hand); the refusals, in the table of
  `TestLoadConfigDefaultsAndOverrides`; `TestEnvExampleListsOnlyWhatTheServerReads`.
