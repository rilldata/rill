package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gorilla/sessions"
	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/urlutil"
	"github.com/rilldata/rill/runtime/pkg/httputil"
	"github.com/rilldata/rill/runtime/pkg/middleware"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
)

const (
	cookieName                  = "auth"
	cookieFieldState            = "state"
	cookieFieldRedirect         = "redirect"
	cookieFieldCustomDomainFlow = "custom_domain_flow"
	cookieFieldAccessToken      = "access_token"
	idTokenCookieName           = "auth_id_token" // nolint:gosec // cookie name, not a credential
	cookieFieldIDToken          = "id_token"
)

var (
	browserSessionTTL                 = 14 * 24 * time.Hour
	browserSessionTTLRefreshThreshold = browserSessionTTL - 24*time.Hour
)

// RegisterEndpoints adds HTTP endpoints for auth.
// The mux must be served on the ExternalURL of the Authenticator since the logic in these handlers relies on knowing the full external URIs.
// Note that these are not gRPC handlers, just regular HTTP endpoints that we mount on the gRPC-gateway mux.
//
// Since we support optional custom domains for orgs, we need to jump through some hoops to ensure the auth redirects work correctly,
// and that the auth token cookie is set on the correct domain. Below follows an overview of the redirect flows for login and logout.
// Login flow without custom domain configured:
//
//	1 . UI requests <canonical-domain>/auth/login?redirect=<redirect>
//	   - Set a cookie with state=YYY
//	   - If a redirect URL is provided, store it in the cookie
//
//	2. Redirect to Auth0 /login?state=YYY
//	   - User completes login
//
//	3. Redirect to <canonical-domain>/auth/callback?state=YYY&<oauth-params>
//	   - Verify cookie state matches YYY
//	   - Save the long-lived token in a cookie
//	   - Redirect to the saved redirect URL (or the frontend root if none was provided)
//
// Login flow when a custom domain is configured:
//
//  1. UI requests <custom-domain>/auth/login?redirect=<redirect>
//     - Set a cookie with state=XXX
//     - If a redirect URL is provided, store it in the cookie
//
//  2. Redirect to <canonical-domain>/auth/login?redirect=https://<custom-domain>/auth/custom-domain-callback?state=XXX&custom_domain_flow=true
//     - Set a cookie with state=YYY and custom_domain_flow=true
//
//  3. Redirect to Auth0 /login?state=YYY
//     - User completes login
//
//  4. Redirect to <canonical-domain>/auth/callback?state=YYY&<oauth-params>
//     - Verify cookie state matches YYY
//     - Issue a noune token
//
//  5. Redirect to <custom-domain>/auth/custom-domain-callback?state=XXX&noune_token=<short-lived-token>
//     - Verify cookie state matches XXX
//     - Exchange short-lived token for a long-lived token
//     - Save the long-lived token in a cookie
//     - Redirect to the saved redirect URL (or the frontend root if none was provided)
//
// Logout flow:
//  1. Frontend calls <custom domain>/auth/logout?redirect=<frontend return URL>
//  2. It redirects to <canonical domain>/auth/logout/provider?redirect=<frontend return URL>
//  3. It redirects to <auth provider> for logout
//  4. The auth provider redirects to <canonical domain>/auth/logout/callback
//  5. It redirects to <frontend return URL>
//
// The "canonical domain" is the Rill-managed external URL of the current service (e.g. "admin.rilldata.com").
// The "custom domain" is the custom domain of the current org with path suffix for the admin service (e.g. "myorg.com/api").
// If the current org doesn't have a custom domain, the custom domain can be substituted for the canonical domain (without path suffix).
//
// There are more details in the type doc for `admin.URLs` and in the individual handler docstrings below.
//
// The uiCORS middleware is applied to endpoints that the frontend calls with fetch from its own origin,
// so it must allow credentialed requests from the frontend's origin.
func (a *Authenticator) RegisterEndpoints(mux *http.ServeMux, limiter ratelimit.Limiter, issuer *auth.Issuer, uiCORS func(http.Handler) http.Handler) {
	// checkLimit needs access to limiter
	checkLimit := func(route string) middleware.CheckFunc {
		return func(req *http.Request) error {
			claims := GetClaims(req.Context())
			if claims == nil || claims.OwnerType() == OwnerTypeAnon {
				limitKey := ratelimit.AnonLimitKey(route, observability.HTTPPeer(req))
				if err := limiter.Limit(req.Context(), limitKey, ratelimit.Sensitive); err != nil {
					if errors.As(err, &ratelimit.QuotaExceededError{}) {
						return httputil.Error(http.StatusTooManyRequests, err)
					}
					return err
				}
			}
			return nil
		}
	}

	// TODO: Add helper utils to clean this up
	inner := http.NewServeMux()
	observability.MuxHandle(inner, "/auth/signup", middleware.Check(checkLimit("/auth/signup"), http.HandlerFunc(a.authSignup)))
	observability.MuxHandle(inner, "/auth/login", middleware.Check(checkLimit("/auth/login"), http.HandlerFunc(a.authLogin)))
	observability.MuxHandle(inner, "/auth/callback", middleware.Check(checkLimit("/auth/callback"), http.HandlerFunc(a.authLoginCallback)))
	observability.MuxHandle(inner, "/auth/custom-domain-callback", middleware.Check(checkLimit("/auth/custom-domain-callback"), http.HandlerFunc(a.authLoginCustomDomainCallback)))
	observability.MuxHandle(inner, "/auth/logout", middleware.Check(checkLimit("/auth/logout"), http.HandlerFunc(a.authLogout)))
	observability.MuxHandle(inner, "/auth/logout/provider", middleware.Check(checkLimit("/auth/logout/provider"), http.HandlerFunc(a.authLogoutProvider)))
	observability.MuxHandle(inner, "/auth/logout/callback", middleware.Check(checkLimit("/auth/logout/callback"), http.HandlerFunc(a.authLogoutCallback)))
	observability.MuxHandle(inner, "/auth/assume-open", a.HTTPMiddlewareLenient(middleware.Check(checkLimit("/auth/assume-open"), http.HandlerFunc(a.authAssumeOpen)))) // NOTE: Uses auth middleware
	observability.MuxHandle(inner, "/auth/oauth/device_authorization", middleware.Check(checkLimit("/auth/oauth/device_authorization"), http.HandlerFunc(a.handleDeviceCodeRequest)))
	observability.MuxHandle(inner, "/auth/oauth/device", a.HTTPMiddleware(middleware.Check(checkLimit("/auth/oauth/device"), http.HandlerFunc(a.handleUserCodeConfirmation))))   // NOTE: Uses auth middleware
	observability.MuxHandle(inner, "/auth/oauth/authorize", a.HTTPMiddleware(middleware.Check(checkLimit("/auth/oauth/authorize"), http.HandlerFunc(a.handleAuthorizeRequest)))) // NOTE: Uses auth middleware
	observability.MuxHandle(inner, "/auth/oauth/consent", uiCORS(a.HTTPMiddleware(middleware.Check(checkLimit("/auth/oauth/consent"), http.HandlerFunc(a.handleOAuthConsent))))) // NOTE: Uses auth middleware and is called by the frontend
	observability.MuxHandle(inner, "/auth/oauth/token", middleware.Check(checkLimit("/auth/oauth/token"), http.HandlerFunc(a.getAccessToken)))
	observability.MuxHandle(inner, "/auth/oauth/register", middleware.Check(checkLimit("/auth/oauth/register"), http.HandlerFunc(a.handleOAuthRegister)))
	mux.Handle("/auth/", observability.Middleware("admin", a.logger, inner))
	// Register well known endpoints
	wellKnownMux := http.NewServeMux()
	// Serve public JWKS for runtime JWT verification
	wellKnownMux.Handle("/.well-known/jwks.json", issuer.WellKnownHandler())
	// OAuth discovery endpoints for MCP support
	observability.MuxHandle(wellKnownMux, "/.well-known/oauth-protected-resource", middleware.Check(checkLimit("/.well-known/oauth-protected-resource"), http.HandlerFunc(a.handleOAuthProtectedResourceMetadata)))
	observability.MuxHandle(wellKnownMux, "/.well-known/oauth-authorization-server", middleware.Check(checkLimit("/.well-known/oauth-authorization-server"), http.HandlerFunc(a.handleOAuthAuthorizationServerMetadata)))
	mux.Handle("/.well-known/", observability.Middleware("admin", a.logger, wellKnownMux))
}

