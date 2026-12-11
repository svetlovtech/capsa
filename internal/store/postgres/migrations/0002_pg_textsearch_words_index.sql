-- The word search's index and the column of the opt-in normalised words. The vector index is not here: its width
-- is the configured model's, and the store builds it at its start.

-- The extension is the administrator's or the image's. Without it the server refuses the access method alone, by
-- a message that names bm25 and not the package that brings it.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_textsearch') THEN
        RAISE EXCEPTION 'pg_textsearch is not installed in this database: CREATE EXTENSION pg_textsearch'
            USING ERRCODE = '0A000';
    END IF;
END
$$;

-- BM25 over a chunk's text, in PostgreSQL's own parser under its simple configuration: lower case alone, no stem
-- and no prefix. The heading is not in it, and the terms of a query are ORed.
CREATE INDEX chunks_by_words ON chunks USING bm25 (text) WITH (text_config = 'simple');

-- The normalised words of a chunk: its heading and its text, word by word, as the Go stemmer makes them when
-- CAPSA_FTS_NORM is on. The index over this column is built when the setting is on, never by the ledger.
ALTER TABLE chunks ADD COLUMN IF NOT EXISTS text_norm text COLLATE "C";
COMMENT ON COLUMN chunks.text_norm IS 'The heading and the text of the chunk, normalised by the Go stemmer: NULL unless CAPSA_FTS_NORM was on when the chunk was written or its pass ran. The second word search reads it alone.';
