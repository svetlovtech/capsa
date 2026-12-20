-- A bundle's files: the assets, and the connections a folder of a provider is followed by. An asset is a
-- concept of the type Asset — its row here hangs facts the worker asks by under the concept's row, and the
-- concept is deleted with them. The bytes are never here: a file store holds them by the SHA-256 this row
-- names, and the concept's chunks and vectors are the search's, as every concept's are.
--
-- connections and connection_secrets are made here with their family: no code writes them yet — a connection
-- is built by its own step over the provider's own page. Their columns are the design's (docs/files.md): the
-- cursor where the last pass stopped, the backoff of the failures in a row, and the secret in the database
-- whose protection is the host's, read by the one method that calls the provider and never in an answer.
CREATE TABLE connections (
    id            bigserial PRIMARY KEY,
    bundle_id     text    COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    provider      text    COLLATE "C" NOT NULL,
    title         text    NOT NULL,
    root          text    NOT NULL,
    mime_types    text[]  NOT NULL DEFAULT '{}',
    max_mb        integer NOT NULL,
    cursor        text    NOT NULL DEFAULT '',
    next_pass_at  timestamptz(3) NOT NULL,
    backoff       integer NOT NULL DEFAULT 0,
    state         text    COLLATE "C" NOT NULL,
    created_at    timestamptz(3) NOT NULL,
    updated_at    timestamptz(3) NOT NULL,
    UNIQUE (bundle_id, title)
);

COMMENT ON TABLE connections IS 'A folder of a provider one bundle''s files are followed by. cursor is where the last pass stopped; next_pass_at when the next one is due; backoff the failures in a row, the delay doubled from a minute to an hour. state is active, paused or refused — refused when its token ran out. The secret is in connection_secrets, never in this row.';
COMMENT ON COLUMN connections.mime_types IS 'The types the connection takes, empty for every type a reader reads.';
COMMENT ON COLUMN connections.max_mb IS 'The connection''s own bound of a file in megabytes, under CAPSA_FILE_MAX_MB.';

CREATE TABLE connection_secrets (
    connection_id bigint PRIMARY KEY REFERENCES connections (id) ON DELETE CASCADE,
    secret        jsonb NOT NULL
);

COMMENT ON TABLE connection_secrets IS 'What a provider is called with: in the database, whose protection is the host''s (docs/hardening.md), read by the one method that calls the provider; in no listing, no log line and no answer. Gone with its connection.';

CREATE TABLE assets (
    id              bigserial PRIMARY KEY,
    concept_id      bigint      NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    connection_id   bigint      REFERENCES connections (id) ON DELETE SET NULL,
    external_id     text        COLLATE "C" NOT NULL,
    kind            text        COLLATE "C" NOT NULL,
    name            text        NOT NULL,
    path            text        COLLATE "C" NOT NULL,
    media_type      text        COLLATE "C" NOT NULL,
    size            bigint      NOT NULL,
    source_hash     text        COLLATE "C",
    sha256          text        COLLATE "C",
    modified_at     timestamptz(3),
    link            text,
    state           text        COLLATE "C" NOT NULL,
    attempts        integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz(3),
    created_at      timestamptz(3) NOT NULL,
    updated_at      timestamptz(3) NOT NULL,
    fetched_at      timestamptz(3),
    read_at         timestamptz(3),
    embedded_at     timestamptz(3),
    UNIQUE (connection_id, external_id)
);

COMMENT ON TABLE assets IS 'The facts of a file of a bundle, beside its concept of the type Asset: the concept''s text is the file''s, its chunks and vectors the search''s, and the bytes in a file store under sha256 — NULL until the bytes are in the store. kind is upload or connection; external_id the connection''s id of the file, an upload''s path. state is pending, read, embedded, failed or gone. The concept is deleted with this row, and this row never without it.';
COMMENT ON COLUMN assets.name IS 'The file''s name as its source knows it.';
COMMENT ON COLUMN assets.path IS 'The file''s path as its source knows it — an upload''s name under the bundle. The concept''s path is the frontmatter''s.';
COMMENT ON COLUMN assets.media_type IS 'The type of the bytes: what the reader of them named it, never a client''s alone.';
COMMENT ON COLUMN assets.source_hash IS 'The hash as the source gives it; NULL where it gives none.';
COMMENT ON COLUMN assets.sha256 IS 'The SHA-256 capsa computed of the bytes in the file store, 64 lower-case hex characters; NULL until the bytes are stored.';
COMMENT ON COLUMN assets.link IS 'The page a person opens at the provider; answered as text, never followed.';
COMMENT ON COLUMN assets.state IS 'pending: the bytes or the text are not read; read: the text is the concept''s, its chunks wait for their vectors; embedded: every chunk has its vector; failed: a read failed and an attempt waits; gone: the source lost the file.';
COMMENT ON COLUMN assets.attempts IS 'The attempts made to read the file after a failure.';
COMMENT ON COLUMN assets.next_attempt_at IS 'When the next attempt of a failed file is due; NULL when none waits.';

-- One row for one concept: the changed lane of a concept's write sets the row under the concept by this key.
CREATE UNIQUE INDEX assets_concept ON assets (concept_id);
-- The page of the assets that wait, as the chunks' is: one index, of the states that wait alone.
CREATE INDEX assets_waiting ON assets (state, next_attempt_at) WHERE state IN ('pending', 'failed');
