package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

type mockSender struct {
	fromEmail   string
	fromName    string
	toEmail     string
	toName      string
	subject     string
	body        string
	attachments []Attachment
}

func (m *mockSender) Send(msg *Message) error {
	m.toEmail = msg.ToEmail
	m.toName = msg.ToName
	m.subject = msg.Subject
	m.body = msg.HTML
	m.attachments = msg.Attachments
	return nil
}

func TestCopyrightYear(t *testing.T) {
	mock := &mockSender{}
	client := New(mock)

	opts := &CallToAction{
		ToEmail:    uuid.New().String(),
		ToName:     uuid.New().String(),
		Subject:    uuid.New().String(),
		ButtonText: uuid.New().String(),
		ButtonLink: uuid.New().String(),
		ShowFooter: true,
	}
	err := client.SendCallToAction(opts)
	require.NoError(t, err)

	require.Equal(t, opts.ToEmail, mock.toEmail)
	require.Equal(t, opts.ToName, mock.toName)
	require.Equal(t, opts.Subject, mock.subject)
	require.Contains(t, mock.body, opts.ButtonText)
	require.Contains(t, mock.body, opts.ButtonLink)

	year := time.Now().Year()
	require.Contains(t, mock.body, fmt.Sprintf("© %d Rill Data, Inc", year))
}

func TestOrganizationInvite(t *testing.T) {
	mock := &mockSender{}
	client := New(mock)

	opts := &OrganizationInvite{
		ToEmail:       uuid.New().String(),
		ToName:        uuid.New().String(),
		AcceptURL:     "https://api.example.com",
		OrgName:       uuid.New().String(),
		RoleName:      uuid.New().String(),
		InvitedByName: uuid.New().String(),
	}
	err := client.SendOrganizationInvite(opts)
	require.NoError(t, err)

	require.Equal(t, opts.ToEmail, mock.toEmail)
	require.Equal(t, opts.ToName, mock.toName)
	require.NotEmpty(t, mock.subject)
	require.Contains(t, mock.body, opts.OrgName)
	require.Contains(t, mock.body, opts.RoleName)
	require.Contains(t, mock.body, opts.InvitedByName)
}

func TestAlertFail(t *testing.T) {
	mock := &mockSender{}
	client := New(mock)

	opts := &AlertStatus{
		ToEmail:       uuid.New().String(),
		ToName:        uuid.New().String(),
		DisplayName:   "Foobar",
		ExecutionTime: time.Date(2024, 01, 27, 0, 0, 0, 0, time.UTC),
		Status:        runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL,
		FailColumns:   []string{"hello", "pi"},
		FailRows:      [][]string{{"world", "3.14"}},
		OpenLink:      "https://example.com",
		EditLink:      "https://example.com",
	}
	err := client.SendAlertStatus(opts)
	require.NoError(t, err)

	require.Equal(t, opts.ToEmail, mock.toEmail)
	require.Equal(t, opts.ToName, mock.toName)
	require.NotEmpty(t, mock.subject)
	require.Contains(t, mock.body, opts.DisplayName)
	require.Contains(t, mock.body, opts.ExecutionTime.Format(time.RFC1123))
	require.Contains(t, mock.body, "The first row that matched your alert criteria is:")
	require.Contains(t, mock.body, "<b>hello</b>: world")
	require.Contains(t, mock.body, "<b>pi</b>: 3.14")
	require.NotContains(t, mock.body, "More rows matched")
	require.NotContains(t, mock.body, "are attached")
	require.NotContains(t, mock.body, "too large to attach")
	require.Empty(t, mock.attachments)

	// The export is attached
	opts.Attachment = &Attachment{Filename: "foobar.csv", ContentType: "text/csv", Data: []byte("a,b\n1,2\n")}
	err = client.SendAlertStatus(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "The rows that matched your alert criteria are attached.")
	require.Equal(t, []Attachment{*opts.Attachment}, mock.attachments)

	// The export was too large to attach
	opts.Attachment = nil
	opts.AttachmentTooLarge = true
	err = client.SendAlertStatus(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "too large to attach to this email")
	require.Empty(t, mock.attachments)

	// Several rows are listed in a table
	opts.AttachmentTooLarge = false
	opts.FailColumns = []string{"country", "orders"}
	opts.FailRows = [][]string{{"US", "12.3k"}, {"<b>CA</b>", "4.5k"}}
	err = client.SendAlertStatus(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "The rows that matched your alert criteria are:")
	require.Contains(t, mock.body, ">country</th>")
	require.Contains(t, mock.body, ">orders</th>")
	require.Contains(t, mock.body, ">US</td>")
	require.Contains(t, mock.body, ">12.3k</td>")
	require.Contains(t, mock.body, ">&lt;b&gt;CA&lt;/b&gt;</td>")
	require.NotContains(t, mock.body, "More rows matched")

	// More rows matched than are listed
	opts.FailRowsTruncated = true
	err = client.SendAlertStatus(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "The first 2 rows that matched your alert criteria are:")
	require.Contains(t, mock.body, "More rows matched your alert criteria.")

	// An AI alert shows the analysis's reason instead of rows, and links to the analysis
	opts.FailColumns, opts.FailRows, opts.FailRowsTruncated = nil, nil, false
	opts.Reason = "Revenue fell 40% against the previous four weeks."
	err = client.SendAlertStatus(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "The AI analysis found that the condition holds:")
	require.Contains(t, mock.body, opts.Reason)
	require.Contains(t, mock.body, "View full analysis")
	require.NotContains(t, mock.body, "matched your alert criteria")
}

