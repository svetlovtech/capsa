"""Regression tests for evidence alignment. Run python3 scripts/test_locomo.py."""
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase, main

from locomo import make_questions, write_sessions


class SessionEvidenceTest(TestCase):
    def test_session_comes_from_the_turn_and_audit_precedes_gold(self):
        sample = {
            "sample_id": "conv-85",
            "conversation": {
                "speaker_a": "Alex", "speaker_b": "Sam",
                "session_1_date_time": "1 June", "session_2_date_time": "8 June",
                "session_1": [{"dia_id": "D1:2", "speaker": "Alex", "text": "Ready?"}],
                "session_2": [{"dia_id": "D2:1", "speaker": "Sam", "text": "Yes."}],
            },
            "qa": [
                {"category": 2, "question": "When?", "evidence": ["D1:2"]},
                {"category": 5, "question": "Unanswerable?", "evidence": ["D1:2"]},
                {"category": 3, "question": "Uncited?", "evidence": []},
            ],
        }
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            turns = write_sessions(root, sample)
            relative = Path("corpus/conv-85/session-02.md")
            doc = (root / "pooled" / relative).read_text(encoding="utf-8")
            self.assertEqual(doc, (root / "groups/conv-85" / relative).read_text(encoding="utf-8"))
            self.assertIn('x-locomo-date: "8 June"', doc)
            self.assertIn("# Alex and Sam — 8 June", doc)
        fix = {"locomo_0_qa0": {"category": 2, "question": "When?", "correct_evidence": ["D2:1"]}}
        excluded = []
        qs = make_questions(sample, 0, turns, fix, excluded)
        self.assertEqual(fix, {})
        self.assertEqual([q["gold"] for q in qs], [["locomo/conv-85/session-02.md"], []])
        self.assertEqual(excluded, ["locomo_0_qa2"])
        with self.assertRaisesRegex(ValueError, "dataset and audit disagree"):
            make_questions(sample, 0, turns, {"locomo_0_qa0": {"question": "Another question"}}, [])


if __name__ == "__main__":
    main()
