package slackbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/client"
	"github.com/slack-go/slack"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// runtimeTokenTTL is the lifetime of the runtime token an answer runs with.
	runtimeTokenTTL = time.Hour
	// progressInterval is the minimum time between updates of the progress shown while an answer is in progress.
	progressInterval = time.Second
	// failUpdateTimeout bounds replacing the progress with an error, which runs even when the turn's deadline has passed.
	failUpdateTimeout = 10 * time.Second
	// maxProjectChoices is the number of projects a user can choose from in Slack (Slack's limit for a menu).
	maxProjectChoices = 100
	// selectProjectActionID identifies the project menu in interactions (see handleProjectChoice).
	selectProjectActionID = "rill_select_project"
)

// ErrThreadBusy is returned by HandleMessage when an earlier message in the same thread is still being answered for the user.
// The caller should retry the message shortly, so that the messages of a thread are answered in order.
var ErrThreadBusy = errors.New("slackbot: an earlier message in the thread is still being answered")

// HandleMessage answers a message to the app.
// It tells the user in Slack about problems they can act on (such as a missing connection or access),
// and only returns an error if something unexpected went wrong, or ErrThreadBusy.
func (b *Bot) HandleMessage(ctx context.Context, msg *jobs.SlackMessage) error {
	inst, err := b.admin.DB.FindSlackInstallation(ctx, msg.InstallationID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil // The app was uninstalled since the message was received
		}
		return err
	}
	t := &turn{
		bot:      b,
		inst:     inst,
		api:      b.client(inst.BotToken),
		msg:      msg,
		threadTS: msg.ThreadTS,
		logger:   b.logger.With(zap.String("team_id", inst.TeamID), zap.String("channel_id", msg.ChannelID), zap.String("ts", msg.TS)),
	}
	// A message that isn't in a thread is answered in a new thread under it.
	if t.threadTS == "" {
		t.threadTS = msg.TS
	}
	return t.run(ctx)
}

// turn answers one message.
type turn struct {
	bot      *Bot
	inst     *database.SlackInstallation
	api      *slack.Client
	msg      *jobs.SlackMessage
	threadTS string
	logger   *zap.Logger
}

func (t *turn) run(ctx context.Context) error {
	if !t.inst.Enabled {
		return t.notice(ctx, textReply("Rill is paused in this workspace. An admin of the Rill organization can resume it in the organization's settings."))
	}

	org, err := t.bot.admin.DB.FindOrganization(ctx, t.inst.OrgID)
	if err != nil {
		return err
	}

	// The Slack user must have connected their Rill account.
	link, err := t.bot.admin.DB.FindSlackUserLink(ctx, t.inst.ID, t.msg.UserID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return t.promptConnect(ctx, org)
		}
		return err
	}
	user, err := t.bot.admin.DB.FindUser(ctx, link.UserID)
	if err != nil {
		return err
	}

	// A message replayed after the user connected their account or chose a project is read back from Slack.
	text := t.msg.Text
	if text == "" {
		text, err = t.messageText(ctx)
		if err != nil {
			t.logger.Warn("failed to read message from slack", zap.Error(err))
			return t.notice(ctx, textReply("I couldn't read your earlier message. Please ask your question again."))
		}
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return t.notice(ctx, textReply("Ask me a question about your data, for example _What were our top 10 customers by revenue last month?_"))
	}

	// A thread keeps the project it started with. A new thread in a channel is answered from the channel's project.
	var proj *database.Project
	var explore string
	thread, err := t.bot.admin.DB.FindSlackThread(ctx, t.inst.ID, t.msg.ChannelID, t.threadTS, user.ID)
	switch {
	case err == nil && t.inChannel():
		// A thread in a channel only continues while the channel is still connected to the thread's project.
		proj, explore, err = t.channelProject(ctx)
		if err != nil || proj == nil {
			return err
		}
		if proj.ID != thread.ProjectID {
			return t.notice(ctx, textReply(fmt.Sprintf("This channel is now connected to *%s*. Mention me in a new message, outside this thread, to ask about it.", escapeMrkdwn(proj.Name))))
		}
	case err == nil:
		proj, err = t.bot.admin.DB.FindProject(ctx, thread.ProjectID)
		if err != nil {
			return err
		}
	case errors.Is(err, database.ErrNotFound):
		switch {
		case t.inChannel():
			proj, explore, err = t.channelProject(ctx)
		case t.msg.ProjectID != "":
			// The user chose the project in a menu, which checked their access; answering checks it again.
			proj, err = t.bot.admin.DB.FindProject(ctx, t.msg.ProjectID)
		default:
			proj, err = t.chooseProject(ctx, org, user, link)
		}
		if err != nil || proj == nil {
			return err
		}
	default:
		return err
	}

	// Answer the messages of a thread one at a time, so they continue the conversation in order.
	thread, ok, err := t.bot.admin.DB.AcquireSlackThread(ctx, &database.AcquireSlackThreadOptions{
		InstallationID: t.inst.ID,
		ChannelID:      t.msg.ChannelID,
		ThreadTS:       t.threadTS,
		UserID:         user.ID,
		ProjectID:      proj.ID,
		BusyUntil:      time.Now().Add(TurnTimeout),
	})
	if err != nil {
		return err
	}
	if !ok {
		return ErrThreadBusy
	}
	conversationID := thread.ConversationID
	defer func() {
		err := t.bot.admin.DB.ReleaseSlackThread(context.WithoutCancel(ctx), thread.ID, conversationID)
		if err != nil {
			t.logger.Error("failed to release slack thread", zap.String("thread_id", thread.ID), zap.Error(err))
		}
	}()

	return t.answer(ctx, org, user, proj, explore, text, &conversationID)
}