// authSignup redirects the users to the auth provider's signup page.
// See authStart for details.
func (a *Authenticator) authSignup(w http.ResponseWriter, r *http.Request) {
	a.authStart(w, r, true)
}

// authLogin redirects the users to the auth provider's login page.
// See authStart for details.
func (a *Authenticator) authLogin(w http.ResponseWriter, r *http.Request) {
	a.authStart(w, r, false)
}

// authStart begins an OAuth/OIDC flow when called on the canonical domain, redirecting the user
// to the authentication provider. After authentication, the user is redirected back to authLoginCallback.
//
// At the end of authLoginCallback, the user is redirected to the root of the frontend URL
// (configured in admin.New). This destination can be overridden by providing a "redirect"
// query parameter to authStart.
//
// If an org has a custom domain configured (see the type doc on admin.URLs for details),
// authStart stores the state and redirect URL in a cookie, then redirects the user to
// authStart on the canonical domain.
func (a *Authenticator) authStart(w http.ResponseWriter, r *http.Request, signup bool) {
	// Validate the flow parameters before touching the session, so that a rejected value is never stored in it.
	redirect := r.URL.Query().Get("redirect")
	err := a.admin.ValidateRedirectURL(r.Context(), redirect)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	customDomainFlow, _ := strconv.ParseBool(r.URL.Query().Get("custom_domain_flow"))
	if customDomainFlow {
		err := a.validateCustomDomainCallbackURL(r.Context(), redirect)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	// Generate random state for CSRF
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		http.Error(w, fmt.Sprintf("failed to generate state: %s", err), http.StatusInternalServerError)
		return
	}
	state := base64.StdEncoding.EncodeToString(b)

	// Get auth cookie
	sess := a.cookies.Get(r, cookieName)

	// Set state in cookie
	sess.Values[cookieFieldState] = state

	// Set or clear every other flow field, so that values from an earlier login that was never completed do not carry over to this one.
	// The redirect enables custom redirects after auth has completed.
	// The custom domain flag tells the auth callback to hand a nonce token to the custom domain instead of setting a cookie.
	if redirect != "" {
		sess.Values[cookieFieldRedirect] = redirect
	} else {
		delete(sess.Values, cookieFieldRedirect)
	}
	if customDomainFlow {
		sess.Values[cookieFieldCustomDomainFlow] = true
	} else {
		delete(sess.Values, cookieFieldCustomDomainFlow)
	}

	// Save cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, fmt.Sprintf("failed to save session: %s", err), http.StatusInternalServerError)
		return
	}

	// Redirect to <canonical-domain>/auth/login (custom domain flow)
	host := originalHost(r)
	if a.admin.URLs.IsCustomDomain(host) {
		customCallbackURL := a.admin.URLs.WithCustomDomain(host).AuthCustomDomainCallback(state)
		canonicalLoginURL := a.admin.URLs.AuthLogin(customCallbackURL, true)
		http.Redirect(w, r, canonicalLoginURL, http.StatusTemporaryRedirect)
		return
	}

	// Redirect to auth provider (canonical domain flow)
	redirectURL := a.oauth2.AuthCodeURL(state)
	if signup {
		// Send both signup hints: Auth0 only honors screen_hint, standard OIDC providers only honor prompt=create.
		redirectURL = a.oauth2.AuthCodeURL(state, oauth2.SetAuthURLParam("screen_hint", "signup"), oauth2.SetAuthURLParam("prompt", "create"))
	}

	http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
}

