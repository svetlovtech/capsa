"""Prepare checksum-verified ConvoMem haystacks. Python 3.11+."""

import argparse
from collections import Counter
from hashlib import file_digest, sha256
import json
from pathlib import Path
import re
import shutil
import tempfile
import time
from http.client import IncompleteRead
from urllib.error import URLError
from urllib.request import urlopen


# Read 2026-12-06. The pinned tree lists 825 LFS-backed batch files.
REVISION = "e3e9b39115b02346824c70d349350de738f8be41"
BASE = f"https://huggingface.co/datasets/Salesforce/ConvoMem/resolve/{REVISION}"
TREE = f"https://huggingface.co/api/datasets/Salesforce/ConvoMem/tree/{REVISION}"
PREFIX = "core_benchmark/pre_mixed_testcases"
SAMPLE = f"{PREFIX}/preference_evidence/2_evidence/batched_007.json"
MANIFEST_SHA256 = "6621c5e0c118c1d7a74a28047e718e7906d6f0e1345d07f4e7d1565106685ca2"
FILENAME = "preference-evidence-2-batch-007.json"


def source_manifest(cache):
    path = cache / "batch_manifest.json"
    if path.exists():
        data = path.read_bytes()
    else:
        result = {}
        url = f"{TREE}/{PREFIX}?recursive=true"
        while url:
            with urlopen(url, timeout=30) as response:
                rows = json.load(response)
                link = response.headers.get("Link", "")
            for row in rows:
                name = row["path"]
                if re.search(r"/batched_[0-9]+\.json$", name):
                    result[name] = row["lfs"]["oid"]
            next_page = re.search(r'<([^>]+)>; rel="next"', link)
            url = next_page[1] if next_page else None
        data = json.dumps(result, sort_keys=True, separators=(",", ":")).encode()
    if sha256(data).hexdigest() != MANIFEST_SHA256:
        raise ValueError("the published LFS manifest differs from its pinned checksum")
    return json.loads(data)


def source_file(cache, scratch, name, checksum):
    relative = name.removeprefix(PREFIX + "/")
    path = cache / relative
    if not path.exists() and name == SAMPLE and (cache / FILENAME).exists():
        path = cache / FILENAME
    if not path.exists():
        path = scratch / "source.json"
        for attempt in range(4):
            try:
                with urlopen(f"{BASE}/{name}", timeout=120) as response, path.open("wb") as stream:
                    shutil.copyfileobj(response, stream)
                break
            except (URLError, TimeoutError, IncompleteRead, ConnectionError):
                if attempt == 3:
                    raise
                time.sleep(2 ** attempt)
    with path.open("rb") as stream:
        if file_digest(stream, "sha256").hexdigest() != checksum:
            raise ValueError(f"SHA-256 mismatch for {relative}")
    return path


def cases(path):
    """Decode one object at a time from the release's JSON arrays."""
    decoder = json.JSONDecoder()
    with path.open(encoding="utf-8") as source:
        buffer = source.read(1 << 20).lstrip()
        if not buffer.startswith("["):
            raise ValueError("expected a JSON array of cases")
        buffer = buffer[1:]
        after_comma = False
        while True:
            buffer = buffer.lstrip()
            while not buffer:
                buffer = source.read(1 << 20).lstrip()
                if not buffer:
                    raise ValueError("incomplete JSON array")
            if buffer.startswith("]"):
                if after_comma or buffer[1:].strip() or source.read().strip():
                    raise ValueError("unexpected data after the JSON array")
                return
            while True:
                try:
                    row, end = decoder.raw_decode(buffer)
                    break
                except json.JSONDecodeError:
                    chunk = source.read(1 << 20)
                    if not chunk:
                        raise
                    buffer += chunk
            yield row
            buffer = buffer[end:].lstrip()
            while not buffer:
                buffer = source.read(1 << 20).lstrip()
                if not buffer:
                    raise ValueError("incomplete JSON array")
            if buffer.startswith(","):
                buffer = buffer[1:]
                after_comma = True
            elif not buffer.startswith("]"):
                raise ValueError("expected a separator after a case")
            else:
                after_comma = False


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def render_case(directory, group, case, category):
    paths = {}
    documents = {}
    for i, conversation in enumerate(case["conversations"], start=1):
        doc_id = conversation["id"]
        path = f"conversation-{i:03d}"
        paths.setdefault(doc_id, []).append(f"{group}/{path}.md")
        heading = f"Conversation {i}"
        text = "\n\n".join(
            f"**{message['speaker']}:** {message['text'].strip()}"
            for message in conversation["messages"]
        )
        documents[path] = f"---\ntype: Transcript\ntitle: {heading}\n---\n\n# {heading}\n\n{text}\n"

    questions = []
    excluded = 0
    for i, row in enumerate(case["evidenceItems"], start=1):
        qid = f"{group}-q{i:03d}"
        evidence = {item["id"] for item in row["conversations"]}
        gold = sorted(path for key in evidence for path in paths.get(key, []))
        if category != "abstention" and (evidence - paths.keys() or not gold):
            excluded += 1
            continue
        questions.append(dict(id=qid, question=row["question"], category=category, gold=gold))
    if not questions:
        return 0, 0, excluded
    corpus = directory / "corpus"
    corpus.mkdir(parents=True)
    for path, content in documents.items():
        (corpus / f"{path}.md").write_text(content, encoding="utf-8", newline="\n")
    write_json(directory / "questions.json", questions)
    # The source dialogues and probes have no timestamp fields.
    write_json(directory / "dates.json", {"questions": {q["id"]: None for q in questions},
                                         "sessions": {Path(p).stem: None
                                                      for values in paths.values() for p in values}})
    return len(questions), len(case["conversations"]), excluded


def prepare(cache, target, size, sample):
    target = target.resolve()
    target.parent.mkdir(parents=True, exist_ok=True)
    if target.exists():
        raise FileExistsError("choose a new output directory")
    sources = source_manifest(cache)
    if sample:
        sources = {SAMPLE: sources[SAMPLE]}
    counts = Counter()
    with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
        staging = Path(tmp) / "convomem"
        for name, checksum in sorted(sources.items()):
            category, level, batch = name.split("/")[-3:]
            category = category.removesuffix("_evidence").replace("_", "-")
            level = level.removesuffix("_evidence")
            batch = Path(batch).stem.removeprefix("batched_")
            source = source_file(cache, Path(tmp), name, checksum)
            for i, case in enumerate(cases(source), start=1):
                if case["contextSize"] != size:
                    continue
                counts["labelled_groups"] += 1
                if len(case["conversations"]) != size:
                    counts.update(wrong_size_groups=1, wrong_size_questions=len(case["evidenceItems"]))
                    continue
                group = f"convomem-{size}-{category}-{level}-{batch}-{i:03d}"
                n, docs, excluded = render_case(staging / "groups" / group, group, case, category)
                counts.update(groups=int(n > 0), questions=n, documents=docs, excluded_queries=excluded)
        if not counts["questions"]:
            raise ValueError(f"no usable questions for context size {size}")
        manifest = {"revision": REVISION, "source_files": len(sources), "size": size, **counts}
        write_json(staging / "manifest.json", manifest)
        staging.rename(target)
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cache", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--size", type=int, default=30)
    parser.add_argument("--sample", action="store_true", help="use only the pinned preference batch")
    args = parser.parse_args()
    prepare(args.cache, args.out, args.size, args.sample)
