package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/oauth"
	"github.com/rilldata/rill/admin/pkg/urlutil"
	"go.uber.org/zap"
)

func (a *Authenticator) handlePKCE(w http.ResponseWriter, r *http.Request, clientID, userID, codeChallenge, codeChallengeMethod, redirectURI string) {
	normalizedRedirect, err := normalizeRedirectURI(redirectURI)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	authClient, err := a.admin.DB.FindAuthClient(r.Context(), clientID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, fmt.Sprintf("invalid client_id %q", clientID), http.StatusBadRequest)
			return
		}
		internalServerError(w, fmt.Errorf("failed to lookup auth client, %w", err))
		return
	}

	if clientID != database.AuthClientIDRillWebLocal && len(authClient.RedirectURIs) == 0 {
		http.Error(w, "client has no registered redirect URIs", http.StatusBadRequest)
		return
	}

	normalizedRedirect, ok := allowedRedirectURI(authClient, normalizedRedirect)
	if !ok {
		http.Error(w, "invalid redirect URI", http.StatusBadRequest)
		return
	}

	state := r.URL.Query().Get("state")

	// Anyone can register a client with the dynamic client registration endpoint,
	// so a signed-in browser landing here is not proof that the user wants to give that client access to their account.
	// Store the request and send the user to the consent page, which issues the code only after the user approves (see handleOAuthConsent).
	if !isFirstPartyAuthClient(clientID) {
		authReq, err := a.admin.DB.InsertAuthorizationRequest(r.Context(), &database.InsertAuthorizationRequestOptions{
			UserID:              userID,
			ClientID:            clientID,
			RedirectURI:         normalizedRedirect,
			CodeChallenge:       codeChallenge,
			CodeChallengeMethod: codeChallengeMethod,
			State:               state,
			ExpiresOn:           time.Now().Add(authorizationRequestTTL),
		})
		if err != nil {
			internalServerError(w, fmt.Errorf("failed to store authorization request, %w", err))
			return
		}
		http.Redirect(w, r, a.admin.URLs.AuthOAuthConsentUI(authReq.ID), http.StatusFound)
		return
	}

	redirectWithCode, err := a.issueAuthorizationCode(r.Context(), userID, clientID, normalizedRedirect, codeChallenge, codeChallengeMethod, state)
	if err != nil {
		internalServerError(w, err)
		return
	}

	// Redirect the user agent to the redirect URI with the authorization code
	http.Redirect(w, r, redirectWithCode, http.StatusFound)
}

// issueAuthorizationCode stores a new authorization code for the user and client.
// It returns the client's redirect URI with the code and state added to it.
func (a *Authenticator) issueAuthorizationCode(ctx context.Context, userID, clientID, redirectURI, codeChallenge, codeChallengeMethod, state string) (string, error) {
	// Generate a unique authorization code
	code, err := generateRandomString(16) // 16 bytes, resulting in a 32-character hex string
	if err != nil {
		return "", fmt.Errorf("failed to generate authorization code, %w", err)
	}

	// Set the expiration time for the authorization code to a minute from now. Note from https://www.oauth.com/oauth2-servers/authorization/the-authorization-response/ -
	// The authorization code must expire shortly after it is issued. The OAuth 2.0 spec recommends a maximum lifetime of 10 minutes, but in practice, most services set the expiration much shorter, around 30-60 seconds.
	expiration := time.Now().Add(1 * time.Minute)

	// Store the authorization code in the database
	_, err = a.admin.DB.InsertAuthorizationCode(ctx, code, userID, clientID, redirectURI, codeChallenge, codeChallengeMethod, expiration)
	if err != nil {
		return "", fmt.Errorf("failed to store authorization code, %w", err)
	}

	// Build the redirection URI with the authorization code as per OAuth2 spec, state is URL-encoded
	redirectWithCode, err := urlutil.WithQuery(redirectURI, map[string]string{
		"code":  code,
		"state": state,
	})
	if err != nil {
		return "", fmt.Errorf("failed to build redirect URI, %w", err)
	}
	return redirectWithCode, nil
}

