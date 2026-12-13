-- 258_chatgpt_browser_agents.sql
-- Durable pairing and identity binding for user-owned ChatGPT browser profiles.
-- The device token is never stored in plaintext; only its SHA-256 digest is persisted.
CREATE TABLE IF NOT EXISTS chatgpt_browser_agents (
    id UUID PRIMARY KEY,
    account_id BIGINT NOT NULL UNIQUE REFERENCES accounts(id) ON DELETE CASCADE,
    profile_id VARCHAR(32) NOT NULL,
    device_id VARCHAR(128) NOT NULL,
    device_token_hash BYTEA NOT NULL UNIQUE,
    status VARCHAR(32) NOT NULL DEFAULT 'pending_identity',
    chatgpt_user_id TEXT,
    chatgpt_email TEXT,
    chatgpt_name TEXT,
    last_seen_at TIMESTAMPTZ,
    lease_expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_chatgpt_browser_agents_status
        CHECK (status IN ('pending_identity', 'pending_confirmation', 'active', 'offline', 'identity_mismatch'))
);

CREATE INDEX IF NOT EXISTS idx_chatgpt_browser_agents_lease
    ON chatgpt_browser_agents (lease_expires_at)
    WHERE status IN ('active', 'offline');

CREATE INDEX IF NOT EXISTS idx_chatgpt_browser_agents_status
    ON chatgpt_browser_agents (status, updated_at DESC);
