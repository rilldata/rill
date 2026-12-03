package slackbot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/rilldata/rill/admin/database"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/client"
	"github.com/slack-go/slack"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// exploreCheckTimeout bounds checking that an explore dashboard exists when connecting a channel, since Slack expects a reply to a command within three seconds.
const exploreCheckTimeout = 2 * time.Second

// HandleCommand handles the /rill command and returns the reply, which only the user who ran the command sees.
// Slack waits for the reply, so it only does quick work.
// The caller must have verified the request's signature.
func (b *Bot) HandleCommand(ctx context.Context, form url.Values) (*slack.Msg, error) {
	inst, err := b.admin.DB.FindSlackInstallationForTeam(ctx, form.Get("team_id"))
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return commandReply("The Rill app isn't set up for this workspace. An admin of your Rill organization can install it in the organization's settings."), nil
		}
		return nil, err
	}
	if !inst.Enabled {
		return commandReply("Rill is paused in this workspace. An admin of the Rill organization can resume it in the organization's settings."), nil
	}

	args := strings.Fields(form.Get("text"))
	if len(args) == 0 || strings.EqualFold(args[0], "help") {
		return commandReply(commandHelp(inst.BotUserID)), nil
	}

	c := &command{
		bot:         b,
		inst:        inst,
		slackUserID: form.Get("user_id"),
		channelID:   form.Get("channel_id"),
	}
	if prompt, err := c.load(ctx); prompt != nil || err != nil {
		return prompt, err
	}
	switch strings.ToLower(args[0]) {
	case "status":
		return c.status(ctx)
	case "use":
		return c.use(ctx, args[1:])
	case "connect":
		return c.connect(ctx, args[1:])
	case "disconnect":
		return c.disconnect(ctx)
	default:
		return commandReply(fmt.Sprintf("I don't know the command `%s`.\n\n%s", escapeMrkdwn(args[0]), commandHelp(inst.BotUserID))), nil
	}
}

// command runs a /rill command for a Slack user who connected their Rill account.
type command struct {
	bot         *Bot
	inst        *database.SlackInstallation
	slackUserID string
	channelID   string
	org         *database.Organization
	link        *database.SlackUserLink
	user        *database.User
}

// load loads the organization and the Rill user that the Slack user is connected to.
// If the Slack user hasn't connected a Rill account, it returns a reply that asks them to.
func (c *command) load(ctx context.Context) (*slack.Msg, error) {
	var err error
	c.org, err = c.bot.admin.DB.FindOrganization(ctx, c.inst.OrgID)
	if err != nil {
		return nil, err
	}
	c.link, err = c.bot.admin.DB.FindSlackUserLink(ctx, c.inst.ID, c.slackUserID)
	if err != nil {
		if !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		linkURL, err := c.bot.LinkURL(&LinkRequest{InstallationID: c.inst.ID, SlackUserID: c.slackUserID})
		if err != nil {
			return nil, err
		}
		text := "First, connect your Rill account. You sign in to Rill once, and my answers then use your own access."
		button := slack.NewButtonBlockElement("rill_connect", "", slack.NewTextBlockObject(slack.PlainTextType, "Connect Rill account", false, false))
		button.URL = linkURL
		button.Style = slack.StylePrimary
		msg := commandReply(text)
		msg.Blocks = slack.Blocks{BlockSet: []slack.Block{
			slack.NewSectionBlock(slack.NewTextBlockObject(slack.MarkdownType, text, false, false), nil, nil),
			slack.NewActionBlock("", button),
		}}
		return msg, nil
	}
	c.user, err = c.bot.admin.DB.FindUser(ctx, c.link.UserID)
	return nil, err
}

func (c *command) status(ctx context.Context) (*slack.Msg, error) {
	lines := []string{fmt.Sprintf("You're connected to Rill as %s.", escapeMrkdwn(c.user.Email))}

	defaultProject := "I'll ask which project to use with your next question."
	if c.link.DefaultProjectID != nil {
		proj, err := c.bot.admin.DB.FindProject(ctx, *c.link.DefaultProjectID)
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		if proj != nil {
			defaultProject = fmt.Sprintf("I answer them from *%s*.", escapeMrkdwn(proj.Name))
		}
	}
	lines = append(lines, "Direct messages: "+defaultProject)

	if c.inChannel() {
		ch, err := c.bot.admin.DB.FindSlackChannel(ctx, c.inst.ID, c.channelID)
		switch {
		case err == nil:
			proj, err := c.bot.admin.DB.FindProject(ctx, ch.ProjectID)
			if err != nil {
				return nil, err
			}
			line := fmt.Sprintf("This channel: connected to *%s*", escapeMrkdwn(proj.Name))
			if ch.Explore != "" {
				line += fmt.Sprintf(", limited to the explore dashboard `%s`", escapeMrkdwn(ch.Explore))
			}
			lines = append(lines, line+".")
		case errors.Is(err, database.ErrNotFound):
			lines = append(lines, "This channel: not connected to a project.")
		default:
			return nil, err
		}
	}
	return commandReply(strings.Join(lines, "\n")), nil
}

