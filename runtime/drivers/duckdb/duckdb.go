package duckdb

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/duckdb/extensions"
	"github.com/rilldata/rill/runtime/drivers/file"
	activity "github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/duckdbsql"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/priorityqueue"
	"github.com/rilldata/rill/runtime/pkg/rduckdb"
	"github.com/rilldata/rill/runtime/storage"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
	"gocloud.dev/blob"
	"golang.org/x/sync/semaphore"
)

func init() {
	drivers.Register("duckdb", Driver{name: "duckdb"})
	drivers.Register("motherduck", Driver{name: "motherduck"})
	drivers.RegisterAsConnector("duckdb", Driver{name: "duckdb"})
	drivers.RegisterAsConnector("motherduck", Driver{name: "motherduck"})
}

var spec = drivers.Spec{
	DisplayName: "DuckDB",
	Description: "DuckDB SQL connector.",
	DocsURL:     "https://docs.rilldata.com/developers/build/connectors/olap/duckdb",
	ConfigProperties: []*drivers.PropertySpec{
		{
			Key:         "path",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "Path",
			Description: "Path to external DuckDB database.",
			Placeholder: "/path/to/main.db",
		},
		{
			Key:         "attach",
			Type:        drivers.StringPropertyType,
			Required:    false,
			DisplayName: "Attach",
			Description: "Attach to an existing DuckDB database. This is an alternative to `path` that supports attach options.",
			Placeholder: "'ducklake:metadata.ducklake' AS my_ducklake(DATA_PATH 'datafiles')",
		},
		{
			Key:         "mode",
			Type:        drivers.StringPropertyType,
			Required:    false,
			DisplayName: "Mode",
			Description: "Set the mode for the DuckDB connection. By default, it is set to 'read' which allows only read operations. Set to 'readwrite' to enable model creation and table mutations.",
			Placeholder: modeReadOnly,
			Default:     modeReadOnly,
			NoPrompt:    true,
		},
	},
	SourceProperties: []*drivers.PropertySpec{
		{
			Key:         "sql",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "SQL",
			Description: "Query to run on DuckDB.",
			Placeholder: "select * from table;",
		},
		{
			Key:         "create_secrets_from_connectors",
			Type:        drivers.StringPropertyType,
			Required:    false,
			DisplayName: "Create secrets from connectors",
			Description: "Comma-separated connector names to create temporary secrets before executing the SQL.",
			NoPrompt:    true,
		},
	},
	ImplementsOLAP: true,
}

var motherduckSpec = drivers.Spec{
	DisplayName: "MotherDuck",
	Description: "MotherDuck SQL connector.",
	DocsURL:     "https://docs.rilldata.com/developers/build/connectors/olap/motherduck",
	ConfigProperties: []*drivers.PropertySpec{
		{
			Key:         "path",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "Path",
			Description: "Path to Motherduck database. Must be prefixed with `md:`",
			Placeholder: "md:my_db",
		},
		{
			Key:         "token",
			Type:        drivers.StringPropertyType,
			Secret:      true,
			Required:    true,
			DisplayName: "Token",
			Description: "MotherDuck token",
			Placeholder: "your_motherduck_token",
		},
		{
			Key:         "mode",
			Type:        drivers.StringPropertyType,
			Required:    false,
			DisplayName: "Mode",
			Description: "Set the mode for the DuckDB connection. By default, it is set to 'read' which allows only read operations. Set to 'readwrite' to enable model creation and table mutations.",
			Placeholder: modeReadOnly,
			Default:     modeReadOnly,
			NoPrompt:    true,
		},
		{
			Key:         "schema_name",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "Schema name",
			Placeholder: "main",
			Hint:        "Set the default schema used by the MotherDuck database",
		},
	},
	SourceProperties: []*drivers.PropertySpec{
		{
			Key:         "sql",
			Type:        drivers.StringPropertyType,
			Required:    true,
			DisplayName: "SQL",
			Description: "Query to extract data from MotherDuck.",
			Placeholder: "select * from table;",
		},
		{
			Key:         "create_secrets_from_connectors",
			Type:        drivers.StringPropertyType,
			Required:    false,
			DisplayName: "Create secrets from connectors",
			Description: "Comma-separated connector names to create temporary secrets before executing the SQL.",
			NoPrompt:    true,
		},
	},
	ImplementsOLAP: true,
}

type Driver struct {
	name string
}