// answer answers a question from a project as a user, continuing the conversation with the given ID (or starting one if it's empty).
// If explore is set, the answer is limited to that explore dashboard.
// The ID of the conversation is updated once it is known.
func (t *turn) answer(ctx context.Context, org *database.Organization, user *database.User, proj *database.Project, explore, text string, conversationID *string) error {
	urls := t.bot.orgURLs(org)
	projectURL := urls.Project(org.Name, proj.Name)
	projectRef := fmt.Sprintf("<%s|%s>", projectURL, escapeMrkdwn(proj.Name))

	// Check that the project can answer before replying in the thread, so that problems are only shown to the user who asked.
	if proj.PrimaryDeploymentID == nil {
		return t.notice(ctx, textReply(fmt.Sprintf("%s isn't deployed, so I can't answer from it.", projectRef)))
	}
	depl, err := t.bot.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return err
	}
	if depl.Status != database.DeploymentStatusRunning || depl.RuntimeHost == "" {
		return t.notice(ctx, textReply(fmt.Sprintf("%s is starting up. Open it in Rill to wake it up, then ask me again in a minute.", projectRef)))
	}
	jwt, err := t.bot.admin.IssueRuntimeTokenForUser(ctx, proj, depl, user.ID, runtimeTokenTTL)
	if err != nil {
		if errors.Is(err, admin.ErrNoProdAccess) {
			return t.notice(ctx, textReply(fmt.Sprintf("You don't have access to %s in Rill. Ask an admin of the project to add you.", projectRef)))
		}
		return err
	}
	rt, err := client.New(depl.RuntimeHost, jwt)
	if err != nil {
		return err
	}
	defer rt.Close()
	t.bot.admin.Used.Deployment(depl.ID)
	instRes, err := rt.GetInstance(ctx, &runtimev1.GetInstanceRequest{InstanceId: depl.RuntimeInstanceID})
	if err != nil {
		t.logger.Warn("failed to get instance", zap.String("project_id", proj.ID), zap.Error(err))
		return t.notice(ctx, textReply(fmt.Sprintf("I couldn't reach %s. Please try again in a minute.", projectRef)))
	}
	if !instRes.Instance.FeatureFlags["chat"] {
		return t.notice(ctx, textReply(fmt.Sprintf("AI answers are turned off for %s.", projectRef)))
	}

	placeholderTS, err := t.post(ctx, textReply(progressText(nil)))
	if err != nil {
		return fmt.Errorf("failed to post a reply: %w", err)
	}
	// The answer isn't retried after the placeholder is posted, so every failure from here on is reported in its place,
	// including when the turn's deadline has passed.
	fail := func(mrkdwn string) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), failUpdateTimeout)
		defer cancel()
		_, _, _, err := t.api.UpdateMessageContext(ctx, t.msg.ChannelID, placeholderTS, textReply(mrkdwn).options()...)
		return err
	}

	res, err := t.complete(ctx, rt, depl.RuntimeInstanceID, explore, conversationID, text, placeholderTS)
	if err != nil && *conversationID != "" && status.Code(err) == codes.NotFound {
		// The conversation is gone, for example because the project was redeployed; start a new one.
		t.logger.Info("slack thread's conversation not found, starting a new one", zap.String("conversation_id", *conversationID))
		*conversationID = ""
		res, err = t.complete(ctx, rt, depl.RuntimeInstanceID, explore, conversationID, text, placeholderTS)
		if err == nil {
			res.answer = "_I couldn't find our earlier conversation, so I started a new one._\n\n" + res.answer
		}
	}
	// The conversation is the user's own, so it is only linked in direct messages.
	conversationURL := ""
	if *conversationID != "" && !t.inChannel() {
		conversationURL = projectURL + "/-/ai/" + url.PathEscape(*conversationID)
	}
	if err != nil {
		t.logger.Warn("failed to answer slack message", zap.String("project_id", proj.ID), zap.Error(err))
		msg := "Something went wrong while answering."
		if status.Code(err) == codes.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
			msg = "Answering took too long."
		}
		if conversationURL != "" {
			msg += fmt.Sprintf(" You can <%s|continue in Rill>.", conversationURL)
		}
		return fail(msg)
	}

	answer := res.answer
	if t.inChannel() {
		// Links to the conversation only work for the user who asked, so link to the cited queries instead.
		answer = openQueryLinks(answer, res.queries)
	}
	return t.postAnswer(ctx, placeholderTS, answer, footerText(proj.Name, conversationURL))
}

