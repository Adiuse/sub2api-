-- 258_chatgpt_browser_agents.sql
-- Durable pairing and identity binding for user-owned ChatGPT browser profiles.
-- The device token is never stored in plaintext; only its SHA-256 digest is persisted.
CREATE TABLE IF NOT EXISTS chatgpt_browser_agents (
    id UUID PRIMARY KEY,
    account_id BIGINT NOT NULL UNIQUE REFERENCES accounts(id) ON DELETE CASCADE,
    profile_id VARCHAR(32) NOT NULL,
    device_id VARCHAR(128) NOT NULL,
    device_public_key BYTEA NOT NULL,
    device_token_hash BYTEA NOT NULL UNIQUE,
    created_by_admin_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    status VARCHAR(32) NOT NULL DEFAULT 'pending_identity',
    chatgpt_user_id_hash BYTEA,
    identity_confirmed_at TIMESTAMPTZ,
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

-- A pending pairing is persisted as a hash only. The raw one-time code remains
-- in Gateway memory and is consumed once by the first WSS handshake.
CREATE TABLE IF NOT EXISTS chatgpt_browser_agent_pairings (
    account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    profile_id VARCHAR(32) NOT NULL,
    created_by_admin_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    pairing_code_hash BYTEA NOT NULL UNIQUE,
    failed_attempts INTEGER NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 5),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_chatgpt_browser_agent_pairings_expiry
    ON chatgpt_browser_agent_pairings (expires_at);