func (d Driver) Open(ctx context.Context, connectorName, instanceID string, cfgMap map[string]any, st *storage.Client, ac *activity.Client, logger *zap.Logger) (drivers.Handle, error) {
	if instanceID == "" {
		return nil, errors.New("duckdb driver can't be shared")
	}

	err := extensions.InstallExtensionsOnce()
	if err != nil {
		logger.Warn("failed to install embedded DuckDB extensions, let DuckDB download them", zap.Error(err))
	}

	cfg, err := newConfig(cfgMap)
	if err != nil {
		return nil, err
	}

	// See note in connection struct
	olapSemSize := cfg.PoolSize - 1
	if olapSemSize < 1 {
		olapSemSize = 1
	}

	// Open remote bucket for backups if configured
	var remote *blob.Bucket
	if cfg.EnableBackups {
		b, ok, err := st.OpenBucket(ctx)
		if err != nil {
			return nil, err
		}
		if ok {
			remote = b
		}
	}

	// Create the handle.
	// Note the handle's ctx tracks the handle's lifetime, so it must not derive from the ctx passed to Open.
	bgctx, cancel := context.WithCancel(context.Background())
	c := &connection{
		instanceID:     instanceID,
		connectorName:  connectorName,
		config:         cfg,
		logger:         logger,
		activity:       ac,
		storage:        st,
		remote:         remote,
		metaSem:        semaphore.NewWeighted(1),
		olapSem:        priorityqueue.NewSemaphore(olapSemSize),
		longRunningSem: semaphore.NewWeighted(1), // Currently hard-coded to 1
		dbCond:         sync.NewCond(&sync.Mutex{}),
		driverConfig:   cfgMap,
		driverName:     d.name,
		connTimes:      make(map[int]time.Time),
		ctx:            bgctx,
		cancel:         cancel,
	}

	// register a callback to add a gauge on number of connections in use per db
	attrs := []attribute.KeyValue{attribute.String("instance_id", instanceID)}
	c.registration = observability.Must(meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		observer.ObserveInt64(connectionsInUse, int64(c.dbConnCount), metric.WithAttributes(attrs...))
		return nil
	}, connectionsInUse))

	// Open the DB
	err = c.reopenDB(ctx)
	if err != nil {
		if remote != nil {
			_ = remote.Close()
		}
		// Check for another process currently accessing the DB
		if strings.Contains(err.Error(), "Could not set lock on file") {
			return nil, fmt.Errorf("failed to open database (is Rill already running?): %w", err)
		}
		return nil, err
	}

	go c.periodicallyEmitStats(time.Minute)

	go c.periodicallyCheckConnDurations(time.Minute)

	return c, nil
}

func (d Driver) Spec() drivers.Spec {
	if d.name == "motherduck" {
		return motherduckSpec
	}
	return spec
}

func (d Driver) HasAnonymousSourceAccess(ctx context.Context, src map[string]any, logger *zap.Logger) (bool, error) {
	return false, nil
}

func (d Driver) TertiarySourceConnectors(ctx context.Context, src map[string]any, logger *zap.Logger) ([]string, error) {
	// The "sql" property of a DuckDB source can reference other connectors like S3.
	// We try to extract those and return them here.
	// We will in most error cases just return nil and let errors be handled during source ingestion.

	sql, ok := src["sql"].(string)
	if !ok {
		return nil, nil
	}

	ast, err := duckdbsql.Parse(sql)
	if err != nil {
		return nil, nil
	}

	res := make([]string, 0)

	refs := ast.GetTableRefs()
	for _, ref := range refs {
		if len(ref.Paths) == 0 {
			continue
		}

		uri, err := url.Parse(ref.Paths[0])
		if err != nil {
			return nil, err
		}

		switch uri.Scheme {
		case "s3", "azure":
			res = append(res, uri.Scheme)
		case "gs":
			res = append(res, "gcs")
		default:
			// Ignore
		}
	}

	return res, nil
}

