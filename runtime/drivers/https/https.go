package https

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"github.com/rilldata/rill/runtime/pkg/urlutils"
	"github.com/rilldata/rill/runtime/storage"
	"go.uber.org/zap"
)

func init() {
	drivers.Register("https", driver{})
	drivers.RegisterAsConnector("https", driver{})
}

var spec = drivers.Spec{
	DisplayName: "https",
	Description: "Connect to a remote file.",
	DocsURL:     "https://docs.rilldata.com/developers/build/connect/#adding-a-remote-source",
	// Important: Any edits to the below properties must be accompanied by changes to the client-side form validation schemas.
	SourceProperties: []*drivers.PropertySpec{
		{
			Key:         "path",
			Type:        drivers.StringPropertyType,
			DisplayName: "Path",
			Description: "Path to the remote file.",
			Placeholder: "https://example.com/file.csv",
			Required:    true,
		},
		{
			Key:         "name",
			Type:        drivers.StringPropertyType,
			DisplayName: "Source name",
			Description: "The name of the source",
			Placeholder: "my_new_source",
			Required:    true,
		},
	},
	ImplementsFileStore: true,
}

// connectTimeout bounds connecting to the server of a download, but not the download itself, which can be large.
const connectTimeout = 30 * time.Second

// defaultMaxFileSizeBytes is the default cap on the size of a downloaded file after transparent decompression,
// which the connector's max_file_size_bytes property overrides.
// The file goes to the runtime's local disk, and the ClickHouse model executor, the only consumer, reads it whole into memory,
// so a large or highly compressed response would otherwise exhaust the runtime's disk or memory.
const defaultMaxFileSizeBytes = 512 << 20

type driver struct{}

type ConfigProperties struct {
	Headers map[string]string `mapstructure:"headers"`
	// A list of HTTP/HTTPS URL prefixes that this connector is allowed to access.
	// Useful when different URL namespaces use different credentials, enabling the
	// system to choose the appropriate connector based on the URL path.
	// Example formats: `https://example.com/` `https://example.com/path/` `https://example.com/path/prefix`
	PathPrefixes []string `mapstructure:"path_prefixes"`
	// MaxFileSizeBytes caps the size of a downloaded file after decompression. It defaults to defaultMaxFileSizeBytes.
	MaxFileSizeBytes int64 `mapstructure:"max_file_size_bytes"`
	// AllowHostAccess is preset by the runtime.
	// Without it, downloads refuse loopback, private and link-local addresses.
	AllowHostAccess bool `mapstructure:"allow_host_access"`
}

func NewConfigProperties(prop map[string]any) (*ConfigProperties, error) {
	config := &ConfigProperties{}
	err := mapstructure.WeakDecode(prop, config)
	if err != nil {
		return nil, err
	}
	return config, nil
}

type ModelInputProperties struct {
	Path    string             `mapstructure:"path"`
	URI     string             `mapstructure:"uri"`
	Format  drivers.FileFormat `mapstructure:"format"`
	Headers map[string]string  `mapstructure:"headers"`
}

func (p *ModelInputProperties) Decode(props map[string]any) error {
	_, err := p.DecodeWithWarnings(props)
	return err
}

// DecodeWithWarnings is like Decode but also returns any unused keys from the input.
func (p *ModelInputProperties) DecodeWithWarnings(props map[string]any) ([]string, error) {
	unused, err := mapstructureutil.WeakDecodeWithWarnings(props, p)
	if err != nil {
		return nil, fmt.Errorf("failed to parse input properties: %w", err)
	}
	if p.Path == "" && p.URI == "" {
		return nil, fmt.Errorf("missing property `path`")
	}
	if p.Path != "" && p.URI != "" {
		return nil, fmt.Errorf("cannot specify both `path` and `uri`")
	}
	if p.URI != "" { // Backwards compatibility
		p.Path = p.URI
	}
	return unused, nil
}

