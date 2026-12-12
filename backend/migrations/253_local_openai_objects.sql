-- Local API objects belong to the authenticated API key and its group, not upstream credentials.
CREATE TABLE IF NOT EXISTS local_openai_objects (
    id TEXT NOT NULL,
    api_key_id BIGINT NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('conversation', 'file', 'upload', 'response')),
    metadata JSONB NOT NULL,
    content BYTEA NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ,
    PRIMARY KEY (api_key_id, group_id, kind, id)
);
CREATE INDEX IF NOT EXISTS local_openai_objects_owner_idx
    ON local_openai_objects(api_key_id, group_id, kind, created_at DESC, id DESC);
