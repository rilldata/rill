package rduckdb

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/jmoiron/sqlx"
)

// RestrictedAccess confines a DuckDB database to a set of local directories, local files and remote URL prefixes.
//
// DuckDB enforces it: rduckdb sets DuckDB's allowed_directories and allowed_paths and then disables enable_external_access,
// so DuckDB checks every file, glob, COPY, ATTACH and remote read, wherever it appears in a query.
// Once external access is disabled, DuckDB refuses to re-enable it or to change the allowed directories and paths,
// so queries that run later cannot undo the restriction.
//
// DuckDB also refuses to load extensions once access is restricted.
// The queries that run before the restriction (DBInitQueries and UnrestrictedInitQueries) must load every extension later queries need.
//
// Some extensions do their own file access instead of going through DuckDB, and are not confined by it.
// For example, the sqlite extension can open SQLite files anywhere, so it must not be loaded.
//
// Allowed remote prefixes (such as "https://") do not restrict which hosts DuckDB connects to.
// So after the Settings, which should send DuckDB's requests through a proxy that refuses internal hosts,
// rduckdb locks DuckDB's configuration, except for allowedSettings, so that queries cannot point the requests elsewhere.
// It also refuses queries that could create secrets that do (see CheckRestrictedQuery).
type RestrictedAccess struct {
	// AllowedLocations returns the local directories and remote URL prefixes (such as "s3://") that queries can read and write,
	// and individual local files outside those directories that queries can read and write.
	// It is called each time a database is opened (for example, for each write), so that the lists can follow changes on disk.
	AllowedLocations func() (dirs, files []string, err error)
	// SecretDirectory is where DuckDB looks for persistent secrets. It is required, and must be outside the allowed directories.
	// rduckdb loads persistent secrets before it restricts access, and queries cannot create persistent secrets afterwards.
	// Otherwise, a query could persist a secret that DuckDB applies to the next database's trusted queries, which run before the restriction:
	// for example, a default Postgres secret that sets libpq's sslkeylogfile, which makes libpq write to any file.
	SecretDirectory string
	// CertificateDirectory is the only directory from which connection strings attached before the restriction may read certificate files,
	// such as libpq's sslcert (see NormalizePostgresConnectionString). If empty, they cannot reference certificate files.
	CertificateDirectory string
	// Settings are DuckDB settings to set globally once access is restricted, before the configuration is locked,
	// such as the proxy for DuckDB's HTTP requests.
	// Settings that do not exist are skipped: they belong to extensions that are not loaded, which DuckDB refuses to load once access is restricted.
	// A database that shares its DuckDB instance with one opened earlier skips them all, since the instance is already configured and locked.
	Settings map[string]string
	// InitQueries are run each time a database is opened, after access has been restricted and the configuration locked.
	// Unlike DBInitQueries, they may contain untrusted SQL, such as SQL provided by a project.
	InitQueries []string
}

// Databases opened at the same path share a DuckDB instance (duckdb-go caches instances by path),
// so restrictions are serialized, and restrictions records the restriction of the latest instance at each shareable path.
// A path has at most one live instance, so each restriction of a new instance replaces the previous record.
var (
	restrictMu   sync.Mutex
	restrictions = map[string]restrictionRecord{}
)

type restrictionRecord struct {
	// requested is the locations requested: sqlStringList of the directories, then of the files.
	requested string
	// reported is the locations as DuckDB reports them, which queries cannot change and which include the instance's own files.
	reported string
}

// apply restricts the database's access, configures and locks it, and then runs the restricted init queries.
// The restriction applies to every connection of the database, not just conn.
func (r *RestrictedAccess) apply(ctx context.Context, conn *sqlx.Conn, sharedPath string) error {
	if err := r.restrict(ctx, conn, sharedPath); err != nil {
		return fmt.Errorf("failed to restrict access: %w", err)
	}
	for _, qry := range r.InitQueries {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return err
		}
	}
	return nil
}

