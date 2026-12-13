package snowflake

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckDSNWithoutHostAccess(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	privateKey := base64.URLEncoding.EncodeToString(der)

	tests := []struct {
		name    string
		dsn     string
		wantErr string
	}{
		{name: "password", dsn: "user:pass@account/db/schema?warehouse=wh"},
		{name: "key pair", dsn: "user@account/db?authenticator=SNOWFLAKE_JWT&privateKey=" + privateKey},
		{name: "oauth token", dsn: "user@account/db?authenticator=OAUTH&token=abc"},
		{name: "auto config", dsn: "autoConfig", wantErr: "autoConfig"},
		{name: "token file", dsn: "user@account/db?authenticator=OAUTH&tokenFilePath=%2Fvar%2Frun%2Fsecrets%2Ftoken", wantErr: "tokenFilePath"},
		{name: "client config file", dsn: "user:pass@account/db?clientConfigFile=%2Fetc%2Fconfig.json", wantErr: "clientConfigFile"},
		{name: "temp dir", dsn: "user:pass@account/db?tmpDirPath=%2Fetc", wantErr: "tmpDirPath"},
		{name: "diagnostics allowlist", dsn: "user:pass@account/db?connectionDiagnosticsEnabled=true&connectionDiagnosticsAllowlistFile=%2Fetc%2Fpasswd", wantErr: "connectionDiagnosticsAllowlistFile"},
		{name: "workload identity", dsn: "user@account/db?authenticator=WORKLOAD_IDENTITY&workloadIdentityProvider=GCP", wantErr: "WORKLOAD_IDENTITY"},
		{name: "external browser", dsn: "user@account/db?authenticator=EXTERNALBROWSER", wantErr: "EXTERNALBROWSER"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDSNWithoutHostAccess(tt.dsn)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestCheckQuery(t *testing.T) {
	tests := []struct {
		query   string
		refused bool
	}{
		{query: "SELECT * FROM t"},
		{query: "SELECT GET_DDL('table', 't')"},
		{query: "PUT file:///etc/passwd @~", refused: true},
		{query: "  get @~/x file:///tmp/", refused: true},
		{query: "/* a\ncomment */ PUT file:///etc/passwd @~", refused: true},
		{query: "-- comment\nput file:///etc/passwd @~", refused: true},
	}
	hosted := &configProperties{}
	local := &configProperties{AllowHostAccess: true}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			require.NoError(t, local.checkQuery(tt.query))
			err := hosted.checkQuery(tt.query)
			if tt.refused {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
