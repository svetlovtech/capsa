-- A skill keeps its SKILL.md (the concept); only its files go. They are
-- current-only, so nothing of them is kept elsewhere: run `capsa export
-- --skills` first to keep the folders on disk.
DROP TABLE IF EXISTS memory_skill_files;
