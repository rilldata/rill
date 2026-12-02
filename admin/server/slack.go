package server

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/sessions"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/auth"
	"github.com/rilldata/rill/admin/slackbot"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/pkg/oauthclient"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/slack-go/slack"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// This file implements the admin service's side of the Rill app for Slack (see admin/slackbot):
// the endpoints Slack calls (events, interactions and the /rill command, verified with the app's signing secret),
// the browser flows for installing the app (org admins) and connecting a Slack user to a Rill account (any user),
// and the RPCs behind the organization's Slack settings.

const (
	slackInstallCookieName = "slack_install"
	// slackInstallFlowTTL is how long a pending installation stays valid.
	slackInstallFlowTTL = 15 * time.Minute
	// slackMaxRequestBytes bounds the size of the requests Slack sends.
	slackMaxRequestBytes = 1 << 20
)

// slackInstallFlow is the state of a pending installation, kept in an encrypted cookie named after the flow's OAuth state parameter.
type slackInstallFlow struct {
	// UserID is the org admin who started the installation; only they can complete it.
	UserID  string `json:"user_id"`
	OrgID   string `json:"org_id"`
	Expires int64  `json:"expires"`
}

// registerSlackEndpoints registers the endpoints of the Rill app for Slack, if the app is configured.
func (s *Server) registerSlackEndpoints(mux *http.ServeMux) {
	if s.slack == nil {
		return
	}
	inner := http.NewServeMux()
	observability.MuxHandle(inner, "/slack/install", s.authenticator.HTTPMiddleware(http.HandlerFunc(s.slackInstall)))
	observability.MuxHandle(inner, "/slack/oauth/callback", s.authenticator.HTTPMiddleware(http.HandlerFunc(s.slackOAuthCallback)))
	observability.MuxHandle(inner, "/slack/link", s.authenticator.HTTPMiddleware(http.HandlerFunc(s.slackLink)))
	observability.MuxHandle(inner, "/slack/events", http.HandlerFunc(s.slackEvents))
	observability.MuxHandle(inner, "/slack/interactions", http.HandlerFunc(s.slackInteractions))
	observability.MuxHandle(inner, "/slack/commands", http.HandlerFunc(s.slackCommands))
	mux.Handle("/slack/", observability.Middleware("admin", s.logger, inner))
}

// GetSlackIntegration implements AdminService.
func (s *Server) GetSlackIntegration(ctx context.Context, req *adminv1.GetSlackIntegrationRequest) (*adminv1.GetSlackIntegrationResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))

	org, err := s.slackCheckOrgAdmin(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	res := &adminv1.GetSlackIntegrationResponse{Available: s.slack != nil}
	if s.slack != nil {
		u, err := url.Parse(s.admin.URLs.External())
		if err != nil {
			return nil, err
		}
		u = u.JoinPath("/slack/install")
		u.RawQuery = url.Values{"org": {org.Name}}.Encode()
		res.InstallUrl = u.String()
	}

	inst, err := s.admin.DB.FindSlackInstallationForOrg(ctx, org.ID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return res, nil
		}
		return nil, err
	}
	res.Installation, err = s.slackInstallationToPB(ctx, inst)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// UpdateSlackIntegration implements AdminService.
func (s *Server) UpdateSlackIntegration(ctx context.Context, req *adminv1.UpdateSlackIntegrationRequest) (*adminv1.UpdateSlackIntegrationResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))
	if req.Enabled != nil {
		observability.AddRequestAttributes(ctx, attribute.Bool("args.enabled", *req.Enabled))
	}

	org, err := s.slackCheckOrgAdmin(ctx, req.Org)
	if err != nil {
		return nil, err
	}
	inst, err := s.admin.DB.FindSlackInstallationForOrg(ctx, org.ID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "the Rill app for Slack is not installed for the organization")
		}
		return nil, err
	}
	if req.Enabled != nil && *req.Enabled != inst.Enabled {
		inst, err = s.admin.DB.UpdateSlackInstallationEnabled(ctx, inst.ID, *req.Enabled)
		if err != nil {
			return nil, err
		}
	}

	pb, err := s.slackInstallationToPB(ctx, inst)
	if err != nil {
		return nil, err
	}
	return &adminv1.UpdateSlackIntegrationResponse{Installation: pb}, nil
}

