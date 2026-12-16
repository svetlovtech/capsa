"""The CI script and the files it reads: the gate and, when it stands, the baseline. Run python3 scripts/test_eval_ci.py."""

import json
import os
import subprocess
import sys
import tempfile
from datetime import datetime, timedelta, timezone
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase, main
from unittest.mock import MagicMock, call, patch

import eval_ci
from eval_ci import (
    BASELINE,
    GATE,
    MODE,
    NIGHT_SECONDS,
    SET,
    SPLIT,
    VERDICT_ARTIFACT,
    ENTRY,
    environment,
    figures,
    header,
    noise,
    verdict,
    width,
)

ROOT = Path(__file__).resolve().parent.parent
REPORT = {
    "schema": 1,
    "at": "2026-12-16T19:04:05Z",
    "arm": {"mode": "vector", "configuration": {"CAPSA_EMBEDDINGS_MODEL": "a-model"}},
    "corpus": {"files": 5183, "concepts": 5183, "pending_chunks": 0},
    "import": {"wall_s": 12.34, "embedded": 6000, "failed": 0},
    "metrics": {"R@5": 0.5, "MRR@10": 0.25},
    "search_p50_ms": 45.67,
    "search_n": 300,
    "split": {"holdout": {"R@5": 0.5, "MRR@10": 0.25}},
}


class FilesTest(TestCase):
    def test_the_gate_judges_the_set_of_the_split_in_the_mode_of_the_script(self):
        gate = json.loads((ROOT / GATE).read_text(encoding="utf-8"))
        split = json.loads((ROOT / SPLIT).read_text(encoding="utf-8"))
        self.assertEqual(
            sorted(gate),
            [
                "arm",
                "decision",
                "max_drop_questions",
                "metric",
                "name",
                "schema",
                "set",
            ],
        )
        self.assertEqual(
            (gate["schema"], gate["set"], gate["arm"]), (1, split["set"], MODE)
        )
        self.assertEqual(gate["set"], SET)
        self.assertIn(gate["metric"], ("R@5", "MRR@10"))
        self.assertGreaterEqual(gate["max_drop_questions"], 0)
        self.assertTrue(gate["name"] and gate["decision"])

    def test_the_baseline_when_it_stands_names_the_gate_s_set_and_model(self):
        baseline = json.loads((ROOT / BASELINE).read_text(encoding="utf-8"))
        head = baseline["baseline"]
        self.assertEqual((head["set"], head["arm"]), (SET, MODE))
        self.assertEqual(
            head["model"], baseline["arm"]["configuration"]["CAPSA_EMBEDDINGS_MODEL"]
        )
        self.assertEqual(head["day"], baseline["at"][:10])
        self.assertEqual(len(baseline["rank"]), baseline["answerable"])
        self.assertEqual(baseline["corpus"]["pending_chunks"], 0)


class ReportTest(TestCase):
    def test_figures_are_aggregates_alone(self):
        text = figures(REPORT)
        self.assertIn("R@5 0.500, MRR@10 0.250", text)
        self.assertIn("holdout R@5 0.500", text)
        self.assertIn(
            "5183 files, 5183 concepts, 6000 chunks embedded, 0 failed, 0 pending", text
        )
        self.assertIn("import 12 s", text)
        self.assertIn("search p50 46 ms", text)

    def test_the_header_names_the_set_the_model_the_day_the_runner_and_the_job_s_time(
        self,
    ):
        bound = json.loads((ROOT / GATE).read_text(encoding="utf-8"))[
            "max_drop_questions"
        ]
        head = header(
            REPORT, "the noise measured: none; the bound is one question", 768, (0, 0)
        )
        self.assertEqual(
            sorted(head),
            [
                "arm",
                "bound_questions",
                "day",
                "job_seconds",
                "model",
                "noise_questions",
                "note",
                "ranks_moved",
                "runner",
                "set",
                "subset",
                "width",
            ],
        )
        self.assertEqual(
            head["subset"],
            {
                "seed": "capsa-eval-scifact",
                "documents": 5183,
                "chunks": 6000,
                "questions": 300,
            },
        )
        self.assertEqual(
            (head["set"], head["arm"], head["model"], head["day"]),
            (SET, MODE, "a-model", "2026-12-16"),
        )
        self.assertEqual(head["width"], 768)
        self.assertEqual((head["noise_questions"], head["ranks_moved"]), (0, 0))
        self.assertEqual(head["bound_questions"], bound)
        self.assertIsInstance(head["job_seconds"], int)
        self.assertIn("CPUs", head["runner"])

    def test_the_header_names_the_runner_the_job_gives_it(self):
        """A job names its runner in RUNNER_LABEL; without one the header says a local host
        and never a runner's name the job does not know."""
        with patch.dict("os.environ", {"RUNNER_LABEL": "Linux X64"}):
            named = header(REPORT, "", 768, (0, 0))["runner"]
        with patch.dict("os.environ", {}, clear=False):
            os.environ.pop("RUNNER_LABEL", None)
            nameless = header(REPORT, "", 768, (0, 0))["runner"]
        self.assertTrue(named.startswith("Linux X64 ("))
        self.assertTrue(nameless.startswith("a local host ("))


