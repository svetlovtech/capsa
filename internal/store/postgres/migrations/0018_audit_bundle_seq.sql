-- The key of a bundle's lint. A bundle's hygiene and review are answered from the lint made after its last write, and
-- the key says whether that lint still stands: the greatest number of the bundle's rows of the audit log. Every write
-- of a bundle carries its row, so the number moves with a write of that bundle and with nothing else — a write of
-- another bundle leaves it where it was. audit_of_bundle orders the rows by the bundle alone, and the greatest number
-- of one bundle's rows asks for each of them; with the two columns in one order the statement reads one entry, at any
-- size.
CREATE INDEX audit_of_bundle_by_seq ON audit_log (bundle_id, seq);
