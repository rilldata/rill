package server_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs"
	"github.com/rilldata/rill/admin/slackbot"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestSlackApp runs the Rill app for Slack end to end against a real runtime, whose mock AI echoes the user's request,
// and a fake Slack API: installing the app, connecting a Slack user to a Rill account, and answering direct messages.
func TestSlackApp(t *testing.T) {
	fix := testadmin.NewWithOptionalRuntime(t, true)
	ctx := t.Context()
	bot := slackbot.New(fix.Admin, ratelimit.NewNoop())

	// The first user becomes a superuser, so the second one owns the org to avoid confounding effects.
	_, _ = fix.NewUser(t)
	owner, ownerClient := fix.NewUser(t)
	viewer, viewerClient := fix.NewUser(t)
	_, outsiderClient := fix.NewUser(t)
	org, err := ownerClient.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	orgName := org.Organization.Name
	proj := newSlackTestProject(t, fix, ownerClient, orgName, "sales")
	_, err = ownerClient.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: orgName, Project: proj.Name, Email: viewer.Email, Role: "viewer"})
	require.NoError(t, err)

	t.Run("install", func(t *testing.T) {
		// Only org admins can start an installation.
		res := slackGet(t, fix.ExternalURL()+"/slack/install?org="+orgName, viewerClient.Token, nil)
		require.Equal(t, http.StatusForbidden, res.StatusCode)

		res = slackGet(t, fix.ExternalURL()+"/slack/install?org="+orgName, ownerClient.Token, nil)
		require.Equal(t, http.StatusFound, res.StatusCode)
		authorize, err := url.Parse(res.Header.Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "slack.com", authorize.Host)
		require.Equal(t, testadmin.SlackClientID, authorize.Query().Get("client_id"))
		require.Equal(t, strings.Join(slackbot.Scopes, ","), authorize.Query().Get("scope"))
		state := authorize.Query().Get("state")
		require.NotEmpty(t, state)
		cookies := res.Cookies()

		// The callback needs the state of the installation that was started.
		res = slackGet(t, fix.ExternalURL()+"/slack/oauth/callback?state=other&code=abc", ownerClient.Token, cookies)
		require.Equal(t, http.StatusBadRequest, res.StatusCode)

		res = slackGet(t, fix.ExternalURL()+"/slack/oauth/callback?state="+state+"&code=abc", ownerClient.Token, cookies)
		require.Equal(t, http.StatusFound, res.StatusCode)
		require.True(t, strings.HasSuffix(res.Header.Get("Location"), "/"+orgName+"/-/settings/slack?slack_installed=true"), res.Header.Get("Location"))
		exchange := fix.Slack.Calls("oauth.v2.access")
		require.Len(t, exchange, 1)
		require.Equal(t, "abc", exchange[0].Args.Get("code"))

		integration, err := ownerClient.GetSlackIntegration(ctx, &adminv1.GetSlackIntegrationRequest{Org: orgName})
		require.NoError(t, err)
		require.True(t, integration.Available)
		require.Contains(t, integration.InstallUrl, "/slack/install?org="+orgName)
		require.Equal(t, "T1", integration.Installation.TeamId)
		require.Equal(t, "https://example.slack.com/", integration.Installation.TeamUrl)
		require.Empty(t, integration.Installation.MissingScopes)
		require.True(t, integration.Installation.Enabled)

		_, err = viewerClient.GetSlackIntegration(ctx, &adminv1.GetSlackIntegrationRequest{Org: orgName})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})
	inst, err := fix.Admin.DB.FindSlackInstallationForTeam(ctx, "T1")
	require.NoError(t, err)
	require.Equal(t, "xoxb-test-token", inst.BotToken)

	t.Run("requests must be signed by Slack", func(t *testing.T) {
		body := []byte(`{"token":"x","challenge":"abc123","type":"url_verification"}`)
		res := slackPost(t, fix, "/slack/events", "application/json", body, time.Now())
		require.Equal(t, http.StatusOK, res.StatusCode)
		require.Equal(t, "abc123", readBody(t, res))

		// A stale signature could be a replay.
		res = slackPost(t, fix, "/slack/events", "application/json", body, time.Now().Add(-10*time.Minute))
		require.Equal(t, http.StatusUnauthorized, res.StatusCode)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, fix.ExternalURL()+"/slack/events", bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("X-Slack-Request-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
		req.Header.Set("X-Slack-Signature", "v0=0000")
		res, err = http.DefaultClient.Do(req)
		require.NoError(t, err)
		res.Body.Close()
		require.Equal(t, http.StatusUnauthorized, res.StatusCode)
	})

	// The first question in a direct message from a Slack user who hasn't connected a Rill account.
	question := &jobs.SlackMessage{
		EventID:        "Ev1",
		InstallationID: inst.ID,
		ChannelID:      "D1",
		ChannelType:    "im",
		UserID:         "U1",
		Text:           "Which countries had the most orders?",
		TS:             "1700000000.000100",
	}
	var linkURL string
	t.Run("an unknown Slack user is asked to connect their Rill account", func(t *testing.T) {
		// The event enqueues the message, which is answered once per event.
		postSlackMessageEvent(t, fix, question)
		res, err := fix.Admin.Jobs.AnswerSlackMessage(ctx, question)
		require.NoError(t, err)
		require.True(t, res.Duplicate, "the event should have enqueued the same message")

		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, question))
		posts := fix.Slack.Calls("chat.postMessage")
		require.Len(t, posts, 1)
		require.Equal(t, question.TS, posts[0].Args.Get("thread_ts"))
		linkURL = regexp.MustCompile(`"url":"([^"]+/slack/link\?token=[^"]+)"`).FindStringSubmatch(posts[0].Args.Get("blocks"))[1]
	})

	t.Run("connecting requires signing in to Rill and confirming", func(t *testing.T) {
		res := slackGet(t, linkURL, "", nil)
		require.Equal(t, http.StatusTemporaryRedirect, res.StatusCode)
		require.Contains(t, res.Header.Get("Location"), "/auth/login")

		// A Rill user without access to the org's projects can't connect.
		page := readBody(t, slackGet(t, linkURL, outsiderClient.Token, nil))
		require.Contains(t, page, "can&#39;t access any projects")
		require.NotContains(t, page, "<form")

		// The confirmation page shows both accounts.
		page = readBody(t, slackGet(t, linkURL, viewerClient.Token, nil))
		require.Contains(t, page, "Slack U1 in Example")
		require.Contains(t, page, viewer.Email)
		require.Contains(t, page, `<form method="post">`)
		_, err := fix.Admin.DB.FindSlackUserLink(ctx, inst.ID, "U1")
		require.ErrorIs(t, err, database.ErrNotFound, "showing the page must not connect the accounts")

		// A tampered link is refused.
		page = readBody(t, slackPostForm(t, linkURL+"x", viewerClient.Token))
		require.Contains(t, page, "invalid or has expired")

		fix.Slack.Reset()
		page = readBody(t, slackPostForm(t, linkURL, viewerClient.Token))
		require.Contains(t, page, "Connected")
		link, err := fix.Admin.DB.FindSlackUserLink(ctx, inst.ID, "U1")
		require.NoError(t, err)
		require.Equal(t, viewer.ID, link.UserID)

		// The user is told in Slack, and their question is answered.
		posts := fix.Slack.Calls("chat.postMessage")
		require.Len(t, posts, 1)
		require.Contains(t, posts[0].Args.Get("text"), "You're connected to Rill as "+viewer.Email)
		enqueued, err := fix.Admin.Jobs.AnswerSlackMessage(ctx, &jobs.SlackMessage{
			EventID:        "connect:" + inst.ID + ":D1:" + question.TS,
			InstallationID: inst.ID,
			ChannelID:      "D1",
			ChannelType:    "im",
			UserID:         "U1",
			TS:             question.TS,
		})
		require.NoError(t, err)
		require.True(t, enqueued.Duplicate, "connecting should have enqueued answering the question")
	})

	var conversationID string
	t.Run("a question is answered in its thread as the connected Rill user", func(t *testing.T) {
		// The question is answered again after connecting; its text is read back from Slack.
		fix.Slack.SetMessage("D1", question.TS, question.Text)
		replay := *question
		replay.EventID = "connect:" + inst.ID + ":D1:" + question.TS
		replay.Text = ""

		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, &replay))
		posts := fix.Slack.Calls("chat.postMessage")
		require.Len(t, posts, 1)
		require.Equal(t, question.TS, posts[0].Args.Get("thread_ts"))
		require.Contains(t, posts[0].Args.Get("text"), "Working on it")
		updates := fix.Slack.Calls("chat.update")
		require.NotEmpty(t, updates)
		answer := updates[len(updates)-1].Args
		require.Contains(t, answer.Get("blocks"), `"type":"markdown"`)
		require.Contains(t, answer.Get("blocks"), "Echo: "+question.Text)
		require.Contains(t, answer.Get("blocks"), "Continue in Rill")
		require.Contains(t, answer.Get("blocks"), "/"+orgName+"/sales/-/ai/")

		// The conversation is the user's own, labeled as a Slack conversation.
		thread, err := fix.Admin.DB.FindSlackThread(ctx, inst.ID, "D1", question.TS, viewer.ID)
		require.NoError(t, err)
		require.NotEmpty(t, thread.ConversationID)
		require.Nil(t, thread.BusyUntil)
		conversationID = thread.ConversationID
		session := findAISession(t, fix, proj.instanceID, conversationID)
		require.Equal(t, viewer.ID, session.OwnerID)
		require.Equal(t, slackbot.UserAgent, session.UserAgent)
	})

	t.Run("a follow-up in the thread continues the conversation", func(t *testing.T) {
		followUp := &jobs.SlackMessage{
			EventID:        "Ev2",
			InstallationID: inst.ID,
			ChannelID:      "D1",
			ChannelType:    "im",
			UserID:         "U1",
			Text:           "And by city?",
			TS:             "1700000000.000200",
			ThreadTS:       question.TS,
		}
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, followUp))
		updates := fix.Slack.Calls("chat.update")
		require.Contains(t, updates[len(updates)-1].Args.Get("blocks"), "Echo: And by city?")
		thread, err := fix.Admin.DB.FindSlackThread(ctx, inst.ID, "D1", question.TS, viewer.ID)
		require.NoError(t, err)
		require.Equal(t, conversationID, thread.ConversationID)
	})

	t.Run("a user with several projects chooses one", func(t *testing.T) {
		proj2 := newSlackTestProject(t, fix, ownerClient, orgName, "marketing")
		_, err := ownerClient.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: orgName, Project: proj2.Name, Email: viewer.Email, Role: "viewer"})
		require.NoError(t, err)

		msg := &jobs.SlackMessage{
			EventID:        "Ev3",
			InstallationID: inst.ID,
			ChannelID:      "D1",
			ChannelType:    "im",
			UserID:         "U1",
			Text:           "How many leads did we get?",
			TS:             "1700000000.000300",
		}
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, msg))
		posts := fix.Slack.Calls("chat.postMessage")
		require.Len(t, posts, 1)
		blocks := posts[0].Args.Get("blocks")
		require.Contains(t, blocks, `"static_select"`)
		require.Contains(t, blocks, `"text":"marketing"`)
		blockID := regexp.MustCompile(`"block_id":"(rill_select_project\|[^"]*)"`).FindStringSubmatch(blocks)[1]

		payload, err := json.Marshal(map[string]any{
			"type":      "block_actions",
			"team":      map[string]any{"id": "T1"},
			"user":      map[string]any{"id": "U1"},
			"channel":   map[string]any{"id": "D1"},
			"container": map[string]any{"type": "message", "message_ts": "1800000000.999999", "channel_id": "D1"},
			"actions": []any{map[string]any{
				"type":            "static_select",
				"action_id":       "rill_select_project",
				"block_id":        blockID,
				"selected_option": map[string]any{"value": proj2.ID},
			}},
		})
		require.NoError(t, err)
		fix.Slack.Reset()
		res := slackPost(t, fix, "/slack/interactions", "application/x-www-form-urlencoded", []byte(url.Values{"payload": {string(payload)}}.Encode()), time.Now())
		require.Equal(t, http.StatusOK, res.StatusCode)

		link, err := fix.Admin.DB.FindSlackUserLink(ctx, inst.ID, "U1")
		require.NoError(t, err)
		require.Equal(t, proj2.ID, *link.DefaultProjectID)
		updates := fix.Slack.Calls("chat.update")
		require.Len(t, updates, 1)
		require.Contains(t, updates[0].Args.Get("text"), "I'll answer from *marketing*")
		enqueued, err := fix.Admin.Jobs.AnswerSlackMessage(ctx, &jobs.SlackMessage{
			EventID:        "project:" + inst.ID + ":D1:" + msg.TS + ":" + proj2.ID,
			InstallationID: inst.ID,
			ChannelID:      "D1",
			ChannelType:    "im",
			UserID:         "U1",
			TS:             msg.TS,
			ProjectID:      proj2.ID,
		})
		require.NoError(t, err)
		require.True(t, enqueued.Duplicate, "choosing a project should have enqueued answering the question from it")

		// The question is answered from the chosen project, even if the user's default changes before the job runs.
		_, err = fix.Admin.DB.UpdateSlackUserLinkDefaultProject(ctx, inst.ID, "U1", &proj.ID)
		require.NoError(t, err)
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, &jobs.SlackMessage{
			EventID:        "project:" + inst.ID + ":D1:" + msg.TS + ":" + proj2.ID,
			InstallationID: inst.ID,
			ChannelID:      "D1",
			ChannelType:    "im",
			UserID:         "U1",
			Text:           msg.Text,
			TS:             msg.TS,
			ProjectID:      proj2.ID,
		}))
		updates = fix.Slack.Calls("chat.update")
		require.Contains(t, updates[len(updates)-1].Args.Get("blocks"), "Answered from *marketing*")
		_, err = fix.Admin.DB.UpdateSlackUserLinkDefaultProject(ctx, inst.ID, "U1", &proj2.ID)
		require.NoError(t, err)
	})

	t.Run("channels are connected with /rill and answer mentions", func(t *testing.T) {
		// Replies to commands are private. The viewer isn't an admin of the project.
		reply := slackCommand(t, fix, "U1", "C1", "connect sales")
		require.Equal(t, slack.ResponseTypeEphemeral, reply.ResponseType)
		require.Contains(t, reply.Text, "Only admins of *sales*")

		// A Slack user who hasn't connected a Rill account is asked to.
		reply = slackCommand(t, fix, "U3", "C1", "status")
		require.Contains(t, reply.Text, "connect your Rill account")

		// The project's admin connects the channel.
		_, err := fix.Admin.DB.UpsertSlackUserLink(ctx, &database.UpsertSlackUserLinkOptions{InstallationID: inst.ID, SlackUserID: "U2", UserID: owner.ID})
		require.NoError(t, err)
		reply = slackCommand(t, fix, "U2", "C1", "connect sales missing")
		require.Contains(t, reply.Text, "There's no explore dashboard named `missing` in *sales*")
		reply = slackCommand(t, fix, "U2", "C1", "connect sales orders_explore")
		require.Contains(t, reply.Text, "limited to the explore dashboard `orders_explore`")
		reply = slackCommand(t, fix, "U2", "C1", "connect sales")
		require.Contains(t, reply.Text, "Connected this channel to *sales*")
		require.NotContains(t, reply.Text, "limited to")
		require.Contains(t, reply.Text, "Mention <@UBOT>", "the app is mentioned by its bot user, which Slack shows with the app's name in the workspace")
		reply = slackCommand(t, fix, "U2", "C1", "help")
		require.Contains(t, reply.Text, "mention <@UBOT> in a channel")
		reply = slackCommand(t, fix, "U1", "C1", "status")
		require.Contains(t, reply.Text, viewer.Email)
		require.Contains(t, reply.Text, "This channel: connected to *sales*")

		// A mention is answered in a thread in the channel, as the user who asked.
		mention := &jobs.SlackMessage{
			EventID:        "Ev20",
			InstallationID: inst.ID,
			ChannelID:      "C1",
			ChannelType:    "channel",
			UserID:         "U1",
			Text:           "What about Denmark?",
			TS:             "1700000000.002000",
		}
		postSlackMentionEvent(t, fix, mention, "<@UBOT> What about Denmark?")
		enqueued, err := fix.Admin.Jobs.AnswerSlackMessage(ctx, mention)
		require.NoError(t, err)
		require.True(t, enqueued.Duplicate, "the event should have enqueued the message without the mention of the app")
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, mention))
		require.Empty(t, fix.Slack.Calls("chat.postEphemeral"))
		posts := fix.Slack.Calls("chat.postMessage")
		require.Len(t, posts, 1)
		require.Equal(t, "C1", posts[0].Args.Get("channel"))
		require.Equal(t, mention.TS, posts[0].Args.Get("thread_ts"))
		updates := fix.Slack.Calls("chat.update")
		answer := updates[len(updates)-1].Args.Get("blocks")
		require.Contains(t, answer, "Echo: What about Denmark?")
		require.Contains(t, answer, "Answered from *sales*")
		require.NotContains(t, answer, "Continue in Rill", "a conversation link only works for the user who asked")

		// In a channel that isn't connected, only the user who asked is told.
		other := &jobs.SlackMessage{
			EventID:        "Ev21",
			InstallationID: inst.ID,
			ChannelID:      "C2",
			ChannelType:    "channel",
			UserID:         "U1",
			Text:           "Hello?",
			TS:             "1700000000.002100",
		}
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, other))
		require.Empty(t, fix.Slack.Calls("chat.postMessage"))
		ephemeral := fix.Slack.Calls("chat.postEphemeral")
		require.Len(t, ephemeral, 1)
		require.Equal(t, "U1", ephemeral[0].Args.Get("user"))
		require.Contains(t, ephemeral[0].Args.Get("text"), "isn't connected to a Rill project")
		require.Empty(t, ephemeral[0].Args.Get("thread_ts"), "Slack doesn't show that a new thread has a reply only one user sees, so it's posted in the channel")

		// The user chooses the project for direct messages, and the admin disconnects the channel.
		reply = slackCommand(t, fix, "U1", "D1", "use sales")
		require.Contains(t, reply.Text, "I'll answer your direct messages from *sales*")
		reply = slackCommand(t, fix, "U1", "D1", "use other")
		require.Contains(t, reply.Text, "You can't access a project named `other`")
		reply = slackCommand(t, fix, "U2", "C1", "disconnect")
		require.Contains(t, reply.Text, "Disconnected this channel from *sales*")
		_, err = fix.Admin.DB.FindSlackChannel(ctx, inst.ID, "C1")
		require.ErrorIs(t, err, database.ErrNotFound)

		// A thread only continues while the channel is still connected to the thread's project.
		followUp := &jobs.SlackMessage{
			EventID:        "Ev22",
			InstallationID: inst.ID,
			ChannelID:      "C1",
			ChannelType:    "channel",
			UserID:         "U1",
			Text:           "And Sweden?",
			TS:             "1700000000.002200",
			ThreadTS:       mention.TS,
		}
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, followUp))
		require.Empty(t, fix.Slack.Calls("chat.postMessage"))
		notices := fix.Slack.Calls("chat.postEphemeral")
		require.Len(t, notices, 1)
		require.Contains(t, notices[0].Args.Get("text"), "isn't connected to a Rill project")
		require.Equal(t, mention.TS, notices[0].Args.Get("thread_ts"))

		reply = slackCommand(t, fix, "U2", "C1", "connect marketing")
		require.Contains(t, reply.Text, "Connected this channel to *marketing*")
		followUp.EventID = "Ev23"
		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, followUp))
		require.Empty(t, fix.Slack.Calls("chat.postMessage"))
		notices = fix.Slack.Calls("chat.postEphemeral")
		require.Len(t, notices, 1)
		require.Contains(t, notices[0].Args.Get("text"), "now connected to *marketing*")
		reply = slackCommand(t, fix, "U2", "C1", "disconnect")
		require.Contains(t, reply.Text, "Disconnected this channel from *marketing*")
	})

	t.Run("a paused app only says so", func(t *testing.T) {
		res, err := ownerClient.UpdateSlackIntegration(ctx, &adminv1.UpdateSlackIntegrationRequest{Org: orgName, Enabled: new(false)})
		require.NoError(t, err)
		require.False(t, res.Installation.Enabled)
		require.Equal(t, uint32(2), res.Installation.ConnectedUsers, "U1 and U2 connected their Rill accounts")

		fix.Slack.Reset()
		require.NoError(t, bot.HandleMessage(ctx, question))
		posts := fix.Slack.Calls("chat.postMessage")
		require.Len(t, posts, 1)
		require.Contains(t, posts[0].Args.Get("text"), "Rill is paused")
	})

	t.Run("uninstalling removes the app and forgets the workspace", func(t *testing.T) {
		fix.Slack.Reset()
		_, err := ownerClient.DeleteSlackIntegration(ctx, &adminv1.DeleteSlackIntegrationRequest{Org: orgName})
		require.NoError(t, err)
		require.Len(t, fix.Slack.Calls("apps.uninstall"), 1)
		_, err = fix.Admin.DB.FindSlackInstallationForTeam(ctx, "T1")
		require.ErrorIs(t, err, database.ErrNotFound)

		// Messages that were still queued are dropped.
		require.NoError(t, bot.HandleMessage(ctx, question))
		require.Empty(t, fix.Slack.Calls("chat.postMessage"))
	})
}

