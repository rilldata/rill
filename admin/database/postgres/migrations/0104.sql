-- Lets an org refuse new public URLs (magic_auth_tokens that are not internal); existing ones keep working.
ALTER TABLE orgs ADD COLUMN disable_public_urls BOOLEAN NOT NULL DEFAULT false;
