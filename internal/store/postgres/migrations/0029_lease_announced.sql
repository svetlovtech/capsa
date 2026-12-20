-- The announcement of a lease about to run out. The janitor's pass sets the stamp once a live lease has a third of
-- its length or less left, and writes the feed's row task.lease_soon in the same transaction: the row is the event
-- a webhook reads. A renewal clears the stamp — a renewed lease earns its own third; a claim makes a lease with none,
-- and a release, a completion, a failure and the janitor's write-back clear it with the lease's other columns. A task
-- written before this file has none: NULL is a lease not announced.
ALTER TABLE concepts
    ADD COLUMN lease_announced_at timestamptz(3);

COMMENT ON COLUMN concepts.lease_announced_at IS 'When the janitor announced that the lease is about to run out, once. NULL: not announced, or cleared by a renewal.';
