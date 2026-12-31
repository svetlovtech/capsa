-- The pairs of an acronym and its long form, a bundle's. They are read out of the concepts' text by the two
-- Schwartz–Hearst patterns — Long Form (ACRO) and ACRO (Long Form) — at an import, in the import's own sequence, and
-- made again for a bundle imported before by the pass of `capsa index`. The search does not read the table: the arm
-- of the acronyms of `capsa eval run --arm` does, and it grows a query by it. A row is replaced with the write of
-- the concept that gave it (from_path), and goes with the bundle. A row is in no feed and grows no counter.
CREATE TABLE acronyms (
    bundle_id text COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    acronym   text COLLATE "C" NOT NULL,
    long_form text COLLATE "C" NOT NULL,
    from_path text COLLATE "C" NOT NULL,
    PRIMARY KEY (bundle_id, from_path, acronym, long_form)
);
CREATE INDEX acronyms_of_bundle_acronym ON acronyms (bundle_id, acronym);

COMMENT ON TABLE acronyms IS 'The pairs of an acronym and its long form, a bundle''s: read out of the concepts'' text at an import and by the pass of capsa index. The arm of the acronyms of capsa eval reads it; no search does. A row is in no feed and grows no counter.';
COMMENT ON COLUMN acronyms.acronym IS 'The acronym as the table keys it: its letters and digits, lower case, no dot, hyphen or ampersand, no plural.';
COMMENT ON COLUMN acronyms.long_form IS 'The long form as the concept wrote it, its spaces collapsed.';
COMMENT ON COLUMN acronyms.from_path IS 'The path of the concept whose text gave the pair: its write replaces its rows.';
