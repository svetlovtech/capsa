-- Task leases: who holds a claimed task, and until when (roadmap §8.5).
--
-- The claim is one statement (store.ClaimTask): an INSERT ... ON CONFLICT DO
-- UPDATE whose WHERE clause lets it through only when the stored lease has
-- expired, so two agents racing for a task get exactly one winner and an
-- expired lease is free. A task never stays in_progress because a worker
-- died: the janitor (service.ReleaseExpiredTasks) returns it to open once
-- the lease runs out.
--
-- The row holds no content: a token id, a holder name and timestamps, which
-- is why nothing here is sealed. Concept text stays in memory_concepts.
CREATE TABLE memory_task_leases (
    concept_id  bigint PRIMARY KEY REFERENCES memory_concepts(id) ON DELETE CASCADE,
    -- token_id is the token that claimed the task: the only one that may
    -- renew, complete, fail or release it.
    token_id    uuid NOT NULL,
    -- holder is a name shown in listings (the token's name unless the
    -- caller passed one).
    holder      text NOT NULL DEFAULT '',
    claimed_at  timestamptz NOT NULL DEFAULT now(),
    lease_until timestamptz NOT NULL
);

-- The janitor scans for leases that ran out, and every claim skips the live
-- ones: both read lease_until.
CREATE INDEX memory_task_leases_until_idx ON memory_task_leases (lease_until);
