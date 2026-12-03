-- The vector index (memory_chunks_embedding_hnsw) is built outside the
-- ledger, concurrently, at every start: it goes with the column's model
-- identity and is built again on the way up.
DROP INDEX IF EXISTS memory_chunks_embedding_hnsw;
ALTER TABLE memory_chunks ALTER COLUMN embedding SET STORAGE EXTENDED;
ALTER TABLE memory_chunks DROP COLUMN embedding_model;
