#!/usr/bin/env python3
"""Prepare the audited LoCoMo sessions, score a retrieval arm and judge answer quality (Python 3.11+)."""
import argparse
from collections import Counter
import concurrent.futures
from hashlib import sha256
import json
import os
from pathlib import Path
import random
import re
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request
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


def estimate(text):
    """What a text is taken to cost a model: its bytes over four, rounded up — capsa eval's estimate."""
    return (len(text.encode("utf-8")) + 3) // 4


def sessions_of(paths, n):
    """The first n distinct sessions of a ranked path list: capsa's arm's context."""
    seen = []
    for path in paths:
        if path not in seen:
            seen.append(path)
            if len(seen) == n:
                break
    return seen


def window_of(docs, window):
    """The full context: longest first until the window is full; the first that does not fit ends it."""
    ordered = sorted(docs, key=lambda p: (-estimate(docs[p]), p))
    kept, used = [], 0
    for path in ordered:
        tokens = estimate(docs[path])
        if used + tokens > window:
            break
        kept.append(path)
        used += tokens
    return kept, used


def stratified(questions, n, rng):
    """n questions over the answerable categories, each in its share of the whole, seeded."""
    by = {}
    for q in questions:
        if q["gold"]:
            by.setdefault(q["category"], []).append(q)
    total = sum(len(v) for v in by.values())
    picked, left = [], n
    cats = sorted(by)
    for i, category in enumerate(cats):
        k = n * len(by[category]) // total if i < len(cats) - 1 else left
        k = min(k, len(by[category]))
        picked += rng.sample(by[category], k)
        left -= k
    return sorted(picked, key=lambda q: q["id"])


def verdict_of(text):
    """CORRECT or WRONG from a judge's reply; None when it says neither — or both."""
    word = re.sub(r"[^a-z]", "", text.lower())
    has_correct, has_wrong = "correct" in word, "wrong" in word
    return None if has_correct == has_wrong else has_correct


def context_of(arm, question, docs, raw, sessions, window):
    """The sessions an arm gives the answering model: none, the ranking's first ones, or the window."""
    cid = question["conversation"]
    if arm == "no-memory":
        return []
    if arm == "capsa":
        return sessions_of(raw[question["id"]]["paths"], sessions)
    if arm == "full-context":
        return window_of(
            {p: t for p, t in docs.items() if p.startswith(cid + "/")}, window
        )[0]
    raise ValueError(f"unknown arm: {arm}")


ANSWER_PROMPT = (
    "You answer a question about two people's past conversations. Use only the context"
    " when it is given; the date of each session is in its heading. Answer in one short sentence."
)
JUDGE_PROMPT = (
    "You grade a model's answer to a question against the reference answer. Label the answer"
    " CORRECT when it agrees with the reference in meaning, otherwise WRONG. Reply with"
    " that one word and nothing else."
)


class JudgeError(Exception):
    """A call the model did not answer: the HTTP code or the reason, never a body."""


def chat(args, messages, max_tokens):
    """One chat completion: the text, the model's own token counts and its cost when the API names it.

    max_tokens bounds a completion, and with it what the API reserves of an account's credit for a request
    in flight: without it a long-context request is refused (402) when many run at once.
    """
    request = urllib.request.Request(
        args.base_url.rstrip("/") + "/chat/completions",
        data=json.dumps(
            {"model": args.model, "messages": messages, "temperature": 0, "max_tokens": max_tokens}
        ).encode("utf-8"),
        headers={
            "Content-Type": "application/json",
            "Authorization": "Bearer " + os.environ["OPENAI_API_KEY"],
        },
    )
    for attempt in range(3):
        try:
            with urlopen(request, timeout=180) as response:
                answer = json.loads(response.read())
        except urllib.error.HTTPError as error:
            if attempt < 2 and error.code in (408, 429, 500, 502, 503, 504):
                time.sleep(2 * (attempt + 1))
                continue
            raise JudgeError(f"http {error.code}") from None
        except (urllib.error.URLError, TimeoutError, OSError) as error:
            if attempt < 2:
                time.sleep(2 * (attempt + 1))
                continue
            raise JudgeError(type(error).__name__) from None
        usage = answer.get("usage") or {}
        return (
            answer["choices"][0]["message"]["content"] or "",
            usage.get("prompt_tokens") or 0,
            usage.get("completion_tokens") or 0,
            usage.get("cost"),
        )
    raise JudgeError("no answer")


