"""The writer of `scripts/public_benchmark.py prepare`, on made-up records: no archive, and no network
but the loopback server of the download-retry tests. Run python3 scripts/test_public_benchmark.py."""

import hashlib
import http.server
import tempfile
import threading
from http.client import HTTPException
from pathlib import Path
from urllib.error import HTTPError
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


class _ScriptedArchiveServer:
    """One HTTP server on a free loopback port whose answers the test writes as a script: every request
    pops the next step — the string "cut" closes the connection without an answer, a pair of a status
    code and a body is that answer, the pair "cut-body" and a body writes half of that body under
    chunked framing and closes the connection — a cut read the client's HTTP layer answers itself —
    and the pair "cut-length" and a body names the whole body's length in its Content-Length, writes
    half of it and closes the connection — a cut the bounded read swallows without an error.
    The paths it was asked for stay in `requests`."""

    def __init__(self):
        self.script = []
        self.requests = []
        self._httpd = None
        self._thread = None

    def start(self):
        outer = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                outer.requests.append(self.path)
                step = outer.script.pop(0) if outer.script else None
                if step == "cut":
                    self.close_connection = True
                    return
                if isinstance(step, tuple) and step[0] == "cut-body":
                    half = step[1][: len(step[1]) // 2]
                    self.send_response(200)
                    self.send_header("Content-Type", "application/zip")
                    self.send_header("Transfer-Encoding", "chunked")
                    self.end_headers()
                    self.wfile.write(f"{len(half):x}\r\n".encode("ascii") + half + b"\r\n")
                    self.close_connection = True
                    return
                if isinstance(step, tuple) and step[0] == "cut-length":
                    half = step[1][: len(step[1]) // 2]
                    self.send_response(200)
                    self.send_header("Content-Type", "application/zip")
                    self.send_header("Content-Length", str(len(step[1])))
                    self.end_headers()
                    self.wfile.write(half)
                    self.close_connection = True
                    return
                if step is None:
                    self.send_error(500)
                    return
                code, body = step
                self.send_response(code)
                self.send_header("Content-Type", "application/zip")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        self._httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self._thread = threading.Thread(target=self._httpd.serve_forever, daemon=True)
        self._thread.start()

    def stop(self):
        self._httpd.shutdown()
        self._httpd.server_close()
        self._thread.join()

    @property
    def base(self):
        return f"http://127.0.0.1:{self._httpd.server_address[1]}"


class DownloadRetryTest(TestCase):
    """The download of `archive_for` asks again on what a bad minute of the archive server answers: a
    connection cut without an answer, a 5xx, a body cut before its end and a body short of its declared
    Content-Length take another attempt from a fresh partial file — the waits patched to nothing here,
    the real ones the RETRY_DELAYS of the script; a 4xx, an archive off the pinned SHA-256 and a body
    that fills its declared length answer at once, one request seen."""

    ARCHIVE = b"capsa public benchmark: a tiny archive made for the retry test\n"

    def setUp(self):
        server = _ScriptedArchiveServer()
        server.start()
        self.addCleanup(server.stop)
        self.server = server
        saved = (bench.BASE, bench.DATASETS, bench.RETRY_DELAYS)
        bench.BASE = server.base
        bench.DATASETS = {"retryset": (hashlib.sha256(self.ARCHIVE).hexdigest(), 1, 1)}
        bench.RETRY_DELAYS = (0.0, 0.0)
        self.addCleanup(setattr, bench, "RETRY_DELAYS", saved[2])
        self.addCleanup(setattr, bench, "DATASETS", saved[1])
        self.addCleanup(setattr, bench, "BASE", saved[0])

    def test_a_cut_connection_and_a_5xx_take_another_attempt_and_the_third_lands(self):
        self.server.script = ["cut", (503, b"slow down"), (200, self.ARCHIVE)]
        with tempfile.TemporaryDirectory() as cache:
            made = bench.archive_for("retryset", Path(cache))
            self.assertEqual(made.read_bytes(), self.ARCHIVE)
        self.assertEqual(self.server.requests, ["/retryset.zip"] * 3)

    def test_a_body_cut_before_its_end_takes_another_attempt(self):
        self.server.script = [("cut-body", self.ARCHIVE), (200, self.ARCHIVE)]
        with tempfile.TemporaryDirectory() as cache:
            made = bench.archive_for("retryset", Path(cache))
            self.assertEqual(made.read_bytes(), self.ARCHIVE)
        self.assertEqual(self.server.requests, ["/retryset.zip"] * 2)

    def test_a_body_short_of_its_declared_length_takes_another_attempt(self):
        # The Content-Length names the whole archive, half of it is written and the connection
        # closes: the copy ends without an error (the bounded read answers a short read and then
        # an empty one), so the copy is measured against the declared length and the attempt fails
        # as a transport one does — the next attempt reads the whole archive.
        self.server.script = [("cut-length", self.ARCHIVE), (200, self.ARCHIVE)]
        with tempfile.TemporaryDirectory() as cache:
            made = bench.archive_for("retryset", Path(cache))
            self.assertEqual(made.read_bytes(), self.ARCHIVE)
        self.assertEqual(self.server.requests, ["/retryset.zip"] * 2)

    def test_a_body_that_fills_its_declared_length_but_differs_from_the_pin_is_not_retried(self):
        # The bytes equal the declared length: the length check passes them, the break stands and
        # the digest's ValueError answers after one request — the pin is never retried.
        self.server.script = [(200, self.ARCHIVE)]
        bench.DATASETS = {"retryset": ("0" * 64, 1, 1)}
        with tempfile.TemporaryDirectory() as cache:
            with self.assertRaises(ValueError):
                bench.archive_for("retryset", Path(cache))
        self.assertEqual(self.server.requests, ["/retryset.zip"])

    def test_three_short_bodies_exhaust_the_attempts_and_the_error_names_the_two_counts(self):
        # Three cut-length answers in a row: every attempt is measured short of the declared
        # length and asked again, and at exhaustion the last error surfaces — its text carries
        # the two counts, the numbers the server's step declares, and no bytes of the archive.
        self.server.script = [("cut-length", self.ARCHIVE)] * 3
        with tempfile.TemporaryDirectory() as cache:
            with self.assertRaises(HTTPException) as raised:
                bench.archive_for("retryset", Path(cache))
        half = len(self.ARCHIVE) // 2
        self.assertIn(f"{half} of {len(self.ARCHIVE)} bytes", str(raised.exception))
        self.assertEqual(self.server.requests, ["/retryset.zip"] * 3)

    def test_a_4xx_answers_at_once(self):
        self.server.script = [(404, b"no such set")]
        with tempfile.TemporaryDirectory() as cache:
            with self.assertRaises(HTTPError) as raised:
                bench.archive_for("retryset", Path(cache))
            self.assertEqual(raised.exception.code, 404)
        self.assertEqual(self.server.requests, ["/retryset.zip"])

    def test_an_archive_off_the_pin_answers_at_once(self):
        self.server.script = [(200, self.ARCHIVE)]
        bench.DATASETS = {"retryset": ("0" * 64, 1, 1)}
        with tempfile.TemporaryDirectory() as cache:
            with self.assertRaises(ValueError):
                bench.archive_for("retryset", Path(cache))
        self.assertEqual(self.server.requests, ["/retryset.zip"])


if __name__ == "__main__":
    main()