func (d driver) Open(_ context.Context, _, instanceID string, config map[string]any, st *storage.Client, ac *activity.Client, logger *zap.Logger) (drivers.Handle, error) {
	if instanceID == "" {
		return nil, errors.New("https driver can't be shared")
	}

	cfg := &ConfigProperties{}
	err := mapstructure.WeakDecode(config, cfg)
	if err != nil {
		return nil, err
	}

	conn := &Connection{
		config: config,
		logger: logger,
		// The URL and headers of a download come from project files, so hosted runtimes must not let them reach internal services.
		client:           &http.Client{Transport: safehttp.NewTransport(cfg.AllowHostAccess, connectTimeout)},
		maxFileSizeBytes: cfg.MaxFileSizeBytes,
	}
	if conn.maxFileSizeBytes <= 0 {
		conn.maxFileSizeBytes = defaultMaxFileSizeBytes
	}
	return conn, nil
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

type Connection struct {
	config           map[string]any
	logger           *zap.Logger
	client           *http.Client
	maxFileSizeBytes int64
}

var _ drivers.Handle = &Connection{}

// Ping implements drivers.Handle.
func (c *Connection) Ping(ctx context.Context) error {
	// no properties to define in connector so ping always return true.
	return nil
}

// Driver implements drivers.Connection.
func (c *Connection) Driver() string {
	return "https"
}

// Config implements drivers.Connection.
func (c *Connection) Config() map[string]any {
	m := make(map[string]any)
	err := mapstructure.Decode(c.config, &m)
	if err != nil {
		c.logger.Warn("error in generating https config", zap.Error(err))
	}
	return m
}

// InformationSchema implements drivers.Handle.
func (c *Connection) AsInformationSchema() (drivers.InformationSchema, bool) {
	return nil, false
}

// Close implements drivers.Connection.
func (c *Connection) Close() error {
	c.client.CloseIdleConnections()
	return nil
}

// AsRegistry implements drivers.Connection.
func (c *Connection) AsRegistry() (drivers.RegistryStore, bool) {
	return nil, false
}

// AsCatalogStore implements drivers.Connection.
func (c *Connection) AsCatalogStore(instanceID string) (drivers.CatalogStore, bool) {
	return nil, false
}

// AsRepoStore implements drivers.Connection.
func (c *Connection) AsRepoStore(instanceID string) (drivers.RepoStore, bool) {
	return nil, false
}

// AsAdmin implements drivers.Handle.
func (c *Connection) AsAdmin(instanceID string) (drivers.AdminService, bool) {
	return nil, false
}

// AsOLAP implements drivers.Connection.
func (c *Connection) AsOLAP(instanceID string) (drivers.OLAPStore, bool) {
	return nil, false
}

// AsAI implements drivers.Handle.
func (c *Connection) AsAI(instanceID string) (drivers.AIService, bool) {
	return nil, false
}

// Migrate implements drivers.Connection.
func (c *Connection) Migrate(ctx context.Context) (err error) {
	return nil
}

// MigrationStatus implements drivers.Connection.
func (c *Connection) MigrationStatus(ctx context.Context) (current, desired int, err error) {
	return 0, 0, nil
}

// AsObjectStore implements drivers.Connection.
func (c *Connection) AsObjectStore() (drivers.ObjectStore, bool) {
	return nil, false
}

// AsModelExecutor implements drivers.Handle.
func (c *Connection) AsModelExecutor(instanceID string, opts *drivers.ModelExecutorOptions) (drivers.ModelExecutor, error) {
	return nil, drivers.ErrNotImplemented
}

// AsModelManager implements drivers.Handle.
func (c *Connection) AsModelManager(instanceID string) (drivers.ModelManager, error) {
	return nil, drivers.ErrNotImplemented
}

func (c *Connection) AsFileStore() (drivers.FileStore, bool) {
	return c, true
}

// AsWarehouse implements drivers.Handle.
func (c *Connection) AsWarehouse() (drivers.Warehouse, bool) {
	return nil, false
}

// AsMCP implements drivers.Handle.
func (c *Connection) AsMCP() (drivers.MCPService, bool) {
	return nil, false
}

// AsNotifier implements drivers.Connection.
func (c *Connection) AsNotifier(properties map[string]any) (drivers.Notifier, error) {
	return nil, drivers.ErrNotNotifier
}

// FilePaths implements drivers.FileStore
func (c *Connection) FilePaths(ctx context.Context, src map[string]any) ([]string, func(), error) {
	modelProp := &ModelInputProperties{}
	if err := modelProp.Decode(src); err != nil {
		return nil, nil, fmt.Errorf("failed to parse properties: %w", err)
	}

	path := modelProp.Path
	if path == "" {
		return nil, nil, fmt.Errorf("missing required property: `path`")
	}
	var extension string
	if modelProp.Format != "" {
		extension = fmt.Sprintf(".%s", modelProp.Format)
	} else {
		var err error
		extension, err = urlExtension(path)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to parse extension from path %s, %w", urlutils.RedactURL(path), urlutils.RedactError(err))
		}
	}

	// The path may hold credentials in its userinfo or query, such as a signed URL, so errors only show the rest.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, http.NoBody)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create request for path %s:  %w", urlutils.RedactURL(path), urlutils.RedactError(err))
	}

	for k, v := range modelProp.Headers {
		req.Header.Set(k, v)
	}

	client := c.client
	if len(modelProp.Headers) > 0 {
		// Go forwards custom headers on redirects, so credentialed downloads stay on their origin.
		cl := *c.client
		cl.CheckRedirect = safehttp.CheckSameOriginRedirect
		client = &cl
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch url %s:  %w", urlutils.RedactURL(path), urlutils.RedactError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("failed to fetch url %s: %s", urlutils.RedactURL(path), resp.Status)
	}

	if resp.ContentLength > c.maxFileSizeBytes {
		return nil, nil, fmt.Errorf("failed to fetch url %s: the file is larger than the limit of %d bytes (see the connector's max_file_size_bytes)", urlutils.RedactURL(path), c.maxFileSizeBytes)
	}
	file, err := copyToTempFile(resp.Body, extension, c.maxFileSizeBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to fetch url %s: %w", urlutils.RedactURL(path), err)
	}

	return []string{file}, func() { _ = os.Remove(file) }, nil
}

// copyToTempFile copies r to a new temporary file and returns its path.
// It fails, and removes the file, once more than limit bytes have been read.
func copyToTempFile(r io.Reader, extension string, limit int64) (string, error) {
	// Reads one byte past the limit to detect a larger file, so it must not overflow.
	limit = min(limit, math.MaxInt64-1)
	file, n, err := fileutil.CopyToTempFile(io.LimitReader(r, limit+1), "", extension)
	if err != nil {
		return "", err
	}
	if n > limit {
		_ = os.Remove(file)
		return "", fmt.Errorf("the file is larger than the limit of %d bytes (see the connector's max_file_size_bytes)", limit)
	}
	return file, nil
}

func urlExtension(path string) (string, error) {
	u, err := url.Parse(path)
	if err != nil {
		return "", err
	}

	return fileutil.FullExt(u.Path), nil
}
