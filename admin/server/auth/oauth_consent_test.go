package auth_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/oauth"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/stretchr/testify/require"
)

func TestOAuthAuthorizeConsent(t *testing.T) {
	fix := testadmin.New(t)
	victimID, victimToken := newUserWithToken(t, fix)
	_, otherToken := newUserWithToken(t, fix)

	// Anyone can register a client with a callback they control.
	redirectURI := "https://attacker.example/cb"
	clientID := registerOAuthClient(t, fix, map[string]any{"client_name": "Attacker App", "redirect_uris": []string{redirectURI}}).ClientID
	verifier := "attacker-chosen-verifier-attacker-chosen-verifier"

	t.Run("anonymous users are sent to login", func(t *testing.T) {
		res := authorize(t, fix, "", clientID, redirectURI, verifier, "state")
		require.Equal(t, http.StatusTemporaryRedirect, res.StatusCode)
		require.True(t, strings.HasPrefix(res.Header.Get("Location"), "/auth/login?redirect="), res.Header.Get("Location"))
		require.NotContains(t, readBody(t, res), "only users can be authorized")
	})

	t.Run("registered clients get a consent page instead of a code", func(t *testing.T) {
		res := authorize(t, fix, victimToken, clientID, redirectURI, verifier, "state")
		requestID := consentRequestID(t, res)

		// Only the user who started the flow can see the request.
		status, body := consentGet(t, fix, otherToken, requestID)
		require.Equal(t, http.StatusNotFound, status, body)

		status, body = consentGet(t, fix, victimToken, requestID)
		require.Equal(t, http.StatusOK, status, body)
		var details map[string]string
		require.NoError(t, json.Unmarshal([]byte(body), &details))
		require.Equal(t, "Attacker App", details["client_name"])
		require.Equal(t, redirectURI, details["redirect_uri"])
	})

	t.Run("approve issues a code that redeems for the user", func(t *testing.T) {
		res := authorize(t, fix, victimToken, clientID, redirectURI, verifier, "abc 123")
		requestID := consentRequestID(t, res)

		// A GET with a decision does not approve anything.
		status, body := doRequest(t, http.MethodGet, fix.ExternalURL()+"/auth/oauth/consent?"+url.Values{"request_id": {requestID}, "decision": {"approve"}}.Encode(), victimToken, nil)
		require.Equal(t, http.StatusOK, status, body)

		// Another user can not approve it.
		status, body = consentPost(t, fix, otherToken, url.Values{"request_id": {requestID}, "decision": {"approve"}})
		require.Equal(t, http.StatusNotFound, status, body)

		// Ambiguous decisions are rejected.
		status, body = consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"deny", "approve"}})
		require.Equal(t, http.StatusBadRequest, status, body)
		status, body = consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"yes"}})
		require.Equal(t, http.StatusBadRequest, status, body)

		status, body = consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"approve"}})
		require.Equal(t, http.StatusOK, status, body)
		callback := consentRedirect(t, body)
		require.Equal(t, "attacker.example", callback.Host)
		require.Equal(t, "abc 123", callback.Query().Get("state"))
		code := callback.Query().Get("code")
		require.NotEmpty(t, code)

		// The approval is single use.
		status, body = consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"approve"}})
		require.Equal(t, http.StatusNotFound, status, body)

		// The code completes the flow for the approving user, as MCP clients need.
		tkn := exchangeCode(t, fix, clientID, redirectURI, code, verifier)
		require.Equal(t, victimID, tkn.UserID)
		require.NotEmpty(t, tkn.AccessToken)
	})

	t.Run("deny sends access_denied to the client", func(t *testing.T) {
		res := authorize(t, fix, victimToken, clientID, redirectURI, verifier, "s1")
		requestID := consentRequestID(t, res)

		status, body := consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"deny"}})
		require.Equal(t, http.StatusOK, status, body)
		callback := consentRedirect(t, body)
		require.Equal(t, "attacker.example", callback.Host)
		require.Equal(t, "access_denied", callback.Query().Get("error"))
		require.Equal(t, "s1", callback.Query().Get("state"))
		require.Empty(t, callback.Query().Get("code"))

		status, body = consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"approve"}})
		require.Equal(t, http.StatusNotFound, status, body)
	})

	t.Run("expired and malformed requests are rejected", func(t *testing.T) {
		authReq, err := fix.Admin.DB.InsertAuthorizationRequest(t.Context(), &database.InsertAuthorizationRequestOptions{
			UserID:              victimID,
			ClientID:            clientID,
			RedirectURI:         redirectURI,
			CodeChallenge:       "challenge",
			CodeChallengeMethod: "S256",
			ExpiresOn:           time.Now().Add(-time.Minute),
		})
		require.NoError(t, err)
		status, body := consentPost(t, fix, victimToken, url.Values{"request_id": {authReq.ID}, "decision": {"approve"}})
		require.Equal(t, http.StatusBadRequest, status, body)
		require.Contains(t, body, "expired")

		status, body = consentPost(t, fix, victimToken, url.Values{"request_id": {"not-a-uuid"}, "decision": {"approve"}})
		require.Equal(t, http.StatusNotFound, status, body)
		status, body = consentGet(t, fix, "", authReq.ID)
		require.Equal(t, http.StatusUnauthorized, status, body)
	})

	t.Run("the frontend can call the consent endpoint with credentials", func(t *testing.T) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fix.ExternalURL()+"/auth/oauth/consent?request_id="+uuid.NewString(), http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Origin", "http://frontend.mock")
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, "http://frontend.mock", res.Header.Get("Access-Control-Allow-Origin"))
		require.Equal(t, "true", res.Header.Get("Access-Control-Allow-Credentials"))
	})

	t.Run("registered clients never get access tokens that do not expire", func(t *testing.T) {
		// The public registration endpoint drops the scope...
		registered := registerOAuthClient(t, fix, map[string]any{
			"client_name":   "Greedy App",
			"redirect_uris": []string{redirectURI},
			"scope":         "long_lived_access_token offline_access",
		})
		require.Equal(t, "offline_access", registered.Scope)

		// ...and token exchange ignores it for clients that stored it before that.
		legacy, err := fix.Admin.DB.InsertAuthClient(t.Context(), "Legacy App", "long_lived_access_token", []string{"authorization_code"}, []string{redirectURI})
		require.NoError(t, err)

		for _, id := range []string{registered.ClientID, legacy.ID} {
			requestID := consentRequestID(t, authorize(t, fix, victimToken, id, redirectURI, verifier, "s"))
			status, body := consentPost(t, fix, victimToken, url.Values{"request_id": {requestID}, "decision": {"approve"}})
			require.Equal(t, http.StatusOK, status, body)
			tkn := exchangeCode(t, fix, id, redirectURI, consentRedirect(t, body).Query().Get("code"), verifier)
			require.Equal(t, int64(3600), tkn.ExpiresIn)
		}
	})

	t.Run("first-party Rill Developer client skips consent", func(t *testing.T) {
		localRedirect := "http://localhost:9009/auth/callback"
		res := authorize(t, fix, victimToken, database.AuthClientIDRillWebLocal, localRedirect, verifier, "local")
		require.Equal(t, http.StatusFound, res.StatusCode)
		callback, err := url.Parse(res.Header.Get("Location"))
		require.NoError(t, err)
		require.Equal(t, "localhost:9009", callback.Host)
		require.Equal(t, "local", callback.Query().Get("state"))
		code := callback.Query().Get("code")
		require.NotEmpty(t, code)

		tkn := exchangeCode(t, fix, database.AuthClientIDRillWebLocal, localRedirect, code, verifier)
		require.Equal(t, victimID, tkn.UserID)
		require.Equal(t, int64(0), tkn.ExpiresIn) // Rill's own clients keep access tokens that do not expire
	})
}

