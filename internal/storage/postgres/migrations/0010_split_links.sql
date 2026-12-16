-- Split links send traffic to several weighted destinations. links.url
-- keeps the first variant's URL, so anything that only reads url still
-- gets a working destination.
ALTER TABLE links ADD COLUMN variants JSONB;

ALTER TABLE clicks ADD COLUMN variant TEXT NOT NULL DEFAULT '';

CREATE TABLE click_variants (
    code    TEXT   NOT NULL REFERENCES links (code) ON DELETE CASCADE,
    variant TEXT   NOT NULL,
    clicks  BIGINT NOT NULL,
    PRIMARY KEY (code, variant)
);
