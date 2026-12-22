-- Metadata-only feed checkpoint; no text, auth credentials, or file URLs.
CREATE TABLE dot_connector_feed_cursors (
    agent_id UUID NOT NULL,
    account_id BIGINT NOT NULL,
    admin_id BIGINT NOT NULL,
    profile_id VARCHAR(32) NOT NULL,
    identity_hash BYTEA NOT NULL CHECK(octet_length(identity_hash)=32),
    identity_key_version TEXT NOT NULL,
    dot_id VARCHAR(128) NOT NULL,
    room_id VARCHAR(128) NOT NULL,
    cursor_id VARCHAR(128) NOT NULL DEFAULT '',
    previous_cursor_id VARCHAR(128) NOT NULL DEFAULT '',
    page_digest BYTEA CHECK(page_digest IS NULL OR octet_length(page_digest)=32),
    item_count INTEGER NOT NULL DEFAULT 0 CHECK(item_count BETWEEN 0 AND 10000),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id),
    FOREIGN KEY (agent_id,account_id,admin_id,profile_id)
        REFERENCES chatgpt_browser_agents(id,account_id,created_by_admin_id,profile_id) ON DELETE CASCADE
);

CREATE TABLE dot_connector_feed_seen (
    agent_id UUID NOT NULL,
    account_id BIGINT NOT NULL,
    admin_id BIGINT NOT NULL,
    profile_id VARCHAR(32) NOT NULL,
    identity_hash BYTEA NOT NULL,
    identity_key_version TEXT NOT NULL,
    dot_id VARCHAR(128) NOT NULL,
    room_id VARCHAR(128) NOT NULL,
    item_id VARCHAR(128) NOT NULL CHECK(item_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    PRIMARY KEY (agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id,item_id),
    FOREIGN KEY (agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id)
        REFERENCES dot_connector_feed_cursors(agent_id,account_id,admin_id,profile_id,identity_hash,identity_key_version,dot_id,room_id) ON DELETE CASCADE
);
