CREATE INDEX IF NOT EXISTS local_openai_objects_expiry_idx
    ON local_openai_objects(expires_at, created_at, id)
    WHERE expires_at IS NOT NULL;
