-- Episodes: the consolidation queue, and the provenance of a write.
--
-- memory_remember appends an episode, and nothing consolidated them until
-- now (design.md, phase 10): the log grew and no search read it. From here
-- an agent consolidates — memory_inbox lists the queue, a write cites the
-- episodes it consolidates in its file's x-capsa-derived-from, and
-- memory_consolidate marks them handled. capsa calls no model: it proposes
-- (the queue, a cluster, the nearest concepts), the agent decides.
--
-- embedding is a backlog vector. It exists only while the episode waits in
-- the queue and is nulled when the episode is marked (journal 016). A vector
-- is a function of the text, stored in the clear like every chunk vector —
-- and an episode is the shortest, most personal text capsa keeps, the kind
-- embedding inversion recovers best (embedding-inversion.md). So the
-- long-lived log stays vector-free, and the queue pays one embedding per
-- episode rather than one per read.
--
-- outcome is the mark — applied | noop | review — an enum word, never
-- content. No content column is added here: nothing in this migration is
-- sealed, and CountContent, the rewrite and the startup check are as they
-- were.
ALTER TABLE memory_episodes
    ADD COLUMN embedding halfvec(1024),
    ADD COLUMN embedding_model text,
    ADD COLUMN outcome text NOT NULL DEFAULT '';

-- The model that made the backlog vector, as the provider names it — the
-- identity record every chunk vector carries too (000005). A waiting episode
-- whose vector another model made is embedded again, so a group's centroid
-- and the concepts it is compared with are always of one model.
COMMENT ON COLUMN memory_episodes.embedding_model IS
    'The model that made the backlog vector, as the provider names it. NULL: no vector yet';

-- The queue: one bundle's waiting episodes, in id order.
CREATE INDEX memory_episodes_queue_idx ON memory_episodes (bundle_id, id) WHERE consolidated_at IS NULL;

-- Which episodes a concept was written from: the projection of the concept
-- file's x-capsa-derived-from, as memory_edges are the projection of the
-- links in the bodies. No content, so nothing to seal (like the task
-- leases). Both ends cascade: a deleted episode or concept takes its links.
CREATE TABLE memory_episode_sources (
    episode_id bigint NOT NULL REFERENCES memory_episodes(id) ON DELETE CASCADE,
    concept_id bigint NOT NULL REFERENCES memory_concepts(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (episode_id, concept_id)
);

-- The inbox asks which concepts cite an episode — the primary key's leading
-- column answers that; the console asks which episodes a concept cites.
CREATE INDEX memory_episode_sources_concept_idx ON memory_episode_sources (concept_id);
