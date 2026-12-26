-- A Task's addressee: the login of an account of the installation, or NULL when the task is addressed to nobody and
-- whoever asks may claim it. Only a task carries one. No backfill is written: a task stored before the key existed
-- is addressed to nobody, which is what its file says. The frontmatter keeps the key as written; the column is what
-- a listing filters by and what the queue passes over.
ALTER TABLE concepts
    ADD COLUMN assignee text;

COMMENT ON COLUMN concepts.assignee IS 'The login of the account a Task is addressed to, as x-capsa-assign names it; NULL: addressed to nobody. Only a task carries one.';

-- The tasks addressed to an account, in the board's order: a listing over every bundle reads them by it.
CREATE INDEX tasks_by_assignee ON concepts (assignee, rank, path) WHERE type = 'Task' AND assignee IS NOT NULL;
