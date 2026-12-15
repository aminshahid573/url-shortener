-- Supports keyset pagination of an owner's links, newest first.
CREATE INDEX links_owner_created_idx ON links (owner_id, created_at DESC, code DESC);

-- The new index covers lookups by owner_id on its own.
DROP INDEX links_owner_id_idx;
