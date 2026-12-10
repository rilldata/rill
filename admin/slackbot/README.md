# `admin/slackbot`

The Rill app for Slack. People send the app a question in a direct message, and it answers with the analyst agent of a Rill project, running as the Rill user they connected their Slack account to. Their security policies apply as in Rill Cloud, and every answer links back to Rill.

The agent loop stays in the runtime: this package is a Slack client of the runtime's chat API (`CompleteStreaming`), like `rill chat` is a terminal client of it.

People can also mention the app in a channel that a project admin connected to a project with `/rill connect <project>`; it answers in a thread under the message, as the user who asked.

## How a question is answered

1. Slack sends the message to `POST /slack/events` on the admin server (`admin/server/slack.go`), which verifies the request's signature with the app's signing secret and passes it to `Bot.HandleEvent`.
2. `HandleEvent` finds the installation for the Slack workspace, rate limits the sender, and enqueues a `slack_message` River job (`admin/jobs/river/slack.go`). The job is unique per Slack event ID, so Slack's retries are dropped. The request is acknowledged within Slack's three seconds.
3. A worker runs `Bot.HandleMessage` (`turn.go`):
   - The Slack user must have connected a Rill account (`slack_user_links`). If not, the app replies with a link to `/slack/link`, where the person signs in to Rill and confirms the connection; the app then asks them to send their question again.
   - The thread's project is the one it started with (`slack_threads`). A new thread uses the user's default project, or the only project they can access, or the app asks them to choose with a menu (handled by `Bot.HandleInteraction` from `POST /slack/interactions`) and to send their question again.
   - Only one message per thread and user is answered at a time: the thread row is leased while an answer is in progress, and other messages in the thread are retried until it's done.
   - The answer runs with a runtime token issued for the Rill user (`admin.Service.IssueRuntimeTokenForUser`), so it has the user's attributes, security policies and resource restrictions, and the conversation is the user's own. The app checks the project's `chat` feature flag first.
   - A "Working on it…" reply is updated with the analyst's steps while it works, then replaced by the answer.
   - In a channel, the project is the one the channel is connected to (`slack_channels`), optionally limited to one explore dashboard. Replies that only concern the asker (connect prompts, missing access) are ephemeral, so only they see them.
4. The answer is the analyst's Markdown in Slack `markdown` blocks, which render headings, lists, links and tables. Charts are turned off (`disable_charts`) since Slack can't render them; the analyst's citations link to Explore dashboards, and a footer links to the conversation in Rill. Conversations are recorded with the user agent `rill/slack`. A conversation can only be opened by its owner, so in channels the citations are rewritten to `/-/open-query` links, which open the cited query with the access of whoever clicks them, and the footer leaves out the conversation link.

## The `/rill` command

`POST /slack/commands` is answered synchronously with a reply only the user sees (`commands.go`): `help`, `status`, `use <project>` (the default project for direct messages), `connect <project> [explore]` (project admins; connects the current channel) and `disconnect` (the channel, or in a direct message the user's Rill account).

## Installation and settings

An org admin installs the app from the organization's settings: `GET /slack/install` redirects to Slack's consent page, and `GET /slack/oauth/callback` stores the installation (`slack_installations`, bot token encrypted with the database keyring). A Slack workspace is connected to one organization. The `GetSlackIntegration`, `UpdateSlackIntegration` (pause) and `DeleteSlackIntegration` (uninstall) RPCs back the settings page. Uninstalling the app in Slack deletes the installation too (`app_uninstalled`, `tokens_revoked` events).

## Configuration

The admin service serves the app if all three are set, from the app's "Basic Information" page in Slack:

- `RILL_ADMIN_SLACK_CLIENT_ID`
- `RILL_ADMIN_SLACK_CLIENT_SECRET`
- `RILL_ADMIN_SLACK_SIGNING_SECRET`

`manifest.yaml` is the app's Slack manifest: its scopes, events and URLs. When adding a scope, update `Scopes` too; existing installations show the scope as missing until an admin reinstalls the app.

## Trying it locally

Slack only calls and redirects to HTTPS URLs, so the admin service needs a public HTTPS address, such as a Cloudflare quick tunnel.

1. Run Rill Cloud locally with `rill devtool start minimal`, sign in to Rill and deploy a project. Do this before the next steps: once the admin's links point to the tunnel, signing in through Auth0 redirects to the tunnel, which only works if the dev Auth0 application allows that callback URL.
2. Expose the admin service: `cloudflared tunnel --url http://localhost:8080`.
3. Create a Slack app from `manifest.yaml` with the tunnel's URL in place of `https://admin.example.com`, in a workspace where you can install apps: on https://api.slack.com/apps, choose "Create New App" and "Paste a manifest". Slack's "Create and Install" also installs the app in the workspace, but Rill only learns of an installation made from Rill (step 7).
4. Restart the devtool with the three variables above and `RILL_ADMIN_EXTERNAL_GRPC_URL` set to the tunnel's URL, which moves the admin's links (installing the app, Slack's redirect and connecting an account) to the tunnel. Leave `RILL_ADMIN_EXTERNAL_URL` as it is: it is also the issuer of runtime tokens, and the runtime rejects tokens from another issuer.
5. Verify the events request URL on the app's "App Manifest" page in Slack.
6. Give the browser a Rill session on the tunnel's host by copying the `auth` cookie of `localhost:8080` into a cookie for the tunnel's host.
7. Install the app from the organization's Slack settings in Rill, and send the app a direct message in Slack.

## Tests

Slack has no test accounts, so `admin/testadmin` runs a fake of Slack's Web API (`testadmin.FakeSlack`) that records what the app posts. `admin/server/slack_test.go` runs the app end to end against it and a real runtime whose mock AI echoes the question.
