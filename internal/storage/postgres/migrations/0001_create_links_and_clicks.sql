CREATE TABLE links (
    code       TEXT        PRIMARY KEY,
    url        TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ
);

CREATE TABLE clicks (
    id         BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code       TEXT        NOT NULL REFERENCES links (code) ON DELETE CASCADE,
    clicked_at TIMESTAMPTZ NOT NULL,
    referrer   TEXT        NOT NULL DEFAULT ''
);

CREATE INDEX clicks_code_clicked_at_idx ON clicks (code, clicked_at);