type connection struct {
	instanceID    string
	connectorName string
	// do not use directly it can also be nil or closed
	// use acquireOLAPConn/acquireMetaConn for select and acquireDB for write queries
	db rduckdb.DB
	// driverConfig is input config passed during Open
	driverConfig map[string]any
	driverName   string
	// config is parsed configs
	config   *config
	logger   *zap.Logger
	activity *activity.Client
	storage  *storage.Client
	remote   *blob.Bucket
	// This driver may issue both OLAP and "meta" queries (like catalog info) against DuckDB.
	// Meta queries are usually fast, but OLAP queries may take a long time. To enable predictable parallel performance,
	// we gate queries with semaphores that limits the number of concurrent queries of each type.
	// The metaSem allows 1 query at a time and the olapSem allows cfg.PoolSize-1 queries at a time.
	// When cfg.PoolSize is 1, we set olapSem to still allow 1 query at a time.
	// This creates contention for the same connection in database/sql's pool, but its locks will handle that.
	metaSem *semaphore.Weighted
	olapSem *priorityqueue.Semaphore
	// The OLAP interface additionally provides an option to limit the number of long-running queries, as designated by the caller.
	// longRunningSem enforces this limitation.
	longRunningSem *semaphore.Weighted
	// If DuckDB encounters a fatal error, all queries will fail until the DB has been reopened.
	// When dbReopen is set to true, dbCond will be used to stop acquisition of new connections,
	// and then when dbConnCount becomes 0, the DB will be reopened and dbReopen set to false again.
	// When dbReopenPending is set to true, the DB will be reopened the next time dbConnCount becomes 0, without stopping acquisition of new connections.
	// dbReopening is set while the reopen runs, which it does without holding dbCond.L, so that waiting acquires can stop when their context is cancelled.
	// If the reopen fails, dbErr will be set and connection acquires will return it until a retry of the reopen succeeds (see acquireDB).
	dbConnCount     int
	dbCond          *sync.Cond
	dbReopen        bool
	dbReopenPending bool
	dbReopening     bool
	dbErr           error
	dbErrAt         time.Time
	// Without host access, DuckDB's access is restricted to allowedLocations, which are evaluated when a database opens (see restrictedAccess).
	// openedDirs and openedFiles are the locations when the DB was last opened. When they change, the DB is reopened (see checkAllowedLocations).
	// checkedCheckouts is the checkoutsVersion when the locations were last checked.
	// allowedLocations and checkoutsVersion are nil with host access.
	locationsMu        sync.Mutex
	allowedLocations   func() ([]string, []string, error)
	checkoutsVersion   func() string
	openedDirs         []string
	openedFiles        []string
	checkedCheckouts   string
	locationsCheckedAt time.Time
	// writeExtensions are the restrictedExtensions that writes to rduckdb have needed so far (see writeExtensionLoads).
	writeExtensionsMu sync.Mutex
	writeExtensions   []string
	// State for maintaining connection acquire times, which enables periodically checking for hanging DuckDB queries (we have previously seen deadlocks in DuckDB).
	connTimesMu    sync.Mutex
	nextConnID     int
	connTimes      map[int]time.Time
	hangingConnErr error
	// Cancellable context to control internal processes like emitting the stats
	ctx    context.Context
	cancel context.CancelFunc
	// registration should be unregistered on close
	registration metric.Registration
}

var _ drivers.OLAPStore = &connection{}

// Ping implements drivers.Handle.
func (c *connection) Ping(ctx context.Context) error {
	conn, rel, err := c.acquireMetaConn(ctx)
	if err != nil {
		return err
	}
	err = conn.PingContext(ctx)
	_ = rel()
	c.connTimesMu.Lock()
	defer c.connTimesMu.Unlock()
	return errors.Join(err, c.hangingConnErr)
}

// Driver implements drivers.Handle.
func (c *connection) Driver() string {
	return c.driverName
}

// Config used to open the Connection
func (c *connection) Config() map[string]any {
	return maps.Clone(c.driverConfig)
}

// Close implements drivers.Handle.
func (c *connection) Close() error {
	c.cancel()
	_ = c.registration.Unregister()
	if c.remote != nil {
		_ = c.remote.Close()
	}
	if c.db != nil {
		return c.db.Close()
	}
	return nil
}

// AsRegistry Registry implements drivers.Handle.
func (c *connection) AsRegistry() (drivers.RegistryStore, bool) {
	return nil, false
}

// AsCatalogStore Catalog implements drivers.Handle.
func (c *connection) AsCatalogStore(instanceID string) (drivers.CatalogStore, bool) {
	return nil, false
}

// AsRepoStore Repo implements drivers.Handle.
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

// AsOLAP OLAP implements drivers.Handle.
func (c *connection) AsOLAP(instanceID string) (drivers.OLAPStore, bool) {
	return c, true
}

// AsInformationSchema implements drivers.Handle.
func (c *connection) AsInformationSchema() (drivers.InformationSchema, bool) {
	return c, true
}

// AsObjectStore implements drivers.Handle.
func (c *connection) AsObjectStore() (drivers.ObjectStore, bool) {
	return nil, false
}

