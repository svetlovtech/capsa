#!/usr/bin/env python3
"""The figures of README's «Quality and cost», assembled from the reports under docs/eval/.

The tree keeps no JSON of a run: what a public number rests on is the report that
measured it. Of the reports, nine are read — the ones that section links for its
numbers: helixdb.md, rerank.md, fts_bm25.md, resources.md, public_benchmark.md,
presets.md, agentops_okf.md and models.md, and journal 040, the record in the tree of
the cosine between the hosted service and the local weights of the default model (a
path relative to docs/eval/). Every figure of the section is named here with the
reports that carry it: a decimal as the README rounds it, a thousands separator
dropped, a latency the report gives in milliseconds. A figure no report carries
fails the run — unless it is not a report's to hold (a price, a date, a pointer
into a document: blanked before the figures are read; or one of NOT_A_REPORTS,
each with its reason). Which report a figure comes from, in the report's own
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
    "models.md",
    "../journal/040-2026-12-06-the-default-model-is-pplx-embed-v2.md",
)
# Figures of the section that no page of the tree measured: what another's page
# claims, or a step's report that is not a page of the tree. Blank like a price,
# and say why. A figure here that the section no longer quotes fails the run, so
# the list does not outlive its figures; one that a page of the tree comes to
# carry leaves it.
NOT_A_REPORTS = {
    "0.005": "Supermemory's billing page — its claim, the unit in the table's header",
    "34.7": "Helixir's design rationale, read from its repository — its claim",
    "218": "tokens a chunk under recipe v1 through one hosted router — a step's report, not a page of the tree",
    "1.26": "the same pass's tokens: 218 a chunk over 5,758",
    "0.0126": "the same pass's price: 1.26 M tokens at 0.010 USD a 1M",
    "389": "a consolidation pass's seconds — a step's report, not a page of the tree",
}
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
# A pointer into a document ("§3.10") is not a figure.
POINTER = re.compile(r"§\d+(?:\.\d+)*")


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


def _blank(match: re.Match, excused: set) -> str:
    """A figure NOT_A_REPORTS names, as a space — and named once in excused."""
    excused.add(match.group())
    return " " if match.group() in NOT_A_REPORTS else match.group()


def assemble(root: Path = ROOT) -> tuple[list[dict], list[dict], list[str]]:
    """Every figure of the section with the reports that carry it, those none does,
    and the figures of NOT_A_REPORTS the section no longer quotes."""
    readme = (root / "README.md").read_text(encoding="utf-8")
    text = DATE.sub(" ", section_of(readme))
    for pattern, blank in PRICE:
        text = pattern.sub(blank, text)
    text = POINTER.sub(" ", text)
    excused = set()
    text = FIGURE.sub(lambda m: _blank(m, excused), text)
    reports = {
        name: squashed((root / "docs" / "eval" / name).read_text(encoding="utf-8"))
        for name in REPORTS
    }
    figures, missing, seen = [], [], set()
    for match in FIGURE.finditer(text):
        figure = match.group()
        if figure in seen or figure in NOT_A_REPORTS:
            continue
        seen.add(figure)
        carried_figure = IN_MS.get(figure, figure)
        found = carried(carried_figure, reports)
        row = {"figure": figure, "reports": found}
        if carried_figure != figure:
            row["report_writes"] = carried_figure
        (figures if found else missing).append(row)
    return figures, missing, sorted(set(NOT_A_REPORTS) - excused)


def main(argv: list[str]) -> int:
    figures, missing, unquoted = assemble()
    if "--json" in argv:
        json.dump(
            {
                "reports": REPORTS,
                "figures": figures,
                "not_carried": missing,
                "not_a_reports": NOT_A_REPORTS,
                "unquoted": unquoted,
            },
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
    for figure, why in sorted(NOT_A_REPORTS.items()):
        print(
            f"{figure:>8} (not a report's to hold: {why})",
            file=sys.stderr,
        )
    for row in missing:
        print(
            f"README's «Quality and cost» quotes {row['figure']}: no report under docs/eval/ carries it",
            file=sys.stderr,
        )
    for figure in unquoted:
        print(
            f"NOT_A_REPORTS names {figure}, which README's «Quality and cost» no longer quotes: drop it",
            file=sys.stderr,
        )
    return 1 if missing or unquoted else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
