"""Regression tests for evidence alignment. Run python3 scripts/test_locomo.py."""
import random
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase, main

from locomo import (
    context_of,
    estimate,
    make_questions,
    sessions_of,
    stratified,
    verdict_of,
    window_of,
    write_sessions,
)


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


class JudgeArmTest(TestCase):
    """The three arms' contexts, the sample and the judge's reading of a reply: no model, no network."""

    def test_the_arms_contexts(self):
        docs = {
            "conv-1/session-01": "a" * 400,
            "conv-1/session-02": "b" * 1200,
            "conv-1/session-03": "c" * 800,
            "conv-2/session-01": "d" * 4000,
        }
        self.assertEqual(
            window_of({p: t for p, t in docs.items() if p.startswith("conv-1/")}, 500),
            (["conv-1/session-02", "conv-1/session-03"], 500),
        )
        self.assertEqual(
            window_of({p: t for p, t in docs.items() if p.startswith("conv-1/")}, 499),
            (["conv-1/session-02"], 300),
        )  # the first that does not fit ends it
        self.assertEqual(
            window_of(docs, 500), ([], 0)
        )  # another conversation's longest is not this one's window
        ranked = {
            "locomo_0_qa0": {
                "paths": ["conv-1/session-01", "conv-1/session-01", "conv-1/session-02"]
            }
        }
        self.assertEqual(
            sessions_of(ranked["locomo_0_qa0"]["paths"], 5),
            ["conv-1/session-01", "conv-1/session-02"],
        )
        self.assertEqual(
            sessions_of(ranked["locomo_0_qa0"]["paths"], 1), ["conv-1/session-01"]
        )
        q = {"id": "locomo_0_qa0", "conversation": "conv-1"}
        self.assertEqual(context_of("no-memory", q, docs, ranked, 5, 500), [])
        self.assertEqual(
            context_of("capsa", q, docs, ranked, 5, 500),
            ["conv-1/session-01", "conv-1/session-02"],
        )
        self.assertEqual(
            context_of("full-context", q, docs, ranked, 5, 500),
            ["conv-1/session-02", "conv-1/session-03"],
        )
        with self.assertRaisesRegex(ValueError, "unknown arm"):
            context_of("grep", q, docs, ranked, 5, 500)

    def test_the_sample_is_seeded_and_in_the_categories_shares(self):
        questions = [
            dict(id=f"q{i}", category=str(1 + i % 2), gold=["g"]) for i in range(100)
        ]
        questions += [dict(id="neg", category="5", gold=[])]
        first = stratified(questions, 20, random.Random(2026))
        self.assertEqual(first, stratified(questions, 20, random.Random(2026)))
        self.assertEqual(len(first), 20)
        self.assertEqual(sum(q["category"] == "1" for q in first), 10)
        self.assertNotIn("neg", first)
        self.assertEqual(
            stratified(questions, 250, random.Random(1)),
            sorted(questions[:100], key=lambda q: q["id"]),
        )

    def test_the_verdict_is_one_word(self):
        self.assertIs(verdict_of("CORRECT"), True)
        self.assertIs(verdict_of(" wrong."), False)
        self.assertIs(verdict_of("I cannot decide"), None)
        self.assertIs(verdict_of("neither correct nor wrong"), None)

    def test_the_estimate_is_bytes_over_four(self):
        self.assertEqual(estimate("abcd"), 1)
        self.assertEqual(estimate("abc"), 1)
        self.assertEqual(estimate(""), 0)
        self.assertEqual(estimate("é" * 4), 2)
if __name__ == "__main__":
    main()
