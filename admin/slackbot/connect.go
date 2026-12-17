package slackbot

import (
	"context"
	"errors"
	"fmt"

	"github.com/rilldata/rill/admin/database"
	"github.com/slack-go/slack"
	"go.uber.org/zap"
)

// ConnectUser connects the Slack user of a link to a Rill user, and confirms it in the Slack thread with the link, where the user then asks their question again.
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

	if req.ChannelID == "" {
		return nil
	}
	api := b.installationClient(inst)
	if req.ChannelType != "im" {
		text := fmt.Sprintf("You're connected to Rill as %s. Mention me again with your question.", escapeMrkdwn(user.Email))
		_, err := api.PostEphemeralContext(ctx, req.ChannelID, req.SlackUserID, append([]slack.MsgOption{slack.MsgOptionText(text, false)}, ephemeralThreadOption(req.ThreadTS)...)...)
		return err
	}
	text := fmt.Sprintf("You're connected to Rill as %s. Ask me your question again.", escapeMrkdwn(user.Email))
	_, _, err = api.PostMessageContext(ctx, req.ChannelID, slack.MsgOptionText(text, false), slack.MsgOptionTS(req.ThreadTS))
	return err
}

// projectChoice is a choice a user made in the project menu (see turn.chooseProject).
type projectChoice struct {
	TeamID      string
	SlackUserID string
	ChannelID   string
	// MenuTS identifies the message with the menu.
	MenuTS    string
	ProjectID string
}

// handleProjectChoice makes the chosen project the user's default, and replaces the menu with a confirmation that asks the user to ask their question again.
func (b *Bot) handleProjectChoice(ctx context.Context, choice *projectChoice) error {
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

	api := b.installationClient(inst)
	text := fmt.Sprintf("I'll answer from *%s*. Ask me your question again.", escapeMrkdwn(proj.Name))
	_, _, _, err = api.UpdateMessageContext(ctx, choice.ChannelID, choice.MenuTS, textReply(text).options()...)
	return err
}
