-- Raw clicks are split into one partition per UTC month so that old months
-- can be dropped instantly instead of deleted row by row. Statistics come
-- from the rollup tables and are not affected when raw clicks are dropped.
--
-- Everything starts in the default partition. The server moves rows into
-- monthly partitions and creates upcoming months when it starts, and keeps
-- doing so in the background; see Partitions in partitions.go.
--
-- Unique constraints on a partitioned table must include the partition key,
-- so event IDs are now unique per (event_id, clicked_at). A redelivered
-- click carries the same timestamp as the original, so it still conflicts.

ALTER TABLE clicks RENAME TO clicks_unpartitioned;
ALTER TABLE clicks_unpartitioned RENAME CONSTRAINT clicks_code_fkey TO clicks_unpartitioned_code_fkey;
ALTER INDEX clicks_pkey RENAME TO clicks_unpartitioned_pkey;
ALTER INDEX clicks_code_clicked_at_idx RENAME TO clicks_unpartitioned_code_clicked_at_idx;
ALTER INDEX clicks_event_id_key RENAME TO clicks_unpartitioned_event_id_key;
ALTER SEQUENCE clicks_id_seq RENAME TO clicks_unpartitioned_id_seq;

CREATE TABLE clicks (
    id         BIGINT      GENERATED ALWAYS AS IDENTITY,
    code       TEXT        NOT NULL REFERENCES links (code) ON DELETE CASCADE,
    clicked_at TIMESTAMPTZ NOT NULL,
    referrer   TEXT        NOT NULL DEFAULT '',
    device     TEXT        NOT NULL DEFAULT 'other',
    event_id   TEXT,
    PRIMARY KEY (id, clicked_at)
) PARTITION BY RANGE (clicked_at);

CREATE INDEX clicks_code_clicked_at_idx ON clicks (code, clicked_at);
CREATE UNIQUE INDEX clicks_event_id_key ON clicks (event_id, clicked_at);

CREATE TABLE clicks_default PARTITION OF clicks DEFAULT;

INSERT INTO clicks (id, code, clicked_at, referrer, device, event_id)
OVERRIDING SYSTEM VALUE
SELECT id, code, clicked_at, referrer, device, event_id FROM clicks_unpartitioned;

SELECT setval(pg_get_serial_sequence('clicks', 'id'), coalesce(max(id), 0) + 1, false) FROM clicks;

DROP TABLE clicks_unpartitioned;
