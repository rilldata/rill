-- Track when the remaining credentials were last used, like the other auth tokens already do.
-- Existing rows start at their creation time, since earlier uses were not recorded.
ALTER TABLE magic_auth_token_sessions ADD COLUMN IF NOT EXISTS used_on TIMESTAMPTZ NOT NULL DEFAULT now();
UPDATE magic_auth_token_sessions SET used_on = created_on;

ALTER TABLE connector_oauth_tokens ADD COLUMN IF NOT EXISTS used_on TIMESTAMPTZ NOT NULL DEFAULT now();
UPDATE connector_oauth_tokens SET used_on = updated_on;

ALTER TABLE slack_installations ADD COLUMN IF NOT EXISTS used_on TIMESTAMPTZ NOT NULL DEFAULT now();
UPDATE slack_installations SET used_on = updated_on;