// AsModelExecutor implements drivers.Handle.
func (c *connection) AsModelExecutor(instanceID string, opts *drivers.ModelExecutorOptions) (drivers.ModelExecutor, error) {
	if opts.OutputHandle == c && c.config.Mode != modeReadWrite {
		return nil, fmt.Errorf("model execution is disabled. To enable modeling on this database, set 'mode: readwrite' in your connector configuration. WARNING: This will allow Rill to create and overwrite tables in your database")
	}
	if opts.InputHandle == c && opts.OutputHandle == c {
		return &selfToSelfExecutor{c: c}, nil
	}
	if opts.OutputHandle == c {
		if w, ok := opts.InputHandle.AsWarehouse(); ok {
			return &warehouseToSelfExecutor{c, w}, nil
		}
		if f, ok := opts.InputHandle.AsFileStore(); ok && opts.InputConnector == "local_file" {
			return &localFileToSelfExecutor{c, f}, nil
		}
		switch opts.InputHandle.Driver() {
		case "mysql", "postgres":
			return &sqlStoreToSelfExecutor{c}, nil
		case "https":
			return &httpsToSelfExecutor{c}, nil
		case "motherduck":
			return &mdToSelfExecutor{c}, nil
		}
		if _, ok := opts.InputHandle.AsObjectStore(); ok {
			return &objectStoreToSelfExecutor{c}, nil
		}
	}
	if opts.InputHandle == c {
		if opts.OutputHandle.Driver() == "file" {
			outputProps := &file.ModelOutputProperties{}
			if err := mapstructure.WeakDecode(opts.PreliminaryOutputProperties, outputProps); err != nil {
				return nil, drivers.ErrNotImplemented
			}
			if supportsExportFormat(outputProps.Format, outputProps.Headers) {
				return &selfToFileExecutor{c}, nil
			}
		}
		if _, ok := opts.OutputHandle.AsObjectStore(); ok {
			return &selfToObjectStoreExecutor{c}, nil
		}
	}
	return nil, drivers.ErrNotImplemented
}

// AsModelManager implements drivers.Handle.
func (c *connection) AsModelManager(instanceID string) (drivers.ModelManager, error) {
	if c.config.Mode != modeReadWrite {
		return nil, fmt.Errorf("model execution is disabled. To enable modeling on this database, set 'mode: readwrite' in your connector configuration. WARNING: This will allow Rill to create and overwrite tables in your database")
	}
	return c, nil
}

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

// AsNotifier implements drivers.Handle.
func (c *connection) AsNotifier(properties map[string]any) (drivers.Notifier, error) {
	return nil, drivers.ErrNotNotifier
}

// Migrate implements drivers.Handle.
func (c *connection) Migrate(ctx context.Context) error {
	return nil
}

// MigrationStatus implements drivers.Handle.
func (c *connection) MigrationStatus(ctx context.Context) (int, int, error) {
	return 0, 0, nil
}