// completion is an answer of the analyst agent.
type completion struct {
	answer string
	// queries are the arguments of the analyst's query_metrics_view calls, by the ID of the call's message.
	queries map[string]string
}

// complete asks the project's analyst agent and returns its answer.
// While the agent works, it shows the agent's steps in place of the placeholder message.
func (t *turn) complete(ctx context.Context, rt *client.Client, instanceID, explore string, conversationID *string, prompt, placeholderTS string) (*completion, error) {
	stream, err := rt.CompleteStreaming(ctx, &runtimev1.CompleteStreamingRequest{
		InstanceId:     instanceID,
		ConversationId: *conversationID,
		UserAgent:      UserAgent,
		Prompt:         prompt,
		Agent:          ai.AnalystAgentName,
		AnalystAgentContext: &runtimev1.AnalystAgentContext{
			Explore: explore,
			// Slack can't render the analyst's charts, so the answers use text and tables, and link to Rill for visuals.
			DisableCharts: true,
		},
	})
	if err != nil {
		return nil, err
	}

	queries := make(map[string]string)
	var steps []string
	var lastProgress time.Time
	var callID string
	for {
		res, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			// The runtime can end the stream before it sent the call's last messages, but it saves them first.
			return t.savedAnswer(ctx, rt, instanceID, *conversationID, callID, queries)
		}
		if err != nil {
			return nil, err
		}
		if *conversationID == "" {
			*conversationID = res.ConversationId
		}
		msg := res.Message
		if msg == nil {
			continue
		}

		// The result of the top-level call is the answer.
		if msg.Tool == ai.RouterAgentName {
			if msg.Type == string(ai.MessageTypeResult) {
				return routerAnswer(msg, queries)
			}
			if msg.Type == string(ai.MessageTypeCall) && msg.ParentId == "" {
				callID = msg.Id
			}
		}

		// Show the steps of the analyst, at most once per progressInterval.
		if msg.Type == string(ai.MessageTypeCall) {
			if msg.Tool == ai.QueryMetricsViewName {
				queries[msg.Id] = msg.ContentData
			}
			step := progressStep(msg.Tool, msg.ContentData)
			if step == "" {
				continue
			}
			steps = append(steps, step)
			if time.Since(lastProgress) >= progressInterval {
				lastProgress = time.Now()
				_, _, _, err := t.api.UpdateMessageContext(ctx, t.msg.ChannelID, placeholderTS, textReply(progressText(steps)).options()...)
				if err != nil {
					t.logger.Warn("failed to update progress", zap.Error(err))
				}
			}
		}
	}
}

