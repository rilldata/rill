package gcputil

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCredentialsHostSecrets(t *testing.T) {
	// The server stands in for both an internal service holding a secret and an attacker's token endpoint
	srv, requests := newTokenServer(t)

	// A secret on the runtime host, like a Kubernetes service account token
	secretFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(secretFile, []byte("host-secret"), 0o600))

	fileSource := externalAccount(srv.URL, map[string]any{"file": secretFile})
	urlSource := externalAccount(srv.URL, map[string]any{
		"url":     srv.URL + "/computeMetadata/v1/instance/service-accounts/default/identity",
		"headers": map[string]any{"Metadata-Flavor": "Google"},
	})
	impersonated := map[string]any{
		"type":                              "impersonated_service_account",
		"service_account_impersonation_url": srv.URL + "/impersonate",
		"source_credentials":                fileSource,
	}

	for name, doc := range map[string]map[string]any{"file": fileSource, "url": urlSource, "impersonated": impersonated} {
		t.Run(name, func(t *testing.T) {
			creds, err := Credentials(t.Context(), mustJSON(t, doc), false)
			if err == nil {
				_, _ = creds.TokenSource.Token()
			}
			require.Empty(t, requests(), "the runtime must not read host secrets for credentials from project files")
			require.ErrorContains(t, err, "not allowed in hosted deployments")

			// Rill Developer keeps supporting workload identity federation
			_, err = Credentials(t.Context(), mustJSON(t, doc), true)
			require.NoError(t, err)
		})
	}
}

func TestOperatorCredentials(t *testing.T) {
	srv, requests := newTokenServer(t)
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("operator-token"), 0o600))
	doc := mustJSON(t, externalAccount(srv.URL, map[string]any{"file": tokenFile}))

	// Project files may not use workload identity federation without host access
	_, err := Credentials(t.Context(), doc, false)
	require.ErrorContains(t, err, "not allowed in hosted deployments")

	// The operator's configuration may, for example for the runtime's data bucket
	creds, err := OperatorCredentials(t.Context(), doc)
	require.NoError(t, err)
	_, err = creds.TokenSource.Token()
	require.NoError(t, err)
	reqs := requests()
	require.Len(t, reqs, 1)
	require.Contains(t, reqs[0], "subject_token=operator-token")

	// Operator credentials never fall back to the host's default credentials
	_, err = OperatorCredentials(t.Context(), "")
	require.ErrorIs(t, err, ErrNoCredentials)
}

func TestCredentialsTokenEndpoint(t *testing.T) {
	// The server listens on a loopback address like internal services do
	srv, requests := newTokenServer(t)

	serviceAccount := map[string]any{
		"type":           "service_account",
		"project_id":     "rill",
		"private_key_id": "1",
		"private_key":    newPrivateKey(t),
		"client_email":   "rill@rill.iam.gserviceaccount.com",
		"token_uri":      srv.URL + "/token",
	}
	authorizedUser := map[string]any{
		"type":          "authorized_user",
		"client_id":     "id",
		"client_secret": "secret",
		"refresh_token": "refresh",
		"token_uri":     srv.URL + "/token",
	}
	impersonated := map[string]any{
		"type":                              "impersonated_service_account",
		"service_account_impersonation_url": srv.URL + "/impersonate",
		"source_credentials":                authorizedUser,
	}

	for name, doc := range map[string]map[string]any{"service_account": serviceAccount, "authorized_user": authorizedUser, "impersonated": impersonated} {
		t.Run(name, func(t *testing.T) {
			// Credentials that contain their own secrets are accepted in hosted deployments, but their token requests must not reach internal services
			creds, err := Credentials(t.Context(), mustJSON(t, doc), false)
			require.NoError(t, err)
			_, err = creds.TokenSource.Token()
			require.ErrorContains(t, err, "private address")
			require.Empty(t, requests())

			// Rill Developer may use local token endpoints
			creds, err = Credentials(t.Context(), mustJSON(t, doc), true)
			require.NoError(t, err)
			_, err = creds.TokenSource.Token()
			require.NoError(t, err)
			require.NotEmpty(t, requests())
		})
	}
}

// newTokenServer returns a server that answers every request with an access token, and a function that returns and clears the requests it received.
func newTokenServer(t *testing.T) (*httptest.Server, func() []string) {
	var mu sync.Mutex
	var reqs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, r.URL.Path+" "+string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/impersonate") {
			_, _ = w.Write([]byte(`{"accessToken":"at","expireTime":"2100-01-01T00:00:00Z"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"at","token_type":"Bearer","expires_in":3600}`))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		res := reqs
		reqs = nil
		return res
	}
}

func externalAccount(serverURL string, credentialSource map[string]any) map[string]any {
	return map[string]any{
		"type":               "external_account",
		"audience":           "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/p",
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          serverURL + "/token",
		"credential_source":  credentialSource,
	}
}

func newPrivateKey(t *testing.T) string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func mustJSON(t *testing.T, v any) string {
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return string(data)
}