func newUserWithToken(t *testing.T, fix *testadmin.Fixture) (string, string) {
	u, _ := fix.NewUser(t)
	tkn, err := fix.Admin.IssueUserAuthToken(t.Context(), u.ID, database.AuthClientIDRillWeb, "Test session", nil, nil, false)
	require.NoError(t, err)
	return u.ID, tkn.Token().String()
}

func registerOAuthClient(t *testing.T, fix *testadmin.Fixture, registration map[string]any) *oauth.ClientRegistrationResponse {
	reqBody, err := json.Marshal(registration)
	require.NoError(t, err)
	res, err := http.Post(fix.ExternalURL()+"/auth/oauth/register", "application/json", strings.NewReader(string(reqBody)))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusCreated, res.StatusCode)
	var client oauth.ClientRegistrationResponse
	require.NoError(t, json.NewDecoder(res.Body).Decode(&client))
	return &client
}

func authorize(t *testing.T, fix *testadmin.Fixture, token, clientID, redirectURI, verifier, state string) *http.Response {
	challenge := sha256.Sum256([]byte(verifier))
	qry := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fix.ExternalURL()+"/auth/oauth/authorize?"+qry.Encode(), http.NoBody)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := noRedirectClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// consentRequestID asserts that an authorize response sends the browser to the consent page and returns the pending request's ID.
func consentRequestID(t *testing.T, res *http.Response) string {
	require.Equal(t, http.StatusFound, res.StatusCode, readBody(t, res))
	loc, err := url.Parse(res.Header.Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "frontend.mock", loc.Host, "authorize must not redirect to the client before consent: %s", loc)
	require.Equal(t, "/-/auth/oauth/consent", loc.Path)
	require.Empty(t, loc.Query().Get("code"))
	id := loc.Query().Get("request_id")
	require.NotEmpty(t, id)
	return id
}

func consentGet(t *testing.T, fix *testadmin.Fixture, token, requestID string) (int, string) {
	return doRequest(t, http.MethodGet, fix.ExternalURL()+"/auth/oauth/consent?"+url.Values{"request_id": {requestID}}.Encode(), token, nil)
}

func consentPost(t *testing.T, fix *testadmin.Fixture, token string, form url.Values) (int, string) {
	return doRequest(t, http.MethodPost, fix.ExternalURL()+"/auth/oauth/consent", token, strings.NewReader(form.Encode()))
}

func consentRedirect(t *testing.T, body string) *url.URL {
	var res map[string]string
	require.NoError(t, json.Unmarshal([]byte(body), &res))
	u, err := url.Parse(res["redirect_url"])
	require.NoError(t, err)
	return u
}

func exchangeCode(t *testing.T, fix *testadmin.Fixture, clientID, redirectURI, code, verifier string) *oauth.TokenResponse {
	form := url.Values{
		"grant_type":             {"authorization_code"},
		"client_id":              {clientID},
		"redirect_uri":           {redirectURI},
		"code":                   {code},
		"code_verifier":          {verifier},
		"token_response_version": {"standard"},
	}
	status, body := doRequest(t, http.MethodPost, fix.ExternalURL()+"/auth/oauth/token", "", strings.NewReader(form.Encode()))
	require.Equal(t, http.StatusOK, status, body)
	var res oauth.TokenResponse
	require.NoError(t, json.Unmarshal([]byte(body), &res))
	return &res
}

var noRedirectClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func doRequest(t *testing.T, method, u, token string, body io.Reader) (int, string) {
	req, err := http.NewRequestWithContext(t.Context(), method, u, body)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := noRedirectClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	return res.StatusCode, readBody(t, res)
}

func readBody(t *testing.T, res *http.Response) string {
	data, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return string(data)
}
