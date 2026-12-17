package databricks

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestOBOConfig(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ecSEC1, err := x509.MarshalECPrivateKey(ecKey)
	require.NoError(t, err)
	// As written by 'openssl ecparam -name prime256v1 -genkey': the curve's OID, then the key.
	ecWithParams := encodePEM("EC PARAMETERS", []byte{0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07}) + encodePEM("EC PRIVATE KEY", ecSEC1)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	rsaPKCS8, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	require.NoError(t, err)

	smallRSAKey, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	p384Key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)
	p384SEC1, err := x509.MarshalECPrivateKey(p384Key)
	require.NoError(t, err)

	tests := []struct {
		name       string
		config     map[string]any
		wantMethod string
		wantErr    string
	}{
		{name: "EC key with parameters", config: map[string]any{"obo_private_key": ecWithParams}, wantMethod: "ES256"},
		{name: "RSA PKCS #1 key", config: map[string]any{"obo_private_key": encodePEM("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey))}, wantMethod: "RS256"},
		{name: "RSA PKCS #8 key", config: map[string]any{"obo_private_key": encodePEM("PRIVATE KEY", rsaPKCS8)}, wantMethod: "RS256"},
		{name: "escaped line breaks", config: map[string]any{"obo_private_key": strings.ReplaceAll(ecWithParams, "\n", `\n`)}, wantMethod: "ES256"},
		{name: "small RSA key", config: map[string]any{"obo_private_key": encodePEM("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(smallRSAKey))}, wantErr: "at least 2048 bits"},
		{name: "P-384 key", config: map[string]any{"obo_private_key": encodePEM("EC PRIVATE KEY", p384SEC1)}, wantErr: "P-256"},
		{name: "not a key", config: map[string]any{"obo_private_key": "secret"}, wantErr: "not a PEM-encoded private key"},
		{name: "missing issuer", config: map[string]any{"obo_issuer": ""}, wantErr: "requires"},
		{name: "unknown auth", config: map[string]any{"auth": "oauth"}, wantErr: "invalid 'auth'"},
		{name: "OBO properties without auth", config: map[string]any{"auth": ""}, wantErr: "require 'auth: obo'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := map[string]any{
				"host":            "example.cloud.databricks.com",
				"http_path":       "/sql/1.0/warehouses/abc",
				"token":           "service-token",
				"auth":            "obo",
				"obo_private_key": ecWithParams,
				"obo_issuer":      "https://rill.example.com",
				"obo_audience":    "account-id",
			}
			for k, v := range tt.config {
				config[k] = v
			}
			h, err := driver{}.Open(t.Context(), "databricks", "default", config, nil, nil, zap.NewNop())
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			defer h.Close()
			require.Equal(t, tt.wantMethod, h.(*connection).obo.method.Alg())
		})
	}
}

func TestOBOQueryDB(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	sec1, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	// The key ID is the RFC 7638 thumbprint, the value a JWKS in the federation policy lists for the key.
	pub, err := key.PublicKey.Bytes()
	require.NoError(t, err)
	jwk := fmt.Sprintf(`{"crv":"P-256","kty":"EC","x":"%s","y":"%s"}`, base64.RawURLEncoding.EncodeToString(pub[1:33]), base64.RawURLEncoding.EncodeToString(pub[33:]))
	thumbprint := sha256.Sum256([]byte(jwk))
	wantKeyID := base64.RawURLEncoding.EncodeToString(thumbprint[:])

	// A token endpoint that checks requests as a federation policy would, and counts the exchanges of each user.
	var mu sync.Mutex
	exchanges := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "urn:ietf:params:oauth:grant-type:token-exchange", r.PostFormValue("grant_type"))
		assert.Equal(t, "urn:ietf:params:oauth:token-type:jwt", r.PostFormValue("subject_token_type"))
		assert.Equal(t, "sql", r.PostFormValue("scope"))

		claims := jwt.MapClaims{}
		tok, err := jwt.ParseWithClaims(r.PostFormValue("subject_token"), claims, func(tok *jwt.Token) (any, error) {
			return &key.PublicKey, nil
		}, jwt.WithValidMethods([]string{"ES256"}))
		if !assert.NoError(t, err) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		assert.Equal(t, wantKeyID, tok.Header["kid"])
		assert.Equal(t, "https://rill.example.com", claims["iss"])
		assert.Equal(t, "account-id", claims["aud"])

		sub, _ := claims["sub"].(string)
		if sub == "rejected@example.com" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Failed to process token: TOKEN_INVALID (Ensure a valid federation policy has been configured)"}`))
			return
		}
		mu.Lock()
		exchanges[sub]++
		n := exchanges[sub]
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("%s-%d", sub, n),
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	}))
	defer srv.Close()

	h, err := driver{}.Open(t.Context(), "databricks", "default", map[string]any{
		"host":            "example.cloud.databricks.com",
		"http_path":       "/sql/1.0/warehouses/abc",
		"token":           "service-token",
		"auth":            "obo",
		"obo_private_key": encodePEM("EC PRIVATE KEY", sec1),
		"obo_issuer":      "https://rill.example.com",
		"obo_audience":    "account-id",
	}, nil, nil, zap.NewNop())
	require.NoError(t, err)
	defer h.Close()
	c := h.(*connection)
	c.obo.tokenURL = srv.URL
	c.obo.client = srv.Client()

	asUser := func(email string) *http.Request {
		ctx := drivers.WithOBOCaller(t.Context(), &drivers.OBOCaller{Email: email})
		return httptest.NewRequest(http.MethodPost, "/", http.NoBody).WithContext(ctx)
	}
	authorization := func(email string) string {
		r := asUser(email)
		db, err := c.getQueryDB(r.Context())
		require.NoError(t, err)
		require.Same(t, c.userDBs[email].db, db)
		require.NoError(t, c.userDBs[email].Authenticate(r))
		return r.Header.Get("Authorization")
	}

	// Without a signed-in user, queries fail instead of running with the service credential.
	_, err = c.getQueryDB(t.Context())
	require.ErrorIs(t, err, drivers.ErrOBOUserRequired)

	// Rill Developer uses the service credential unless a user is mocked with "View as".
	db, err := c.getQueryDB(drivers.WithOBOCaller(t.Context(), &drivers.OBOCaller{ServiceFallback: true}))
	require.NoError(t, err)
	serviceDB, err := c.getServiceDB(t.Context())
	require.NoError(t, err)
	require.Same(t, serviceDB, db)

	// Each user gets their own pool and token, and the token is reused until it nears expiry.
	require.Equal(t, "Bearer alice@example.com-1", authorization("alice@example.com"))
	require.Equal(t, "Bearer alice@example.com-1", authorization("alice@example.com"))
	require.Equal(t, "Bearer bob@example.com-1", authorization("bob@example.com"))
	require.NotSame(t, c.userDBs["alice@example.com"].db, c.userDBs["bob@example.com"].db)
	c.userDBs["alice@example.com"].expiresOn = time.Now().Add(oboTokenRefreshMargin - time.Second)
	require.Equal(t, "Bearer alice@example.com-2", authorization("alice@example.com"))

	// Concurrent requests of a user share one exchange.
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_, err := c.getQueryDB(asUser("carol@example.com").Context())
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	require.Equal(t, 1, exchanges["carol@example.com"])

	// Databricks' reason for rejecting a user reaches the caller.
	_, err = c.getQueryDB(asUser("rejected@example.com").Context())
	require.ErrorContains(t, err, "TOKEN_INVALID")

	// Pools of users who stop querying are closed.
	c.userDBs["bob@example.com"].lastUsed.Store(time.Now().Add(-userDBIdleTTL - time.Minute).UnixNano())
	authorization("alice@example.com")
	require.NotContains(t, c.userDBs, "bob@example.com")
}

func encodePEM(typ string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}))
}
