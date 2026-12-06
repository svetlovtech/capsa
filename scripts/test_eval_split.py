"""The split maker and the committed split files. Run python3 scripts/test_eval_split.py."""

import json
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase, main

from eval_split import DEV_SHARE, ID, SEED, beir_strata, locomo_strata, split

SPLITS = Path(__file__).resolve().parent.parent / "docs" / "eval" / "splits"
# The committed files: the set's size and its dev count — a number in a document is measured.
COMMITTED = {"locomo": (1981, 393), "nfcorpus": (323, 65), "scifact": (300, 60)}


class SplitTest(TestCase):
    def test_every_id_once_and_every_stratum_keeps_its_share(self):
        strata = {
            f"locomo_{i % 7}_qa{i}": (str(i % 3), f"conv-{i % 7}") for i in range(100)
        }
        made = split("locomo", ["category", "conversation"], strata)
        self.assertEqual(sorted(made["dev"] + made["holdout"]), sorted(strata))
        self.assertEqual(
            sorted(made),
            ["dev", "dev_share", "holdout", "schema", "seed", "set", "strata"],
        )
        self.assertEqual((made["seed"], made["dev_share"]), (SEED, DEV_SHARE))
        by = {}
        for column in ("dev", "holdout"):
            for ident in made[column]:
                by.setdefault(strata[ident], [0, 0])[column == "holdout"] += 1
        for stratum, (dev, holdout) in by.items():
            n = dev + holdout
            self.assertEqual(dev, round(n * DEV_SHARE), stratum)

    def test_the_seed_is_the_order_and_nothing_else_is(self):
        strata = {f"q{i}": ("a",) for i in range(50)}
        for name in ("nfcorpus", "scifact"):
            self.assertEqual(
                split(name, ["category"], strata), split(name, ["category"], strata)
            )
        first = split("nfcorpus", ["category"], strata)
        self.assertEqual(
            first, split("nfcorpus", ["category"], dict(reversed(list(strata.items()))))
        )
        self.assertEqual(first, split("nfcorpus", ["category"], strata, seed=SEED))
        self.assertNotEqual(
            first["dev"], split("nfcorpus", ["category"], strata, seed=SEED + 1)["dev"]
        )
        self.assertEqual(first["dev"], sorted(first["dev"]))

    def test_an_id_that_is_not_the_sets_is_refused(self):
        with self.assertRaisesRegex(ValueError, "not an id of nfcorpus"):
            split("nfcorpus", ["category"], {"not an id": ("beir",)})
        with self.assertRaisesRegex(ValueError, "not an id of locomo"):
            split("locomo", ["category"], {"1": ("1", "conv-1")})


class StrataTest(TestCase):
    def prepare(self, root, groups, pooled):
        for cid, questions in groups.items():
            (root / "groups" / cid).mkdir(parents=True)
            (root / "groups" / cid / "questions.json").write_text(json.dumps(questions))
        (root / "pooled").mkdir()
        (root / "pooled" / "questions.json").write_text(json.dumps(pooled))

    def test_a_question_s_conversation_is_read_from_its_group(self):
        a = {"id": "locomo_0_qa0", "question": "A?", "category": "1"}
        b = {"id": "locomo_0_qa1", "question": "B?", "category": "5"}
        with TemporaryDirectory() as tmp:
            root = Path(tmp)
            self.prepare(root, {"conv-26": [a, b], "conv-30": []}, [a, b])
            self.assertEqual(
                locomo_strata(root),
                (
                    "locomo",
                    ["category", "conversation"],
                    {a["id"]: ("1", "conv-26"), b["id"]: ("5", "conv-26")},
                ),
            )
            self.prepare(root / "x", {"conv-26": [a]}, [a, b])
            with self.assertRaisesRegex(
                ValueError, "1 pooled questions are in no conversation"
            ):
                locomo_strata(root / "x")
            self.prepare(root / "y", {"conv-26": [a, dict(b, category="1")]}, [a, b])
            with self.assertRaisesRegex(ValueError, "disagree"):
                locomo_strata(root / "y")
            self.prepare(root / "z", {"talk-1": [a, b]}, [a, b])
            with self.assertRaisesRegex(ValueError, "invalid conversation directory"):
                locomo_strata(root / "z")

    def test_a_beir_set_has_its_category_for_its_only_stratum(self):
        question = {"id": "query-1", "question": "A?", "category": "beir"}
        with TemporaryDirectory() as tmp:
            path = Path(tmp) / "questions.json"
            path.write_text(json.dumps([question]))
            self.assertEqual(
                beir_strata(path, "scifact"),
                ("scifact", ["category"], {"query-1": ("beir",)}),
            )
            path.write_text(json.dumps([question, question]))
            with self.assertRaisesRegex(ValueError, "twice"):
                beir_strata(path, "scifact")


class CommittedTest(TestCase):
    def test_the_committed_files_hold_every_id_of_the_set_once(self):
        for name, (size, dev) in COMMITTED.items():
            with self.subTest(name):
                doc = json.loads((SPLITS / f"{name}.json").read_bytes())
                self.assertEqual(
                    (doc["set"], doc["seed"], doc["dev_share"], doc["schema"]),
                    (name, SEED, DEV_SHARE, 1),
                )
                self.assertEqual(
                    (len(doc["dev"]), len(doc["holdout"])), (dev, size - dev)
                )
                self.assertFalse(set(doc["dev"]) & set(doc["holdout"]))
                for ident in doc["dev"] + doc["holdout"]:
                    self.assertRegex(ident, ID[name] + r"\Z")
                if name == "locomo":
                    self.assertEqual(doc["strata"], ["category", "conversation"])
                else:
                    self.assertEqual(doc["strata"], ["category"])


if __name__ == "__main__":
    main()