func TestAlertRecover(t *testing.T) {
	mock := &mockSender{}
	client := New(mock)

	opts := &AlertStatus{
		ToEmail:       uuid.New().String(),
		ToName:        uuid.New().String(),
		DisplayName:   "Foobar",
		ExecutionTime: time.Date(2024, 01, 27, 0, 0, 0, 0, time.UTC),
		Status:        runtimev1.AssertionStatus_ASSERTION_STATUS_PASS,
		IsRecover:     true,
		OpenLink:      "https://example.com",
		EditLink:      "https://example.com",
	}
	err := client.SendAlertStatus(opts)
	require.NoError(t, err)

	require.Equal(t, opts.ToEmail, mock.toEmail)
	require.Equal(t, opts.ToName, mock.toName)
	require.NotEmpty(t, mock.subject)
	require.Contains(t, mock.body, opts.DisplayName)
	require.Contains(t, mock.body, opts.ExecutionTime.Format(time.RFC1123))
	require.Contains(t, mock.body, "recovered")
}

func TestAlertError(t *testing.T) {
	mock := &mockSender{}
	client := New(mock)

	opts := &AlertStatus{
		ToEmail:        uuid.New().String(),
		ToName:         uuid.New().String(),
		DisplayName:    "Foobar",
		ExecutionTime:  time.Date(2024, 01, 27, 0, 0, 0, 0, time.UTC),
		Status:         runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR,
		ExecutionError: "hello error",
		OpenLink:       "https://example.com",
		EditLink:       "https://example.com",
	}
	err := client.SendAlertStatus(opts)
	require.NoError(t, err)

	require.Equal(t, opts.ToEmail, mock.toEmail)
	require.Equal(t, opts.ToName, mock.toName)
	require.NotEmpty(t, mock.subject)
	require.Contains(t, mock.body, opts.DisplayName)
	require.Contains(t, mock.body, opts.ExecutionTime.Format(time.RFC1123))
	require.Contains(t, mock.body, "hello error")
}

