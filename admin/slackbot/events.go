package slackbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/go-redis/redis_rate/v10"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"go.uber.org/zap"
)

var (
	// userRate limits how many messages a Slack user can send the app.
	userRate = redis_rate.PerMinute(10)
	// teamRate limits how many messages the users of a workspace can send the app together.
	teamRate = redis_rate.PerMinute(120)
)

// HandleEvent handles a request to Slack's Events API endpoint, and returns the challenge to respond with to URL verification requests.
// Messages are answered asynchronously by a job, so the request can be acknowledged within Slack's three seconds.
// The caller must have verified the request's signature.
func (b *Bot) HandleEvent(ctx context.Context, body []byte) (string, error) {
	event, err := slackevents.ParseEvent(json.RawMessage(body), slackevents.OptionNoVerifyToken())
	if err != nil {
		return "", fmt.Errorf("invalid event: %w", err)
	}

	switch event.Type {
	case slackevents.URLVerification:
		v, ok := event.Data.(*slackevents.EventsAPIURLVerificationEvent)
		if !ok {
			return "", errors.New("invalid url verification event")
		}
		return v.Challenge, nil
	case slackevents.CallbackEvent:
		cb, ok := event.Data.(*slackevents.EventsAPICallbackEvent)
		if !ok {
			return "", errors.New("invalid callback event")
		}
		return "", b.handleCallbackEvent(ctx, cb.EventID, &event)
	default:
		return "", nil
	}
}

func (b *Bot) handleCallbackEvent(ctx context.Context, eventID string, event *slackevents.EventsAPIEvent) error {
	inst, err := b.admin.DB.FindSlackInstallationForTeam(ctx, event.TeamID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil // Not installed for any organization (anymore)
		}
		return err
	}

	switch ev := event.InnerEvent.Data.(type) {
	case *slackevents.AppUninstalledEvent:
		b.logger.Info("slack app uninstalled in slack", zap.String("team_id", inst.TeamID))
		return b.admin.DB.DeleteSlackInstallation(ctx, inst.ID)
	case *slackevents.TokensRevokedEvent:
		if len(ev.Tokens.Bot) == 0 {
			return nil
		}
		b.logger.Info("slack app's token revoked in slack", zap.String("team_id", inst.TeamID))
		return b.admin.DB.DeleteSlackInstallation(ctx, inst.ID)
	case *slackevents.AppMentionEvent:
		// A mention in a channel the app was added to; messages from bots are ignored.
		if ev.BotID != "" || ev.User == "" || ev.User == inst.BotUserID {
			return nil
		}
		return b.enqueue(ctx, inst, &jobs.SlackMessage{
			EventID:        eventID,
			InstallationID: inst.ID,
			ChannelID:      ev.Channel,
			ChannelType:    "channel",
			UserID:         ev.User,
			Text:           stripMentions(ev.Text, inst.BotUserID),
			TS:             ev.TimeStamp,
			ThreadTS:       ev.ThreadTimeStamp,
		})
	case *slackevents.MessageEvent:
		// Only new messages that people send the app directly are answered; edits, messages from bots and other events are ignored.
		if ev.ChannelType != "im" || ev.SubType != "" || ev.BotID != "" || ev.User == "" || ev.User == inst.BotUserID {
			return nil
		}
		return b.enqueue(ctx, inst, &jobs.SlackMessage{
			EventID:        eventID,
			InstallationID: inst.ID,
			ChannelID:      ev.Channel,
			ChannelType:    ev.ChannelType,
			UserID:         ev.User,
			Text:           ev.Text,
			TS:             ev.TimeStamp,
			ThreadTS:       ev.ThreadTimeStamp,
		})
	default:
		return nil
	}
}

// stripMentions removes the mentions of the app's bot user from a message.
func stripMentions(text, botUserID string) string {
	text = strings.ReplaceAll(text, "<@"+botUserID+">", "")
	return strings.Join(strings.Fields(text), " ")
}

// enqueue enqueues answering a message, unless its sender or workspace has sent too many messages recently.
func (b *Bot) enqueue(ctx context.Context, inst *database.SlackInstallation, msg *jobs.SlackMessage) error {
	err := b.limiter.Limit(ctx, "slack:team:"+inst.TeamID, teamRate)
	if err == nil {
		err = b.limiter.Limit(ctx, "slack:user:"+inst.TeamID+":"+msg.UserID, userRate)
	}
	if err != nil {
		if !errors.As(err, &ratelimit.QuotaExceededError{}) {
			return err
		}
		text := slack.MsgOptionText("You're asking faster than I can answer. Please try again in a minute.", false)
		api := b.client(inst.BotToken)
		if msg.ChannelType != "im" {
			_, err = api.PostEphemeralContext(ctx, msg.ChannelID, msg.UserID, append([]slack.MsgOption{text}, ephemeralThreadOption(msg.ThreadTS)...)...)
			return err
		}
		threadTS := msg.ThreadTS
		if threadTS == "" {
			threadTS = msg.TS
		}
		_, _, err = api.PostMessageContext(ctx, msg.ChannelID, text, slack.MsgOptionTS(threadTS))
		return err
	}

	_, err = b.admin.Jobs.AnswerSlackMessage(ctx, msg)
	return err
}

// HandleInteraction handles a request to Slack's interactivity endpoint, which Slack sends when a user uses a menu or button in a message.
// The caller must have verified the request's signature.
func (b *Bot) HandleInteraction(ctx context.Context, payload []byte) error {
	var cb slack.InteractionCallback
	if err := json.Unmarshal(payload, &cb); err != nil {
		return fmt.Errorf("invalid interaction: %w", err)
	}
	if cb.Type != slack.InteractionTypeBlockActions {
		return nil
	}
	for _, a := range cb.ActionCallback.BlockActions {
		if a.ActionID == selectProjectActionID {
			return b.handleProjectChoice(ctx, &projectChoice{
				TeamID:      cb.Team.ID,
				SlackUserID: cb.User.ID,
				ChannelID:   cb.Channel.ID,
				MenuTS:      cb.Container.MessageTs,
				BlockID:     a.BlockID,
				ProjectID:   a.SelectedOption.Value,
			})
		}
	}
	// Other actions, such as clicking the button that opens the link to connect a Rill account, need no handling.
	return nil
}
