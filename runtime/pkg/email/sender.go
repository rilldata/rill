package email

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"sync"
	"time"

	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"go.uber.org/zap"
)

type Sender interface {
	Send(toEmail, toName, subject, body string, attachments []Attachment) error
}

// Attachment is a file attached to an email.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

type SMTPOptions struct {
	SMTPHost string
	SMTPPort int
	// RefusePrivateAddresses refuses to connect to SMTP servers on loopback, private or link-local addresses.
	// Senders configured by projects set it when the runtime doesn't allow host access, so a project can't reach internal services.
	RefusePrivateAddresses bool
	SMTPUsername           string
	SMTPPassword           string
	// TLSMode sets how the connection to the SMTP server is encrypted.
	// If empty, the connection is upgraded with STARTTLS when the server supports it.
	TLSMode   TLSMode
	FromEmail string
	FromName  string
	BCC       string
}

// TLSMode is how a connection to an SMTP server is encrypted.
type TLSMode string

const (
	// TLSModeStartTLS connects without encryption and requires an upgrade with STARTTLS (usually on port 587).
	TLSModeStartTLS TLSMode = "starttls"
	// TLSModeImplicit connects with TLS (usually on port 465).
	TLSModeImplicit TLSMode = "tls"
	// TLSModeNone doesn't encrypt the connection. It's only meant for local test servers;
	// credentials are only sent over unencrypted connections to localhost.
	TLSModeNone TLSMode = "none"
)

const (
	// smtpConnectTimeout limits how long connecting to an SMTP server, encrypting the connection and logging in can take,
	// so a wrong port or encryption fails fast instead of waiting for a greeting or handshake that never comes.
	smtpConnectTimeout = 30 * time.Second
	// smtpTimeout limits how long sending one email can take after logging in, including its attachments.
	smtpTimeout = 5 * time.Minute
)

type smtpSender struct {
	// ctx stops sending when it's done; see Client.WithSender.
	ctx  context.Context
	opts *SMTPOptions
}

func NewSMTPSender(opts *SMTPOptions) (Sender, error) {
	if opts.SMTPUsername != "" && opts.SMTPPassword == "" {
		return nil, fmt.Errorf("SMTP server password is required")
	}

	switch opts.TLSMode {
	case "", TLSModeStartTLS, TLSModeImplicit, TLSModeNone:
	default:
		return nil, fmt.Errorf("invalid SMTP TLS mode %q", opts.TLSMode)
	}

	_, err := mail.ParseAddress(opts.FromEmail)
	if err != nil {
		return nil, fmt.Errorf("invalid sender email address %q", opts.FromEmail)
	}

	if opts.BCC != "" {
		_, err := mail.ParseAddress(opts.BCC)
		if err != nil {
			return nil, fmt.Errorf("invalid bcc email address %q", opts.BCC)
		}
	}

	return &smtpSender{ctx: context.Background(), opts: opts}, nil
}

func (s *smtpSender) Send(toEmail, toName, subject, body string, attachments []Attachment) error {
	// Compose the email message
	from := mail.Address{Name: s.opts.FromName, Address: s.opts.FromEmail}
	to := mail.Address{Name: toName, Address: toEmail}
	message, err := composeMessage(from, to, subject, body, attachments)
	if err != nil {
		return err
	}

	// Build recipients list
	recipients := []string{toEmail}
	if s.opts.BCC != "" {
		recipients = append(recipients, s.opts.BCC)
	}

	err = sendSMTP(s.ctx, s.opts, from.Address, recipients, message)
	if err != nil && s.ctx.Err() != nil {
		// The connection was closed because ctx is done, which is the error to report.
		// The step is kept, since it tells whether the server may have received the email (see MaybeDelivered).
		var smtpErr *SMTPError
		if errors.As(err, &smtpErr) {
			return &SMTPError{Step: smtpErr.Step, Err: s.ctx.Err()}
		}
		return s.ctx.Err()
	}
	return err
}

// SMTPStep is a step of sending an email over SMTP.
type SMTPStep string

const (
	SMTPStepConnect   SMTPStep = "connect"
	SMTPStepTLS       SMTPStep = "tls"
	SMTPStepAuth      SMTPStep = "auth"
	SMTPStepSender    SMTPStep = "sender"
	SMTPStepRecipient SMTPStep = "recipient"
	SMTPStepData      SMTPStep = "data"
)

// SMTPError is an error from sending an email over SMTP.
// Err is the SMTP server's answer (a *textproto.Error) when the server rejected the step.
type SMTPError struct {
	Step SMTPStep
	Err  error
}