// restrict restricts the access of conn's DuckDB instance, applies the Settings and locks its configuration.
// If sharedPath is set, another database opened at it may have already restricted the shared instance,
// in which case it only checks that the instance is restricted to the same locations and locked, since DuckDB refuses to change them.
// For example, the runtime opens a new handle when a connector's config changes, while the previous one may still be open.
func (r *RestrictedAccess) restrict(ctx context.Context, conn *sqlx.Conn, sharedPath string) error {
	dirs, files, err := r.AllowedLocations()
	if err != nil {
		return err
	}
	want := sqlStringList(dirs) + sqlStringList(files)
	restrictMu.Lock()
	defer restrictMu.Unlock()
	externalAccess, locked, reported, err := restriction(ctx, conn)
	if err != nil {
		return err
	}
	if !externalAccess {
		if sharedPath == "" || restrictions[sharedPath] != (restrictionRecord{requested: want, reported: reported}) {
			return errors.New("another database opened at the same path restricted DuckDB to other locations")
		}
		if !locked {
			return errors.New("another database opened at the same path restricted DuckDB without locking its configuration")
		}
		return nil
	}
	qrys := []string{
		// Load persistent secrets now (see SecretDirectory). DuckDB otherwise loads them on first use, and fails after the restriction.
		// A secret lookup loads them; listing secrets would too, but it also lists the secrets stored in MotherDuck when the motherduck extension is loaded,
		// which makes opening the database depend on MotherDuck's authentication.
		// It is qualified, since a table macro persisted in the database by an earlier query could otherwise shadow it, and run before the restriction.
		"FROM system.main.which_secret('s3://', 's3')",
		fmt.Sprintf("SET allowed_directories = %s", sqlStringList(dirs)),
		fmt.Sprintf("SET allowed_paths = %s", sqlStringList(files)),
		"SET enable_external_access = false",
	}
	for _, qry := range qrys {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return err
		}
	}
	if err := r.configure(ctx, conn); err != nil {
		return err
	}
	if sharedPath != "" {
		_, _, reported, err = restriction(ctx, conn)
		if err != nil {
			return err
		}
		restrictions[sharedPath] = restrictionRecord{requested: want, reported: reported}
	}
	return nil
}

// restriction returns whether conn's DuckDB instance allows external access, whether its configuration is locked, and the locations it allows as DuckDB reports them.
// It qualifies current_setting, since a macro persisted in the database by an earlier query could otherwise shadow it.
func restriction(ctx context.Context, conn *sqlx.Conn) (bool, bool, string, error) {
	var externalAccess, locked bool
	var locations string
	err := conn.QueryRowxContext(ctx, "SELECT system.main.current_setting('enable_external_access'), system.main.current_setting('lock_configuration'), system.main.current_setting('allowed_directories')::VARCHAR || system.main.current_setting('allowed_paths')::VARCHAR").Scan(&externalAccess, &locked, &locations)
	return externalAccess, locked, locations, err
}

// configure applies the Settings to conn's DuckDB instance and then locks its configuration,
// so that queries can only change the allowedSettings. DuckDB refuses to unlock it.
func (r *RestrictedAccess) configure(ctx context.Context, conn *sqlx.Conn) error {
	for name, value := range r.Settings {
		_, err := conn.ExecContext(ctx, fmt.Sprintf("SET GLOBAL %s = %s", safeSQLName(name), safeSQLString(value)))
		if err == nil {
			continue
		}
		// duckdb_settings does not list every alias (such as extension_directory), so check whether the setting exists by reading it.
		var current string
		if conn.QueryRowxContext(ctx, "SELECT system.main.current_setting(?)::VARCHAR", name).Scan(&current) == nil {
			return fmt.Errorf("failed to set %s: %w", name, err)
		}
	}
	// Which settings exist depends on DuckDB's version and the loaded extensions, and DuckDB refuses unknown settings in allowed_configs.
	var known []string
	if err := conn.SelectContext(ctx, &known, "SELECT name FROM system.main.duckdb_settings()"); err != nil {
		return err
	}
	var allowed []string
	for _, name := range known {
		if slices.ContainsFunc(allowedSettings, func(s string) bool { return strings.EqualFold(s, name) }) {
			allowed = append(allowed, name)
		}
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("SET allowed_configs = %s", sqlStringList(allowed))); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, "SET lock_configuration = true")
	return err
}

// allowedSettings are the settings that queries may change once a restricted database's configuration is locked.
// They only affect how DuckDB evaluates queries and uses resources.
// Settings that choose where DuckDB connects or which credentials or files it uses must not be added,
// such as http_proxy, azure_http_proxy, extra_http_headers, ca_cert_file, azure_credential_chain or enable_global_s3_configuration.
// Since it is an allowlist, settings added by new DuckDB versions or extensions stay locked until they are reviewed and added here.
// The schema and search_path settings (which USE changes) are always allowed by DuckDB.
var allowedSettings = []string{
	// Query semantics
	"calendar", "timezone", "default_collation", "default_null_order", "null_order", "default_order",
	"errors_as_json", "explain_output", "ieee_floating_point_ops", "integer_division", "order_by_non_integer_literal",
	"preserve_identifier_case", "scalar_subquery_error_on_multiple_rows", "disable_timestamptz_casts", "binary_as_string",
	"max_expression_depth", "pivot_filter_threshold", "pivot_limit", "enable_macro_dependencies", "enable_view_dependencies",
	"warnings_as_errors", "geometry_always_xy", "ignore_unknown_crs", "json_geometry_format",
	// Resources and performance
	"threads", "worker_threads", "async_threads", "memory_limit", "max_memory", "operator_memory_limit", "max_execution_time",
	"preserve_insertion_order", "checkpoint_threshold", "wal_autocheckpoint", "wal_autocheckpoint_entries", "immediate_transaction_mode",
	"enable_optimizer", "disabled_optimizers", "approximate_join_order_threshold", "asof_loop_join_threshold", "merge_join_threshold",
	"nested_loop_join_threshold", "prefer_range_joins", "dynamic_or_filter_threshold", "perfect_ht_threshold", "ordered_aggregate_threshold",
	"late_materialization_max_rows", "index_scan_max_count", "index_scan_percentage", "partitioned_write_flush_threshold",
	"streaming_buffer_size", "max_streaming_buffer_size", "enable_progress_bar", "progress_bar_time",
	"force_compression", "disabled_compression_methods", "enable_fsst_vectors", "zstd_min_string_length",
	"arrow_large_buffer_size", "arrow_output_list_view", "arrow_output_version",
	// Readers and writers
	"force_download", "auto_fallback_to_full_download", "disable_parquet_prefetching", "parquet_metadata_cache",
	"parquet_prefetch_column_gap", "parquet_use_page_index", "parquet_can_have_nan", "enable_geoparquet_conversion",
	"write_buffer_row_group_count", "write_buffer_row_group_memory_limit",
}

