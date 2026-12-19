-- A record of a week: the reads of a concept in that week — the four counters of concept_reads, the week named by
-- its Monday, at midnight UTC. Each read writes its own week's row, in the transaction that grows the concept's
-- counters: a week's reads are its own row, never a difference of two snapshots. The record is use, not knowledge:
-- no audit row, no feed.
-- A concept's delete takes its rows with it, as concept_reads's. The worker's pass prunes the rows of a week older
-- than eight: the growth reads two and the table stays bounded to a row a concept for each of them. The index on
-- the week serves the prune and the growth's two weeks.
CREATE TABLE concept_reads_weekly (
    concept_id   bigint         NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    week         timestamptz(3) NOT NULL,
    shown_vector bigint         NOT NULL DEFAULT 0,
    shown_word   bigint         NOT NULL DEFAULT 0,
    shown_w      bigint         NOT NULL DEFAULT 0,
    opened       bigint         NOT NULL DEFAULT 0,
    PRIMARY KEY (concept_id, week)
);
CREATE INDEX concept_reads_weekly_week ON concept_reads_weekly (week);
COMMENT ON TABLE concept_reads_weekly IS 'A record of a week: the reads of a concept in that week, the week named by its Monday, each written by the read that made it. Use, not knowledge: no text, no audit row, no feed; the worker''s pass prunes it.';
