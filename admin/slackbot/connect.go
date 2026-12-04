package slackbot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs"
	"github.com/slack-go/slack"
	"go.uber.org/zap"
)

// ConnectUser connects the Slack user of a link to a Rill user, confirms it in Slack, and answers the message that prompted the link.
// The caller must have checked that the Rill user signed in and confirmed the connection.
func (b *Bot) ConnectUser(ctx context.Context, req *LinkRequest, user *database.User) error {
	inst, err := b.admin.DB.FindSlackInstallation(ctx, req.InstallationID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return ErrInvalidLink
		}
		return err
	}
	_, err = b.admin.DB.UpsertSlackUserLink(ctx, &database.UpsertSlackUserLinkOptions{
		InstallationID: inst.ID,
		SlackUserID:    req.SlackUserID,
		UserID:         user.ID,
	})
	if err != nil {
		return err
	}
	b.logger.Info("slack user connected", zap.String("team_id", inst.TeamID), zap.String("user_id", user.ID))

	if req.ChannelID == "" || req.MessageTS == "" {
		return nil
	}
	api := b.client(inst.BotToken)

	// In a channel, the app can only read messages that mention it, so it asks to be mentioned again.
	if req.ChannelType != "im" {
		text := fmt.Sprintf("You're connected to Rill as %s. Mention me again with your question.", escapeMrkdwn(user.Email))
		_, err := api.PostEphemeralContext(ctx, req.ChannelID, req.SlackUserID, append([]slack.MsgOption{slack.MsgOptionText(text, false)}, ephemeralThreadOption(req.ThreadTS)...)...)
		return err
	}

	threadTS := req.ThreadTS
	if threadTS == "" {
		threadTS = req.MessageTS
	}

	text := fmt.Sprintf("You're connected to Rill as %s. Let me answer your question.", escapeMrkdwn(user.Email))
	_, _, err = api.PostMessageContext(ctx, req.ChannelID, slack.MsgOptionText(text, false), slack.MsgOptionTS(threadTS))
	if err != nil {
		return err
	}
	_, err = b.admin.Jobs.AnswerSlackMessage(ctx, &jobs.SlackMessage{
		EventID:        strings.Join([]string{"connect", inst.ID, req.ChannelID, req.MessageTS}, ":"),
		InstallationID: inst.ID,
		ChannelID:      req.ChannelID,
		ChannelType:    req.ChannelType,
		UserID:         req.SlackUserID,
		TS:             req.MessageTS,
		ThreadTS:       req.ThreadTS,
	})
	return err
}

// projectChoice is a choice a user made in the project menu (see turn.chooseProject).
type projectChoice struct {
	TeamID      string
	SlackUserID string
	ChannelID   string
	// MenuTS identifies the message with the menu.
	MenuTS string
	// BlockID identifies the menu's block, which identifies the message the menu was posted for.
	BlockID   string
	ProjectID string
}

// handleProjectChoice makes the chosen project the user's default and answers the message the menu was posted for.
func (b *Bot) handleProjectChoice(ctx context.Context, choice *projectChoice) error {
	channelType, ts, threadTS, ok := parseProjectChoiceBlockID(choice.BlockID)
	if !ok {
		return fmt.Errorf("invalid project menu %q", choice.BlockID)
	}
	inst, err := b.admin.DB.FindSlackInstallationForTeam(ctx, choice.TeamID)
	if err != nil {
		return err
	}
	link, err := b.admin.DB.FindSlackUserLink(ctx, inst.ID, choice.SlackUserID)
	if err != nil {
		return err
	}
	org, err := b.admin.DB.FindOrganization(ctx, inst.OrgID)
	if err != nil {
		return err
	}

	// The menu only offers projects the user can access, but check again since a menu can be used later.
	projs, err := b.ProjectsForUser(ctx, org, link.UserID)
	if err != nil {
		return err
	}
	var proj *database.Project
	for _, p := range projs {
		if p.ID == choice.ProjectID {
			proj = p
		}
	}
	if proj == nil {
		return fmt.Errorf("user %q can't choose project %q", link.UserID, choice.ProjectID)
	}

	_, err = b.admin.DB.UpdateSlackUserLinkDefaultProject(ctx, inst.ID, choice.SlackUserID, &proj.ID)
	if err != nil {
		return err
	}

	api := b.client(inst.BotToken)
	text := fmt.Sprintf("I'll answer from *%s*.", escapeMrkdwn(proj.Name))
	_, _, _, err = api.UpdateMessageContext(ctx, choice.ChannelID, choice.MenuTS, textReply(text).options()...)
	if err != nil {
		b.logger.Warn("failed to update the project menu", zap.Error(err))
	}

	_, err = b.admin.Jobs.AnswerSlackMessage(ctx, &jobs.SlackMessage{
		EventID:        strings.Join([]string{"project", inst.ID, choice.ChannelID, ts, proj.ID}, ":"),
		InstallationID: inst.ID,
		ChannelID:      choice.ChannelID,
		ChannelType:    channelType,
		UserID:         choice.SlackUserID,
		TS:             ts,
		ThreadTS:       threadTS,
		ProjectID:      proj.ID,
	})
	return err
}
