-- The reason a picture's asset stands without a vector: the indexing pass judged it and no vector was made.
-- NULL for every other asset — one that waits for the pass, one whose every chunk has its vector.
ALTER TABLE assets ADD COLUMN unembedded text COLLATE "C";

COMMENT ON COLUMN assets.unembedded IS 'Why a picture''s asset stands at embedded with no vector, as the indexing pass judged it: no_capability — the model takes no pictures; type — a type the model does not take; large — over CAPSA_FILE_MAX_MB; no_bytes — the file store holds nothing under its hash; refused — the provider refused it. NULL for an asset that waits for the pass and for one whose every chunk has its vector.';
