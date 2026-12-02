package auth_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/oauth"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/stretchr/testify/require"
)

func TestDeviceCodeConfirmation(t *testing.T) {
	fix := testadmin.New(t)
	_, token := newUserWithToken(t, fix)

	t.Run("ambiguous confirmations are rejected", func(t *testing.T) {
		userCode, deviceCode := startDeviceFlow(t, fix, database.AuthClientIDRillCLI)

		// A user code that smuggles an extra confirmation into the cancel request.
		raw := fix.ExternalURL() + "/auth/oauth/device?user_code=" + userCode + "&code_confirmed=true&code_confirmed=false"
		status, body := doRequest(t, http.MethodPost, raw, token, nil)
		require.Equal(t, http.StatusBadRequest, status, body)

		for _, qry := range []url.Values{
			{"user_code": {userCode, userCode}, "code_confirmed": {"false"}},
			{"user_code": {userCode}, "code_confirmed": {"yes"}},
			{"user_code": {userCode}, "code_confirmed": {""}},
			{"user_code": {userCode}},
		} {
			status, body := confirmDevice(t, fix, token, qry)
			require.Equal(t, http.StatusBadRequest, status, "%v: %s", qry, body)
		}

		status, body = pollDeviceToken(t, fix, database.AuthClientIDRillCLI, deviceCode)
		require.Equal(t, http.StatusUnauthorized, status)
		require.Contains(t, body, "authorization_pending")
	})

	t.Run("cancel rejects the code", func(t *testing.T) {
		userCode, deviceCode := startDeviceFlow(t, fix, database.AuthClientIDRillCLI)
		status, body := confirmDevice(t, fix, token, url.Values{"user_code": {userCode}, "code_confirmed": {"false"}})
		require.Equal(t, http.StatusOK, status, body)

		status, body = pollDeviceToken(t, fix, database.AuthClientIDRillCLI, deviceCode)
		require.Equal(t, http.StatusUnauthorized, status)
		require.Contains(t, body, "rejected")
	})

	t.Run("confirm approves the code", func(t *testing.T) {
		userCode, deviceCode := startDeviceFlow(t, fix, database.AuthClientIDRillCLI)
		status, body := confirmDevice(t, fix, token, url.Values{"user_code": {userCode}, "code_confirmed": {"true"}})
		require.Equal(t, http.StatusOK, status, body)

		status, body = pollDeviceToken(t, fix, database.AuthClientIDRillCLI, deviceCode)
		require.Equal(t, http.StatusOK, status, body)
		require.Contains(t, body, "access_token")
	})
}

func TestDeviceCodeGrantClients(t *testing.T) {
	fix := testadmin.New(t)
	_, token := newUserWithToken(t, fix)
	redirectURI := "https://client.example.com/cb"

	t.Run("registration drops the device code grant", func(t *testing.T) {
		registered := registerOAuthClient(t, fix, map[string]any{
			"client_name":   "Device App",
			"redirect_uris": []string{redirectURI},
			"grant_types":   []string{"urn:ietf:params:oauth:grant-type:device_code", "refresh_token"},
		})
		require.Equal(t, []string{"refresh_token"}, registered.GrantTypes)

		// The device page only ever names the Rill CLI, so a registered client must not be able to start a device flow.
		status, body := requestDeviceCode(t, fix, registered.ClientID)
		require.Equal(t, http.StatusBadRequest, status, body)
	})

	t.Run("registered clients can not use the device code grant", func(t *testing.T) {
		// A client that registered the device code grant before registration dropped it.
		legacy, err := fix.Admin.DB.InsertAuthClient(t.Context(), "Legacy Device App", "", []string{"urn:ietf:params:oauth:grant-type:device_code"}, []string{redirectURI})
		require.NoError(t, err)
		status, body := requestDeviceCode(t, fix, legacy.ID)
		require.Equal(t, http.StatusBadRequest, status, body)

		// A device code that was issued to it before the restriction yields no token, even once the user approved it.
		authCode, err := fix.Admin.IssueDeviceAuthCode(t.Context(), legacy.ID)
		require.NoError(t, err)
		userCode := authCode.UserCode[:4] + "-" + authCode.UserCode[4:]
		status, body = confirmDevice(t, fix, token, url.Values{"user_code": {userCode}, "code_confirmed": {"true"}})
		require.Equal(t, http.StatusOK, status, body)
		status, body = pollDeviceToken(t, fix, legacy.ID, authCode.DeviceCode)
		require.Equal(t, http.StatusBadRequest, status, body)

		status, body = requestDeviceCode(t, fix, uuid.NewString())
		require.Equal(t, http.StatusBadRequest, status, body)
	})

	t.Run("the Rill CLI keeps access tokens that do not expire", func(t *testing.T) {
		userCode, deviceCode := startDeviceFlow(t, fix, database.AuthClientIDRillCLI)
		status, body := confirmDevice(t, fix, token, url.Values{"user_code": {userCode}, "code_confirmed": {"true"}})
		require.Equal(t, http.StatusOK, status, body)
		status, body = pollDeviceToken(t, fix, database.AuthClientIDRillCLI, deviceCode)
		require.Equal(t, http.StatusOK, status, body)
		var tkn oauth.TokenResponse
		require.NoError(t, json.Unmarshal([]byte(body), &tkn))
		require.Equal(t, int64(0), tkn.ExpiresIn)

		validated, err := fix.Admin.ValidateAuthTokenUncached(t.Context(), tkn.AccessToken)
		require.NoError(t, err)
		require.Nil(t, validated.TokenModel().(*database.UserAuthToken).ExpiresOn)
	})
}

func startDeviceFlow(t *testing.T, fix *testadmin.Fixture, clientID string) (string, string) {
	status, body := requestDeviceCode(t, fix, clientID)
	require.Equal(t, http.StatusOK, status, body)
	var res struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &res))
	return res.UserCode, res.DeviceCode
}

func requestDeviceCode(t *testing.T, fix *testadmin.Fixture, clientID string) (int, string) {
	form := url.Values{"client_id": {clientID}, "scope": {"full_account"}}
	return doRequest(t, http.MethodPost, fix.ExternalURL()+"/auth/oauth/device_authorization", "", strings.NewReader(form.Encode()))
}

func confirmDevice(t *testing.T, fix *testadmin.Fixture, token string, qry url.Values) (int, string) {
	return doRequest(t, http.MethodPost, fix.ExternalURL()+"/auth/oauth/device?"+qry.Encode(), token, nil)
}

func pollDeviceToken(t *testing.T, fix *testadmin.Fixture, clientID, deviceCode string) (int, string) {
	form := url.Values{
		"grant_type":             {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code":            {deviceCode},
		"client_id":              {clientID},
		"token_response_version": {"standard"},
	}
	return doRequest(t, http.MethodPost, fix.ExternalURL()+"/auth/oauth/token", "", strings.NewReader(form.Encode()))
}