// CheckRestrictedQuery returns an error if query, which runs in a restricted database, calls enable_logging,
// which DuckDB 1.5 runs despite lock_configuration and which can write files on the host,
// or might create a secret
// that sends DuckDB's requests through a proxy of its choice, around the one that refuses internal hosts (see RestrictedAccess),
// or that takes credentials or files from the host, such as its environment, its cloud metadata server or a CLI it runs.
//
// It checks the raw text, without parsing it, so that quoting or comments cannot hide such a secret, and it errs towards refusing:
// it refuses any query that mentions "secret" along with one of refusedSecretWords, even in a string or comment.
// Option names are always literal, so they cannot hide from it.
// DuckDB evaluates an option's value as an expression, so in statements that create secrets, the value of PROVIDER must be a literal.
// DuckDB does not let queries build statements other than SELECT from strings, so a secret's options always appear in the text.
func CheckRestrictedQuery(query string) error {
	if containsFold(query, "enable_logging") {
		return errors.New("enable_logging is not allowed in Rill Cloud: DuckDB's configuration is locked")
	}
	if !containsFold(query, "secret") {
		return nil
	}
	for _, word := range refusedSecretWords {
		if containsFold(query, word) {
			return fmt.Errorf("secrets with %q are not allowed in Rill Cloud: DuckDB's requests go through Rill's proxy, and credentials must be set explicitly", word)
		}
	}
	if containsFold(query, "create") {
		for _, loc := range providerOptionRegex.FindAllStringIndex(query, -1) {
			if !literalProviderOptionRegex.MatchString(query[loc[0]:]) {
				return errors.New("the PROVIDER of a secret must be a literal in Rill Cloud")
			}
		}
	}
	return nil
}

// refusedSecretWords are the words in secret options that CheckRestrictedQuery refuses:
// proxy settings of HTTP and Azure secrets (HTTP_PROXY, PROXY_USER_NAME, ...),
// providers that take credentials from the host, and Azure's client certificate files, which the Azure SDK reads without DuckDB's checks.
var refusedSecretWords = []string{"proxy", "credential_chain", "managed_identity", "workload_identity", "certificate_path"}

var (
	providerOptionRegex        = regexp.MustCompile(`(?i)"?\bprovider\b`)
	literalProviderOptionRegex = regexp.MustCompile(`(?i)^"?provider"?\s+('[^']*'|[a-z_][a-z0-9_]*)\s*[,)]`)
)

// containsFold returns true if s contains substr, ignoring ASCII case.
// DuckDB compares keywords and secret options in ASCII lower case, so other case foldings cannot spell them.
func containsFold(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(substr)], substr) {
			return true
		}
	}
	return false
}

// checkedConnector wraps the connector of a restricted database so that once access is restricted,
// every query on its connections passes CheckRestrictedQuery.
// The queries that the connector's init function runs on new connections do not go through it, so newConnector checks them beforehand.
type checkedConnector struct {
	*duckdb.Connector
	restricted *atomic.Bool
}

func (c checkedConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &checkedConn{Conn: conn.(*duckdb.Conn), restricted: c.restricted}, nil
}

// checkedConn is a connection of a checkedConnector.
type checkedConn struct {
	*duckdb.Conn
	restricted *atomic.Bool
}

var (
	_ driver.ConnPrepareContext = (*checkedConn)(nil)
	_ driver.ExecerContext      = (*checkedConn)(nil)
	_ driver.QueryerContext     = (*checkedConn)(nil)
	_ driver.ConnBeginTx        = (*checkedConn)(nil)
	_ driver.NamedValueChecker  = (*checkedConn)(nil)
)

