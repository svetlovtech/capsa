-- Tasks go with their leases: a task left in_progress keeps its status in
-- the file (the concept is untouched), it only stops being released
-- automatically. Migrate back up before `capsa serve` runs the janitor.
DROP TABLE IF EXISTS memory_task_leases;
