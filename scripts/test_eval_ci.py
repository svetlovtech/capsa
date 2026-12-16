"""The CI script and the files it reads: the gate and, when it stands, the baseline. Run python3 scripts/test_eval_ci.py."""

import json
from pathlib import Path
from unittest import TestCase, main
from unittest.mock import patch

import eval_ci
from eval_ci import BASELINE, GATE, MODE, SET, SPLIT, environment, figures, header, noise, width

ROOT = Path(__file__).resolve().parent.parent
REPORT = {
    "schema": 1,
    "at": "2026-12-16T19:04:05Z",
    "arm": {"mode": "vector", "configuration": {"CAPSA_EMBEDDINGS_MODEL": "a-model"}},
    "corpus": {"files": 5183, "concepts": 5183, "pending_chunks": 0},
    "import": {"wall_s": 12.34, "embedded": 6000, "failed": 0},
    "metrics": {"R@5": 0.5, "MRR@10": 0.25},
    "search_p50_ms": 45.67,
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
        path = ROOT / BASELINE
        if not path.exists():
            self.skipTest(
                "the baseline is made by the job and committed after its first run"
            )
        baseline = json.loads(path.read_text(encoding="utf-8"))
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
        bound = json.loads((ROOT / GATE).read_text(encoding="utf-8"))["max_drop_questions"]
        head = header(REPORT, "the noise measured: none; the bound is one question", 768, (0, 0))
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
                "width",
            ],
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


class NoiseTest(TestCase):
    """The noise of two runs on one head is the gate's own figure: what the second lost of the gate's metric
    over the holdout, and how many ranks moved."""

    def test_the_noise_is_read_from_the_gate_s_verdict_on_the_holdout(self):
        comparison = {
            "holdout": {"gate": {"drop_questions": 1.0, "regression": False}, "rank_changed": 3}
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
                with patch.object(eval_ci, "ollama", return_value={"model_info": info}) as ask:
                    self.assertEqual(width("a-model"), list(info.values())[0])
                ask.assert_called_once_with("POST", "/api/show", {"model": "a-model"}, timeout=60)

    def test_a_model_whose_width_ollama_does_not_name_ends_the_job(self):
        for answer in ({}, {"model_info": {"general.name": "a-model"}}, {"model_info": None}, []):
            with self.subTest(answer=answer):
                with patch.object(eval_ci, "ollama", return_value=answer):
                    with self.assertRaises(SystemExit):
                        width("a-model")

    def test_the_run_s_settings_ask_the_provider_for_the_model_s_own_width(self):
        db = eval_ci.Database("postgres://u:p@127.0.0.1:1/db")
        with patch.dict("os.environ", {"ENV_FILE": "/a/file", "CAPSA_EMBEDDINGS_DIM": "1024"}):
            env = environment(db, "a-model", 768)
        self.assertEqual(env["CAPSA_EMBEDDINGS_DIM"], "768")
        self.assertEqual(env["CAPSA_EMBEDDINGS_MODEL"], "a-model")
        self.assertEqual(env["CAPSA_DATABASE_URL"], db.url)
        self.assertEqual(env["CAPSA_EMBEDDINGS_QUERY_INSTRUCTION"], "")
        self.assertNotIn("ENV_FILE", env)


if __name__ == "__main__":
    main()
