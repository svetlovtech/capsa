#!/usr/bin/env python3
"""Prepare the audited LoCoMo sessions and score a retrieval arm (Python 3.11+)."""
import argparse
from collections import Counter
from hashlib import sha256
import json
from pathlib import Path
import re
import subprocess
import tempfile
from urllib.request import urlopen
from zipfile import ZipFile

REV = "3eb6f2c585f5e1699204e3c3bdf7adc5c28cb376"
ZIP_URL = f"https://codeload.github.com/snap-research/locomo/zip/{REV}"
ZIP_SHA = "2920f553369e78ba1180ee5f37b3cc4ed6a4b77cc7819a4487e37e5e28d7da9e"
DATA_SHA = "79fa87e90f04081343b8c8debecb80a9a6842b76a7aa537dc9fdf651ea698ff4"
AUDIT_URL = ("https://raw.githubusercontent.com/dial481/locomo-audit/"
             "35ec91f846612e4b312857f7b46ef283a50571ec/errors.json")
AUDIT_SHA = "f298ef46263fada20688a1d672be37d4f488c6da3b19343eea55ae5c1b5fe55e"


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def read_json(path):
    return json.loads(path.read_bytes())


def fetch(path, url, expected):
    if not path.exists():
        with urlopen(url, timeout=120) as response:
            data = response.read()
        if sha256(data).hexdigest() != expected:
            raise ValueError(f"download checksum mismatch: {url}")
        with tempfile.TemporaryDirectory(dir=path.parent) as tmp:
            downloaded = Path(tmp) / path.name
            downloaded.write_bytes(data)
            downloaded.replace(path)
    if sha256(path.read_bytes()).hexdigest() != expected:
        raise ValueError(f"cache checksum mismatch: {path.name}")


def write_sessions(out, sample):
    cid, conversation = sample["sample_id"], sample["conversation"]
    by_turn = {}
    for key, turns in conversation.items():
        match = re.fullmatch(r"session_(\d+)", key)
        if not match:
            continue
        num = int(match[1])
        date = conversation[key + "_date_time"]
        title = f"{conversation['speaker_a']} and {conversation['speaker_b']} — {date}"
        path = f"{cid}/session-{num:02d}"
        lines = ["---", "type: Session", "title: " + json.dumps(title, ensure_ascii=False),
                 "description: " + json.dumps(f"Conversation on {date}."),
                 "x-locomo-date: " + json.dumps(date), "---", "", "# " + title, ""]
        for turn in turns:
            ident = turn["dia_id"]
            if ident in by_turn:
                raise ValueError(f"{cid}: duplicate turn {ident}")
            by_turn[ident] = path
            lines += [f"{turn['speaker']}: {turn['text']}", ""]
            if turn.get("blip_caption"):
                lines += ["Image caption: " + turn["blip_caption"], ""]
        for shape in (out / "groups" / cid, out / "pooled"):
            dest = shape / "corpus" / (path + ".md")
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_text("\n".join(lines), encoding="utf-8", newline="\n")
    return by_turn


def make_questions(sample, index, by_turn, corrections, excluded):
    questions = []
    for n, row in enumerate(sample["qa"]):
        qid = f"locomo_{index}_qa{n}"
        cited = row["evidence"]
        if (fix := corrections.pop(qid, None)) is not None:
            if fix["question"] != row["question"] or fix["category"] != row["category"]:
                raise ValueError(f"{qid}: dataset and audit disagree")
            cited = fix["correct_evidence"]
        # Some original array elements contain several space-delimited turn IDs.
        # One annotation contains a surplus colon (D:11:26); require a real turn.
        turns = [("D11:26" if word == "D:11:26" else word) for item in cited for word in item.split()]
        if row["category"] == 5:
            gold = []
        elif not turns:
            excluded.append(qid)
            continue
        else:
            gold = sorted({f"locomo/{by_turn[turn]}.md" for turn in turns})
        questions.append(dict(id=qid, question=row["question"], category=str(row["category"]), gold=gold))
    return questions


