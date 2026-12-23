-- Keep the indefinite Browser Agent hold within the JSON/RFC3339 year range
-- even when PostgreSQL returns a timestamp in a positive-offset time zone.
-- Only rewrite the exact old Browser Agent-owned sentinel; never clear a
-- hold or alter other scheduler reasons, pre-existing holds or deleted rows.
UPDATE accounts
SET temp_unschedulable_until = TIMESTAMPTZ '9999-12-30 00:00:00+00',
    updated_at = NOW()
WHERE deleted_at IS NULL
  AND temp_unschedulable_reason LIKE 'browser_agent:%'
  AND temp_unschedulable_until = TIMESTAMPTZ '9999-12-31 23:59:59+00';
