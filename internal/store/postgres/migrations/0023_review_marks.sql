-- The marks of a review: one row for each candidate a reviewer marked — confirmed or dismissed — for the
-- revisions it was reviewed against: the note's version and each source's path and version as they stood. A
-- write of the note or of a source makes other revisions, and the mark stands for them no more: the read of the
-- reason compares the two and answers the candidate again; the row stays until it is written over or cleared.
-- A row is written in one transaction with its audit row, last: a row that cannot be written takes the mark
-- back with it. The table holds identifiers, versions, a mark and a time — never a text of a body.
CREATE TABLE review_marks (
    bundle_id    text          COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    path         text          COLLATE "C" NOT NULL,
    note_version integer       NOT NULL,
    mark         text          COLLATE "C" NOT NULL,
    sources      jsonb         NOT NULL,
    marked_by    text          COLLATE "C" NOT NULL,
    marked_at    timestamptz(3) NOT NULL,
    PRIMARY KEY (bundle_id, path)
);
COMMENT ON TABLE review_marks IS 'A reviewer''s mark on one candidate of the review of a base, kept for the revisions it was reviewed against: the note''s version and each source''s path and version.';
COMMENT ON COLUMN review_marks.path IS 'The note''s path: a path of the base.';
COMMENT ON COLUMN review_marks.note_version IS 'The note''s version the mark was left on. A note written since stands as a candidate again.';
COMMENT ON COLUMN review_marks.mark IS 'confirmed or dismissed: what the reviewer made of the candidate.';
COMMENT ON COLUMN review_marks.sources IS 'The sources the note was reviewed with, each its path and version, by path. A source written since stands the note as a candidate again.';
COMMENT ON COLUMN review_marks.marked_by IS 'The audit actor of the hand that left the mark: admin:<name>, api:<name>, user:<login>.';
COMMENT ON COLUMN review_marks.marked_at IS 'When the row was last written.';