// authLoginCallback is invoked after the user has successfully authenticated with the auth provider.
// See authStart for details on how the flow is initiated.
//
// authLoginCallback validates the OAuth response, retrieves the user’s profile information, and
// creates or updates the user in the database.
//
// If a custom domain is configured, authLoginCallback issues a short-lived token and redirects
// the user to authLoginCustomDomainCallback with that token. Otherwise, it issues a new user
// auth token, saves it in a cookie, and redirects the user to the location specified in the
// initial authLogin request.
//
// authLoginCallback does not set the auth cookie directly in the custom domain case, since the
// cookie must be set on the custom domain rather than the canonical domain. Instead, it creates
// a nonce token and redirects the user to authLoginCustomDomainCallback on the custom domain.
// That handler sets the actual auth cookie and performs the final redirect back to the UI
// (either to the saved redirect location or to the frontend root).
func (a *Authenticator) authLoginCallback(w http.ResponseWriter, r *http.Request) {
	// Get auth cookie
	sess := a.cookies.Get(r, cookieName)

	// Check that random state matches (for CSRF protection)
	if r.URL.Query().Get("state") != sess.Values[cookieFieldState] {
		http.Error(w, "invalid state parameter", http.StatusBadRequest)
		return
	}
	delete(sess.Values, cookieFieldState)

	// Check for errors in the auth flow
	if errStr := r.URL.Query().Get("error"); errStr != "" {
		description := r.URL.Query().Get("error_description")
		http.Error(w, fmt.Sprintf("auth error of type %q: %s", errStr, description), http.StatusUnauthorized)
		return
	}

	// Exchange authorization code for an oauth2 token
	oauthToken, err := a.oauth2.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to convert authorization code into a token: %s", err), http.StatusUnauthorized)
		return
	}

	// Extract and verify ID token (which contains the user's identity info)
	rawIDToken, ok := oauthToken.Extra("id_token").(string)
	if !ok {
		http.Error(w, "no id_token field in oauth2 token", http.StatusUnauthorized)
		return
	}

	oidcConfig := &oidc.Config{
		ClientID: a.oauth2.ClientID,
	}

	idToken, err := a.oidc.Verifier(oidcConfig).Verify(r.Context(), rawIDToken)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to verify ID token: %s", err), http.StatusInternalServerError)
		return
	}

	// Extract user profile information
	var profile map[string]interface{}
	if err := idToken.Claims(&profile); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	info, err := parseUserProfile(profile)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Get redirect destination.
	// authStart validates it before storing it, but check it again since the session may have been written before that check existed.
	redirect, ok := sess.Values[cookieFieldRedirect].(string)
	if !ok || redirect == "" || a.admin.ValidateRedirectURL(r.Context(), redirect) != nil {
		redirect = a.admin.URLs.Frontend()
	}
	delete(sess.Values, cookieFieldRedirect)

	// Check that the user's email is verified
	if !info.emailVerified {
		redirectURL := a.admin.URLs.WithCustomDomainFromRedirectURL(redirect).AuthVerifyEmailUI()
		http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
		return
	}

	// Create (or update) user in our DB
	user, err := a.admin.CreateOrUpdateUser(r.Context(), info.email, info.name, info.photoURL)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to update user: %s", err), http.StatusInternalServerError)
		return
	}

	// Keep the ID token for logout. This callback and authLogoutProvider both run on the canonical domain, so it works for both flows below.
	a.saveIDTokenHint(w, r, rawIDToken)

	// If it's part of a custom domain login flow, redirect back to the custom domain with a short-lived access token for the user.
	customDomainFlow, ok := sess.Values[cookieFieldCustomDomainFlow].(bool)
	delete(sess.Values, cookieFieldCustomDomainFlow)
	if ok && customDomainFlow {
		// The nonce token grants access to the user's account, so only hand it to a custom domain's login callback.
		if err := a.validateCustomDomainCallbackURL(r.Context(), redirect); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		// save the cookies
		if err := sess.Save(r, w); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		// Issue a short-lived nonce token for browser auth callback
		authNonceToken, err := a.admin.IssueUserNonceToken(r.Context(), user.ID)
		if err != nil {
			http.Error(w, fmt.Sprintf("failed to issue API token: %s", err), http.StatusInternalServerError)
			return
		}
		redirectWithNonceToken := urlutil.MustWithQuery(redirect, map[string]string{"nonce_token": authNonceToken.Token().String()})
		http.Redirect(w, r, redirectWithNonceToken, http.StatusTemporaryRedirect)
		return
	}

	// Issue a new persistent auth token
	authToken, err := a.admin.IssueUserAuthToken(r.Context(), user.ID, database.AuthClientIDRillWeb, "Browser session", nil, &browserSessionTTL, false)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to issue API token: %s", err), http.StatusInternalServerError)
		return
	}
	newAuthToken := authToken.Token().String()

	// If there's already a token in the cookie, and it's not the same one, revoke it (since we're now setting a new one).
	oldAuthToken, ok := sess.Values[cookieFieldAccessToken].(string)
	if ok && oldAuthToken != "" && oldAuthToken != newAuthToken {
		err := a.admin.RevokeAuthToken(r.Context(), oldAuthToken)
		if err != nil {
			a.logger.Info("failed to revoke old user auth token during new auth", zap.Error(err), observability.ZapCtx(r.Context()))
			// The old token was probably manually revoked. We can still continue.
		}
	}

	// Set auth token in cookie
	sess.Values[cookieFieldAccessToken] = newAuthToken

	// Save cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Redirect to UI
	http.Redirect(w, r, redirect, http.StatusTemporaryRedirect)
}

