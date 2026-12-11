-- The tasks and their leases. The queue reads a bundle's tasks in the order of the board, and the janitor reads the
-- leases by their end and the tasks in progress that hold none: all three were whole-table filters before.

-- A bundle's tasks in the order of the board: the rank, then the path. The queue's statement reads the first free
-- and ready one here, and never sorts. The rank alone was indexed before, over every bundle at once.
DROP INDEX tasks_in_rank_order;
CREATE INDEX tasks_in_board_order ON concepts (bundle_id, rank, path) WHERE type = 'Task';

-- The janitor's page of the leases that ran out, by their end: one bound, the server's clock. Only a leased task is
-- in it.
CREATE INDEX tasks_by_lease_end ON concepts (lease_until) WHERE lease_token IS NOT NULL;

-- The janitor's page of the tasks in progress that hold no lease, by id. Only such a task is in it, and what the
-- page reads is in the index, so no row of the table is visited.
CREATE INDEX tasks_without_lease ON concepts (id) INCLUDE (bundle_id, path, lease_holder, lease_token)
	WHERE type = 'Task' AND status = 'in_progress' AND lease_token IS NULL;
