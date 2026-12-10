-- Every table of the store. One schema serves every database of an installation: which rows a database holds
-- is the service's decision, not the schema's. A child stands under a foreign key to its parent and goes when
-- the parent goes. Every text column is in byte order (COLLATE "C"), so that a page by a keyset cursor and a
-- walk by a prefix order as Go's strings do. A column is what a statement filters, orders or guards by, and
-- every instant; what is only carried is the row's data, one jsonb. Every instant is in milliseconds, and the
-- server's clock writes it.

CREATE TABLE bundles (
    id         text        COLLATE "C" PRIMARY KEY,
    slug       text        COLLATE "C" NOT NULL,
    data       jsonb       NOT NULL,
    created_at timestamptz(3) NOT NULL,
    updated_at timestamptz(3) NOT NULL
);
COMMENT ON TABLE bundles IS 'A knowledge base: one OKF bundle. data holds its title, description, okf_version and settings.';
-- A bundle is named by its slug: a lookup by it and the listing in slug order.
CREATE UNIQUE INDEX bundles_by_slug ON bundles (slug);

CREATE TABLE concepts (
    id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    bundle_id        text        COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    path             text        COLLATE "C" NOT NULL,
    key              text        COLLATE "C" NOT NULL,
    type             text        COLLATE "C" NOT NULL,
    status           text        COLLATE "C" NOT NULL,
    version          integer     NOT NULL,
    content_hash     text        COLLATE "C" NOT NULL,
    rank             bigint,
    near_queued      text        COLLATE "C",
    lease_token      text        COLLATE "C",
    lease_holder     text        COLLATE "C",
    lease_claimed_at timestamptz(3),
    lease_until      timestamptz(3),
    lease_session    text        COLLATE "C",
    lease_harness    text        COLLATE "C",
    lease_machine    text        COLLATE "C",
    data             jsonb       NOT NULL,
    created_at       timestamptz(3) NOT NULL,
    updated_at       timestamptz(3) NOT NULL
);
COMMENT ON TABLE concepts IS 'One stored OKF concept. key is the slug of its bundle, a slash, and its path. A task alone carries rank and a lease, the seven lease columns are empty while nobody holds it. data holds title, description, superseded_by, trust_tier, the stale flags, tags as written, frontmatter, body, content and created_by.';
COMMENT ON COLUMN concepts.content_hash IS 'The hash of the stored file: an import compares it with the hash of the file in the directory, beside data.content.';
-- A concept is found by its key, unique; the listing of a bundle is a page over the same index, from a cursor.
CREATE UNIQUE INDEX concepts_by_key ON concepts (key);
-- What a bundle holds: the listing and the count of its concepts, the rows a bundle's deletion takes.
CREATE INDEX concepts_of_bundle ON concepts (bundle_id);
-- The concepts of one type.
CREATE INDEX concepts_of_type ON concepts (type);
-- The concepts in one status.
CREATE INDEX concepts_in_status ON concepts (status);
-- The task queue: the tasks in the order of the board. Only a task has a rank.
CREATE INDEX tasks_in_rank_order ON concepts (rank) WHERE rank IS NOT NULL;
-- The page of the concepts that wait for the pass that makes the edges of the nearest by meaning: one bound, the cursor.
CREATE INDEX concepts_waiting_for_near ON concepts (near_queued) WHERE near_queued IS NOT NULL;

CREATE TABLE chunks (
    concept_id       bigint       NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    ord              integer      NOT NULL,
    text             text         COLLATE "C" NOT NULL,
    embedding        vector,
    embedding_model  text         COLLATE "C",
    pending          boolean      NOT NULL,
    queued           text         COLLATE "C",
    data             jsonb        NOT NULL,
    PRIMARY KEY (concept_id, ord)
);
COMMENT ON TABLE chunks IS 'A piece of a concept, cut from its content. The word search indexes text; the vector search ranks embedding, which is of no fixed width: an index on an expression gives it the width of the model in use. pending is set while the chunk has no vector of the configured model, and queued is its place in the page of the pending, gone with the flag. data holds the heading.';
COMMENT ON COLUMN chunks.embedding IS 'The vector, with no width: pgvector takes any length here, and a search casts it to the width of the model.';
-- The page of the pending chunks in the order of their concepts' keys: one bound, the cursor.
CREATE INDEX chunks_waiting_for_vectors ON chunks (queued) WHERE queued IS NOT NULL;
-- The chunks with no vector of the configured model: the counts by a bundle and the page of a concept.
CREATE INDEX chunks_pending ON chunks (pending) WHERE pending;
-- The chunks whose vector another model made: the pass that makes them again.
CREATE INDEX chunks_by_vector_model ON chunks (embedding_model);

