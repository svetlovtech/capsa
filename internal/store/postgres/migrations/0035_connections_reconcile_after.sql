-- Where the next pass of a reconciliation starts (docs/files.md §3, «The sync»). The absent of a listing can be
-- more than a turn asks for — sixteen pages — and an asset whose gone-write a rule refuses stays absent: the turn
-- that ends by its bound keeps on the connection the id of the last asset it looked at, and the next pass asks past
-- it, so a refused one never holds back the ones behind it. 0 where none is passed over: the listing's number
-- cleared, a listing's first page, another root. Bookkeeping, as the cursor is: in no view and no answer, in no
-- audit row.
ALTER TABLE connections
    ADD COLUMN reconcile_after bigint NOT NULL DEFAULT 0;

COMMENT ON COLUMN connections.reconcile_after IS 'The id of the last absent asset a turn looked at: the next pass asks the absent past it. 0 from the head: the listing''s number cleared, a listing''s first page, another root. Bookkeeping of the pass, in no view and no answer.';
