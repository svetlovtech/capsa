# The waiting episodes found by words: `memory_inbox(q:)` on real episodes

Measured 2026-12-06 on the branch `feat/inbox-by-words`, from the binary built
from it: HelixDB v0.0.21 in memory on the box, capsa with **no embeddings
provider** on the server (the words' arm embeds nothing and reads no vector).
This is the measurement [mcp.md](../mcp.md) §6b quotes; the argument stays
opt-in — a default moves by the owner's word.

**Corpus — private, and not in the tree.** The notes a consolidation stand
wrote from one conversation of the LoCoMo corpus ([locomo.md](locomo.md): the
corpus `scripts/locomo.py prepare` writes): its 29 sessions, each written as
one episode by `memory_remember` — **29 episodes, 87,494 B** (3,017 B on
average, 16 KiB at the most). **Questions: 40 of the conversation's 199
answerable ones**, drawn with seed 42 over those of at most 200 characters (all
199 are) and sorted by id; 9 of the 40 name more than one gold session, and the
40 cover 27 of the 29. A question is answered at the rank where an episode of
one of its gold sessions stands. The conversation's **61 questions that nothing
answers** were asked too.

**The two arms, the same episodes.**

- **The words — through the product.** `memory_inbox(bundle, q)` over `/mcp`,
  `q` the question as written, the defaults (`limit` 50, a page of 24 KiB).
  BM25 on the engine's own index over the episode's text; the rank is the page's
  order, best first.
- **The vector — made for the measurement alone, stored nowhere.** The backlog
  vector capsa makes of a waiting episode (its text as a document), here
  `Qwen/Qwen3-Embedding-8B`, 1,024 wide, through OpenRouter — the eval steps'
  provider — and the question as capsa sends a query, the Qwen instruction
  before it. The rank is the cosine's order over the same 29 episodes. The
  embeddings cost under 0.01 USD.

## Results

| arm | R@1 | R@5 | R@10 | MRR@10 |
|---|---:|---:|---:|---:|
| the words — `memory_inbox(q:)` | 60.0 | **80.0** | 95.0 | 0.698 |
| a vector over the same episodes | 50.0 | 72.5 | 92.5 | 0.598 |

32 of 40 against 29. Paired R@5: both arms 25, the words alone 7, the vector
alone 4, neither 4. By LoCoMo category, hits of 5: multi-hop 5 of 9 against 8
of 9; temporal 6 of 8 against 5 of 8; single-hop 21 of 23 against 16 of 23
(the draw has no open-domain question).

**Three things to read it with.** One conversation, 29 episodes: a question is
2.5 points of R@5, and the three questions between the arms are not a
significance — what the run shows is that the words are not behind the vector
on this queue. The page is 24 KiB: every answer carried 7 to 9 of the 29
episodes and said `truncated`, so R@5 is inside the page on every call and
R@10 is the page's, not the ranking's. And the words are one installation's
index: this graph held the one bundle.

**No floor.** Each of the 61 questions nothing answers got a page too, of at
least 7 episodes: the best hit's score had a median of 8.432 against 8.288 for
the answerable questions', and 31 of the 61 scored at or above the answerable
median. `score` orders a page; it does not say whether anything waits for the
question — that is the agent's to read, as on every listing here. (The vector's
best cosine: 0.540 against 0.565; 23 of 61.)

**A call.** 23.7 ms p50, 37.2 ms p95 over `/mcp`, in memory on the box with
another step's work on it; the page's `episodes` are 23,085 B at the median.
