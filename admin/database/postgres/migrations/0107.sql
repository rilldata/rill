-- Set when an embed user is being deleted.
-- A background job then deletes the user's resources and finally the row,
-- so the user is treated as gone everywhere except the embed users list and that job.
ALTER TABLE embed_users ADD COLUMN IF NOT EXISTS deleted_on TIMESTAMPTZ;