func (c *command) use(ctx context.Context, args []string) (*slack.Msg, error) {
	if len(args) != 1 {
		return commandReply("Name a project, for example `/rill use sales`."), nil
	}
	projs, err := c.bot.ProjectsForUser(ctx, c.org, c.user.ID)
	if err != nil {
		return nil, err
	}
	var proj *database.Project
	names := make([]string, 0, len(projs))
	for _, p := range projs {
		names = append(names, "`"+escapeMrkdwn(p.Name)+"`")
		if strings.EqualFold(p.Name, args[0]) {
			proj = p
		}
	}
	if proj == nil {
		if len(names) == 0 {
			return commandReply(fmt.Sprintf("You can't access any projects in %s yet.", escapeMrkdwn(orgDisplayName(c.org)))), nil
		}
		return commandReply(fmt.Sprintf("You can't access a project named `%s`. Your projects are %s.", escapeMrkdwn(args[0]), strings.Join(names, ", "))), nil
	}

	_, err = c.bot.admin.DB.UpdateSlackUserLinkDefaultProject(ctx, c.inst.ID, c.slackUserID, &proj.ID)
	if err != nil {
		return nil, err
	}
	return commandReply(fmt.Sprintf("I'll answer your direct messages from *%s*.", escapeMrkdwn(proj.Name))), nil
}

func (c *command) connect(ctx context.Context, args []string) (*slack.Msg, error) {
	if !c.inChannel() {
		return commandReply("Run `/rill connect <project>` in the channel you want to connect."), nil
	}
	if len(args) < 1 || len(args) > 2 {
		return commandReply("Name a project, for example `/rill connect sales`, and optionally an explore dashboard to limit answers to."), nil
	}
	proj, err := c.bot.admin.DB.FindProjectByName(ctx, c.org.Name, args[0])
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return commandReply(fmt.Sprintf("There's no project named `%s` in %s.", escapeMrkdwn(args[0]), escapeMrkdwn(orgDisplayName(c.org)))), nil
		}
		return nil, err
	}
	ok, err := c.canManage(ctx, proj)
	if err != nil {
		return nil, err
	}
	if !ok {
		return commandReply(fmt.Sprintf("Only admins of *%s* can connect a channel to it.", escapeMrkdwn(proj.Name))), nil
	}

	var explore string
	if len(args) == 2 {
		explore = args[1]
		found, err := c.exploreExists(ctx, proj, explore)
		if err != nil {
			return nil, err
		}
		if !found {
			return commandReply(fmt.Sprintf("There's no explore dashboard named `%s` in *%s*.", escapeMrkdwn(explore), escapeMrkdwn(proj.Name))), nil
		}
	}
	_, err = c.bot.admin.DB.UpsertSlackChannel(ctx, &database.UpsertSlackChannelOptions{
		InstallationID:    c.inst.ID,
		ChannelID:         c.channelID,
		ProjectID:         proj.ID,
		Explore:           explore,
		ConnectedByUserID: &c.user.ID,
	})
	if err != nil {
		return nil, err
	}

	text := fmt.Sprintf("Connected this channel to *%s*", escapeMrkdwn(proj.Name))
	if explore != "" {
		text += fmt.Sprintf(", limited to the explore dashboard `%s`", escapeMrkdwn(explore))
	}
	text += fmt.Sprintf(". Mention <@%[1]s> with a question to get an answer in a thread; answers use the access of whoever asks. If <@%[1]s> isn't in this channel yet, add it with /invite <@%[1]s>.", c.inst.BotUserID)
	return commandReply(text), nil
}