// userProfile is the user information authLoginCallback reads from the ID token claims.
type userProfile struct {
	email         string
	emailVerified bool
	name          string
	// photoURL is nil when the provider did not send a picture claim, which leaves a returning user's photo alone.
	photoURL *string
}

// parseUserProfile reads the user's profile from the ID token claims.
func parseUserProfile(claims map[string]any) (*userProfile, error) {
	email, ok := claims["email"].(string)
	if !ok || email == "" {
		return nil, errors.New("claim 'email' not found")
	}
	emailVerified, ok := claims["email_verified"].(bool)
	if !ok {
		// For SAML flows, it is passed as a string
		emailVerifiedStr, ok := claims["email_verified"].(string)
		if !ok {
			return nil, errors.New("claim 'email_verified' not found")
		}
		var err error
		emailVerified, err = strconv.ParseBool(emailVerifiedStr)
		if err != nil {
			return nil, fmt.Errorf("claim 'email_verified' could not be parsed as a boolean (got %q)", emailVerifiedStr)
		}
	}
	name, ok := claims["name"].(string)
	if !ok {
		return nil, errors.New("claim 'name' not found")
	}
	// The picture claim is optional: some providers never emit it (e.g. Dex), or only for users who have one (e.g. Keycloak)
	var photoURL *string
	if claim, ok := claims["picture"].(string); ok {
		photoURL = &claim
	}
	return &userProfile{
		email:         email,
		emailVerified: emailVerified,
		name:          name,
		photoURL:      photoURL,
	}, nil
}