// reopenDB opens the DuckDB handle anew. If c.db is already set, it closes the existing handle first.
func (c *connection) reopenDB(ctx context.Context) error {
	// If c.db is already open, close it first
	if c.db != nil {
		err := c.db.Close()
		if err != nil {
			return err
		}
		c.db = nil
	}

	var (
		dbInitQueries     []string
		readDBInitQueries []string
		connInitQueries   []string
		userInitQueries   []string
	)

	if c.driverName == "motherduck" || c.config.isMotherduck() {
		dbInitQueries = append(dbInitQueries,
			"INSTALL 'motherduck'",
			"LOAD 'motherduck'",
		)
		if c.config.Token != "" {
			dbInitQueries = append(dbInitQueries,
				fmt.Sprintf("SET motherduck_token = %s", safeSQLString(c.config.Token)),
			)
		}
	}

	// BootQueries is deprecated. Use InitSQL instead. Retained for backward compatibility.
	if c.config.BootQueries != "" {
		userInitQueries = append(userInitQueries, c.config.BootQueries)
	}
	if c.config.InitSQL != "" {
		userInitQueries = append(userInitQueries, c.config.InitSQL)
	}
	// Unless access is restricted, add custom InitSQL queries before any other (e.g. to override the extensions repository).
	// Otherwise, they run after access has been restricted (see below).
	if !c.config.restrictAccess() {
		dbInitQueries = append(dbInitQueries, userInitQueries...)
	}

	dbInitQueries = append(dbInitQueries, c.commonInitQueries()...)

	dataDir, err := c.storage.DataDir()
	if err != nil {
		return err
	}

	// We want to set preserve_insertion_order=false in hosted environments only (where source data is never viewed directly). Setting it reduces batch data ingestion time by ~40%.
	// Hack: Using AllowHostAccess as a proxy indicator for a hosted environment.
	if !c.config.AllowHostAccess {
		extensionDir, err := extensions.ExtensionsDir()
		if err != nil {
			return err
		}

		dbInitQueries = append(dbInitQueries,
			"SET GLOBAL preserve_insertion_order TO false",
			fmt.Sprintf("SET extension_directory=%s", safeSQLString(extensionDir)),
		)
	}

	// We also restrict DuckDB's access to the instance's own files in hosted environments (see restrictedAccess),
	// unless the connector is exempt (see config.UnrestrictedAccess).
	var restricted *rduckdb.RestrictedAccess
	if c.config.restrictAccess() {
		var extensionLoads []string
		extensionLoads, restricted, err = c.restrictedAccess(userInitQueries)
		if err != nil {
			return err
		}
		// A DuckLake or external DuckDB opens its database once, and so does rduckdb's read database, so they load all the restricted extensions.
		// rduckdb opens a new database for each write, so writes only load the ones they need (see writeExtensionLoads).
		if c.config.hasExternalConfig() {
			dbInitQueries = append(dbInitQueries, extensionLoads...)
		} else {
			readDBInitQueries = extensionLoads
		}

		// Record the locations before opening, so that a change made while opening triggers another reopen instead of being missed.
		scopedDataDir, err := c.instanceScopedDir(dataDir)
		if err != nil {
			return err
		}
		checkouts := checkoutsVersion(scopedDataDir)
		dirs, files, err := restricted.AllowedLocations()
		if err != nil {
			return err
		}
		c.locationsMu.Lock()
		c.allowedLocations = restricted.AllowedLocations
		c.checkoutsVersion = func() string { return checkoutsVersion(scopedDataDir) }
		c.openedDirs = dirs
		c.openedFiles = files
		c.checkedCheckouts = checkouts
		c.locationsCheckedAt = time.Now()
		c.locationsMu.Unlock()
	}

	// Add init SQL if provided
	if c.config.ConnInitSQL != "" {
		connInitQueries = append(connInitQueries, c.config.ConnInitSQL)
	}
	connInitQueries = append(connInitQueries, "SET max_expression_depth TO 250")

	// Create new DB
	if c.config.hasExternalConfig() {
		settings := make(map[string]string)
		maps.Copy(settings, c.config.readSettings())
		maps.Copy(settings, c.config.writeSettings())
		c.db, err = rduckdb.NewGeneric(ctx, &rduckdb.GenericOptions{
			Path:               c.config.Path,
			Attach:             c.config.Attach,
			DBName:             c.config.DatabaseName,
			SchemaName:         c.config.SchemaName,
			ReadOnlyMode:       c.config.Mode == modeReadOnly,
			LocalDataDir:       dataDir,
			LocalCPU:           c.config.CPU,
			LocalMemoryLimitGB: c.config.MemoryLimitGB,
			Settings:           settings,
			DBInitQueries:      dbInitQueries,
			ConnInitQueries:    connInitQueries,
			RestrictedAccess:   restricted,
			// DuckLakes with a catalog in Postgres or MySQL can only be attached before access is restricted.
			AttachBeforeRestriction: networkCatalogAttachRegex.MatchString(c.config.Attach),
			Logger:                  c.logger,
			OtelAttributes:          []attribute.KeyValue{attribute.String("instance_id", c.instanceID)},
		})
		if err != nil {
			// Without host access, the connector's init SQL runs after a catalog in Postgres or MySQL is attached (see restrictedAccess),
			// so secrets it creates don't apply to the catalog's connection.
			if restricted != nil && len(userInitQueries) > 0 && strings.Contains(err.Error(), "error attaching external db") {
				return fmt.Errorf("%w (in Rill Cloud, `init_sql` runs after the DuckLake catalog is attached, so secrets it creates do not apply to it: set the catalog's credentials in `attach` instead, for example with password={{ .env.KEY }})", err)
			}
			return err
		}
		return nil
	}
	c.db, err = rduckdb.NewDB(ctx, &rduckdb.DBOptions{
		LocalPath:         dataDir,
		Remote:            c.remote,
		CPU:               c.config.CPU,
		MemoryLimitGB:     c.config.MemoryLimitGB,
		ReadWriteRatio:    c.config.ReadWriteRatio,
		ReadSettings:      c.config.readSettings(),
		WriteSettings:     c.config.writeSettings(),
		DBInitQueries:     dbInitQueries,
		ReadDBInitQueries: readDBInitQueries,
		ConnInitQueries:   connInitQueries,
		RestrictedAccess:  restricted,
		LogQueries:        c.config.LogQueries,
		Logger:            c.logger,
		OtelAttributes:    []attribute.KeyValue{attribute.String("instance_id", c.instanceID)},
	})
	return err
}

