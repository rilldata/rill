package auth_test

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/cookies"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLoginFlowState(t *testing.T) {
	fix := testadmin.New(t)

	_, err := fix.Admin.DB.InsertOrganization(t.Context(), &database.InsertOrganizationOptions{
		Name:         "custom-domain-org",
		CustomDomain: "custom.example.com",
	})
	require.NoError(t, err)

	t.Run("a rejected redirect is never stored", func(t *testing.T) {
		client := newBrowser(t)

		// A crafted login link with a redirect to another site is rejected...
		status := login(t, client, fix, url.Values{"redirect": {"https://evil.example/steal"}, "custom_domain_flow": {"true"}})
		require.Equal(t, http.StatusBadRequest, status)

		// ...and a later plain login must not pick it up from the session.
		status = login(t, client, fix, nil)
		require.Equal(t, http.StatusTemporaryRedirect, status)
		values := loginSession(t, client, fix)
		require.NotContains(t, values, "redirect")
		require.NotContains(t, values, "custom_domain_flow")
	})

	t.Run("a new login clears the previous login's redirect", func(t *testing.T) {
		client := newBrowser(t)
		status := login(t, client, fix, url.Values{"redirect": {"/org/project"}})
		require.Equal(t, http.StatusTemporaryRedirect, status)
		require.Equal(t, "/org/project", loginSession(t, client, fix)["redirect"])

		status = login(t, client, fix, nil)
		require.Equal(t, http.StatusTemporaryRedirect, status)
		require.NotContains(t, loginSession(t, client, fix), "redirect")
	})

	t.Run("the custom domain flow only returns to a custom domain's login callback", func(t *testing.T) {
		for _, redirect := range []string{
			"",
			"http://frontend.mock/org/project",
			"http://custom.example.com/org/project",
			"http://unknown.example.com/api/auth/custom-domain-callback?state=x",
			"https://custom.example.com/api/auth/custom-domain-callback?state=x",
		} {
			status := login(t, newBrowser(t), fix, url.Values{"redirect": {redirect}, "custom_domain_flow": {"true"}})
			require.Equal(t, http.StatusBadRequest, status, redirect)
		}

		client := newBrowser(t)
		callback := "http://custom.example.com/api/auth/custom-domain-callback?state=x"
		status := login(t, client, fix, url.Values{"redirect": {callback}, "custom_domain_flow": {"true"}})
		require.Equal(t, http.StatusTemporaryRedirect, status)
		values := loginSession(t, client, fix)
		require.Equal(t, callback, values["redirect"])
		require.Equal(t, true, values["custom_domain_flow"])
	})
}

func TestLogoutRedirect(t *testing.T) {
	fix := testadmin.New(t)

	// browserWithRedirect returns a client whose auth session already holds a redirect,
	// like sessions written by older versions, which stored login redirects before validating them.
	browserWithRedirect := func(t *testing.T, redirect string) *http.Client {
		req := httptest.NewRequest(http.MethodGet, fix.ExternalURL(), http.NoBody)
		rec := httptest.NewRecorder()
		sess := cookies.New(zap.NewNop(), fix.ServerOpts.SessionKeyPairs...).Get(req, "auth")
		sess.Values["redirect"] = redirect
		require.NoError(t, sess.Save(req, rec))

		client := newBrowser(t)
		u, err := url.Parse(fix.ExternalURL())
		require.NoError(t, err)
		client.Jar.SetCookies(u, rec.Result().Cookies())
		return client
	}

	t.Run("the logout callback ignores a stored redirect to another site", func(t *testing.T) {
		client := browserWithRedirect(t, "https://evil.example/steal")
		status, location := getRedirect(t, client, fix.ExternalURL()+"/auth/logout/callback")
		require.Equal(t, http.StatusTemporaryRedirect, status)
		require.Equal(t, fix.Admin.URLs.Frontend(), location)
	})

	t.Run("a logout without a redirect clears the stored one", func(t *testing.T) {
		client := browserWithRedirect(t, "/org/project")
		status, _ := getRedirect(t, client, fix.ExternalURL()+"/auth/logout/provider")
		require.Equal(t, http.StatusTemporaryRedirect, status)
		require.NotContains(t, loginSession(t, client, fix), "redirect")
	})

	t.Run("a logout returns to its own redirect", func(t *testing.T) {
		client := newBrowser(t)
		status, _ := getRedirect(t, client, fix.ExternalURL()+"/auth/logout/provider?"+url.Values{"redirect": {"/org/project"}}.Encode())
		require.Equal(t, http.StatusTemporaryRedirect, status)
		status, location := getRedirect(t, client, fix.ExternalURL()+"/auth/logout/callback")
		require.Equal(t, http.StatusTemporaryRedirect, status)
		require.Equal(t, "/org/project", location)
	})
}

// newBrowser returns a client that keeps cookies and does not follow redirects.
func newBrowser(t *testing.T) *http.Client {
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	return &http.Client{Jar: jar, CheckRedirect: noRedirectClient.CheckRedirect}
}

func login(t *testing.T, client *http.Client, fix *testadmin.Fixture, qry url.Values) int {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fix.ExternalURL()+"/auth/login?"+qry.Encode(), http.NoBody)
	require.NoError(t, err)
	res, err := client.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	return res.StatusCode
}

// getRedirect sends a GET request and returns the response status and Location header.
func getRedirect(t *testing.T, client *http.Client, u string) (int, string) {
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, http.NoBody)
	require.NoError(t, err)
	res, err := client.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	return res.StatusCode, res.Header.Get("Location")
}

// loginSession decodes the admin service's auth session cookie from the client's cookie jar.
func loginSession(t *testing.T, client *http.Client, fix *testadmin.Fixture) map[any]any {
	u, err := url.Parse(fix.ExternalURL())
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fix.ExternalURL(), http.NoBody)
	require.NoError(t, err)
	for _, c := range client.Jar.Cookies(u) {
		req.AddCookie(c)
	}
	sess := cookies.New(zap.NewNop(), fix.ServerOpts.SessionKeyPairs...).Get(req, "auth")
	require.False(t, sess.IsNew, "no auth session cookie")
	return sess.Values
}