func TestScheduledReport(t *testing.T) {
	mock := &mockSender{}
	client := New(mock)

	opts := &ScheduledReport{
		ToEmail:        uuid.New().String(),
		ToName:         uuid.New().String(),
		DisplayName:    "Foobar",
		ReportTime:     time.Date(2024, 01, 27, 0, 0, 0, 0, time.UTC),
		DownloadFormat: "CSV",
		OpenLink:       "https://example.com/open",
		DownloadLink:   "https://example.com/download",
	}
	err := client.SendScheduledReport(opts)
	require.NoError(t, err)
	require.Equal(t, opts.ToEmail, mock.toEmail)
	require.Contains(t, mock.body, opts.DisplayName)
	require.Contains(t, mock.body, opts.DownloadLink)
	require.NotContains(t, mock.body, "file is attached")
	require.NotContains(t, mock.body, "too large to attach")
	require.Empty(t, mock.attachments)

	// The export is attached
	opts.Attachment = &Attachment{Filename: "foobar.csv", ContentType: "text/csv", Data: []byte("a,b\n1,2\n")}
	err = client.SendScheduledReport(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "The CSV file is attached.")
	require.Contains(t, mock.body, opts.DownloadLink)
	require.Equal(t, []Attachment{*opts.Attachment}, mock.attachments)

	// The export was too large to attach
	opts.Attachment = nil
	opts.AttachmentTooLarge = true
	err = client.SendScheduledReport(opts)
	require.NoError(t, err)
	require.Contains(t, mock.body, "The CSV file is too large to attach to this email")
	require.Contains(t, mock.body, opts.DownloadLink)
	require.Empty(t, mock.attachments)
}

