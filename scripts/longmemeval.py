"""Prepare LongMemEval-S as isolated, dated session-retrieval groups."""
import argparse
from collections import Counter, defaultdict
from datetime import datetime
from hashlib import file_digest, sha256
import json
import os
from pathlib import Path
import shutil
import tempfile
from urllib.request import urlopen

# Hugging Face release and LFS object verified 2026-12-07.
REVISION = "2ec2a557f339b6c0369619b1ed5793734cc87533"
URL = f"https://huggingface.co/datasets/xiaowu0162/longmemeval/resolve/{REVISION}/longmemeval_s"
DIGEST = "08d8dad4be43ee2049a22ff5674eb86725d0ce5ff434cde2627e5e8e7e117894"


def load(cache):
    cache.mkdir(exist_ok=True, parents=True)
    source = cache / "longmemeval_s"
    if not source.exists():
        with tempfile.NamedTemporaryFile(dir=cache, delete=False) as tmp:
            pending = Path(tmp.name)
        try:
            with urlopen(URL, timeout=180) as response, pending.open("wb") as dest:
                shutil.copyfileobj(response, dest)
            with pending.open("rb") as data:
                if file_digest(data, "sha256").hexdigest() != DIGEST:
                    raise ValueError("LongMemEval-S download checksum mismatch")
            os.replace(pending, source)
        finally:
            pending.unlink(missing_ok=True)
    with source.open("rb") as data:
        if file_digest(data, "sha256").hexdigest() != DIGEST:
            raise ValueError("LongMemEval-S cache checksum mismatch")
        data.seek(0)
        return json.load(data)


def sample(rows, n):
    if not 1 <= n <= len(rows):
        raise ValueError("sample size outside the released question count")
    groups = defaultdict(list)
    for row in rows:
        groups[row["question_type"]].append(row)
    counts = {t: n * len(items) // len(rows) for t, items in groups.items()}
    by_remainder = sorted(groups, key=lambda t: (-(n * len(groups[t]) % len(rows)), t))
    for t in by_remainder[:n - sum(counts.values())]:
        counts[t] += 1
    return [row for t in sorted(groups)
            for row in sorted(groups[t], key=lambda r: sha256(r["question_id"].encode()).digest())[:counts[t]]]


def timestamp(value):
    return datetime.strptime(value, "%Y/%m/%d (%a) %H:%M").isoformat(timespec="minutes")


def save(path, obj):
    path.write_text(json.dumps(obj, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def convert(rows, root):
    library = root / "sessions"
    library.mkdir()
    all_questions = []
    for row in rows:
        qid = row["question_id"]
        if not qid or not all(c.isascii() and (c.isalnum() or c in "_-") for c in qid):
            raise ValueError("invalid group identifier")
        group = root / "groups" / qid
        corpus = group / "corpus"
        corpus.mkdir(parents=True)
        names, dates = {}, {}
        for sid, date, turns in zip(row["haystack_session_ids"], row["haystack_dates"],
                                    row["haystack_sessions"], strict=True):
            when = timestamp(date)
            heading = f"Session on {when}"
            body = "\n\n".join(f"**{m['role']}:** {m['content']}" for m in turns)
            content = f'---\ntype: Transcript\ntitle: "{heading}"\nx-session-date: "{when}"\n---\n\n# {heading}\n\n{body}\n'
            # A shared source ID can be presented at different dates. Deduplicate the dated bytes.
            name = sha256(content.encode()).hexdigest()
            src = library / (name + ".md")
            if not src.exists():
                src.write_bytes(content.encode())
            dest = corpus / src.name
            if not dest.exists():
                try:
                    os.link(src, dest)
                except OSError:
                    shutil.copyfile(src, dest)
            names.setdefault(sid, set()).add(name)
            dates[name] = when
        evidence = [] if qid.endswith("_abs") else row["answer_session_ids"]
        gold = sorted({f"{qid}/{name}.md" for sid in evidence for name in names[sid]})
        question = dict(id=qid, question=row["question"], category=row["question_type"], gold=gold)
        save(group / "questions.json", [question])
        save(group / "dates.json", {"questions": {qid: timestamp(row["question_date"])}, "sessions": dates})
        all_questions.append(question)
    (root / "pooled").mkdir()
    save(root / "pooled/questions.json", all_questions)
    save(root / "manifest.json", {"revision": REVISION, "sha256": DIGEST, "questions": len(rows),
                                 "types": Counter(q["category"] for q in all_questions),
                                 "distinct_dated_sessions": sum(1 for _ in library.iterdir())})


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--questions", type=int, default=100)
    args = parser.parse_args()
    if args.out.exists():
        parser.error("choose a new output directory")
    rows = sample(load(args.cache), args.questions)
    args.out.parent.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory(dir=args.out.parent) as tmp:
        staging = Path(tmp) / "prepared"
        staging.mkdir()
        convert(rows, staging)
        staging.rename(args.out)


if __name__ == "__main__":
    main()