func (e *SMTPError) Error() string {
	switch e.Step {
	case SMTPStepConnect:
		return fmt.Sprintf("could not connect to the SMTP server: %v", e.Err)
	case SMTPStepTLS:
		return fmt.Sprintf("could not encrypt the connection to the SMTP server: %v", e.Err)
	case SMTPStepAuth:
		return fmt.Sprintf("the SMTP server rejected the login: %v", e.Err)
	case SMTPStepSender:
		return fmt.Sprintf("the SMTP server rejected the sender: %v", e.Err)
	case SMTPStepRecipient:
		return fmt.Sprintf("the SMTP server rejected the recipient: %v", e.Err)
	default:
		return fmt.Sprintf("the SMTP server rejected the email: %v", e.Err)
	}
}

func (e *SMTPError) Unwrap() error {
	return e.Err
}

// MaybeDelivered returns true if an email whose sending failed with err may have been delivered anyway.
// That's only ruled out if sending failed at an SMTP step before the email's content was sent.
func MaybeDelivered(err error) bool {
	var smtpErr *SMTPError
	return !errors.As(err, &smtpErr) || smtpErr.Step == SMTPStepData
}

// PingSMTP checks that an SMTP server is reachable, encrypts the connection as configured and accepts the credentials, without sending an email.
// Errors are returned as *SMTPError.
func PingSMTP(ctx context.Context, opts *SMTPOptions) error {
	c, closeConn, err := dialSMTP(ctx, opts)
	if err != nil {
		return err
	}
	defer closeConn()
	_ = c.Quit()
	return nil
}

// sendSMTP sends a composed message over SMTP.
// Unlike smtp.SendMail, it supports implicit TLS, can require STARTTLS, only authenticates when credentials are set, times out, and stops when ctx is done.
// Errors are returned as *SMTPError.
func sendSMTP(ctx context.Context, opts *SMTPOptions, from string, recipients []string, message []byte) error {
	c, closeConn, err := dialSMTP(ctx, opts)
	if err != nil {
		return err
	}
	defer closeConn()

	err = c.Mail(from)
	if err != nil {
		return &SMTPError{Step: SMTPStepSender, Err: err}
	}
	for _, r := range recipients {
		err = c.Rcpt(r)
		if err != nil {
			return &SMTPError{Step: SMTPStepRecipient, Err: err}
		}
	}

	w, err := c.Data()
	if err != nil {
		return &SMTPError{Step: SMTPStepData, Err: err}
	}
	_, err = w.Write(message)
	if err != nil {
		return &SMTPError{Step: SMTPStepData, Err: err}
	}
	err = w.Close()
	if err != nil {
		return &SMTPError{Step: SMTPStepData, Err: err}
	}

	// The server has accepted the email at this point, so a failure to end the session isn't a failure to send.
	_ = c.Quit()
	return nil
}

// dialSMTP connects to an SMTP server, encrypts the connection as configured (with TLS or STARTTLS) and logs in if credentials are set.
// Until it's logged in, the connection times out after smtpConnectTimeout, and after that, after smtpTimeout.
// It times out earlier if ctx has an earlier deadline, and is closed when ctx is done.
// The returned function closes the connection.
func dialSMTP(ctx context.Context, opts *SMTPOptions) (c *smtp.Client, _ func(), err error) {
	addr := net.JoinHostPort(opts.SMTPHost, strconv.Itoa(opts.SMTPPort))
	tlsConfig := &tls.Config{ServerName: opts.SMTPHost, MinVersion: tls.VersionTLS12}

	dial := safehttp.NewDialer(!opts.RefusePrivateAddresses, smtpConnectTimeout)
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, &SMTPError{Step: SMTPStepConnect, Err: err}
	}

	// Closing the connection when ctx is done stops a stalled server from holding up a report or alert past its timeout.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	closeConn := func() {
		stop()
		_ = conn.Close()
	}
	defer func() {
		if err != nil {
			closeConn()
		}
	}()

	setTimeout := func(timeout time.Duration) error {
		deadline := time.Now().Add(timeout)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		return conn.SetDeadline(deadline)
	}
	err = setTimeout(smtpConnectTimeout)
	if err != nil {
		return nil, nil, &SMTPError{Step: SMTPStepConnect, Err: err}
	}

	smtpConn := conn
	if opts.TLSMode == TLSModeImplicit {
		tlsConn := tls.Client(conn, tlsConfig)
		err = tlsConn.HandshakeContext(ctx)
		if err != nil {
			return nil, nil, &SMTPError{Step: SMTPStepTLS, Err: err}
		}
		smtpConn = tlsConn
	}

	c, err = smtp.NewClient(smtpConn, opts.SMTPHost)
	if err != nil {
		return nil, nil, &SMTPError{Step: SMTPStepConnect, Err: err}
	}

	if opts.TLSMode != TLSModeImplicit && opts.TLSMode != TLSModeNone {
		if ok, _ := c.Extension("STARTTLS"); ok {
			err = c.StartTLS(tlsConfig)
			if err != nil {
				return nil, nil, &SMTPError{Step: SMTPStepTLS, Err: err}
			}
		} else if opts.TLSMode == TLSModeStartTLS {
			return nil, nil, &SMTPError{Step: SMTPStepTLS, Err: errors.New("the server doesn't support STARTTLS")}
		}
	}

	if opts.SMTPUsername != "" || opts.SMTPPassword != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return nil, nil, &SMTPError{Step: SMTPStepAuth, Err: errors.New("the server doesn't support authentication")}
		}
		err = c.Auth(smtp.PlainAuth("", opts.SMTPUsername, opts.SMTPPassword, opts.SMTPHost))
		if err != nil {
			return nil, nil, &SMTPError{Step: SMTPStepAuth, Err: err}
		}
	}

	err = setTimeout(smtpTimeout)
	if err != nil {
		return nil, nil, &SMTPError{Step: SMTPStepConnect, Err: err}
	}
	return c, closeConn, nil
}

