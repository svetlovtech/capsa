#!/usr/bin/env python3
"""scripts/recompute_agentops.py — the file-level metrics of `capsa eval` over
hit lists an experiment left behind, so that every arm of one corpus can be
put in one table with the same arithmetic (the definitions, as a document
gives them: docs/benchmark.md, "The method").

A hit is a gold file among the first k distinct files, in answer order; MRR
counts ranks 1 to 10; a question with no gold file (a negative) is left out
of recall and counted only as "returned anything". A hit is the file, never
the chunk — the definitions of the published harness.

The inputs are arguments, never constants: the question set and the hit lists
are private material (they reference private documents) and are not in this
tree. Two shapes are read:

  - a harness hit list: {arm: {question id: [{"File": "<bundle>/<path>.md",
    "Score": ..., ...}, ...]}} — the cross-runner's and the grep harness's;
  - an output of the product's runner (memory_search over /mcp): {"raw":
    {question id: {"paths": ["<path>", ...], "mode": "fts"}}} — a path
    without the bundle and without ".md", as the tool answers.

usage: python3 scripts/recompute_agentops.py QUESTIONS.json HITS.json [HITS.json ...]
"""

import collections
import json
import sys

CATEGORIES = ("exact", "morph", "paraphrase", "xling", "multi", "current")


def files_of(entry):
    """The files of one question's answer, each once, in answer order — and
    whether they are spelled as the tool spells them (no bundle, no .md)."""
    if isinstance(entry, dict) and "paths" in entry:  # the product's runner
        # A file from another bundle takes a place but cannot answer for the corpus.
        other = entry.get("other_bundles", {})
        hit = [(other[str(i)], p) if str(i) in other else p for i, p in enumerate(entry["paths"])]
        bare = True
    else:  # a harness list: whole paths
        hit, bare = [h["File"] for h in entry], False
    seen = []
    for f in hit:
        if f not in seen:
            seen.append(f)
    return seen, bare


def rank(files, gold):
    for i, f in enumerate(files, 1):
        if f in gold:
            return i
    return 0


def recall(m, k):
    return round(100 * sum(1 for r in m.values() if 1 <= r <= k) / len(m), 1)


def main(argv):
    paths = [a for a in argv[1:] if not a.startswith("--")]
    qs = json.load(open(paths[0]))
    gold = {q["id"]: set(q["gold"]) for q in qs if q["gold"]}
    answers = [q["id"] for q in qs if q["gold"]]
    negatives = [q["id"] for q in qs if not q["gold"]]
    of_cat = collections.defaultdict(list)
    for q in qs:
        if q["gold"]:
            of_cat[q["category"]].append(q["id"])
    print(
        "questions %d, answerable %d, negative %d; answerable by category: %s"
        % (
            len(qs),
            len(answers),
            len(negatives),
            ", ".join("%s %d" % (c, len(of_cat[c])) for c in CATEGORIES if of_cat[c]),
        )
    )
    for path in paths[1:]:
        raw = json.load(open(path))
        if "raw" in raw and "rank" in raw:  # the product's runner: one arm
            raw = {"the product, " + path.replace("/", "_")[-40:]: raw["raw"]}
        for arm, per_q in sorted(raw.items()):
            if not set(answers) <= set(per_q):
                continue  # not an arm of this question set
            ranks, returned, bare = {}, 0, None
            for qid in answers:
                files, bare = files_of(per_q[qid])
                want = (
                    {g.split("/", 1)[1].removesuffix(".md") for g in gold[qid]}
                    if bare
                    else gold[qid]
                )
                ranks[qid] = rank(files, want)
            mrr = round(
                sum(1 / r for r in ranks.values() if 1 <= r <= 10) / len(answers), 3
            )
            by_cat = ", ".join(
                "%s %s%%"
                % (c, recall({q: r for q, r in ranks.items() if q in of_cat[c]}, 5))
                for c in CATEGORIES
                if of_cat[c]
            )
            for qid in negatives:
                files, _ = files_of(per_q.get(qid, {"paths": []} if bare else []))
                returned += bool(files)
            print(
                "%-40s R@1 %5.1f  R@3 %5.1f  R@5 %5.1f  R@10 %5.1f  MRR@10 %.3f  negatives returned %d of %d"
                % (
                    arm[:40],
                    recall(ranks, 1),
                    recall(ranks, 3),
                    recall(ranks, 5),
                    recall(ranks, 10),
                    mrr,
                    returned,
                    len(negatives),
                )
            )
            print("%-40s R@5 by category: %s" % ("", by_cat))


if __name__ == "__main__":
    main(sys.argv)