CREATE TABLE versions (
    concept_id   bigint       NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    version      integer      NOT NULL,
    actor        text         COLLATE "C" NOT NULL,
    imported     boolean      NOT NULL DEFAULT false,
    data         jsonb        NOT NULL,
    created_at   timestamptz(3) NOT NULL,
    PRIMARY KEY (concept_id, version)
);
COMMENT ON TABLE versions IS 'One stored version of a concept, newest first: the primary key reads the page backwards. imported marks a version an import wrote. data holds content and content_hash.';
-- The newest version an import wrote of each concept: what the next import decides by.
CREATE INDEX versions_imported ON versions (concept_id, version DESC) WHERE imported;

CREATE TABLE tags (
    id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text   COLLATE "C" NOT NULL
);
COMMENT ON TABLE tags IS 'A tag, stored once under its name.';
CREATE UNIQUE INDEX tags_by_name ON tags (name);

CREATE TABLE concept_tags (
    concept_id bigint NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    tag_id     bigint NOT NULL REFERENCES tags (id),
    position   integer NOT NULL,
    PRIMARY KEY (concept_id, tag_id)
);
COMMENT ON TABLE concept_tags IS 'The tags of a concept, each name once: a search and a listing filter by a tag through this table. position is the name''s place among the concept''s distinct tags, in the order its file first names them; the list as written is in the concept''s data.';
-- The concepts carrying a tag.
CREATE INDEX concept_tags_of_tag ON concept_tags (tag_id, concept_id);

CREATE TABLE links (
    src_id bigint NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    dst_id bigint NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    kind   text   COLLATE "C" NOT NULL,
    PRIMARY KEY (src_id, kind, dst_id)
);
COMMENT ON TABLE links IS 'An OKF link from one concept to another: link, source, resource, superseded_by, depends_on.';
-- The links that reach a concept: its incoming neighbours.
CREATE INDEX links_to_concept ON links (dst_id, kind);

CREATE TABLE near_edges (
    src_id          bigint NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    dst_id          bigint NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    score           real   NOT NULL,
    embedding_model text   COLLATE "C" NOT NULL,
    PRIMARY KEY (src_id, dst_id)
);
COMMENT ON TABLE near_edges IS 'An edge from a concept to one of the concepts nearest to it by the meaning of their chunks. No model makes it: the stored vectors do.';
-- The edges that reach a concept: a changed write drops the edges of both ends.
CREATE INDEX near_edges_to_concept ON near_edges (dst_id);

CREATE TABLE task_notes (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    concept_id bigint      NOT NULL REFERENCES concepts (id) ON DELETE CASCADE,
    at         timestamptz(3) NOT NULL,
    data       jsonb       NOT NULL
);
COMMENT ON TABLE task_notes IS 'A note in a task''s journal. It is not OKF content and never enters a file. data holds the token that wrote it (actor) and the text.';
-- A task's journal, newest first: one bound, the cursor.
CREATE INDEX task_notes_of_task ON task_notes (concept_id, id DESC);

CREATE TABLE audit_log (
    seq       bigint      PRIMARY KEY,
    at        timestamptz(3) NOT NULL DEFAULT now(),
    action    text        COLLATE "C" NOT NULL,
    bundle_id text        COLLATE "C",
    path      text        COLLATE "C",
    changed   boolean     NOT NULL DEFAULT true,
    data      jsonb       NOT NULL
);
COMMENT ON TABLE audit_log IS 'The change feed: one row a write, written in the write''s own transaction. Its number is taken under a lock held to the commit, so the numbers follow the commits and have no gap: a reader at the head has seen every row below it. data holds the token, the actor, the slug of the bundle and the detail (identifiers alone).';
COMMENT ON COLUMN audit_log.changed IS 'false on a write that changed nothing: the feed hides the row.';
-- The changes of one or more bundles.
CREATE INDEX audit_of_bundle ON audit_log (bundle_id);
-- The feed by the kind of the change.
CREATE INDEX audit_by_action ON audit_log (action);
-- The feed shows what changed alone.
CREATE INDEX audit_that_changed ON audit_log (seq) WHERE changed;
-- The feed of one concept.
CREATE INDEX audit_of_path ON audit_log (path);