// authLoginCustomDomainCallback first verifies the state for CSRF protection, then extracts
// a nonce token from the query parameters and validates it. If valid, it issues a new
// long-lived token, stores it in a cookie, and redirects the user to the frontend.
//
// The redirect destination can be overridden by providing a "redirect" query parameter.
func (a *Authenticator) authLoginCustomDomainCallback(w http.ResponseWriter, r *http.Request) {
	// Get auth cookie
	sess := a.cookies.Get(r, cookieName)

	// Check that random state matches (for CSRF protection)
	if r.URL.Query().Get("state") != sess.Values[cookieFieldState] {
		http.Error(w, "invalid state parameter", http.StatusBadRequest)
		return
	}
	delete(sess.Values, cookieFieldState)

	// Get redirect destination (validated again for the same reason as in authLoginCallback)
	redirect, ok := sess.Values[cookieFieldRedirect].(string)
	if !ok || redirect == "" || a.admin.ValidateRedirectURL(r.Context(), redirect) != nil {
		redirect = a.admin.URLs.Frontend()
	}
	delete(sess.Values, cookieFieldRedirect)

	nonceToken := r.URL.Query().Get("nonce_token")
	if nonceToken == "" {
		http.Error(w, "token not provided", http.StatusBadRequest)
		return
	}
	// The nonce token is single use, so validate it without the validation cache and consume it before issuing a session.
	// Only one request can delete it, so a repeated or concurrent exchange of the same nonce token fails here.
	validated, err := a.admin.ValidateAuthTokenUncached(r.Context(), nonceToken)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	// Only accept the nonce token issued by authLoginCallback.
	// Any other user token, such as a registered OAuth client's short-lived access token, would otherwise turn into a browser session that keeps getting extended.
	uat, ok := validated.TokenModel().(*database.UserAuthToken)
	if !ok || !uat.Nonce || uat.ExpiresOn == nil || time.Until(*uat.ExpiresOn) > admin.UserNonceTokenTTL {
		http.Error(w, "invalid nonce token", http.StatusUnauthorized)
		return
	}
	err = a.admin.RevokeAuthToken(r.Context(), nonceToken)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, "nonce token has already been used", http.StatusUnauthorized)
			return
		}
		http.Error(w, fmt.Sprintf("failed to revoke nonce token: %s", err), http.StatusInternalServerError)
		return
	}

	newAuthToken, err := a.admin.IssueUserAuthToken(r.Context(), validated.OwnerID(), database.AuthClientIDRillWeb, "Browser session", nil, &browserSessionTTL, false)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to issue API token: %s", err), http.StatusInternalServerError)
		return
	}
	newToken := newAuthToken.Token().String()

	// If there's already a token in the cookie, and it's not the same one, revoke it (since we're now setting a new one).
	oldAuthToken, ok := sess.Values[cookieFieldAccessToken].(string)
	if ok && oldAuthToken != "" && oldAuthToken != newToken {
		err := a.admin.RevokeAuthToken(r.Context(), oldAuthToken)
		if err != nil {
			a.logger.Info("failed to revoke old user auth token during new auth", zap.Error(err), observability.ZapCtx(r.Context()))
			// The old token was probably manually revoked. We can still continue.
		}
	}

	// Set auth token in cookie
	sess.Values[cookieFieldAccessToken] = newToken

	// Save cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Redirect to UI
	http.Redirect(w, r, redirect, http.StatusTemporaryRedirect)
}

// authAssumeOpen allows a superuser to assume the identity of another user for support purposes.
// It checks if the current user is a superuser, then updates the auth cookie to contain a token that represents the target user.
func (a *Authenticator) authAssumeOpen(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	claims := GetClaims(ctx)

	// If the user is not authenticated, redirect to login.
	// NOTE: Since we use the HTTPMiddlewareLenient middleware, this also handles users with expired tokens (e.g. if you're assuming different users in a row).
	if claims.OwnerType() == OwnerTypeAnon {
		http.Redirect(w, r, a.admin.URLs.AuthLogin(r.URL.String(), false), http.StatusTemporaryRedirect)
		return
	}

	// If the caller is not a user, error out.
	if claims.OwnerType() != OwnerTypeUser {
		http.Error(w, "not authenticated as a user", http.StatusBadRequest)
		return
	}

	// Grab the DB model for the current token. We need to do some deeper checks.
	tokenMdl, ok := claims.AuthTokenModel().(*database.UserAuthToken)
	if !ok {
		http.Error(w, "invalid user auth token model", http.StatusBadRequest)
		return
	}

	// If you switch between assumed users without un-assuming first, this call may be made with a representative token.
	// Let's handle that gracefully by logging you back in as yourself first.
	if tokenMdl.RepresentingUserID != nil {
		http.Redirect(w, r, a.admin.URLs.AuthLogin(r.URL.String(), false), http.StatusTemporaryRedirect)
		return
	}

	// Only superuser can do assume open
	if !claims.Superuser(ctx) {
		http.Error(w, "not authorized: only superusers can assume another user", http.StatusUnauthorized)
		return
	}

	// Validate the user to represent
	representEmail := r.URL.Query().Get("representing_user")
	if representEmail == "" {
		http.Error(w, "representing user not provided", http.StatusBadRequest)
		return
	}
	u, err := a.admin.DB.FindUserByEmail(ctx, representEmail)
	if err != nil {
		http.Error(w, fmt.Sprintf("user with email %q not found", representEmail), http.StatusBadRequest)
		return
	}
	if u.ID == tokenMdl.UserID {
		http.Error(w, "representing user cannot represent yourself", http.StatusBadRequest)
		return
	}
	representingUserID := &u.ID

	// Parse the TTL for the representative token (if any)
	ttlMinutesStr := r.URL.Query().Get("ttl_minutes")
	var ttl *time.Duration
	if ttlMinutesStr != "" {
		mins, err := strconv.Atoi(ttlMinutesStr)
		if err != nil || mins <= 0 {
			http.Error(w, "invalid ttl_minutes parameter", http.StatusBadRequest)
			return
		}
		d := time.Duration(mins) * time.Minute
		ttl = &d
	}

	// Issue a new token for the representing user.
	// We use tokenMdl.UserID here instead of claims.OwnerID() because OwnerID() could return the representing user's ID if the token is already an assumed token.
	newAuthToken, err := a.admin.IssueUserAuthToken(r.Context(), tokenMdl.UserID, database.AuthClientIDRillSupport, fmt.Sprintf("Support for %s", representEmail), representingUserID, ttl, false)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to issue API token: %s", err), http.StatusInternalServerError)
		return
	}
	newToken := newAuthToken.Token().String()

	// If there's already a token in the cookie, and it's not the same one, revoke it (since we're now setting a new one).
	sess := a.cookies.Get(r, cookieName)
	oldAuthToken, ok := sess.Values[cookieFieldAccessToken].(string)
	if ok && oldAuthToken != "" && oldAuthToken != newToken {
		err := a.admin.RevokeAuthToken(r.Context(), oldAuthToken)
		if err != nil {
			a.logger.Info("failed to revoke old user auth token during new auth", zap.Error(err), observability.ZapCtx(r.Context()))
			// The old token was probably manually revoked. We can still continue.
		}
	}

	// Set auth token in cookie
	sess.Values[cookieFieldAccessToken] = newToken

	// Save cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Redirect to UI
	http.Redirect(w, r, a.admin.URLs.Frontend(), http.StatusTemporaryRedirect)
}

