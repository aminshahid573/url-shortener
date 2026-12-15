-- Clicks delivered through the Redis stream carry the stream entry ID. A
-- redelivered click hits this unique index and is skipped, which turns
-- at-least-once delivery into exactly-once counting. Clicks written directly
-- have no ID; NULLs never conflict.
ALTER TABLE clicks ADD COLUMN event_id TEXT;
CREATE UNIQUE INDEX clicks_event_id_key ON clicks (event_id);
