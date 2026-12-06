# LoCoMo session retrieval

The unit of retrieval is one dated conversation session. This evaluation asks
whether capsa returns a session containing evidence for a question. The retrieval
runs generate and grade no answer; the quality of the answers three arms give is
under "The judge".

On the pooled 272-session corpus, word search found an evidence session in the
first five results for **84.9%** of questions. The compact local embedding
model reached **73.3%**, increasing to **79.0%** with the cross-encoder.
For multi-hop questions the order changed. The reranked vector search found
evidence for **82.3%**, compared with **70.9%** for word search.
[Original runs and ranked paths](https://github.com/svetlovtech/capsa/actions/runs/47546593578)

The same eight arms over dev and over holdout — a committed split of the questions — are in
[holdout.md](holdout.md): the holdout's R@5 moves by more than one question in six of the eight.

## The two baselines

A retrieval figure means nothing without a baseline, so the same questions are
asked beside the product's arm in two other ways: with **no memory** — the
question and nothing else — and with the **full context** — every session of
the corpus inside the answering model's context window, longest first until the
window is full. Both are arms of `capsa eval run --baseline`
([capsa-eval.md](capsa-eval.md)), off by default: nothing in the search, in a
tool or in a default changes.

**No memory** returns nothing for every question: its recall is 0 by
construction, and only a judge can say what the model answers without it.

### Measured 2026-12-06 — retrieval-only

`capsa eval run --baseline full-context --context-tokens N` ran at capsa commit
`164e874` over a ladder of windows — one run a window, the pooled corpus under
one slug and each conversation under its own. **No judge ran: the quality of an
answer is not measured.** What follows is `fits` — the share of the 1,535
answerable questions whose evidence session is inside the window, the most a
model reading the window can answer — by window. The window is filled by an
estimate, a text's bytes over four, so **the tokens are that estimate**, not a
model's count, and no model is named for a window.

**Pooled** — 272 sessions, 232,849 tokens by the estimate:

| Window (tokens) | Sessions in the window | Tokens in the window | `fits` | Multi-hop (282) | Temporal (320) | Open-domain (92) | Single-hop (841) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 8,000 | 4 | 6,774 | 3.1% | 3.9% | 1.6% | 5.4% | 3.1% |
| 16,000 | 9 | 14,812 | 7.2% | 12.4% | 3.4% | 9.8% | 6.7% |
| 32,000 | 21 | 31,464 | 14.2% | 24.8% | 7.5% | 20.7% | 12.5% |
| 64,000 | 48 | 63,822 | 29.1% | 50.7% | 20.0% | 39.1% | 24.1% |
| 128,000 | 116 | 127,423 | 57.8% | 80.5% | 49.4% | 70.7% | 52.0% |
| 262,144 | 272 | 232,849 | 100% | 100% | 100% | 100% | 100% |

`fits_all` — every session a question needs, not one — is 44.6% at 128,000.

**Per conversation** — the ten runs combined over the same questions, each
question asked of its own conversation's corpus of 19–32 sessions, 13,959–28,037
tokens by the estimate:

| Window (tokens) | `fits` | Multi-hop | Temporal | Open-domain | Single-hop |
| --- | ---: | ---: | ---: | ---: | ---: |
| 4,000 | 15.4% | 26.9% | 10.0% | 19.6% | 13.1% |
| 8,000 | 36.2% | 60.3% | 26.9% | 45.6% | 30.6% |
| 16,000 | 68.1% | 88.3% | 60.0% | 73.9% | 63.9% |
| 32,000 | 100% | 100% | 100% | 100% | 100% |

**The three arms, retrieval-only, pooled.** The product's line is the word
search run on the same day and commit with the benchmark's 50 chunk hits: its
R@5 is the first five distinct sessions, and five sessions of the corpus's
average length are 4,280 tokens by the same estimate. The run of 2026-12-05
above gives the same arm 84.9% pooled and 87.5% per conversation. (`--limit 5`
is not this shape — five chunk hits can be fewer than five sessions: 79.2%.)

| Arm | Evidence session in the model's context | Tokens of context | Answer quality |
| --- | ---: | ---: | --- |
| capsa — the word search's first five | 84.8% | about 4,280 | "The judge", per conversation |
| No memory | 0% | 0 | "The judge" |
| Full context — 128,000 | 57.8% | 127,423 | not at this window |
| Full context — the whole corpus | 100% | 232,849 | not measured |

The full context is 27.0 points under the word search's five at 128,000 tokens
— about 30 times the tokens — and the next window of the ladder, 262,144,
is the whole corpus. The categories part: at 128,000 the window holds the
evidence of more multi-hop and open-domain questions than the word search's five
(80.5% against 70.9%, 70.7% against 62.0%) and of far fewer temporal and
single-hop ones (49.4% against 81.9%, 52.0% against 93.1%). A multi-hop
question counts a hit on its first relevant session here, as everywhere on this
page; to be answered it needs more than one. Per conversation the word search's
five held the evidence for 84.8% of the questions on the same day; a 32,000
window holds every session of every conversation, and a 16,000 one the evidence
of 68.1%.

### The judge

The quality of an answer needs a judge, and a judge is a generative model: it is
the harness's to call — `python3 scripts/locomo.py judge` in
[`scripts/locomo.py`](../../scripts/locomo.py) — and never capsa's. Each arm
answers a seeded, stratified sample of the answerable questions, each category in
its share of the whole: **no memory** from the question alone, **capsa** from the
first five distinct sessions of the word search's ranking (50 chunk hits, per
conversation), and the **full context** from a window of the question's own
conversation filled by the product's arm's rule — longest first, the first that
does not fit ending it. The same model grades each answer against the release's
reference answer and replies `CORRECT` or `WRONG`. The document holds verdicts
and the model's own token counts: no question, answer or session text reaches it.
`--dry-run` gives the tokens and the price by the estimate and calls nothing;
`--max-usd` stops the calls. The answering calls bound their completion: without
a bound the API reserves a long-context request's most and refused it (402) when
many ran at once.

