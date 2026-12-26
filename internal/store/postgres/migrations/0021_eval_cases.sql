-- The reviewed set: one row for each search miss an editor kept as a regression case of its base. The question,
-- the tool and the mode are read from the log entry the case was kept from — the entry stays in no way its key,
-- for the log's retention takes its rows and the case stands. The intended file and its section are the editor's.
-- The database keeps a case in plaintext, as it keeps everything. A row is written in one transaction with its
-- audit row, last: a row that cannot be written takes the case back with it.
-- The last run's result stands on the row — solved, not solved, or the target gone from the base — and whether
-- the case regressed there: solved at the run before, not solved at that one.
CREATE TABLE eval_cases (
    id         bigint       GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bundle_id  text         COLLATE "C" NOT NULL,
    query      text                       NOT NULL,
    tool       text         COLLATE "C" NOT NULL,
    mode       text         COLLATE "C" NOT NULL,
    path       text         COLLATE "C" NOT NULL,
    section    text         COLLATE "C" NOT NULL DEFAULT '',
    from_entry bigint                      NOT NULL,
    kept_by    text         COLLATE "C" NOT NULL,
    kept_at    timestamptz(3) NOT NULL,
    result     text         COLLATE "C" NOT NULL DEFAULT '',
    result_at  timestamptz(3),
    regressed  boolean      NOT NULL DEFAULT false
);
COMMENT ON TABLE eval_cases IS 'The reviewed set: a search miss an editor kept as a regression case of its base, read off a logged search. The question is kept in plaintext. A run over the reviewed set writes each row''s result.';
COMMENT ON COLUMN eval_cases.bundle_id IS 'The base the case is scoped to: the one the logged search asked.';
COMMENT ON COLUMN eval_cases.query IS 'The question as the logged search asked it.';
COMMENT ON COLUMN eval_cases.path IS 'The intended file: a path of the base.';
COMMENT ON COLUMN eval_cases.section IS 'The section of the file, as its heading is written; empty when the whole file is the answer.';
COMMENT ON COLUMN eval_cases.from_entry IS 'The id of the logged search the case was kept from. It is a reference by number alone: the log prunes its rows, the case stands.';
COMMENT ON COLUMN eval_cases.kept_by IS 'The audit actor of the hand that kept the case.';
COMMENT ON COLUMN eval_cases.result IS 'How the last run over the reviewed set found the case: solved, not_solved or target_missing; empty when no run answered it.';
COMMENT ON COLUMN eval_cases.result_at IS 'When the last run wrote the result.';
COMMENT ON COLUMN eval_cases.regressed IS 'Whether the case was solved at the run before the last and is not solved at the last: a regression, never a target gone from the base.';
-- A repeated save is one case: the same base, question, tool, mode, file and section stand in one row. The
-- question's digest is the index's key, so a question of any length is within the index's bound on a row.
CREATE UNIQUE INDEX eval_cases_one ON eval_cases (bundle_id, tool, mode, path, section, md5(query));
CREATE INDEX eval_cases_by_bundle ON eval_cases (bundle_id, id);