// composeMessage builds the raw message for an email with an HTML body.
// Emails with attachments are sent as a multipart message with the HTML body as the first part.
func composeMessage(from, to mail.Address, subject, body string, attachments []Attachment) ([]byte, error) {
	header := "From: " + from.String() + "\r\n" +
		"To: " + to.String() + "\r\n" +
		"Subject: " + subject + "\r\n"

	if len(attachments) == 0 {
		return []byte(header +
			"Content-Type: text/html; charset=utf-8\r\n" +
			"\r\n" +
			body + "\r\n",
		), nil
	}

	buf := &bytes.Buffer{}
	w := multipart.NewWriter(buf)
	buf.WriteString(header)
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("Content-Type: " + mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": w.Boundary()}) + "\r\n")
	buf.WriteString("\r\n")

	// The body is quoted-printable encoded to keep its lines within the line length limit of SMTP.
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, err
	}
	qp := quotedprintable.NewWriter(part)
	if _, err := qp.Write([]byte(body)); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}

	for _, a := range attachments {
		contentType := a.ContentType
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		part, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {mime.FormatMediaType(contentType, map[string]string{"name": a.Filename})},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename})},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return nil, err
		}

		// Base64 encoded content must be split into lines of at most 76 characters (RFC 2045).
		data := make([]byte, base64.StdEncoding.EncodedLen(len(a.Data)))
		base64.StdEncoding.Encode(data, a.Data)
		for len(data) > 76 {
			if _, err := part.Write(data[:76]); err != nil {
				return nil, err
			}
			if _, err := part.Write([]byte("\r\n")); err != nil {
				return nil, err
			}
			data = data[76:]
		}
		if _, err := part.Write(data); err != nil {
			return nil, err
		}
	}

	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type consoleSender struct {
	logger    *zap.Logger
	fromEmail string
	fromName  string
}

func NewConsoleSender(logger *zap.Logger, fromEmail, fromName string) (Sender, error) {
	return &consoleSender{logger: logger, fromEmail: fromEmail, fromName: fromName}, nil
}

func (s *consoleSender) Send(toEmail, toName, subject, body string, attachments []Attachment) error {
	attachmentNames := make([]string, len(attachments))
	for i, a := range attachments {
		attachmentNames[i] = a.Filename
	}
	s.logger.Info("email sent",
		zap.String("from_email", s.fromEmail),
		zap.String("from_name", s.fromName),
		zap.String("to_email", toEmail),
		zap.String("to_name", toName),
		zap.String("subject", subject),
		zap.String("body", body),
		zap.Strings("attachments", attachmentNames),
	)
	return nil
}

type noopSender struct{}

func NewNoopSender() Sender {
	return &noopSender{}
}

func (s *noopSender) Send(toEmail, toName, subject, body string, attachments []Attachment) error {
	return nil
}

type TestSender struct {
	mu     sync.Mutex
	Emails []struct {
		ToEmail     string
		ToName      string
		Subject     string
		Body        string
		Attachments []Attachment
	}
}

func NewTestSender() Sender {
	return &TestSender{}
}

func (s *TestSender) Send(toEmail, toName, subject, body string, attachments []Attachment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Emails = append(s.Emails, struct {
		ToEmail     string
		ToName      string
		Subject     string
		Body        string
		Attachments []Attachment
	}{
		ToEmail:     toEmail,
		ToName:      toName,
		Subject:     subject,
		Body:        body,
		Attachments: attachments,
	})
	return nil
}
