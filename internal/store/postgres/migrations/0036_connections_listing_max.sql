-- The greatest number a listing of a connection ever took (docs/files.md §3, «The sync»). A listing takes one above
-- the greatest mark on the connection's assets, and a listing that named no file leaves no mark: without this column
-- a replacement listing — begun by another root under a pass of an empty one — takes the number the empty listing
-- had, and the stale pass's gone-writes land under it as under its own listing. The number is taken from the marks
-- and from this column, whichever is greater: a number once taken is never taken again. Bookkeeping, as the
-- listing's number is: in no view and no answer, in no audit row.
ALTER TABLE connections
    ADD COLUMN listing_max integer NOT NULL DEFAULT 0;

COMMENT ON COLUMN connections.listing_max IS 'The greatest number a listing of the connection ever took, an empty listing''s too: a listing starts one above it and above the greatest mark on the connection''s assets. Bookkeeping of the pass, in no view and no answer.';
