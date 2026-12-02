package admin

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsSafeRedirectURL(t *testing.T) {
	urls, err := NewURLs("https://admin.rilldata.com", "https://ui.rilldata.com")
	require.NoError(t, err)

	for _, redirect := range []string{
		"",
		"/org/project",
		"https://ui.rilldata.com/org/project",
		"https://admin.rilldata.com/github/post-auth-redirect?remote=x",
	} {
		require.True(t, urls.IsSafeRedirectURL(redirect), redirect)
	}

	for _, redirect := range []string{
		`/\evil.com`,
		`/\/evil.com`,
		"//evil.com",
		" //evil.com",
		"/\t/evil.com",
		"org/project",
		"https://evil.com/",
		"https://ui.rilldata.com.evil.com/",
		"https://ui.rilldata.com@evil.com/",
		"javascript://ui.rilldata.com/%0aalert(1)",
		"data:text/html,hi",
	} {
		require.False(t, urls.IsSafeRedirectURL(redirect), redirect)
	}
}
