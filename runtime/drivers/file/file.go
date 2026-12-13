package file

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/cli/pkg/dotrill"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/filewatcher"
	"github.com/rilldata/rill/runtime/pkg/gitutil"
	"github.com/rilldata/rill/runtime/storage"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

func init() {
	drivers.Register("file", driver{name: "file"})
	drivers.Register("local_file", driver{name: "local_file"})
	drivers.RegisterAsConnector("local_file", driver{name: "local_file"})
}

var spec = drivers.Spec{
	DisplayName: "Local file",
	Description: "Import Locally Stored File.",
	SourceProperties: []*drivers.PropertySpec{
		{
			Key:         "path",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "Path",
			Description: "Path or URL to file",
			Placeholder: "/path/to/file",
		},
		{
			Key:         "format",
			Type:        drivers.StringPropertyType,
			Required:    false,
			DisplayName: "Format",
			Description: "Either CSV or Parquet. Inferred if not set.",
			Placeholder: "csv",
		},
	},
	ImplementsFileStore: true,
}

type driver struct {
	name string
}

type configProperties struct {
	DSN             string `mapstructure:"dsn"`
	AllowHostAccess bool   `mapstructure:"allow_host_access"`

	// admin client config overrides, only used to fetch github tokens
	AdminURLOverride    string `mapstructure:"admin_url_override"`
	AccessTokenOverride string `mapstructure:"access_token_override"`
	HomeDir             string `mapstructure:"home_dir"`
}

// a smaller subset of relevant parts of rill.yaml
type rillYAML struct {
	IgnorePaths []string `yaml:"ignore_paths"`
}

