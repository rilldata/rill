package smtp

import (
	"context"
	"errors"
	"fmt"

	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/storage"
	"go.uber.org/zap"
)

func init() {
	drivers.Register("smtp", driver{})
	drivers.RegisterAsConnector("smtp", driver{})
}

var spec = drivers.Spec{
	DisplayName: "SMTP",
	Description: "Send report and alert emails through your own SMTP server.",
	DocsURL:     "https://docs.rilldata.com/developers/build/connectors/services/smtp",
	ConfigProperties: []*drivers.PropertySpec{
		{
			Key:         "host",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "Host",
			Description: "Host name of the SMTP server.",
			Placeholder: "smtp.sendgrid.net",
		},
		{
			Key:         "port",
			Type:        drivers.NumberPropertyType,
			DisplayName: "Port",
			Description: "Port of the SMTP server. Port 587 uses STARTTLS and port 465 uses TLS.",
			Default:     "587",
		},
		{
			Key:         "username",
			Type:        drivers.StringPropertyType,
			DisplayName: "Username",
			Description: "Username to log in to the SMTP server with.",
		},
		{
			Key:         "password",
			Type:        drivers.StringPropertyType,
			DisplayName: "Password",
			Description: "Password or API key to log in to the SMTP server with.",
			Secret:      true,
		},
		{
			Key:         "tls_mode",
			Type:        drivers.StringPropertyType,
			DisplayName: "TLS mode",
			Description: `How the connection is encrypted: "starttls", "tls" or "none" (only for local test servers). Defaults to "tls" on port 465 and "starttls" otherwise.`,
		},
		{
			Key:         "from",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "From address",
			Description: "Email address that emails are sent from.",
			Placeholder: "reports@example.com",
		},
		{
			Key:         "from_name",
			Type:        drivers.StringPropertyType,
			DisplayName: "From name",
			Description: `Name that emails are sent from. Defaults to "Rill".`,
		},
	},
}

// defaultFromName is the sender name for connectors that don't set one.
// It follows the sender name resolution of notification templates: the template's from_name, else the connector's, else "Rill".
const defaultFromName = "Rill"

type driver struct{}

var _ drivers.Driver = driver{}

// Spec implements drivers.Driver.
func (d driver) Spec() drivers.Spec {
	return spec
}

// Open implements drivers.Driver.
func (d driver) Open(_ context.Context, _, instanceID string, config map[string]any, st *storage.Client, ac *activity.Client, logger *zap.Logger) (drivers.Handle, error) {
	conf := &configProperties{}
	err := mapstructure.WeakDecode(config, conf)
	if err != nil {
		return nil, err
	}

	if conf.Host == "" {
		return nil, errors.New(`the "host" property is required`)
	}
	if conf.From == "" {
		return nil, errors.New(`the "from" property is required`)
	}

	port := conf.Port
	if port == 0 {
		port = 587
	}

	tlsMode := email.TLSMode(conf.TLSMode)
	if tlsMode == "" {
		tlsMode = email.TLSModeStartTLS
		if port == 465 {
			tlsMode = email.TLSModeImplicit
		}
	}

	fromName := conf.FromName
	if fromName == "" {
		fromName = defaultFromName
	}

	// Rill's internal BCC (RILL_RUNTIME_EMAIL_BCC) is deliberately not set, so emails sent through a customer's server only go to their recipients.
	// Without host access (as in Rill Cloud), the project can't point the connector at an internal service.
	opts := &email.SMTPOptions{
		SMTPHost:               conf.Host,
		SMTPPort:               port,
		RefusePrivateAddresses: !conf.AllowHostAccess,
		SMTPUsername:           conf.Username,
		SMTPPassword:           conf.Password,
		TLSMode:                tlsMode,
		FromEmail:              conf.From,
		FromName:               fromName,
	}
	sender, err := email.NewSMTPSender(opts)
	if err != nil {
		return nil, err
	}

	return &handle{
		config: config,
		opts:   opts,
		sender: sender,
	}, nil
}

// HasAnonymousSourceAccess implements drivers.Driver.
func (d driver) HasAnonymousSourceAccess(ctx context.Context, srcProps map[string]any, logger *zap.Logger) (bool, error) {
	return false, drivers.ErrNotImplemented
}

