-- The Rill app for Slack installed in a Slack workspace (a Slack "team") for an organization.
-- A workspace is connected to at most one organization, and an organization to at most one workspace.
CREATE TABLE slack_installations (
    id UUID NOT NULL DEFAULT uuid_generate_v4() PRIMARY KEY,
    org_id UUID NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id TEXT NOT NULL,
    team_name TEXT NOT NULL,
    team_url TEXT NOT NULL DEFAULT '',
    app_id TEXT NOT NULL,
    bot_user_id TEXT NOT NULL,
    -- The bot token the app acts with in the workspace, encrypted when a key ID is set
    bot_token TEXT NOT NULL,
    bot_token_encryption_key_id TEXT NOT NULL DEFAULT '',
    -- The OAuth scopes the workspace granted
    scopes TEXT[] NOT NULL DEFAULT '{}'::TEXT[],
    installed_by_user_id UUID REFERENCES users (id) ON DELETE SET NULL,
    -- A paused installation only replies that it is paused
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_on TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_on TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX slack_installations_org_id_idx ON slack_installations (org_id);
CREATE UNIQUE INDEX slack_installations_team_id_idx ON slack_installations (team_id);

-- A Slack user's connection to a Rill user, made by the person signing in to Rill and confirming it.
-- Answers to the Slack user run as the Rill user.
CREATE TABLE slack_user_links (
    installation_id UUID NOT NULL REFERENCES slack_installations (id) ON DELETE CASCADE,
    slack_user_id TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- The project to answer direct messages from, once chosen
    default_project_id UUID REFERENCES projects (id) ON DELETE SET NULL,
    created_on TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_on TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (installation_id, slack_user_id)
);

CREATE INDEX slack_user_links_user_id_idx ON slack_user_links (user_id);

-- A Slack thread answered for a Rill user, and the Rill conversation that continues in it.
-- Each Rill user in a thread has their own conversation, which is always answered from the project the thread started with.
CREATE TABLE slack_threads (
    id UUID NOT NULL DEFAULT uuid_generate_v4() PRIMARY KEY,
    installation_id UUID NOT NULL REFERENCES slack_installations (id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL,
    thread_ts TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- The ID of the conversation in the project's runtime; empty until the first answer starts
    conversation_id TEXT NOT NULL DEFAULT '',
    -- Set while an answer is in progress, so that messages in the thread are answered one at a time
    busy_until TIMESTAMPTZ,
    created_on TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_on TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX slack_threads_thread_user_idx ON slack_threads (installation_id, channel_id, thread_ts, user_id);

-- A Slack channel connected to a project: the app answers mentions in the channel from the project.
CREATE TABLE slack_channels (
    installation_id UUID NOT NULL REFERENCES slack_installations (id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL,
    project_id UUID NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    -- Optional explore dashboard that answers in the channel are limited to
    explore TEXT NOT NULL DEFAULT '',
    connected_by_user_id UUID REFERENCES users (id) ON DELETE SET NULL,
    created_on TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_on TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (installation_id, channel_id)
);
