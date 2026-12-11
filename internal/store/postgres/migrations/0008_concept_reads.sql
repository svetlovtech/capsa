-- A concept's reads: one row a concept, made at its first read and never backfilled. They record use, not knowledge —
-- four counts and two stamps, no text — so no search reads them and no write of a concept touches them. A concept's
-- delete takes its row with it: the foreign key and the prune's statement agree.
--
-- The listing that orders by a figure walks the bundle's concepts and their rows in one statement. At a thousand
-- concepts that is a sort of a thousand rows and asks for no index. The stamps are kept to a millisecond, as every
-- time capsa answers is: a cursor carries the stamp of its last row, and it must equal the one that is stored.
CREATE TABLE concept_reads (
    concept_id     bigint       PRIMARY KEY REFERENCES concepts (id) ON DELETE CASCADE,
    shown_vector   bigint       NOT NULL DEFAULT 0,
    shown_word     bigint       NOT NULL DEFAULT 0,
    shown_w        bigint       NOT NULL DEFAULT 0,
    opened         bigint       NOT NULL DEFAULT 0,
    last_shown_at  timestamptz(3),
    last_opened_at timestamptz(3)
);
COMMENT ON TABLE concept_reads IS 'A concept''s reads: counts of use and the time of the last one. No text, no audit row; no search reads them.';
COMMENT ON COLUMN concept_reads.shown_w IS 'The shows with the discount of DCG, summed: 1000 / log2(rank + 1) a show.';