class SubsetTest(TestCase):
    """The part of the set the job asks: every document a question judges, the others by the seed, the index over
    them alone and the questions as they were."""

    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        whole = self.work / "set" / SET
        (whole / "corpus").mkdir(parents=True)
        self.names = [f"doc-{i:04x}.md" for i in range(12)]
        for name in self.names:
            (whole / "corpus" / name).write_text(f"# {name}\n", encoding="utf-8")
        lines = [
            "---",
            'okf_version: "0.3"',
            "title: SciFact",
            "---",
            "",
            "# SciFact",
            "",
        ]
        lines += [f"- [{name}]({name}) — a line" for name in self.names]
        (whole / "corpus" / "index.md").write_text(
            "\n".join(lines) + "\n", encoding="utf-8"
        )
        self.questions = [
            {
                "id": "1",
                "question": "a",
                "category": "beir",
                "gold": [f"{SET}/{self.names[3]}"],
            },
            {
                "id": "2",
                "question": "b",
                "category": "beir",
                "gold": [f"{SET}/{self.names[3]}", f"{SET}/{self.names[9]}"],
            },
            {"id": "3", "question": "c", "category": "beir", "gold": []},
        ]
        (whole / "questions.json").write_text(
            json.dumps(self.questions), encoding="utf-8"
        )
        patcher = patch.object(eval_ci, "SUBSET_DOCUMENTS", 6)
        patcher.start()
        self.addCleanup(patcher.stop)

    def kept(self):
        corpus = eval_ci.asked(self.work) / "corpus"
        return sorted(path.name for path in corpus.glob("doc-*.md"))

    def test_every_judged_document_stays_and_the_count_is_the_constant(self):
        self.assertEqual(eval_ci.subset(self.work), 6)
        kept = self.kept()
        self.assertEqual(len(kept), 6)
        self.assertIn(self.names[3], kept, "judged by two questions")
        self.assertIn(self.names[9], kept)

    def test_the_sample_is_the_same_under_the_seed_and_another_under_another(self):
        eval_ci.subset(self.work)
        first = self.kept()
        eval_ci.subset(self.work)
        self.assertEqual(self.kept(), first)
        with patch.object(eval_ci, "SUBSET_SEED", "another-seed"):
            eval_ci.subset(self.work)
        self.assertNotEqual(self.kept(), first)
        self.assertEqual(len(self.kept()), 6)

    def test_the_index_names_the_kept_documents_alone_and_the_questions_are_as_they_were(
        self,
    ):
        eval_ci.subset(self.work)
        part = eval_ci.asked(self.work)
        lines = (part / "corpus" / "index.md").read_text(encoding="utf-8").splitlines()
        self.assertEqual(
            lines[:7],
            ["---", 'okf_version: "0.3"', "title: SciFact", "---", "", "# SciFact", ""],
        )
        self.assertEqual(
            [ENTRY.search(line).group(1) for line in lines[7:]], self.kept()
        )
        self.assertEqual(
            json.loads((part / "questions.json").read_text(encoding="utf-8")),
            self.questions,
        )

    def test_few_documents_beside_the_judged_ones_all_stay(self):
        with patch.object(eval_ci, "SUBSET_DOCUMENTS", 50):
            self.assertEqual(eval_ci.subset(self.work), 12)
        self.assertEqual(self.kept(), self.names)

    def test_a_part_made_before_is_made_again_not_added_to(self):
        eval_ci.subset(self.work)
        with patch.object(eval_ci, "SUBSET_DOCUMENTS", 9):
            self.assertEqual(eval_ci.subset(self.work), 9)
        self.assertEqual(len(self.kept()), 9)


