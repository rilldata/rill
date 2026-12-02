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

// NotificationSampleCopyData returns sample values for the variables of notification copy.
// It returns one set of values for each notification a template renders: a report, and an alert that triggered, recovered or failed.
// The run time is now, in UTC.
func NotificationSampleCopyData(projectName string, now time.Time) []*parser.NotificationCopyData {
	if projectName == "" {
		projectName = "My project"
	}
	common := parser.NotificationCopyData{
		DashboardName:  "Campaign performance",
		RunTime:        now.UTC(),
		Channel:        "email",
		RecipientEmail: "jane@example.com",
		RecipientName:  "Jane Smith",
		OwnerName:      "Dana Lee",
		OwnerEmail:     "dana@example.com",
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
