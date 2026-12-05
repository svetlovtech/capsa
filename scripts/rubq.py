"""Prepare RuBQ 2.0 and measure paragraph retrieval through capsa. Python 3.11+."""

import argparse
from collections import Counter
import hashlib
import json
from math import comb, fsum
import os
from pathlib import Path
import shutil
import tempfile
from urllib.request import urlopen

from eval_runtime import ROOT, helix, run


# Authors' JSON release, read 2026-12-05. The paragraph IDs are the same
# identifiers used by the Hugging Face paragraph dataset.
REVISION = "fade3eae6a4807c35b19cfce20dfa805fc8c0cdf"
BASE = f"https://raw.githubusercontent.com/vladislavneon/RuBQ/{REVISION}/RuBQ_2.0"
SOURCES = {
    "dev": ("6cd20dcfad3404736691c5dcee271d19f579b6c5755a1aad4c4de644bc9dfd05", 580),
    "test": ("63d9e32a1bdefb2de713a9ccf3a0f9f0a4a48f2fdddd35b3908d6846b63dc85b", 2330),
    "paragraphs": ("f91c2fd1d688b1d9f0f89f33c61d678c834e4e52ed9e1324bb76477374c5a6ab", 56952),
}
ARMS = ("fts", "fts-norm", "vector", "rerank")


def load_release(part, cache):
    filename = f"RuBQ_2.0_{part}.json"
    target = cache / filename
    checksum, count = SOURCES[part]
    with tempfile.TemporaryDirectory(dir=cache) as tmp:
        source = target
        if not target.exists():
            source = Path(tmp) / filename
            with urlopen(f"{BASE}/{filename}", timeout=120) as response, source.open("wb") as dest:
                shutil.copyfileobj(response, dest)
        with source.open("rb") as stream:
            if hashlib.file_digest(stream, "sha256").hexdigest() != checksum:
                raise ValueError(f"{filename}: SHA-256 mismatch")
        rows = json.loads(source.read_bytes())
        if len(rows) != count or len({r["uid"] for r in rows}) != count:
            raise ValueError(f"{filename}: unexpected number of rows or duplicate IDs")
        if source != target:
            source.replace(target)
        return rows


def write_json(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False, indent=2) + "\n",
                    encoding="utf-8", newline="\n")


def random_baseline(questions, total):
    # Uniform sampling without replacement. Score the first relevant result,
    # using the same any-gold hit definition as capsa eval.
    def miss(gold, k):
        return comb(total - gold, k) / comb(total, k)

    sizes = [len(q["gold"]) for q in questions]
    return {
        "R@5": fsum(1 - miss(n, 5) for n in sizes) / len(sizes),
        "R@10": fsum(1 - miss(n, 10) for n in sizes) / len(sizes),
        "MRR@10": fsum((miss(n, k - 1) - miss(n, k)) / k
                       for n in sizes for k in range(1, 11)) / len(sizes),
    }


def prepare(cache, target):
    target = target.resolve()
    if target.exists():
        raise FileExistsError("choose a new prepared directory")
    target.parent.mkdir(parents=True, exist_ok=True)
    cache.mkdir(parents=True, exist_ok=True)
    rows = load_release("paragraphs", cache)
    paths = {row["uid"]: f"p-{row['uid']:05d}" for row in rows}
    questions = []
    splits = {}
    for split in ("dev", "test"):
        counts = Counter()
        for row in load_release(split, cache):
            counts["source_questions"] += 1
            # The release supplies answer-bearing paragraph UIDs. Use those
            # labels directly; all_related also includes non-answer passages.
            refs = set(row["paragraphs_uids"]["with_answer"])
            gold = sorted(f"rubq/{paths[uid]}.md" for uid in refs if uid in paths)
            counts["missing_paragraph_ids"] += len(refs - paths.keys())
            if not gold:
                counts["excluded_without_gold"] += 1
                continue
            counts["included"] += 1
            questions.append(dict(id=f"{split}-{row['uid']}", question=row["question_text"],
                                  category="+".join(sorted(set(row["tags"]))), gold=gold))
        splits[split] = dict(counts)

    manifest = {"source_revision": REVISION, "paragraphs": len(rows),
                "pages": len({row["ru_wiki_pageid"] for row in rows}),
                "splits": splits, "random": random_baseline(questions, len(rows))}
    with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
        staging = Path(tmp) / "rubq"
        corpus = staging / "corpus"
        corpus.mkdir(parents=True)
        for row in rows:
            uid, page = row["uid"], row["ru_wiki_pageid"]
            # There is no title in the released paragraph records.
            title = f"Wikipedia page {page}, paragraph {uid}"
            content = f"---\ntype: Article\ntitle: {title}\n---\n\n{row['text'].strip()}\n"
            (corpus / f"{paths[uid]}.md").write_text(content, encoding="utf-8", newline="\n")
        write_json(staging / "questions.json", questions)
        write_json(staging / "manifest.json", manifest)
        staging.rename(target)
    return manifest