class NoiseTest(TestCase):
    """The noise of two runs on one head is the gate's own figure: what the second lost of the gate's metric
    over the holdout, and how many ranks moved."""

    def test_the_noise_is_read_from_the_gate_s_verdict_on_the_holdout(self):
        comparison = {
            "holdout": {
                "gate": {"drop_questions": 1.0, "regression": False},
                "rank_changed": 3,
            }
        }
        self.assertEqual(noise(comparison), (1.0, 3))
        comparison["holdout"]["gate"]["drop_questions"] = -2
        self.assertEqual(noise(comparison)[0], -2)


class WidthTest(TestCase):
    """A model is asked for the width it has: the client's default is another model's, and a model asked
    for a wider vector refuses every text."""

    def test_the_width_is_read_whatever_architecture_names_it(self):
        for info in (
            {"bert.embedding_length": 384, "general.name": "all-minilm"},
            {"nomic-bert.embedding_length": 768, "bert.embedding_length": 768},
            {"gemma3.embedding_length": 768},
            {"embedding_length": 1024},
        ):
            with self.subTest(info=tuple(info)):
                with patch.object(
                    eval_ci, "ollama", return_value={"model_info": info}
                ) as ask:
                    self.assertEqual(width("a-model"), list(info.values())[0])
                ask.assert_called_once_with(
                    "POST", "/api/show", {"model": "a-model"}, timeout=60
                )

    def test_a_model_whose_width_ollama_does_not_name_ends_the_job(self):
        for answer in (
            {},
            {"model_info": {"general.name": "a-model"}},
            {"model_info": None},
            [],
        ):
            with self.subTest(answer=answer):
                with patch.object(eval_ci, "ollama", return_value=answer):
                    with self.assertRaises(SystemExit):
                        width("a-model")

    def test_the_run_s_settings_ask_the_provider_for_the_model_s_own_width(self):
        db = eval_ci.Database("postgres://u:p@127.0.0.1:1/db")
        with patch.dict(
            "os.environ", {"ENV_FILE": "/a/file", "CAPSA_EMBEDDINGS_DIM": "1024"}
        ):
            env = environment(db, "a-model", 768)
        self.assertEqual(env["CAPSA_EMBEDDINGS_DIM"], "768")
        self.assertEqual(env["CAPSA_EMBEDDINGS_MODEL"], "a-model")
        self.assertEqual(env["CAPSA_DATABASE_URL"], db.url)
        self.assertEqual(env["CAPSA_EMBEDDINGS_QUERY_INSTRUCTION"], "")
        self.assertNotIn("ENV_FILE", env)


class VerdictTest(TestCase):
    """What a run that judged keeps for the pull request's check: the gate's word, under its model and its day."""

    def test_the_verdict_is_the_gate_s_exit_code_with_the_run_s_figures(self):
        comparison = {
            "holdout": {
                "gate": {"drop_questions": 2.0, "regression": True},
                "rank_changed": 4,
            }
        }
        document = verdict(REPORT, "a-model", 1, comparison)
        self.assertEqual(
            sorted(document),
            [
                "at",
                "drop_questions",
                "figures",
                "head",
                "job_seconds",
                "model",
                "ranks_moved",
                "schema",
                "verdict",
            ],
        )
        self.assertEqual(
            (
                document["verdict"],
                document["model"],
                document["at"],
                document["drop_questions"],
                document["ranks_moved"],
            ),
            ("red", "a-model", REPORT["at"], 2.0, 4),
        )
        self.assertIn("R@5 0.500", document["figures"])
        self.assertEqual((document["schema"], document["head"]), (1, ""))
        green = verdict(REPORT, "a-model", 0, None)
        self.assertEqual(
            (green["verdict"], green["drop_questions"], green["ranks_moved"]),
            ("green", None, None),
        )


