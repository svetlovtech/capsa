#!/usr/bin/env python3
"""scripts/test-suite.py — what one `go test -json` run of the whole suite did.

    go test -race -count=1 -json ./... > suite.json
    python3 scripts/test-suite.py suite.json --allow skips-allowed.txt --strict ./internal/store ...
    python3 scripts/test-suite.py --self-test

Every package of the stream is counted from its events: the tests that passed,
failed and were skipped — subtests among them — with the skipped ones named and
their reasons read from their own output. The gate is red when a test failed,
when a package's run did not end in a pass, when a build failed, when the
stream holds no event at all, and on every skip outside the allow-list. A
package named by --strict is red on one skip, allow-listed or not: in the Test
job the four store packages hold the strictest rule, because their server is
configured there and a skip would be a hidden failure. On a red run the
failing tests' own output is printed. The counts, the skips and the ten
slowest tests and packages go to the job's summary too when the runner set
GITHUB_STEP_SUMMARY. A package the stream holds no test of, whose own run
ended in a pass or a skip, has no tests: its stream holds the "no test
files" answer, named under its own line, never red. "ran none of its tests"
stays red for a package the stream holds tests of, where none passed and
none failed (every one skipped — a hidden failure).

--self-test feeds the reader streams it builds itself and checks the answers:
the gate proves it can fail.

Exit 0 when the run was green and every skip is allowed, 1 when the gate is
red, 2 on a usage error or a stream that cannot be read.
"""

from __future__ import annotations

import json
import os
import sys
from collections.abc import Iterable

RESULTS = ("pass", "fail", "skip")


def empty_result() -> dict:
    return {"pass": 0, "fail": 0, "skip": 0, "ended": None, "failed": [], "skipped": []}


def read_allow(path: str) -> set[str]:
    """The allow-list, one test a name; a blank line or one that begins with
    # is skipped."""
    names: set[str] = set()
    with open(path, encoding="utf-8") as handle:
        for line in handle:
            name = line.strip()
            if name and not name.startswith("#"):
                names.add(name)
    return names


def count(lines: Iterable[str]) -> dict:
    """The stream's events by package: the tests' pass, fail and skip with the
    names of the failed and the skipped, the package's own end, its build
    failure, and what each test and package printed; the elapsed seconds of
    every top-level test and of every package's own run. A subtest's time
    stands in its parent's. Every event that names a package registers it, so
    a package whose stream stops before any result is counted and refused."""
    state: dict = {
        "packages": {},
        "outputs": {},
        "build_fails": [],
        "build_outputs": [],
        "test_elapsed": {},
        "package_elapsed": {},
        "events": 0,
        "torn": 0,
    }
    for line in lines:
        line = line.strip()
        if not line:
            continue
        try:
            event = json.loads(line)
        except ValueError:
            state["torn"] += 1
            continue
        state["events"] += 1
        action = event.get("Action")
        package = event.get("Package", "")
        test = event.get("Test", "")
        if package:
            # Every event that names a package registers it: a package whose
            # stream stops before any result is red below, never invisible.
            state["packages"].setdefault(package, empty_result())
        if action == "output":
            state["outputs"].setdefault((package, test), []).append(
                event.get("Output", "")
            )
        elif action == "build-output":
            state["build_outputs"].append(event.get("Output", ""))
        elif action == "build-fail":
            state["build_fails"].append(event.get("ImportPath") or package or "?")
        elif action in RESULTS:
            result = state["packages"].setdefault(package, empty_result())
            if test:
                result[action] += 1
                if action == "skip":
                    result["skipped"].append(test)
                if action == "fail":
                    result["failed"].append(test)
                if "/" not in test:
                    state["test_elapsed"].setdefault(package, {})[test] = (
                        event.get("Elapsed") or 0.0
                    )
            else:
                result["ended"] = action
                state["package_elapsed"][package] = event.get("Elapsed") or 0.0
    return state


def is_strict(package: str, strict: list[str]) -> bool:
    """--strict names a package as the workflow does (`./internal/store`): an
    import path of the stream matches when it ends with that path."""
    for label in strict:
        name = label.strip().lstrip("./")
        if name and package.endswith("/" + name):
            return True
    return False


def allowed(name: str, allow: set[str]) -> bool:
    """A skipped subtest stands under its parent: an allow-listed parent
    covers the subtests below it."""
    while name:
        if name in allow:
            return True
        name, _, _ = name.rpartition("/")
    return False


