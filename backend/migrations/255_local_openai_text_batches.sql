-- Durable local text jobs. A claimed item is never returned to pending.
CREATE TABLE local_openai_text_batches (
    id TEXT PRIMARY KEY,
    api_key_id BIGINT NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    input_file_id TEXT NOT NULL,
    endpoint TEXT NOT NULL CHECK (endpoint IN ('/v1/chat/completions','/v1/responses')),
    client_ip TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}',
    status TEXT NOT NULL CHECK (status IN ('in_progress','cancelling','completed','cancelled','expired','failed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deadline TIMESTAMPTZ NOT NULL,
    retain_until TIMESTAMPTZ NOT NULL,
    next_action_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    output_file_id TEXT,
    error_file_id TEXT,
    total INTEGER NOT NULL CHECK (total BETWEEN 1 AND 1000),
    completed INTEGER NOT NULL DEFAULT 0,
    failed INTEGER NOT NULL DEFAULT 0,
    reserved_bytes BIGINT NOT NULL CHECK (reserved_bytes >= 0),
    reserved_objects INTEGER NOT NULL CHECK (reserved_objects >= 0)
);
CREATE INDEX local_openai_text_batch_due_idx ON local_openai_text_batches(next_action_at,id)
    WHERE status IN ('in_progress','cancelling');
CREATE INDEX local_openai_text_batch_owner_idx ON local_openai_text_batches(api_key_id,group_id,created_at DESC,id DESC);
CREATE INDEX local_openai_text_batch_retention_idx ON local_openai_text_batches(retain_until);
CREATE TABLE local_openai_text_batch_items (
    batch_id TEXT NOT NULL REFERENCES local_openai_text_batches(id) ON DELETE CASCADE,
    ordinal INTEGER NOT NULL,
    custom_id TEXT NOT NULL,
    body BYTEA NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending','running','completed','failed')),
    lease_until TIMESTAMPTZ,
    claim_token TEXT,
    result BYTEA,
    failure_code TEXT,
    PRIMARY KEY (batch_id,ordinal),
    UNIQUE (batch_id,custom_id)
);
CREATE INDEX local_openai_text_batch_items_state_idx ON local_openai_text_batch_items(batch_id,state,ordinal);
