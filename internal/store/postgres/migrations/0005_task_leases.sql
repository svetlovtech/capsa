-- The tasks and their leases. The queue reads a bundle's tasks in the order of the board, and the janitor reads
-- the leases by their end: both were whole-table filters before.

-- A bundle's tasks in the order of the board: the rank, then the path. The queue's statement reads the first free
-- and ready one here, and never sorts. The rank alone was indexed before, over every bundle at once.
DROP INDEX tasks_in_rank_order;
CREATE INDEX tasks_in_board_order ON concepts (bundle_id, rank, path) WHERE type = 'Task';

-- The janitor's page of the leases that ran out, by their end: one bound, the server's clock. Only a leased task is
-- in it.
CREATE INDEX tasks_by_lease_end ON concepts (lease_until) WHERE lease_token IS NOT NULL;