def reason_of(state: dict, package: str, test: str) -> str:
    """A skip's reason is the last line the test itself printed — the lines
    of the run's own summary (`--- SKIP …`) are not it."""
    for chunk in reversed(state["outputs"].get((package, test), [])):
        line = chunk.strip()
        if line and not line.startswith("--- "):
            return line
    return "no reason in the stream"


def findings(state: dict, allow: set[str], strict: list[str]) -> list[tuple[str, str]]:
    """Why the gate is red, a (kind, line) a finding; nothing when green.
    Kinds: empty, fail, end, no_tests, build, skip, strict_skip."""
    found: list[tuple[str, str]] = []
    if state["events"] == 0:
        found.append(("empty", "the stream holds no event: the run wrote nothing"))
    for package, result in sorted(state["packages"].items()):
        if (
            result["pass"] + result["fail"] + result["skip"] == 0
            and result["ended"] in ("pass", "skip")
        ):
            # No tests: a package-level pass or skip with no test-level event
            # is the "no test files" answer, named in the report, never red.
            continue
        if result["failed"]:
            found.append(
                (
                    "fail",
                    f"{package}: {result['fail']} failed: {' '.join(result['failed'])}",
                )
            )
        if result["ended"] != "pass":
            found.append(
                (
                    "end",
                    f"{package}: the run did not end in a pass (its last result: {result['ended']})",
                )
            )
        if result["pass"] + result["fail"] == 0 and (
            result["pass"] + result["fail"] + result["skip"] > 0
        ):
            # The stream holds tests of the package, and none passed and none
            # failed: every one skipped, nothing was verified.
            found.append(
                (
                    "no_tests",
                    f"{package}: ran none of its tests ({result['skip']} skipped)",
                )
            )
        if result["skipped"]:
            names = " ".join(result["skipped"])
            if is_strict(package, strict):
                found.append(
                    (
                        "strict_skip",
                        f"{package}: a test skipped, and its server is configured: {names}",
                    )
                )
                continue
            strangers = [test for test in result["skipped"] if not allowed(test, allow)]
            if strangers:
                found.append(
                    (
                        "skip",
                        f"{package}: a skip outside the allow-list: {' '.join(strangers)}",
                    )
                )
    for path in state["build_fails"]:
        found.append(("build", f"build failed: {path}"))
    return found


def failing_output(state: dict, package: str, test: str, cap: int = 60) -> list[str]:
    """One failed test's own output, its subtests' lines among them, capped:
    the cap's lines and then the count of the rest."""
    chunks = []
    for (pkg, name), lines in sorted(state["outputs"].items()):
        if pkg == package and (name == test or name.startswith(test + "/")):
            chunks.extend(line.rstrip("\n") for line in lines)
    if len(chunks) <= cap:
        return chunks
    return chunks[:cap] + [f"… {len(chunks) - cap} more lines of {test} not printed"]


def package_output(state: dict, package: str, cap: int = 60) -> list[str]:
    """A package's own output — the lines it printed with no test of its own,
    capped: the cap's lines and then the count of the rest."""
    chunks = [
        line.rstrip("\n") for line in state["outputs"].get((package, ""), [])
    ]
    if len(chunks) <= cap:
        return chunks
    return chunks[:cap] + [f"… {len(chunks) - cap} more lines not printed"]


def slowest_tests(state: dict, n: int = 10) -> list[str]:
    rows = [
        (elapsed, package, test)
        for package, tests in state["test_elapsed"].items()
        for test, elapsed in tests.items()
    ]
    rows.sort(reverse=True)
    return [
        f"  {elapsed:6.2f}s  {package}  {test}" for elapsed, package, test in rows[:n]
    ]


def slowest_packages(state: dict, n: int = 10) -> list[str]:
    rows = sorted(
        state["package_elapsed"].items(), key=lambda row: row[1], reverse=True
    )
    return [f"  {elapsed:7.2f}s  {package}" for package, elapsed in rows[:n]]