CREATE TABLE query_log (
    id   bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at   timestamptz(3) NOT NULL,
    tool text        COLLATE "C" NOT NULL,
    mode text        COLLATE "C" NOT NULL,
    data jsonb       NOT NULL
);
COMMENT ON TABLE query_log IS 'One logged search. The newest rows are a page over the primary key, read backwards. data holds the token, the query, the bundle, the latency, the count of the results, the top score and the keys of the hits.';
-- The statistics by tool.
CREATE INDEX query_log_by_tool ON query_log (tool);
-- The statistics by mode.
CREATE INDEX query_log_by_mode ON query_log (mode);

CREATE TABLE usage (
    day      date   NOT NULL,
    role     text   COLLATE "C" NOT NULL,
    kind     text   COLLATE "C" NOT NULL,
    model    text   COLLATE "C" NOT NULL,
    host     text   COLLATE "C" NOT NULL,
    calls    bigint NOT NULL DEFAULT 0,
    errors   bigint NOT NULL DEFAULT 0,
    texts    bigint NOT NULL DEFAULT 0,
    tokens   bigint NOT NULL DEFAULT 0,
    no_usage bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (day, role, kind, model, host)
);
COMMENT ON TABLE usage IS 'One row a day, a role, a kind, a model and a host: what the providers were asked. Names and counts, no text. It is grown, never audited and in no feed. The primary key serves the page of the days asked.';

CREATE TABLE counters (
    name         text        COLLATE "C" PRIMARY KEY,
    value        double precision NOT NULL DEFAULT 0,
    calls        bigint      NOT NULL DEFAULT 0,
    vector_calls bigint      NOT NULL DEFAULT 0,
    latency_sum  double precision NOT NULL DEFAULT 0,
    results_sum  bigint      NOT NULL DEFAULT 0,
    last_at      timestamptz(3)
);
COMMENT ON TABLE counters IS 'The query log''s counters, by name: query_log: is the watermark of the last row folded into the sums, query_log:<tool> a tool''s sums.';

CREATE TABLE meta (
    name  text COLLATE "C" PRIMARY KEY,
    value text COLLATE "C" NOT NULL
);
COMMENT ON TABLE meta IS 'The store''s own settings: embedding-model names the model the chunks were last adopted to, and embedding-model-replaced the one before it.';

CREATE TABLE tokens (
    id           text        COLLATE "C" PRIMARY KEY,
    name         text        COLLATE "C" NOT NULL,
    hash         text        COLLATE "C" NOT NULL,
    data         jsonb       NOT NULL,
    created_at   timestamptz(3) NOT NULL,
    last_used_at timestamptz(3),
    revoked_at   timestamptz(3)
);
COMMENT ON TABLE tokens IS 'An agent''s bearer token. hash is the SHA-256 of the plaintext; the plaintext is never stored. A revoked token''s name is made a form no creation takes, so the name is free again. data holds prefix, scopes, bundle_ids, tool_groups and called.';
-- A token by the hash of what the caller sent: the gate of every request.
CREATE UNIQUE INDEX tokens_by_hash ON tokens (hash);
-- A token by its name.
CREATE UNIQUE INDEX tokens_by_name ON tokens (name);

CREATE TABLE users (
    id            text        COLLATE "C" PRIMARY KEY,
    login         text        COLLATE "C" NOT NULL,
    password_hash text        COLLATE "C" NOT NULL,
    created_at    timestamptz(3) NOT NULL,
    disabled_at   timestamptz(3)
);
COMMENT ON TABLE users IS 'An account of the console''s login. password_hash is held and never read.';
-- A user by the login: nobody logs in under another''s name. The listing in login order is a page over it.
CREATE UNIQUE INDEX users_by_login ON users (login);

CREATE TABLE sessions (
    id           text        COLLATE "C" PRIMARY KEY,
    user_id      text        COLLATE "C" NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    hash         text        COLLATE "C" NOT NULL,
    created_at   timestamptz(3) NOT NULL,
    expires_at   timestamptz(3) NOT NULL,
    last_seen_at timestamptz(3),
    data         jsonb       NOT NULL
);
COMMENT ON TABLE sessions IS 'One login of the console. hash is the SHA-256 of a token of capsa''s own. data holds the login of its user as it stood when the session was made.';
-- A session by the hash its holder sent.
CREATE UNIQUE INDEX sessions_by_hash ON sessions (hash);
-- The sessions of a user.
CREATE INDEX sessions_of_user ON sessions (user_id);
-- The janitor''s page of the sessions that ran out: one bound, the server''s clock.
CREATE INDEX sessions_that_ran_out ON sessions (expires_at);