// commonInitQueries returns the queries that install and load the extensions every database of the handle loads, and set its global settings.
func (c *connection) commonInitQueries() []string {
	qrys := []string{
		"INSTALL 'json'",
		"INSTALL 'icu'",
		"INSTALL 'parquet'",
		"INSTALL 'httpfs'",
		"LOAD 'json'",
		"LOAD 'icu'",
		"LOAD 'parquet'",
		"LOAD 'httpfs'",
	}
	// Some extensions open files themselves, ignoring the restriction on DuckDB's access in hosted environments (see restrictedAccess),
	// so they are only available when access is not restricted:
	// the sqlite extension opens SQLite files anywhere,
	// and the spatial extension's GDAL readers open the files and URLs that a file refers to, such as the sources of a VRT file,
	// whatever the file is named, so ST_Read and plain FROM 'file.gpkg' scans could read any host file.
	if !c.config.restrictAccess() {
		qrys = append(qrys, "INSTALL 'sqlite'", "LOAD 'sqlite'", "INSTALL 'spatial'", "LOAD 'spatial'")
	}
	return append(qrys,
		"SET GLOBAL timezone='UTC'",
		"SET GLOBAL old_implicit_casting = true", // Implicit Cast to VARCHAR
	)
}

// acquireMetaConn gets a connection from the pool for "meta" queries like catalog and information schema (i.e. fast queries).
// It returns a function that puts the connection back in the pool (if applicable).
func (c *connection) acquireMetaConn(ctx context.Context) (*sqlx.Conn, func() error, error) {
	// Try to get conn from context (means the call is wrapped in WithConnection)
	conn := connFromContext(ctx)
	if conn != nil {
		return conn, func() error { return nil }, nil
	}

	// Acquire semaphore
	err := c.metaSem.Acquire(ctx, 1)
	if err != nil {
		return nil, nil, err
	}

	// Get new conn
	conn, releaseConn, err := c.acquireReadConnection(ctx)
	if err != nil {
		c.metaSem.Release(1)
		return nil, nil, err
	}

	// Build release func
	release := func() error {
		err := releaseConn()
		c.metaSem.Release(1)
		return err
	}

	return conn, release, nil
}

// acquireOLAPConn gets a connection from the pool for OLAP queries (i.e. slow queries).
// It returns a function that puts the connection back in the pool (if applicable).
func (c *connection) acquireOLAPConn(ctx context.Context, priority int, longRunning bool) (*sqlx.Conn, func() error, error) {
	// Try to get conn from context (means the call is wrapped in WithConnection)
	conn := connFromContext(ctx)
	if conn != nil {
		return conn, func() error { return nil }, nil
	}

	// Acquire long-running semaphore if applicable
	if longRunning {
		err := c.longRunningSem.Acquire(ctx, 1)
		if err != nil {
			return nil, nil, err
		}
	}

	// Acquire semaphore
	err := c.olapSem.Acquire(ctx, priority)
	if err != nil {
		if longRunning {
			c.longRunningSem.Release(1)
		}
		return nil, nil, err
	}

	// Get new conn
	conn, releaseConn, err := c.acquireReadConnection(ctx)
	if err != nil {
		c.olapSem.Release()
		if longRunning {
			c.longRunningSem.Release(1)
		}
		return nil, nil, err
	}

	// Build release func
	release := func() error {
		err := releaseConn()
		c.olapSem.Release()
		if longRunning {
			c.longRunningSem.Release(1)
		}
		return err
	}

	return conn, release, nil
}

// acquireReadConnection is a helper function to acquire a read connection from rduckdb.
// Do not use this function directly for OLAP queries. Use acquireOLAPConn, acquireMetaConn instead.
func (c *connection) acquireReadConnection(ctx context.Context) (*sqlx.Conn, func() error, error) {
	// Catch changes to the allowed locations that no write follows, such as a repo sync that adds a file read by an existing view.
	c.checkAllowedLocations(false)

	db, releaseDB, err := c.acquireDB(ctx)
	if err != nil {
		return nil, nil, err
	}

	conn, releaseConn, err := db.AcquireReadConnection(ctx)
	if err != nil {
		_ = releaseDB()
		return nil, nil, err
	}

	release := func() error {
		err := releaseConn()
		return errors.Join(err, releaseDB())
	}
	return conn, release, nil
}

// acquireWriteDB is acquireDB for writes.
// It first checks whether the locations DuckDB can access have changed since it was opened (see checkAllowedLocations),
// so that the write, and later reads of the tables and views it creates, can access them.
func (c *connection) acquireWriteDB(ctx context.Context) (rduckdb.DB, func() error, error) {
	c.checkAllowedLocations(true)
	return c.acquireDB(ctx)
}

// reopenRetryInterval is the minimum time between a failed reopen of the DB and the next attempt (see acquireDB).
var reopenRetryInterval = 10 * time.Second

