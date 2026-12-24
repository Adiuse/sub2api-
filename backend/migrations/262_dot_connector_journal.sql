-- Dormant, metadata-only journal for a future authorized Dot transport.
-- No credentials, message text, attachments, or upstream calls are stored here.
CREATE UNIQUE INDEX dot_connector_parent_binding
    ON chatgpt_browser_agents (id,account_id,created_by_admin_id,profile_id);
CREATE TABLE dot_connector_journal (
    agent_id UUID NOT NULL,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    admin_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    profile_id VARCHAR(32) NOT NULL,
    identity_hash BYTEA NOT NULL CHECK (octet_length(identity_hash)=32),
    identity_key_version TEXT NOT NULL CHECK (length(identity_key_version) BETWEEN 1 AND 128),
    dot_id VARCHAR(128) NOT NULL,
    room_id VARCHAR(128) NOT NULL,
    request_id VARCHAR(128) NOT NULL,
    payload_digest BYTEA NOT NULL CHECK (octet_length(payload_digest)=32),
    state VARCHAR(16) NOT NULL DEFAULT 'intent' CHECK (state IN ('intent','unknown','rejected','accepted','completed','failed')),
    message_id VARCHAR(128),
    task_id VARCHAR(128),
    evidence_ref VARCHAR(128),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (agent_id, account_id, admin_id, profile_id, identity_hash, identity_key_version, dot_id, room_id, request_id),
    FOREIGN KEY (agent_id,account_id,admin_id,profile_id)
        REFERENCES chatgpt_browser_agents(id,account_id,created_by_admin_id,profile_id) ON DELETE CASCADE,
    CHECK (dot_id ~ '^[A-Za-z0-9_.:@-]{1,128}$' AND room_id ~ '^[A-Za-z0-9_.:@-]{1,128}$' AND request_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    CHECK (message_id IS NULL OR message_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    CHECK (task_id IS NULL OR (message_id IS NOT NULL AND task_id ~ '^[A-Za-z0-9_.:@-]{1,128}$')),
    CHECK (evidence_ref IS NULL OR evidence_ref ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    CHECK ((state IN ('accepted','completed','failed')) = (message_id IS NOT NULL)),
    CHECK ((state IN ('completed','failed')) = (evidence_ref IS NOT NULL))
);
-- An unresolved send is never automatically forgotten or made retryable.
CREATE UNIQUE INDEX dot_connector_single_unresolved_room
    ON dot_connector_journal (agent_id, account_id, admin_id, profile_id, identity_hash, identity_key_version, dot_id, room_id)
    WHERE state IN ('intent','unknown');
CREATE UNIQUE INDEX dot_connector_unique_receipt
    ON dot_connector_journal (agent_id, account_id, admin_id, profile_id, identity_hash, identity_key_version, dot_id, room_id, message_id)
    WHERE message_id IS NOT NULL;
