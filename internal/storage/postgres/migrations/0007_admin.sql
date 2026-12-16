CREATE TABLE admin_users (
    id            BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username      TEXT        NOT NULL UNIQUE,
    password_hash TEXT        NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at TIMESTAMPTZ
);

-- id_hash is the SHA-256 of the session cookie; the cookie itself is never stored.
CREATE TABLE admin_sessions (
    id_hash    TEXT        PRIMARY KEY,
    user_id    BIGINT      NOT NULL REFERENCES admin_users (id) ON DELETE CASCADE,
    csrf_token TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX admin_sessions_expires_idx ON admin_sessions (expires_at);

-- Kept even when the admin account is deleted, so actor is a plain name.
CREATE TABLE audit_log (
    id     BIGINT      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at     TIMESTAMPTZ NOT NULL,
    actor  TEXT        NOT NULL,
    action TEXT        NOT NULL,
    target TEXT        NOT NULL DEFAULT '',
    detail TEXT        NOT NULL DEFAULT '',
    ip     TEXT        NOT NULL DEFAULT ''
);
