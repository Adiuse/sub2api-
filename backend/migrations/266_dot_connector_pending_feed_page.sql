-- An in-flight consumer delivery pins the exact page without persisting
-- content. Cursor/seen advance only after correlated durable acknowledgement.
ALTER TABLE dot_connector_feed_cursors ADD COLUMN pending_page_digest BYTEA
    CHECK (pending_page_digest IS NULL OR octet_length(pending_page_digest)=32);
