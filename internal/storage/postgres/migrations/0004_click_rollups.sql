ALTER TABLE clicks ADD COLUMN device TEXT NOT NULL DEFAULT 'other';

-- Aggregates kept up to date on every insert, so reading statistics costs
-- the same whether a link has ten clicks or ten million.
CREATE TABLE click_totals (
    code            TEXT        PRIMARY KEY REFERENCES links (code) ON DELETE CASCADE,
    clicks          BIGINT      NOT NULL,
    last_clicked_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE click_daily (
    code   TEXT   NOT NULL REFERENCES links (code) ON DELETE CASCADE,
    day    DATE   NOT NULL,
    clicks BIGINT NOT NULL,
    PRIMARY KEY (code, day)
);

CREATE TABLE click_referrers (
    code     TEXT   NOT NULL REFERENCES links (code) ON DELETE CASCADE,
    referrer TEXT   NOT NULL,
    clicks   BIGINT NOT NULL,
    PRIMARY KEY (code, referrer)
);

CREATE TABLE click_devices (
    code   TEXT   NOT NULL REFERENCES links (code) ON DELETE CASCADE,
    device TEXT   NOT NULL,
    clicks BIGINT NOT NULL,
    PRIMARY KEY (code, device)
);

CREATE INDEX click_referrers_top_idx ON click_referrers (code, clicks DESC);

INSERT INTO click_totals (code, clicks, last_clicked_at)
SELECT code, count(*), max(clicked_at) FROM clicks GROUP BY code;

INSERT INTO click_daily (code, day, clicks)
SELECT code, (clicked_at AT TIME ZONE 'UTC')::date, count(*) FROM clicks GROUP BY 1, 2;

INSERT INTO click_referrers (code, referrer, clicks)
SELECT code, referrer, count(*) FROM clicks GROUP BY 1, 2;

INSERT INTO click_devices (code, device, clicks)
SELECT code, device, count(*) FROM clicks GROUP BY 1, 2;
