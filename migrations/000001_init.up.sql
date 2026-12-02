-- memory: agent memory on OKF v0.3 (issue #1508).
--
-- The database needs the pgvector extension. It is created by the pgokf
-- Ansible role on the deployed database and by the tests on theirs: the
-- service's own role owns the database but is not a superuser.

CREATE TABLE memory_bundles (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        text NOT NULL UNIQUE,
    title       text NOT NULL,
    description text NOT NULL DEFAULT '',
    okf_version text NOT NULL DEFAULT '0.3',
    -- settings records how the bundle is indexed: embedding provider, model,
    -- dimension. Changing any of them means re-indexing the whole bundle.
    settings    jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE memory_concepts (
    id              bigserial PRIMARY KEY,
    bundle_id       uuid NOT NULL REFERENCES memory_bundles(id) ON DELETE CASCADE,
    -- path is the concept id: the bundle-relative file path without ".md".
    path            text NOT NULL,
    type            text NOT NULL,
    title           text NOT NULL DEFAULT '',
    description     text NOT NULL DEFAULT '',
    tags            text[] NOT NULL DEFAULT '{}',
    -- status is raw: draft | stable | deprecated, or whatever the producer
    -- wrote (only draft and stable are current knowledge).
    status          text NOT NULL DEFAULT 'stable',
    stale_after     timestamptz,
    -- stale_malformed: stale_after is present but did not parse; never fresh.
    stale_malformed boolean NOT NULL DEFAULT false,
    superseded_by   text NOT NULL DEFAULT '',
    -- trust_tier is derived at write time from the CURRENT verified events
    -- (unverified | machine-confirmed | human-reviewed).
    trust_tier      text NOT NULL DEFAULT 'unverified',
    -- frontmatter holds every key as parsed, unknown and x- keys included.
    frontmatter     jsonb NOT NULL,
    body            text NOT NULL,
    -- content is the whole file, for a 1:1 export.
    content         text NOT NULL,
    content_hash    text NOT NULL,
    version         integer NOT NULL DEFAULT 1,
    created_by      text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (bundle_id, path)
);

CREATE INDEX memory_concepts_bundle_idx ON memory_concepts (bundle_id, path);
CREATE INDEX memory_concepts_status_idx ON memory_concepts (bundle_id, status);

CREATE TABLE memory_concept_versions (
    id           bigserial PRIMARY KEY,
    concept_id   bigint NOT NULL REFERENCES memory_concepts(id) ON DELETE CASCADE,
    version      integer NOT NULL,
    content      text NOT NULL,
    content_hash text NOT NULL,
    actor        text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (concept_id, version)
);

CREATE TABLE memory_chunks (
    id         bigserial PRIMARY KEY,
    concept_id bigint NOT NULL REFERENCES memory_concepts(id) ON DELETE CASCADE,
    ord        integer NOT NULL,
    -- heading is the breadcrumb of the chunk's first section.
    heading    text NOT NULL DEFAULT '',
    text       text NOT NULL,
    -- embedding stays NULL until the embedding provider has answered; the
    -- chunk is findable through the full-text index from the start.
    embedding  halfvec(1024),
    -- tsv indexes the heading, the text (russian config stems Latin words
    -- too) and the text with its identifier separators split
    -- (runner_maintenance -> runner maintenance).
    tsv        tsvector GENERATED ALWAYS AS (
                   setweight(to_tsvector('simple', coalesce(heading, '')), 'A') ||
                   setweight(to_tsvector('russian', text), 'B') ||
                   setweight(to_tsvector('simple', regexp_replace(text, '[_.\-/]+', ' ', 'g')), 'C')
               ) STORED,
    UNIQUE (concept_id, ord)
);

CREATE INDEX memory_chunks_tsv_idx ON memory_chunks USING gin (tsv);
CREATE INDEX memory_chunks_concept_idx ON memory_chunks (concept_id);

CREATE TABLE memory_edges (
    id         bigserial PRIMARY KEY,
    bundle_id  uuid NOT NULL REFERENCES memory_bundles(id) ON DELETE CASCADE,
    -- src is the concept the edge leaves; dst is a concept id of the same
    -- bundle (broken links are not edges and are not stored).
    src_id     bigint NOT NULL REFERENCES memory_concepts(id) ON DELETE CASCADE,
    dst_id     bigint NOT NULL REFERENCES memory_concepts(id) ON DELETE CASCADE,
    kind       text NOT NULL,
    UNIQUE (src_id, dst_id, kind)
);

CREATE INDEX memory_edges_dst_idx ON memory_edges (dst_id);

-- episodes are raw memories an agent left through memory_remember; a later
-- phase consolidates them into concepts.
CREATE TABLE memory_episodes (
    id               bigserial PRIMARY KEY,
    bundle_id        uuid NOT NULL REFERENCES memory_bundles(id) ON DELETE CASCADE,
    content          text NOT NULL,
    actor            text NOT NULL,
    happened_at      timestamptz NOT NULL DEFAULT now(),
    consolidated_at  timestamptz
);

CREATE TABLE memory_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name         text NOT NULL UNIQUE,
    -- token_hash is the hex SHA-256 of the plaintext; the plaintext is shown
    -- once, at creation, and never stored.
    token_hash   text NOT NULL UNIQUE,
    -- prefix is the first characters of the plaintext, to recognise a token.
    prefix       text NOT NULL,
    scopes       text[] NOT NULL,
    -- bundle_ids restricts the token to these bundles; NULL means all.
    bundle_ids   uuid[],
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at   timestamptz
);

CREATE TABLE memory_audit_log (
    id         bigserial PRIMARY KEY,
    token_id   uuid,
    actor      text NOT NULL,
    action     text NOT NULL,
    bundle_id  uuid,
    path       text,
    detail     jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX memory_audit_created_idx ON memory_audit_log (created_at DESC);

-- memory_query_log is what the experiment is measured by: whether agents
-- actually search, with which tool, and how well it answered.
CREATE TABLE memory_query_log (
    id         bigserial PRIMARY KEY,
    token_id   uuid,
    tool       text NOT NULL,
    query      text NOT NULL,
    bundle_id  uuid,
    -- mode is vector, or fts when the embedding provider was unavailable.
    mode       text NOT NULL,
    latency_ms integer NOT NULL,
    results    integer NOT NULL,
    top_score  real,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX memory_query_created_idx ON memory_query_log (created_at DESC);