def report(state: dict, found: list[tuple[str, str]]) -> str:
    """The counts as text: a table a package a line, the skips with their
    reasons, the ten slowest tests and packages, and on a red run the failing
    tests' own output and the findings."""
    lines: list[str] = []
    tests_total = sum(
        result["pass"] + result["fail"] + result["skip"]
        for result in state["packages"].values()
    )
    lines.append(
        f"the stream holds {state['events']} events, {len(state['packages'])} packages, {tests_total} tests"
    )
    if state["torn"]:
        lines.append(
            f"the stream holds {state['torn']} lines that are not events: a test wrote to stdout directly"
        )
    lines.append("package  pass  fail  skip")
    for package, result in sorted(state["packages"].items()):
        lines.append(f"{package}  {result['pass']}  {result['fail']}  {result['skip']}")
    skipped = sum(result["skip"] for result in state["packages"].values())
    lines.append(f"tests skipped: {skipped} (a skip is not a pass)")
    no_files = [
        package
        for package, result in sorted(state["packages"].items())
        if result["pass"] + result["fail"] + result["skip"] == 0
        and result["ended"] in ("pass", "skip")
    ]
    if no_files:
        lines.append(
            "packages with no tests (a package-level pass or skip, never red): "
            + " ".join(no_files)
        )
    for package, result in sorted(state["packages"].items()):
        for test in result["skipped"]:
            lines.append(
                f"skipped in {package}: {test} — {reason_of(state, package, test)}"
            )
    if slow := slowest_tests(state):
        lines.append("== the ten slowest tests")
        lines.extend(slow)
    if slow := slowest_packages(state):
        lines.append("== the ten slowest packages")
        lines.extend(slow)
    printed = False
    if found:
        lines.append("RED:")
        lines.extend(f"- {line}" for _, line in found)
        for package, result in sorted(state["packages"].items()):
            # What this package printed decides what is printed for it, never
            # what another package printed: a failed test's own lines first,
            # and when none of them printed, the package's own output is its
            # cause.
            own = False
            for test in result["failed"]:
                lines.append(f"--- {package} {test}")
                chunks = failing_output(state, package, test)
                lines.extend(chunks)
                own = own or bool(chunks)
            if not own and (result["failed"] or result["ended"] != "pass"):
                chunks = package_output(state, package)
                if chunks:
                    lines.append(f"--- {package} (its own end)")
                    lines.extend(chunks)
                    own = True
            printed = printed or own
        if state["build_outputs"]:
            lines.append("--- a build's own output")
            lines.extend(line.rstrip("\n") for line in state["build_outputs"])
            printed = True
        if (
            not printed
            and any(
                kind in ("fail", "end", "build", "empty") for kind, _ in found
            )
            and state["outputs"]
        ):
            lines.append(
                "no failing test's own lines were found — the last lines of the run:"
            )
            tail = [
                line.rstrip("\n")
                for (_, _), chunk in sorted(state["outputs"].items())
                for line in chunk
            ]
            lines.extend(tail[-80:])
    else:
        lines.append(
            "every package ran its tests and passed, and every skip is allowed"
        )
    return "\n".join(lines)


def run(stream_path: str, allow: set[str], strict: list[str]) -> int:
    """The gate over the stream; what was printed goes to the step summary too."""
    try:
        with open(stream_path, encoding="utf-8") as handle:
            state = count(handle)
    except OSError as error:
        print(f"test-suite: cannot read the stream: {error}", file=sys.stderr)
        print(
            "::error::the suite's stream is missing — the Test step did not write it",
            file=sys.stderr,
        )
        return 2
    found = findings(state, allow, strict)
    text = report(state, found)
    print(text)
    if any(kind in ("fail", "end", "build", "empty") for kind, _ in found):
        print(
            "::error::a test of the suite failed — the reader names it and its own lines above"
        )
    if any(kind in ("skip", "strict_skip") for kind, _ in found):
        print(
            "::error::a test skipped that the gate does not allow — the reader names it above"
        )
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as handle:
            handle.write("## The suite's one run\n\n```\n" + text + "\n```\n")
    return 1 if found else 0


