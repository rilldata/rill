package email

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"go.uber.org/zap"
)

type Sender interface {
	Send(msg *Message) error
}

// Message is an email to send.
type Message struct {
	ToEmail string
	ToName  string
	// FromName overrides the sender's display name; the sender's address is unchanged.
	FromName string
	// ReplyTo is the address that replies go to. If empty, replies go to the sender.
	ReplyTo string
	Subject string
	// HTML is the body of the email.
	HTML string
	// Text is an optional plain-text version of the body for email clients that don't show HTML.
	Text string
	// InlineImages are images that HTML references with "cid:<ContentID>" URLs.
	InlineImages []InlineImage
	Attachments  []Attachment
}

// Attachment is a file attached to an email.
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// InlineImage is an image embedded in an email, which its HTML body references with a "cid:<ContentID>" URL.
type InlineImage struct {
	ContentID   string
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

func (s *smtpSender) Send(msg *Message) error {
	// Compose the email message
	from := mail.Address{Name: cmp.Or(msg.FromName, s.opts.FromName), Address: s.opts.FromEmail}
	message, err := composeMessage(from, msg)
	if err != nil {
		return err
	}

	// Build recipients list
	recipients := []string{msg.ToEmail}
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

// composeMessage builds the raw message for an email.
// The body is nested in MIME parts as needed: multipart/related holds the HTML and its inline images,
// multipart/alternative offers the plain text and the HTML,
// and multipart/mixed adds attachments after the body.
func composeMessage(from mail.Address, msg *Message) ([]byte, error) {
	to := mail.Address{Name: msg.ToName, Address: msg.ToEmail}
	buf := &bytes.Buffer{}
	buf.WriteString("From: " + from.String() + "\r\n")
	buf.WriteString("To: " + to.String() + "\r\n")
	if msg.ReplyTo != "" {
		// The address can have a display name, such as "Support <support@example.com>".
		replyTo, err := mail.ParseAddress(msg.ReplyTo)
		if err != nil {
			return nil, fmt.Errorf("invalid reply-to address: %w", err)
		}
		buf.WriteString("Reply-To: " + replyTo.String() + "\r\n")
	}
	// Q-encoding keeps non-ASCII characters valid and line breaks out of the header.
	buf.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", msg.Subject) + "\r\n")
	buf.WriteString("MIME-Version: 1.0\r\n")

	body := &mimePart{contentType: "text/html; charset=utf-8", text: true, data: []byte(msg.HTML)}
	if len(msg.InlineImages) > 0 {
		related := &mimePart{contentType: "multipart/related", parts: []*mimePart{body}}
		for _, img := range msg.InlineImages {
			related.parts = append(related.parts, &mimePart{
				contentType: mime.FormatMediaType(cmp.Or(img.ContentType, "application/octet-stream"), map[string]string{"name": img.Filename}),
				extraHeader: textproto.MIMEHeader{
					"Content-Id":          {"<" + img.ContentID + ">"},
					"Content-Disposition": {mime.FormatMediaType("inline", map[string]string{"filename": img.Filename})},
				},
				data: img.Data,
			})
		}
		body = related
	}
	if msg.Text != "" {
		text := &mimePart{contentType: "text/plain; charset=utf-8", text: true, data: []byte(msg.Text)}
		body = &mimePart{contentType: "multipart/alternative", parts: []*mimePart{text, body}}
	}
	if len(msg.Attachments) > 0 {
		mixed := &mimePart{contentType: "multipart/mixed", parts: []*mimePart{body}}
		for _, a := range msg.Attachments {
			mixed.parts = append(mixed.parts, &mimePart{
				contentType: mime.FormatMediaType(cmp.Or(a.ContentType, "application/octet-stream"), map[string]string{"name": a.Filename}),
				extraHeader: textproto.MIMEHeader{
					"Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename})},
				},
				data: a.Data,
			})
		}
		body = mixed
	}

	boundary := newBoundary()
	header := body.header(boundary)
	for _, k := range slices.Sorted(maps.Keys(header)) {
		for _, v := range header[k] {
			buf.WriteString(k + ": " + v + "\r\n")
		}
	}
	buf.WriteString("\r\n")
	if err := body.writeBody(buf, boundary); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// mimePart is a part of a MIME message: either a leaf with data, or a multipart container of other parts.
type mimePart struct {
	contentType string               // Full content type for leaves, such as "text/html; charset=utf-8"; media type for containers, such as "multipart/mixed"
	extraHeader textproto.MIMEHeader // Headers besides Content-Type and Content-Transfer-Encoding
	text        bool                 // Leaves only: whether data is text, which is quoted-printable encoded; other data is base64 encoded
	data        []byte
	parts       []*mimePart
}

// header returns the part's MIME headers. For a container, boundary is the boundary between its parts.
func (p *mimePart) header(boundary string) textproto.MIMEHeader {
	h := textproto.MIMEHeader{}
	maps.Copy(h, p.extraHeader)
	switch {
	case len(p.parts) > 0:
		h.Set("Content-Type", mime.FormatMediaType(p.contentType, map[string]string{"boundary": boundary}))
	case p.text:
		h.Set("Content-Type", p.contentType)
		h.Set("Content-Transfer-Encoding", "quoted-printable")
	default:
		h.Set("Content-Type", p.contentType)
		h.Set("Content-Transfer-Encoding", "base64")
	}
	return h
}

// writeBody writes the part's encoded data, or its nested parts separated by boundary.
// Text is quoted-printable encoded and other data is base64 encoded, which keeps lines within the line length limit of SMTP.
func (p *mimePart) writeBody(w io.Writer, boundary string) error {
	if len(p.parts) > 0 {
		mw := multipart.NewWriter(w)
		if err := mw.SetBoundary(boundary); err != nil {
			return err
		}
		for _, child := range p.parts {
			childBoundary := newBoundary()
			cw, err := mw.CreatePart(child.header(childBoundary))
			if err != nil {
				return err
			}
			if err := child.writeBody(cw, childBoundary); err != nil {
				return err
			}
		}
		return mw.Close()
	}

	if p.text {
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write(p.data); err != nil {
			return err
		}
		return qp.Close()
	}

	// Base64 encoded content must be split into lines of at most 76 characters (RFC 2045).
	data := make([]byte, base64.StdEncoding.EncodedLen(len(p.data)))
	base64.StdEncoding.Encode(data, p.data)
	for len(data) > 76 {
		if _, err := w.Write(data[:76]); err != nil {
			return err
		}
		if _, err := w.Write([]byte("\r\n")); err != nil {
			return err
		}
		data = data[76:]
	}
	_, err := w.Write(data)
	return err
}

// newBoundary returns a random boundary for a multipart container.
func newBoundary() string {
	return multipart.NewWriter(io.Discard).Boundary()
}

type consoleSender struct {
	logger    *zap.Logger
	fromEmail string
	fromName  string
}

func NewConsoleSender(logger *zap.Logger, fromEmail, fromName string) (Sender, error) {
	return &consoleSender{logger: logger, fromEmail: fromEmail, fromName: fromName}, nil
}

func (s *consoleSender) Send(msg *Message) error {
	attachmentNames := make([]string, len(msg.Attachments))
	for i, a := range msg.Attachments {
		attachmentNames[i] = a.Filename
	}
	s.logger.Info("email sent",
		zap.String("from_email", s.fromEmail),
		zap.String("from_name", cmp.Or(msg.FromName, s.fromName)),
		zap.String("reply_to", msg.ReplyTo),
		zap.String("to_email", msg.ToEmail),
		zap.String("to_name", msg.ToName),
		zap.String("subject", msg.Subject),
		zap.String("body", msg.HTML),
		zap.Strings("attachments", attachmentNames),
	)
	return nil
}

type noopSender struct{}

func NewNoopSender() Sender {
	return &noopSender{}
}

func (s *noopSender) Send(msg *Message) error {
	return nil
}

// TestSender records the emails it's asked to send.
type TestSender struct {
	mu     sync.Mutex
	Emails []TestEmail
}

// TestEmail is an email recorded by TestSender.
type TestEmail struct {
	ToEmail      string
	ToName       string
	FromName     string
	ReplyTo      string
	Subject      string
	Body         string // The HTML body
	Text         string
	InlineImages []InlineImage
	Attachments  []Attachment
}

func NewTestSender() Sender {
	return &TestSender{}
}

func (s *TestSender) Send(msg *Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Emails = append(s.Emails, TestEmail{
		ToEmail:      msg.ToEmail,
		ToName:       msg.ToName,
		FromName:     msg.FromName,
		ReplyTo:      msg.ReplyTo,
		Subject:      msg.Subject,
		Body:         msg.HTML,
		Text:         msg.Text,
		InlineImages: msg.InlineImages,
		Attachments:  msg.Attachments,
	})
	return nil
}
