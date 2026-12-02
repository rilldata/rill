package slackbot

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLinkToken(t *testing.T) {
	newBot := func(secret string) *Bot {
		urls, err := admin.NewURLs("https://admin.example.com", "https://ui.example.com")
		require.NoError(t, err)
		return New(&admin.Service{URLs: urls, SlackApp: admin.SlackAppOptions{SigningSecret: secret}, Logger: zap.NewNop()}, ratelimit.NewNoop())
	}
	b := newBot("secret")

	linkURL, err := b.LinkURL(&LinkRequest{InstallationID: "i1", SlackUserID: "U1", ChannelID: "D1", ChannelType: "im", MessageTS: "1700000000.000100"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(linkURL, "https://admin.example.com/slack/link?token="), linkURL)
	u, err := url.Parse(linkURL)
	require.NoError(t, err)
	token := u.Query().Get("token")

	req, err := b.ParseLinkToken(token)
	require.NoError(t, err)
	require.Equal(t, "i1", req.InstallationID)
	require.Equal(t, "U1", req.SlackUserID)
	require.Equal(t, "D1", req.ChannelID)
	require.Equal(t, "1700000000.000100", req.MessageTS)

	// A link issued with another secret, or changed in any way, is refused.
	_, err = newBot("other").ParseLinkToken(token)
	require.ErrorIs(t, err, ErrInvalidLink)
	payload, mac, _ := strings.Cut(token, ".")
	data, err := base64.RawURLEncoding.DecodeString(payload)
	require.NoError(t, err)
	tampered := strings.Replace(string(data), `"u":"U1"`, `"u":"U2"`, 1)
	_, err = b.ParseLinkToken(base64.RawURLEncoding.EncodeToString([]byte(tampered)) + "." + mac)
	require.ErrorIs(t, err, ErrInvalidLink)
	for _, bad := range []string{"", ".", token + "x", "x" + token} {
		_, err = b.ParseLinkToken(bad)
		require.ErrorIs(t, err, ErrInvalidLink, bad)
	}

	// An expired link is refused.
	expired, err := json.Marshal(&LinkRequest{InstallationID: "i1", SlackUserID: "U1", Expires: time.Now().Add(-time.Minute).Unix()})
	require.NoError(t, err)
	_, err = b.ParseLinkToken(base64.RawURLEncoding.EncodeToString(expired) + "." + base64.RawURLEncoding.EncodeToString(b.linkMAC(expired)))
	require.ErrorIs(t, err, ErrInvalidLink)
}
