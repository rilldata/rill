package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/urlutil"
)

// authorizationRequestTTL is how long a user has to approve or deny an OAuth client on the consent page.
const authorizationRequestTTL = 10 * time.Minute

// authorizationRequestResponse is the response body for a GET on the consent endpoint.
type authorizationRequestResponse struct {
	ClientName  string `json:"client_name"`
	RedirectURI string `json:"redirect_uri"`
}

// authorizationDecisionResponse is the response body for a POST on the consent endpoint.
type authorizationDecisionResponse struct {
	RedirectURL string `json:"redirect_url"`
}

// handleOAuthConsent backs the frontend's OAuth consent page, where a user approves or denies a client that handlePKCE did not trust.
// A GET with a "request_id" query parameter returns the client's name and redirect URI for display.
// A POST with a form body containing "request_id" and "decision" (either "approve" or "deny") consumes the request
// and returns the URL to send the browser to: the client's redirect URI with either an authorization code or an access_denied error.
//
// Requests are only visible to the user who started them, so a request ID leaked to another user is useless to them.
// Approval needs a POST, which browsers only send with the session cookie from the frontend's own site (it is SameSite=Lax),
// so neither a link nor a cross-site form can approve a request.
func (a *Authenticator) handleOAuthConsent(w http.ResponseWriter, r *http.Request) {
	claims := GetClaims(r.Context())
	if claims == nil {
		internalServerError(w, errors.New("did not find any claims"))
		return
	}
	if claims.OwnerType() != OwnerTypeUser {
		http.Error(w, "only users can approve OAuth clients", http.StatusUnauthorized)
		return
	}

	switch r.Method {
	case http.MethodGet:
		a.getAuthorizationRequest(w, r, claims.OwnerID())
	case http.MethodPost:
		a.decideAuthorizationRequest(w, r, claims.OwnerID())
	default:
		http.Error(w, "expected a GET or POST request", http.StatusMethodNotAllowed)
	}
}

// getAuthorizationRequest returns the details that the consent page shows the user.
func (a *Authenticator) getAuthorizationRequest(w http.ResponseWriter, r *http.Request, userID string) {
	authReq := a.findAuthorizationRequest(w, r, r.URL.Query(), userID)
	if authReq == nil {
		return
	}

	authClient, err := a.admin.DB.FindAuthClient(r.Context(), authReq.ClientID)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to lookup auth client, %w", err))
		return
	}

	writeJSON(w, authorizationRequestResponse{
		ClientName:  authClient.DisplayName,
		RedirectURI: authReq.RedirectURI,
	})
}

// decideAuthorizationRequest applies the user's decision on the consent page.
func (a *Authenticator) decideAuthorizationRequest(w http.ResponseWriter, r *http.Request, userID string) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, fmt.Sprintf("failed to parse form: %s", err), http.StatusBadRequest)
		return
	}

	decision, ok := singleValue(r.PostForm, "decision")
	if !ok || (decision != "approve" && decision != "deny") {
		http.Error(w, `decision must be either "approve" or "deny"`, http.StatusBadRequest)
		return
	}

	authReq := a.findAuthorizationRequest(w, r, r.PostForm, userID)
	if authReq == nil {
		return
	}

	// Consume the request before acting on it, so it is used at most once even if decisions race.
	err := a.admin.DB.DeleteAuthorizationRequest(r.Context(), authReq.ID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, "authorization request not found", http.StatusNotFound)
			return
		}
		internalServerError(w, fmt.Errorf("failed to delete authorization request, %w", err))
		return
	}

	var redirectURL string
	if decision == "approve" {
		redirectURL, err = a.issueAuthorizationCode(r.Context(), authReq.UserID, authReq.ClientID, authReq.RedirectURI, authReq.CodeChallenge, authReq.CodeChallengeMethod, authReq.State)
	} else {
		// See https://www.rfc-editor.org/rfc/rfc6749#section-4.1.2.1
		redirectURL, err = urlutil.WithQuery(authReq.RedirectURI, map[string]string{
			"error": "access_denied",
			"state": authReq.State,
		})
	}
	if err != nil {
		internalServerError(w, err)
		return
	}

	writeJSON(w, authorizationDecisionResponse{RedirectURL: redirectURL})
}

// findAuthorizationRequest looks up the unexpired authorization request named by the "request_id" value and owned by the user.
// It writes an error response and returns nil if there is no such request.
func (a *Authenticator) findAuthorizationRequest(w http.ResponseWriter, r *http.Request, values url.Values, userID string) *database.AuthorizationRequest {
	rawID, ok := singleValue(values, "request_id")
	if !ok {
		http.Error(w, "request_id is required", http.StatusBadRequest)
		return nil
	}
	id, err := uuid.Parse(rawID)
	if err != nil {
		http.Error(w, "authorization request not found", http.StatusNotFound)
		return nil
	}

	authReq, err := a.admin.DB.FindAuthorizationRequest(r.Context(), id.String())
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			http.Error(w, "authorization request not found", http.StatusNotFound)
			return nil
		}
		internalServerError(w, fmt.Errorf("failed to find authorization request, %w", err))
		return nil
	}

	// Answer as if the request does not exist, so other users learn nothing about it.
	if authReq.UserID != userID {
		http.Error(w, "authorization request not found", http.StatusNotFound)
		return nil
	}

	if time.Now().After(authReq.ExpiresOn) {
		http.Error(w, "authorization request has expired, start the sign in from the app again", http.StatusBadRequest)
		return nil
	}

	return authReq
}

func writeJSON(w http.ResponseWriter, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		internalServerError(w, fmt.Errorf("failed to marshal response, %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}