// acquireDB returns rduckDB handle.
// acquireDB implements the connection tracking and DB reopening logic described in the struct definition for connection.
// While a reopen is scheduled, it waits for it until ctx is cancelled.
// If the last reopen failed, it returns its error, or retries it once reopenRetryInterval has passed.
// It should not be used directly for select queries. For select queries use acquireOLAPConn and acquireMetaConn.
// It should only be used for write queries.
func (c *connection) acquireDB(ctx context.Context) (rduckdb.DB, func() error, error) {
	// Wake up the wait below when ctx is cancelled.
	stop := context.AfterFunc(ctx, func() {
		c.dbCond.L.Lock()
		defer c.dbCond.L.Unlock()
		c.dbCond.Broadcast()
	})
	defer stop()

	c.dbCond.L.Lock()
	for {
		if c.dbErr != nil {
			// No connection is in use after a failed reopen, since acquires return the error.
			if time.Since(c.dbErrAt) < reopenRetryInterval {
				err := c.dbErr
				c.dbCond.L.Unlock()
				return nil, nil, err
			}
			c.logger.Info("retrying reopen of DuckDB")
			c.dbErr = nil
			c.dbReopen = true
			c.triggerReopen()
		}
		if !c.dbReopen {
			break
		}
		if err := ctx.Err(); err != nil {
			c.dbCond.L.Unlock()
			return nil, nil, err
		}
		c.dbCond.Wait()
	}

	c.dbConnCount++
	db := c.db
	c.dbCond.L.Unlock()

	c.connTimesMu.Lock()
	connID := c.nextConnID
	c.nextConnID++
	c.connTimes[connID] = time.Now()
	c.connTimesMu.Unlock()

	release := func() error { //nolint:unparam // Matches the release functions it is joined with.
		c.connTimesMu.Lock()
		delete(c.connTimes, connID)
		c.connTimesMu.Unlock()
		c.dbCond.L.Lock()
		c.dbConnCount--
		if c.dbConnCount == 0 && (c.dbReopen || c.dbReopenPending) {
			c.dbReopen = true
			c.triggerReopen()
		}
		c.dbCond.L.Unlock()
		return nil
	}
	return db, release, nil
}

// triggerReopen reopens the DB in the background. It must be called with dbCond.L held, dbReopen set and no connection in use.
// The reopen runs without holding dbCond.L, so that acquireDB can stop waiting for it when its context is cancelled;
// dbReopen stays set until it is done, so no connection is acquired in the meantime.
func (c *connection) triggerReopen() {
	go func() {
		c.dbCond.L.Lock()
		if !c.dbReopen || c.dbReopening || c.dbConnCount != 0 {
			c.logger.Error("triggerReopen called but should not reopen", zap.Bool("dbReopen", c.dbReopen), zap.Bool("dbReopening", c.dbReopening), zap.Int("dbConnCount", c.dbConnCount))
			c.dbCond.L.Unlock()
			return
		}
		c.dbReopening = true
		c.dbReopenPending = false
		c.dbCond.L.Unlock()

		err := c.reopenDB(c.ctx)

		c.dbCond.L.Lock()
		defer c.dbCond.L.Unlock()
		c.dbReopening = false
		c.dbReopen = false
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				c.logger.Error("reopen of DuckDB failed - queries will fail until a retry succeeds", zap.Error(err), zap.Duration("retry_after", reopenRetryInterval))
			}
			c.dbErrAt = time.Now()
		}
		c.dbErr = err
		c.dbCond.Broadcast()
	}()
}

// allowedLocationsCheckInterval is the minimum time between checks of the allowed locations on reads,
// unless Git has updated a checkout since the last check (see checkAllowedLocations).
var allowedLocationsCheckInterval = 10 * time.Second

