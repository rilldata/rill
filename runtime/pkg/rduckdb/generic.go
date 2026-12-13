package rduckdb

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/XSAM/otelsql"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/pagination"
	"github.com/rilldata/rill/runtime/pkg/sqlstring"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"golang.org/x/sync/semaphore"
)

type generic struct {
	db            *sqlx.DB
	localFileName string // localFileName is the name of the local DuckDB file, used for cleanup.
	logger        *zap.Logger
	writeSem      *semaphore.Weighted

	opts *GenericOptions
}

type GenericOptions struct {
	// Path to the external DuckDB database.
	Path string
	// Attach string allows user to directly pass a DuckDB attach string.
	//  Example syntax : "'ducklake:metadata.ducklake' AS my_ducklake(DATA_PATH 'datafiles1')"
	Attach string
	// DBName is set to the name of the database identified by the Path.
	DBName string
	// SchemaName switches the default schema.
	SchemaName string
	// ReadOnlyMode is set to true if the connection is read-only.
	ReadOnlyMode bool

	// LocalDataDir is the path to the local DuckDB database file.
	LocalDataDir string
	// LocalCPU cores available for the local instance of DB.
	LocalCPU int
	// LocalMemoryLimitGB is the amount of memory available for the local instance of DB.
	LocalMemoryLimitGB int
	// Settings are additional query parameters to be passed when creating local DuckDB instance.
	Settings map[string]string

	// DBInitQueries are run when the database is first created. These are typically global duckdb configurations.
	// They run before access is restricted (see RestrictedAccess), so they must not contain untrusted SQL.
	DBInitQueries []string
	// ConnInitQueries are run when a new connection is created. These are typically local duckdb configurations.
	// When RestrictedAccess is set, they run after access is restricted.
	ConnInitQueries []string
	// RestrictedAccess, if set, confines the database to the allowed locations.
	// It is applied after the DBInitQueries and before any other query, including attaching Path or Attach.
	RestrictedAccess *RestrictedAccess
	// AttachBeforeRestriction attaches Attach before access is restricted.
	// The connection string of the catalog can only reference certificate files in RestrictedAccess.CertificateDirectory.
	// Use it for databases that DuckDB refuses to attach afterwards, such as DuckLake catalogs stored in Postgres or MySQL.
	// So that Attach cannot be used to bypass the restriction, NewGeneric fails before running it
	// unless it only attaches a DuckLake with a Postgres or MySQL catalog, with a limited set of options (see checkNetworkCatalogAttach).
	AttachBeforeRestriction bool

	Logger         *zap.Logger
	OtelAttributes []attribute.KeyValue
}

func (d *GenericOptions) validateAndApplyDefaults() error {
	if d.Path != "" && d.Attach != "" {
		return fmt.Errorf("cannot specify both `path` and `attach`")
	}
	if d.RestrictedAccess != nil {
		if err := d.RestrictedAccess.validate(); err != nil {
			return err
		}
	}
	if d.Settings == nil {
		d.Settings = make(map[string]string)
	}
	if d.LocalMemoryLimitGB > 0 {
		d.Settings["memory_limit"] = fmt.Sprintf("%d bytes", d.LocalMemoryLimitGB*1000*1000*1000)
	}
	if d.LocalCPU > 0 {
		d.Settings["threads"] = strconv.Itoa(d.LocalCPU)
	}
	return nil
}