// authLogout implements user logout. It revokes the current user auth token, then redirects to the auth provider's logout flow.
// Once the logout has completed, the auth provider will redirect the user to authLogoutCallback.
//
// For orgs with a custom domain configured, the frontend should call authLogout on the custom domain's admin endpoint.
// Note that this is different from authStart, which must always be called on the canonical external domain.
// The reason logout must be called on the custom domain is that the auth token cookie must be cleared from the custom domain.
// authLogout itself will then handle the redirects with the auth provider from the canonical domain.
func (a *Authenticator) authLogout(w http.ResponseWriter, r *http.Request) {
	// Revoke access token and clear in cookie
	sess := a.cookies.Get(r, cookieName)
	authToken, ok := sess.Values[cookieFieldAccessToken].(string)
	if ok && authToken != "" {
		err := a.admin.RevokeAuthToken(r.Context(), authToken)
		if err != nil {
			a.logger.Info("failed to revoke user auth token during logout", zap.Error(err), observability.ZapCtx(r.Context()))
			// We should still continue to ensure the user is logged out on the auth provider as well.
		}
	}
	delete(sess.Values, cookieFieldAccessToken)

	// Save cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, fmt.Sprintf("failed to save session: %s", err), http.StatusInternalServerError)
		return
	}

	// Extract custom redirect destination (if any)
	redirect := r.URL.Query().Get("redirect")

	// Redirect to authLogoutProvider (see its docstring below for details on why we do this).
	http.Redirect(w, r, a.admin.URLs.AuthLogoutProvider(redirect), http.StatusTemporaryRedirect)
}

// authLogoutProvider redirects to the auth provider's logout flow.
// This is separated from authLogout to support orgs with custom domains where the auth token cookie must be cleared from the custom domain,
// but the redirect destination must be set in a cookie on the primary domain because the auth provider will redirect to authLogoutCallback on the primary domain.
func (a *Authenticator) authLogoutProvider(w http.ResponseWriter, r *http.Request) {
	// Validate the custom redirect destination for when the logout flow is over (if any)
	redirect := r.URL.Query().Get("redirect")
	if redirect != "" {
		err := a.admin.ValidateRedirectURL(r.Context(), redirect)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	// Set or clear the redirect in the cookie, so that a value left by an earlier flow does not carry over to this one.
	sess := a.cookies.Get(r, cookieName)
	if redirect != "" {
		sess.Values[cookieFieldRedirect] = redirect
	} else {
		delete(sess.Values, cookieFieldRedirect)
	}

	// Save cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, fmt.Sprintf("failed to save session: %s", err), http.StatusInternalServerError)
		return
	}

	// Take the ID token saved at login (if any) to send as id_token_hint
	idTokenHint := a.takeIDTokenHint(w, r)

	// Build the provider logout URL.
	// Standard OIDC providers expose end_session_endpoint; Auth0 uses /v2/logout with "returnTo".
	logoutEndpoint := a.endSessionEndpoint
	redirectParam := "post_logout_redirect_uri"
	if logoutEndpoint == "" {
		if !isBareDomain(a.opts.AuthDomain) {
			// The provider has no logout endpoint we can call (e.g. Dex), so only the Rill session is ended.
			http.Redirect(w, r, a.admin.URLs.AuthLogoutCallback(), http.StatusTemporaryRedirect)
			return
		}
		logoutEndpoint = "https://" + a.opts.AuthDomain + "/v2/logout"
		redirectParam = "returnTo"
	}

	logoutURL, err := url.Parse(logoutEndpoint)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	params := url.Values{}
	params.Set("client_id", a.opts.AuthClientID)
	params.Set(redirectParam, a.admin.URLs.AuthLogoutCallback())
	if a.endSessionEndpoint != "" && idTokenHint != "" {
		params.Set("id_token_hint", idTokenHint)
	}
	logoutURL.RawQuery = params.Encode()
	http.Redirect(w, r, logoutURL.String(), http.StatusTemporaryRedirect)
}