// getAccessTokenForAuthorizationCode exchanges an authorization code for an access token
func (a *Authenticator) getAccessTokenForAuthorizationCode(w http.ResponseWriter, r *http.Request, values url.Values) {
	// Extract the authorization code
	code := values.Get("code")
	if code == "" {
		http.Error(w, "authorization code is required", http.StatusBadRequest)
		return
	}

	// Extract the client ID
	clientID := values.Get("client_id")
	if clientID == "" {
		http.Error(w, "client ID is required", http.StatusBadRequest)
		return
	}

	// Extract the redirect URI
	redirectURI := values.Get("redirect_uri")
	if redirectURI == "" {
		http.Error(w, "redirect URI is required", http.StatusBadRequest)
		return
	}

	// Extract the code verifier
	codeVerifier := values.Get("code_verifier")
	if codeVerifier == "" {
		http.Error(w, "code verifier is required", http.StatusBadRequest)
		return
	}

	responseVersion := values.Get("token_response_version")

	// get the authorization code from the database
	authCode, err := a.admin.DB.FindAuthorizationCode(r.Context(), code)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, "no such authorization code found", http.StatusBadRequest)
		} else {
			internalServerError(w, fmt.Errorf("failed to get authorization code, %w", err))
		}
		return
	}

	userID := authCode.UserID
	if userID == "" {
		http.Error(w, "no user found for authorization code", http.StatusInternalServerError)
		return
	}

	// remove the authorization code from the database to prevent reuse
	err = a.admin.DB.DeleteAuthorizationCode(r.Context(), code)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to delete authorization code, %w", err))
		return
	}

	// Check if the client ID matches the stored client ID
	if authCode.ClientID != clientID {
		http.Error(w, "invalid client ID", http.StatusBadRequest)
		return
	}

	// Check if the redirect URI matches the stored redirect URI
	if authCode.RedirectURI != redirectURI {
		http.Error(w, "invalid redirect URI", http.StatusBadRequest)
		return
	}

	authClient, err := a.admin.DB.FindAuthClient(r.Context(), clientID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, fmt.Sprintf("invalid client_id %q", clientID), http.StatusBadRequest)
			return
		}
		internalServerError(w, fmt.Errorf("failed to lookup auth client, %w", err))
		return
	}
	a.admin.Used.Client(clientID)

	// Check if the authorization code has expired
	if time.Now().After(authCode.Expiration) {
		http.Error(w, "authorization code has expired", http.StatusBadRequest)
		return
	}

	// Verify the code verifier against the stored code challenge
	if !verifyCodeChallenge(codeVerifier, authCode.CodeChallenge, authCode.CodeChallengeMethod) {
		http.Error(w, "invalid code verifier", http.StatusBadRequest)
		return
	}

	a.writeTokenResponse(w, r, userID, authClient, responseVersion)
}

