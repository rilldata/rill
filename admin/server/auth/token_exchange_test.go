package auth_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/cookies"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestSingleUseTokenExchanges(t *testing.T) {
	fix := testadmin.New(t)
	userID, userToken := newUserWithToken(t, fix)

	redirectURI := "https://client.example.com/cb"
	clientID := registerOAuthClient(t, fix, map[string]any{
		"client_name":   "Refreshing App",
		"redirect_uris": []string{redirectURI},
		"grant_types":   []string{"authorization_code", "refresh_token"},
	}).ClientID

	// newRefreshToken runs the authorization code flow and returns the refresh token it yields.
	newRefreshToken := func(t *testing.T) string {
		verifier := "verifier-verifier-verifier-verifier-verifier-verifier"
		requestID := consentRequestID(t, authorize(t, fix, userToken, clientID, redirectURI, verifier, "s"))
		status, body := consentPost(t, fix, userToken, url.Values{"request_id": {requestID}, "decision": {"approve"}})
		require.Equal(t, http.StatusOK, status, body)
		tkn := exchangeCode(t, fix, clientID, redirectURI, consentRedirect(t, body).Query().Get("code"), verifier)
		require.NotEmpty(t, tkn.RefreshToken)
		return tkn.RefreshToken
	}

	refresh := func(t *testing.T, refreshToken string) (int, string) {
		form := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {refreshToken}}
		return doRequest(t, http.MethodPost, fix.ExternalURL()+"/auth/oauth/token", "", strings.NewReader(form.Encode()))
	}

	t.Run("a refresh token can not be exchanged twice", func(t *testing.T) {
		refreshToken := newRefreshToken(t)
		status, body := refresh(t, refreshToken)
		require.Equal(t, http.StatusOK, status, body)

		// Replaying it right away must fail, even though a cached validation may still say it is valid.
		status, body = refresh(t, refreshToken)
		require.Equal(t, http.StatusUnauthorized, status, body)
	})

	t.Run("concurrent exchanges of one refresh token issue tokens once", func(t *testing.T) {
		refreshToken := newRefreshToken(t)
		var wg sync.WaitGroup
		var mu sync.Mutex
		succeeded := 0
		for range 8 {
			wg.Go(func() {
				status, _ := refresh(t, refreshToken)
				if status == http.StatusOK {
					mu.Lock()
					succeeded++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		require.Equal(t, 1, succeeded)
	})

	t.Run("a login nonce token can not be exchanged twice", func(t *testing.T) {
		nonce, err := fix.Admin.IssueUserNonceToken(t.Context(), userID)
		require.NoError(t, err)

		status := customDomainCallback(t, fix, nonce.Token().String())
		require.Equal(t, http.StatusTemporaryRedirect, status)

		status = customDomainCallback(t, fix, nonce.Token().String())
		require.Equal(t, http.StatusUnauthorized, status)
	})
}

func TestCustomDomainCallbackOnlyAcceptsNonceTokens(t *testing.T) {
	fix := testadmin.New(t)
	userID, _ := newUserWithToken(t, fix)

	// Tokens that are valid for the user, but were not issued as a login nonce token.
	accessTTL := time.Hour
	tokens := map[string]func() (admin.AuthToken, error){
		"a registered client's access token": func() (admin.AuthToken, error) {
			clientID := registerOAuthClient(t, fix, map[string]any{"client_name": "Some App", "redirect_uris": []string{"https://client.example.com/cb"}}).ClientID
			return fix.Admin.IssueUserAuthToken(t.Context(), userID, clientID, "Access Token", nil, &accessTTL, false)
		},
		"a browser session token": func() (admin.AuthToken, error) {
			return fix.Admin.IssueUserAuthToken(t.Context(), userID, database.AuthClientIDRillWeb, "Browser session", nil, &accessTTL, false)
		},
		"a short-lived Rill web token not marked as a nonce": func() (admin.AuthToken, error) {
			ttl := 2 * time.Minute
			return fix.Admin.IssueUserAuthToken(t.Context(), userID, database.AuthClientIDRillWeb, "Nonce Token", nil, &ttl, false)
		},
		"a nonce token that lives longer than a nonce token should": func() (admin.AuthToken, error) {
			tkn, err := fix.Admin.IssueUserNonceToken(t.Context(), userID)
			if err != nil {
				return nil, err
			}
			return tkn, fix.Admin.DB.UpdateUserAuthTokenExpiresOn(t.Context(), tkn.Token().ID.String(), time.Now().Add(accessTTL))
		},
	}
	for name, issue := range tokens {
		t.Run(name, func(t *testing.T) {
			tkn, err := issue()
			require.NoError(t, err)
			status := customDomainCallback(t, fix, tkn.Token().String())
			require.Equal(t, http.StatusUnauthorized, status)

			// The rejected token is left alone.
			_, err = fix.Admin.ValidateAuthTokenUncached(t.Context(), tkn.Token().String())
			require.NoError(t, err)
		})
	}

	t.Run("the nonce token issued at login", func(t *testing.T) {
		tkn, err := fix.Admin.IssueUserNonceToken(t.Context(), userID)
		require.NoError(t, err)
		status := customDomainCallback(t, fix, tkn.Token().String())
		require.Equal(t, http.StatusTemporaryRedirect, status)
	})
}

// customDomainCallback calls the custom domain login callback with a nonce token, as the browser does at the end of a custom domain login.
func customDomainCallback(t *testing.T, fix *testadmin.Fixture, nonceToken string) int {
	// Build a session cookie that holds the login state, signed with the server's keys.
	req := httptest.NewRequest(http.MethodGet, fix.ExternalURL(), http.NoBody)
	rec := httptest.NewRecorder()
	sess := cookies.New(zap.NewNop(), fix.ServerOpts.SessionKeyPairs...).Get(req, "auth")
	sess.Values["state"] = "login-state"
	require.NoError(t, sess.Save(req, rec))

	qry := url.Values{"state": {"login-state"}, "nonce_token": {nonceToken}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fix.ExternalURL()+"/auth/custom-domain-callback?"+qry.Encode(), http.NoBody)
	require.NoError(t, err)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	res, err := noRedirectClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	return res.StatusCode
}
