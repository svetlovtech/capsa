"""Prepare BEAM-100K Markdown sessions and question groups. Python 3.11+."""

import argparse
from datetime import date
from hashlib import sha256
import json
from pathlib import Path
import re
import tempfile
from urllib.request import urlopen


# Official release, verified 2026-12-06. This tier is all 20 conversations.
REVISION = "b2da22eac88bb0874c64665f13457eb99835774a"
BASE = f"https://raw.githubusercontent.com/mohammadtavakoli78/BEAM/{REVISION}/chats/100K"
MANIFEST_SHA256 = "7bf2fdd971a40d0ad68b30712cf37ba664fd91b8df68e1dd02aba262ac4d03a1"
MONTHS = "January February March April May June July August September October November December".split()


def stamp(anchor):
    if anchor is None:
        return None
    month, day, year = anchor.split("-")
    return date(int(year), MONTHS.index(month) + 1, int(day)).isoformat()


def source_files(cache):
    cached = {}
    digests = {}
    for group in range(1, 21):
        for name in ("chat.json", "probing_questions/probing_questions.json"):
            key = f"{group}/{name}"
            path = cache / key
            if path.exists():
                data = path.read_bytes()
            else:
                with urlopen(f"{BASE}/{key}", timeout=60) as response:
                    data = response.read()
            digests[key] = sha256(data).hexdigest()
            cached[key] = (path, data)
    manifest = json.dumps(digests, sort_keys=True, separators=(",", ":")).encode()
    if sha256(manifest).hexdigest() != MANIFEST_SHA256:
        raise ValueError("the 40 source files do not match the pinned manifest")
    for path, data in cached.values():
        if not path.exists():
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
    return {key: json.loads(data) for key, (_, data) in cached.items()}


def ids(value):
    if isinstance(value, int):
        yield value
    elif isinstance(value, dict):
        for child in value.values():
            yield from ids(child)
    elif isinstance(value, list):
        for child in value:
            yield from ids(child)
    elif value is not None:
        raise ValueError("unexpected BEAM source_chat_ids value")


def sessions(root, group, batches):
    corpus = root / "corpus"
    corpus.mkdir(parents=True)
    dates, by_turn = {}, {}
    current = None
    for batch in batches:
        current = stamp(batch.get("time_anchor")) or current
        for session in batch["turns"]:
            explicit = next((msg["time_anchor"] for msg in session if msg.get("time_anchor")), None)
            current = stamp(explicit) or current
            path = f"session-{len(dates) + 1:03d}"
            dates[path] = current
            heading = f"Session {len(dates)}" + (f" ({current})" if current else "")
            frontmatter = f'type: Transcript\ntitle: "{heading}"\n'
            if current:
                frontmatter += f'x-session-date: "{current}"\n'
            messages = []
            for msg in session:
                if msg["id"] in by_turn:
                    raise ValueError("duplicate BEAM message ID in one conversation")
                by_turn[msg["id"]] = f"{group}/{path}.md"
                text = re.sub(r"\s*->->\s*\d+,\d+\s*$", "", msg["content"]).strip()
                messages.append(f"**{msg['role'].capitalize()}:** {text}")
            mark = f"---\n{frontmatter}---\n\n# {heading}\n\n" + "\n\n".join(messages) + "\n"
            (corpus / f"{path}.md").write_text(mark, encoding="utf-8", newline="\n")
    return dates, by_turn


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def prepare(cache, target):
    source = source_files(cache)
    target = target.resolve()
    target.parent.mkdir(parents=True, exist_ok=True)
    if target.exists():
        raise FileExistsError("choose a new output directory")
    groups = {}
    with tempfile.TemporaryDirectory(dir=target.parent) as temp:
        converted = Path(temp) / "beam-100k"
        for number in range(1, 21):
            group = f"beam-100k-{number:02d}"
            directory = converted / "groups" / group
            dates, by_turn = sessions(directory, group, source[f"{number}/chat.json"])
            questions, missing, question_dates = [], {}, {}
            probes = source[f"{number}/probing_questions/probing_questions.json"]
            for category, rows in probes.items():
                for i, row in enumerate(rows, start=1):
                    qid = f"{group}-{category}-{i}"
                    refs = set(ids(row.get("source_chat_ids")))
                    if refs - by_turn.keys():
                        missing[qid] = len(refs - by_turn.keys())
                    gold = sorted({by_turn[r] for r in refs if r in by_turn})
                    if gold or category == "abstention":
                        questions.append(dict(id=qid, question=row["question"], category=category, gold=gold))
                        # BEAM supplies no independent as-of date for the probe.
                        question_dates[qid] = None
            write_json(directory / "questions.json", questions)
            write_json(directory / "dates.json", {"questions": question_dates, "sessions": dates})
            groups[group] = {"questions": len(questions), "sessions": len(dates),
                             "missing_references": missing,
                             "excluded_queries": sum(map(len, probes.values())) - len(questions)}
        write_json(converted / "manifest.json", {"revision": REVISION, "groups": groups})
        converted.rename(target)
    print(json.dumps({"groups": len(groups), "questions": sum(g["questions"] for g in groups.values()),
                      "sessions": sum(g["sessions"] for g in groups.values()),
                      "excluded": sum(g["excluded_queries"] for g in groups.values()),
                      "questions_with_missing_references": sum(len(g["missing_references"]) for g in groups.values())}))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    prepare(args.cache, args.out)
