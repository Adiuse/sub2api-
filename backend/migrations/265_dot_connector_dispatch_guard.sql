-- Keep only a non-content dispatch tombstone across Browser Agent re-pairing.
-- Revoking a native agent deletes its journal via FK cascade, but must never
-- make a potentially dispatched message eligible for a new send.
CREATE TABLE dot_connector_dispatch_guards (
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    dot_id VARCHAR(129) NOT NULL,
    room_id VARCHAR(128) NOT NULL,
    request_id VARCHAR(128) NOT NULL,
    journal_agent_id UUID NOT NULL,
    unresolved BOOLEAN NOT NULL,
    receipt_id VARCHAR(128),
    PRIMARY KEY (account_id,dot_id,room_id,request_id)
);
INSERT INTO dot_connector_dispatch_guards
    (account_id,dot_id,room_id,request_id,journal_agent_id,unresolved,receipt_id)
SELECT account_id,dot_id,room_id,request_id,agent_id,state IN ('intent','unknown'),message_id
FROM dot_connector_journal;
-- Conflicting historical records fail migration rather than silently choose.
CREATE UNIQUE INDEX dot_connector_guard_one_unresolved_room
    ON dot_connector_dispatch_guards(account_id,dot_id,room_id) WHERE unresolved;

CREATE UNIQUE INDEX dot_connector_guard_unique_receipt
    ON dot_connector_dispatch_guards(account_id,dot_id,room_id,receipt_id) WHERE receipt_id IS NOT NULL;

CREATE FUNCTION dot_connector_keep_dispatch_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO dot_connector_dispatch_guards
            (account_id,dot_id,room_id,request_id,journal_agent_id,unresolved,receipt_id)
        VALUES (NEW.account_id,NEW.dot_id,NEW.room_id,NEW.request_id,
                NEW.agent_id,NEW.state IN ('intent','unknown'),NEW.message_id);
    ELSE
        UPDATE dot_connector_dispatch_guards SET unresolved = NEW.state IN ('intent','unknown'), receipt_id=NEW.message_id
        WHERE account_id=NEW.account_id AND dot_id=NEW.dot_id AND room_id=NEW.room_id
          AND request_id=NEW.request_id AND journal_agent_id=NEW.agent_id;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'missing Dot dispatch guard';
        END IF;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER dot_connector_dispatch_guard
    AFTER INSERT OR UPDATE OF state ON dot_connector_journal
    FOR EACH ROW EXECUTE FUNCTION dot_connector_keep_dispatch_guard();
