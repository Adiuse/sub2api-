ALTER TABLE chatgpt_browser_agents
    DROP CONSTRAINT IF EXISTS chk_chatgpt_browser_agents_status,
    ADD COLUMN IF NOT EXISTS state_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ADD COLUMN IF NOT EXISTS identity_key_version TEXT,
    ADD COLUMN IF NOT EXISTS blocked_reason TEXT;
UPDATE chatgpt_browser_agents SET status='identity_pending' WHERE status='pending_identity';
UPDATE chatgpt_browser_agents SET status='identity_mismatch', blocked_reason='legacy_key_repair_required',
    lease_expires_at=NULL WHERE identity_key_version IS NULL AND chatgpt_user_id_hash IS NOT NULL;
ALTER TABLE chatgpt_browser_agents ALTER COLUMN status SET DEFAULT 'identity_pending';
ALTER TABLE chatgpt_browser_agents ADD CONSTRAINT chk_chatgpt_browser_agents_status CHECK
    (status IN ('paired','identity_pending','pending_confirmation','active','offline','agent_offline',
    'profile_offline','identity_mismatch','reauth_required','interaction_required','protocol_incompatible',
    'unsupported_upstream_version','revoked'));
