-- Metadata-only decisions. A re-pair cannot make a possibly applied owner
-- decision retryable. Account deletion removes the local tombstone.
CREATE TABLE dot_connector_approval_journal (
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    admin_id BIGINT NOT NULL,
    agent_id UUID NOT NULL,
    profile_id VARCHAR(32) NOT NULL,
    identity_hash BYTEA NOT NULL CHECK(octet_length(identity_hash)=32),
    identity_key_version TEXT NOT NULL,
    dot_id VARCHAR(129) NOT NULL CHECK(dot_id ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$'),
    room_id VARCHAR(128) NOT NULL CHECK(room_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    approval_id VARCHAR(128) NOT NULL CHECK(approval_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    decision_digest BYTEA NOT NULL CHECK(octet_length(decision_digest)=32),
    state VARCHAR(16) NOT NULL DEFAULT 'intent' CHECK(state IN ('intent','unknown','applied')),
    receipt_id VARCHAR(128) CHECK(receipt_id IS NULL OR receipt_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((state='applied')=(receipt_id IS NOT NULL)),
    PRIMARY KEY (account_id,dot_id,room_id,approval_id)
);
CREATE UNIQUE INDEX dot_connector_approval_receipt_once
 ON dot_connector_approval_journal(account_id,dot_id,room_id,receipt_id)
 WHERE receipt_id IS NOT NULL;

-- The row cannot retain an FK to an agent that will be revoked. Enforce
-- native binding at each write instead, without allowing scope/digest mutation.
CREATE FUNCTION dot_connector_validate_approval_write() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    -- Lock the native row before checking wall-clock lease expiry, including
    -- callers that do not use the Go journal. Revoke/delete must serialize.
    PERFORM 1 FROM chatgpt_browser_agents a
      WHERE a.id=NEW.agent_id AND a.account_id=NEW.account_id
        AND a.created_by_admin_id=NEW.admin_id AND a.profile_id=NEW.profile_id
        AND a.chatgpt_user_id_hash=NEW.identity_hash
        AND a.identity_key_version=NEW.identity_key_version
      FOR SHARE;
    IF NOT FOUND THEN RAISE EXCEPTION 'invalid Dot approval native binding'; END IF;
    PERFORM 1 FROM chatgpt_browser_agents a
      WHERE a.id=NEW.agent_id AND a.status='active'
        AND a.identity_confirmed_at IS NOT NULL AND a.lease_expires_at>clock_timestamp();
    IF NOT FOUND THEN RAISE EXCEPTION 'inactive Dot approval native binding'; END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.state<>'intent' THEN RAISE EXCEPTION 'approval must begin with intent'; END IF;
    ELSE
        IF (OLD.account_id,OLD.admin_id,OLD.agent_id,OLD.profile_id,OLD.identity_hash,OLD.identity_key_version,OLD.dot_id,OLD.room_id,OLD.approval_id,OLD.decision_digest)
           IS DISTINCT FROM
           (NEW.account_id,NEW.admin_id,NEW.agent_id,NEW.profile_id,NEW.identity_hash,NEW.identity_key_version,NEW.dot_id,NEW.room_id,NEW.approval_id,NEW.decision_digest)
        THEN RAISE EXCEPTION 'immutable Dot approval scope or decision'; END IF;
        IF NOT ((OLD.state=NEW.state AND OLD.receipt_id IS NOT DISTINCT FROM NEW.receipt_id)
                OR (OLD.state='intent' AND NEW.state IN ('unknown','applied'))
                OR (OLD.state='unknown' AND NEW.state='applied'))
        THEN RAISE EXCEPTION 'invalid Dot approval transition'; END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER dot_connector_approval_scope_guard
 BEFORE INSERT OR UPDATE ON dot_connector_approval_journal
 FOR EACH ROW EXECUTE FUNCTION dot_connector_validate_approval_write();
