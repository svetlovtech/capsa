-- The reason a picture's asset stands without a vector: the indexing pass judged it and no vector was made.
-- NULL for every other asset — one that waits for the pass, one whose every chunk has its vector.
ALTER TABLE assets ADD COLUMN unembedded text COLLATE "C";

COMMENT ON COLUMN assets.unembedded IS 'Why a picture''s asset stands at embedded with no vector, as the indexing pass judged it: no_capability — the model takes no pictures; type — a type the model does not take; large — over CAPSA_FILE_MAX_MB; no_bytes — the file store holds nothing under its hash; refused — the provider refused it. NULL for an asset that waits for the pass and for one whose every chunk has its vector.';

-- The model whose pass judged the reason — the identity of the chunks, name and width. A picture judged refused, type or
-- no_bytes by the model asked of is in no page and no count of it: its bytes go to the provider once, not every tick.
-- Judged no_capability, or by another model, it is listed again. NULL where unembedded is.
ALTER TABLE assets ADD COLUMN unembedded_model text COLLATE "C";

COMMENT ON COLUMN assets.unembedded_model IS 'The identity of the model whose pass judged unembedded — the chunks'' identity, name and width. A picture judged refused, type or no_bytes by the model asked of is in no page and no count of it: its bytes go to the provider once. Judged no_capability, or by another model, it is listed again. NULL where unembedded is.';

-- The pictures' page: the chunks of an empty text — a picture's, one a picture — in the order of the page's key,
-- after the key. Among the texts' chunks they are few: the partial index holds them alone, and the page, the statement
-- that marks every picture under a model that takes none and the count read them without walking the texts' chunks.
CREATE INDEX chunks_pictures ON chunks (concept_id, ord) WHERE text = '';