**Measured 2026-12-06** — 160 questions (seed 2026: 29 multi-hop, 33 temporal, 9
open-domain, 89 single-hop, over the ten conversations), the answering model and
the judge one model, `z-ai/glm-5.3-flash` through OpenRouter, at 0.150 USD a
million prompt tokens and 0.500 a million completion tokens (its public list,
read the same day): 0.54 USD. capsa's ranking is the word search's at commit
`164e874`. The tokens are the model's own count — the prompt of one answering
call, the sessions and the question — no longer the estimate. A reply that said
neither word is not judged and leaves the denominator (three of 480).

| Arm | Answer correct | Multi-hop (29) | Temporal (33) | Open-domain (9) | Single-hop (89) | Evidence in the context | Prompt tokens an answer | USD a question, the judge's call included |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| No memory | 0.6% | 0.0% | 0.0% | 0.0% | 1.1% | 0% | 61 | 0.0001 |
| capsa — the word search's first five | 75.9% | 27.6% | 74.2% | 77.8% | 92.1% | 80.0% | 4,521 | 0.0008 |
| Full context — 16,000 | 58.5% | 50.0% | 45.5% | 77.8% | 64.0% | 63.1% | 14,955 | 0.0025 |

Without memory the model answers one question of 160: they are about two
people's conversations, which no model knows. **Capsa's five sessions answer
75.9% at 4,521 tokens an answer; the 16,000-token window 58.5% at three times
the tokens** — 17.4 points fewer. The window is filled longest first with no look
at the question, so it holds the evidence of 63.1% of the questions where the
ranking holds it for 80.0%; given the evidence, both answer — capsa 114 of 128,
the window 83 of 101 — and without it a few (6 of 30, 10 of 58). The categories
part as the retrieval's did: the window answers more multi-hop questions (50.0%
against 27.6% — five sessions hold a multi-hop question's first relevant session
where it needs more than one), and capsa more temporal (74.2% against 45.5%) and
single-hop ones (92.1% against 64.0%).

