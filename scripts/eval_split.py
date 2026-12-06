#!/usr/bin/env python3
"""Make the dev/holdout split of a public question set: ids only, a fixed seed (Python 3.11+).

    python3 scripts/eval_split.py locomo --prepared DIR [--out FILE] [--seed 42]
    python3 scripts/eval_split.py beir --questions FILE --name nfcorpus|scifact [--out FILE] [--seed 42]

DIR is what `scripts/locomo.py prepare` wrote and FILE what `scripts/public_benchmark.py prepare`
wrote: the makers of a question set are read for the ids they give and are not changed. A file
holds the id of every question of the set once — dev or holdout — and never a question's text
(docs/eval/capsa-eval.md, "The split").
"""

import argparse
from collections import Counter
from hashlib import blake2b
import json
from pathlib import Path
import re

SCHEMA = 1
DEV_SHARE = 0.2
SEED = 42
DEFAULT_OUT = Path("docs/eval/splits")
ID = {
    "locomo": r"locomo_\d+_qa\d+",
    "nfcorpus": r"[A-Za-z0-9-]+",
    "scifact": r"[A-Za-z0-9-]+",
}


def read_questions(path):
    questions = json.loads(path.read_bytes())
    ids = [q["id"] for q in questions]
    if len(set(ids)) != len(ids):
        raise ValueError(f"{path}: a question id twice")
    return questions


def locomo_strata(prepared):
    """Every question of the pooled set with its stratum: the conversation and the category.
    The per-conversation and the pooled measurement ask the same questions, so one split is theirs."""
    pooled = {
        q["id"]: q for q in read_questions(prepared / "pooled" / "questions.json")
    }
    strata = {}
    for path in sorted((prepared / "groups").glob("*/questions.json")):
        cid = path.parent.name
        if not re.fullmatch(r"conv-\d+", cid):
            raise ValueError(f"invalid conversation directory: {cid}")
        for q in read_questions(path):
            if pooled.get(q["id"], {}).get("category") != q["category"]:
                raise ValueError(
                    f"{q['id']}: the conversation's set and the pooled one disagree"
                )
            strata[q["id"]] = (q["category"], cid)
    if pooled.keys() - strata.keys():
        raise ValueError(
            f"{len(pooled.keys() - strata.keys())} pooled questions are in no conversation's set"
        )
    return "locomo", ["category", "conversation"], strata


def beir_strata(path, name):
    return name, ["category"], {q["id"]: (q["category"],) for q in read_questions(path)}


def order_of(ident, seed):
    """A stratum's order: by a hash keyed with the seed. A pseudorandom order that depends on
    the seed and the id alone — no library's shuffle changes it, and another language makes it."""
    return blake2b(f"{seed}:{ident}".encode(), digest_size=16).digest()


def split(name, strata_names, strata, seed=SEED, share=DEV_SHARE):
    """Dev or holdout for every id: within a stratum, the first round(n·share) of its n questions
    in the keyed order are dev and the rest are holdout. Every stratum keeps its proportions."""
    groups = {}
    for ident, stratum in strata.items():
        groups.setdefault(stratum, []).append(ident)
    dev = set()
    for ids in groups.values():
        ids.sort(key=lambda ident: order_of(ident, seed))
        dev.update(ids[: round(len(ids) * share)])
    for ident in strata:
        if not re.fullmatch(ID[name], ident):
            raise ValueError(f"{ident}: not an id of {name}")
    return {
        "schema": SCHEMA,
        "set": name,
        "seed": seed,
        "dev_share": share,
        "strata": strata_names,
        "dev": sorted(dev),
        "holdout": sorted(strata.keys() - dev),
    }


def summary(split, strata):
    """The counts of a split, printed for the operator: aggregates only."""
    lines = [
        f"{split['set']}: seed {split['seed']}, {100 * split['dev_share']:.0f} % dev — "
        f"{len(split['dev'])} dev, {len(split['holdout'])} holdout of {len(strata)} questions"
    ]
    for column in ("dev", "holdout"):
        counted = Counter(strata[ident][0] for ident in split[column])
        lines.append(
            f"  {column} by category: "
            + ", ".join(f"{c}: {n}" for c, n in sorted(counted.items()))
        )
    conversations = sorted({s[1] for s in strata.values() if len(s) > 1})
    if conversations:
        for column in ("dev", "holdout"):
            counted = Counter(strata[ident][1] for ident in split[column])
            lines.append(
                f"  {column} by conversation: "
                + ", ".join(f"{c}: {counted[c]}" for c in conversations)
            )
    return "\n".join(lines)


def write(path, split):
    if path.exists():
        raise FileExistsError(
            f"{path} exists: the split is fixed once committed; choose --out elsewhere"
        )
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(
        json.dumps(split, ensure_ascii=False, indent=1) + "\n",
        encoding="utf-8",
        newline="\n",
    )


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    commands = parser.add_subparsers(dest="command", required=True)
    locomo = commands.add_parser(
        "locomo", help="the audited LoCoMo set: per conversation and pooled, one split"
    )
    locomo.add_argument("--prepared", type=Path, required=True)
    beir = commands.add_parser("beir", help="one BEIR test set")
    beir.add_argument("--questions", type=Path, required=True)
    beir.add_argument("--name", choices=("nfcorpus", "scifact"), required=True)
    for command in (locomo, beir):
        command.add_argument(
            "--out", type=Path, help="default: docs/eval/splits/<the set>.json"
        )
        command.add_argument("--seed", type=int, default=SEED)
    args = parser.parse_args()
    if args.command == "locomo":
        name, strata_names, strata = locomo_strata(args.prepared)
    else:
        name, strata_names, strata = beir_strata(args.questions, args.name)
    made = split(name, strata_names, strata, args.seed)
    write(args.out or DEFAULT_OUT / f"{name}.json", made)
    print(summary(made, strata))


if __name__ == "__main__":
    main()
