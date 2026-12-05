#!/usr/bin/env python3
"""The figures of README's «Quality and cost», assembled from the reports under docs/eval/.

The tree keeps no JSON of a run: what a public number rests on is the report that
measured it. Of the reports, seven are read — the ones that section links for its
numbers: helixdb.md, rerank.md, fts_bm25.md, resources.md, public_benchmark.md,
presets.md and agentops_okf.md. Every figure of the section is named here with the
reports that carry it: a decimal as the README rounds it, a thousands separator
dropped, a latency the report gives in milliseconds. A figure no report carries
fails the run — unless it is not a report's to hold (a price, a date: blanked
before the figures are read). Which report a figure comes from, in the report's own
words, is held by name in cmd/capsa/eval_test.go (TestReadmeQuotesTheEvalReports);
this is the census that says the README quotes no figure the reports do not carry.

Usage: python3 scripts/readme_figures.py [--json]
"""

import json
import re
import sys
from decimal import ROUND_HALF_UP, Decimal
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
REPORTS = (
    "helixdb.md",
    "rerank.md",
    "fts_bm25.md",
    "resources.md",
    "public_benchmark.md",
    "presets.md",
    "agentops_okf.md",
)
# The README writes seconds where every report writes milliseconds: the README's
# figure, and what the report does.
IN_MS = {"1.4": "1434", "1.2": "1189.96", "3.8": "3840.98"}
SECTION = "## Quality and cost"

# A figure: digits, thousands groups of three, decimals — not a name's part (v0.0.21,
# rerank-3-lite, R@5, all-minilm:22m, …=512).
FIGURE = re.compile(r"(?<![\w.@/:=\-])\d+(?:[ ,]\d{3})*(?:\.\d+)?")
# The same in a text without spaces: a report as squashed() leaves it.
IN_REPORT = re.compile(r"(?<![\d.,])\d+(?:,\d{3})*(?:\.\d+)?(?!\d|[.,]\d)")
PRICE = (
    (re.compile(r"\$\s*[\d.]+"), " "),
    (re.compile(r"\d[\d., ]*?(?:to|–)\s*[\d.]+\s*USD"), " "),
    (re.compile(r"[\d.]+\s*USD"), " "),
)
DATE = re.compile(r"\d{4}-\d{2}-\d{2}")


def squashed(text: str) -> str:
    """A text as a figure is compared in it: no space, no emphasis, one minus."""
    return re.sub(r"[\s*\u00a0\u00ad]+", "", text).replace("\u2212", "-")


def section_of(readme: str) -> str:
    start = readme.index(SECTION)
    return readme[start : readme.find("\n## ", start + 1)]


def decimals(figure: str) -> int:
    return len(figure) - figure.index(".") - 1 if "." in figure else 0


def carried(figure: str, reports: dict[str, str]) -> list[str]:
    """The reports that carry a figure, as the README rounds it."""
    want = Decimal(figure.replace(" ", "").replace(",", ""))
    unit = Decimal(1).scaleb(-decimals(figure))
    found = []
    for name, text in reports.items():
        for match in IN_REPORT.finditer(text):
            if (
                Decimal(match.group().replace(",", "")).quantize(
                    unit, rounding=ROUND_HALF_UP
                )
                == want
            ):
                found.append(name)
                break
    return found


def assemble(root: Path = ROOT) -> tuple[list[dict], list[dict]]:
    """Every figure of the section with the reports that carry it, and those none does."""
    readme = (root / "README.md").read_text(encoding="utf-8")
    text = DATE.sub(" ", section_of(readme))
    for pattern, blank in PRICE:
        text = pattern.sub(blank, text)
    reports = {
        name: squashed((root / "docs" / "eval" / name).read_text(encoding="utf-8"))
        for name in REPORTS
    }
    figures, missing, seen = [], [], set()
    for match in FIGURE.finditer(text):
        figure = match.group()
        if figure in seen:
            continue
        seen.add(figure)
        carried_figure = IN_MS.get(figure, figure)
        found = carried(carried_figure, reports)
        row = {"figure": figure, "reports": found}
        if carried_figure != figure:
            row["report_writes"] = carried_figure
        (figures if found else missing).append(row)
    return figures, missing


def main(argv: list[str]) -> int:
    figures, missing = assemble()
    if "--json" in argv:
        json.dump(
            {"reports": REPORTS, "figures": figures, "not_carried": missing},
            sys.stdout,
            indent=1,
        )
        print()
    else:
        for row in figures:
            unit = (
                f" (the report writes {row['report_writes']})"
                if "report_writes" in row
                else ""
            )
            print(f"{row['figure']:>8}{unit}: {', '.join(row['reports'])}")
    for row in missing:
        print(
            f"README's «Quality and cost» quotes {row['figure']}: no report under docs/eval/ carries it",
            file=sys.stderr,
        )
    return 1 if missing else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
