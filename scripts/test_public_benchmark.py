"""The writer of `scripts/public_benchmark.py prepare`, on made-up records: no archive, no network.
Run python3 scripts/test_public_benchmark.py."""

from pathlib import Path
from unittest import TestCase, main

import public_benchmark as bench

ROOT = Path(__file__).resolve().parent.parent
# The committed directory testdata/beir-shape is what the writer makes of RECORDS: the product's own tests
# import it and lint it, and this test keeps it from drifting from the writer. Its index is SciFact's; the
# documents are made up — what those tests need is the shape of a prepared set, not a set.
SHAPE = ROOT / "testdata" / "beir-shape" / "corpus"
SET = "scifact"
RECORDS = [
    {
        "_id": "amber-1",
        "title": "Amber preserves a wing for forty million years",
        "text": "A wing inside a Baltic amber piece keeps its veins and its colour. The piece was cut in\n"
        "two, and each half was imaged from above.",
    },
    {
        "_id": "Basalt-2",
        "title": "Basalt under a wet `climate`: what the [core] shows",
        "text": "| depth | water |\n|---|---|\n| 10 m | 3 % |\n\nA core of basalt holds less water than a core of\n"
        "limestone: 3 % against 11 %, at every depth but the first.",
    },
    {
        "_id": "cinder-3",
        "title": "  ",
        "text": "Cinder from a charcoal kiln carries no seed: nine samples, none that grew.",
    },
]
PATHS = [f"doc-{row['_id'].lower()}" for row in RECORDS]


class ConceptTest(TestCase):
    def test_a_record_of_each_set_is_one_concept_whose_bytes_do_not_change(self):
        # NFCorpus's title is a site's headline and its text a short note; SciFact's is a paper's title
        # and its text an abstract. Both come as one concept, and the same record gives the same bytes.
        for row in RECORDS:
            with self.subTest(row["_id"]):
                made = bench.concept(row)
                self.assertEqual(made, bench.concept(row))
                self.assertTrue(made.startswith(b"---\ntype: Document\n"))
                self.assertTrue(made.endswith(b"\n"), "a file ends with one newline")

    def test_the_frontmatter_names_the_type_the_title_and_the_description(self):
        made = bench.concept(RECORDS[0]).decode()
        frontmatter, body = made.split("\n---\n", 1)[0], made.split("\n---\n", 1)[1]
        self.assertEqual(
            frontmatter,
            "---\ntype: Document\n"
            'title: "Amber preserves a wing for forty million years"\n'
            'description: "A wing inside a Baltic amber piece keeps its veins and its colour. The piece '
            'was cut in"',
        )
        self.assertEqual(
            body,
            "\n# Amber preserves a wing for forty million years\n\nA wing inside a Baltic amber piece "
            "keeps its veins and its colour. The piece was cut in\ntwo, and each half was imaged from above.\n",
        )

    def test_the_first_line_of_prose_is_the_description_cut_to_200_characters(self):
        # A table row is not prose: the line after the table is. The cut is by characters, at no word.
        made = bench.concept(RECORDS[1]).decode()
        self.assertIn(
            'description: "A core of basalt holds less water than a core of', made
        )
        self.assertNotIn("3 % |", made.split("\n---\n", 1)[0])
        long = {"title": "A title", "text": "x" * 250}
        self.assertIn(
            'description: "' + "x" * 200 + '"\n', bench.concept(long).decode()
        )

    def test_a_bracket_a_quote_and_a_code_point_read_back_as_one_value(self):
        made = bench.concept(RECORDS[1]).decode()
        self.assertIn(
            'title: "Basalt under a wet `climate`: what the [core] shows"\n', made
        )
        self.assertEqual(bench.scalar('a "b" \\ c'), '"a \\"b\\" \\\\ c"')
        self.assertEqual(
            bench.scalar("x\x07\u2028\u0085\u2029y"), '"x\\u0007\\u2028\\u0085\\u2029y"'
        )
        self.assertEqual(bench.scalar("Ångström—ünïcode"), '"Ångström—ünïcode"')

    def test_no_title_means_no_heading_and_no_description_means_no_key(self):
        made = bench.concept(RECORDS[2]).decode()
        self.assertEqual(
            made,
            "---\ntype: Document\n"
            'description: "Cinder from a charcoal kiln carries no seed: nine samples, none that grew."\n'
            "---\n\nCinder from a charcoal kiln carries no seed: nine samples, none that grew.\n",
        )
        bare = bench.concept({"title": "", "text": "# A heading alone\n| a |"})
        self.assertEqual(
            bare, b"---\ntype: Document\n---\n\n# A heading alone\n| a |\n"
        )


class IndexTest(TestCase):
    def concepts(self):
        return [
            (path, row["title"].strip(), bench.prose_line(row["text"].strip()))
            for path, row in zip(PATHS, RECORDS)
        ]

    def test_the_index_declares_the_version_and_lists_every_concept_once(self):
        made = bench.index(SET, self.concepts()).decode()
        self.assertTrue(made.startswith('---\nokf_version: "0.3"\ntitle: "SciFact"\n'))
        entries = [line for line in made.splitlines() if line.startswith("- [")]
        self.assertEqual(len(entries), 3)
        self.assertTrue(
            entries[0].startswith(
                "- [Amber preserves a wing for forty million years](doc-amber-1.md) — "
            )
        )
        # A title with no description has an entry without one; a concept with no title is named by its file.
        self.assertEqual(
            entries[2],
            "- [doc-cinder-3](doc-cinder-3.md) — Cinder from a charcoal kiln carries "
            "no seed: nine samples, none that grew.",
        )

    def test_no_entry_holds_a_bracket_that_would_end_or_start_a_link(self):
        made = bench.index(
            SET, [("doc-e1", "a [b] c", "[d](e.md) f"), ("doc-e2", "", "")]
        ).decode()
        self.assertEqual(
            made.splitlines()[-2:],
            ["- [a (b) c](doc-e1.md) — (d)(e.md) f", "- [doc-e2](doc-e2.md)"],
        )
        self.assertEqual(
            made,
            bench.index(
                SET, [("doc-e1", "a [b] c", "[d](e.md) f"), ("doc-e2", "", "")]
            ).decode(),
        )

    def test_the_committed_directory_is_what_the_writer_makes(self):
        for path, row in zip(PATHS, RECORDS):
            self.assertEqual(
                (SHAPE / f"{path}.md").read_bytes(), bench.concept(row), path
            )
        self.assertEqual(
            (SHAPE / "index.md").read_bytes(), bench.index(SET, self.concepts())
        )


if __name__ == "__main__":
    main()
