-- Dot UI page identifiers contain a tilde and can have 129 characters.
-- Upgrade the previously published draft without dropping existing metadata.
-- The old combined check was unnamed. Find exactly the original check by
-- the three column references and remove only that constraint.
DO $$
DECLARE old_name text;
DECLARE old_count integer;
BEGIN
    SELECT count(*), min(conname) INTO old_count, old_name
    FROM pg_constraint
    WHERE conrelid = 'dot_connector_journal'::regclass
      AND contype = 'c'
      AND pg_get_constraintdef(oid) LIKE '%dot_id%'
      AND pg_get_constraintdef(oid) LIKE '%room_id%'
      AND pg_get_constraintdef(oid) LIKE '%request_id%';
    IF old_count <> 1 THEN
        RAISE EXCEPTION 'expected one legacy Dot journal identifier constraint';
    END IF;
    EXECUTE format('ALTER TABLE dot_connector_journal DROP CONSTRAINT %I', old_name);
END $$;

ALTER TABLE dot_connector_journal ALTER COLUMN dot_id TYPE VARCHAR(129);
ALTER TABLE dot_connector_feed_cursors ALTER COLUMN dot_id TYPE VARCHAR(129);
ALTER TABLE dot_connector_feed_seen ALTER COLUMN dot_id TYPE VARCHAR(129);

-- Preserve prior synthetic/legacy metadata for explicit reconciliation;
-- the current runtime only admits canonical compound Dot IDs.
ALTER TABLE dot_connector_journal ADD CONSTRAINT dot_connector_journal_ids_v2
    CHECK ((dot_id ~ '^[A-Za-z0-9_.:@-]{1,128}$' OR dot_id ~ '^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$')
      AND room_id ~ '^[A-Za-z0-9_.:@-]{1,128}$'
      AND request_id ~ '^[A-Za-z0-9_.:@-]{1,128}$');
