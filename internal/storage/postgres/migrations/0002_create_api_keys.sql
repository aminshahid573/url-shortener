CREATE TABLE api_keys (
    id          TEXT        PRIMARY KEY,
    name        TEXT        NOT NULL,
    secret_hash BYTEA       NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at  TIMESTAMPTZ
);

-- Links outlive the key that created them; revoking or deleting a key must
-- not break redirects that are already in use.
ALTER TABLE links ADD COLUMN owner_id TEXT REFERENCES api_keys (id) ON DELETE SET NULL;

CREATE INDEX links_owner_id_idx ON links (owner_id) WHERE owner_id IS NOT NULL;
