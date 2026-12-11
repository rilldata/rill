package sqlite

import (
	"context"
	"crypto/cipher"
	"fmt"
	"maps"
	"strings"

	"github.com/XSAM/otelsql"
	"github.com/jmoiron/sqlx"
	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/storage"
	"go.uber.org/zap"

	// Load sqlite driver
	_ "modernc.org/sqlite"
)

func init() {
	drivers.Register("sqlite", driver{})
	drivers.RegisterAsConnector("sqlite", driver{})
}

type driver struct{}

type configProperties struct {
	// DSN is the connection string for the SQLite database.
	DSN string `mapstructure:"dsn"`
	// ID is an optional globally unique ID for the SQLite database.
	// It identifies the directory in object storage where backups of the database are stored.
	ID string `mapstructure:"id"`
	// BackupsEnable enables periodic backups of the SQLite file to object storage,
	// and restoring from the latest such backup if the database is empty on startup.
	// It additionally requires ID to be set and a bucket to be configured on the storage client.
	// See connection.startBackups() and restoreBackupIfEmpty() for details.
	BackupsEnable bool `mapstructure:"backups_enable"`
	// EncryptionKeyring is a JSON keyring for encrypting the columns of the database that hold secrets (see encryptionKey for the format).
	// The first key encrypts, and Migrate re-encrypts the database with it if it was encrypted with another key of the keyring.
	// Once a database has been encrypted, it can only be opened with a keyring that has its key, and with the same ID.
	// Backups only include the SQLite snapshot if it is set. See encryptedColumns for details.
	EncryptionKeyring string `mapstructure:"encryption_keyring"`
}

func (d driver) Open(ctx context.Context, _, _ string, config map[string]any, st *storage.Client, ac *activity.Client, logger *zap.Logger) (drivers.Handle, error) {
	// Parse config
	conf := &configProperties{}
	err := mapstructure.WeakDecode(config, conf)
	if err != nil {
		return nil, err
	}
	if conf.DSN == "" {
		return nil, fmt.Errorf("require dsn to open sqlite connection")
	}

	// The sqlite driver requires the DSN to contain "_time_format=sqlite" to support TIMESTAMP types in all timezones.
	if !strings.Contains(conf.DSN, "_time_format") {
		if strings.Contains(conf.DSN, "?") {
			conf.DSN += "&_time_format=sqlite"
		} else {
			conf.DSN += "?_time_format=sqlite"
		}
	}

	// Setup encryption of the columns that hold secrets.
	// secure_delete zeroes the old values when they're overwritten, which matters when Migrate encrypts the plaintext values.
	var keyring []metastoreKey
	if conf.EncryptionKeyring != "" {
		keyring, err = parseKeyring(conf.EncryptionKeyring, conf.ID)
		if err != nil {
			return nil, fmt.Errorf("sqlite: %w", err)
		}
		conf.DSN += "&_pragma=secure_delete(1)"
	}

	// Restore the database from the latest backup if backups are configured and the database is empty.
	// This must run before the handle is opened below because it replaces the database file,
	// which an already-open SQLite connection would not observe.
	if conf.ID != "" && conf.BackupsEnable {
		err := restoreBackupIfEmpty(ctx, st, conf.ID, conf.DSN, keyring, logger)
		if err != nil {
			return nil, fmt.Errorf("sqlite: failed to restore backup %q: %w", conf.ID, err)
		}
	}

	// Open DB handle
	db, err := otelsql.Open("sqlite", conf.DSN)
	if err != nil {
		return nil, err
	}
	dbx := sqlx.NewDb(db, "sqlite")
	db.SetMaxOpenConns(1)

	// Create the handle.
	// Note the handle's ctx tracks the handle's lifetime, so it must not derive from the ctx passed to Open.
	bgctx, cancel := context.WithCancel(context.Background())
	h := &connection{
		db:            dbx,
		logger:        logger,
		config:        config,
		ctx:           bgctx,
		cancel:        cancel,
		storage:       st,
		backupID:      conf.ID,
		backupsEnable: conf.BackupsEnable,
		keyring:       keyring,
	}
	if len(keyring) > 0 {
		h.aead = keyring[0].aead
	}

	// Start backups in the background (no-op if backups are not configured)
	go h.startBackups()

	return h, nil
}

