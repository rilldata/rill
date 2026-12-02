package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"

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