func (d driver) Open(ctx context.Context, _, instanceID string, config map[string]any, st *storage.Client, ac *activity.Client, logger *zap.Logger) (drivers.Handle, error) {
	if instanceID == "" {
		return nil, errors.New("file driver can't be shared")
	}

	conf := &configProperties{}
	err := mapstructure.WeakDecode(config, conf)
	if err != nil {
		return nil, err
	}

	path, err := fileutil.ExpandHome(conf.DSN)
	if err != nil {
		return nil, err
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	c := &connection{
		logger:       logger,
		root:         absPath,
		driverConfig: conf,
		driverName:   d.name,
		dotRill:      dotrill.New(conf.HomeDir),
	}
	if err := c.checkRoot(); err != nil {
		return nil, err
	}

	// Read rill.yaml and fill in `ignore_paths`
	rawYaml, err := c.Get(ctx, "/rill.yaml")
	if err == nil {
		yml := &rillYAML{}
		err = yaml.Unmarshal([]byte(rawYaml), yml)
		if err == nil {
			c.ignorePaths = yml.IgnorePaths
		}
	}

	// Setup the file watcher
	c.watcher = filewatcher.NewLazyWatcher(c.root, c.ignorePaths, c.logger)

	return c, nil
}

func (d driver) Spec() drivers.Spec {
	return spec
}

func (d driver) HasAnonymousSourceAccess(ctx context.Context, src map[string]any, logger *zap.Logger) (bool, error) {
	return true, nil
}

func (d driver) TertiarySourceConnectors(ctx context.Context, src map[string]any, logger *zap.Logger) ([]string, error) {
	return nil, nil
}

type sourceProperties struct {
	Path   string `mapstructure:"path"`
	Format string `mapstructure:"format"`
}

func parseSourceProperties(props map[string]any) (*sourceProperties, error) {
	conf := &sourceProperties{}
	err := mapstructure.Decode(props, conf)
	if err != nil {
		return nil, err
	}

	return conf, nil
}

type connection struct {
	logger       *zap.Logger
	root         string // root should be absolute path
	driverConfig *configProperties
	driverName   string

	gitConfig *gitutil.Config // git config for repo
	admin     *client.Client  // admin client for admin service, used to obtain github tokens
	dotRill   dotrill.DotRill
	gitMu     sync.Mutex // mutex to protect git related operations

	watcher     *filewatcher.LazyWatcher
	ignorePaths []string
}

// Ping implements drivers.Handle.
func (c *connection) Ping(ctx context.Context) error {
	return c.checkRoot()
}

// Driver implements drivers.Handle.
func (c *connection) Driver() string {
	return c.driverName
}

// Config implements drivers.Handle.
func (c *connection) Config() map[string]any {
	m := make(map[string]any, 0)
	_ = mapstructure.Decode(c.driverConfig, &m)
	return m
}

// InformationSchema implements drivers.Handle.
func (c *connection) AsInformationSchema() (drivers.InformationSchema, bool) {
	return nil, false
}

// Close implements drivers.Handle.
func (c *connection) Close() error {
	c.watcher.Close()
	if c.admin != nil {
		return c.admin.Close()
	}
	return nil
}

// AsRegistry implements drivers.Handle.
func (c *connection) AsRegistry() (drivers.RegistryStore, bool) {
	return nil, false
}

// AsCatalogStore implements drivers.Handle.
func (c *connection) AsCatalogStore(instanceID string) (drivers.CatalogStore, bool) {
	return nil, false
}

// AsRepoStore implements drivers.Handle.
func (c *connection) AsRepoStore(instanceID string) (drivers.RepoStore, bool) {
	return c, true
}

// AsAdmin implements drivers.Handle.
func (c *connection) AsAdmin(instanceID string) (drivers.AdminService, bool) {
	return nil, false
}

// AsAI implements drivers.Handle.
func (c *connection) AsAI(instanceID string) (drivers.AIService, bool) {
	return nil, false
}

// AsOLAP implements drivers.Handle.
func (c *connection) AsOLAP(instanceID string) (drivers.OLAPStore, bool) {
	return nil, false
}

// Migrate implements drivers.Handle.
func (c *connection) Migrate(ctx context.Context) (err error) {
	return nil
}

// MigrationStatus implements drivers.Handle.
func (c *connection) MigrationStatus(ctx context.Context) (current, desired int, err error) {
	return 0, 0, nil
}

// AsObjectStore implements drivers.Handle.
func (c *connection) AsObjectStore() (drivers.ObjectStore, bool) {
	return nil, false
}

// AsModelExecutor implements drivers.Handle.
func (c *connection) AsModelExecutor(instanceID string, opts *drivers.ModelExecutorOptions) (drivers.ModelExecutor, error) {
	if opts.OutputHandle == c {
		if olap, ok := opts.InputHandle.AsOLAP(instanceID); ok {
			return &olapToSelfExecutor{c, olap}, nil
		}
	}
	return nil, drivers.ErrNotImplemented
}

// AsModelManager implements drivers.Handle.
func (c *connection) AsModelManager(instanceID string) (drivers.ModelManager, error) {
	return nil, drivers.ErrNotImplemented
}

// AsFileStore implements drivers.Handle.
func (c *connection) AsFileStore() (drivers.FileStore, bool) {
	return c, true
}

// AsWarehouse implements drivers.Handle.
func (c *connection) AsWarehouse() (drivers.Warehouse, bool) {
	return nil, false
}

// AsMCP implements drivers.Handle.
func (c *connection) AsMCP() (drivers.MCPService, bool) {
	return nil, false
}

// AsEmailSender implements drivers.Handle.
func (c *connection) AsEmailSender() (email.Sender, bool) {
	return nil, false
}

// AsNotifier implements drivers.Handle.
func (c *connection) AsNotifier(properties map[string]any) (drivers.Notifier, error) {
	return nil, drivers.ErrNotNotifier
}

// checkPath checks that the connection's root is a valid directory.
func (c *connection) checkRoot() error {
	info, err := os.Stat(c.root)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("repo: directory does not exist at '%s'", c.root)
		}
		return err
	}

	if !info.IsDir() {
		return fmt.Errorf("repo: file is not a directory '%s'", c.root)
	}

	return nil
}