// writeTokenResponse issues tokens for a user who authorized a client, and writes them in the token response.
// Only Rill's own clients get an access token that never expires, and only if they have the long-lived access token scope.
// Other clients, which anyone can register with the public registration endpoint, get a 60 minute access token,
// and a refresh token if they registered for the refresh token grant.
// The authorization code and device code grants both issue tokens here, so the same rule applies to both.
func (a *Authenticator) writeTokenResponse(w http.ResponseWriter, r *http.Request, userID string, authClient *database.AuthClient, responseVersion string) {
	// Clients registered with the public registration endpoint before it dropped the scope may still have it stored.
	longLivedAccess := isFirstPartyAuthClient(authClient.ID) && hasScope(authClient.Scope, longLivedAccessTokenScope)
	refreshAllowed := hasGrantType(authClient.GrantTypes, refreshTokenGrantType)
	var respBytes []byte
	if longLivedAccess {
		authToken, err := a.admin.IssueUserAuthToken(r.Context(), userID, authClient.ID, "", nil, nil, false)
		if err != nil {
			if errors.Is(err, r.Context().Err()) {
				http.Error(w, "request cancelled or timeout", http.StatusRequestTimeout)
				return
			}
			internalServerError(w, fmt.Errorf("failed to issue access token, %w", err))
			return
		}

		if responseVersion == "standard" {
			resp := oauth.TokenResponse{
				AccessToken: authToken.Token().String(),
				TokenType:   "Bearer",
				ExpiresIn:   0, // never expires
				Scope:       authClient.Scope,
				UserID:      userID,
			}
			respBytes, err = json.Marshal(resp)
			if err != nil {
				internalServerError(w, fmt.Errorf("failed to marshal response, %w", err))
				return
			}
		} else {
			resp := oauth.LegacyTokenResponse{
				AccessToken: authToken.Token().String(),
				TokenType:   "Bearer",
				ExpiresIn:   0, // never expires
				UserID:      userID,
			}
			respBytes, err = json.Marshal(resp)
			if err != nil {
				internalServerError(w, fmt.Errorf("failed to marshal response, %w", err))
				return
			}
		}
	} else {
		// Issue access token (60 minutes TTL)
		accessTTL := 60 * time.Minute
		accessToken, err := a.admin.IssueUserAuthToken(r.Context(), userID, authClient.ID, "Access Token", nil, &accessTTL, false)
		if err != nil {
			if errors.Is(err, r.Context().Err()) {
				http.Error(w, "request cancelled or timeout", http.StatusRequestTimeout)
				return
			}
			internalServerError(w, fmt.Errorf("failed to issue access token, %w", err))
			return
		}

		resp := oauth.TokenResponse{
			AccessToken: accessToken.Token().String(),
			ExpiresIn:   int64(accessTTL.Seconds()),
			TokenType:   "Bearer",
			Scope:       authClient.Scope,
			UserID:      userID,
		}
		if refreshAllowed {
			// Issue refresh token (365 days TTL)
			refreshTTL := 365 * 24 * time.Hour
			refreshToken, err := a.admin.IssueUserAuthToken(r.Context(), userID, authClient.ID, "Refresh Token", nil, &refreshTTL, true)
			if err != nil {
				if errors.Is(err, r.Context().Err()) {
					http.Error(w, "request cancelled or timeout", http.StatusRequestTimeout)
					return
				}
				internalServerError(w, fmt.Errorf("failed to issue refresh token, %w", err))
				return
			}

			resp.RefreshToken = refreshToken.Token().String()
		}
		respBytes, err = json.Marshal(resp)
		if err != nil {
			internalServerError(w, fmt.Errorf("failed to marshal response, %w", err))
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_, err := w.Write(respBytes)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to write response, %w", err))
		return
	}
	a.logger.Debug("Issued OAuth tokens", zap.String("userID", userID), zap.String("clientID", authClient.ID), zap.Bool("long_lived_access_token", longLivedAccess), zap.Bool("refresh_token_grant", refreshAllowed))
}

// getAccessTokenForRefreshToken exchanges a refresh token for a new access token and refresh token
func (a *Authenticator) getAccessTokenForRefreshToken(w http.ResponseWriter, r *http.Request, values url.Values) {
	// Extract the refresh token
	refreshTokenStr := values.Get("refresh_token")
	if refreshTokenStr == "" {
		http.Error(w, "refresh_token is required", http.StatusBadRequest)
		return
	}

	// Extract the client ID
	clientID := values.Get("client_id")
	if clientID == "" {
		http.Error(w, "client_id is required", http.StatusBadRequest)
		return
	}

	// Validate the refresh token.
	// Skip the validation cache, since a refresh token is single use and may have been exchanged moments ago.
	refreshToken, err := a.admin.ValidateAuthTokenUncached(r.Context(), refreshTokenStr)
	if err != nil {
		http.Error(w, "invalid refresh token", http.StatusUnauthorized)
		return
	}

	// Ensure it's actually a refresh token
	userToken, ok := refreshToken.TokenModel().(*database.UserAuthToken)
	if !ok {
		http.Error(w, "invalid token type", http.StatusBadRequest)
		return
	}

	if !userToken.Refresh {
		http.Error(w, "token is not a refresh token", http.StatusBadRequest)
		return
	}

	userID := refreshToken.OwnerID()
	tknClientID := ""
	if userToken.AuthClientID != nil {
		tknClientID = *userToken.AuthClientID
	}
	if tknClientID != clientID {
		http.Error(w, "client_id does not match token's client ID", http.StatusBadRequest)
		return
	}

	authClient, err := a.admin.DB.FindAuthClient(r.Context(), clientID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, fmt.Sprintf("invalid client_id %q", clientID), http.StatusBadRequest)
			return
		}
		internalServerError(w, fmt.Errorf("failed to lookup auth client, %w", err))
		return
	}
	a.admin.Used.Client(clientID)

	if !hasGrantType(authClient.GrantTypes, refreshTokenGrantType) {
		http.Error(w, "client is not permitted to use refresh tokens", http.StatusBadRequest)
		return
	}

	// Consume the refresh token before issuing new tokens.
	// Only one request can delete it, so a repeated or concurrent exchange of the same refresh token fails here.
	err = a.admin.RevokeAuthToken(r.Context(), refreshTokenStr)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, "invalid refresh token", http.StatusUnauthorized)
			return
		}
		internalServerError(w, fmt.Errorf("failed to revoke refresh token, %w", err))
		return
	}

	// Issue new access token (60 minutes TTL)
	accessTTL := 60 * time.Minute
	accessToken, err := a.admin.IssueUserAuthToken(r.Context(), userID, clientID, "Access Token", nil, &accessTTL, false)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			http.Error(w, "request cancelled or timeout", http.StatusRequestTimeout)
			return
		}
		internalServerError(w, fmt.Errorf("failed to issue access token, %w", err))
		return
	}

	// Issue new refresh token (365 days TTL)
	newRefreshTTL := 365 * 24 * time.Hour
	newRefreshToken, err := a.admin.IssueUserAuthToken(r.Context(), userID, clientID, "Refresh Token", nil, &newRefreshTTL, true)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			http.Error(w, "request cancelled or timeout", http.StatusRequestTimeout)
			return
		}
		internalServerError(w, fmt.Errorf("failed to issue refresh token, %w", err))
		return
	}

	resp := oauth.TokenResponse{
		AccessToken:  accessToken.Token().String(),
		ExpiresIn:    int64(accessTTL.Seconds()),
		RefreshToken: newRefreshToken.Token().String(),
		TokenType:    "Bearer",
		Scope:        authClient.Scope,
		UserID:       userID,
	}
	respBytes, err := json.Marshal(resp)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to marshal response, %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, err = w.Write(respBytes)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to write response, %w", err))
		return
	}

	a.logger.Debug("Refreshed access and refresh tokens", zap.String("userID", userID), zap.String("clientID", clientID))
}