func (c *checkedConn) Prepare(query string) (driver.Stmt, error) {
	if err := c.check(query); err != nil {
		return nil, err
	}
	return c.Conn.Prepare(query)
}

func (c *checkedConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if err := c.check(query); err != nil {
		return nil, err
	}
	return c.Conn.PrepareContext(ctx, query)
}

func (c *checkedConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := c.check(query); err != nil {
		return nil, err
	}
	return c.Conn.ExecContext(ctx, query, args)
}

func (c *checkedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := c.check(query); err != nil {
		return nil, err
	}
	return c.Conn.QueryContext(ctx, query, args)
}

// check skips the trusted queries that open the database, which run before access is restricted.
func (c *checkedConn) check(query string) error {
	if !c.restricted.Load() {
		return nil
	}
	return CheckRestrictedQuery(query)
}

// newConnector returns the connector for a database at dsn, which checks queries once access is restricted (see checkedConnector).
func newConnector(dsn string, connInit *connInitializer) (driver.Connector, error) {
	if connInit.restricted != nil {
		if err := checkRestrictedQueries(connInit.queries); err != nil {
			return nil, err
		}
		if err := checkRestrictedQueries(connInit.restricted.InitQueries); err != nil {
			return nil, err
		}
	}
	connector, err := duckdb.NewConnector(dsn, connInit.init)
	if err != nil {
		return nil, err
	}
	if connInit.restricted == nil {
		return connector, nil
	}
	return checkedConnector{Connector: connector, restricted: &connInit.ready}, nil
}

// checkRestrictedQueries runs CheckRestrictedQuery on each query.
func checkRestrictedQueries(queries []string) error {
	for _, qry := range queries {
		if err := CheckRestrictedQuery(qry); err != nil {
			return err
		}
	}
	return nil
}

func (r *RestrictedAccess) validate() error {
	if r.AllowedLocations == nil {
		return errors.New("restricted access requires allowed locations")
	}
	if r.SecretDirectory == "" {
		return errors.New("restricted access requires a secret directory")
	}
	return nil
}

// dsnSettings returns settings to pass in the DSN of a restricted database.
// They must be applied before the secret manager is first used, which may happen in the init queries.
func (r *RestrictedAccess) dsnSettings(settings map[string]string) map[string]string {
	res := make(map[string]string, len(settings)+1)
	for k, v := range settings {
		res[k] = v
	}
	res["secret_directory"] = r.SecretDirectory
	return res
}

// connInitializer runs the ConnInitQueries on each new connection of a database.
// When access is restricted, it skips them until the restriction has been applied:
// the connection that initializes the database is opened before then,
// and must run them itself by calling initRestricted once it has restricted access.
type connInitializer struct {
	ctx        context.Context
	queries    []string
	restricted *RestrictedAccess
	// sharedPath is the database's path if another database may open it while this one is open, and so share its DuckDB instance.
	// Writes and generic databases open a new path each time, so it is empty for them.
	sharedPath string
	ready      atomic.Bool
}

func newConnInitializer(ctx context.Context, queries []string, restricted *RestrictedAccess, sharedPath string) *connInitializer {
	ci := &connInitializer{
		ctx:        ctx,
		queries:    queries,
		restricted: restricted,
		sharedPath: sharedPath,
	}
	ci.ready.Store(restricted == nil)
	return ci
}

// init is the connection init function to pass to duckdb.NewConnector.
func (ci *connInitializer) init(execer driver.ExecerContext) error {
	if !ci.ready.Load() {
		return nil
	}
	return ci.run(func(qry string) error {
		_, err := execer.ExecContext(ci.ctx, qry, nil)
		return err
	})
}

// initRestricted restricts the database's access using conn, which must be the connection used to initialize the database,
// and then runs the conn init queries on conn. Connections opened afterwards run the conn init queries themselves.
// It is a no-op if access is not restricted.
func (ci *connInitializer) initRestricted(ctx context.Context, conn *sqlx.Conn) error {
	if ci.restricted == nil {
		return nil
	}
	err := ci.restricted.apply(ctx, conn, ci.sharedPath)
	if err != nil {
		return err
	}
	ci.ready.Store(true)
	return ci.run(func(qry string) error {
		_, err := conn.ExecContext(ctx, qry)
		return err
	})
}

func (ci *connInitializer) run(exec func(qry string) error) error {
	for _, qry := range ci.queries {
		err := exec(qry)
		if err != nil && strings.Contains(err.Error(), "Failed to download extension") {
			// Retry using another mirror. Based on: https://github.com/duckdb/duckdb/issues/9378
			err = exec(qry + " FROM 'http://nightly-extensions.duckdb.org'")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// sqlStringList formats values as a DuckDB list of string literals.
func sqlStringList(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = safeSQLString(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}
