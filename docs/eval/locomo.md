# LoCoMo session retrieval

LoCoMo contains ten conversations split into 272 dated sessions. Each session
is a searchable document. The converter applies the 156 audited entries to
the original questions before mapping each evidence turn to its session.
The four positive categories have 1,535 questions with evidence. Five other
questions in those categories lack a citation after the audit and cannot be
scored for retrieval. The 446 adversarial questions are separate negatives.

The measurement uses the product search with a disposable HelixDB per
candidate set. Each isolated conversation is scored against its own sessions.
The pooled search sees all 272 documents for every question. All queries use
the original wording, including temporal questions, and the date is available
in each session heading and its frontmatter.

## Reproduce the inputs

```sh
python3 scripts/locomo.py prepare --out locomo-data
```

The archive, original JSON and correction file are pinned by SHA-256 in the
converter. The source data and generated transcripts stay outside this report.
[Original dataset (CC BY-NC 4.0)](https://github.com/snap-research/locomo/tree/3eb6f2c585f5e1699204e3c3bdf7adc5c28cb376)
· [Penfield Labs correction records](https://github.com/dial481/locomo-audit/blob/35ec91f846612e4b312857f7b46ef283a50571ec/errors.json)