// verifyCodeChallenge validates the code verifier with the stored code challenge
func verifyCodeChallenge(verifier, challenge, method string) bool {
	switch method {
	case "S256":
		s256 := sha256.Sum256([]byte(verifier))
		computedChallenge := base64.RawURLEncoding.EncodeToString(s256[:])
		return computedChallenge == challenge
	default:
		return false
	}
}

func hasScope(scopes, scope string) bool {
	for _, token := range strings.Fields(scopes) {
		if token == scope {
			return true
		}
	}
	return false
}

func hasGrantType(grants []string, grant string) bool {
	for _, g := range grants {
		if g == grant {
			return true
		}
	}
	return false
}

func normalizeRedirectURI(uri string) (string, error) {
	sanitized, err := sanitizeRedirectURIs([]string{uri})
	if err != nil {
		return "", err
	}
	if len(sanitized) == 0 {
		return "", fmt.Errorf("redirect_uri is required")
	}
	return sanitized[0], nil
}

// isFirstPartyAuthClient returns true for Rill's own auth clients, which are created in the database migrations.
// All other clients were registered with the public dynamic client registration endpoint.
func isFirstPartyAuthClient(clientID string) bool {
	switch clientID {
	case database.AuthClientIDRillWeb, database.AuthClientIDRillCLI, database.AuthClientIDRillSupport, database.AuthClientIDRillWebLocal, database.AuthClientIDRillManual:
		return true
	default:
		return false
	}
}

// allowedRedirectURI returns the redirect URI to use if normalizedRedirect is allowed for the client.
// The result is built from trusted values (registered URIs or fixed parts), never the request's own string.
func allowedRedirectURI(client *database.AuthClient, normalizedRedirect string) (string, bool) {
	if client == nil {
		return "", false
	}

	// For localhost rill dev, allow any localhost redirect with /auth/callback path
	if client.ID == database.AuthClientIDRillWebLocal {
		parsed, err := url.Parse(normalizedRedirect)
		if err != nil {
			return "", false
		}
		if parsed.Hostname() != "localhost" {
			return "", false
		}
		if parsed.Path != "/auth/callback" {
			return "", false
		}
		port, err := strconv.Atoi(parsed.Port())
		if err != nil {
			return "", false
		}
		scheme := "http"
		if parsed.Scheme == "https" {
			scheme = "https"
		}
		return fmt.Sprintf("%s://localhost:%d/auth/callback", scheme, port), true
	}

	i := slices.Index(client.RedirectURIs, normalizedRedirect)
	if i < 0 {
		return "", false
	}
	return client.RedirectURIs[i], true
}

// Generates a random string for use as the authorization code
func generateRandomString(n int) (string, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