// DeleteSlackIntegration implements AdminService.
func (s *Server) DeleteSlackIntegration(ctx context.Context, req *adminv1.DeleteSlackIntegrationRequest) (*adminv1.DeleteSlackIntegrationResponse, error) {
	observability.AddRequestAttributes(ctx, attribute.String("args.org", req.Org))

	org, err := s.slackCheckOrgAdmin(ctx, req.Org)
	if err != nil {
		return nil, err
	}
	inst, err := s.admin.DB.FindSlackInstallationForOrg(ctx, org.ID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, status.Error(codes.NotFound, "the Rill app for Slack is not installed for the organization")
		}
		return nil, err
	}
	if s.slack != nil {
		err = s.slack.Uninstall(ctx, inst)
	} else {
		// The app is no longer configured, so it can't be removed from Slack; only forget the installation.
		err = s.admin.DB.DeleteSlackInstallation(ctx, inst.ID)
	}
	if err != nil {
		return nil, err
	}
	return &adminv1.DeleteSlackIntegrationResponse{}, nil
}

// slackCheckOrgAdmin finds an organization and checks that the caller can manage it.
func (s *Server) slackCheckOrgAdmin(ctx context.Context, orgName string) (*database.Organization, error) {
	org, err := s.admin.DB.FindOrganizationByName(ctx, orgName)
	if err != nil {
		return nil, err
	}
	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrg && !claims.Superuser(ctx) {
		return nil, status.Error(codes.PermissionDenied, "only org admins can manage the Rill app for Slack")
	}
	return org, nil
}

func (s *Server) slackInstallationToPB(ctx context.Context, inst *database.SlackInstallation) (*adminv1.SlackInstallation, error) {
	connected, err := s.admin.DB.CountSlackUserLinks(ctx, inst.ID)
	if err != nil {
		return nil, err
	}
	var installedBy string
	if inst.InstalledByUserID != nil {
		u, err := s.admin.DB.FindUser(ctx, *inst.InstalledByUserID)
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return nil, err
		}
		if u != nil {
			installedBy = u.Email
		}
	}
	return &adminv1.SlackInstallation{
		TeamId:               inst.TeamID,
		TeamName:             inst.TeamName,
		TeamUrl:              inst.TeamURL,
		InstalledByUserEmail: installedBy,
		Scopes:               inst.Scopes,
		MissingScopes:        slackbot.MissingScopes(inst.Scopes),
		Enabled:              inst.Enabled,
		ConnectedUsers:       uint32(connected),
		CreatedOn:            timestamppb.New(inst.CreatedOn),
		UpdatedOn:            timestamppb.New(inst.UpdatedOn),
	}, nil
}

// slackInstall starts installing the Rill app into a Slack workspace for an organization.
// Query params: "org" (required).
func (s *Server) slackInstall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		s.redirectLogin(w, r)
		return
	}

	org, err := s.admin.DB.FindOrganizationByName(ctx, r.URL.Query().Get("org"))
	if err != nil {
		http.Error(w, "organization not found", http.StatusNotFound)
		return
	}
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrg {
		http.Error(w, "only org admins can install the Rill app for Slack", http.StatusForbidden)
		return
	}

	state, err := oauthclient.GenerateState()
	if err != nil {
		http.Error(w, "failed to generate state", http.StatusInternalServerError)
		return
	}
	flowJSON, err := json.Marshal(&slackInstallFlow{
		UserID:  claims.OwnerID(),
		OrgID:   org.ID,
		Expires: time.Now().Add(slackInstallFlowTTL).Unix(),
	})
	if err != nil {
		http.Error(w, "failed to encode the installation", http.StatusInternalServerError)
		return
	}
	sess := s.slackInstallSession(r, state)
	sess.Values["flow"] = string(flowJSON)
	if err := sess.Save(r, w); err != nil {
		http.Error(w, "failed to save session", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, s.slack.AuthorizeURL(state), http.StatusFound)
}

