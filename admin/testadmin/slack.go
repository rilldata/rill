package testadmin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// The credentials of the Rill app for Slack that the fixture's admin service is configured with.
const (
	SlackClientID      = "test-client-id"
	SlackClientSecret  = "test-client-secret"
	SlackSigningSecret = "test-signing-secret"
)

// FakeSlack is a fake of Slack's Web API for testing the Rill app for Slack, since there is no Slack test account.
// It answers the methods the app uses like Slack would for one workspace (team ID "T1", bot user "UBOT"),
// and records every call so tests can check what the app posted.
type FakeSlack struct {
	// URL is the base URL of the API, to use instead of https://slack.com/api/.
	URL string
	// Scopes are the scopes oauth.v2.access grants. Defaults to the scopes the app requests.
	Scopes string

	mu       sync.Mutex
	calls    []FakeSlackCall
	messages map[string]string
	nextTS   int
}

// FakeSlackCall is a call to the fake Slack API.
type FakeSlackCall struct {
	// Method is the API method, such as "chat.postMessage".
	Method string
	// Args are the form arguments of the call.
	Args url.Values
}

func newFakeSlack(t *testing.T) *FakeSlack {
	f := &FakeSlack{
		Scopes:   "app_mentions:read,chat:write,commands,im:history,users:read",
		messages: make(map[string]string),
	}
	srv := httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	f.URL = srv.URL + "/api/"
	return f
}

// SetMessage makes conversations.history and conversations.replies return a message with the given text.
func (f *FakeSlack) SetMessage(channelID, ts, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages[channelID+"/"+ts] = text
}

// Calls returns the calls of an API method made so far.
func (f *FakeSlack) Calls(method string) []FakeSlackCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []FakeSlackCall
	for _, c := range f.calls {
		if c.Method == method {
			res = append(res, c)
		}
	}
	return res
}

// Reset forgets the calls made so far.
func (f *FakeSlack) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
}

func (f *FakeSlack) handle(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, "/api/")

	f.mu.Lock()
	f.calls = append(f.calls, FakeSlackCall{Method: method, Args: r.Form})
	f.nextTS++
	ts := fmt.Sprintf("1800000000.%06d", f.nextTS)
	channel := r.Form.Get("channel")
	text := f.messages[channel+"/"+r.Form.Get("latest")]
	f.mu.Unlock()

	var res map[string]any
	switch method {
	case "oauth.v2.access":
		res = map[string]any{
			"access_token": "xoxb-test-token",
			"token_type":   "bot",
			"scope":        f.Scopes,
			"bot_user_id":  "UBOT",
			"app_id":       "A1",
			"team":         map[string]any{"id": "T1", "name": "Example"},
		}
	case "auth.test":
		res = map[string]any{"url": "https://example.slack.com/", "team": "Example", "team_id": "T1", "user_id": "UBOT", "bot_id": "B1"}
	case "users.info":
		user := r.Form.Get("user")
		res = map[string]any{"user": map[string]any{"id": user, "name": "slack-" + user, "profile": map[string]any{"display_name": "Slack " + user}}}
	case "chat.postMessage":
		res = map[string]any{"channel": channel, "ts": ts}
	case "chat.update":
		res = map[string]any{"channel": channel, "ts": r.Form.Get("ts")}
	case "chat.postEphemeral":
		res = map[string]any{"message_ts": ts}
	case "conversations.history", "conversations.replies":
		var msgs []any
		if text != "" {
			msgs = append(msgs, map[string]any{"type": "message", "text": text, "ts": r.Form.Get("latest")})
		}
		res = map[string]any{"messages": msgs}
	case "apps.uninstall":
		res = map[string]any{}
	default:
		res = map[string]any{"ok": false, "error": "unknown_method"}
	}
	if _, ok := res["ok"]; !ok {
		res["ok"] = true
	}

	data, err := json.Marshal(res)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}