class NightTest(TestCase):
    """A pull request's check reads the last night's verdict: the newest finished run that kept one — a run
    that kept none is passed over, and a pull request's run is never asked."""

    NOW = datetime(2026, 12, 16, 12, 0, tzinfo=timezone.utc)

    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.work = Path(tmp.name)
        self.runs = [
            {"databaseId": 3, "event": "schedule", "createdAt": "2026-12-16T02:17:00Z"},
            {"databaseId": 2, "event": "push", "createdAt": "2026-12-15T10:00:00Z"},
            {
                "databaseId": 1,
                "event": "pull_request",
                "createdAt": "2026-12-15T09:00:00Z",
            },
        ]
        self.kept = {
            2: {
                "schema": 1,
                "verdict": "green",
                "head": "abcdef0123",
                "model": "a-model",
                "at": "2026-12-16T02:40:00Z",
                "figures": "R@5 0.500",
            }
        }
        self.asked = []

        def gh(args, env=None, capture_output=None, text=None, check=None):
            if args[:3] == ["gh", "run", "list"]:
                return subprocess.CompletedProcess(
                    args, 0, stdout=json.dumps(self.runs), stderr=""
                )
            run = int(args[3])
            self.asked.append(run)
            if run not in self.kept:
                return subprocess.CompletedProcess(
                    args, 1, stdout="", stderr="no artifact"
                )
            into = Path(args[args.index("-D") + 1])
            into.mkdir(parents=True, exist_ok=True)
            (into / "verdict.json").write_text(
                json.dumps(self.kept[run]), encoding="utf-8"
            )
            return subprocess.CompletedProcess(args, 0, stdout="", stderr="")

        for patcher in (
            patch.object(eval_ci.subprocess, "run", side_effect=gh),
            patch.dict("os.environ", {"GH_TOKEN": "the-job-s-token"}),
        ):
            patcher.start()
            self.addCleanup(patcher.stop)

    def read(self, now=NOW):
        read_night = eval_ci.night
        with (
            patch("builtins.print") as printed,
            patch.object(
                sys, "argv", ["eval_ci.py", "night", "--work", str(self.work)]
            ),
            patch.object(
                eval_ci, "night", side_effect=lambda work: read_night(work, now)
            ),
        ):
            with self.assertRaises(SystemExit) as stopped:
                eval_ci.main()
        return stopped.exception.code, [c.args[0] for c in printed.call_args_list]

    def test_a_green_verdict_younger_than_a_night_stands(self):
        code, lines = self.read()
        self.assertEqual((code, self.asked), (0, [3, 2]))
        self.assertEqual(VERDICT_ARTIFACT, "eval-verdict")
        self.assertTrue(lines[0].endswith("it stands"))
        self.assertIn("green on abcdef01 under a-model", lines[0])

    def test_a_red_verdict_does_not_stand(self):
        self.kept[2]["verdict"] = "red"
        code, lines = self.read()
        self.assertEqual((code, self.asked), (1, [3, 2]))
        self.assertTrue(lines[0].endswith("it does not stand"))

    def test_a_verdict_older_than_a_night_does_not_stand(self):
        # The verdict was kept at 02:40; at the hour of the test it is 9 h 20 min old.
        edge = self.NOW + timedelta(seconds=NIGHT_SECONDS - 33600)
        self.assertEqual(self.read(edge - timedelta(minutes=1))[0], 0)
        self.assertEqual(self.read(edge + timedelta(minutes=1))[0], 1)

    def test_no_verdict_at_all_is_another_answer(self):
        self.kept.clear()
        code, lines = self.read()
        self.assertEqual((code, self.asked), (3, [3, 2]))
        self.assertIn("the pull request asks the set itself", lines[0])


