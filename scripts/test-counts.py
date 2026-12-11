#!/usr/bin/env python3
"""scripts/test-counts.py — what `go test -json` did, package by package.

    go test -json -count=1 PACKAGES... > tests.json
    go list -f '{{.ImportPath}} {{.Dir}}' PACKAGES... > packages.txt
    python3 scripts/test-counts.py packages.txt tests.json
    python3 scripts/test-counts.py --self-test

Every package of packages.txt is counted from its events in tests.json: the
tests that passed, failed and were skipped — subtests among them — and the
names of the skipped ones. The gate is red when a test failed, when a package
ran none of its tests (every one skipped, or none there), when its run did not
end in a pass (a build that failed, a run that timed out) and when the stream
holds no event of it at all. A skip is counted and named: it is never a pass.
When the run is red, the output of what failed is printed with the counts.
What is printed goes to the job's summary too when the runner set
GITHUB_STEP_SUMMARY.

--self-test feeds the counting streams it builds itself and checks the
answers: the gate proves it can fail.

Exit 0 when every package ran and passed, 1 when one did not, 2 on a usage
error or a file that cannot be read.
"""

from __future__ import annotations

import json
import os
import sys
from collections.abc import Iterable

ACTIONS = ("pass", "fail", "skip")


def labels_of(text: str, root: str) -> dict[str, str]:
    """go list's lines — an import path and its directory — by import path,
    each with the label the workflow names the package by: `.` for the root,
    `./cmd/capsa` below it."""
    real_root = os.path.realpath(root)
    packages: dict[str, str] = {}
    for line in text.splitlines():
        line = line.strip()
        if not line:
            continue
        import_path, _, directory = line.partition(" ")
        relative = os.path.relpath(os.path.realpath(directory), real_root)
        packages[import_path] = (
            "." if relative == "." else "./" + relative.replace(os.sep, "/")
        )
    return packages


def empty_result() -> dict:
    return {"pass": 0, "fail": 0, "skip": 0, "ended": None, "failed": [], "skipped": []}


def count(lines: Iterable[str], packages: dict[str, str]) -> tuple[dict, dict]:
    """The stream's events by label — the tests' pass, fail and skip, the
    names of the failed and the skipped, and in `ended` the package's own
    result — and what each test and package printed, by (label, test)."""
    results: dict = {label: empty_result() for label in packages.values()}
    outputs: dict = {}
    for line in lines:
        line = line.strip()
        if not line:
            continue
        event = json.loads(line)
        action = event.get("Action")
        if action not in ACTIONS and action != "output":
            continue
        label = packages.get(event.get("Package", ""))
        if label is None:
            label = event.get("Package", "")
        if label not in results:
            results[label] = empty_result()
        test = event.get("Test", "")
        if action == "output":
            outputs.setdefault((label, test), []).append(event.get("Output", ""))
            continue
        if test:
            results[label][action] += 1
            if action == "skip":
                results[label]["skipped"].append(test)
            if action == "fail":
                results[label]["failed"].append(test)
        else:
            results[label]["ended"] = action
    return results, outputs


def problems(packages: dict[str, str], results: dict) -> list[str]:
    """Why the run is red, a line a reason; nothing when it is green."""
    found: list[str] = []
    for import_path, label in packages.items():
        result = results.get(label)
        if result is None:
            found.append(
                f"{label} ({import_path}): the stream holds no event of the package"
            )
            continue
        if result["ended"] != "pass":
            found.append(
                f"{label}: the run did not end in a pass (its last result: {result['ended']})"
            )
        if result["fail"]:
            found.append(
                f"{label}: {result['fail']} failed: {' '.join(result['failed'])}"
            )
        if result["pass"] + result["fail"] == 0:
            found.append(f"{label}: ran none of its tests ({result['skip']} skipped)")
    asked = set(packages.values())
    for label in results:
        if label not in asked:
            found.append(f"{label}: in the stream and not among the packages asked for")
    return found