// NewGeneric creates a duckdb database connection with the given Path.
// It can be used to run OLAP queries on an external local DuckDB database or a duckdb service like MotherDuck.
// Operations like CreateTableAsSelect, RenameTable, MutateTable are not atomic and can fail in the middle.
func NewGeneric(ctx context.Context, opts *GenericOptions) (res DB, dbErr error) {
	opts.Logger.Debug("duckdb: open generic db", observability.ZapCtx(ctx))
	// open the db
	//
	// we create a ephemeral local DuckDB instance and then attach the external database if Path is set.
	// This is to control where wal and tmp files are created.
	// An ephemeral local DuckDB instance is used since the go-duckdb driver caches some state wrt same database path
	// and attaching same motherduck instance leads to issues.
	err := opts.validateAndApplyDefaults()
	if err != nil {
		return nil, err
	}

	localFileName := filepath.Join(opts.LocalDataDir, "main"+uuid.NewString()[:8]+".db")
	// The init queries run for every new connection the pool opens, for as long as the returned DB is in use.
	// So they must not observe cancellation of the caller's ctx, which may be cancelled while the DB is still open.
	connInit := newConnInitializer(context.WithoutCancel(ctx), opts.ConnInitQueries, opts.RestrictedAccess, "")
	settings := opts.Settings
	if opts.RestrictedAccess != nil {
		settings = opts.RestrictedAccess.dsnSettings(settings)
	}
	connector, err := newConnector(dsnForLocalDuckDB(localFileName, settings), connInit)
	if err != nil {
		return nil, err
	}

	spanOptions := otelsql.SpanOptions{
		SpanFilter: func(ctx context.Context, method otelsql.Method, query string, args []driver.NamedValue) bool {
			// log all queries except create secret which can contain sensitive data
			return !createSecretRegex.MatchString(query)
		},
		DisableQuery: true,
	}
	db := sqlx.NewDb(otelsql.OpenDB(connector, otelsql.WithSpanOptions(spanOptions), otelsql.WithAttributesGetter(redactedStatement)), "duckdb")
	defer func() {
		if dbErr != nil && db != nil {
			_ = db.Close()
		}
	}()

	// Initialize the db on a single connection, so that access is restricted on it before any untrusted query runs.
	initConn, err := db.Connx(ctx)
	if err != nil {
		return nil, err
	}
	err = initGeneric(ctx, initConn, connInit, opts)
	if err != nil {
		_ = initConn.Close()
		return nil, err
	}
	if err := initConn.Close(); err != nil {
		return nil, err
	}
	if opts.DBName == "" {
		// find the attached database name
		rows, err := db.QueryxContext(
			ctx,
			`SELECT database_name
			 FROM duckdb_databases()
			 WHERE internal = false -- ignore internal information_schema databases
			   AND (path IS NOT NULL OR database_name = 'memory') -- all databases except the in-memory one should have a path 
			   AND database_name != current_database() AND database_name NOT LIKE '__ducklake_metadata_%'`,
		)
		if err != nil {
			return nil, fmt.Errorf("error getting attached database name: %w. Set property `db_name` in the corresponding connector.yaml", err)
		}
		defer rows.Close()
		for rows.Next() {
			if opts.DBName != "" {
				// more than one attached database, require user to specify db_name
				return nil, fmt.Errorf("multiple attached databases found. Set property `db_name` in the corresponding connector.yaml")
			}
			err = rows.Scan(&opts.DBName)
			if err != nil {
				return nil, fmt.Errorf("error getting attached database name: %w. Set property `db_name` in the corresponding connector.yaml", err)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("error getting attached database name: %w. Set property `db_name` in the corresponding connector.yaml", err)
		}
		if opts.DBName == "" {
			return nil, fmt.Errorf("no attached database found. Set property `db_name` in the corresponding connector.yaml")
		}
	}

	err = otelsql.RegisterDBStatsMetrics(db.DB, otelsql.WithAttributes(opts.OtelAttributes...))
	if err != nil {
		return nil, fmt.Errorf("registering db stats metrics: %w", err)
	}
	return &generic{
		db:            db,
		localFileName: localFileName,
		logger:        opts.Logger,
		writeSem:      semaphore.NewWeighted(1),
		opts:          opts,
	}, nil
}

// initGeneric runs the init queries on conn, the first connection of the database, restricting access if configured, and then attaches the external db.
func initGeneric(ctx context.Context, conn *sqlx.Conn, connInit *connInitializer, opts *GenericOptions) error {
	// run init queries
	for _, qry := range opts.DBInitQueries {
		_, err := conn.ExecContext(ctx, qry)
		if err != nil {
			return err
		}
	}

	// The external db is usually attached after access is restricted since its path is configured by the user.
	attachEarly := opts.RestrictedAccess != nil && opts.AttachBeforeRestriction && opts.Attach != ""
	if attachEarly {
		err := attachBeforeRestriction(ctx, conn, opts.Attach, opts.RestrictedAccess)
		if err != nil {
			return err
		}
	}

	// Restrict access before running any other query.
	err := connInit.initRestricted(ctx, conn)
	if err != nil {
		return err
	}

	// attach the passed external db
	switch {
	case attachEarly:
		// Already attached
	case opts.Path != "":
		if opts.ReadOnlyMode {
			_, err = conn.ExecContext(ctx, fmt.Sprintf("ATTACH %s (READ_ONLY)", safeSQLString(opts.Path)))
		} else {
			_, err = conn.ExecContext(ctx, fmt.Sprintf("ATTACH %s", safeSQLString(opts.Path)))
		}
		if err != nil {
			return fmt.Errorf("error attaching external db: %w", err)
		}
	case opts.Attach != "":
		// attach the database using the attach string
		_, err = conn.ExecContext(ctx, fmt.Sprintf("ATTACH %s", opts.Attach))
		if err != nil {
			return fmt.Errorf("error attaching external db using attach string: %w", err)
		}
	}
	return nil
}

// attachBeforeRestriction runs the attach clause before access is restricted (see GenericOptions.AttachBeforeRestriction).
// The clause comes from the project, so it is checked before it runs (see checkNetworkCatalogAttach).
func attachBeforeRestriction(ctx context.Context, conn *sqlx.Conn, attach string, restricted *RestrictedAccess) error {
	allowedDirs, _, err := restricted.AllowedLocations()
	if err != nil {
		return err
	}
	attach, err = checkNetworkCatalogAttach(attach, allowedDirs, restricted.CertificateDirectory)
	if err != nil {
		return fmt.Errorf("invalid attach clause: %w", err)
	}

	_, err = conn.ExecContext(ctx, "ATTACH "+attach)
	if err != nil {
		return fmt.Errorf("error attaching external db using attach string: %w", err)
	}

	// As a second line of defense, check that it only attached a DuckLake and its catalog.
	var types []string
	err = conn.SelectContext(ctx, &types, "SELECT DISTINCT type FROM duckdb_databases() WHERE NOT internal AND database_name != current_database()")
	if err != nil {
		return err
	}
	for _, typ := range types {
		if typ != "ducklake" && typ != "postgres" && typ != "mysql" {
			return fmt.Errorf("invalid attach clause: attaching %q databases is not allowed", typ)
		}
	}
	return nil
}

// networkCatalogAttachOptions are the DuckLake ATTACH options that an attach clause run before access is restricted may set.
// Options that change the type of the attached database or where its catalog lives (such as TYPE or METADATA_PATH) are not allowed.
var networkCatalogAttachOptions = map[string]bool{
	"CREATE_IF_NOT_EXISTS":    true,
	"DATA_INLINING_ROW_LIMIT": true,
	"DATA_PATH":               true,
	"ENCRYPTED":               true,
	"METADATA_CATALOG":        true,
	"METADATA_SCHEMA":         true,
	"OVERRIDE_DATA_PATH":      true,
	"READ_ONLY":               true,
	"SNAPSHOT_TIME":           true,
	"SNAPSHOT_VERSION":        true,
}

// checkNetworkCatalogAttach checks that attach only attaches a DuckLake whose catalog is stored in Postgres or MySQL,
// and returns the clause to run instead, with the Postgres connection string normalized (see NormalizePostgresConnectionString).
// It accepts a strict subset of DuckDB's syntax:
//
//	'ducklake:postgres:<connection string>' [AS <name>] [(<OPTION> [<value>], ...)]
//
// where values are string, numeric or boolean literals, and DATA_PATH is a remote URL or a path inside allowedDirs.
// The connection string must pass NormalizePostgresConnectionString or CheckMySQLConnectionString, with certificate files inside certDir.
// Anything else, such as a second statement, a TYPE option, a local catalog or a libpq option that writes files, is rejected before it can run.
func checkNetworkCatalogAttach(attach string, allowedDirs []string, certDir string) (string, error) {
	p := &attachParser{s: attach}
	path, ok := p.stringLiteral()
	if !ok {
		return "", errors.New("must start with a quoted path")
	}
	// DuckDB matches the prefixes case-insensitively. The clause that runs uses them in lowercase, so that it runs the way it was checked.
	switch {
	case hasPrefixFold(path, "ducklake:postgres:"):
		dsn, err := NormalizePostgresConnectionString(path[len("ducklake:postgres:"):], certDir)
		if err != nil {
			return "", err
		}
		path = "ducklake:postgres:" + dsn
	case hasPrefixFold(path, "ducklake:mysql:"):
		dsn := path[len("ducklake:mysql:"):]
		if err := CheckMySQLConnectionString(dsn, certDir); err != nil {
			return "", err
		}
		path = "ducklake:mysql:" + dsn
	default:
		return "", errors.New("only DuckLakes with a Postgres or MySQL catalog can be attached")
	}
	rest := p.s[p.i:]
	if p.keyword("AS") {
		if !p.identifier() {
			return "", errors.New("expected a database name after AS")
		}
	}
	if p.symbol('(') {
		for {
			name, ok := p.word()
			if !ok {
				return "", errors.New("expected an option name")
			}
			name = strings.ToUpper(name)
			if !networkCatalogAttachOptions[name] {
				return "", fmt.Errorf("option %q is not allowed", name)
			}
			value, isString := p.optionValue()
			if name == "DATA_PATH" && (!isString || !insideAllowedDirs(value, allowedDirs)) {
				return "", errors.New("DATA_PATH must be a remote URL or a path inside the allowed directories")
			}
			if p.symbol(',') {
				continue
			}
			if p.symbol(')') {
				break
			}
			return "", errors.New("expected ',' or ')' after an option")
		}
	}
	p.skipSpace()
	if p.i != len(p.s) {
		return "", fmt.Errorf("unexpected input at position %d", p.i)
	}
	return safeSQLString(path) + rest, nil
}

// insideAllowedDirs reports whether path is inside one of dirs.
// Remote URL prefixes (such as "s3://") are matched as prefixes, and local paths must be absolute and are compared after cleaning.
func insideAllowedDirs(path string, dirs []string) bool {
	for _, dir := range dirs {
		if strings.Contains(dir, "://") {
			if strings.HasPrefix(path, dir) {
				return true
			}
			continue
		}
		if !filepath.IsAbs(path) {
			continue
		}
		rel, err := filepath.Rel(dir, filepath.Clean(path))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// attachParser is a minimal tokenizer for checkNetworkCatalogAttach.
type attachParser struct {
	s string
	i int
}

func (p *attachParser) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

// stringLiteral parses a single-quoted SQL string, where a quote is escaped by doubling it.
func (p *attachParser) stringLiteral() (string, bool) {
	p.skipSpace()
	if p.i >= len(p.s) || p.s[p.i] != '\'' {
		return "", false
	}
	var b strings.Builder
	for j := p.i + 1; j < len(p.s); j++ {
		if p.s[j] != '\'' {
			b.WriteByte(p.s[j])
			continue
		}
		if j+1 < len(p.s) && p.s[j+1] == '\'' {
			b.WriteByte('\'')
			j++
			continue
		}
		p.i = j + 1
		return b.String(), true
	}
	return "", false
}

// word parses a run of ASCII letters, digits, underscores and dots that starts with a letter, underscore or digit.
func (p *attachParser) word() (string, bool) {
	p.skipSpace()
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '_' || c == '.' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			p.i++
			continue
		}
		break
	}
	return p.s[start:p.i], p.i > start
}

// keyword consumes kw (case-insensitive) if it is the next word.
func (p *attachParser) keyword(kw string) bool {
	start := p.i
	w, ok := p.word()
	if ok && strings.EqualFold(w, kw) {
		return true
	}
	p.i = start
	return false
}

// identifier parses a plain identifier or a double-quoted identifier.
func (p *attachParser) identifier() bool {
	p.skipSpace()
	if p.i < len(p.s) && p.s[p.i] == '"' {
		for j := p.i + 1; j < len(p.s); j++ {
			if p.s[j] != '"' {
				continue
			}
			if j+1 < len(p.s) && p.s[j+1] == '"' {
				j++
				continue
			}
			p.i = j + 1
			return true
		}
		return false
	}
	w, ok := p.word()
	if !ok || strings.Contains(w, ".") {
		return false
	}
	c := w[0]
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// optionValue parses an optional option value: a string literal, a number or a boolean.
// It consumes nothing if the next token is not a value.
func (p *attachParser) optionValue() (value string, isString bool) {
	p.skipSpace()
	start := p.i
	if v, ok := p.stringLiteral(); ok {
		return v, true
	}
	p.i = start
	w, ok := p.word()
	if ok && (strings.EqualFold(w, "true") || strings.EqualFold(w, "false")) {
		return w, false
	}
	if _, err := strconv.ParseFloat(w, 64); ok && err == nil {
		return w, false
	}
	p.i = start
	return "", false
}

// symbol consumes c if it is the next non-space character.
func (p *attachParser) symbol(c byte) bool {
	p.skipSpace()
	if p.i < len(p.s) && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}

// AcquireReadConnection implements DB. In practice this does not enforce that the returned connection is read-only.
func (m *generic) AcquireReadConnection(ctx context.Context) (conn *sqlx.Conn, release func() error, err error) {
	conn, err = m.acquireConn(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("acquire read connection failed: %w", err)
	}
	return conn, conn.Close, nil
}

// Close implements DB.
func (m *generic) Close() error {
	_ = os.RemoveAll(m.localFileName)
	return m.db.Close()
}

// CreateTableAsSelect implements DB.
func (m *generic) CreateTableAsSelect(ctx context.Context, name, query string, opts *CreateTableOptions) (res *TableWriteMetrics, err error) {
	ctx, span := tracer.Start(ctx, "CreateTableAsSelect", trace.WithAttributes(
		attribute.String("name", name),
		attribute.String("query", sqlstring.RedactSecrets(query, sqlstring.LexerStandard)),
		attribute.Bool("view", opts.View),
	))
	defer func() {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}()

	err = m.writeSem.Acquire(ctx, 1)
	if err != nil {
		return nil, err
	}
	defer m.writeSem.Release(1)

	t := time.Now()
	var typ string
	if opts.View {
		typ = "VIEW"
	} else {
		typ = "TABLE"
	}

	conn, err := m.acquireConn(ctx)
	if err != nil {
		return nil, fmt.Errorf("create: acquire connection failed: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()

	if err := m.dropTableUnsafe(ctx, name, conn); err != nil && !errors.Is(err, errNotFound) {
		return nil, fmt.Errorf("create: drop table %q failed: %w", name, err)
	}

	// The database is shared by all writes, so the unrestricted init queries run on the write connection with the database's access restrictions in effect.
	for _, qry := range opts.UnrestrictedInitQueries {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return nil, fmt.Errorf("create: init query failed: %w", err)
		}
	}

	// run user queries
	if opts.BeforeCreateFn != nil {
		err = opts.BeforeCreateFn(ctx, conn)
		if err != nil {
			return nil, fmt.Errorf("create: BeforeCreateFn returned error: %w", err)
		}
	}
	execAfterCreate := func() error {
		if opts.AfterCreateFn == nil {
			return nil
		}
		err = opts.AfterCreateFn(ctx, conn)
		if err != nil {
			return fmt.Errorf("create: AfterCreateFn returned error: %w", err)
		}
		return nil
	}
	_, err = conn.ExecContext(ctx, fmt.Sprintf("CREATE OR REPLACE %s %s AS (%s\n)", typ, safeSQLName(name), query), nil)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("create: create %s %q failed: %w", typ, name, err), execAfterCreate())
	}
	err = execAfterCreate()
	if err != nil {
		return nil, err
	}
	duration := time.Since(t)
	span.SetAttributes(attribute.Float64("query_duration", duration.Seconds()))
	return &TableWriteMetrics{Duration: duration}, nil
}

// DropTable implements DB.
func (m *generic) DropTable(ctx context.Context, name string) (resErr error) {
	ctx, span := tracer.Start(ctx, "DropTable", trace.WithAttributes(attribute.String("name", name)))
	defer func() {
		if resErr != nil {
			span.SetStatus(codes.Error, resErr.Error())
		}
		span.End()
	}()
	err := m.writeSem.Acquire(ctx, 1)
	if err != nil {
		return err
	}
	defer m.writeSem.Release(1)

	conn, err := m.acquireConn(ctx)
	if err != nil {
		return fmt.Errorf("drop: acquire connection failed: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()
	return m.dropTableUnsafe(ctx, name, conn)
}

func (m *generic) dropTableUnsafe(ctx context.Context, name string, conn *sqlx.Conn) (resErr error) {
	var typ string
	tbl, _, err := m.schemaUsingConn(ctx, "", "", name, "", 0, "", conn)
	if err != nil {
		return err
	}
	if len(tbl) == 0 {
		return errNotFound
	}
	if tbl[0].View {
		typ = "VIEW"
	} else {
		typ = "TABLE"
	}
	_, err = conn.ExecContext(ctx, fmt.Sprintf("DROP %s IF EXISTS %s", typ, safeSQLName(name)), nil)
	return err
}

// MutateTable implements DB.
func (m *generic) MutateTable(ctx context.Context, name string, opts *MutateTableOptions, mutateFn func(ctx context.Context, conn *sqlx.Conn) error) (res *TableWriteMetrics, resErr error) {
	ctx, span := tracer.Start(ctx, "MutateTable", trace.WithAttributes(attribute.String("name", name)))
	defer func() {
		if resErr != nil {
			span.SetStatus(codes.Error, resErr.Error())
		}
		span.End()
	}()

	err := m.writeSem.Acquire(ctx, 1)
	if err != nil {
		return nil, err
	}
	defer m.writeSem.Release(1)

	t := time.Now()
	conn, err := m.acquireConn(ctx)
	if err != nil {
		return nil, fmt.Errorf("mutate: acquire connection failed: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()

	// See the note about unrestricted init queries in CreateTableAsSelect.
	if opts != nil {
		for _, qry := range opts.UnrestrictedInitQueries {
			if _, err := conn.ExecContext(ctx, qry); err != nil {
				return nil, fmt.Errorf("mutate: init query failed: %w", err)
			}
		}
	}

	err = mutateFn(ctx, conn)
	if err != nil {
		return nil, fmt.Errorf("mutate: mutate failed: %w", err)
	}

	duration := time.Since(t)
	span.SetAttributes(attribute.Float64("query_duration", duration.Seconds()))
	return &TableWriteMetrics{Duration: duration}, nil
}

// RenameTable implements DB.
func (m *generic) RenameTable(ctx context.Context, oldName, newName string) (resErr error) {
	ctx, span := tracer.Start(ctx, "RenameTable", trace.WithAttributes(attribute.String("old_name", oldName), attribute.String("new_name", newName)))
	defer func() {
		if resErr != nil {
			span.SetStatus(codes.Error, resErr.Error())
		}
		span.End()
	}()

	if strings.EqualFold(oldName, newName) {
		return fmt.Errorf("rename: Table with name %q already exists", newName)
	}
	err := m.writeSem.Acquire(ctx, 1)
	if err != nil {
		return err
	}
	defer m.writeSem.Release(1)

	// check the current type, if it is a view, rename it to a view
	// if it is a table, rename it to a table
	tbl, _, err := m.Schema(ctx, "", "", oldName, "", 0, "")
	if err != nil {
		return err
	}
	if len(tbl) == 0 {
		return fmt.Errorf("rename: Table with name %q does not exist", oldName)
	}

	// acquire a connection
	conn, err := m.acquireConn(ctx)
	if err != nil {
		return fmt.Errorf("rename: acquire connection failed: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()

	// drop new table
	err = m.dropTableUnsafe(ctx, newName, conn)
	if err != nil && !errors.Is(err, errNotFound) {
		return fmt.Errorf("rename: Drop new table %q failed: %w", newName, err)
	}

	var typ string
	if tbl[0].View {
		typ = "VIEW"
	} else {
		typ = "TABLE"
	}

	_, err = conn.ExecContext(ctx, fmt.Sprintf("ALTER %s %s RENAME TO %s", typ, oldName, newName), nil)
	return err
}

// DDL implements DB.
func (m *generic) DDL(ctx context.Context, database, databaseSchema, name string) (string, error) {
	conn, err := m.acquireConn(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()

	var q string
	var args []any
	if database != "" && databaseSchema != "" {
		q = `
			SELECT sql FROM duckdb_tables() WHERE database_name = ? AND schema_name = ? AND table_name = ?
			UNION ALL
			SELECT sql FROM duckdb_views() WHERE database_name = ? AND schema_name = ? AND view_name = ?
		`
		args = []any{database, databaseSchema, name, database, databaseSchema, name}
	} else {
		// Fall back to current_database()/current_schema() to avoid collisions across attached databases.
		q = `
			SELECT sql FROM duckdb_tables() WHERE database_name = current_database() AND schema_name = current_schema() AND table_name = ?
			UNION ALL
			SELECT sql FROM duckdb_views() WHERE database_name = current_database() AND schema_name = current_schema() AND view_name = ?
		`
		args = []any{name, name}
	}

	var sqlStr *string
	err = conn.QueryRowxContext(ctx, q, args...).Scan(&sqlStr)
	if err != nil || sqlStr == nil {
		return "", nil
	}
	return *sqlStr, nil
}

// Schema implements DB.
func (m *generic) Schema(ctx context.Context, database, databaseSchema, name, ilike string, pageSize uint32, pageToken string) ([]*Table, string, error) {
	conn, err := m.acquireConn(ctx)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		_ = conn.Close()
	}()
	return m.schemaUsingConn(ctx, database, databaseSchema, name, ilike, pageSize, pageToken, conn)
}

func (m *generic) schemaUsingConn(ctx context.Context, database, databaseSchema, name, ilike string, pageSize uint32, pageToken string, conn *sqlx.Conn) ([]*Table, string, error) {
	if ilike != "" && name != "" {
		return nil, "", fmt.Errorf("cannot specify both `ilike` and `name`")
	}

	var whereClause string
	var args []any
	// Database filter
	if database != "" {
		whereClause += "WHERE t.table_catalog = ?"
		args = append(args, database)
	} else {
		whereClause += "WHERE t.table_catalog = current_database()"
	}

	// Schema filter
	if databaseSchema != "" {
		whereClause += " AND t.table_schema = ?"
		args = append(args, databaseSchema)
	} else {
		whereClause += " AND t.table_schema = current_schema()"
	}

	if ilike != "" {
		whereClause += " AND t.table_name ilike ?"
		args = append(args, ilike)
	} else if name != "" {
		whereClause += " AND t.table_name = ?"
		args = append(args, name)
	}

	// Add pagination filter
	if pageToken != "" {
		var startAfterName string
		if err := pagination.UnmarshalPageToken(pageToken, &startAfterName); err != nil {
			return nil, "", fmt.Errorf("invalid page token: %w", err)
		}
		whereClause += " AND t.table_name > ?"
		args = append(args, startAfterName)
	}

	q := fmt.Sprintf(`
		SELECT
			coalesce(t.table_catalog, current_database()) AS "database",
			t.table_schema AS "schema",
			t.table_name AS "name",
			t.table_type = 'VIEW' AS "view", 
			array_agg(c.column_name ORDER BY c.ordinal_position) AS "column_names",
			array_agg(c.data_type ORDER BY c.ordinal_position) AS "column_types",
			array_agg(c.is_nullable = 'YES' ORDER BY c.ordinal_position) AS "column_nullable"
		FROM information_schema.tables t
		JOIN information_schema.columns c 
			ON t.table_schema = c.table_schema 
			AND t.table_name = c.table_name
		%s
		GROUP BY ALL
		ORDER BY t.table_name
		LIMIT ?
	`, whereClause)

	limit := pagination.ValidPageSize(pageSize, drivers.DefaultPageSize)
	args = append(args, limit+1)

	var res []*Table
	err := conn.SelectContext(ctx, &res, q, args...)
	if err != nil {
		return nil, "", err
	}

	next := ""
	if len(res) > limit {
		res = res[:limit]
		next = pagination.MarshalPageToken(res[len(res)-1].Name)
	}

	return res, next, nil
}

// Size implements DB.
func (m *generic) Size() int64 {
	// todo: What is the size of the generic database? How to ignore tables which were not created within this project ?
	// Do we even need to track this for generic?
	return 0
}

func (m *generic) acquireConn(ctx context.Context) (*sqlx.Conn, error) {
	conn, err := m.db.Connx(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire connection failed: %w", err)
	}
	if m.opts.DBName != "" {
		_, err = conn.ExecContext(ctx, fmt.Sprintf("USE %s", safeSQLString(m.opts.DBName)))
		if err != nil {
			return nil, fmt.Errorf("acquire connection failed: %w", err)
		}
	}
	if m.opts.SchemaName != "" {
		_, err = conn.ExecContext(ctx, fmt.Sprintf("USE %s", safeSQLString(m.opts.SchemaName)))
		if err != nil {
			return nil, fmt.Errorf("acquire connection failed: %w", err)
		}
	}
	return conn, nil
}

func dsnForLocalDuckDB(path string, settings map[string]string) string {
	if len(settings) == 0 {
		return path
	}
	// Build DuckDB DSN (which should be "path?key=val&...")
	qry := make(url.Values)
	for k, v := range settings {
		qry.Set(k, v)
	}
	return path + "?" + qry.Encode()
}
