# 041. The front door tells the present: the history of 0.1.0 leaves it, and 1024 is the recommended width of the default model (2026-12-06)

## Context

The README, SECURITY.md, AGENTS.md, CONTRIBUTING.md and the setup skill told how
capsa got where it is: what 0.1.0 sealed, that encryption was removed on
2026-12-03, that PostgreSQL was replaced by HelixDB on 2026-12-05, that `v0.1.0`
was retracted — and that «the engine is at 0.0.x», which was wrong as well: the
engine is 3.9.0 and its image `v0.0.21`. A reader deciding what to put in met
the product's past before its present.

The owner's word of 2026-12-06, 19:50 UTC, on the critique of the front door:
«Я бы хотел чтобы мы убрали эти факты. Сейчас формат более устоявшийся»; and on
the width: «На счет рекомендаций тогда давай добавим что рекомендуем 1024
размерность для pplx embed v2. Кстати надо бы дать ссылку на модель в
репозитории и там где рекомендуем».

## Decision

**The front door tells the present; the history lives in the records.**

- **What went**, from README.md, SECURITY.md, AGENTS.md, CONTRIBUTING.md and the
  setup skill: the two sections «Where encryption went» and «From 0.1.0»; the
  refusal «An installation that cannot carry its own safety» with «0.0.x»; the
  history of lines 1, 2 and 10 of «Security model in ten lines»; the Status
  paragraph's sentences on the retraction and on the store that is gone; every
  sentence that told what 0.1.0 sealed, what it ran on or what replaced it.
- **What stays, said once and plainly** — a reader deciding what to put in must
  not find these out later: capsa stores plaintext and there is no encryption
  setting; the HelixDB server has no authentication of its own, and the recipe
  of its protection; the engine has no backup of its own, and the recipe of a
  copy of the data, with `capsa export`; `go.mod`'s `retract v0.1.0` — it is
  what keeps `go get` from a build whose store is gone. A line of these that
  read as history is rewritten, not cut. Two present facts of «From 0.1.0» kept
  a place: there are no migrations on the graph, and a task's rank travels in
  its file while its notes do not.
- **A reader of 0.1.0 gets one sentence**, at the end of the Status paragraph:
  `0.1.0` is retracted, and a store of it comes over through its files. The
  skill keeps the instruction an agent needs: do not install it.
- **The records keep their words and their dates**: `CHANGELOG.md`, every page
  under `docs/journal/` and `docs/eval/`, `docs/design.md`, `docs/releases.md`.
  So do «on the store before the graph» and its like, where they say which rows
  of a table may stand beside which. A link into the CHANGELOG's past is left as
  it was.

**1024 is the recommended width of the default model**, `pplx-embed-v2` — the
shipped width, `CAPSA_EMBEDDINGS_DIM` unset, and the model's own on its card.
[models.md](../eval/models.md) §7 has the measurement: one run of 2026-12-06
through the product, the arm of 1024 reproducing §2's row to the digit. Paired
by question, 512 loses the first place on seven of 70 and wins none (p = 0.016);
MRR@10 is 0.065 lower at 512, its 95 % interval [−0.110, −0.027]; at R@5 the
loss, two questions net, is inside the noise of 70 questions. What 512 gives is
a search about a fifth faster and a vector half as wide, at the same price a
token. The README's `cheap` row and its paragraph on the model, the skill and
the env template say so in a sentence; the figures stand on the page.

**The model's pages** are linked once on each page that names it as the default,
at the first place: the weights,
[perplexity-ai/pplx-embed-v2-context-0.6b](https://huggingface.co/perplexity-ai/pplx-embed-v2-context-0.6b)
— MIT, 1024 wide, unnormalised int8-quantized vectors compared by cosine — and
the hosted route,
[OpenRouter](https://openrouter.ai/perplexity/pplx-embed-v2-context-0.6b); both
read on 2026-12-06. A third link is added nowhere.

## Consequences

- `cmd/capsa/eval_test.go` holds the README's reason for 1024 against the page's
  paired count.
- The public arms of the width were pending at the hour of this entry: the
  README's «In public» names whose figures 0.411 and 0.767 are —
  `qwen3-embedding-8b`, the default until 2026-12-06 — and `models.md` §6 says
  the same of its `D`, until the default model has rows of its own on the public
  sets.
- `scripts/readme_figures.py` reads seven reports and not `models.md`: fifteen
  figures of «Quality and cost» were carried by none of the seven before this
  entry and are still. The census's list is another change's.

**Added on 2026-12-06, after the merge of #159 — the front door offers one
configuration.** The owner, on the README as it stood: «Кстати оставь только ppxl
embed v2 1024 векторы. Остальные можешь почистить»; asked what may be cleaned,
**the texts of the front door and the host, not the code**; then «Рещультаты других
моделей не удаляй только». So:

- **The recommendation is one** — the shipped values: the default model at 1024
  wide under recipe `v2`, nothing to set — said in one sentence of the README
  («The embedding model»), once. The README, the setup skill and the env template
  no longer offer another model, another width or another recipe as a way to get
  more: the presets table of the README says what each configuration measured and
  no longer what to set.
- **Every measured result stays** — the line-up, the public sets, the presets'
  figures — in `docs/eval/` as they were and where the README quotes them.
- **An installation stored under another model, width or recipe gets one
  sentence**: it opens under the ones it was built with, and `capsa index` makes
  its vectors again; the three settings are named as the way back in, and no
  model is praised beside the default.

The two consequences above are closed since. The default model has its own rows
on the public sets — nDCG@10 0.379 on NFCorpus and 0.755 on SciFact at 1024 wide,
0.369 and 0.756 at 512 — and the width of 1024 is recommended on three corpora
([models.md](../eval/models.md) §6–7). And `scripts/readme_figures.py` reads
`models.md` and journal 040 beside its seven reports, names the figures of «Quality
and cost» that no page of the tree measured, and exits 0.