def judge(args):
    """Answer each question from an arm's sessions and grade the answer: two calls a question an arm.

    The judge is a generative model, called here and only here — never capsa. What is written is the
    verdict and the model's token counts: no question, answer or session text reaches the document.
    """
    rng, questions, docs = random.Random(args.seed), [], {}
    for group in sorted(args.prepared.glob("groups/*/")):
        for path in sorted((group / "corpus").rglob("*.md")):
            docs[path.relative_to(group / "corpus").with_suffix("").as_posix()] = (
                path.read_text(encoding="utf-8")
            )
        questions += [
            dict(q, conversation=group.name)
            for q in read_json(group / "questions.json")
        ]
    sample = stratified(questions, args.sample, rng)
    raw = {}
    for path in args.raw:
        raw.update(read_json(path)["raw"])
    if any(q["id"] not in raw for q in sample):
        raise ValueError(
            "a sampled question has no ranked paths: pass every conversation's raw file"
        )
    with ZipFile(args.zip) as archive:
        release = json.loads(archive.read(f"locomo-{REV}/data/locomo10.json"))
    reference = {
        f"locomo_{i}_qa{n}": row["answer"]
        for i, s in enumerate(release)
        for n, row in enumerate(s["qa"])
        if row.get("answer")
    }
    arms, rows = args.arms.split(","), []
    spent, lock = [0.0], threading.Lock()

    def one(question, arm):
        row = {
            "id": question["id"],
            "category": question["category"],
            "conversation": question["conversation"],
            "arm": arm,
            "correct": None,
            "prompt_tokens": 0,
            "completion_tokens": 0,
            "context_tokens": 0,
        }
        try:
            paths = context_of(
                arm, question, docs, raw, args.sessions, args.context_tokens
            )
            row["sessions"], row["context_tokens"] = (
                len(paths),
                sum(estimate(docs[p]) for p in paths),
            )
            if args.dry_run:
                return row
            context = "\n\n".join(docs[p] for p in paths)
            question_text = (
                f"Context:\n{context}\n\nQuestion: {question['question']}"
                if context
                else question["question"]
            )
            with lock:
                over = spent[0] >= args.max_usd
            if over:
                row["error"] = "budget"
                return row
            answer, row["prompt_tokens"], row["completion_tokens"], cost = chat(
                args,
                [
                    {"role": "system", "content": ANSWER_PROMPT},
                    {"role": "user", "content": question_text},
                ],
                1000,
            )
            graded, p, c, cost2 = chat(
                args,
                [
                    {"role": "system", "content": JUDGE_PROMPT},
                    {
                        "role": "user",
                        "content": f"Question: {question['question']}\nReference answer: {reference[question['id']]}\nModel's answer: {answer}",
                    },
                ],
                500,
            )
            row["judge_prompt_tokens"], row["judge_completion_tokens"] = p, c
            row["correct"] = verdict_of(graded)
            with lock:
                spent[0] += ((cost or 0) + (cost2 or 0)) or (
                    (row["prompt_tokens"] + p) * args.price_in
                    + (row["completion_tokens"] + c) * args.price_out
                ) / 1e6
        except JudgeError as error:
            row["error"] = str(error)
        return row

    def total(key):
        return sum(r.get(key, 0) for r in rows)

    if args.dry_run:
        rows = [one(q, a) for q in sample for a in arms]
    else:
        with concurrent.futures.ThreadPoolExecutor(max_workers=args.jobs) as pool:
            for i, row in enumerate(
                pool.map(lambda qa: one(*qa), [(q, a) for q in sample for a in arms])
            ):
                rows.append(row)
                if i % 25 == 0:
                    write_json(args.out, document(arms, rows, total, args, True))
    document_out = document(arms, rows, total, args, args.dry_run)
    if args.dry_run:
        print(json.dumps(document_out, indent=2))
    else:
        write_json(args.out, document_out)


