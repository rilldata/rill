package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/stretchr/testify/require"
)

func TestRedirectValidation(t *testing.T) {
	fix := testadmin.New(t)
	u, _ := fix.NewUser(t)
	tkn, err := fix.Admin.IssueUserAuthToken(t.Context(), u.ID, database.AuthClientIDRillWeb, "Test session", nil, nil, false)
	require.NoError(t, err)
	token := tkn.Token().String()

	_, err = fix.Admin.DB.InsertOrganization(t.Context(), &database.InsertOrganizationOptions{
		Name:         "redirect-org",
		CustomDomain: "custom.example.com",
	})
	require.NoError(t, err)

	// Destinations that browsers would send off-site, or that are not http(s).
	unsafe := []string{
		`/\evil.com`,
		`/\/evil.com`,
		"//evil.com",
		"https://evil.com/",
		"javascript://frontend.mock/%0aalert(1)",
	}

	get := func(path string, qry url.Values) int {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, fix.ExternalURL()+path+"?"+qry.Encode(), http.NoBody)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		return res.StatusCode
	}

	t.Run("login", func(t *testing.T) {
		for _, redirect := range unsafe {
			require.Equal(t, http.StatusBadRequest, get("/auth/login", url.Values{"redirect": {redirect}}), redirect)
		}
		for _, redirect := range []string{"/org/project", "http://frontend.mock/org/project", "http://custom.example.com/org/project"} {
			require.Equal(t, http.StatusTemporaryRedirect, get("/auth/login", url.Values{"redirect": {redirect}}), redirect)
		}
	})

	t.Run("connector oauth", func(t *testing.T) {
		for _, redirect := range unsafe {
			qry := url.Values{"org": {"redirect-org"}, "project": {"p"}, "connector": {"c"}, "redirect": {redirect}}
			require.Equal(t, http.StatusBadRequest, get("/connectors/oauth/connect", qry), redirect)
		}
	})

	t.Run("github", func(t *testing.T) {
		for _, path := range []string{"/github/connect", "/github/auth/login"} {
			for _, redirect := range unsafe {
				require.Equal(t, http.StatusBadRequest, get(path, url.Values{"redirect": {redirect}}), "%s %s", path, redirect)
			}
			// Rill Developer on localhost starts these flows when deploying from a Github repository.
			for _, redirect := range []string{"", "http://localhost:9009/deploy/project/create?use_git=true", "http://frontend.mock/-/github/connect/success", "http://custom.example.com/org"} {
				require.Equal(t, http.StatusTemporaryRedirect, get(path, url.Values{"redirect": {redirect}}), "%s %s", path, redirect)
			}
		}
	})
}