// TertiarySourceConnectors implements drivers.Driver.
func (d driver) TertiarySourceConnectors(ctx context.Context, srcProps map[string]any, logger *zap.Logger) ([]string, error) {
	return nil, drivers.ErrNotImplemented
}

type configProperties struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
	TLSMode  string `mapstructure:"tls_mode"`
	From     string `mapstructure:"from"`
	FromName string `mapstructure:"from_name"`
	// AllowHostAccess is set by the runtime, not the project.
	AllowHostAccess bool `mapstructure:"allow_host_access"`
}

type handle struct {
	config map[string]any
	opts   *email.SMTPOptions
	sender email.Sender
}

var _ drivers.EmailSenderHandle = &handle{}

// Ping implements drivers.Handle.
// It connects and logs in to the SMTP server without sending an email.
func (h *handle) Ping(ctx context.Context) error {
	err := email.PingSMTP(ctx, h.opts)
	if err != nil {
		return fmt.Errorf("SMTP server %s: %w", h.opts.SMTPHost, err)
	}
	return nil
}

// Driver implements drivers.Handle.
func (h *handle) Driver() string {
	return "smtp"
}

// Config implements drivers.Handle.
func (h *handle) Config() map[string]any {
	return h.config
}

// Migrate implements drivers.Handle.
func (h *handle) Migrate(ctx context.Context) error {
	return nil
}

// MigrationStatus implements drivers.Handle.
func (h *handle) MigrationStatus(ctx context.Context) (current, desired int, err error) {
	return 0, 0, nil
}

// Close implements drivers.Handle.
func (h *handle) Close() error {
	return nil
}

// AsRegistry implements drivers.Handle.
func (h *handle) AsRegistry() (drivers.RegistryStore, bool) {
	return nil, false
}

// AsCatalogStore implements drivers.Handle.
func (h *handle) AsCatalogStore(instanceID string) (drivers.CatalogStore, bool) {
	return nil, false
}

// AsRepoStore implements drivers.Handle.
func (h *handle) AsRepoStore(instanceID string) (drivers.RepoStore, bool) {
	return nil, false
}

// AsAdmin implements drivers.Handle.
func (h *handle) AsAdmin(instanceID string) (drivers.AdminService, bool) {
	return nil, false
}

// AsAI implements drivers.Handle.
func (h *handle) AsAI(instanceID string) (drivers.AIService, bool) {
	return nil, false
}

// AsOLAP implements drivers.Handle.
func (h *handle) AsOLAP(instanceID string) (drivers.OLAPStore, bool) {
	return nil, false
}

// AsInformationSchema implements drivers.Handle.
func (h *handle) AsInformationSchema() (drivers.InformationSchema, bool) {
	return nil, false
}

// AsObjectStore implements drivers.Handle.
func (h *handle) AsObjectStore() (drivers.ObjectStore, bool) {
	return nil, false
}

// AsFileStore implements drivers.Handle.
func (h *handle) AsFileStore() (drivers.FileStore, bool) {
	return nil, false
}

// AsWarehouse implements drivers.Handle.
func (h *handle) AsWarehouse() (drivers.Warehouse, bool) {
	return nil, false
}

// AsModelExecutor implements drivers.Handle.
func (h *handle) AsModelExecutor(instanceID string, opts *drivers.ModelExecutorOptions) (drivers.ModelExecutor, error) {
	return nil, drivers.ErrNotImplemented
}

// AsModelManager implements drivers.Handle.
func (h *handle) AsModelManager(instanceID string) (drivers.ModelManager, error) {
	return nil, drivers.ErrNotImplemented
}

// AsNotifier implements drivers.Handle.
func (h *handle) AsNotifier(properties map[string]any) (drivers.Notifier, error) {
	return nil, drivers.ErrNotNotifier
}

// AsMCP implements drivers.Handle.
func (h *handle) AsMCP() (drivers.MCPService, bool) {
	return nil, false
}

// AsEmailSender implements drivers.EmailSenderHandle.
func (h *handle) AsEmailSender() email.Sender {
	return h.sender
}
