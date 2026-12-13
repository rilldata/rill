package urlutils

import (
	"errors"
	"net/url"
	"strings"
)

// errInvalidURL replaces the reason of a url.Parse error, which can quote part of the URL, as in invalid port ":pa" after host.
var errInvalidURL = errors.New("invalid URL; special characters in the user name and password must be percent-encoded")

// RedactURL returns raw without the parts of a URL that may hold credentials: the userinfo, the query and the fragment.
// It returns *** if raw is not a URL with a host, such as a DSN that does not parse.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "***"
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

// RedactError returns err with the URL of the first *url.Error in its chain reduced to its scheme and host.
// A *url.Error echoes the URL it failed on, which may be a DSN with a password, a signed URL or a webhook URL whose path is the secret.
// For an error from url.Parse, it also replaces the URL with *** and the reason, which can quote part of the URL.
// The *url.Error is changed in place, so this is for errors that the caller owns, such as one just returned by an HTTP client.
// Since wrapping errors build their messages eagerly, a new error is returned with the message masked, which unwraps to the *url.Error.
func RedactError(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	msg, rawURL, rawErr := err.Error(), ue.URL, ue.Error()
	if u, parseErr := url.Parse(ue.URL); parseErr == nil && u.Host != "" {
		ue.URL = (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
	} else {
		ue.URL = "***"
	}
	if ue.Op == "parse" {
		ue.Err = errInvalidURL
	}
	// The message of the *url.Error itself, or of a wrapper that builds it lazily, already reflects the change.
	if err.Error() == ue.Error() {
		return err
	}
	msg = strings.ReplaceAll(msg, rawErr, ue.Error())
	msg = strings.ReplaceAll(msg, rawURL, ue.URL)
	return &redactedError{msg: msg, err: ue}
}

type redactedError struct {
	msg string
	err *url.Error
}

func (e *redactedError) Error() string {
	return e.msg
}

func (e *redactedError) Unwrap() error {
	return e.err
}