func (d driver) Spec() drivers.Spec {
	return drivers.Spec{
		DisplayName: "SQLite",
		Description: "Import data from SQLite into DuckDB.",
		DocsURL:     "https://docs.rilldata.com/developers/build/connectors/data-source/sqlite",
		// Important: Any edits to the below properties must be accompanied by changes to the client-side form validation schemas.
		SourceProperties: []*drivers.PropertySpec{
			{
				Key:         "db",
				Type:        drivers.StringPropertyType,
				Required:    true,
				DisplayName: "DB",
				Description: "Path to SQLite db file",
				Placeholder: "/path/to/sqlite.db",
			},
			{
				Key:         "table",
				Type:        drivers.StringPropertyType,
				Required:    true,
				DisplayName: "Table",
				Description: "SQLite table name",
				Placeholder: "table",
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
		ImplementsRegistry: true,
		ImplementsCatalog:  true,
	}
}

func (d driver) HasAnonymousSourceAccess(ctx context.Context, src map[string]any, logger *zap.Logger) (bool, error) {
	return true, nil
}

func (d driver) TertiarySourceConnectors(ctx context.Context, src map[string]any, logger *zap.Logger) ([]string, error) {
	return nil, nil
}

type connection struct {
	db     *sqlx.DB
	logger *zap.Logger
	config map[string]any
	// keyring is the metastore's encryption keyring; nil if none is configured.
	keyring []metastoreKey
	// aead is the first key's cipher, which encrypts and decrypts the encryptedColumns after Migrate; nil if no keyring is configured.
	aead cipher.AEAD

	// Backup management.
	// See c.startBackups() for details.
	ctx           context.Context
	cancel        context.CancelFunc
	storage       *storage.Client
	backupID      string
	backupsEnable bool
}

var _ drivers.Handle = &connection{}

// Ping implements drivers.Handle.
func (c *connection) Ping(ctx context.Context) error {
	return c.db.PingContext(ctx)
}

// Driver implements drivers.Connection.
func (c *connection) Driver() string {
	return "sqlite"
}

// Config implements drivers.Connection.
func (c *connection) Config() map[string]any {
	return maps.Clone(c.config)
}

// Close implements drivers.Connection.
func (c *connection) Close() error {
	c.cancel()
	return c.db.Close()
}

// AsRegistry implements drivers.Connection.
func (c *connection) AsRegistry() (drivers.RegistryStore, bool) {
	return c, true
}

// AsCatalogStore implements drivers.Connection.
func (c *connection) AsCatalogStore(instanceID string) (drivers.CatalogStore, bool) {
	return &catalogStore{connection: c, instanceID: instanceID}, true
}

// AsRepoStore implements drivers.Connection.
func (c *connection) AsRepoStore(instanceID string) (drivers.RepoStore, bool) {
	return nil, false
}

// AsAdmin implements drivers.Handle.
func (c *connection) AsAdmin(instanceID string) (drivers.AdminService, bool) {
	return nil, false
}

// AsAI implements drivers.Handle.
func (c *connection) AsAI(instanceID string) (drivers.AIService, bool) {
	return nil, false
}

// AsOLAP implements drivers.Connection.
func (c *connection) AsOLAP(instanceID string) (drivers.OLAPStore, bool) {
	return nil, false
}

// AsInformationSchema implements drivers.Connection.
func (c *connection) AsInformationSchema() (drivers.InformationSchema, bool) {
	return nil, false
}

// AsObjectStore implements drivers.Connection.
func (c *connection) AsObjectStore() (drivers.ObjectStore, bool) {
	return nil, false
}

// AsModelExecutor implements drivers.Handle.
func (c *connection) AsModelExecutor(instanceID string, opts *drivers.ModelExecutorOptions) (drivers.ModelExecutor, error) {
	return nil, drivers.ErrNotImplemented
}

// AsModelManager implements drivers.Handle.
func (c *connection) AsModelManager(instanceID string) (drivers.ModelManager, error) {
	return nil, drivers.ErrNotImplemented
}

// AsFileStore implements drivers.Connection.
func (c *connection) AsFileStore() (drivers.FileStore, bool) {
	return nil, false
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

// AsNotifier implements drivers.Connection.
func (c *connection) AsNotifier(properties map[string]any) (drivers.Notifier, error) {
	return nil, drivers.ErrNotNotifier
}
