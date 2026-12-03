-- Pending OAuth authorization requests from clients that need the user's approval before an authorization code is issued.
CREATE TABLE IF NOT EXISTS authorization_requests (
    id UUID NOT NULL DEFAULT uuid_generate_v4() PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_id UUID NOT NULL REFERENCES auth_clients (id) ON DELETE CASCADE,
    redirect_uri TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    code_challenge_method TEXT NOT NULL,
    state TEXT NOT NULL,
    expires_on TIMESTAMPTZ NOT NULL,
    created_on TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Marks the short-lived tokens that authLoginCallback hands to a custom domain's login callback,
-- so the callback can tell them apart from other user tokens.
ALTER TABLE user_auth_tokens ADD COLUMN IF NOT EXISTS nonce BOOLEAN NOT NULL DEFAULT false;
