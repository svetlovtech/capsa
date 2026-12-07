"""Score chance and the capsa LoCoMo literal-grep rule over prepared groups."""

import argparse
import json
from math import comb, fsum
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from types import SimpleNamespace


def measure(repo, prepared):
    sys.path.insert(0, str(repo / "scripts"))
    from locomo import grep
    sys.path.insert(0, str(repo / "docs" / "eval"))
    from recompute_agentops import rank

    ranks, chance5 = [], []
    negatives = 0
    negative_returns = 0
    groups = list(sorted((prepared / "groups").iterdir()))
    with TemporaryDirectory() as scratch:
        raw = Path(scratch) / "grep.json"
        for group in groups:
            corpus, questions = group / "corpus", group / "questions.json"
            grep(SimpleNamespace(corpus=corpus, questions=questions, out=raw))
            answers = json.loads(raw.read_bytes())["raw"]
            n = sum(1 for _ in corpus.rglob("*.md"))
            k = min(n, 5)
            for question in json.loads(questions.read_bytes()):
                hits = answers[question["id"]]["paths"]
                gold = {item.split("/", 1)[1].removesuffix(".md") for item in question["gold"]}
                if not gold:
                    negatives += 1
                    negative_returns += bool(hits)
                    continue
                ranks.append(rank(hits, gold))
                chance5.append(1 - comb(n - len(gold), k) / comb(n, k))
    count = len(ranks)
    return {
        "groups": len(groups), "answerable": count, "negatives": negatives,
        "random_top5": fsum(chance5) / count,
        "literal_grep": {
            "R@5": sum(0 < r <= 5 for r in ranks) / count,
            "R@10": sum(0 < r <= 10 for r in ranks) / count,
            "MRR@10": fsum(1 / r for r in ranks if 0 < r <= 10) / count,
            "negative_returns": negative_returns,
        },
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", type=Path, required=True)
    parser.add_argument("--prepared", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    result = json.dumps(measure(args.repo, args.prepared), indent=2) + "\n"
    args.out.write_text(result, encoding="utf-8")
    print(result, end="")
