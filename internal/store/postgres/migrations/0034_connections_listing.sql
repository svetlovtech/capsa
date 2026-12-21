-- A listing's stamp (docs/files.md §3, «The sync»). A listing of a connection's folder spans passes, and a Source
-- lives one: the memory of what the listing has named is the database's. connections.listing is the number of the
-- listing the pass reads — where a listing starts, one above the greatest mark on the connection's assets, so
-- never a number an old mark holds; 0 where none is being read; assets.listed is the
-- number of the last listing that named the file, 0 where none did. Once a listing's last page has landed, an asset
-- of the connection whose mark is not the listing's number was absent from it. Both are bookkeeping, as the cursor
-- is: in no view and no answer, in no audit row, and no mark is ever cleared.
ALTER TABLE connections
    ADD COLUMN listing integer NOT NULL DEFAULT 0;

COMMENT ON COLUMN connections.listing IS 'The number of the listing the pass reads: where a listing starts, one above the greatest mark on the connection''s assets; 0 where none is being read. Bookkeeping of the pass, in no view and no answer.';

ALTER TABLE assets
    ADD COLUMN listed integer NOT NULL DEFAULT 0;

COMMENT ON COLUMN assets.listed IS 'The number of the last listing of the connection that named the file: 0 where none did. Bookkeeping of the pass, in no view and no answer.';