class WatchedTest(TestCase):
    """A command the job stands or falls with is looked at while it runs: a failed run leaves no chunk to
    read after it, so the last look that saw a vector is printed with the failure."""

    def child(self, code, looks):
        self.db = MagicMock()
        self.db.sql.side_effect = [
            subprocess.CompletedProcess(
                ["psql"],
                0,
                stdout=text,
                stderr=text.strip() and "ERROR:  value out of range: overflow\n" or "",
            )
            for text in looks
        ]
        wait = MagicMock(
            side_effect=[subprocess.TimeoutExpired("capsa", 10)] * len(looks) + [code]
        )
        popen = MagicMock(return_value=MagicMock(wait=wait))
        patcher = patch.object(eval_ci.subprocess, "Popen", popen)
        patcher.start()
        self.addCleanup(patcher.stop)
        with patch("builtins.print") as printed:
            answered = eval_ci.watched(["capsa"], {}, self.db)
        return answered, [c.args[0] for c in printed.call_args_list]

    def test_a_failed_run_prints_the_last_look_that_saw_a_vector(self):
        code, lines = self.child(
            1,
            [
                "chunks | 10 | 384 | 1.25 | 0\n",
                "chunks | 0 |  |  |  \n",
                "chunks | 7608 | 384 | 9e+37 | 0\n",
            ],
        )
        self.assertEqual(code, 1)
        self.assertEqual(self.db.sql.call_count, 3)
        self.assertTrue(lines[0].endswith("(counts and magnitudes)"))
        self.assertEqual(
            lines[1:],
            [
                "chunks | 7608 | 384 | 9e+37 | 0\n",
                "ERROR:  value out of range: overflow\n",
            ],
        )

    def test_a_run_that_ends_well_or_whose_looks_saw_nothing_prints_nothing(self):
        code, lines = self.child(0, ["chunks | 7608 | 384 | 1.25 | 0\n"])
        self.assertEqual((code, lines), (0, []))
        code, lines = self.child(1, ["chunks | 0 |  |  |  \n"])
        self.assertEqual((code, lines), (1, []))