def self_test() -> int:
    """The counting over streams built here: each answer the gate must give."""
    ok = '{"Action":"pass","Package":"m/a","Test":"TestA","Elapsed":0.5}'
    fail = '{"Action":"fail","Package":"m/a","Test":"TestB","Elapsed":0.1}'
    skip = '{"Action":"skip","Package":"m/a","Test":"TestC","Elapsed":0.0}'
    skip_sub = '{"Action":"skip","Package":"m/a","Test":"TestC/sub","Elapsed":0.0}'
    reason = '{"Action":"output","Package":"m/a","Test":"TestC","Output":"    a_test.go:9: not on this host\\n"}'
    end_a = '{"Action":"pass","Package":"m/a","Elapsed":0.7}'
    strict_skip = (
        '{"Action":"skip","Package":"m/internal/store","Test":"TestS","Elapsed":0.0}'
    )
    strict_end = '{"Action":"pass","Package":"m/internal/store","Elapsed":1.0}'
    build = '{"Action":"build-fail","ImportPath":"m/broken"}'
    strict = ["./internal/store"]

    def verdict(
        lines: list[str],
        allow: set[str] = frozenset({"TestC"}),
        strict_list: list[str] = strict,
    ):
        return findings(count(lines), set(allow), strict_list)

    # A green stream with an allowed skip; the ten slowest name the slower test first.
    green = [ok, skip, reason, end_a]
    if verdict(green):
        print(
            "self-test: a green stream with an allowed skip is refused", file=sys.stderr
        )
        return 1
    text = report(count(green), [])
    if "TestA" not in text or "TestB" in text or "not on this host" not in text:
        print(
            "self-test: the report does not name the slow test or the skip's reason",
            file=sys.stderr,
        )
        return 1
    slow = report(count([ok, fail, end_a]), [("fail", "x")])
    if slow.index("TestA") > slow.index("TestB"):
        print(
            "self-test: the slowest tests are not sorted by their time", file=sys.stderr
        )
        return 1
    # The same skip without the allow-list is red; a subtest stands under its parent.
    if len(verdict(green, allow=set())) != 1:
        print(
            "self-test: a skip outside the allow-list is not refused", file=sys.stderr
        )
        return 1
    if verdict([ok, skip_sub, end_a]):
        print(
            "self-test: an allowed parent does not cover its subtest", file=sys.stderr
        )
        return 1
    # A store package is red on one skip, allowed or not - and a package whose
    # only test skipped ran none of its tests; the reason is the test's own last line.
    strict_stream = [strict_skip, strict_end]
    kinds = {kind for kind, _ in verdict(strict_stream, strict_list=strict)}
    if "strict_skip" not in kinds:
        print(
            f"self-test: a store package's skip is not refused as it is: {kinds}",
            file=sys.stderr,
        )
        return 1
    kinds_free = {
        kind for kind, _ in verdict(strict_stream, allow=set(), strict_list=[])
    }
    if "skip" not in kinds_free or "strict_skip" in kinds_free:
        print(
            f"self-test: the general skip rule does not hold where no package is strict: {kinds_free}",
            file=sys.stderr,
        )
        return 1
    # A failed test, a run that did not end in a pass, a build that failed, an empty stream.
    # A helper package with no test files: its stream holds no test-level
    # event and its own run ends in a skip - named, never red.
    helper = [
        '{"Action":"start","Package":"m/helper"}',
        '{"Action":"output","Package":"m/helper","Output":"?   m/helper [no test files]\n"}',
        '{"Action":"skip","Package":"m/helper"}',
    ]
    if verdict(green + helper):
        print("self-test: a package with no test files is refused", file=sys.stderr)
        return 1
    if "no tests" not in report(count(green + helper), []):
        print("self-test: a package with no test files is not named", file=sys.stderr)
        return 1
    # The same answer where the package's own run ends in a pass: the "no
    # tests to run" shape the Test job's stream holds.
    helper_pass = [
        '{"Action":"start","Package":"m/notests"}',
        '{"Action":"output","Package":"m/notests","Output":"?   m/notests [no tests to run]\\n"}',
        '{"Action":"pass","Package":"m/notests","Elapsed":0.0}',
    ]
    if verdict(green + helper_pass):
        print(
            "self-test: a package whose own run passed with no test is refused",
            file=sys.stderr,
        )
        return 1
    if "no tests" not in report(count(green + helper_pass), []):
        print("self-test: a package with no tests is not named", file=sys.stderr)
        return 1
    # A package the stream holds tests of, where none passed and none failed:
    # still red.
    all_skipped = [
        '{"Action":"run","Package":"m/allskip","Test":"TestS"}',
        '{"Action":"skip","Package":"m/allskip","Test":"TestS"}',
        '{"Action":"pass","Package":"m/allskip"}',
    ]
    if not verdict(green + all_skipped):
        print(
            "self-test: a package whose every test skipped is not refused",
            file=sys.stderr,
        )
        return 1
    # A package the stream names but never gives a result: red, of the kind
    # end - never invisible.
    unfinished = [
        '{"Action":"start","Package":"m/cut"}',
        '{"Action":"run","Package":"m/cut","Test":"TestCut"}',
        '{"Action":"output","Package":"m/cut","Test":"TestCut","Output":"mid-run\\n"}',
    ]
    kinds_cut = {kind for kind, _ in verdict(green + unfinished, strict_list=strict)}
    if kinds_cut != {"end"}:
        print(
            f"self-test: a package with no result event is not refused as it is: {kinds_cut}",
            file=sys.stderr,
        )
        return 1
    # Two packages red at once: A's failed test prints its own lines and B's
    # package-level failure prints its own - neither suppresses the other.
    both = [
        ok,
        '{"Action":"run","Package":"m/a","Test":"TestBad"}',
        '{"Action":"fail","Package":"m/a","Test":"TestBad","Elapsed":0.2}',
        '{"Action":"output","Package":"m/a","Test":"TestBad","Output":"boom in A\\n"}',
        '{"Action":"fail","Package":"m/a"}',
        '{"Action":"output","Package":"m/b","Output":"TestMain panicked before any test\\n"}',
        '{"Action":"fail","Package":"m/b"}',
    ]
    both_report = report(count(both), findings(count(both), {"TestC"}, strict))
    if "boom in A" not in both_report or "TestMain panicked before any test" not in both_report:
        print(
            "self-test: a package's own end does not print beside another's failed test",
            file=sys.stderr,
        )
        return 1
    if "(its own end)" not in both_report:
        print("self-test: an own-end block is not named", file=sys.stderr)
        return 1
    # A failed test without output of its own - the package's own lines are
    # its cause, printed beside another package's failed test.
    race = both + [
        '{"Action":"run","Package":"m/c","Test":"TestLost"}',
        '{"Action":"fail","Package":"m/c","Test":"TestLost","Elapsed":0.3}',
        '{"Action":"output","Package":"m/c","Output":"WARNING: DATA RACE\\n"}',
        '{"Action":"fail","Package":"m/c"}',
    ]
    race_report = report(count(race), findings(count(race), {"TestC"}, strict))
    if (
        "WARNING: DATA RACE" not in race_report
        or "boom in A" not in race_report
        or "--- m/c TestLost" not in race_report
    ):
        print(
            "self-test: a failed test without output of its own hides its package's own output",
            file=sys.stderr,
        )
        return 1
    cases = [
        ("a failed test", [ok, fail, end_a], 1),
        ("a run that did not end in a pass", [ok, fail], 2),
        ("a build that failed", [ok, end_a, build], 1),
        ("a package that ran none of its tests", [skip, end_a], 1),
        ("an empty stream", [], 1),
    ]
    for name, lines, wanted in cases:
        if len(verdict(lines)) < wanted:
            print(
                f"self-test: {name} is not refused as it is: {verdict(lines)}",
                file=sys.stderr,
            )
            return 1
    # A failing test's own output is printed, capped; a line that is not an
    # event is counted and named, never red: a cut run fails on its packages'
    # missing ends.
    torn_line = '{"Action":"pass","Package":"m/a","Test":"Te'
    if verdict([ok, end_a, torn_line], strict_list=strict):
        print(
            "self-test: a line that is not an event refuses a run whose ends stand",
            file=sys.stderr,
        )
        return 1
    if "not events" not in report(count([ok, end_a, torn_line]), []):
        print("self-test: a line that is not an event is not named", file=sys.stderr)
        return 1
    state = count(
        green
        + [fail]
        + ['{"Action":"output","Package":"m/a","Test":"TestB","Output":"line one\\n"}']
    )
    if failing_output(state, "m/a", "TestB") != ["line one"]:
        print("self-test: a failing test's own output is not read", file=sys.stderr)
        return 1
    if (
        len(failing_output(state, "m/a", "TestB", cap=0)) != 1
        or "not printed" not in failing_output(state, "m/a", "TestB", cap=0)[0]
    ):
        print("self-test: the cap does not hold the rest's count", file=sys.stderr)
        return 1
    print(
        "test-suite: self-test ok — a green stream passes and the red ones are refused"
    )
    return 0


def main(argv: list[str]) -> int:
    args = argv[1:]
    if args == ["--self-test"]:
        return self_test()
    allow: set[str] = set()
    strict: list[str] = []
    stream = None
    rest = list(args)
    while rest:
        arg = rest.pop(0)
        if arg == "--allow":
            if not rest:
                print(
                    "usage: test-suite.py SUITE_JSON [--allow FILE] [--strict LABEL...] | --self-test",
                    file=sys.stderr,
                )
                return 2
            try:
                allow = read_allow(rest.pop(0))
            except OSError as error:
                print(
                    f"test-suite: cannot read the allow-list: {error}", file=sys.stderr
                )
                return 2
        elif arg == "--strict":
            while rest and not rest[0].startswith("-"):
                strict.append(rest.pop(0))
        elif arg.startswith("-"):
            print(f"test-suite: no such flag: {arg}", file=sys.stderr)
            return 2
        else:
            stream = arg
    if stream is None:
        print(
            "usage: test-suite.py SUITE_JSON [--allow FILE] [--strict LABEL...] | --self-test",
            file=sys.stderr,
        )
        return 2
    return run(stream, allow, strict)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
