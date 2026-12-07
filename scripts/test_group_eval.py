import unittest
from group_eval import aggregate, score_group


class GroupScoreTest(unittest.TestCase):
    def test_dates_and_denominators(self):
        qs = [dict(id="q", category="update", gold=["g/a.md"]), dict(id="n", category="other", gold=[])]
        dates = {"questions": {"q": "2024", "n": None},
                 "sessions": {"a": "2024", **{str(i): "2025" for i in range(5)}}}
        raw = {"q": {"paths": ["0", "0", "1", "2", "3", "4", "a"]}, "n": {"paths": []}}
        rows = score_group(qs, dates, raw)
        self.assertEqual((rows["q"]["rank"], rows["q"]["date_rank"]), (6, 1))
        scores = aggregate(rows.values())
        self.assertEqual(scores["all"]["r5"], 0)
        self.assertEqual(scores["all"]["date_r5"], 1)
        self.assertEqual(scores["all"]["answerable"], 1)
        with self.assertRaises(ValueError):
            score_group(qs, dates, {"q": raw["q"]})