// savedAnswer reads the answer to the call with the given ID from the saved conversation,
// for when the stream ended before the runtime sent it.
func (t *turn) savedAnswer(ctx context.Context, rt *client.Client, instanceID, conversationID, callID string, queries map[string]string) (*completion, error) {
	if conversationID == "" || callID == "" {
		return nil, errors.New("the conversation ended without an answer")
	}
	res, err := rt.GetConversation(ctx, &runtimev1.GetConversationRequest{InstanceId: instanceID, ConversationId: conversationID})
	if err != nil {
		return nil, err
	}
	var answer *runtimev1.Message
	for _, msg := range res.Messages {
		if msg.Tool == ai.QueryMetricsViewName && msg.Type == string(ai.MessageTypeCall) {
			queries[msg.Id] = msg.ContentData
		}
		if msg.ParentId == callID && msg.Tool == ai.RouterAgentName && msg.Type == string(ai.MessageTypeResult) {
			answer = msg
		}
	}
	if answer == nil {
		return nil, errors.New("the conversation ended without an answer")
	}
	return routerAnswer(answer, queries)
}

// postAnswer replaces the placeholder message with the answer, and posts any further parts of a long answer after it.
// If Slack rejects the formatted answer, it posts it as plain text instead.
func (t *turn) postAnswer(ctx context.Context, placeholderTS, answer, footer string) error {
	err := t.replaceAndPost(ctx, placeholderTS, answerReplies(answer, footer))
	var slackErr slack.SlackErrorResponse
	if errors.As(err, &slackErr) && strings.HasPrefix(slackErr.Err, "invalid_blocks") {
		t.logger.Warn("slack rejected the formatted answer, posting it as plain text", zap.Error(err))
		err = t.replaceAndPost(ctx, placeholderTS, plainAnswerReplies(answer, footer))
	}
	return err
}

func (t *turn) replaceAndPost(ctx context.Context, placeholderTS string, replies []reply) error {
	_, _, _, err := t.api.UpdateMessageContext(ctx, t.msg.ChannelID, placeholderTS, replies[0].options()...)
	if err != nil {
		return err
	}
	for _, r := range replies[1:] {
		if _, err := t.post(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// channelProject returns the project that the channel of the message is connected to, and the explore dashboard answers are limited to.
// If the channel isn't connected, it tells the user how to connect it and returns nil.
func (t *turn) channelProject(ctx context.Context) (*database.Project, string, error) {
	ch, err := t.bot.admin.DB.FindSlackChannel(ctx, t.inst.ID, t.msg.ChannelID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, "", t.notice(ctx, textReply("This channel isn't connected to a Rill project yet. A project admin can connect it with `/rill connect <project>`."))
		}
		return nil, "", err
	}
	proj, err := t.bot.admin.DB.FindProject(ctx, ch.ProjectID)
	if err != nil {
		return nil, "", err
	}
	return proj, ch.Explore, nil
}

// chooseProject returns the project to answer a user's new thread from.
// If it can't choose one, it tells the user why or asks them to choose, and returns nil.
func (t *turn) chooseProject(ctx context.Context, org *database.Organization, user *database.User, link *database.SlackUserLink) (*database.Project, error) {
	if link.DefaultProjectID != nil {
		proj, err := t.bot.admin.DB.FindProject(ctx, *link.DefaultProjectID)
		if err == nil {
			return proj, nil
		}
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
	}

	projs, err := t.bot.ProjectsForUser(ctx, org, user.ID)
	if err != nil {
		return nil, err
	}
	switch len(projs) {
	case 0:
		return nil, t.notice(ctx, textReply(fmt.Sprintf(
			"Your Rill account (%s) can't access any projects in %s yet. Ask an admin of the organization to add you to a project.",
			escapeMrkdwn(user.Email), escapeMrkdwn(orgDisplayName(org)),
		)))
	case 1:
		return projs[0], nil
	}

	// Ask the user to choose; the choice is handled by handleProjectChoice.
	options := make([]*slack.OptionBlockObject, 0, min(len(projs), maxProjectChoices))
	for _, p := range projs[:min(len(projs), maxProjectChoices)] {
		options = append(options, slack.NewOptionBlockObject(p.ID, slack.NewTextBlockObject(slack.PlainTextType, p.Name, false, false), nil))
	}
	menu := slack.NewOptionsSelectBlockElement(slack.OptTypeStatic, slack.NewTextBlockObject(slack.PlainTextType, "Choose a project", false, false), selectProjectActionID, options...)
	prompt := "Which project should I answer from? I'll remember your choice for your next questions."
	return nil, t.notice(ctx, reply{
		text: prompt,
		blocks: []slack.Block{
			slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, prompt, false, false), nil, nil),
			slack.NewActionBlock(projectChoiceBlockID(t.msg), menu),
		},
	})
}