def document(arms, rows, total, args, partial):
    """The judge's record: the arms' figures, the model, the prices and the date; under it the verdicts."""
    summary = {}
    for arm in arms:
        mine = [r for r in rows if r["arm"] == arm]
        n, judged = len(mine), sum(r["correct"] is not None for r in mine)

        def quality(subset):
            graded = sum(r["correct"] is not None for r in subset)
            return (
                round(100 * sum(bool(r["correct"]) for r in subset) / graded, 1)
                if graded
                else None
            )

        summary[arm] = {
            "n": n,
            "quality": quality(mine),
            "unjudged": n - judged,
            "errors": sum("error" in r for r in mine),
            "context_tokens": round(sum(r["context_tokens"] for r in mine) / n)
            if n
            else 0,
            "prompt_tokens": round(
                (
                    sum(r["prompt_tokens"] for r in mine)
                    + sum(r.get("judge_prompt_tokens", 0) for r in mine)
                )
                / n
            )
            if n
            else 0,
            "completion_tokens": round(
                (
                    sum(r["completion_tokens"] for r in mine)
                    + sum(r.get("judge_completion_tokens", 0) for r in mine)
                )
                / n
            )
            if n
            else 0,
            "by_category": {
                c: {"n": len(s), "quality": quality(s)}
                for c in sorted({r["category"] for r in mine})
                for s in [[r for r in mine if r["category"] == c]]
            },
        }
    return {
        "schema": 1,
        "partial": partial,
        "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "model": args.model,
        "base_url": args.base_url,
        "seed": args.seed,
        "sessions": args.sessions,
        "context_tokens": args.context_tokens,
        "price_per_million_usd": [args.price_in, args.price_out],
        "dry_run": args.dry_run,
        "usd_by_price": round(
            (total("prompt_tokens") + total("judge_prompt_tokens"))
            * args.price_in
            / 1e6
            + (total("completion_tokens") + total("judge_completion_tokens"))
            * args.price_out
            / 1e6,
            4,
        ),
        "arms": summary,
        "rows": rows,
    }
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
    p = sub.add_parser("judge", help="answer quality: two generative calls a question an arm — the harness's, never capsa's")
    p.add_argument("--prepared", type=Path, required=True, help="the prepared LoCoMo: groups/<conversation>/")
    p.add_argument("--raw", type=Path, action="append", required=True, help="capsa eval's raw.json, one a conversation run")
    p.add_argument("--zip", type=Path, required=True, help="the release ZIP: the reference answers")
    p.add_argument("--out", type=Path, required=True)
    p.add_argument("--arms", default="no-memory,capsa,full-context")
    p.add_argument("--sessions", type=int, default=5, help="capsa's arm: the first distinct sessions of its ranking")
    p.add_argument("--context-tokens", type=int, default=16000, help="the full context's window, by the estimate")
    p.add_argument("--sample", type=int, default=200, help="questions, over the answerable categories in their shares")
    p.add_argument("--seed", type=int, default=2026)
    p.add_argument("--model", default="z-ai/glm-5.3-flash")
    p.add_argument("--base-url", default="https://openrouter.ai/api/v1")
    p.add_argument("--price-in", type=float, default=0.15, help="USD a million prompt tokens, read the day of the run")
    p.add_argument("--price-out", type=float, default=0.5, help="USD a million completion tokens, the same day")
    p.add_argument("--max-usd", type=float, default=1.0, help="no call is made once the spend by the prices reaches it")
    p.add_argument("--jobs", type=int, default=8)
    p.add_argument("--dry-run", action="store_true", help="the tokens and the price by the estimate; no call")
    args = parser.parse_args()
    {"prepare": prepare, "grep": grep, "summarize": summarize, "judge": judge}[args.action](args)
