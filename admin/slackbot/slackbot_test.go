package slackbot

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// TestManifest checks that the app's manifest requests the scopes that the app checks installations for.
func TestManifest(t *testing.T) {
	data, err := os.ReadFile("manifest.yaml")
	require.NoError(t, err)
	var manifest struct {
		OAuthConfig struct {
			Scopes struct {
				Bot []string `yaml:"bot"`
			} `yaml:"scopes"`
		} `yaml:"oauth_config"`
	}
	require.NoError(t, yaml.Unmarshal(data, &manifest))
	require.ElementsMatch(t, Scopes, manifest.OAuthConfig.Scopes.Bot)
	require.Empty(t, MissingScopes(manifest.OAuthConfig.Scopes.Bot))
	require.Equal(t, []string{"commands", "users:read"}, MissingScopes([]string{"app_mentions:read", "chat:write", "im:history"}))
}