// promptConnect asks the user to connect their Rill account, with a link that only they see.
func (t *turn) promptConnect(ctx context.Context, org *database.Organization) error {
	linkURL, err := t.bot.LinkURL(&LinkRequest{
		InstallationID: t.inst.ID,
		SlackUserID:    t.msg.UserID,
		ChannelID:      t.msg.ChannelID,
		ChannelType:    t.msg.ChannelType,
		MessageTS:      t.msg.TS,
		ThreadTS:       t.msg.ThreadTS,
	})
	if err != nil {
		return err
	}
	text := fmt.Sprintf("To answer with your data, connect your Rill account. You sign in to Rill once, and my answers then use your own access to %s's projects.", escapeMrkdwn(orgDisplayName(org)))
	button := slack.NewButtonBlockElement("rill_connect", "", slack.NewTextBlockObject(slack.PlainTextType, "Connect Rill account", false, false))
	button.URL = linkURL
	button.Style = slack.StylePrimary
	return t.notice(ctx, reply{
		text: text,
		blocks: []slack.Block{
			slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, text, false, false), nil, nil),
			slack.NewActionBlock("", button),
			slack.NewContextBlock("", slack.NewTextBlockObject(slack.MarkdownType, "This link is only for you and expires in 30 minutes.", false, false)),
		},
	})
}

// inChannel reports whether the message was posted in a channel rather than in a direct message with the app.
func (t *turn) inChannel() bool {
	return t.msg.ChannelType != "im"
}

// post posts a reply in the thread of the message.
func (t *turn) post(ctx context.Context, r reply) (string, error) {
	opts := append(r.options(), slack.MsgOptionTS(t.threadTS), slack.MsgOptionDisableLinkUnfurl(), slack.MsgOptionDisableMediaUnfurl())
	_, ts, err := t.api.PostMessageContext(ctx, t.msg.ChannelID, opts...)
	return ts, err
}

// notice posts a reply that only concerns the user who sent the message:
// in a direct message it's a normal reply, and in a channel it is only visible to them.
func (t *turn) notice(ctx context.Context, r reply) error {
	if !t.inChannel() {
		_, err := t.post(ctx, r)
		return err
	}
	_, err := t.api.PostEphemeralContext(ctx, t.msg.ChannelID, t.msg.UserID, append(r.options(), ephemeralThreadOption(t.msg.ThreadTS)...)...)
	return err
}

