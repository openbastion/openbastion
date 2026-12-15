-- ADR-0203: personal terminal snippets. No cross-service user foreign key.
CREATE TABLE snippets (
    id           TEXT PRIMARY KEY CHECK (id ~ '^snp_[a-f0-9]{32}$'),
    owner_id     TEXT NOT NULL CHECK (length(owner_id) BETWEEN 1 AND 256),
    title        TEXT NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 80),
    snippet_text TEXT NOT NULL CHECK (octet_length(snippet_text) BETWEEN 1 AND 4096),
    created_at   TIMESTAMPTZ NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL,
    CHECK (title !~ '[[:cntrl:]]' AND position(chr(8232) in title) = 0 AND position(chr(8233) in title) = 0),
    CHECK (snippet_text !~ '[[:cntrl:]]' AND position(chr(8232) in snippet_text) = 0 AND position(chr(8233) in snippet_text) = 0)
);

CREATE INDEX snippets_owner_created_idx
    ON snippets (owner_id, created_at DESC, id);
