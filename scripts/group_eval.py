"""Run capsa against each group's own isolated graph and score the dated rankings."""
import argparse
from collections import defaultdict
import json
from math import comb
import os
from pathlib import Path
import tempfile
import time

from eval_runtime import helix, run


def score_group(questions, dates, raw):
    rows = {}
    if {q["id"] for q in questions} != raw.keys() or len(questions) != len(raw):
        raise ValueError("incomplete or duplicate question coverage")
    sessions = dates["sessions"]
    for q in questions:
        qid = q["id"]
        cutoff = dates["questions"][qid]
        future = {p for p, d in sessions.items() if cutoff and d and d > cutoff}
        gold = {p.split("/", 1)[1].removesuffix(".md") for p in q["gold"]}
        paths = list(dict.fromkeys(raw[qid]["paths"]))
        if (gold | set(paths)) - sessions.keys():
            raise ValueError(f"foreign or unknown session in {qid}")
        def rank(order):
            return next((i for i, p in enumerate(order, 1) if p in gold), 0)
        n, g = len(sessions), len(gold)
        k = min(n, 5)
        rows[qid] = dict(category=q["category"], sessions=n, gold=g, future=len(future),
                         future_gold=len(gold & future), rank=rank(paths),
                         date_rank=rank(p for p in paths if p not in future),
                         returned=bool(paths), random5=1 - comb(n - g, k) / comb(n, k))
    return rows


def aggregate(rows):
    categories = defaultdict(list)
    for row in rows:
        categories["all"].append(row)
        categories[row["category"]].append(row)
    result = {}
    for name, group in categories.items():
        pos = [r for r in group if r["gold"]]
        n = len(pos)
        result[name] = dict(questions=len(group), answerable=n, future=sum(r["future"] for r in group),
                            future_gold=sum(r["future_gold"] for r in group),
                            sessions=sum(r["sessions"] for r in group))
        if n:
            result[name].update(r5=sum(0 < r["rank"] <= 5 for r in pos) / n,
                                r10=sum(0 < r["rank"] <= 10 for r in pos) / n,
                                mrr10=sum(1/r["rank"] for r in pos if 0 < r["rank"] <= 10) / n,
                                date_r5=sum(0 < r["date_rank"] <= 5 for r in pos) / n,
                                random5=sum(r["random5"] for r in pos) / n)
    return result


def measure(args):
    prepared, output = args.prepared.resolve(), args.out.resolve()
    output.mkdir(parents=True)
    env = dict(os.environ, CAPSA_EMBEDDINGS_FALLBACK_URL="", CAPSA_FTS_NORM="0")
    mode = "fts" if args.arm == "fts" else "vector"
    reranker = env["CAPSA_RERANK_MODEL"] if args.arm == "rerank" else "none"
    if reranker == "none":
        env["CAPSA_RERANK_BASE_URL"] = ""
    if mode == "fts":
        env["CAPSA_EMBEDDINGS_BASE_URL"] = ""
    rows = {}
    start = time.monotonic()
    groups = sorted((prepared / "groups").iterdir())
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / ("capsa.exe" if os.name == "nt" else "capsa")
        env["ENV_FILE"] = str(Path(tmp) / "empty.env")
        run("go", "build", "-o", binary, "./cmd/capsa")
        for i, group in enumerate(groups, 1):
            print(f"{i}/{len(groups)} {group.name}", flush=True)
            questions = json.loads((group / "questions.json").read_bytes())
            dates = json.loads((group / "dates.json").read_bytes())
            raw = Path(tmp) / "raw.json"
            with helix() as (url, digest, flush):
                env["CAPSA_HELIX_URL"] = url
                result = json.loads(run(binary, "eval", "run", "--corpus", group / "corpus",
                                        "--questions", group / "questions.json", "--slug", "corpus",
                                        "--mode", mode, "--rerank", reranker, "--limit", "50",
                                        "--wrap=false", "--raw", raw, env=env))
            wanted = "vector+rerank" if args.arm == "rerank" else mode
            n = len(dates["sessions"])
            if (result["arm"]["modes"] != {wanted: len(questions)}
                    or result["import"]["created"] != n or result["corpus"]["concepts"] != n
                    or mode == "vector" and (result["import"]["failed"] or result["corpus"]["pending_chunks"])):
                raise ValueError(f"incomplete index or unexpected retrieval mode for {group.name}")
            batch = score_group(questions, dates, json.loads(raw.read_bytes())["raw"])
            if rows.keys() & batch.keys():
                raise ValueError("duplicate question across groups")
            rows.update(batch)
        if not rows:
            raise ValueError("no questions measured")
    report = dict(arm=args.arm, commit=result["binary"]["commit"], at=result["at"], helix=digest,
                  flush_ms=flush, model=env.get("CAPSA_EMBEDDINGS_MODEL") if mode == "vector" else None,
                  dimensions=env.get("CAPSA_EMBEDDINGS_DIM") if mode == "vector" else None,
                  reranker=reranker, seconds=round(time.monotonic()-start),
                  metrics=aggregate(rows.values()), questions=rows)
    (output / "summary.json").write_text(json.dumps(report, indent=2)+"\n", encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--prepared", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--arm", choices=["fts", "vector", "rerank"], required=True)
    measure(parser.parse_args())
