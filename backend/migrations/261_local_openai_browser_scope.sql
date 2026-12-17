-- Unbound objects keep the original key/group scope. Never assign old objects
-- to a browser account based on the group's current (mutable) configuration.
ALTER TABLE local_openai_objects
    ADD COLUMN IF NOT EXISTS browser_account_id BIGINT NOT NULL DEFAULT 0
    CHECK (browser_account_id >= 0);

-- Earlier draft builds kept the authenticated pin in private response content.
-- Other response rows have empty content. Recover only the recorded pin.
UPDATE local_openai_objects
SET browser_account_id = (convert_from(content, 'UTF8')::jsonb->>'account_id')::bigint
WHERE kind = 'response' AND octet_length(content) > 0 AND browser_account_id = 0;
