ALTER TABLE chatgpt_browser_agent_pairings ADD COLUMN IF NOT EXISTS launch_settings jsonb;
ALTER TABLE chatgpt_browser_agents ADD COLUMN IF NOT EXISTS launch_settings jsonb;
-- Resolve legacy duplicate bindings explicitly before rollout. Never silently delete a device.
CREATE UNIQUE INDEX IF NOT EXISTS uq_browser_agent_web_identity
ON chatgpt_browser_agents (chatgpt_user_id_hash) WHERE chatgpt_user_id_hash IS NOT NULL;
