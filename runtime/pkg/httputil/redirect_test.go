package httputil

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseRedirect(t *testing.T) {
	for _, redirect := range []string{
		"/",
		"/org/project?tab=1#section",
		"/auth/oauth/authorize?client_id=x&redirect_uri=https%3A%2F%2Fclient.example.com%2Fcb",
		"/%5Cevil.com",
		// Browsers do not percent-encode a backslash in the query and do not interpret it there.
		`/org/project/explore/dash?f=C:\data`,
		`https://ui.rilldata.com/org?q=a\b#frag\x`,
		"/org?q=a b",
		"https://ui.rilldata.com/org/project",
		"HTTPS://ui.rilldata.com/",
		"http://localhost:9009/deploy",
	} {
		_, ok := ParseRedirect(redirect)
		require.True(t, ok, redirect)
	}

	for _, redirect := range []string{
		"",
		// Browsers read a backslash like a slash, so these leave the site.
		`/\evil.com`,
		`/\/evil.com`,
		`\\evil.com`,
		`https://ui.rilldata.com\@evil.com`,
		`https://evil.com\@ui.rilldata.com`,
		// Scheme-relative and other hostless forms.
		"//evil.com",
		"///evil.com",
		"evil.com",
		"org/project",
		"?x=1",
		// Browsers strip leading whitespace and drop tabs and newlines.
		" //evil.com",
		" https://evil.com",
		"/\t/evil.com",
		"/\n/evil.com",
		"/x y",
		"/\u00a0/evil.com",
		"/x?\u0000",
		// Other schemes, opaque URLs and userinfo.
		"javascript:alert(1)",
		"javascript://ui.rilldata.com/%0aalert(1)",
		"data:text/html,hi",
		"ftp://ui.rilldata.com/",
		"https:evil.com",
		"https://",
		"https://ui.rilldata.com@evil.com/",
		"https://user:pass@ui.rilldata.com/",
	} {
		_, ok := ParseRedirect(redirect)
		require.False(t, ok, redirect)
	}
}