def report(results: dict, found: list[str], outputs: dict) -> str:
    """The counts as text: a table a package a line, what skipped by name,
    and on a red run the output of what failed."""
    lines = ["package  pass  fail  skip"]
    for label, result in results.items():
        lines.append(f"{label}  {result['pass']}  {result['fail']}  {result['skip']}")
    skipped = sum(result["skip"] for result in results.values())
    lines.append(f"tests skipped: {skipped} (a skip is not a pass)")
    for label, result in results.items():
        if result["skipped"]:
            lines.append(
                f"skipped in {label} ({len(result['skipped'])}): {' '.join(result['skipped'])}"
            )
    if found:
        lines.append("RED:")
        lines.extend(f"- {problem}" for problem in found)
        for (label, test), chunks in outputs.items():
            if test in results[label]["failed"] or (
                not test and results[label]["ended"] != "pass"
            ):
                lines.append(f"--- {label} {test}".rstrip())
                lines.extend(chunk.rstrip("\n") for chunk in chunks)
    else:
        lines.append("every package ran its tests and passed")
    return "\n".join(lines)


def run(packages_path: str, stream_path: str) -> int:
    """The gate over the two files; what was printed goes to the step summary too."""
    try:
        with open(packages_path, encoding="utf-8") as handle:
            packages = labels_of(handle.read(), os.getcwd())
        with open(stream_path, encoding="utf-8") as handle:
            results, outputs = count(handle, packages)
    except (OSError, ValueError) as error:
        print(f"test-counts: cannot read: {error}", file=sys.stderr)
        return 2
    found = problems(packages, results)
    text = report(results, found, outputs)
    print(text)
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as handle:
            handle.write("```\n" + text + "\n```\n")
    return 1 if found else 0


def self_test() -> int:
    """The counting over streams built here: each answer the gate must give."""
    packages = {"example.com/m": ".", "example.com/m/cmd/capsa": "./cmd/capsa"}
    passed = [
        '{"Action":"run","Package":"example.com/m","Test":"TestA"}',
        '{"Action":"pass","Package":"example.com/m","Test":"TestA"}',
        '{"Action":"pass","Package":"example.com/m","Test":"TestA/sub"}',
        '{"Action":"output","Package":"example.com/m","Test":"TestA","Output":"ok\\n"}',
        '{"Action":"pass","Package":"example.com/m"}',
        '{"Action":"run","Package":"example.com/m/cmd/capsa","Test":"TestB"}',
        '{"Action":"pass","Package":"example.com/m/cmd/capsa","Test":"TestB"}',
        '{"Action":"skip","Package":"example.com/m/cmd/capsa","Test":"TestC"}',
        '{"Action":"pass","Package":"example.com/m/cmd/capsa"}',
    ]

    def verdict(lines: list[str]) -> list[str]:
        results, _ = count(lines, packages)
        return problems(packages, results)

    if (results := count(passed, packages)[0])["."]["pass"] != 2 or results[
        "./cmd/capsa"
    ]["skip"] != 1:
        print("self-test: a green stream is not counted as it is", file=sys.stderr)
        return 1
    only_skips = passed[:5] + [
        '{"Action":"skip","Package":"example.com/m/cmd/capsa","Test":"TestC"}',
        '{"Action":"pass","Package":"example.com/m/cmd/capsa"}',
    ]
    no_root = [line for line in passed if '"example.com/m"' not in line]
    cases = [
        (
            "a failed test",
            passed[:1]
            + ['{"Action":"fail","Package":"example.com/m","Test":"TestA"}']
            + passed[4:],
            1,
        ),
        ("a package that ran none, every test skipped", only_skips, 1),
        ("a run that did not end in a pass", passed[:4] + passed[5:], 1),
        ("a package with no event", no_root, 2),
        (
            "a package not asked for",
            passed + ['{"Action":"pass","Package":"example.com/m/other"}'],
            1,
        ),
    ]
    for name, lines, wanted in cases:
        if len(verdict(lines)) != wanted:
            print(
                f"self-test: {name} is not refused as it is: {verdict(lines)}",
                file=sys.stderr,
            )
            return 1
    if verdict(passed):
        print("self-test: a green stream is refused", file=sys.stderr)
        return 1
    print(
        "test-counts: self-test ok — a green stream passes and five red ones are refused"
    )
    return 0


def main(argv: list[str]) -> int:
    if argv[1:] == ["--self-test"]:
        return self_test()
    if len(argv) != 3:
        print(
            "usage: test-counts.py PACKAGES_FILE TESTS_JSON_FILE | --self-test",
            file=sys.stderr,
        )
        return 2
    return run(argv[1], argv[2])


if __name__ == "__main__":
    sys.exit(main(sys.argv))
