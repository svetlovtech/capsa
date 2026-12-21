-- The reason a picture's asset stands without a vector: the indexing pass judged it and no vector was made.
-- NULL for every other asset — one that waits for the pass, one whose every chunk has its vector.
ALTER TABLE assets ADD COLUMN unembedded text COLLATE "C";

COMMENT ON COLUMN assets.unembedded IS 'Why a picture''s asset stands at embedded with no vector, as the indexing pass judged it: no_capability — the model takes no pictures; type — a type the model does not take; large — over CAPSA_FILE_MAX_MB; no_bytes — the file store holds nothing under its hash; refused — the provider refused it. NULL for an asset that waits for the pass and for one whose every chunk has its vector.';

-- The pictures' page: the chunks of an empty text — a picture's, one a picture — in the order of the page's key,
-- after the key. Among the texts' chunks they are few: the partial index holds them alone, and the page, the statement
-- that marks every picture under a model that takes none and the count read them without walking the texts' chunks.
CREATE INDEX chunks_pictures ON chunks (concept_id, ord) WHERE text = '';
