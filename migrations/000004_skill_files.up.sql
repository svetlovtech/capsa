-- Skill files: the folder of a skill, next to its SKILL.md (roadmap §8.4/§8.6).
--
-- A skill in the Agent Skills format is a directory: SKILL.md — which is the
-- Skill concept, under skills/<name> — plus the scripts, references and
-- templates its instruction needs. Those are the skill files: one row each,
-- relative to the skill's folder. A directory is implied by a file's path and
-- is stored as nothing.
--
-- The files are replaced as a set with every write of the skill and are not
-- versioned: memory_concept_versions keeps the SKILL.md of every version, a
-- file is current only.
--
-- content is a content column: sealed (enc1:…, internal/store/crypt.go) when
-- a content key is set, with the associated data memory:skill_file:<concept
-- id>:<path>:content — a natural key, known before the insert. size and
-- sha256 are fingerprints of the content, like memory_concepts.content_hash.
-- A deleted skill takes its files with it.
CREATE TABLE memory_skill_files (
    id          bigserial PRIMARY KEY,
    concept_id  bigint NOT NULL REFERENCES memory_concepts(id) ON DELETE CASCADE,
    -- path is relative to the skill's folder, slash-separated, normalized.
    path        text NOT NULL,
    -- media_type comes from the file's extension (a fixed table in okf).
    media_type  text NOT NULL,
    size        integer NOT NULL,
    sha256      text NOT NULL,
    content     text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (concept_id, path)
);
