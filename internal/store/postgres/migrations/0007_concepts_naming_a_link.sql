-- The concepts whose link_paths name a path: the read that follows a stored concept, to link it from the concepts
-- that named it while it was missing. link_paths is an array in the concept's data, and the default operator class
-- of a jsonb GIN index answers `?` — a member of the array — by its key: the statement reads the rows that name
-- the path alone, and no file is detoasted to find them. jsonb_path_ops serves containment alone, not `?`.
CREATE INDEX concepts_naming_a_link ON concepts USING gin ((data->'link_paths'));
