"""Prepare BEIR's test splits and score capsa's raw document ranking. Python 3.11+."""

import argparse
import csv
import hashlib
import io
import json
import math
import re
import shutil
import tempfile
from pathlib import Path
from urllib.request import urlopen
from zipfile import ZipFile


# BEIR's original benchmark archives, verified against the authors' MD5 list
# on 2026-12-05: https://github.com/beir-cellar/beir#beers-available-datasets
# These releases have no version tags. Pin the downloaded bytes by SHA-256.
BASE = "https://public.ukp.informatik.tu-darmstadt.de/thakur/BEIR/datasets"
DATASETS = {
    "nfcorpus": ("efe5be03f8c5b86a5870102d0599d227c8c6e2484328e68c6522560385671b0b", 3633, 323),
    "scifact": ("536e14446a0ba56ed1398ab1055f39fe852686ecad24a6306c80c490fa8e0165", 5183, 300),
}


def archive_for(name, cache):
    cache.mkdir(parents=True, exist_ok=True)
    target = cache / f"{name}.zip"
    expected = DATASETS[name][0]
    with tempfile.TemporaryDirectory(dir=cache) as tmp:
        source = target
        if not target.exists():
            source = Path(tmp) / target.name
            with urlopen(f"{BASE}/{name}.zip", timeout=120) as response, source.open("wb") as dest:
                shutil.copyfileobj(response, dest)
        with source.open("rb") as data:
            if hashlib.file_digest(data, "sha256").hexdigest() != expected:
                raise ValueError(f"{name}: archive differs from the pinned SHA-256")
        if source != target:
            source.replace(target)
    return target


def records(archive, member):
    with archive.open(member) as stream:
        for line in stream:
            yield json.loads(line)


def prepare(name, cache, output, *, announce=True):
    output.mkdir(parents=True, exist_ok=True)
    target = output / name
    if target.exists():
        raise ValueError(f"{target} already exists. Choose a fresh output directory.")
    with ZipFile(archive_for(name, cache)) as archive, tempfile.TemporaryDirectory(dir=output) as tmp:
        dataset = Path(tmp) / name
        corpus = dataset / "corpus"
        corpus.mkdir(parents=True)
        paths = {}
        for row in records(archive, f"{name}/corpus.jsonl"):
            doc_id = row["_id"]
            if not re.fullmatch(r"[A-Za-z0-9-]+", doc_id) or doc_id in paths:
                raise ValueError(f"{name}: invalid or duplicate document ID")
            path = f"doc-{doc_id.lower()}"
            with (corpus / f"{path}.md").open("x", encoding="utf-8", newline="\n") as md:
                title = row["title"].strip()
                if title:
                    md.write(f"# {title}\n\n")
                md.write(row["text"].strip() + "\n")
            paths[doc_id] = path

        judgments = {}
        with archive.open(f"{name}/qrels/test.tsv") as stream:
            for row in csv.DictReader(io.TextIOWrapper(stream, encoding="utf-8"), delimiter="\t"):
                doc = paths[row["corpus-id"]]
                by_doc = judgments.setdefault(row["query-id"], {})
                if doc in by_doc:
                    raise ValueError(f"{name}: duplicate test judgment")
                by_doc[doc] = int(row["score"])
        questions = []
        for q in records(archive, f"{name}/queries.jsonl"):
            qid = q["_id"]
            if qid in judgments:
                gold = sorted(f"{name}/{doc}.md" for doc, grade in judgments[qid].items() if grade > 0)
                questions.append(dict(id=qid, question=q["text"], category="beir", gold=gold))
        _, docs, queries = DATASETS[name]
        if (len(paths), len(questions)) != (docs, queries) or {q["id"] for q in questions} != judgments.keys():
            raise ValueError(f"{name}: unexpected corpus size or test query IDs")
        for file, data in [("questions.json", questions), ("qrels.json", judgments)]:
            (dataset / file).write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n",
                                        encoding="utf-8", newline="\n")
        dataset.rename(target)
        if announce:
            print(f"{name}: {docs} documents, {queries} test queries")


def dcg(grades):
    # trec_eval ndcg_cut uses the relevance grade itself as the gain.
    return sum(grade / math.log2(rank + 1) for rank, grade in enumerate(grades[:10], start=1))


def score(dataset, raw_path, mode):
    judgments = json.loads((dataset / "qrels.json").read_text(encoding="utf-8"))
    raw = json.loads(raw_path.read_text(encoding="utf-8"))["raw"]
    if judgments.keys() != raw.keys():
        raise ValueError("The answer IDs differ from the test split")
    values = []
    for qid, by_doc in judgments.items():
        answer = raw[qid]
        if answer.get("mode") != mode:
            raise ValueError(f"{qid}: expected a {mode} answer, got {answer.get('mode')}")
        paths = list(dict.fromkeys(answer.get("paths") or []))
        ideal = dcg(sorted(by_doc.values(), reverse=True))
        values.append(dcg([by_doc.get(doc, 0) for doc in paths[:10]]) / ideal if ideal else 0.0)
    return {"queries": len(raw), "mode": mode, "nDCG@10": round(sum(values) / len(values), 5)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    build = commands.add_parser("prepare", help="write one markdown file per document and the test question sets")
    build.add_argument("--out", type=Path, required=True)
    build.add_argument("--cache", type=Path, help="reuse verified archives; default: OUT/archives")
    build.add_argument("--dataset", choices=DATASETS, help="default: both datasets")
    calc = commands.add_parser("score", help="compute graded nDCG@10 over capsa eval run --raw output")
    calc.add_argument("--dataset-dir", type=Path, required=True)
    calc.add_argument("--raw", type=Path, required=True)
    calc.add_argument("--mode", choices=("fts", "vector"), required=True)
    args = parser.parse_args()
    if args.command == "prepare":
        for name in ([args.dataset] if args.dataset else DATASETS):
            prepare(name, args.cache or args.out / "archives", args.out)
    else:
        print(json.dumps(score(args.dataset_dir, args.raw, args.mode)))


if __name__ == "__main__":
    main()
