#!/usr/bin/env python3
"""scripts/doc-links.py — every relative link in the documentation points at a
file that exists.

    python3 scripts/doc-links.py            # the default files
    python3 scripts/doc-links.py PATH...    # files and directories (.md inside)
    python3 scripts/doc-links.py --self-test

The input by default: README.md, CONTRIBUTING.md, SECURITY.md,
skills/capsa-setup/SKILL.md and every .md under docs/. A relative link — to a
file, a folder, a folder's index with an anchor — is resolved against the
file it is written in (a link that starts with / against the repository's
root), and the target must exist. The forms read: an inline link, an image, a
reference definition and an HTML href or src. Not read: a fenced code block
and an inline code span — an example of a link is not one. No network: an
external link (http, https, mailto) is counted and left alone — lychee,
report-only, reads those in the CI. A link to a missing file is a red gate.

--self-test builds a throwaway tree in the system's temporary directory with
one link of each kind and checks what the script answers about it.

Exit 0 when every relative link resolves, 1 when one does not, 2 on a usage
error (a path that is neither a file nor a directory).
"""

from __future__ import annotations

import os
import re
import sys
import tempfile
from urllib.parse import unquote

DEFAULT_FILES = [
    "README.md",
    "CONTRIBUTING.md",
    "SECURITY.md",
    "skills/capsa-setup/SKILL.md",
    "docs",
]

# [text](dest), ![alt](dest): dest is bare, or <in angle brackets> (it may
# hold spaces), optionally followed by a title in quotes or parentheses.
INLINE = re.compile(r"!?\[[^\]]*\]\(\s*(<[^>]*>|[^)\s]+)(?:\s+[\"'(].*)?\s*\)")
# [label]: dest — a reference definition, the same dest as above.
DEFINITION = re.compile(r"^ {0,3}\[[^\]]+\]:\s*(<[^>]*>|\S+)", re.MULTILINE)
# href="dest" and src='dest' of an HTML tag.
HTML = re.compile(r"(?:href|src)\s*=\s*[\"']([^\"']+)[\"']")
SCHEME = re.compile(r"^[a-zA-Z][a-zA-Z0-9+.-]*:")
# A fence: three or more backticks or tildes that open a code block.
FENCE = re.compile(r"^ {0,3}(`{3,}|~{3,})")
# An inline code span: one backtick, no backtick inside, or two around one.
CODE_SPAN = re.compile(r"(`+)[^`]+\1|``[^`]+``")


def without_code(text: str) -> str:
    """The text with every fenced block and every code span emptied, as long
    as it was (a link's line number is the line of the source)."""
    lines: list[str] = []
    fence: str | None = None
    for line in text.split("\n"):
        match = FENCE.match(line)
        if fence is None and match:
            fence = match.group(1)[0]
            lines.append("")
            continue
        if fence is not None:
            if match and match.group(1)[0] == fence:
                fence = None
            lines.append("")
            continue
        lines.append(CODE_SPAN.sub(lambda m: " " * len(m.group(0)), line))
    return "\n".join(lines)


def targets(text: str):
    """Yield (line number, dest) for every link of a markdown text."""
    text = without_code(text)
    for pattern in (INLINE, DEFINITION, HTML):
        for match in pattern.finditer(text):
            dest = match.group(1).strip()
            if dest.startswith("<") and dest.endswith(">"):
                dest = dest[1:-1]
            yield text.count("\n", 0, match.start()) + 1, dest


def files_of(paths: list[str]) -> list[str]:
    """The .md files the paths name: a file as it is, a directory walked."""
    files: list[str] = []
    for path in paths:
        if os.path.isdir(path):
            for root, _, names in os.walk(path):
                files += [
                    os.path.join(root, n) for n in sorted(names) if n.endswith(".md")
                ]
        elif os.path.isfile(path):
            files.append(path)
        else:
            print(f"doc-links: not a file or a directory: {path}", file=sys.stderr)
            sys.exit(2)
    return sorted(set(files))


def check(root: str, files: list[str]) -> tuple[int, int, list[str]]:
    """Return (relative links, external links, the broken ones)."""
    relative = external = 0
    broken: list[str] = []
    for name in files:
        path = os.path.join(root, name)
        with open(path, encoding="utf-8") as handle:
            for line, dest in targets(handle.read()):
                if not dest or dest.startswith("#"):
                    continue  # the page itself
                if SCHEME.match(dest) or dest.startswith("//"):
                    external += 1
                    continue
                relative += 1
                target = unquote(dest.split("?", 1)[0].split("#", 1)[0])
                resolved = (
                    os.path.join(root, target.lstrip("/"))
                    if target.startswith("/")
                    else os.path.normpath(os.path.join(os.path.dirname(path), target))
                )
                if not os.path.exists(resolved):
                    broken.append(
                        f"{name}:{line}: {dest} -> {os.path.relpath(resolved, root)}"
                    )
    return relative, external, broken


def self_test() -> int:
    """One link of each kind in a throwaway tree; the answer must be exact."""
    failures: list[str] = []

    def expect(what: str, got, want) -> None:
        if got != want:
            failures.append(f"{what}: got {got!r}, want {want!r}")

    with tempfile.TemporaryDirectory(prefix="doc-links.") as tmp:
        os.makedirs(f"{tmp}/docs")
        for name in ("good.md", "image.png", "one two.md", "docs/good.md"):
            open(f"{tmp}/{name}", "w").close()
        page = "\n".join(
            [
                "An [inline](good.md#anchor), an [image](image.png), a [reference][ref],",
                'a [page in a folder](docs/) and <a href="good.md">html</a>.',
                "[with a space](<one two.md>) and [a root link](/docs/good.md).",
                "An [external](https://example.com/a) and a [mail](mailto:a@example.com).",
                "a [missing](nope.md), a [missing folder](docs/nope/).",
                "",
                '[ref]: good.md "a title"',
                "",
                "```md",
                "An [example of a link](missing-in-a-fence.md) is not one.",
                "```",
                "",
                "A `code span with a [link](missing-in-a-span.md)` is not one either.",
                "",
                "~~~",
                "[another fence](missing-in-a-tilde-fence.md)",
                "~~~",
            ]
        )
        open(f"{tmp}/page.md", "w").write(page)
        relative, external, broken = check(tmp, ["page.md"])
    expect("the relative links", relative, 9)  # seven that resolve and two that do not
    expect("the external links", external, 2)  # https and mailto
    expect(
        "the broken links",
        broken,
        ["page.md:5: nope.md -> nope.md", "page.md:5: docs/nope/ -> docs/nope"],
    )
    for failure in failures:
        print(f"self-test: {failure}", file=sys.stderr)
    print("doc-links: self-test " + ("failed" if failures else "ok"))
    return 1 if failures else 0


def main(argv: list[str]) -> int:
    if "--self-test" in argv:
        return self_test()
    if "--help" in argv or "-h" in argv:
        print(__doc__)
        return 0
    root = os.getcwd()
    files = files_of(argv or DEFAULT_FILES)
    relative, external, broken = check(root, files)
    print(
        f"doc-links: {len(files)} files, {relative} relative links checked, {external} external left to lychee"
    )
    for line in broken:
        print(f"broken: {line}")
    return 1 if broken else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
