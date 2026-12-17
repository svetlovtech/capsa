-- A concept in the trash: the instant a delete put it there, NULL for a live concept. A delete hides a concept
-- and takes nothing: its row, its versions, its chunks and its links stay in place, so a restore clears the column
-- alone. Every read skips a concept in the trash, and it answers as an unknown one on every door.
ALTER TABLE concepts ADD COLUMN deleted_at timestamptz(3);
COMMENT ON COLUMN concepts.deleted_at IS 'The instant a delete put the concept in the trash; NULL for a live concept. A concept in the trash answers as an unknown one on every read; its versions, chunks and links stay in place until a purge takes them, and a restore clears the column.';
