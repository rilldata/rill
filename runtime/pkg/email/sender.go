package email

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"sync"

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
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	FromEmail    string
	FromName     string
	BCC          string
}

type smtpSender struct {
	opts *SMTPOptions
}

func NewSMTPSender(opts *SMTPOptions) (Sender, error) {
	if opts.SMTPPassword == "" {
		return nil, fmt.Errorf("SMTP server password is required")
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

	return &smtpSender{opts: opts}, nil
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

	// Connect to the SMTP server
	auth := smtp.PlainAuth("", s.opts.SMTPUsername, s.opts.SMTPPassword, s.opts.SMTPHost)
	err = smtp.SendMail(s.opts.SMTPHost+":"+strconv.Itoa(s.opts.SMTPPort), auth, from.Address, recipients, message)
	if err != nil {
		return err
	}

	return nil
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
