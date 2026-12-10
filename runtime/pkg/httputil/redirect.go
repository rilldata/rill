package httputil

import (
	"net/url"
	"strings"
	"unicode"
)

// ParseRedirect parses a URL that a browser will be sent to, such as a redirect destination or a link on a page.
// It only accepts forms that Go and browsers interpret the same way:
// a path on the current host ("/path", but not "//host") or an absolute http(s) URL without userinfo.
// It rejects control characters anywhere, and backslashes and whitespace before the query or fragment,
// since browsers treat a backslash there like a slash (so "/\evil.com" leads to evil.com) and strip some whitespace.
// The query and fragment may contain them, since browsers do not interpret them there.
// Callers must still check that the host of an absolute URL is one they trust.
func ParseRedirect(redirect string) (*url.URL, bool) {
	if redirect == "" || strings.ContainsFunc(redirect, unicode.IsControl) {
		return nil, false
	}
	end := strings.IndexAny(redirect, "?#")
	if end < 0 {
		end = len(redirect)
	}
	if strings.ContainsFunc(redirect[:end], func(r rune) bool { return r == '\\' || unicode.IsSpace(r) }) {
		return nil, false
	}

	u, err := url.Parse(redirect)
	if err != nil {
		return nil, false
	}

	// A path on the current host
	if u.Scheme == "" && u.Host == "" {
		if !strings.HasPrefix(redirect, "/") || strings.HasPrefix(redirect, "//") {
			return nil, false
		}
		return u, true
	}

	// An absolute URL
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, false
	}
	if u.Host == "" || u.User != nil {
		return nil, false
	}
	return u, true
}
