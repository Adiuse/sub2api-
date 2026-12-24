-- Durable local read reservation and Retry-After hold. No payload, token,
-- upstream URL, or user content is stored. One account cannot rotate its
-- connection/room to obtain a new read budget.
CREATE TABLE dot_connector_read_holds (
    account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    lease_id VARCHAR(32) CHECK(lease_id IS NULL OR lease_id ~ '^[a-f0-9]{32}$'),
    not_before TIMESTAMPTZ NOT NULL,
    failures INTEGER NOT NULL DEFAULT 0 CHECK(failures BETWEEN 0 AND 5)
);
