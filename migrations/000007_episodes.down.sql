-- The queue goes: waiting episodes lose their backlog vector (it was
-- temporary by design), and the provenance links go with their table. The
-- x-capsa-derived-from key stays in every concept file it was written to —
-- the file is the record; the table was its projection.
DROP TABLE IF EXISTS memory_episode_sources;
DROP INDEX IF EXISTS memory_episodes_queue_idx;
ALTER TABLE memory_episodes
    DROP COLUMN embedding,
    DROP COLUMN embedding_model,
    DROP COLUMN outcome;
