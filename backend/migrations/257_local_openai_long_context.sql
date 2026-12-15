-- Only the local long-context creation route can designate a reducer. It is
-- claimed after the preceding map items have finished, within the same job.
ALTER TABLE local_openai_text_batch_items
    ADD COLUMN is_reducer BOOLEAN NOT NULL DEFAULT FALSE;
CREATE UNIQUE INDEX local_openai_text_batch_reducer_idx
    ON local_openai_text_batch_items(batch_id) WHERE is_reducer;