// messageText reads the text of the message from Slack.
func (t *turn) messageText(ctx context.Context) (string, error) {
	if t.msg.ThreadTS != "" && t.msg.ThreadTS != t.msg.TS {
		msgs, _, _, err := t.api.GetConversationRepliesContext(ctx, &slack.GetConversationRepliesParameters{
			ChannelID: t.msg.ChannelID,
			Timestamp: t.msg.ThreadTS,
			Latest:    t.msg.TS,
			Oldest:    t.msg.TS,
			Inclusive: true,
			Limit:     1,
		})
		if err != nil {
			return "", err
		}
		for i := range msgs {
			if msgs[i].Timestamp == t.msg.TS {
				return msgs[i].Text, nil
			}
		}
		return "", errors.New("message not found")
	}

	res, err := t.api.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{
		ChannelID: t.msg.ChannelID,
		Latest:    t.msg.TS,
		Oldest:    t.msg.TS,
		Inclusive: true,
		Limit:     1,
	})
	if err != nil {
		return "", err
	}
	if len(res.Messages) == 0 {
		return "", errors.New("message not found")
	}
	return res.Messages[0].Text, nil
}

// ProjectsForUser returns the projects in an organization that a user can ask questions about: those with a production deployment that they can read.
func (b *Bot) ProjectsForUser(ctx context.Context, org *database.Organization, userID string) ([]*database.Project, error) {
	orgPerms, err := b.admin.OrganizationPermissionsForUser(ctx, org.ID, userID)
	if err != nil {
		return nil, err
	}
	var projs []*database.Project
	if orgPerms.ReadProjects {
		projs, err = b.admin.DB.FindProjectsForOrganization(ctx, org.ID, nil, "", maxProjectChoices*2)
	} else {
		projs, err = b.admin.DB.FindProjectsForOrgAndUser(ctx, org.ID, userID, true, true, nil, "", maxProjectChoices*2)
	}
	if err != nil {
		return nil, err
	}

	var res []*database.Project
	for _, p := range projs {
		if p.PrimaryDeploymentID == nil {
			continue
		}
		perms, err := b.admin.ProjectPermissionsForUser(ctx, p.ID, userID, orgPerms)
		if err != nil {
			return nil, err
		}
		if perms.ReadProd || p.Public {
			res = append(res, p)
		}
	}
	return res, nil
}

// projectChoiceBlockID identifies the message a project menu was posted for, so the message can be answered once a project is chosen.
func projectChoiceBlockID(msg *jobs.SlackMessage) string {
	return strings.Join([]string{selectProjectActionID, msg.ChannelType, msg.TS, msg.ThreadTS}, "|")
}

// parseProjectChoiceBlockID reverses projectChoiceBlockID.
func parseProjectChoiceBlockID(blockID string) (channelType, ts, threadTS string, ok bool) {
	parts := strings.Split(blockID, "|")
	if len(parts) != 4 || parts[0] != selectProjectActionID || parts[2] == "" {
		return "", "", "", false
	}
	return parts[1], parts[2], parts[3], true
}

// orgDisplayName returns the name to refer to an organization by.
func orgDisplayName(org *database.Organization) string {
	if org.DisplayName != "" {
		return org.DisplayName
	}
	return org.Name
}

// ephemeralThreadOption places a message that only one user sees in a channel:
// in the thread of a message that was posted in a thread, and otherwise in the channel itself.
// Slack doesn't show that a thread has replies that only one user sees, so one posted in a new thread would go unnoticed.
func ephemeralThreadOption(threadTS string) []slack.MsgOption {
	if threadTS == "" {
		return nil
	}
	return []slack.MsgOption{slack.MsgOptionTS(threadTS)}
}

// routerAnswer returns the answer in the result message of a call to the router agent.
func routerAnswer(msg *runtimev1.Message, queries map[string]string) (*completion, error) {
	if msg.ContentType == string(ai.MessageContentTypeError) {
		return nil, fmt.Errorf("the analyst failed: %s", msg.ContentData)
	}
	var res ai.RouterAgentResult
	if err := json.Unmarshal([]byte(msg.ContentData), &res); err != nil {
		return nil, fmt.Errorf("failed to parse the answer: %w", err)
	}
	return &completion{answer: res.Response, queries: queries}, nil
}