// slackOAuthCallback completes installing the Rill app, then redirects to the organization's Slack settings,
// with "slack_installed=true" or "slack_error=<reason>" in the query.
func (s *Server) slackOAuthCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		http.Error(w, "unidentified user", http.StatusUnauthorized)
		return
	}

	// Take the pending installation out of its cookie, so it can only be used once.
	qry := r.URL.Query()
	state := qry.Get("state")
	if state == "" {
		http.Error(w, "invalid state", http.StatusBadRequest)
		return
	}
	sess := s.slackInstallSession(r, state)
	flowJSON, _ := sess.Values["flow"].(string)
	if flowJSON != "" {
		sess.Options.MaxAge = -1
		_ = sess.Save(r, w)
	}
	flow := &slackInstallFlow{}
	if flowJSON == "" || json.Unmarshal([]byte(flowJSON), flow) != nil || time.Now().Unix() > flow.Expires {
		http.Error(w, "invalid or expired installation; start it again from the organization's settings", http.StatusBadRequest)
		return
	}
	if flow.UserID != claims.OwnerID() {
		http.Error(w, "the installation was started by another user; start it again from the organization's settings", http.StatusBadRequest)
		return
	}
	org, err := s.admin.DB.FindOrganization(ctx, flow.OrgID)
	if err != nil {
		http.Error(w, "organization not found", http.StatusNotFound)
		return
	}
	if !claims.OrganizationPermissions(ctx, org.ID).ManageOrg {
		http.Error(w, "only org admins can install the Rill app for Slack", http.StatusForbidden)
		return
	}

	redirect := func(key, value string) {
		u, err := url.Parse(s.slackSettingsURL(org))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		u.RawQuery = url.Values{key: {value}}.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
	}

	// Slack redirects with an error if the admin cancels on its consent page.
	if qry.Get("error") != "" {
		redirect("slack_error", "cancelled")
		return
	}

	_, err = s.slack.Install(ctx, org.ID, claims.OwnerID(), qry.Get("code"))
	if err != nil {
		reason := "failed"
		switch {
		case errors.Is(err, slackbot.ErrEnterpriseInstall):
			reason = "enterprise"
		case errors.Is(err, database.ErrNotUnique):
			reason = "workspace_taken"
		default:
			s.logger.Warn("failed to install the slack app", zap.String("org_id", org.ID), zap.Error(err), observability.ZapCtx(ctx))
		}
		redirect("slack_error", reason)
		return
	}
	redirect("slack_installed", "true")
}

// slackInstallSession returns the cookie session that holds a pending installation.
func (s *Server) slackInstallSession(r *http.Request, state string) *sessions.Session {
	sess := s.cookies.Get(r, slackInstallCookieName+"_"+state)
	// Copy the options, which may be shared with the cookie store
	opts := *sess.Options
	opts.Path = "/slack/oauth/callback"
	opts.MaxAge = int(slackInstallFlowTTL.Seconds())
	sess.Options = &opts
	return sess
}

// slackSettingsURL returns the URL of an organization's Slack settings page.
func (s *Server) slackSettingsURL(org *database.Organization) string {
	urls := s.admin.URLs
	if org.CustomDomain != "" {
		urls = urls.WithCustomDomain(org.CustomDomain)
	}
	return urls.Organization(org.Name) + "/-/settings/slack"
}

// slackEvents handles requests from Slack's Events API.
func (s *Server) slackEvents(w http.ResponseWriter, r *http.Request) {
	body, ok := s.verifySlackRequest(w, r)
	if !ok {
		return
	}
	challenge, err := s.slack.HandleEvent(r.Context(), body)
	if err != nil {
		// Slack retries failed events a few times; duplicates are dropped when the messages are enqueued.
		s.logger.Warn("failed to handle slack event", zap.Error(err), observability.ZapCtx(r.Context()))
		http.Error(w, "failed to handle the event", http.StatusInternalServerError)
		return
	}
	if challenge != "" {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(challenge))
		return
	}
	w.WriteHeader(http.StatusOK)
}

