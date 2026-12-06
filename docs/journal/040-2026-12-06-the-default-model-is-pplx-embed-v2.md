# 040. The default model is `pplx-embed-v2`: the owner's decision, taken against the rule of a default (2026-12-06)

## Context

capsa names one embeddings model when `CAPSA_EMBEDDINGS_MODEL` is unset. Until
2026-12-06 it was `qwen/qwen3-embedding-8b`, chosen because it won the
retrieval benchmark of `docs/eval` and it was the cheapest of the good ones.
On 2026-12-06 the [line-up](../eval/models.md) was on the graph — seven models
through the product, each on a server of its own, recipe `v2`, 1024 wide, no
reranker — and by the rule of a default ([presets.md](../eval/presets.md) §5:
both R@5 and MRR better) no model moved it: none gained a question over it.

The owner's word of 2026-12-06, about 15:40 UTC: «Мы по умолчанию рекомендуем
кстати pplx embed v2». The default is **`perplexity/pplx-embed-v2-context-0.6b`**
from today — OpenRouter's name; the weights are
`perplexity-ai/pplx-embed-v2-context-0.6b` on the Hugging Face: MIT, 0.6B
parameters, 1024 wide.

## Decision

`CAPSA_EMBEDDINGS_MODEL` unset is `perplexity/pplx-embed-v2-context-0.6b` and
`CAPSA_EMBEDDINGS_DIM` unset is **1024** — the model's own width and the width
every row of it was measured at; a narrower one is not measured for it.
`CAPSA_EMBEDDINGS_INPUT_TYPE` stays `true` by default: the measured row ran
with it. The query instruction and the document prefix stay empty for this
model — it adds its own (`queryInstructionOf` gives Qwen's instruction to a
model of that family alone, and the former default is one).

The four reasons, in the owner's order:

1. **Open weights under MIT.** The same model runs on a host of one's own — a
   CPU serves a 0.6B model — and nothing leaves it.
2. **The local weights and the hosted service give the same vectors**: a
   cosine of 0.997 at the median between the two on the probe's texts, and the
   same six of nine misses on the probe's questions (the report of step PZ1,
   2026-12-06). A difference of serving, named — not «the same vectors»: no
   text reaches 0.999.
3. **The fastest of the line-up on the graph**: a query costs 0.68 s at the
   median through OpenRouter (679 ms p50, 913 ms p95; the former default: 891
   and 1 827 ms), and the pass over the benchmark corpus took 165 s against
   350 s (2026-12-05).
4. **About 0.02 USD a million tokens**: the pass over the benchmark corpus —
   1.741M tokens — cost 0.0348 USD.

## What it costs, said where the decision is

On the product's own benchmark, through the product (recipe `v2`, 1024 wide,
no reranker; [models.md](../eval/models.md), 2026-12-05):

| model | R@5 | MRR@10 | won / tied / lost of 70 at R@5 |
|---|---|---|---|
| `qwen/qwen3-embedding-8b` — the default until 2026-12-06 | **88.6 %** | **0.739** | — |
| `perplexity/pplx-embed-v2-context-0.6b` — the default since | 84.3 % | 0.701 | 1 / 58 / 4 |

One question won and four lost of 70. On the strict public set it is the other
way: 10 of 10 against the former default's 9 of 10
([models_strict.md](../eval/models_strict.md)).

**The rule of a default was not met, and the owner decided so.** The rule of
`presets.md` §5 — a default moves when both R@5 and MRR are better — was
written for quality; this decision weighs the four reasons above against four
questions of 70. The README says what a user who wants the last four points
sets: `CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b`, then `capsa index`.

## A stored installation

A graph holds vectors of one width and — in their identity — of one model and
one recipe. **No write seals anything and nothing here reads a value sealed**:
capsa stores plaintext, and a hosted endpoint sees every text in plaintext.
With the hosted default, `CAPSA_EMBEDDINGS_DATA_COLLECTION=deny` is a request to
the providers, not a guarantee (SECURITY.md); the local weights are the way to
keep every text on the host.

- **A graph of a release** (1024 wide, the former default's vectors): its index
  is the definition this build asks for, so it starts. Its vectors are another
  model's now — pending, not ranked — and `capsa index` makes them again at the
  default model's price (about 0.02 USD a million tokens), or the installation
  sets `CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b` and keeps them.
- **A graph built at 512** — the shipped width from 2026-12-05 to 2026-12-06,
  by a build that was never released: this build refuses the index at its start
  (`helixdb: the index … exists with another definition`), because the two
  vector indexes are built at 1024. The message names the way out: the two
  variables that keep what the graph has —
  `CAPSA_EMBEDDINGS_MODEL=qwen/qwen3-embedding-8b CAPSA_EMBEDDINGS_DIM=512` —
  under which the same graph opens and nothing is dropped (its vectors were
  recorded under the bare names, which are bare at 1024 alone now: they are
  pending there, and `capsa index` makes them again once); or a fresh graph and
  `capsa import`. The doctor's fix for the same check says the same and no
  drop.

## Consequences

- `VectorDim` is 1024 again — it was 512 for a day — and equals
  `FirstVectorDim`: the bare identities of every graph before the width was a
  setting stay valid.
- Docker Compose's local-embeddings profile sets no width of its own: 1024 is
  the default and the profile model's own.
- `cheap` in `presets.md` is the default model's row now, measured at the
  shipped width: the proposal by the letter is closed by a decision, not by a
  measurement that met the rule.