class FlowTest(TestCase):
    """The three commands end to end over fakes: no server, no Ollama and no capsa is asked."""

    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.work = self.root / "work"
        self.baseline = self.root / "baselines" / "scifact-vector.json"
        self.db = MagicMock()
        self.db.url = "postgres://u:p@127.0.0.1:1/db"
        database = MagicMock()
        database.start.return_value = self.db
        comparison = {
            "holdout": {
                "gate": {"drop_questions": 1.0, "regression": False},
                "rank_changed": 3,
            }
        }
        # subprocess.run's answer: the comparison as the CLI wrote it and its exit code.
        self.answer = MagicMock(returncode=0, stderr="", stdout=json.dumps(comparison))
        self.done = MagicMock(return_value=self.answer)
        for patcher in (
            patch.object(eval_ci, "Database", database),
            patch.object(eval_ci, "BASELINE", self.baseline),
            patch.object(eval_ci, "steps", []),
            patch.object(eval_ci, "wait_for_ollama"),
            patch.object(eval_ci, "prepare"),
            patch.object(eval_ci, "subset", return_value=1200),
            patch.object(eval_ci, "pull"),
            patch.object(eval_ci, "width", return_value=768),
            patch.object(eval_ci, "doctor"),
            patch.object(eval_ci.subprocess, "run", self.done),
        ):
            patcher.start()
            self.addCleanup(patcher.stop)
        self.environ = patch.dict(
            "os.environ",
            {
                "CAPSA_EMBEDDINGS_MODEL": "the-model",
                "CAPSA_EMBEDDINGS_DIM": "1024",
                "GITHUB_STEP_SUMMARY": str(self.root / "summary.md"),
            },
        )
        self.environ.start()
        self.addCleanup(self.environ.stop)

    def run_script(self, *words, runs=None):
        """main() under its fakes: every run of the set answers the next document of runs."""
        same = lambda capsa, env, work, model, db=None: dict(REPORT)  # noqa: E731
        queue = list(runs) if runs is not None else [same, same]

        def next_run(capsa, env, work, model, db=None):
            """The real ask writes the run's document under the work directory; a run that is refused writes none."""
            document = queue.pop(0)(capsa, env, work, model)
            out = work / "out" / model
            out.mkdir(parents=True, exist_ok=True)
            (out / "last.json").write_text(json.dumps(document), encoding="utf-8")
            return document

        with (
            patch.object(eval_ci, "ask", side_effect=next_run) as asked,
            patch.object(
                sys,
                "argv",
                ["eval_ci.py", *words, "--bin", "/a/capsa", "--work", str(self.work)],
            ),
        ):
            try:
                eval_ci.main()
            except SystemExit as stopped:
                return asked, stopped.code
        return asked, None

    def test_the_gate_asks_once_and_exits_by_the_cli_s_verdict(self):
        asked, code = self.run_script("gate")
        self.assertEqual((asked.call_count, code), (1, 0))
        env = asked.call_args.args[1]
        self.assertEqual(
            (env["CAPSA_EMBEDDINGS_MODEL"], env["CAPSA_EMBEDDINGS_DIM"]),
            ("the-model", "768"),
        )
        self.assertEqual(
            self.done.call_args.args[0][:4],
            ["/a/capsa", "eval", "compare", str(self.baseline)],
        )
        self.db.empty.assert_not_called()
        self.assertFalse(self.baseline.exists())
        summary = (self.root / "summary.md").read_text(encoding="utf-8")
        self.assertIn("| compare | 0 |", summary)
        kept = json.loads(
            (Path(tempfile.gettempdir()) / "capsa-eval-verdict.json").read_text(
                encoding="utf-8"
            )
        )
        self.assertEqual(
            (kept["verdict"], kept["model"], kept["drop_questions"]),
            ("green", "the-model", 1.0),
        )

    def test_the_baseline_is_asked_twice_and_names_the_noise_and_the_bound(self):
        second = dict(REPORT, at="2026-12-16T19:05:05Z")
        asked, _ = self.run_script(
            "baseline",
            "--note",
            "two runs, one head",
            runs=[lambda *a, **k: dict(REPORT), lambda *a, **k: second],
        )
        self.assertEqual(asked.call_count, 2)
        self.db.empty.assert_called_once()
        document = json.loads(self.baseline.read_text(encoding="utf-8"))
        head = document["baseline"]
        self.assertEqual(
            (head["noise_questions"], head["ranks_moved"], head["bound_questions"]),
            (
                1.0,
                3,
                json.loads((ROOT / GATE).read_text(encoding="utf-8"))[
                    "max_drop_questions"
                ],
            ),
        )
        self.assertEqual(head["note"], "two runs, one head")
        self.assertEqual(document["at"], REPORT["at"])

    def test_no_baseline_is_written_when_the_second_run_falls_outside_the_bound(self):
        self.answer.returncode = 1
        asked, code = self.run_script("baseline")
        self.assertEqual(asked.call_count, 2)
        self.assertIn("no baseline is written", str(code))
        self.assertFalse(self.baseline.exists())

    def test_the_candidates_are_asked_each_under_its_own_width_and_a_refused_one_stops_none(
        self,
    ):
        widths = {"one": 384, "two": 768}

        def refused(*args, **kwargs):
            raise subprocess.CalledProcessError(1, "capsa")

        with patch.object(eval_ci, "width", side_effect=lambda model: widths[model]):
            with patch("builtins.print") as printed:
                asked, _ = self.run_script(
                    "measure",
                    "one",
                    "two",
                    runs=[refused, lambda *a, **k: dict(REPORT)],
                )
        self.assertEqual(asked.call_args_list[0].args[1]["CAPSA_EMBEDDINGS_DIM"], "384")
        self.assertEqual(asked.call_args_list[1].args[1]["CAPSA_EMBEDDINGS_DIM"], "768")
        self.assertIn(
            "== one: the run failed (1)", [c.args[0] for c in printed.call_args_list]
        )
        self.db.close.assert_called()

    def test_a_run_that_fails_in_the_database_is_followed_by_what_the_database_says(
        self,
    ):
        """The store answers a failed statement by its SQLSTATE alone; the job reads the server itself — the
        vectors' counts and magnitudes, and the message of the pass's statement where it overflows."""

        def refused(*args, **kwargs):
            raise subprocess.CalledProcessError(1, "capsa")

        self.db.sql.return_value = subprocess.CompletedProcess(
            ["psql"],
            0,
            stdout="chunks | 7608 | 384 | 1.25 | 0\n",
            stderr="ERROR:  value out of range: overflow\n",
        )
        with (
            patch("builtins.print") as printed,
            self.assertRaises(subprocess.CalledProcessError),
        ):
            self.run_script("gate", runs=[refused])
        self.assertEqual(self.db.sql.call_args.args, (eval_ci.DIAGNOSTIC,))
        lines = [c.args[0] for c in printed.call_args_list]
        self.assertIn(
            "== the database after the failed run (counts and magnitudes)", lines
        )
        self.assertIn("chunks | 7608 | 384 | 1.25 | 0\n", lines)
        self.assertIn("ERROR:  value out of range: overflow\n", lines)
        self.db.close.assert_called()


if __name__ == "__main__":
    main()