// slackInteractions handles requests that Slack sends when a user uses a menu or button in a message of the app.
func (s *Server) slackInteractions(w http.ResponseWriter, r *http.Request) {
	body, ok := s.verifySlackRequest(w, r)
	if !ok {
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	err = s.slack.HandleInteraction(r.Context(), []byte(form.Get("payload")))
	if err != nil {
		s.logger.Warn("failed to handle slack interaction", zap.Error(err), observability.ZapCtx(r.Context()))
		http.Error(w, "failed to handle the interaction", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// slackCommands handles the /rill command. The response is the reply, which only the user who ran the command sees.
func (s *Server) slackCommands(w http.ResponseWriter, r *http.Request) {
	body, ok := s.verifySlackRequest(w, r)
	if !ok {
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	msg, err := s.slack.HandleCommand(r.Context(), form)
	if err != nil {
		s.logger.Warn("failed to handle slack command", zap.Error(err), observability.ZapCtx(r.Context()))
		msg = &slack.Msg{ResponseType: slack.ResponseTypeEphemeral, Text: "Something went wrong. Please try again."}
	}
	data, err := json.Marshal(msg)
	if err != nil {
		http.Error(w, "failed to encode the reply", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

// verifySlackRequest reads the body of a request from Slack and verifies it was signed with the app's signing secret in the last five minutes.
// It writes an error response and returns false if the request is invalid.
func (s *Server) verifySlackRequest(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, slackMaxRequestBytes))
	if err != nil {
		http.Error(w, "failed to read the request", http.StatusBadRequest)
		return nil, false
	}
	verifier, err := slack.NewSecretsVerifier(r.Header, s.admin.SlackApp.SigningSecret)
	if err != nil {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return nil, false
	}
	_, _ = verifier.Write(body)
	if err := verifier.Ensure(); err != nil {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return nil, false
	}
	return body, true
}

// slackLink is the page where a Slack user connects their Rill account, with a link the app sent them in Slack.
// GET shows both accounts and asks the user to confirm; POST connects them.
// The POST is safe from cross-site requests, since the admin service's auth cookie is SameSite=Lax.
func (s *Server) slackLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeUser {
		if r.Method == http.MethodGet {
			s.redirectLogin(w, r)
			return
		}
		http.Error(w, "unidentified user", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	page := &slackLinkPage{}
	render := func() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := slackLinkPageTemplate.Execute(w, page); err != nil {
			s.logger.Warn("failed to render slack link page", zap.Error(err), observability.ZapCtx(ctx))
		}
	}

	token := r.FormValue("token")
	req, err := s.slack.ParseLinkToken(token)
	if err != nil {
		page.Error = slackbot.ErrInvalidLink.Error()
		render()
		return
	}
	inst, err := s.admin.DB.FindSlackInstallation(ctx, req.InstallationID)
	if err != nil {
		page.Error = slackbot.ErrInvalidLink.Error()
		render()
		return
	}
	org, err := s.admin.DB.FindOrganization(ctx, inst.OrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	user, err := s.admin.DB.FindUser(ctx, claims.OwnerID())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page.Token = token
	page.Email = user.Email
	page.OrgName = org.DisplayName
	if page.OrgName == "" {
		page.OrgName = org.Name
	}
	page.TeamName = inst.TeamName
	page.TeamURL = inst.TeamURL

	// Only connect accounts that can get answers, so the user learns about missing access here rather than in Slack.
	projs, err := s.slack.ProjectsForUser(ctx, org, user.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if len(projs) == 0 {
		page.Error = "Your Rill account (" + user.Email + ") can't access any projects in " + page.OrgName + ". Ask an admin of the organization to add you to a project, or sign in with another account."
		render()
		return
	}

	if r.Method == http.MethodGet {
		page.SlackUserName, err = s.slack.UserName(ctx, inst, req.SlackUserID)
		if err != nil {
			s.logger.Warn("failed to look up slack user", zap.Error(err), observability.ZapCtx(ctx))
			page.SlackUserName = req.SlackUserID
		}
		render()
		return
	}

	err = s.slack.ConnectUser(ctx, req, user)
	if err != nil {
		if errors.Is(err, slackbot.ErrInvalidLink) {
			page.Error = err.Error()
		} else {
			s.logger.Warn("failed to connect slack user", zap.Error(err), observability.ZapCtx(ctx))
			page.Error = "Something went wrong while connecting your account. Please try again."
		}
		render()
		return
	}
	page.Connected = true
	render()
}

// slackLinkPage holds the values shown on the page rendered by slackLink.
type slackLinkPage struct {
	Error         string
	Connected     bool
	Token         string
	Email         string
	OrgName       string
	SlackUserName string
	TeamName      string
	TeamURL       string
}

var slackLinkPageTemplate = template.Must(template.New("slack-link").Parse(strings.TrimSpace(`
<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Connect Slack to Rill</title>
<style>
body{font-family:system-ui,sans-serif;margin:48px auto;max-width:480px;padding:0 16px;color:#1f2937;line-height:1.5}
h1{font-size:20px}dl{display:grid;grid-template-columns:auto 1fr;gap:4px 16px}dt{color:#6b7280}dd{margin:0}
button{background:#2563eb;color:#fff;border:0;border-radius:4px;padding:8px 16px;font-size:14px;cursor:pointer}
.note{color:#6b7280;font-size:13px}a{color:#2563eb}
</style></head><body>
{{if .Error}}
<h1>Couldn't connect your account</h1>
<p>{{.Error}}</p>
{{else if .Connected}}
<h1>Connected</h1>
<p>Your Slack account is connected to Rill as {{.Email}}. You can close this window and go back to Slack.</p>
{{if .TeamURL}}<p><a href="{{.TeamURL}}">Open Slack</a></p>{{end}}
{{else}}
<h1>Connect Slack to Rill</h1>
<p>The Rill app will answer this Slack account with your access to the projects of {{.OrgName}} in Rill.</p>
<dl><dt>Slack</dt><dd>{{.SlackUserName}} in {{.TeamName}}</dd><dt>Rill</dt><dd>{{.Email}}</dd></dl>
<form method="post"><input type="hidden" name="token" value="{{.Token}}"><p><button type="submit">Connect</button></p></form>
<p class="note">Only continue if you asked Rill a question in Slack yourself just now. Never use a link that someone else sent you.</p>
{{end}}
</body></html>
`)))
