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
import time
import unicodedata
from http.client import HTTPException, IncompleteRead
from pathlib import Path
from urllib.error import HTTPError, URLError
from urllib.request import urlopen
from zipfile import ZipFile


# BEIR's original benchmark archives, verified against the authors' MD5 list
# on 2026-12-05: https://github.com/beir-cellar/beir#beers-available-datasets
# These releases have no version tags. Pin the downloaded bytes by SHA-256.
BASE = "https://public.ukp.informatik.tu-darmstadt.de/thakur/BEIR/datasets"
DATASETS = {
    "nfcorpus": (
        "efe5be03f8c5b86a5870102d0599d227c8c6e2484328e68c6522560385671b0b",
        3633,
        323,
    ),
    "scifact": (
        "536e14446a0ba56ed1398ab1055f39fe852686ecad24a6306c80c490fa8e0165",
        5183,
        300,
    ),
}
# A prepared bundle is OKF v0.3: its root index.md declares the version, and a document is one concept of
# this type, its text under its title's heading. The name of a set is its bundle's title. A description is
# cut where capsa cuts the one it writes for a document it wraps.
OKF_VERSION = "0.3"
DOCUMENT_TYPE = "Document"
SET_NAMES = {"nfcorpus": "NFCorpus", "scifact": "SciFact"}
DESCRIPTION_CHARS = 200


# A download whose failure one more attempt can change — the archive server answers slowly now and
# then and cuts a read. The cut reaches the caller three ways: a transport error; the HTTP layer's
# own HTTPException (IncompleteRead above all), which derives from Exception and not from OSError;
# and the silent one — a body cut under its Content-Length ends the copy without an error (the
# bounded read answers a short read and then an empty one), so the copy is measured against the
# length the response declared.
# RETRY_DELAYS are the seconds waited before the second and the third attempt.
RETRY_DELAYS = (2, 4)


def archive_for(name, cache):
    cache.mkdir(parents=True, exist_ok=True)
    target = cache / f"{name}.zip"
    expected = DATASETS[name][0]
    with tempfile.TemporaryDirectory(dir=cache) as tmp:
        source = target
        if not target.exists():
            source = Path(tmp) / target.name
            last = None
            attempts = len(RETRY_DELAYS) + 1
            for attempt in range(attempts):
                try:
                    # The file is opened anew every attempt: a copy cut mid-way never reaches the digest.
                    with (
                        urlopen(f"{BASE}/{name}.zip", timeout=120) as response,
                        source.open("wb") as dest,
                    ):
                        # The declared length read before any read: length is the header's value and
                        # the copy's reads spend it, so the remainder after the copy is not what the
                        # server declared.
                        declared = response.length
                        shutil.copyfileobj(response, dest)
                        if declared is not None and dest.tell() < declared:
                            # A body cut under its Content-Length ends the copy silently: the attempt
                            # fails here, as a transport error does, and the next attempt writes a
                            # fresh file. No Content-Length declared — nothing is measured.
                            raise IncompleteRead(dest.tell(), declared)
                    break
                except HTTPError as err:
                    if err.code < 500:
                        raise  # The server's answer for this address: another attempt reads the same.
                    last = err
                except (
                    TimeoutError,
                    ConnectionError,
                    URLError,
                    HTTPException,
                    OSError,
                ) as err:
                    if isinstance(err, URLError) and not isinstance(
                        getattr(err, "reason", None), (OSError, TimeoutError)
                    ):
                        raise  # Not an error of the network: the next attempt raises it the same.
                    last = err
                if attempt + 1 < attempts:
                    time.sleep(RETRY_DELAYS[attempt])
            else:
                raise last  # Every attempt failed; the last error is the answer.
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


def scalar(value):
    """A YAML double-quoted scalar. The printable text stands as it is; a quote, a backslash, a character
    YAML's grammar leaves out (a control character, a noncharacter) and a line separator that would fold are
    written by their code point, so the frontmatter reads back as the one value whatever the document holds."""
    out = ['"']
    for char in value:
        kind = unicodedata.category(char)
        if char in '"\\':
            out.append("\\" + char)
        elif kind[0] == "C" or kind in ("Zl", "Zp"):
            out.append(f"\\u{ord(char):04x}")
        else:
            out.append(char)
    return "".join(out) + '"'


def prose_line(text):
    """The first line of a text that reads as prose — not blank, a heading, a table row or an image — cut to
    DESCRIPTION_CHARS: what a listing shows of a concept."""
    for line in text.split("\n"):
        line = line.strip()
        if line and not line.startswith(("#", "|", "![")):
            return line[:DESCRIPTION_CHARS]
    return ""


def concept(row):
    """One document as an OKF concept, as UTF-8 bytes: the frontmatter (type, title, description) and the text
    under one heading, the title's. A document with no title has no heading and no title; one with no prose
    has no description. The same record gives the same bytes."""
    title = row["title"].strip()
    text = row["text"].strip()
    lines = ["---", f"type: {DOCUMENT_TYPE}"]
    if title:
        lines.append(f"title: {scalar(title)}")
    if description := prose_line(text):
        lines.append(f"description: {scalar(description)}")
    lines += ["---", ""]
    if title:
        lines += [f"# {title}", ""]
    lines += [text, ""]
    return "\n".join(lines).encode("utf-8")