def measure(args):
    env = dict(os.environ)
    env.update(CAPSA_FTS_NORM="1" if args.arm == "fts-norm" else "0",
               CAPSA_EMBEDDINGS_FALLBACK_URL="")
    mode = "fts" if args.arm.startswith("fts") else "vector"
    reranker = "none"
    if mode == "vector":
        for key in ("CAPSA_EMBEDDINGS_BASE_URL", "CAPSA_EMBEDDINGS_MODEL", "CAPSA_EMBEDDINGS_DIM"):
            if not env.get(key):
                raise ValueError(f"set {key} for the {args.arm} arm")
    else:
        env["CAPSA_EMBEDDINGS_BASE_URL"] = ""
    if args.arm == "rerank":
        if not env.get("CAPSA_RERANK_BASE_URL") or not env.get("CAPSA_RERANK_MODEL"):
            raise ValueError("set CAPSA_RERANK_BASE_URL and CAPSA_RERANK_MODEL for the rerank arm")
        reranker = env["CAPSA_RERANK_MODEL"]
    else:
        env["CAPSA_RERANK_BASE_URL"] = ""

    prepared = args.prepared.resolve()
    manifest = json.loads((prepared / "manifest.json").read_bytes())
    questions = sum(split["included"] for split in manifest["splits"].values())
    output = args.out.resolve()
    output.mkdir(parents=True)
    with tempfile.TemporaryDirectory() as tmp:
        binary = args.binary
        if binary is None:
            binary = Path(tmp) / ("capsa.exe" if os.name == "nt" else "capsa")
            run("go", "build", "-o", binary, "./cmd/capsa")
        env["ENV_FILE"] = str(Path(tmp) / "no.env")
        with helix() as (url, digest, flush):
            env["CAPSA_HELIX_URL"] = url
            result = json.loads(run(binary, "eval", "run", "--corpus", prepared / "corpus",
                                    "--questions", prepared / "questions.json", "--slug", "rubq",
                                    "--mode", mode, "--rerank", reranker, "--wrap=false", env=env))
    expected_mode = "vector+rerank" if args.arm == "rerank" else mode
    if (result["import"]["created"] != manifest["paragraphs"]
            or result["corpus"]["concepts"] != manifest["paragraphs"]
            or result["arm"]["modes"] != {expected_mode: questions}
            or result["answerable"] != questions or not result["binary"]["commit"]):
        raise RuntimeError(f"expected {manifest['paragraphs']} imported paragraphs and {questions} "
                           f"{expected_mode} answers, got {result['import']['created']} created, "
                           f"{result['corpus']['concepts']} stored and {result['arm']['modes']}")
    if mode == "vector" and (result["import"]["failed"] or result["corpus"]["pending_chunks"]):
        raise RuntimeError("the vector index has pending or failed chunks")
    summary = {
        "arm": args.arm, "at": result["at"], "commit": result["binary"]["commit"],
        "helix_image": digest, "helix_wal_flush_ms": flush, "questions": questions,
        "paragraphs": manifest["paragraphs"],
        "chunks": result["import"]["pending_chunks"], "metrics": result["metrics"],
        "random": manifest["random"], "fts_normalisation": args.arm == "fts-norm",
        "embedding_model": env.get("CAPSA_EMBEDDINGS_MODEL") if mode == "vector" else None,
        "dimensions": int(env["CAPSA_EMBEDDINGS_DIM"]) if mode == "vector" else None,
        "embedding_recipe": result["arm"]["configuration"].get("CAPSA_EMBEDDINGS_RECIPE"),
        "reranker": reranker,
    }
    write_json(output / "summary.json", summary)
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    convert = commands.add_parser("prepare", help="download and verify the release and write the corpus")
    convert.add_argument("--cache", type=Path, default=ROOT / ".local" / "rubq-cache")
    convert.add_argument("--out", type=Path, required=True)
    benchmark = commands.add_parser("run", help="measure one arm against a fresh Docker graph")
    benchmark.add_argument("--prepared", type=Path, required=True)
    benchmark.add_argument("--arm", choices=ARMS, required=True)
    benchmark.add_argument("--out", type=Path, required=True)
    benchmark.add_argument("--binary", type=lambda p: Path(p).resolve())
    args = parser.parse_args()
    result = prepare(args.cache, args.out) if args.command == "prepare" else measure(args)
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
