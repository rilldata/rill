package runtime

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/email"

	_ "image/gif"  // Registers the GIF decoder for image.DecodeConfig
	_ "image/jpeg" // Registers the JPEG decoder for image.DecodeConfig
	_ "image/png"  // Registers the PNG decoder for image.DecodeConfig
)

// NotificationLogoMaxBytes is the largest logo file a notification template can embed in emails.
const NotificationLogoMaxBytes = 200 * 1024

// NotificationLogo is a logo loaded from a project file for embedding in notification emails.
type NotificationLogo struct {
	Path        string
	ContentType string // "image/png", "image/jpeg" or "image/gif"
	Data        []byte
	Width       int
	Height      int
}

// ErrNotificationLogoNotFound is returned by LoadNotificationLogo when the logo file doesn't exist.
var ErrNotificationLogoNotFound = errors.New("logo file not found")

// LoadNotificationLogo loads and checks the logo of a notification template from a project file.
// Logos must be PNG, JPG or GIF files of at most NotificationLogoMaxBytes, since email clients don't show other formats reliably.
// It must not be called for logos that are https:// URLs.
func (r *Runtime) LoadNotificationLogo(ctx context.Context, instanceID, logo string) (*NotificationLogo, error) {
	repo, release, err := r.Repo(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	defer release()

	p := path.Clean("/" + strings.ReplaceAll(logo, `\`, "/"))
	data, err := repo.Get(ctx, p)
	if err != nil {
		if errors.Is(err, drivers.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNotificationLogoNotFound
		}
		return nil, err
	}

	if len(data) > NotificationLogoMaxBytes {
		return nil, fmt.Errorf("the logo is %d KB; logos can be at most %d KB", len(data)/1024, NotificationLogoMaxBytes/1024)
	}

	contentType := http.DetectContentType([]byte(data))
	switch contentType {
	case "image/png", "image/jpeg", "image/gif":
	default:
		return nil, errors.New("logos must be PNG, JPG or GIF files: Gmail and Outlook don't show SVG images")
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader([]byte(data)))
	if err != nil {
		return nil, fmt.Errorf("failed to read the logo image: %w", err)
	}

	return &NotificationLogo{
		Path:        p,
		ContentType: contentType,
		Data:        []byte(data),
		Width:       cfg.Width,
		Height:      cfg.Height,
	}, nil
}

// NotificationRenderer renders the emails of a notification template.
// It loads the template's logo once, so it can render the emails of many recipients.
type NotificationRenderer struct {
	spec *runtimev1.NotificationTemplateSpec
	logo *email.Logo
}

// NewNotificationRenderer prepares the valid spec of a notification template for rendering emails.
// If the logo can't be loaded, the emails have no logo and the returned warnings say why.
func (r *Runtime) NewNotificationRenderer(ctx context.Context, instanceID string, spec *runtimev1.NotificationTemplateSpec) (*NotificationRenderer, []string, error) {
	n := &NotificationRenderer{spec: spec}
	brand := spec.Brand
	if brand == nil || brand.Logo == "" {
		return n, nil, nil
	}

	n.logo = &email.Logo{Alt: brand.LogoAlt, Link: brand.LogoLink}
	if strings.HasPrefix(brand.Logo, "https://") {
		n.logo.URL = brand.Logo
		return n, nil, nil
	}
	logo, err := r.LoadNotificationLogo(ctx, instanceID, brand.Logo)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		n.logo = nil
		return n, []string{fmt.Sprintf("The emails were sent without the logo %q: %v", brand.Logo, err)}, nil
	}
	n.logo.Image = &email.InlineImage{ContentID: "logo", Filename: path.Base(logo.Path), ContentType: logo.ContentType, Data: logo.Data}
	n.logo.Width = logo.Width
	n.logo.Height = logo.Height
	return n, nil, nil
}

// EmailTemplate renders the template's copy for one email and returns it with the template's brand and sender.
// Copy that the template leaves out uses Rill's standard copy (see parser.DefaultNotificationCopy).
func (n *NotificationRenderer) EmailTemplate(data *parser.NotificationCopyData) (*email.Template, error) {
	tmplCopy := n.spec.Report
	if data.Kind == parser.NotificationKindAlert {
		tmplCopy = n.spec.Alert
	}
	if tmplCopy == nil {
		tmplCopy = &runtimev1.NotificationTemplateCopy{}
	}
	defaults := parser.DefaultNotificationCopy(data.Kind)

	var errs []error
	resolve := func(key, tmpl, def string, markdown bool) string {
		res, err := parser.ResolveNotificationCopy(cmp.Or(tmpl, def), data, markdown)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
		}
		return res
	}
	kind := string(data.Kind)
	t := &email.Template{
		Logo:           n.logo,
		Subject:        resolve(kind+".subject", tmplCopy.Subject, defaults.Subject, false),
		Title:          resolve(kind+".title", tmplCopy.Title, defaults.Title, false),
		Body:           resolve(kind+".body", tmplCopy.Body, defaults.Body, true),
		OpenButton:     resolve(kind+".buttons.open", tmplCopy.OpenButton, defaults.OpenButton, false),
		DownloadButton: resolve(kind+".buttons.download", tmplCopy.DownloadButton, defaults.DownloadButton, false),
		ScheduledBy:    data.OwnerName,
	}
	if brand := n.spec.Brand; brand != nil {
		t.PrimaryColor = brand.PrimaryColor
		t.HeaderColor = brand.HeaderColor
		t.BackgroundColor = brand.BackgroundColor
		t.TextColor = brand.TextColor
		if brand.Footer != "" {
			t.Footer = resolve("brand.footer", brand.Footer, "", true)
		}
	}
	if sender := n.spec.Sender; sender != nil {
		t.FromName = sender.FromName
		t.ReplyTo = sender.ReplyTo
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return t, nil
}

// RenderNotificationOptions are the values that RenderNotification renders an email with.
type RenderNotificationOptions struct {
	Spec           *runtimev1.NotificationTemplateSpec // Valid spec of the template; nil renders Rill's standard email
	Sample         *runtimev1.NotificationSample       // Values left empty use sample values
	RecipientEmail string                              // Defaults to a sample address
}

// RenderNotification renders a report or alert email with sample values, for previews and test emails.
// It returns the email and warnings about rendering it, such as a logo that failed to load.
// If the template's copy fails to render, the email uses Rill's standard design and a warning says why,
// as it does for the notifications of reports and alerts.
func (r *Runtime) RenderNotification(ctx context.Context, instanceID string, opts *RenderNotificationOptions) (*email.Message, []string, error) {
	inst, err := r.Instance(ctx, instanceID)
	if err != nil {
		return nil, nil, err
	}
	loc := time.UTC
	if tz := opts.Sample.TimeZone; tz != "" {
		loc, err = time.LoadLocation(tz)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid time zone %q: %w", tz, err)
		}
	}
	now := time.Now().In(loc)

	// The samples are, in order: a report, and an alert that triggered, recovered and failed.
	samples := NotificationSampleCopyData(inst.ProjectDisplayName, now)
	var data *parser.NotificationCopyData
	switch opts.Sample.Kind {
	case runtimev1.NotificationKind_NOTIFICATION_KIND_REPORT:
		data = samples[0]
	case runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_TRIGGERED:
		data = samples[1]
	case runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_RECOVERED:
		data = samples[2]
	case runtimev1.NotificationKind_NOTIFICATION_KIND_ALERT_ERROR:
		data = samples[3]
	default:
		return nil, nil, fmt.Errorf("unknown notification kind %q", opts.Sample.Kind)
	}
	data.RunTime = now
	data.DashboardName = cmp.Or(opts.Sample.DashboardName, data.DashboardName)
	if opts.RecipientEmail != "" {
		data.RecipientEmail = opts.RecipientEmail
	}

	// Renders the template's copy, or returns nil for Rill's standard email.
	var warnings []string
	renderTemplate := func() (*email.Template, error) {
		if opts.Spec == nil {
			return nil, nil
		}
		renderer, logoWarnings, err := r.NewNotificationRenderer(ctx, instanceID, opts.Spec)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, logoWarnings...)
		t, err := renderer.EmailTemplate(data)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("The copy failed to render, so recipients get Rill's standard email: %v", err))
			return nil, nil
		}
		return t, nil
	}

	// The links of sample emails open the project.
	link := cmp.Or(inst.FrontendURL, "https://example.com")

	if data.Kind == parser.NotificationKindReport {
		format := "CSV"
		switch opts.Sample.ExportFormat {
		case runtimev1.ExportFormat_EXPORT_FORMAT_XLSX:
			format = "Excel"
		case runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET:
			format = "Parquet"
		case runtimev1.ExportFormat_EXPORT_FORMAT_PDF:
			format = "PDF"
		}
		data.Report.Name = cmp.Or(opts.Sample.DisplayName, data.Report.Name)
		data.Report.Format = format
		switch {
		case opts.Sample.Ai:
			data.Report.Type = "ai"
			data.Report.Format = ""
		case format == "PDF":
			data.Report.Type = "pdf"
		}

		rep := &email.ScheduledReport{
			ToEmail:         data.RecipientEmail,
			ToName:          data.RecipientName,
			DisplayName:     data.Report.Name,
			ReportTime:      now,
			OpenLink:        link,
			EditLink:        link,
			UnsubscribeLink: link,
		}
		if opts.Sample.Ai {
			rep.Summary = "Spend rose 12% week over week, led by the Spring sale campaign."
		} else {
			rep.DownloadFormat = format
			rep.DownloadLink = link
			if opts.Sample.Attached {
				data.Report.Attached = true
				rep.Attachment = &email.Attachment{Filename: "sample"}
			}
		}
		rep.Template, err = renderTemplate()
		if err != nil {
			return nil, nil, err
		}
		msg, err := r.Email.RenderScheduledReport(rep)
		if err != nil {
			return nil, nil, err
		}
		// The email says that the file is attached, as the report's emails will, but has no sample file.
		msg.Attachments = nil
		return msg, warnings, nil
	}

	data.Alert.Name = cmp.Or(opts.Sample.DisplayName, data.Alert.Name)
	data.Alert.AI = opts.Sample.Ai
	alert := &email.AlertStatus{
		ToEmail:         data.RecipientEmail,
		ToName:          data.RecipientName,
		DisplayName:     data.Alert.Name,
		ExecutionTime:   now,
		OpenLink:        link,
		EditLink:        link,
		UnsubscribeLink: link,
	}
	switch {
	case data.Alert.Triggered:
		alert.Status = runtimev1.AssertionStatus_ASSERTION_STATUS_FAIL
		if opts.Sample.Ai {
			alert.Reason = "Spend rose 32% above the daily budget, driven by the Spring sale campaign."
		} else {
			alert.FailColumns = []string{"Campaign", "Spend"}
			alert.FailRows = [][]string{{"Spring sale", "$12,340"}, {"Holiday promo", "$9,870"}}
		}
	case data.Alert.Recovered:
		alert.Status = runtimev1.AssertionStatus_ASSERTION_STATUS_PASS
		alert.IsRecover = true
	default:
		alert.Status = runtimev1.AssertionStatus_ASSERTION_STATUS_ERROR
		alert.ExecutionError = "Sample error: the alert's query timed out."
	}
	alert.Template, err = renderTemplate()
	if err != nil {
		return nil, nil, err
	}
	msg, err := r.Email.RenderAlertStatus(alert)
	if err != nil {
		return nil, nil, err
	}
	return msg, warnings, nil
}

// NotificationSampleCopyData returns sample values for the variables of notification copy.
// It returns one set of values for each notification a template renders: a report, and an alert that triggered, recovered or failed.
// The run time is now, in UTC.
// The names of the recipient and owner are empty, as they are in the notifications of reports and alerts,
// so previews show what recipients get.
func NotificationSampleCopyData(projectName string, now time.Time) []*parser.NotificationCopyData {
	if projectName == "" {
		projectName = "My project"
	}
	common := parser.NotificationCopyData{
		DashboardName:  "Campaign performance",
		RunTime:        now.UTC(),
		Channel:        "email",
		RecipientEmail: "jane@example.com",
		ProjectName:    projectName,
	}

	report := common
	report.Kind = parser.NotificationKindReport
	report.Report = parser.NotificationCopyReport{Name: "Weekly campaign spend", Type: "export", Format: "CSV"}

	triggered := common
	triggered.Kind = parser.NotificationKindAlert
	triggered.Alert = parser.NotificationCopyAlert{Name: "Spend above daily budget", Triggered: true}

	recovered := triggered
	recovered.Alert.Triggered = false
	recovered.Alert.Recovered = true

	failed := triggered
	failed.Alert.Triggered = false
	failed.Alert.Failed = true

	return []*parser.NotificationCopyData{&report, &triggered, &recovered, &failed}
}
