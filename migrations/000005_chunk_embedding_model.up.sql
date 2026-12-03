-- The model that made a chunk's vector, as the provider names it
-- (embed.Provider.Name): the identity record of every embedding. An
-- identifier, not content: a model name cannot carry a body, a query or a
-- title, so it stays plaintext where the chunk's text is sealed.
--
-- NULL: made before this column existed, or by a model nobody recorded.
-- Such a vector is ranked as if the configured model made it — in the
-- common case it is the very model still configured, and refusing it would
-- turn search by meaning off for the whole corpus until it was made again
-- — and counts as pending, so the worker and `capsa index` make it again
-- with the model recorded. The mixing this column exists to prevent is a
-- vector of another *known* model (a second 1024-dimension model's
-- distances are noise against the first one's); that one is not ranked.
ALTER TABLE memory_chunks ADD COLUMN embedding_model text;
COMMENT ON COLUMN memory_chunks.embedding_model IS
	'The model that made the vector, as the provider names it. NULL: made before the column existed, or by an unknown model — ranked as if the configured model made it, pending to be made again';

-- Every search and every index build reads the vectors whole; kept inline
-- rather than out of line, as pgvector's README advises ("Use PLAIN storage
-- for best performance"). A catalog change: rows already stored stay where
-- they are until rewritten, new rows take the new form.
ALTER TABLE memory_chunks ALTER COLUMN embedding SET STORAGE PLAIN;
