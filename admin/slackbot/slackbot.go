// Package slackbot implements the Rill app for Slack: it answers questions that Slack users send to the app
// with the analyst agent of a Rill project, running as the Rill user each Slack user connected to.
// See README.md for how the parts fit together.
package slackbot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/slack-go/slack"
	"go.uber.org/zap"
)

const (
	// UserAgent is recorded on the Rill conversations the app creates.
	UserAgent = "rill/slack"
	// TurnTimeout bounds answering one message.
	// It is longer than the runtime's timeout for AI completions, so the runtime's timeout applies first.
	TurnTimeout = 15 * time.Minute
	// slackAuthorizeURL is Slack's page where an admin installs the app into a workspace.
	slackAuthorizeURL = "https://slack.com/oauth/v2/authorize"
)

// Scopes are the bot scopes the app requests when it is installed. Each is documented in manifest.yaml.
var Scopes = []string{"app_mentions:read", "chat:write", "commands", "im:history", "users:read"}

// ErrEnterpriseInstall is returned when an admin tries to install the app for a whole Slack Enterprise Grid organization.
var ErrEnterpriseInstall = errors.New("installing the Rill app for a whole Enterprise Grid organization is not supported; install it into a workspace instead")

// Bot answers Slack users with the analyst agent of their Rill projects.
// It holds no state of its own, so the admin server and the job workers each create one.
type Bot struct {
	admin   *admin.Service
	limiter ratelimit.Limiter
	logger  *zap.Logger
}

// New creates a Bot. The admin service's SlackApp options must be available.
// The limiter limits how many messages users can send the app; it is only used when handling events.
func New(adm *admin.Service, limiter ratelimit.Limiter) *Bot {
	return &Bot{
		admin:   adm,
		limiter: limiter,
		logger:  adm.Logger.Named("slackbot"),
	}
}

// AuthorizeURL returns the URL of Slack's page for installing the app into a workspace.
// Slack redirects back to RedirectURL with the state and a code for Install.
func (b *Bot) AuthorizeURL(state string) string {
	q := url.Values{
		"client_id":    {b.admin.SlackApp.ClientID},
		"scope":        {strings.Join(Scopes, ",")},
		"redirect_uri": {b.RedirectURL()},
		"state":        {state},
	}
	return slackAuthorizeURL + "?" + q.Encode()
}

// RedirectURL is where Slack redirects to after an admin approved installing the app.
func (b *Bot) RedirectURL() string {
	return strings.TrimSuffix(b.admin.URLs.External(), "/") + "/slack/oauth/callback"
}

// Install completes installing the app into a workspace for an organization, with the code Slack redirected back with.
// Installing it again (for example to grant new scopes) replaces the installation.
func (b *Bot) Install(ctx context.Context, orgID, userID, code string) (*database.SlackInstallation, error) {
	var opts []slack.OAuthOption
	if b.admin.SlackApp.APIURL != "" {
		opts = append(opts, slack.OAuthOptionAPIURL(b.admin.SlackApp.APIURL))
	}
	res, err := slack.GetOAuthV2ResponseContext(ctx, http.DefaultClient, b.admin.SlackApp.ClientID, b.admin.SlackApp.ClientSecret, code, b.RedirectURL(), opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to complete the installation with Slack: %w", err)
	}
	if res.IsEnterpriseInstall {
		return nil, ErrEnterpriseInstall
	}
	if res.AccessToken == "" || res.Team.ID == "" {
		return nil, errors.New("slack did not return a bot token for the workspace")
	}

	// Look up the workspace's URL, for linking to it from Rill.
	auth, err := b.client(res.AccessToken).AuthTestContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to check the installation with Slack: %w", err)
	}

	inst, err := b.admin.DB.UpsertSlackInstallation(ctx, &database.UpsertSlackInstallationOptions{
		OrgID:             orgID,
		TeamID:            res.Team.ID,
		TeamName:          res.Team.Name,
		TeamURL:           auth.URL,
		AppID:             res.AppID,
		BotUserID:         res.BotUserID,
		BotToken:          res.AccessToken,
		Scopes:            strings.Split(res.Scope, ","),
		InstalledByUserID: &userID,
	})
	if err != nil {
		return nil, err
	}
	b.logger.Info("slack app installed", zap.String("org_id", orgID), zap.String("team_id", inst.TeamID))
	return inst, nil
}

// Uninstall removes the app from an installation's workspace and deletes the installation.
// The installation is deleted even if Slack can't be reached, since it might already have been removed on Slack's side.
func (b *Bot) Uninstall(ctx context.Context, inst *database.SlackInstallation) error {
	err := b.client(inst.BotToken).UninstallAppContext(ctx, b.admin.SlackApp.ClientID, b.admin.SlackApp.ClientSecret)
	if err != nil {
		b.logger.Warn("failed to uninstall the slack app in slack", zap.String("team_id", inst.TeamID), zap.Error(err))
	}
	return b.admin.DB.DeleteSlackInstallation(ctx, inst.ID)
}

// MissingScopes returns the scopes the app needs that an installation wasn't granted.
func MissingScopes(granted []string) []string {
	var missing []string
	for _, s := range Scopes {
		if !slices.Contains(granted, s) {
			missing = append(missing, s)
		}
	}
	return missing
}

// UserName returns the name a Slack user goes by in their workspace, for showing which Slack user is being connected.
func (b *Bot) UserName(ctx context.Context, inst *database.SlackInstallation, slackUserID string) (string, error) {
	u, err := b.client(inst.BotToken).GetUserInfoContext(ctx, slackUserID)
	if err != nil {
		return "", err
	}
	if u.Profile.DisplayName != "" {
		return u.Profile.DisplayName, nil
	}
	if u.RealName != "" {
		return u.RealName, nil
	}
	return u.Name, nil
}

// client returns a client for Slack's Web API that acts with a bot token.
func (b *Bot) client(token string) *slack.Client {
	var opts []slack.Option
	if b.admin.SlackApp.APIURL != "" {
		opts = append(opts, slack.OptionAPIURL(b.admin.SlackApp.APIURL))
	}
	return slack.New(token, opts...)
}

// orgURLs returns the URLs to use in messages about an organization, which take its custom domain into account.
func (b *Bot) orgURLs(org *database.Organization) *admin.URLs {
	if org.CustomDomain != "" {
		return b.admin.URLs.WithCustomDomain(org.CustomDomain)
	}
	return b.admin.URLs
}