func TestComposeMessage(t *testing.T) {
	from := mail.Address{Name: "Rill", Address: "noreply@example.com"}
	// A long line with non-ASCII characters, which must be encoded to keep lines within the SMTP line length limit
	html := `<html><body><img src="cid:logo">` + strings.Repeat("Rapport généré ", 100) + "</body></html>"
	text := strings.Repeat("Rapport généré ", 100)
	logo := InlineImage{ContentID: "logo", Filename: "logo.png", ContentType: "image/png", Data: []byte("\x89PNG fake image data")}
	attachment := Attachment{Filename: "rapport_généré.csv", ContentType: "text/csv", Data: make([]byte, 1000)}
	for i := range attachment.Data {
		attachment.Data[i] = byte(i)
	}

	// part is the expected structure of a MIME part: a leaf's media type and decoded data, or a container's media type and parts.
	type part struct {
		mediaType   string
		data        string
		filename    string
		contentID   string
		disposition string
		parts       []part
	}
	htmlPart := part{mediaType: "text/html", data: html}
	textPart := part{mediaType: "text/plain", data: text}
	logoPart := part{mediaType: "image/png", data: string(logo.Data), filename: "logo.png", contentID: "<logo>", disposition: "inline"}
	attachmentPart := part{mediaType: "text/csv", data: string(attachment.Data), filename: attachment.Filename, disposition: "attachment"}

	cases := []struct {
		name string
		msg  *Message
		want part
	}{
		{
			name: "html",
			msg:  &Message{HTML: html},
			want: htmlPart,
		},
		{
			name: "html and text",
			msg:  &Message{HTML: html, Text: text},
			want: part{mediaType: "multipart/alternative", parts: []part{textPart, htmlPart}},
		},
		{
			name: "inline image",
			msg:  &Message{HTML: html, InlineImages: []InlineImage{logo}},
			want: part{mediaType: "multipart/related", parts: []part{htmlPart, logoPart}},
		},
		{
			name: "attachment",
			msg:  &Message{HTML: html, Attachments: []Attachment{attachment}},
			want: part{mediaType: "multipart/mixed", parts: []part{htmlPart, attachmentPart}},
		},
		{
			name: "everything",
			msg:  &Message{HTML: html, Text: text, InlineImages: []InlineImage{logo}, Attachments: []Attachment{attachment}},
			want: part{mediaType: "multipart/mixed", parts: []part{
				{mediaType: "multipart/alternative", parts: []part{
					textPart,
					{mediaType: "multipart/related", parts: []part{htmlPart, logoPart}},
				}},
				attachmentPart,
			}},
		},
	}

	// readPart reads a MIME part with the given header and body into the part structure.
	var readPart func(header textproto.MIMEHeader, body io.Reader) part
	readPart = func(header textproto.MIMEHeader, body io.Reader) part {
		mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
		require.NoError(t, err)
		got := part{mediaType: mediaType, contentID: header.Get("Content-Id")}
		if d := header.Get("Content-Disposition"); d != "" {
			disposition, dparams, err := mime.ParseMediaType(d)
			require.NoError(t, err)
			got.disposition = disposition
			got.filename = dparams["filename"]
		}
		if strings.HasPrefix(mediaType, "multipart/") {
			r := multipart.NewReader(body, params["boundary"])
			for {
				p, err := r.NextRawPart()
				if errors.Is(err, io.EOF) {
					break
				}
				require.NoError(t, err)
				got.parts = append(got.parts, readPart(p.Header, p))
			}
			return got
		}
		switch header.Get("Content-Transfer-Encoding") {
		case "quoted-printable":
			body = quotedprintable.NewReader(body)
		case "base64":
			body = base64.NewDecoder(base64.StdEncoding, body)
		default:
			t.Fatalf("unexpected Content-Transfer-Encoding %q", header.Get("Content-Transfer-Encoding"))
		}
		data, err := io.ReadAll(body)
		require.NoError(t, err)
		got.data = strings.ReplaceAll(string(data), "\r\n", "\n")
		return got
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.msg.ToEmail = "jane@example.com"
			tc.msg.ToName = "Jane"
			tc.msg.Subject = "Foobar"
			raw, err := composeMessage(from, tc.msg)
			require.NoError(t, err)
			for _, line := range strings.Split(string(raw), "\r\n") {
				require.LessOrEqual(t, len(line), 998)
			}

			parsed, err := mail.ReadMessage(bytes.NewReader(raw))
			require.NoError(t, err)
			require.Equal(t, `"Rill" <noreply@example.com>`, parsed.Header.Get("From"))
			require.Equal(t, `"Jane" <jane@example.com>`, parsed.Header.Get("To"))
			require.Equal(t, "Foobar", parsed.Header.Get("Subject"))
			require.Equal(t, "1.0", parsed.Header.Get("MIME-Version"))
			require.Empty(t, parsed.Header.Get("Reply-To"))
			require.Equal(t, tc.want, readPart(textproto.MIMEHeader(parsed.Header), parsed.Body))
		})
	}

	// The sender name and reply-to address are set per message, and the subject is encoded
	raw, err := composeMessage(mail.Address{Name: "Acme Analytics", Address: "noreply@example.com"}, &Message{
		ToEmail: "jane@example.com",
		ReplyTo: "Acme Support <support@acme.com>",
		Subject: "Rapport généré · 1 December\r\nBcc: evil@example.com",
		HTML:    html,
	})
	require.NoError(t, err)
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, `"Acme Analytics" <noreply@example.com>`, parsed.Header.Get("From"))
	replyTo, err := mail.ParseAddress(parsed.Header.Get("Reply-To"))
	require.NoError(t, err)
	require.Equal(t, &mail.Address{Name: "Acme Support", Address: "support@acme.com"}, replyTo)
	require.Empty(t, parsed.Header.Get("Bcc"))
	subject, err := (&mime.WordDecoder{}).DecodeHeader(parsed.Header.Get("Subject"))
	require.NoError(t, err)
	require.Equal(t, "Rapport généré · 1 December\r\nBcc: evil@example.com", subject)
}

func TestSMTPSenderConnection(t *testing.T) {
	// A server that accepts connections but never answers, like a stalled SMTP server.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	go func() {
		var conns []net.Conn
		defer func() {
			for _, c := range conns {
				c.Close()
			}
		}()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns = append(conns, conn)
		}
	}()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	portNum, err := strconv.Atoi(port)
	require.NoError(t, err)
	opts := &SMTPOptions{SMTPHost: host, SMTPPort: portNum, TLSMode: TLSModeNone, FromEmail: "reports@example.com"}

	t.Run("stops when the context is done", func(t *testing.T) {
		sender, err := NewSMTPSender(opts)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		err = New(NewNoopSender()).WithSender(ctx, sender).SendInformational(&Informational{ToEmail: "jane@example.com", Subject: "Test"})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("refuses private addresses", func(t *testing.T) {
		refusing := *opts
		refusing.RefusePrivateAddresses = true
		var smtpErr *SMTPError
		require.ErrorAs(t, PingSMTP(t.Context(), &refusing), &smtpErr)
		require.Equal(t, SMTPStepConnect, smtpErr.Step)
		require.ErrorContains(t, smtpErr, "resolves to a private address")
	})
}