// exploreExists reports whether a project has an explore dashboard with the given name that the user can see.
// It can only check a running deployment, so while the project is hibernated or unreachable it accepts any name.
func (c *command) exploreExists(ctx context.Context, proj *database.Project, explore string) (bool, error) {
	if proj.PrimaryDeploymentID == nil {
		return true, nil
	}
	depl, err := c.bot.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return false, err
	}
	if depl.Status != database.DeploymentStatusRunning || depl.RuntimeHost == "" {
		return true, nil
	}
	jwt, err := c.bot.admin.IssueRuntimeTokenForUser(ctx, proj, depl, c.user.ID, runtimeTokenTTL)
	if err != nil {
		return false, err
	}
	rt, err := client.New(depl.RuntimeHost, jwt)
	if err != nil {
		return false, err
	}
	defer rt.Close()
	ctx, cancel := context.WithTimeout(ctx, exploreCheckTimeout)
	defer cancel()
	_, err = rt.GetResource(ctx, &runtimev1.GetResourceRequest{
		InstanceId: depl.RuntimeInstanceID,
		Name:       &runtimev1.ResourceName{Kind: runtime.ResourceKindExplore, Name: explore},
	})
	switch status.Code(err) {
	case codes.OK:
		return true, nil
	case codes.NotFound, codes.PermissionDenied:
		return false, nil
	default:
		c.bot.logger.Warn("failed to check slack channel explore", zap.String("project_id", proj.ID), zap.Error(err))
		return true, nil
	}
}

func (c *command) disconnect(ctx context.Context) (*slack.Msg, error) {
	if c.inChannel() {
		ch, err := c.bot.admin.DB.FindSlackChannel(ctx, c.inst.ID, c.channelID)
		if err != nil {
			if errors.Is(err, database.ErrNotFound) {
				return commandReply("This channel isn't connected to a project. To disconnect your Rill account, run `/rill disconnect` in a direct message with me."), nil
			}
			return nil, err
		}
		proj, err := c.bot.admin.DB.FindProject(ctx, ch.ProjectID)
		if err != nil {
			return nil, err
		}
		ok, err := c.canManage(ctx, proj)
		if err != nil {
			return nil, err
		}
		if !ok {
			return commandReply(fmt.Sprintf("Only admins of *%s* can disconnect this channel from it.", escapeMrkdwn(proj.Name))), nil
		}
		err = c.bot.admin.DB.DeleteSlackChannel(ctx, c.inst.ID, c.channelID)
		if err != nil {
			return nil, err
		}
		return commandReply(fmt.Sprintf("Disconnected this channel from *%s*.", escapeMrkdwn(proj.Name))), nil
	}

	err := c.bot.admin.DB.DeleteSlackUserLink(ctx, c.inst.ID, c.slackUserID)
	if err != nil {
		return nil, err
	}
	return commandReply("Disconnected your Rill account. I'll ask you to connect it again the next time you ask me something."), nil
}

// canManage reports whether the Rill user can manage a project.
func (c *command) canManage(ctx context.Context, proj *database.Project) (bool, error) {
	if proj.OrganizationID != c.org.ID {
		return false, nil
	}
	orgPerms, err := c.bot.admin.OrganizationPermissionsForUser(ctx, c.org.ID, c.user.ID)
	if err != nil {
		return false, err
	}
	projPerms, err := c.bot.admin.ProjectPermissionsForUser(ctx, proj.ID, c.user.ID, orgPerms)
	if err != nil {
		return false, err
	}
	return projPerms.ManageProject, nil
}

// inChannel reports whether the command was run in a channel rather than in a direct message.
// The IDs of direct message conversations start with "D".
func (c *command) inChannel() bool {
	return !strings.HasPrefix(c.channelID, "D")
}

// commandReply is a reply to a command that only the user who ran it sees.
func commandReply(mrkdwn string) *slack.Msg {
	return &slack.Msg{ResponseType: slack.ResponseTypeEphemeral, Text: mrkdwn}
}

// commandHelp describes the app and the /rill command.
// It mentions the app by its bot user, so Slack shows the name the app has in the workspace.
func commandHelp(botUserID string) string {
	return fmt.Sprintf(`*Ask Rill about your data.* Send me a direct message, or mention <@%s> in a channel that is connected to a Rill project. Answers use your own access in Rill.
• `+"`/rill status`"+` shows your Rill account, the project I answer your direct messages from, and this channel's project.
• `+"`/rill use <project>`"+` sets the project I answer your direct messages from.
• `+"`/rill connect <project> [explore]`"+` connects this channel to a project, optionally limited to one explore dashboard (project admins).
• `+"`/rill disconnect`"+` disconnects this channel from its project, or in a direct message with me, disconnects your Rill account.`, botUserID)
}
