-- A file of a base as it was written: a blob, found by its content — a base and the SHA-256 of its bytes are the
-- key, so the same bytes written again are the row that stands. The bytes are the client's own: the store neither
-- seals nor compresses them. The column is EXTERNAL, so the server's compression of a large value is off and a write
-- and a read carry the bytes alone; a row is about the size of its file, and so is the WAL of its write. A base in a
-- database of its own holds its blobs as it holds its concepts. A blob no concept cites stays: no prune of blobs is
-- built. The bound of a write is CAPSA_FILE_MAX_MB; a file over it is refused whole.
CREATE TABLE blobs (
    bundle_id  text          COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    sha256     text          COLLATE "C" NOT NULL,
    size       bigint        NOT NULL,
    media_type text          COLLATE "C" NOT NULL,
    content    bytea,
    created_at timestamptz(3) NOT NULL DEFAULT now(),
    CONSTRAINT blobs_sha256_check CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    CONSTRAINT blobs_size_check CHECK (size = octet_length(content)),
    CONSTRAINT blobs_media_type_check CHECK (media_type ~ '^[!#$%&''*+\-.^_`|~0-9A-Za-z]+/[!#$%&''*+\-.^_`|~0-9A-Za-z]+$'),
    PRIMARY KEY (bundle_id, sha256)
);
ALTER TABLE blobs ALTER COLUMN content SET STORAGE EXTERNAL;
COMMENT ON TABLE blobs IS 'A file of a base, found by its content: a base and the SHA-256 of its bytes. The bytes are the client''s own — the store neither seals nor compresses them — and the column is EXTERNAL, so a write and a read carry them alone. A blob no concept cites stays. The bound of a write is CAPSA_FILE_MAX_MB.';
COMMENT ON COLUMN blobs.bundle_id IS 'The base the file is stored for. The base''s row of this database: in a database of its own, the base holds its blobs.';
COMMENT ON COLUMN blobs.sha256 IS 'The SHA-256 of content as written: 64 lower-case hex characters. With bundle_id the key: the same bytes again answer the row that stands.';
COMMENT ON COLUMN blobs.size IS 'The bytes of content: what the client gave, and what a read answers. Checked against the column at every write.';
COMMENT ON COLUMN blobs.media_type IS 'The type the client gave the file with, as a media type is written (text/plain, application/pdf): the token of a token, parameters apart.';
COMMENT ON COLUMN blobs.content IS 'The file as it was written. EXTERNAL: never compressed by the server, never sealed or compressed by the store.';
COMMENT ON COLUMN blobs.created_at IS 'When the row was made. The same bytes again leave it as it stands.';
