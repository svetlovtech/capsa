-- A case is its base's: the base deleted, its cases go with it, as a base's concepts go. And the section stands
-- in the unique key by its digest, as the question does: a heading of any length is within the index's bound on
-- a row. The row keeps the section as the file writes it.
ALTER TABLE eval_cases ADD CONSTRAINT eval_cases_bundle_fk FOREIGN KEY (bundle_id) REFERENCES bundles (id) ON DELETE CASCADE;
DROP INDEX eval_cases_one;
CREATE UNIQUE INDEX eval_cases_one ON eval_cases (bundle_id, tool, mode, path, md5(section), md5(query));
