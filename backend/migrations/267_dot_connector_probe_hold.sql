-- A Dot diagnostic must not get a fresh cooldown merely because the same
-- account reconnects, changes Gateway replica or is paired again.
CREATE TABLE dot_connector_probe_holds (
    account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    not_before TIMESTAMPTZ NOT NULL
);
