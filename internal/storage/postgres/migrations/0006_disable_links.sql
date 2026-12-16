-- Set by an administrator to take a link down, for example for abuse.
ALTER TABLE links ADD COLUMN disabled_at TIMESTAMPTZ;
