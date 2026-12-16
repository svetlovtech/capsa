"""The CI script and the files it reads: the gate and, when it stands, the baseline. Run python3 scripts/test_eval_ci.py."""

import json
from pathlib import Path
from unittest import TestCase, main

from eval_ci import BASELINE, GATE, MODE, SET, SPLIT, figures, header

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
        head = header(REPORT, "the noise measured: none; the bound is one question")
        self.assertEqual(
            sorted(head),
            ["arm", "day", "job_seconds", "model", "note", "runner", "set"],
        )
        self.assertEqual(
            (head["set"], head["arm"], head["model"], head["day"]),
            (SET, MODE, "a-model", "2026-12-16"),
        )
        self.assertIsInstance(head["job_seconds"], int)
        self.assertIn("CPUs", head["runner"])


if __name__ == "__main__":
    main()
