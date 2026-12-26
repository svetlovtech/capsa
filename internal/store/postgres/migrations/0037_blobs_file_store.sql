-- A blob's bytes stand in one of two places. In the column, as every row's did before this migration — for a base
-- not yet moved and for an installation that set no file store. Or in the file store of the installation, found by
-- sha256 as an asset's bytes are, and then the column is NULL. A write with a file store set puts the bytes there
-- first and the row with NULL; the pass of the worker and of capsa index moves a row that still carries them, one
-- statement a row, under its own audit row (blob.move). No byte moves here: the file store is outside the database,
-- and a migration's SQL cannot reach it.
ALTER TABLE blobs DROP CONSTRAINT blobs_size_check;
ALTER TABLE blobs
    ADD CONSTRAINT blobs_size_check CHECK (content IS NULL OR size = octet_length(content));

COMMENT ON TABLE blobs IS 'A file of a base, found by its content: a base and the SHA-256 of its bytes. The bytes are the client''s own — the store neither seals nor compresses them — in the file store of the installation by their hash, or in the column while a row is not moved: then EXTERNAL, so a write and a read carry them alone. A blob no concept cites stays. The bound of a write is CAPSA_FILE_MAX_MB.';
COMMENT ON COLUMN blobs.size IS 'The bytes of the file: what the client gave, and what a read answers. Checked against the column at every write of a row that carries them.';
COMMENT ON COLUMN blobs.content IS 'The file as it was written, or NULL: the bytes are in the file store, found by sha256. EXTERNAL while they stand here: never compressed by the server, never sealed or compressed by the store.';