def prepare(args):
    cache = args.cache
    cache.mkdir(parents=True, exist_ok=True)
    fetch(cache / "locomo.zip", ZIP_URL, ZIP_SHA)
    fetch(cache / "audit.json", AUDIT_URL, AUDIT_SHA)
    with ZipFile(cache / "locomo.zip") as archive:
        raw = archive.read(f"locomo-{REV}/data/locomo10.json")
    if sha256(raw).hexdigest() != DATA_SHA:
        raise ValueError("unexpected dataset inside the archive")
    audit = read_json(cache / "audit.json")
    fixes = {f["question_id"]: f for f in audit}
    if len(fixes) != len(audit):
        raise ValueError("duplicate audit entry")
    all_questions, excluded, counts = [], [], {}
    target = args.out.resolve()
    if target.exists():
        raise FileExistsError(f"choose a new output directory: {target}")
    target.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
        out = Path(tmp) / "prepared"
        for index, sample in enumerate(json.loads(raw)):
            cid = sample["sample_id"]
            if not re.fullmatch(r"conv-\d+", cid) or cid in counts:
                raise ValueError("invalid conversation ID")
            by_turn = write_sessions(out, sample)
            qs = make_questions(sample, index, by_turn, fixes, excluded)
            counts[cid] = len(set(by_turn.values()))
            write_json(out / "groups" / cid / "questions.json", qs)
            all_questions += qs
        if fixes:
            raise ValueError("unmatched audit IDs: " + ", ".join(fixes))
        write_json(out / "pooled/questions.json", all_questions)
        write_json(out / "manifest.json", dict(sessions=counts, corrections=len(audit),
                   excluded_without_evidence=excluded, categories=Counter(q["category"] for q in all_questions)))
        out.rename(target)
    print((target / "manifest.json").read_text(encoding="utf-8"))


def grep(args):
    """Rank entire files by the number of literal query-term occurrences."""
    docs = {p.relative_to(args.corpus).with_suffix("").as_posix(): p.read_text(encoding="utf-8").casefold()
            for p in sorted(args.corpus.rglob("*.md"))}
    raw = {}
    for q in read_json(args.questions):
        terms = set(re.findall(r"[^\W_]+", q["question"].casefold()))
        counts = {path: sum(text.count(t) for t in terms) for path, text in docs.items()}
        ranked = sorted((k for k in docs if counts[k]), key=lambda k: (-counts[k], k))
        raw[q["id"]] = {"paths": ranked[:50], "mode": "grep"}
    write_json(args.out, {"raw": raw})


def summarize(args):
    qs = read_json(args.prepared / "pooled/questions.json")
    ids = {q["id"] for q in qs}
    raw = {}
    for path in args.inputs:
        batch = read_json(path)["raw"]
        if raw.keys() & batch.keys():
            raise ValueError("repeated question ID across runs")
        raw.update(batch)
    if raw.keys() != ids:
        raise ValueError("incomplete question coverage")
    args.out.mkdir()
    merged = args.out / "raw.json"
    write_json(merged, {"raw": raw})
    for category in ["all"] + sorted({q["category"] for q in qs}):
        subset = qs if category == "all" else [q for q in qs if q["category"] == category]
        if not any(q["gold"] for q in subset):
            write_json(args.out / f"{category}.json", {"negative": len(subset),
                       "negative_returned": sum(bool(raw[q["id"]]["paths"]) for q in subset)})
            continue
        with tempfile.TemporaryDirectory() as tmp:
            questions = Path(tmp) / "questions.json"
            write_json(questions, subset)
            hits = merged
            if category != "all":
                hits = Path(tmp) / "raw.json"
                write_json(hits, {"raw": {q["id"]: raw[q["id"]] for q in subset}})
            result = subprocess.run([args.capsa, "eval", "score", hits, "--questions", questions],
                                    stdout=subprocess.PIPE, check=True)
        write_json(args.out / f"{category}.json", json.loads(result.stdout))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    p = sub.add_parser("prepare")
    p.add_argument("--cache", type=Path, default=Path(".local/locomo-cache"))
    p.add_argument("--out", type=Path, required=True)
    p = sub.add_parser("grep")
    p.add_argument("--corpus", type=Path, required=True)
    p.add_argument("--questions", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    p = sub.add_parser("summarize")
    p.add_argument("--prepared", type=Path, required=True)
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--capsa", default="capsa")
    p.add_argument("inputs", type=Path, nargs="+")
    args = parser.parse_args()
    {"prepare": prepare, "grep": grep, "summarize": summarize}[args.action](args)
