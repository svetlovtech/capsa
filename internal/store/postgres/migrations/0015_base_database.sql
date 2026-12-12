-- A base may live in a database of its own in the instance, and this column names it. Absent — NULL, and no
-- default is given — the base lives in the home database, where the installation is, as every base did before
-- the column stood: the rows that stand mean the home, and nothing is backfilled. A name is written once, at the
-- making of the base, and is read from here after: nothing is derived from a slug at a request.
ALTER TABLE bundles ADD COLUMN database text COLLATE "C";
COMMENT ON COLUMN bundles.database IS 'The database the base lives in, when it is not the home: absent — the base lives in the home database, where the installation is. A name is written once, at the making of the base: b_, the slug''s first 21 runes with every - a _, _, and seven hex characters of the SHA-256 of the base''s id — 30 runes of a-z, 0-9 and _, unique by the id.';
