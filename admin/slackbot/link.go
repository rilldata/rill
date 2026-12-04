package slackbot

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
)

// LinkTTL is how long a link to connect a Rill account stays valid.
const LinkTTL = 30 * time.Minute

// ErrInvalidLink is returned for a link to connect a Rill account that was tampered with or has expired.
var ErrInvalidLink = errors.New("the link is invalid or has expired; ask Rill in Slack again to get a new one")

// LinkRequest is what a link to connect a Rill account carries:
// the Slack user it was sent to, and the message that prompted it, which is answered once the account is connected.
// It is signed, so only the app can issue it, but it isn't encrypted, so it only holds IDs.
type LinkRequest struct {
	InstallationID string `json:"i"`
	SlackUserID    string `json:"u"`
	ChannelID      string `json:"c,omitempty"`
	ChannelType    string `json:"ct,omitempty"`
	MessageTS      string `json:"m,omitempty"`
	ThreadTS       string `json:"t,omitempty"`
	// Expires is the Unix time the link expires at.
	Expires int64 `json:"e"`
}

// LinkURL returns the URL of the page where the Slack user of the request connects their Rill account.
// It must only be shown to that user.
func (b *Bot) LinkURL(req *LinkRequest) (string, error) {
	req.Expires = time.Now().Add(LinkTTL).Unix()
	payload, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(b.linkMAC(payload))

	u, err := url.Parse(b.admin.URLs.External())
	if err != nil {
		return "", err
	}
	u = u.JoinPath("/slack/link")
	u.RawQuery = url.Values{"token": {token}}.Encode()
	return u.String(), nil
}

// ParseLinkToken verifies the token of a link issued by LinkURL and returns its request.
func (b *Bot) ParseLinkToken(token string) (*LinkRequest, error) {
	encPayload, encMAC, ok := strings.Cut(token, ".")
	if !ok {
		return nil, ErrInvalidLink
	}
	payload, err := base64.RawURLEncoding.DecodeString(encPayload)
	if err != nil {
		return nil, ErrInvalidLink
	}
	mac, err := base64.RawURLEncoding.DecodeString(encMAC)
	if err != nil || !hmac.Equal(mac, b.linkMAC(payload)) {
		return nil, ErrInvalidLink
	}

	req := &LinkRequest{}
	if err := json.Unmarshal(payload, req); err != nil {
		return nil, ErrInvalidLink
	}
	if req.InstallationID == "" || req.SlackUserID == "" || time.Now().Unix() > req.Expires {
		return nil, ErrInvalidLink
	}
	return req, nil
}

// linkMAC signs the payload of a link with a key derived from the app's signing secret.
// The key is derived so that a link's signature can't be confused with the signature of a request from Slack.
func (b *Bot) linkMAC(payload []byte) []byte {
	key := hmac.New(sha256.New, []byte(b.admin.SlackApp.SigningSecret))
	key.Write([]byte("rill-slack-link-v1"))
	mac := hmac.New(sha256.New, key.Sum(nil))
	mac.Write(payload)
	return mac.Sum(nil)
}
