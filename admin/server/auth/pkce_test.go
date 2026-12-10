package auth

import (
	"testing"

	"github.com/rilldata/rill/admin/database"
	"github.com/stretchr/testify/require"
)

func TestNormalizeRedirectURI(t *testing.T) {
	uri, err := normalizeRedirectURI("https://example.com/auth/callback ")
	require.NoError(t, err)
	require.Equal(t, "https://example.com/auth/callback", uri)
}

func TestAllowedRedirectURI(t *testing.T) {
	thirdParty := &database.AuthClient{
		ID:           "client-123",
		RedirectURIs: []string{"https://app.example.com/auth/callback"},
	}
	local := &database.AuthClient{ID: database.AuthClientIDRillWebLocal}
	tests := []struct {
		client *database.AuthClient
		uri    string
		want   string
	}{
		{thirdParty, "https://app.example.com/auth/callback", "https://app.example.com/auth/callback"},
		{thirdParty, "https://other.example.com/auth/callback", ""},
		{local, "http://localhost:3000/auth/callback", "http://localhost:3000/auth/callback"},
		{local, "https://localhost:12345/auth/callback", "https://localhost:12345/auth/callback"},
		{local, "http://localhost:3000/other", ""},
		{local, "http://127.0.0.1:3000/auth/callback", ""},
		{local, "http://localhost/auth/callback", ""},
	}
	for _, tt := range tests {
		got, ok := allowedRedirectURI(tt.client, tt.uri)
		require.Equal(t, tt.want != "", ok, tt.uri)
		require.Equal(t, tt.want, got, tt.uri)
	}
}
