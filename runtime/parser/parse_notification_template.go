package parser

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// NotifyMessageMaxChars is the maximum length of the note that the person who schedules a report or alert adds to its notifications.
const NotifyMessageMaxChars = 1000

// NotificationTemplateYAML is the raw structure of a NotificationTemplate resource defined in YAML (does not include common fields).
type NotificationTemplateYAML struct {
	commonYAML  `yaml:",inline"` // Not accessed here, only setting it so we can use KnownFields for YAML parsing
	DisplayName string           `yaml:"display_name"`
	Description string           `yaml:"description"`
	AppliesTo   []string         `yaml:"applies_to"`
	Sender      struct {
		Connector string `yaml:"connector"`
		FromName  string `yaml:"from_name"`
		ReplyTo   string `yaml:"reply_to"`
	} `yaml:"sender"`
	Brand struct {
		Logo     string `yaml:"logo"`
		LogoAlt  string `yaml:"logo_alt"`
		LogoLink string `yaml:"logo_link"`
		Theme    string `yaml:"theme"`
		Colors   struct {
			Primary    string `yaml:"primary"`
			Header     string `yaml:"header"`
			Background string `yaml:"background"`
			Text       string `yaml:"text"`
		} `yaml:"colors"`
		Footer string `yaml:"footer"`
	} `yaml:"brand"`
	Report notificationTemplateCopyYAML `yaml:"report"`
	Alert  notificationTemplateCopyYAML `yaml:"alert"`
	Slack  struct {
		Username string `yaml:"username"`
		IconURL  string `yaml:"icon_url"`
		Subject  string `yaml:"subject"`
		Body     string `yaml:"body"`
	} `yaml:"slack"`
	AllowMessage *bool `yaml:"allow_message"`
}

// notificationTemplateCopyYAML is the raw structure of the copy for one kind of notification.
type notificationTemplateCopyYAML struct {
	Subject string `yaml:"subject"`
	Title   string `yaml:"title"`
	Body    string `yaml:"body"`
	Buttons struct {
		Open     string `yaml:"open"`
		Download string `yaml:"download"`
	} `yaml:"buttons"`
}

// parseNotificationTemplate parses a notification template definition and adds the resulting resource to p.Resources.
// It only checks the file's structure.
// The copy, colors, logo and theme are checked by the reconciler, so that a template with errors keeps its last valid version.
func (p *Parser) parseNotificationTemplate(node *Node) error {
	tmp := &NotificationTemplateYAML{}
	err := p.decodeNodeYAML(node, true, tmp)
	if err != nil {
		return err
	}

	if node.SQL != "" {
		return errors.New("notification templates cannot have SQL")
	}
	if !node.ConnectorInferred && node.Connector != "" {
		return errors.New(`notification templates cannot have a connector (use "sender.connector" to send through an SMTP connector)`)
	}

	appliesToReports := len(tmp.AppliesTo) == 0
	appliesToAlerts := len(tmp.AppliesTo) == 0
	for _, kind := range tmp.AppliesTo {
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "reports":
			appliesToReports = true
		case "alerts":
			appliesToAlerts = true
		default:
			return fmt.Errorf(`invalid value %q in "applies_to": must be "reports" or "alerts"`, kind)
		}
	}

	if tmp.Alert.Buttons.Download != "" {
		return errors.New(`alert notifications have no download button: remove "alert.buttons.download"`)
	}

	if tmp.Brand.Theme != "" {
		node.Refs = append(node.Refs, ResourceName{Kind: ResourceKindTheme, Name: tmp.Brand.Theme})
	}

	r, err := p.insertResource(ResourceKindNotificationTemplate, node.Name, node.Paths, node.Tags, node.Metadata, node.Refs...)
	if err != nil {
		return err
	}
	// NOTE: After calling insertResource, an error must not be returned. Any validation should be done before calling it.

	spec := r.NotificationTemplateSpec
	spec.DisplayName = tmp.DisplayName
	if spec.DisplayName == "" {
		spec.DisplayName = ToDisplayName(node.Name)
	}
	spec.Description = tmp.Description
	spec.AppliesToReports = appliesToReports
	spec.AppliesToAlerts = appliesToAlerts
	spec.Sender = &runtimev1.NotificationTemplateSender{
		Connector: tmp.Sender.Connector,
		FromName:  tmp.Sender.FromName,
		ReplyTo:   tmp.Sender.ReplyTo,
	}
	spec.Brand = &runtimev1.NotificationTemplateBrand{
		Logo:            tmp.Brand.Logo,
		LogoAlt:         tmp.Brand.LogoAlt,
		LogoLink:        tmp.Brand.LogoLink,
		Theme:           tmp.Brand.Theme,
		PrimaryColor:    tmp.Brand.Colors.Primary,
		HeaderColor:     tmp.Brand.Colors.Header,
		BackgroundColor: tmp.Brand.Colors.Background,
		TextColor:       tmp.Brand.Colors.Text,
		Footer:          tmp.Brand.Footer,
	}
	spec.Report = tmp.Report.toProto()
	spec.Alert = tmp.Alert.toProto()
	spec.Slack = &runtimev1.NotificationTemplateSlack{
		Username: tmp.Slack.Username,
		IconUrl:  tmp.Slack.IconURL,
		Subject:  tmp.Slack.Subject,
		Body:     tmp.Slack.Body,
	}
	spec.AllowMessage = tmp.AllowMessage == nil || *tmp.AllowMessage
	spec.DefaultForReports = strings.EqualFold(p.defaultNotificationTemplate(ResourceKindReport), node.Name)
	spec.DefaultForAlerts = strings.EqualFold(p.defaultNotificationTemplate(ResourceKindAlert), node.Name)

	return nil
}

// defaultNotificationTemplate returns the name of the notification template that rill.yaml sets as the default for reports or alerts.
func (p *Parser) defaultNotificationTemplate(kind ResourceKind) string {
	if p.RillYAML == nil {
		return ""
	}
	node := p.RillYAML.Defaults[kind]
	if node.IsZero() {
		return ""
	}
	var tmp struct {
		Notify struct {
			Template string `yaml:"template"`
		} `yaml:"notify"`
	}
	if err := node.Decode(&tmp); err != nil {
		return ""
	}
	return tmp.Notify.Template
}

// validateNotifyMessage checks the "notify.message" of a report or alert.
func validateNotifyMessage(msg string) error {
	if n := utf8.RuneCountInString(msg); n > NotifyMessageMaxChars {
		return fmt.Errorf(`"notify.message" is %d characters; it can be at most %d`, n, NotifyMessageMaxChars)
	}
	return nil
}

func (c *notificationTemplateCopyYAML) toProto() *runtimev1.NotificationTemplateCopy {
	return &runtimev1.NotificationTemplateCopy{
		Subject:        c.Subject,
		Title:          c.Title,
		Body:           c.Body,
		OpenButton:     c.Buttons.Open,
		DownloadButton: c.Buttons.Download,
	}
}