// saveIDTokenHint keeps the raw ID token from login so that authLogoutProvider can send it as id_token_hint.
// Without the hint, standard OIDC providers (e.g. Keycloak) show a logout confirmation page and keep the user's
// session alive until it is confirmed.
//
// It is only kept when the provider publishes an end_session_endpoint: Auth0's /v2/logout does not use it, so
// Auth0 deployments are unaffected.
//
// It goes in its own cookie rather than in the auth cookie: ID tokens can be large enough to push the auth cookie
// past the 4096-byte cookie limit, which would fail the login. If the ID token does not fit on its own either, it
// is skipped, and logout falls back to the provider's confirmation page.
//
// The cookie is scoped to the path of authLogoutProvider, so browsers only send it on logout rather than adding
// the ID token to every request to the admin service.
func (a *Authenticator) saveIDTokenHint(w http.ResponseWriter, r *http.Request, rawIDToken string) {
	if a.endSessionEndpoint == "" {
		return
	}

	sess := a.cookies.Get(r, idTokenCookieName)
	sess.Options = a.idTokenCookieOptions(sess.Options, false)
	sess.Values[cookieFieldIDToken] = rawIDToken
	if err := sess.Save(r, w); err != nil {
		a.logger.Info("not keeping ID token for logout", zap.Error(err), observability.ZapCtx(r.Context()))

		// Nothing was written, so a hint kept at an earlier login would still be in the browser, and the next
		// logout would send a token for that earlier provider session. Expire it. The cookie is scoped to the
		// logout path, so the browser never sends it here and there is nothing to look at: always write the
		// expiry. The values have to be cleared first, because encoding them is what just failed.
		delete(sess.Values, cookieFieldIDToken)
		sess.Options = a.idTokenCookieOptions(sess.Options, true)
		if err := sess.Save(r, w); err != nil {
			a.logger.Info("failed to expire the stale ID token cookie", zap.Error(err), observability.ZapCtx(r.Context()))
		}
	}
}

// takeIDTokenHint returns the ID token kept by saveIDTokenHint and clears its cookie.
// It returns an empty string if there is none, or if its signature no longer verifies (e.g. after the provider
// rotated its keys): providers such as Keycloak fail the whole logout on an invalid hint, whereas without one
// they only ask for confirmation. Expiry is not checked: the Rill session outlives the ID token by weeks, and the
// OIDC RP-Initiated Logout spec asks providers to accept hints whose exp has passed.
func (a *Authenticator) takeIDTokenHint(w http.ResponseWriter, r *http.Request) string {
	if _, err := r.Cookie(idTokenCookieName); err != nil {
		return ""
	}

	sess := a.cookies.Get(r, idTokenCookieName)
	rawIDToken, _ := sess.Values[cookieFieldIDToken].(string)
	sess.Options = a.idTokenCookieOptions(sess.Options, true)
	if err := sess.Save(r, w); err != nil {
		a.logger.Info("failed to clear ID token cookie", zap.Error(err), observability.ZapCtx(r.Context()))
	}
	if rawIDToken == "" {
		return ""
	}

	verifier := a.oidc.Verifier(&oidc.Config{ClientID: a.oauth2.ClientID, SkipExpiryCheck: true})
	if _, err := verifier.Verify(r.Context(), rawIDToken); err != nil {
		a.logger.Info("not sending ID token as logout hint", zap.Error(err), observability.ZapCtx(r.Context()))
		return ""
	}
	return rawIDToken
}

// idTokenCookieOptions returns a copy of opts for the ID token cookie, scoped to the path of authLogoutProvider.
// It copies because cookies.Store.Get may return the store's shared options.
func (a *Authenticator) idTokenCookieOptions(opts *sessions.Options, expire bool) *sessions.Options {
	res := *opts
	res.Path = "/"
	if u, err := url.Parse(a.admin.URLs.AuthLogoutProvider("")); err == nil {
		res.Path = u.Path
	}
	if expire {
		res.MaxAge = -1
	}
	return &res
}

// authLogoutCallback is called by the auth provider when a logout flow iniated by authLogout has completed.
//
// For orgs with a custom domain configured, the auth provider will still redirect back to the canonical domain's authLogoutCallback.
// The user will then be sent back to the custom domain if the redirect destination initially provided in authLogout is on the custom domain.
func (a *Authenticator) authLogoutCallback(w http.ResponseWriter, r *http.Request) {
	// Get redirect destination.
	// authLogoutProvider validates it before storing it, but check it again since the session may have been written by an older version,
	// which stored login redirects before validating them.
	sess := a.cookies.Get(r, cookieName)
	redirect, ok := sess.Values[cookieFieldRedirect].(string)
	if !ok || redirect == "" || a.admin.ValidateRedirectURL(r.Context(), redirect) != nil {
		redirect = a.admin.URLs.Frontend()
	}
	delete(sess.Values, cookieFieldRedirect)

	// Save updated cookie
	if err := sess.Save(r, w); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Redirect to UI (usually)
	http.Redirect(w, r, redirect, http.StatusTemporaryRedirect)
}

