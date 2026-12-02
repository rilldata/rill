package smtp_test

import (
	"context"
	"errors"
	"maps"
	"net/textproto"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	_ "github.com/rilldata/rill/runtime/drivers/smtp"
)

func TestSMTP(t *testing.T) {
	cfg := testruntime.AcquireConnector(t, "mailpit")

	open := func(t *testing.T, overrides map[string]any) (drivers.Handle, email.Sender) {
		config := maps.Clone(cfg)
		delete(config, "api_url")
		// Mailpit runs on a local address, which needs host access.
		config["allow_host_access"] = true
		maps.Copy(config, overrides)
		h, err := drivers.Open(context.Background(), "smtp", "acme_smtp", "default", config, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, h.Close()) })
		sender, err := drivers.EmailSenderFor("acme_smtp", h)
		require.NoError(t, err)
		return h, sender
	}

	t.Run("send", func(t *testing.T) {
		h, sender := open(t, map[string]any{"from_name": "Acme Analytics"})
		require.NoError(t, h.Ping(context.Background()))

		err := sender.Send("client@example.com", "Client", "Weekly spend", "<p>Hello</p>", []email.Attachment{{Filename: "spend.csv", ContentType: "text/csv", Data: []byte("a,b\n1,2\n")}})
		require.NoError(t, err)

		msgs := testruntime.MailpitMessages(t, cfg)
		require.Len(t, msgs, 1)
		require.Equal(t, testruntime.MailpitAddress{Name: "Acme Analytics", Address: "reports@example.com"}, msgs[0].From)
		require.Equal(t, []testruntime.MailpitAddress{{Name: "Client", Address: "client@example.com"}}, msgs[0].To)
		require.Empty(t, msgs[0].Bcc)
		require.Equal(t, "Weekly spend", msgs[0].Subject)
		require.Equal(t, 1, msgs[0].Attachments)
	})

	t.Run("wrong password", func(t *testing.T) {
		h, sender := open(t, map[string]any{"password": "wrong"})

		var smtpErr *email.SMTPError
		require.ErrorAs(t, h.Ping(context.Background()), &smtpErr)
		require.Equal(t, email.SMTPStepAuth, smtpErr.Step)

		err := sender.Send("client@example.com", "", "Weekly spend", "<p>Hello</p>", nil)
		require.ErrorAs(t, err, &smtpErr)
		require.Equal(t, email.SMTPStepAuth, smtpErr.Step)
		var protoErr *textproto.Error
		require.ErrorAs(t, err, &protoErr)
		require.Equal(t, 535, protoErr.Code)
	})

	t.Run("STARTTLS required", func(t *testing.T) {
		_, sender := open(t, map[string]any{"tls_mode": "starttls"})

		var smtpErr *email.SMTPError
		require.ErrorAs(t, sender.Send("client@example.com", "", "Weekly spend", "<p>Hello</p>", nil), &smtpErr)
		require.Equal(t, email.SMTPStepTLS, smtpErr.Step)
	})

	// Runs last because the rejection applies to every following conversation with the server.
	t.Run("rejected sender", func(t *testing.T) {
		_, sender := open(t, nil)
		testruntime.MailpitReject(t, cfg, "Sender", 550)

		err := sender.Send("client@example.com", "", "Weekly spend", "<p>Hello</p>", nil)
		var smtpErr *email.SMTPError
		require.ErrorAs(t, err, &smtpErr)
		require.Equal(t, email.SMTPStepSender, smtpErr.Step)
		var protoErr *textproto.Error
		require.True(t, errors.As(err, &protoErr))
		require.Equal(t, 550, protoErr.Code)
	})
}