// checkAllowedLocations schedules a reopen of the DB if the locations that DuckDB can access without host access have changed since it was opened.
// DuckDB fixes its allowed locations when a database opens, and they include the entries at the root of the project's Git checkout (see allowedLocations).
// rduckdb opens a new database for each write, but its read handle (and the handle of a DuckLake or external DuckDB) stays open,
// so without a reopen, reads of a view over a directory or file added to the checkout's root would fail,
// and reads could still write through a symlink that Git checked out into an allowed directory.
//
// Unless write is set, it checks only when Git has updated a checkout since the last check (which is cheap to detect),
// and otherwise at most once per allowedLocationsCheckInterval, which catches other changes, such as files that the runtime adds.
//
// When the change takes away access to something that is still on disk (such as a directory that now contains a symlink),
// the reopen must happen before other queries run, so acquireDB waits for the queries in progress to finish and for the reopen.
// Otherwise it only adds locations, and the reopen waits until no query is running, so that queries don't wait behind long-running ones such as model builds.
// A write to a DuckLake or external DuckDB waits for the reopen in either case, since the write runs on the database that is reopened.
func (c *connection) checkAllowedLocations(write bool) {
	c.locationsMu.Lock()
	if c.allowedLocations == nil {
		c.locationsMu.Unlock()
		return
	}
	allowedLocations, checkoutsVersion, openedDirs, openedFiles, checkedCheckouts, checkedAt := c.allowedLocations, c.checkoutsVersion, c.openedDirs, c.openedFiles, c.checkedCheckouts, c.locationsCheckedAt
	c.locationsMu.Unlock()

	checkouts := checkoutsVersion()
	if !write && checkouts == checkedCheckouts && time.Since(checkedAt) < allowedLocationsCheckInterval {
		return
	}
	c.locationsMu.Lock()
	c.checkedCheckouts = checkouts
	c.locationsCheckedAt = time.Now()
	c.locationsMu.Unlock()

	dirs, files, err := allowedLocations()
	if err != nil {
		c.logger.Warn("duckdb: failed to check the allowed locations", zap.Error(err))
		return
	}
	if slices.Equal(dirs, openedDirs) && slices.Equal(files, openedFiles) {
		return
	}
	wait := write && c.config.hasExternalConfig() || revokesExisting(openedDirs, dirs) || revokesExisting(openedFiles, files)

	c.dbCond.L.Lock()
	defer c.dbCond.L.Unlock()
	if c.dbReopen || c.dbErr != nil || c.dbReopenPending && !wait {
		return
	}
	c.logger.Info("duckdb: the locations DuckDB can access have changed - scheduling reopen of DuckDB", zap.Bool("wait", wait))
	if wait || c.dbConnCount == 0 {
		c.dbReopen = true
	} else {
		c.dbReopenPending = true
	}
	if c.dbConnCount == 0 {
		c.triggerReopen()
	}
}

// checkErr marks the DB for reopening if the error is an internal DuckDB error.
// In all other cases, it just proxies the err.
// It should be wrapped around errors returned from DuckDB queries. **It must be called while still holding an acquired DuckDB connection.**
func (c *connection) checkErr(err error) error {
	if err != nil {
		if strings.HasPrefix(err.Error(), "INTERNAL Error:") || strings.HasPrefix(err.Error(), "FATAL Error") || strings.Contains(err.Error(), "TransactionContext Error: Current transaction is aborted") {
			c.dbCond.L.Lock()
			defer c.dbCond.L.Unlock()
			c.dbReopen = true
			c.logger.Error("encountered internal DuckDB error - scheduling reopen of DuckDB", zap.Error(err))
		}
	}
	return err
}

// Periodically collects stats using pragma_database_size() and emits as activity events
// nolint
func (c *connection) periodicallyEmitStats(d time.Duration) {
	if c.activity == nil {
		// Activity client isn't set, there is no need to report stats
		return
	}

	statTicker := time.NewTicker(d)
	for {
		select {
		case <-statTicker.C:
			estimatedDBSize := c.estimateSize(c.ctx)
			c.activity.RecordMetric(c.ctx, "duckdb_estimated_size_bytes", float64(estimatedDBSize))
		case <-c.ctx.Done():
			statTicker.Stop()
			return
		}
	}
}

// maxAcquiredConnDuration is the maximum duration a connection can be held for before we consider it potentially hanging/deadlocked.
const maxAcquiredConnDuration = 3 * time.Hour

// periodicallyCheckConnDurations periodically checks the durations of all acquired connections and logs a warning if any have been held for longer than maxAcquiredConnDuration.
func (c *connection) periodicallyCheckConnDurations(d time.Duration) {
	connDurationTicker := time.NewTicker(d)
	defer connDurationTicker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-connDurationTicker.C:
			c.connTimesMu.Lock()
			var connErr error
			for connID, connTime := range c.connTimes {
				if time.Since(connTime) > maxAcquiredConnDuration {
					connErr = fmt.Errorf("duckdb: a connection has been held for longer than the maximum allowed duration")
					c.logger.Error("duckdb: a connection has been held for longer than the maximum allowed duration", zap.Int("conn_id", connID), zap.Duration("duration", time.Since(connTime)))
				}
			}
			c.hangingConnErr = connErr
			c.connTimesMu.Unlock()
		}
	}
}

// revokesExisting reports whether a location in opened that is not in current still exists on disk.
// A location that was removed does not need to be revoked right away: DuckDB can only recreate it.
func revokesExisting(opened, current []string) bool {
	for _, loc := range opened {
		if slices.Contains(current, loc) {
			continue
		}
		if _, err := os.Lstat(loc); err == nil {
			return true
		}
	}
	return false
}