Not measured: the whole conversation in the window (a 32,000 one holds every
session), the pooled shape, a second judge, and a judge other than the answering
model.

## Measured results

All eight arms ran on 2026-12-05 with capsa commit
[`ad59734`](https://github.com/svetlovtech/capsa/commit/ad597341c916702d18d2c30d28412dd552707d41).
Each row links to its original job. The run artifacts contain ranked session
paths, per-query ranks, the graph image digest and the product's scores.
[Measurement run](https://github.com/svetlovtech/capsa/actions/runs/47546593578)

| Candidate pool | Retrieval arm | R@5 | R@10 | MRR@10 | Adversarial queries with results |
| --- | --- | ---: | ---: | ---: | ---: |
| Per conversation | [Literal grep](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485272) | 36.9% | 60.6% | 0.225 | 446 / 446 |
| Per conversation | [Word (BM25)](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485027) | 87.5% | 94.6% | 0.733 | 446 / 446 |
| Per conversation | [Vector](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485154) | 76.0% | 87.5% | 0.565 | 446 / 446 |
| Per conversation | [Vector + TinyBERT](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485279) | 80.9% | 89.8% | 0.667 | 446 / 446 |
| Pooled | [Literal grep](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485287) | 19.3% | 27.9% | 0.123 | 446 / 446 |
| Pooled | [Word (BM25)](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485174) | 84.9% | 92.6% | 0.724 | 446 / 446 |
| Pooled | [Vector](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485220) | 73.3% | 84.5% | 0.542 | 446 / 446 |
| Pooled | [Vector + TinyBERT](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485201) | 79.0% | 87.5% | 0.651 | 446 / 446 |

### Results by LoCoMo category

Each cell gives **R@5 / R@10 / MRR@10**. Category 5 has no relevant sessions,
so its result is the adversarial count above.

**Per conversation**

| Category | Literal grep | Word | Vector | Vector + TinyBERT |
| --- | ---: | ---: | ---: | ---: |
| 1 · Multi-hop (282) | 59.2% / 80.1% / 0.340 | 79.1% / 93.6% / 0.608 | 81.6% / 92.6% / 0.571 | 84.0% / 95.4% / 0.657 |
| 2 · Temporal (320) | 28.8% / 51.9% / 0.178 | 84.1% / 91.6% / 0.679 | 72.5% / 83.4% / 0.526 | 80.9% / 88.4% / 0.670 |
| 3 · Open-domain (92) | 46.7% / 67.4% / 0.267 | 68.5% / 81.5% / 0.495 | 64.1% / 84.8% / 0.463 | 66.3% / 80.4% / 0.480 |
| 4 · Single-hop (841) | 31.4% / 56.6% / 0.200 | 93.7% / 97.5% / 0.821 | 76.7% / 87.6% / 0.589 | 81.5% / 89.4% / 0.690 |

**Pooled**

| Category | Literal grep | Word | Vector | Vector + TinyBERT |
| --- | ---: | ---: | ---: | ---: |
| 1 · Multi-hop (282) | 31.6% / 43.6% / 0.201 | 70.9% / 88.7% / 0.567 | 77.7% / 89.0% / 0.533 | 82.3% / 91.8% / 0.624 |
| 2 · Temporal (320) | 14.7% / 21.9% / 0.082 | 81.9% / 89.4% / 0.692 | 71.2% / 81.9% / 0.509 | 78.4% / 85.9% / 0.651 |
| 3 · Open-domain (92) | 23.9% / 32.6% / 0.146 | 62.0% / 73.9% / 0.464 | 59.8% / 76.1% / 0.435 | 63.0% / 76.1% / 0.468 |
| 4 · Single-hop (841) | 16.5% / 24.4% / 0.110 | 93.2% / 97.3% / 0.817 | 74.1% / 84.9% / 0.570 | 79.9% / 87.9% / 0.680 |

## Corpus and evidence

The public release contains ten conversations, 272 sessions, 5,882 turns and
1,986 questions. A document contains its speakers' words and the supplied
image captions, with the source timestamp in the heading and frontmatter.
Images, search prompts for the images, questions, generated summaries and
answer keys are excluded from the documents. Paths contain the conversation
ID so that session numbers in different conversations cannot collide.

The converter checks each of Penfield Labs' **156** corrections against the
question text and category, then maps every corrected evidence turn to its
containing document. For example, `D1:3` is turn 3 of session 1. It resolves
the actual turn IDs in the dialogue. Four source annotations use a surplus
colon or put multiple IDs in one string. Five questions in categories 1–4
have no usable citation after correction. Their IDs are recorded in the
manifest and excluded from scoring. The 446 adversarial questions have empty
gold and are run separately from the 1,535 questions that contribute recall.
The corpus and its derived transcripts are not distributed with capsa.
[Original data and CC BY-NC 4.0 licence](https://github.com/snap-research/locomo/tree/3eb6f2c585f5e1699204e3c3bdf7adc5c28cb376)
· [Penfield Labs audit records](https://github.com/dial481/locomo-audit/blob/35ec91f846612e4b312857f7b46ef283a50571ec/errors.json)

For temporal questions, the authors' GPT evaluation supplies dated dialogue
and an instruction to use the date of the conversation. The release has no
separate reference-date field for a question. Here the retrieval query is the
question verbatim. The timestamp on candidate sessions is available to search.
No date is derived from the held-out evidence and appended to the query.
[Original temporal prompt](https://github.com/snap-research/locomo/blob/3eb6f2c585f5e1699204e3c3bdf7adc5c28cb376/task_eval/gpt_utils.py#L243-L244)

## What the comparison measures

- **Per conversation.** Ten independent product runs, each on a new database
  with 19–32 session documents. The scorer combines their ranked results by
  question ID. Each positive question has the same weight.
- **Pooled.** A single product run asks all questions against the same 272
  documents on a new database. There is no conversation filter.
- **Word, vector and reranked vector.** The product imports sessions as OKF
  concepts and searches them using the service behind `memory_search` with
  50 requested chunk hits. The CPU embedding model is Ollama
  `all-minilm:22m` (384 dimensions, recipe v1). The reranker receives the
  best chunk of each of up to 20 candidate documents. Its local ONNX
  cross-encoder is the 8-bit TinyBERT MS MARCO model, with each query and
  passage truncated as a pair to 256 tokens. The launcher checks the actual
  mode on every query and the indexed count after import.
  The pooled vector import indexed all 776 chunks. The pinned HelixDB image
  resolved to `sha256:fad31d89f5d5b9236cca1bd7ede69a0dc55212679d87b14968efc45a252d77d3`.
  [Pooled vector job](https://github.com/svetlovtech/capsa/actions/runs/47546593578/job/145756485220)
  · [Pinned reranker](https://huggingface.co/Xenova/ms-marco-TinyBERT-L-2-v2/tree/b76bb5e1fefd66aa36cd108622d768e86c015ff1)
- **Literal grep.** This baseline ranks whole Markdown files by the number
  of case-folded, literal substring occurrences of distinct query terms.
  A term is a run of Unicode letters or digits. Ties sort by path, and a
  file with zero matches is omitted. The README's earlier grep figures
  also rank whole files. Its original private harness and tie breaks are
  unavailable, so the exact public implementation is specified here.
  [Earlier grep measurements](agentops_okf.md#the-arms)
- **Chance.** Five random distinct documents occupy five of the roughly 27
  sessions in an average isolated conversation. The chance of finding at
  least one of `g` gold sessions among `n` candidates is
  `1 − choose(n−g, 5) / choose(n, 5)`. Averaging this over the 1,535
  scored questions yields **23.72%** R@5 in the isolated shape and **2.52%**
  pooled. Multi-session evidence increases the chance of a hit.

R@5 and R@10 are the percentage of answerable questions with at least one
gold session among the first five or ten distinct returned paths. MRR@10
averages the reciprocal rank of the first gold session, assigning zero after
rank ten or for a miss. A multi-hop question counts as a hit on its first
relevant session even when another session is also needed to answer it.
For category 5 the report counts queries returning anything.

## Published Basic Memory reference

On its **full 1,986-query corrected-key replay**, Basic Memory reports
R@5 of **0.823** and MRR of **0.718** after its FTS change. Before the
change the same replay produced 0.745 and 0.618. The table does not publish
R@10 or an MRR cutoff. It explicitly reports an adversarial-category change.
On its **q300** subset it publishes R@5 **0.774**, R@10 **0.875**, and MRR
**0.697**. These are the authors' numbers on their own index and denominators.
Our full-set positives exclude adversarial and uncited questions, and our
MRR is truncated at 10, so a difference cannot be attributed to an engine
alone. Only the published protocol and measurements were consulted.
[Basic Memory full replay, read 2026-12-05](https://github.com/basicmachines-co/basic-memory-benchmarks/blob/39ed796952c12ef8b4dc550b9f5c0e3c782144e6/benchmarks/results/matrix-v1.2-summary.md)
· [Basic Memory q300, read 2026-12-05](https://github.com/basicmachines-co/basic-memory-benchmarks/blob/39ed796952c12ef8b4dc550b9f5c0e3c782144e6/benchmarks/results/matrix-v2-summary.md)

## Reproduce

Use Linux, Git, Docker, curl, Bash, Python 3.11+ and the Go toolchain in
`go.mod`. From a clone, one command verifies and converts the public ZIP and
the audit records into all question sets and both corpus shapes.

```bash
python3 scripts/locomo.py prepare --out .local/locomo-data
```

The original ZIP SHA-256 is
`2920f553369e78ba1180ee5f37b3cc4ed6a4b77cc7819a4487e37e5e28d7da9e`.
The converter also checks the extracted JSON and audit JSON.
For the vector arms, start the embedding endpoint on loopback.

```bash
docker run -d --rm --name locomo-ollama -p 127.0.0.1:11434:11434 ollama/ollama:0.40.21
docker exec locomo-ollama ollama pull all-minilm:22m
export CAPSA_EMBEDDINGS_BASE_URL=http://127.0.0.1:11434/v1
export CAPSA_EMBEDDINGS_MODEL=all-minilm:22m CAPSA_EMBEDDINGS_DIM=384
```

For the reranked arm, run the optional local cross-encoder in another
terminal. Its dependencies are separate from the standard-library converter.

```bash
python3 -m venv .local/locomo-venv
.local/locomo-venv/bin/pip install numpy==2.2.6 tokenizers==0.22.1 onnxruntime==1.23.2
.local/locomo-venv/bin/python scripts/locomo_ranker.py --cache .local/locomo-model
```

From the first terminal, run the eight configurations. Each output directory
must be new. Each product invocation records its raw ranked paths and report.
The launcher calls `capsa eval score` on the joined paths both for the whole
question set and for each answerable category. The category-5 file contains
the number of negatives that got results.

```bash
export CAPSA_RERANK_BASE_URL=http://127.0.0.1:8799
export CAPSA_RERANK_MODEL=Xenova/ms-marco-TinyBERT-L-2-v2
for shape in groups pooled; do
  for arm in grep fts vector rerank; do
    bash scripts/locomo-run.sh "$shape" "$arm" .local/locomo-data ".local/locomo-results/$shape-$arm"
  done
done
docker stop locomo-ollama
```
