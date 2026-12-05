-- Only suppression categories; no upstream payloads or credentials.
SET LOCAL lock_timeout = '5s';
ALTER TABLE scheduled_test_results ADD COLUMN IF NOT EXISTS would_apply text[] NOT NULL DEFAULT '{}';
ALTER TABLE channel_monitor_v3_group_probes ADD COLUMN IF NOT EXISTS would_apply text[] NOT NULL DEFAULT '{}';