def index(name, concepts):
    """The bundle's root index.md, as UTF-8 bytes: the OKF version it declares (§8.1), the set's name, and one
    entry a concept with its description (§8), in the order of the files. A bracket in an entry's text would
    end its link or start another, so it reads as a parenthesis there."""
    title = SET_NAMES[name]
    lines = [
        "---",
        f'okf_version: "{OKF_VERSION}"',
        f"title: {scalar(title)}",
        "description: "
        + scalar(
            f"BEIR's test split of {title}: every document one OKF concept, "
            "its text under its title."
        ),
        "---",
        "",
        f"# {title}",
        "",
    ]
    for path, concept_title, description in sorted(concepts):
        text = (concept_title or path).replace("[", "(").replace("]", ")")
        entry = f"- [{text}]({path}.md)"
        if description:
            entry += " — " + description.replace("[", "(").replace("]", ")")
        lines.append(entry)
    return ("\n".join(lines) + "\n").encode("utf-8")


def prepare(name, cache, output, *, announce=True):
    output.mkdir(parents=True, exist_ok=True)
    target = output / name
    if target.exists():
        raise ValueError(f"{target} already exists. Choose a fresh output directory.")
    with (
        ZipFile(archive_for(name, cache)) as archive,
        tempfile.TemporaryDirectory(dir=output) as tmp,
    ):
        dataset = Path(tmp) / name
        corpus = dataset / "corpus"
        corpus.mkdir(parents=True)
        paths = {}
        concepts = []
        for row in records(archive, f"{name}/corpus.jsonl"):
            doc_id = row["_id"]
            if not re.fullmatch(r"[A-Za-z0-9-]+", doc_id) or doc_id in paths:
                raise ValueError(f"{name}: invalid or duplicate document ID")
            path = f"doc-{doc_id.lower()}"
            with (corpus / f"{path}.md").open("xb") as md:
                md.write(concept(row))
            paths[doc_id] = path
            concepts.append(
                (path, row["title"].strip(), prose_line(row["text"].strip()))
            )
        (corpus / "index.md").write_bytes(index(name, concepts))

        judgments = {}
        with archive.open(f"{name}/qrels/test.tsv") as stream:
            for row in csv.DictReader(
                io.TextIOWrapper(stream, encoding="utf-8"), delimiter="\t"
            ):
                doc = paths[row["corpus-id"]]
                by_doc = judgments.setdefault(row["query-id"], {})
                if doc in by_doc:
                    raise ValueError(f"{name}: duplicate test judgment")
                by_doc[doc] = int(row["score"])
        questions = []
        for q in records(archive, f"{name}/queries.jsonl"):
            qid = q["_id"]
            if qid in judgments:
                gold = sorted(
                    f"{name}/{doc}.md"
                    for doc, grade in judgments[qid].items()
                    if grade > 0
                )
                questions.append(
                    dict(id=qid, question=q["text"], category="beir", gold=gold)
                )
        _, docs, queries = DATASETS[name]
        if (len(paths), len(questions)) != (docs, queries) or {
            q["id"] for q in questions
        } != judgments.keys():
            raise ValueError(f"{name}: unexpected corpus size or test query IDs")
        for file, data in [("questions.json", questions), ("qrels.json", judgments)]:
            (dataset / file).write_text(
                json.dumps(data, ensure_ascii=False, indent=2) + "\n",
                encoding="utf-8",
                newline="\n",
            )
        dataset.rename(target)
        if announce:
            print(f"{name}: {docs} documents, {queries} test queries")


def dcg(grades):
    # trec_eval ndcg_cut uses the relevance grade itself as the gain.
    return sum(
        grade / math.log2(rank + 1) for rank, grade in enumerate(grades[:10], start=1)
    )


def score(dataset, raw_path, mode):
    judgments = json.loads((dataset / "qrels.json").read_text(encoding="utf-8"))
    raw = json.loads(raw_path.read_text(encoding="utf-8"))["raw"]
    if judgments.keys() != raw.keys():
        raise ValueError("The answer IDs differ from the test split")
    values = []
    for qid, by_doc in judgments.items():
        answer = raw[qid]
        if answer.get("mode") != mode:
            raise ValueError(
                f"{qid}: expected a {mode} answer, got {answer.get('mode')}"
            )
        paths = list(dict.fromkeys(answer.get("paths") or []))
        ideal = dcg(sorted(by_doc.values(), reverse=True))
        values.append(
            dcg([by_doc.get(doc, 0) for doc in paths[:10]]) / ideal if ideal else 0.0
        )
    return {
        "queries": len(raw),
        "mode": mode,
        "nDCG@10": round(sum(values) / len(values), 5),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    build = commands.add_parser(
        "prepare",
        help="write one OKF concept a document, the bundle's index and the test question sets",
    )
    build.add_argument("--out", type=Path, required=True)
    build.add_argument(
        "--cache", type=Path, help="reuse verified archives; default: OUT/archives"
    )
    build.add_argument("--dataset", choices=DATASETS, help="default: both datasets")
    calc = commands.add_parser(
        "score", help="compute graded nDCG@10 over capsa eval run --raw output"
    )
    calc.add_argument("--dataset-dir", type=Path, required=True)
    calc.add_argument("--raw", type=Path, required=True)
    calc.add_argument("--mode", choices=("fts", "vector"), required=True)
    args = parser.parse_args()
    if args.command == "prepare":
        for name in [args.dataset] if args.dataset else DATASETS:
            prepare(name, args.cache or args.out / "archives", args.out)
    else:
        print(json.dumps(score(args.dataset_dir, args.raw, args.mode)))


if __name__ == "__main__":
    main()
