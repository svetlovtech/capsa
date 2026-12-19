-- A record of a week: a concept's reads as they stood at the close of a week — a row a concept a week, the four
-- counters of concept_reads and the time the snapshot was taken. The week is named by its Monday, at midnight UTC.
-- The worker's pass writes one snapshot for a week that has closed, so a week's reads are the difference of two
-- snapshots; the first closed week is a baseline. The record is use, not knowledge: no audit row, no feed.
-- A concept's delete takes its rows with it, as concept_reads's. The pass prunes the rows of a week older than
-- eight: the growth reads three and the table stays bounded to a row a concept for each of them. The index on the
-- week alone serves the pass — its newest week, its prune — and the growth's three.
CREATE TABLE concept_reads_weekly (
    concept_id   bigint         NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    week         timestamptz(3) NOT NULL,
    shown_vector bigint         NOT NULL DEFAULT 0,
    shown_word   bigint         NOT NULL DEFAULT 0,
    shown_w      bigint         NOT NULL DEFAULT 0,
    opened       bigint         NOT NULL DEFAULT 0,
    taken_at     timestamptz(3) NOT NULL,
    PRIMARY KEY (concept_id, week)
);
CREATE INDEX concept_reads_weekly_week ON concept_reads_weekly (week);
COMMENT ON TABLE concept_reads_weekly IS 'A record of a week: a concept''s reads as they stood at the close of a week, the week named by its Monday. No text, no audit row; the worker''s pass writes and prunes it.';
COMMENT ON COLUMN concept_reads_weekly.taken_at IS 'The time the pass took the snapshot.';