// handleAuthorizeRequest handles the incoming OAuth2 Authorization request, if the user is not logged redirect to login, currently only PKCE based authorization code flow is supported
func (a *Authenticator) handleAuthorizeRequest(w http.ResponseWriter, r *http.Request) {
	claims := GetClaims(r.Context())
	if claims == nil {
		internalServerError(w, fmt.Errorf("did not find any claims, %w", errors.New("server error")))
		return
	}
	if claims.OwnerType() == OwnerTypeAnon {
		// not logged in, redirect to login
		// after login redirect back to same path so encode the current URL as a redirect parameter
		encodedURL := url.QueryEscape(r.URL.String())
		http.Redirect(w, r, "/auth/login?redirect="+encodedURL, http.StatusTemporaryRedirect)
		return
	}
	if claims.OwnerType() != OwnerTypeUser {
		http.Error(w, "only users can be authorized", http.StatusBadRequest)
		return
	}
	userID := claims.OwnerID()

	// Extract necessary details from the query parameters
	clientID := r.URL.Query().Get("client_id")
	redirectURI := r.URL.Query().Get("redirect_uri")
	responseType := r.URL.Query().Get("response_type")

	if clientID == "" || redirectURI == "" || responseType == "" {
		http.Error(w, "Missing required parameters - client_id or redirect_uri or response_type", http.StatusBadRequest)
		return
	}

	codeChallenge := r.URL.Query().Get("code_challenge")
	codeChallengeMethod := r.URL.Query().Get("code_challenge_method")

	if codeChallenge != "" {
		if codeChallengeMethod == "" {
			http.Error(w, "Missing code challenge method", http.StatusBadRequest)
			return
		}
		if responseType != "code" {
			http.Error(w, "Invalid response type", http.StatusBadRequest)
			return
		}
		a.handlePKCE(w, r, clientID, userID, codeChallenge, codeChallengeMethod, redirectURI)
	} else {
		http.Error(w, "only PKCE based authorization code flow is supported", http.StatusBadRequest)
		return
	}
}

// getAccessToken depending on the grant_type either verifies the device code and returns an access token if the request is approved or exchanges the authorization code for an access token
func (a *Authenticator) getAccessToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "expected a POST request", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to read request body: %w", err))
		return
	}
	bodyStr := string(body)
	values, err := url.ParseQuery(bodyStr)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to parse query: %w", err))
		return
	}

	grantType := values.Get("grant_type")
	if grantType == deviceCodeGrantType {
		a.getAccessTokenForDeviceCode(w, r, values)
	} else if grantType == authorizationCodeGrantType {
		a.getAccessTokenForAuthorizationCode(w, r, values)
	} else if grantType == refreshTokenGrantType {
		a.getAccessTokenForRefreshToken(w, r, values)
	} else {
		http.Error(w, fmt.Sprintf("unexpected grant_type: %q", grantType), http.StatusBadRequest)
		return
	}
}

// validateCustomDomainCallbackURL returns an error unless redirect points to authLoginCustomDomainCallback on an organization's custom domain.
// In the custom domain login flow, that is the only destination allowed to receive the nonce token issued by authLoginCallback.
func (a *Authenticator) validateCustomDomainCallbackURL(ctx context.Context, redirect string) error {
	parsed, err := url.Parse(redirect)
	if err != nil || parsed.Host == "" || !a.admin.URLs.IsCustomDomain(parsed.Host) {
		return fmt.Errorf("the custom domain login flow must return to a custom domain, got %q", redirect)
	}

	expected, err := url.Parse(a.admin.URLs.WithCustomDomain(parsed.Host).AuthCustomDomainCallback(""))
	if err != nil {
		return err
	}
	if parsed.Scheme != expected.Scheme || parsed.User != nil || parsed.Path != expected.Path {
		return fmt.Errorf("the custom domain login flow must return to %q, got %q", expected.String(), redirect)
	}

	_, err = a.admin.DB.FindOrganizationByCustomDomain(ctx, parsed.Host)
	if errors.Is(err, database.ErrNotFound) {
		return fmt.Errorf("redirect to %q is not allowed", redirect)
	}
	return err
}

func originalHost(r *http.Request) string {
	if xfHost := r.Header.Get("Rill-Custom-Domain"); xfHost != "" {
		return xfHost
	}
	return r.Host
}

// singleValue returns the value of key if it is present exactly once and is not empty.
// Rejecting repeated keys stops a crafted request from passing one value to a check and another to the code that acts on it.
func singleValue(values url.Values, key string) (string, bool) {
	vals := values[key]
	if len(vals) != 1 || vals[0] == "" {
		return "", false
	}
	return vals[0], true
}
