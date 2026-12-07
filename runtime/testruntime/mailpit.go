package testruntime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/stretchr/testify/require"
)

// MailpitMessage is an email received by the "mailpit" test connector.
type MailpitMessage struct {
	From        MailpitAddress
	To          []MailpitAddress
	Bcc         []MailpitAddress // Envelope recipients that aren't in the To or Cc headers
	Subject     string
	Attachments int
}

// MailpitAddress is an address of a MailpitMessage.
type MailpitAddress struct {
	Name    string
	Address string
}

// MailpitMessages lists the emails received by the "mailpit" test connector with the given config, newest first.
func MailpitMessages(t TestingT, cfg map[string]any) []MailpitMessage {
	res, err := http.Get(fmt.Sprintf("%s/messages", cfg["api_url"]))
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)

	var body struct {
		Messages []MailpitMessage `json:"messages"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&body))
	return body.Messages
}

// MailpitReject makes the "mailpit" test connector with the given config reject a step of every following SMTP conversation with the given error code.
// The step is "Authentication", "Sender" or "Recipient".
func MailpitReject(t TestingT, cfg map[string]any, step string, code int) {
	payload, err := json.Marshal(map[string]any{step: map[string]any{"ErrorCode": code, "Probability": 100}})
	require.NoError(t, err)

	req, err := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/chaos", cfg["api_url"]), bytes.NewReader(payload))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusOK, res.StatusCode)
}
