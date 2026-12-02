package email

import (
	"bytes"
	"cmp"
	"fmt"
	"html"
	"html/template"
	"strings"
	"unicode/utf8"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// Limits of the copy in branded emails, in characters after rendering.
const (
	brandedSubjectMaxChars = 150
	brandedTitleMaxChars   = 120
	brandedButtonMaxChars  = 40
)

// Maximum display size of the logo in branded emails, in pixels.
const (
	brandedLogoMaxWidth  = 160
	brandedLogoMaxHeight = 48
)

// Template is a notification template resolved for one email: its brand, and its copy rendered for the recipient.
// Reports and alerts with a template are sent with the branded layouts instead of Rill's standard emails.
type Template struct {
	// FromName overrides the sender's display name.
	FromName string
	// ReplyTo is the address that replies go to.
	ReplyTo string

	// Logo is shown in the header, on HeaderColor. Without it, there's no header.
	Logo *Logo
	// Colors are hex colors; empty colors use the defaults in brand.go.
	PrimaryColor    string
	HeaderColor     string
	BackgroundColor string
	TextColor       string

	// Subject, Title and the button labels are plain text.
	// Empty values use Rill's standard subject, the report or alert name, and the standard labels.
	Subject        string
	Title          string
	OpenButton     string
	DownloadButton string
	// Body and Footer use the Markdown subset of RenderMarkdown. Empty values are left out.
	Body   string
	Footer string

	// ScheduledBy is the name of who created the report or alert, shown in the line under the footer.
	ScheduledBy string
}

// Logo is the logo in the header of branded emails.
type Logo struct {
	// URL is an https:// URL of the image. It's ignored if Image is set.
	URL string
	// Image is embedded in the email.
	Image *InlineImage
	// Alt is shown by email clients that block images.
	Alt string
	// Link is opened by clicking the logo.
	Link string
	// Width and Height are the image's size in pixels, or zero if unknown.
	Width  int
	Height int
}

// brandedLayout is the data that the branded report and alert layouts share.
type brandedLayout struct {
	BackgroundColor template.CSS
	HeaderColor     template.CSS
	TextColor       template.CSS
	PrimaryColor    template.CSS
	ButtonTextColor template.CSS
	Logo            template.HTML
	Title           string
	Body            template.HTML
	Footer          template.HTML
	BottomLine      template.HTML
}

type brandedReportData struct {
	brandedLayout
	Summary        template.HTML
	AttachmentNote string
	OpenLink       template.URL
	OpenLabel      string
	DownloadLink   template.URL
	DownloadLabel  string
}

type brandedAlertData struct {
	brandedLayout
	Reason       template.HTML
	FailColumns  []string
	FailRows     [][]string
	ErrorMessage string
	Notes        []string
	OpenLink     template.URL
	OpenLabel    string
}

// brandedEmail is a branded email being built: its layout, and the parts of its plain-text version.
type brandedEmail struct {
	tmpl         *Template
	layout       brandedLayout
	inlineImages []InlineImage
	bodyText     string
	footerText   string
	bottomText   string
}

// newBrandedEmail resolves the brand of t, and renders the title, body, footer and the line under the footer.
// kind is "report" or "alert".
func newBrandedEmail(t *Template, kind, defaultTitle, unsubscribeLink, editLink string) *brandedEmail {
	e := &brandedEmail{tmpl: t}
	primary := brandColor(t.PrimaryColor, DefaultPrimaryColor)
	e.layout.BackgroundColor = template.CSS(brandColor(t.BackgroundColor, DefaultBackgroundColor)) // #nosec G203 // Normalized hex color
	e.layout.HeaderColor = template.CSS(brandColor(t.HeaderColor, DefaultHeaderColor))             // #nosec G203 // Normalized hex color
	e.layout.TextColor = template.CSS(brandColor(t.TextColor, DefaultTextColor))                   // #nosec G203 // Normalized hex color
	e.layout.PrimaryColor = template.CSS(primary)                                                  // #nosec G203 // Normalized hex color
	e.layout.ButtonTextColor = template.CSS(ButtonTextColor(primary))                              // #nosec G203 // Normalized hex color

	if t.Logo != nil {
		e.layout.Logo, e.inlineImages = brandedLogo(t.Logo)
	}

	e.layout.Title = truncateChars(cmp.Or(strings.TrimSpace(t.Title), defaultTitle), brandedTitleMaxChars)
	e.layout.Body, e.bodyText = RenderMarkdown(t.Body, primary)
	e.layout.Footer, e.footerText = RenderMarkdown(t.Footer, string(e.layout.TextColor))

	var line, text strings.Builder
	var scheduled string
	if t.ScheduledBy != "" {
		verb := "scheduled this report"
		if kind == "alert" {
			verb = "set up this alert"
		}
		scheduled = fmt.Sprintf("%s %s for you.", t.ScheduledBy, verb)
	} else {
		scheduled = fmt.Sprintf("You're receiving this email because you're subscribed to this %s.", kind)
	}
	line.WriteString(html.EscapeString(scheduled))
	text.WriteString(scheduled)
	linkStyle := fmt.Sprintf("color:%s;text-decoration:underline;", e.layout.TextColor)
	if unsubscribeLink != "" {
		fmt.Fprintf(&line, ` <a href="%s" style="%s">Unsubscribe</a>`, html.EscapeString(unsubscribeLink), linkStyle)
		fmt.Fprintf(&text, "\nUnsubscribe: %s", unsubscribeLink)
	}
	if editLink != "" {
		fmt.Fprintf(&line, ` · <a href="%s" style="%s">Edit this %s</a>`, html.EscapeString(editLink), linkStyle, kind)
		fmt.Fprintf(&text, "\nEdit this %s: %s", kind, editLink)
	}
	e.layout.BottomLine = template.HTML(line.String()) // #nosec G203 // Built from escaped values
	e.bottomText = text.String()
	return e
}

// message renders the layout into a message, with a plain-text version built from the given content blocks and buttons.
func (e *brandedEmail) message(c *Client, layout string, data any, subject string, blocks []string, buttons [][2]string) (*Message, error) {
	buf := &bytes.Buffer{}
	err := c.templates.Lookup(layout).Execute(buf, data)
	if err != nil {
		return nil, fmt.Errorf("email template error: %w", err)
	}

	var text strings.Builder
	text.WriteString(e.layout.Title)
	for _, s := range append([]string{e.bodyText}, blocks...) {
		if s != "" {
			text.WriteString("\n\n" + s)
		}
	}
	for i, b := range buttons {
		if i == 0 {
			text.WriteString("\n")
		}
		fmt.Fprintf(&text, "\n%s: %s", b[0], b[1])
	}
	text.WriteString("\n\n--\n")
	if e.footerText != "" {
		text.WriteString(e.footerText + "\n\n")
	}
	text.WriteString(e.bottomText + "\n")

	// Mail relays such as SendGrid re-encode a UTF-8 body as iso-8859-1 when all of its characters fit in it, and Gmail clips such emails ("[Message clipped]").
	// A character outside iso-8859-1 keeps the HTML in UTF-8.
	// It's added after rendering because html/template strips the comments of the layout.
	htmlBody := strings.Replace(buf.String(), "</head>", "  <!-- Keeps this email in UTF-8 for mail relays: ✓ -->\n</head>", 1)

	return &Message{
		FromName:     e.tmpl.FromName,
		ReplyTo:      e.tmpl.ReplyTo,
		Subject:      truncateChars(cmp.Or(strings.TrimSpace(e.tmpl.Subject), subject), brandedSubjectMaxChars),
		HTML:         htmlBody,
		Text:         text.String(),
		InlineImages: e.inlineImages,
	}, nil
}

// sendBrandedReport sends a scheduled report with the branded report layout.
func (c *Client) sendBrandedReport(opts *ScheduledReport, data *scheduledReportData, subject string) error {
	e := newBrandedEmail(opts.Template, "report", opts.DisplayName, opts.UnsubscribeLink, opts.EditLink)
	d := &brandedReportData{
		brandedLayout: e.layout,
		Summary:       textHTML(opts.Summary),
		OpenLink:      data.OpenLink,
		DownloadLink:  data.DownloadLink,
	}
	// The template's body says that the file is attached (Rill's standard body does), since it's in the template's language.
	// Rill only adds a note when the file was too large to attach, which the copy can't tell.
	switch {
	case data.AttachmentTooLarge && opts.DownloadLink != "":
		d.AttachmentNote = fmt.Sprintf("The %s file is too large to attach to this email, but you can download it below.", opts.DownloadFormat)
	case data.AttachmentTooLarge:
		d.AttachmentNote = fmt.Sprintf("The %s file is too large to attach to this email. Try lowering the row limit of the report.", opts.DownloadFormat)
	}
	defaultOpen := "Open in browser"
	if opts.Summary != "" {
		defaultOpen = "View full analysis"
	}
	d.OpenLabel = truncateChars(cmp.Or(strings.TrimSpace(opts.Template.OpenButton), defaultOpen), brandedButtonMaxChars)
	d.DownloadLabel = truncateChars(cmp.Or(strings.TrimSpace(opts.Template.DownloadButton), fmt.Sprintf("Download %s file", opts.DownloadFormat)), brandedButtonMaxChars)

	var buttons [][2]string
	if opts.OpenLink != "" {
		buttons = append(buttons, [2]string{d.OpenLabel, opts.OpenLink})
	}
	if opts.DownloadLink != "" {
		buttons = append(buttons, [2]string{d.DownloadLabel, opts.DownloadLink})
	}
	msg, err := e.message(c, "branded_report.html", d, subject, []string{opts.Summary, d.AttachmentNote}, buttons)
	if err != nil {
		return err
	}
	msg.ToEmail = opts.ToEmail
	msg.ToName = opts.ToName
	if opts.Attachment != nil {
		msg.Attachments = []Attachment{*opts.Attachment}
	}
	return c.Sender.Send(msg)
}

// sendBrandedAlert sends an alert notification with the branded alert layout.
// openLink is the link of the open button, which is the alert's edit link for errors.
func (c *Client) sendBrandedAlert(opts *AlertStatus, subject, openLink string) error {
	e := newBrandedEmail(opts.Template, "alert", opts.DisplayName, opts.UnsubscribeLink, opts.EditLink)
	d := &brandedAlertData{
		brandedLayout: e.layout,
		OpenLink:      template.URL(openLink), // #nosec G203 // Link built by Rill
	}
	var blocks []string
	switch opts.Status {
	case runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL:
		switch {
		case opts.Reason != "":
			d.Reason = textHTML(opts.Reason)
			blocks = append(blocks, opts.Reason)
		case len(opts.FailRows) > 0:
			d.FailColumns = opts.FailColumns
			d.FailRows = opts.FailRows
			blocks = append(blocks, alertRowsText(opts.FailColumns, opts.FailRows))
		}
		if opts.FailRowsTruncated {
			d.Notes = append(d.Notes, "More rows matched your alert criteria.")
		}
		if opts.Attachment != nil {
			d.Notes = append(d.Notes, "The rows that matched your alert criteria are attached.")
		} else if opts.AttachmentTooLarge {
			d.Notes = append(d.Notes, "The rows that matched your alert criteria are too large to attach to this email.")
		}
	case runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR:
		d.ErrorMessage = opts.ExecutionError
		blocks = append(blocks, opts.ExecutionError)
	}
	blocks = append(blocks, d.Notes...)

	defaultOpen := "Open in browser"
	if opts.Reason != "" {
		defaultOpen = "View full analysis"
	}
	d.OpenLabel = truncateChars(cmp.Or(strings.TrimSpace(opts.Template.OpenButton), defaultOpen), brandedButtonMaxChars)
	var buttons [][2]string
	if openLink != "" {
		buttons = append(buttons, [2]string{d.OpenLabel, openLink})
	}

	msg, err := e.message(c, "branded_alert.html", d, subject, blocks, buttons)
	if err != nil {
		return err
	}
	msg.ToEmail = opts.ToEmail
	msg.ToName = opts.ToName
	if opts.Status == runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL && opts.Attachment != nil {
		msg.Attachments = []Attachment{*opts.Attachment}
	}
	return c.Sender.Send(msg)
}

// brandedLogo returns the HTML of the logo, and the inline image to embed in the email if it's a file.
func brandedLogo(l *Logo) (template.HTML, []InlineImage) {
	var src string
	var images []InlineImage
	switch {
	case l.Image != nil:
		src = "cid:" + l.Image.ContentID
		images = append(images, *l.Image)
	case l.URL != "":
		src = l.URL
	default:
		return "", nil
	}

	// Fit the logo in the maximum size, keeping its aspect ratio. If its size is unknown, only its height is set.
	width, height := 0, brandedLogoMaxHeight
	if l.Width > 0 && l.Height > 0 {
		scale := min(1, float64(brandedLogoMaxWidth)/float64(l.Width), float64(brandedLogoMaxHeight)/float64(l.Height))
		width = max(1, int(float64(l.Width)*scale))
		height = max(1, int(float64(l.Height)*scale))
	}
	var b strings.Builder
	if l.Link != "" {
		fmt.Fprintf(&b, `<a href="%s" style="text-decoration:none;">`, html.EscapeString(l.Link))
	}
	fmt.Fprintf(&b, `<img src="%s" alt="%s" height="%d" `, html.EscapeString(src), html.EscapeString(l.Alt), height)
	if width > 0 {
		fmt.Fprintf(&b, `width="%d" style="display:block;border:0;outline:none;height:%dpx;width:%dpx;" />`, width, height, width)
	} else {
		fmt.Fprintf(&b, `style="display:block;border:0;outline:none;height:%dpx;width:auto;max-width:%dpx;" />`, height, brandedLogoMaxWidth)
	}
	if l.Link != "" {
		b.WriteString("</a>")
	}
	return template.HTML(b.String()), images // #nosec G203 // Built from escaped values
}

// brandColor returns the normalized hex color c, or def if c is empty or invalid.
func brandColor(c, def string) string {
	if n, err := NormalizeHexColor(c); err == nil {
		return n
	}
	return def
}

// textHTML escapes plain text as HTML and keeps its line breaks.
func textHTML(s string) template.HTML {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n")
	return template.HTML(strings.ReplaceAll(html.EscapeString(s), "\n", "<br />")) // #nosec G203 // Escaped
}

// alertRowsText returns the rows that matched an alert's criteria as plain text, with one "column: value" line per cell.
func alertRowsText(columns []string, rows [][]string) string {
	var b strings.Builder
	for i, row := range rows {
		if i > 0 {
			b.WriteString("\n\n")
		}
		for j, v := range row {
			if j > 0 {
				b.WriteString("\n")
			}
			if j < len(columns) {
				b.WriteString(columns[j] + ": ")
			}
			b.WriteString(v)
		}
	}
	return b.String()
}

// truncateChars cuts s to at most n characters, ending it with "…" if it's cut.
func truncateChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:n-1])) + "…"
}