// slackTestProject is a project created by newSlackTestProject.
type slackTestProject struct {
	*database.Project
	instanceID string
}

// newSlackTestProject creates a project whose deployment is a runtime instance with a metrics view, and the mock AI as its AI connector.
// The instance is created by hand, since provisioning a deployment requires deploying the project.
func newSlackTestProject(t *testing.T, fix *testadmin.Fixture, c *client.Client, org, name string) *slackTestProject {
	ctx := t.Context()
	repoDir := t.TempDir()
	for path, data := range map[string]string{
		"rill.yaml":         "",
		"models/orders.sql": `SELECT '2024-01-01T00:00:00Z'::TIMESTAMP AS __time, 'Denmark' AS country`,
		"metrics/orders.yaml": `
version: 1
type: metrics_view
model: orders
timeseries: __time
dimensions:
- column: country
measures:
- name: orders
  expression: count(*)
`,
		"dashboards/orders_explore.yaml": `
type: explore
metrics_view: orders
`,
	} {
		abs := filepath.Join(repoDir, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), os.ModePerm))
		require.NoError(t, os.WriteFile(abs, []byte(data), 0o644))
	}
	inst := &drivers.Instance{
		Environment:      "prod",
		OLAPConnector:    "duckdb",
		RepoConnector:    "repo",
		CatalogConnector: "catalog",
		AdminConnector:   "noop_admin",
		AIConnector:      "mock_ai",
		Connectors: []*runtimev1.Connector{
			{Type: "file", Name: "repo", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": repoDir}))},
			{Type: "duckdb", Name: "duckdb", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": ":memory:", "mode": "readwrite"}))},
			{Type: "sqlite", Name: "catalog", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": fmt.Sprintf("file:%s-%s-catalog?mode=memory&cache=shared", t.Name(), name)}))},
			{Type: "mock_ai", Name: "mock_ai", Config: testruntime.Must(structpb.NewStruct(map[string]any{}))},
		},
		Variables: map[string]string{"rill.stage_changes": "false", "rill.watch_repo": "false"},
	}
	require.NoError(t, fix.Runtime.CreateInstance(ctx, inst))
	ctrl, err := fix.Runtime.Controller(ctx, inst.ID)
	require.NoError(t, err)
	require.NoError(t, ctrl.WaitUntilIdle(ctx, false))

	_, err = c.CreateProject(ctx, &adminv1.CreateProjectRequest{Org: org, Project: name, ProdSlots: 1, SkipDeploy: true})
	require.NoError(t, err)
	depl, err := c.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{Org: org, Project: name, Environment: "prod"})
	require.NoError(t, err)
	_, err = fix.Admin.DB.UpdateDeploymentUnsafe(ctx, depl.Deployment.Id, &database.UpdateDeploymentUnsafeOptions{
		RuntimeHost:       fix.RuntimeURL(),
		RuntimeInstanceID: inst.ID,
		RuntimeAudience:   fix.RuntimeURL(),
		Status:            database.DeploymentStatusRunning,
		StatusMessage:     "Running",
	})
	require.NoError(t, err)
	proj, err := fix.Admin.DB.FindProjectByName(ctx, org, name)
	require.NoError(t, err)
	return &slackTestProject{Project: proj, instanceID: inst.ID}
}

// findAISession returns an AI session from a runtime instance's catalog.
func findAISession(t *testing.T, fix *testadmin.Fixture, instanceID, sessionID string) *drivers.AISession {
	catalog, release, err := fix.Runtime.Catalog(t.Context(), instanceID)
	require.NoError(t, err)
	defer release()
	session, err := catalog.FindAISession(t.Context(), sessionID)
	require.NoError(t, err)
	return session
}

// postSlackMessageEvent posts a direct message event for a message to the app's events endpoint, as Slack would.
func postSlackMessageEvent(t *testing.T, fix *testadmin.Fixture, msg *jobs.SlackMessage) {
	body, err := json.Marshal(map[string]any{
		"token":      "unused",
		"team_id":    "T1",
		"api_app_id": "A1",
		"type":       "event_callback",
		"event_id":   msg.EventID,
		"event_time": 1700000000,
		"event": map[string]any{
			"type":         "message",
			"channel":      msg.ChannelID,
			"channel_type": msg.ChannelType,
			"user":         msg.UserID,
			"text":         msg.Text,
			"ts":           msg.TS,
			"event_ts":     msg.TS,
		},
	})
	require.NoError(t, err)
	res := slackPost(t, fix, "/slack/events", "application/json", body, time.Now())
	require.Equal(t, http.StatusOK, res.StatusCode)
}

// postSlackMentionEvent posts an event for a message that mentions the app in a channel, as Slack would.
func postSlackMentionEvent(t *testing.T, fix *testadmin.Fixture, msg *jobs.SlackMessage, text string) {
	body, err := json.Marshal(map[string]any{
		"token":      "unused",
		"team_id":    "T1",
		"api_app_id": "A1",
		"type":       "event_callback",
		"event_id":   msg.EventID,
		"event_time": 1700000000,
		"event": map[string]any{
			"type":     "app_mention",
			"channel":  msg.ChannelID,
			"user":     msg.UserID,
			"text":     text,
			"ts":       msg.TS,
			"event_ts": msg.TS,
		},
	})
	require.NoError(t, err)
	res := slackPost(t, fix, "/slack/events", "application/json", body, time.Now())
	require.Equal(t, http.StatusOK, res.StatusCode)
}

// slackCommand runs the /rill command as Slack would, and returns the reply.
func slackCommand(t *testing.T, fix *testadmin.Fixture, userID, channelID, text string) *slack.Msg {
	form := url.Values{"team_id": {"T1"}, "user_id": {userID}, "channel_id": {channelID}, "command": {"/rill"}, "text": {text}}
	res := slackPost(t, fix, "/slack/commands", "application/x-www-form-urlencoded", []byte(form.Encode()), time.Now())
	require.Equal(t, http.StatusOK, res.StatusCode)
	msg := &slack.Msg{}
	require.NoError(t, json.NewDecoder(res.Body).Decode(msg))
	return msg
}

// slackPost sends a request to an endpoint of the app, signed at the given time with the app's signing secret like Slack signs requests.
func slackPost(t *testing.T, fix *testadmin.Fixture, path, contentType string, body []byte, at time.Time) *http.Response {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, fix.ExternalURL()+path, bytes.NewReader(body))
	require.NoError(t, err)
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(testadmin.SlackSigningSecret))
	mac.Write([]byte("v0:" + ts + ":"))
	mac.Write(body)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Slack-Request-Timestamp", ts)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// slackGet sends a GET request with an optional Rill token and cookies, without following redirects.
func slackGet(t *testing.T, u, token string, cookies []*http.Cookie) *http.Response {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, http.NoBody)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := noRedirectClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// slackPostForm submits the form of the page that connects a Slack user to a Rill account.
func slackPostForm(t *testing.T, linkURL, token string) *http.Response {
	u, err := url.Parse(linkURL)
	require.NoError(t, err)
	form := url.Values{"token": {u.Query().Get("token")}}
	u.RawQuery = ""
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := noRedirectClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { res.Body.Close() })
	return res
}

var noRedirectClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func readBody(t *testing.T, res *http.Response) string {
	data, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return string(data)
}
