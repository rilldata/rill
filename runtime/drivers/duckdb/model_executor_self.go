package duckdb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mitchellh/mapstructure"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/azure"
	"github.com/rilldata/rill/runtime/drivers/gcs"
	"github.com/rilldata/rill/runtime/drivers/https"
	"github.com/rilldata/rill/runtime/drivers/s3"
	"github.com/rilldata/rill/runtime/pkg/duckdbsql"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/globutil"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
	"github.com/rilldata/rill/runtime/pkg/rduckdb"
	"go.uber.org/zap"
)

type selfToSelfExecutor struct {
	c *connection
}

var _ drivers.ModelExecutor = &selfToSelfExecutor{}

func (e *selfToSelfExecutor) Concurrency(desired int) (int, bool) {
	if desired > 1 {
		return 0, false
	}
	return 1, true
}

var createSecretRegex = regexp.MustCompile(`(?i)\bcreate\b(?:\s+\w+)*?\s+secret\b`)

// uriSchemeRegex matches a path that starts with a URI scheme, such as "s3://bucket/key".
var uriSchemeRegex = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)

// errUnscopedSecret is returned by generateSecretSQL for credentials that would be sent to any URL.
var errUnscopedSecret = errors.New("connector credentials are not scoped to specific paths")

func (e *selfToSelfExecutor) Execute(ctx context.Context, opts *drivers.ModelExecuteOptions) (*drivers.ModelResult, error) {
	inputProps := &ModelInputProperties{}
	var warnings []string
	unused, err := mapstructureutil.WeakDecodeWithWarnings(opts.InputProperties, inputProps)
	if err != nil {
		return nil, fmt.Errorf("failed to parse input properties: %w", err)
	}
	if len(unused) > 0 {
		if opts.Env.StrictModelProps {
			return nil, fmt.Errorf("undefined fields in input properties: %q", strings.Join(unused, ", "))
		}
		warnings = append(warnings, fmt.Sprintf("Undefined fields %q in input properties. Will be ignored.", strings.Join(unused, ", ")))
	}
	if err := inputProps.ValidateAndApplyDefaults(); err != nil {
		return nil, fmt.Errorf("invalid input properties: %w", err)
	}

	outputProps := &ModelOutputProperties{}
	unused, err = mapstructureutil.WeakDecodeWithWarnings(opts.OutputProperties, outputProps)
	if err != nil {
		return nil, fmt.Errorf("failed to parse output properties: %w", err)
	}
	if len(unused) > 0 {
		if opts.Env.StrictModelProps {
			return nil, fmt.Errorf("undefined fields in output properties: %q", strings.Join(unused, ", "))
		}
		warnings = append(warnings, fmt.Sprintf("Undefined fields %q in output properties. Will be ignored.", strings.Join(unused, ", ")))
	}
	if err := outputProps.validateAndApplyDefaults(opts, inputProps); err != nil {
		return nil, fmt.Errorf("invalid output properties: %w", err)
	}

	// Merge pre/post exec/ statements and CreateSecretsFromConnectors from output props into input props
	// Ideally pre_exec and post_exec needs to be set in output but for duckdb -> duckdb models they can be set in input props as well.
	if outputProps.PreExec != "" {
		if inputProps.PreExec != "" {
			inputProps.PreExec += "\n;"
		}
		inputProps.PreExec += outputProps.PreExec
	}
	if outputProps.PostExec != "" {
		if inputProps.PostExec != "" {
			inputProps.PostExec = outputProps.PostExec + "\n;" + inputProps.PostExec
		} else {
			inputProps.PostExec = outputProps.PostExec
		}
	}
	if len(outputProps.CreateSecretsFromConnectors) > 0 {
		inputProps.CreateSecretsFromConnectors = append(inputProps.CreateSecretsFromConnectors, outputProps.CreateSecretsFromConnectors...)
	}

	usedModelName := false
	if outputProps.Table == "" {
		outputProps.Table = opts.ModelName
		usedModelName = true
	}

	materialize := opts.Env.DefaultMaterialize
	if outputProps.Materialize != nil {
		materialize = *outputProps.Materialize
	}

	asView := !materialize
	tableName := outputProps.Table

	// Secret already exists if:
	// 1. selfToSelfExecutor called from an explicit connector executor (e.g. model_executor_objectstore_self) that has already set InternalCreateSecretSQL,
	// 2. The user has defined create secret in pre_exec.
	secretAlreadyExists := inputProps.InternalCreateSecretSQL != "" || createSecretRegex.MatchString(inputProps.PreExec)

	var parsedPath string
	var parsedConnectorType string
	var parsedAST *duckdbsql.AST
	// Perform sql parsing only in the following cases:
	// 1. secret not exists already
	// 2. The input connector is DuckDB (other connectors which need secrets have already set it).
	if !secretAlreadyExists && opts.InputConnector == "duckdb" {
		// We donot want to parser sql but there are still some use case where we need to parse the path from SQL
		// 1. if we have gcs connector with native cred, DuckDB doesn't support native GCS credentials(google_credentials_json)
		// 2. if we have s3 connector without region,  DuckDB doesn't support automatic region detection
		// 3. if we have local path
		var ok bool
		if parsedConnectorType, parsedPath, parsedAST, ok = parseRefFromSQL(inputProps.SQL); ok {
			if parsedConnectorType == "local_file" {
				rewrittenSQL, err := e.c.rewriteLocalPaths(ctx, parsedAST, opts.Env.RepoRoot, opts.Env.AllowHostAccess)
				if err != nil {
					return nil, fmt.Errorf("invalid local path: %w", err)
				}
				inputProps.SQL = rewrittenSQL
			}
		}
	}

	connectorSecretsAvailable := make(map[string]bool)
	if !secretAlreadyExists {
		connectorsForSecrets, autoDetected := connectorsForSecrets(inputProps.CreateSecretsFromConnectors, e.c.config.CreateSecretsFromConnectors, opts.Env.Connectors)
		var createSecretSQLs, dropSecretSQLs []string
		for _, connector := range connectorsForSecrets {
			// we donnot need to pass the parsedPath we are using because of s3 region detection
			createSecretSQL, dropSecretSQL, connectorType, err := generateSecretSQL(ctx, opts, connector, parsedPath, nil, autoDetected, e.c.logger)
			if err != nil {
				// Skip creating secrets when:
				// - autoDetected: user didn't explicitly configure the secret container
				// - errGCSUsesNativeCreds: DuckDB doesn't support native GCS credentials
				if autoDetected || errors.Is(err, errGCSUsesNativeCreds) {
					continue
				}

				return nil, fmt.Errorf("failed to create secret for connector %q: %w", connector, err)
			}
			connectorSecretsAvailable[connectorType] = true
			createSecretSQLs = append(createSecretSQLs, createSecretSQL)
			dropSecretSQLs = append(dropSecretSQLs, dropSecretSQL)
		}
		inputProps.InternalCreateSecretSQL = strings.Join(createSecretSQLs, "; ")
		inputProps.InternalDropSecretSQL = strings.Join(dropSecretSQLs, "; ")
	}

	if parsedConnectorType == "gcs" && !connectorSecretsAvailable["gcs"] {
		// rewrite duckdb sql with locally downloaded files
		handle, release, err := opts.Env.AcquireConnector(ctx, parsedConnectorType)
		if err != nil {
			return nil, err
		}
		defer release()
		deleteFiles, err := rewriteDuckDBSQL(ctx, inputProps, handle, parsedPath, parsedAST)
		if err != nil {
			return nil, err
		}
		defer deleteFiles()
	}

	// If host access is allowed, ensure DuckDB has fallback secrets for missing cloud providers.
	// This allows DuckDB to access s3, gcs, azure creds from env if  when no explicit connectors exist.
	if !secretAlreadyExists && opts.Env.AllowHostAccess {
		var fallbackSecrets []string
		var fallbackDrops []string

		// Helper to add a fallback secret for a connector type
		addFallbackSecret := func(connector string) {
			secretName := safeName(fmt.Sprintf("%s__%s__secret", opts.ModelName, connector))
			validation := ", VALIDATION 'none'"
			// azure does not support this property
			if connector == "azure" {
				validation = ""
			}
			fallbackSecrets = append(fallbackSecrets, fmt.Sprintf(`
			CREATE OR REPLACE TEMPORARY SECRET  %s (
			TYPE %s,
			PROVIDER credential_chain%s
			)`, secretName, connector, validation))
			fallbackDrops = append(fallbackDrops, fmt.Sprintf(`DROP SECRET IF EXISTS %s`, secretName))
		}

		// Add missing secrets individually
		if !connectorSecretsAvailable["s3"] {
			addFallbackSecret("s3")
		}
		if !connectorSecretsAvailable["gcs"] {
			addFallbackSecret("gcs")
		}
		if !connectorSecretsAvailable["azure"] {
			addFallbackSecret("azure")
		}
		if len(fallbackSecrets) > 0 {
			if inputProps.InternalCreateSecretSQL != "" {
				inputProps.InternalCreateSecretSQL += "; "
			}
			inputProps.InternalCreateSecretSQL += strings.Join(fallbackSecrets, "; ")

			if inputProps.InternalDropSecretSQL != "" {
				inputProps.InternalDropSecretSQL += "; "
			}
			inputProps.InternalDropSecretSQL += strings.Join(fallbackDrops, "; ")
		}
	}

	// Save the original PreExec so we can restore it later if the query fails
	originalPreExec := inputProps.PreExec
	// Create secrets before the user's pre_exec so that statements like ATTACH can use them.
	if inputProps.InternalCreateSecretSQL != "" {
		inputProps.PreExec = inputProps.InternalCreateSecretSQL
		if originalPreExec != "" {
			inputProps.PreExec += ";\n" + originalPreExec
		}
	}
	duration, err := e.createOrInsertIntoDuckDB(ctx, opts, inputProps, outputProps, tableName, asView)
	if err != nil {
		// On failure, try cleaning up secrets and retry without secrets for anonymous bucket access
		if inputProps.InternalDropSecretSQL != "" && (strings.Contains(err.Error(), "HTTP 403") || strings.Contains(err.Error(), "IO Error") || strings.Contains(err.Error(), "region being set incorrectly")) {
			// Drop secrets before the original PreExec and retry.
			inputProps.PreExec = inputProps.InternalDropSecretSQL
			if originalPreExec != "" {
				inputProps.PreExec += ";\n" + originalPreExec
			}
			var anonymErr error
			duration, anonymErr = e.createOrInsertIntoDuckDB(ctx, opts, inputProps, outputProps, tableName, asView)
			if anonymErr != nil {
				// throwing the original error
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	// Build result props
	resultProps := &ModelResultProperties{
		Table:         tableName,
		View:          asView,
		UsedModelName: usedModelName,
	}
	resultPropsMap := map[string]interface{}{}
	err = mapstructure.WeakDecode(resultProps, &resultPropsMap)
	if err != nil {
		return nil, fmt.Errorf("failed to encode result properties: %w", err)
	}

	// Done
	return &drivers.ModelResult{
		Connector:    opts.OutputConnector,
		Properties:   resultPropsMap,
		Table:        tableName,
		ExecDuration: duration,
		Warnings:     warnings,
	}, nil
}

func (e *selfToSelfExecutor) createOrInsertIntoDuckDB(ctx context.Context, opts *drivers.ModelExecuteOptions, inputProps *ModelInputProperties,
	outputProps *ModelOutputProperties, tableName string, asView bool,
) (time.Duration, error) {
	if !opts.IncrementalRun {
		// Prepare for ingesting into the staging view/table.
		// NOTE: This intentionally drops the end table if not staging changes.
		stagingTableName := tableName
		if opts.Env.StageChanges {
			stagingTableName = stagingTableNameFor(tableName)
		}
		_ = e.c.dropTable(ctx, stagingTableName)

		// When the table is staged under a temporary name, the post_exec is deferred until after the rename
		// so that it runs against the final table name. Otherwise a post_exec referencing the model's own table would fail.
		deferPostExec := stagingTableName != tableName && inputProps.PostExec != ""

		var duration time.Duration
		// Create the table
		if inputProps.Database != "" {
			// special handling for ingesting from an external database
			//
			// not handling incremental use cases since ingesting from an external database is mostly for small,experimental use cases
			if opts.Incremental {
				return 0, fmt.Errorf("`incremental` models are not supported when ingesting data from external db files")
			}
			var err error
			inputProps.Database, err = fileutil.ResolveLocalPath(inputProps.Database, opts.Env.RepoRoot, opts.Env.AllowHostAccess)
			if err != nil {
				return 0, err
			}
			res, err := e.createFromExternalDuckDB(ctx, inputProps, stagingTableName)
			if err != nil {
				_ = e.c.dropTable(ctx, stagingTableName)
				return 0, fmt.Errorf("failed to create model: %w", err)
			}
			duration = res.Duration
		} else {
			createTableOpts := &createTableOptions{
				view:         asView,
				beforeCreate: inputProps.PreExec,
				afterCreate:  inputProps.PostExec,
			}
			if deferPostExec {
				// Defer post_exec until after the staging table is renamed (see deferPostExec above).
				createTableOpts.afterCreate = ""
			}
			if inputProps.InitQueries != "" {
				createTableOpts.initQueries = []string{inputProps.InitQueries}
			}
			res, err := e.c.createTableAsSelect(ctx, stagingTableName, inputProps.SQL, createTableOpts)
			if err != nil {
				_ = e.c.dropTable(ctx, stagingTableName)
				return 0, fmt.Errorf("failed to create model: %w", err)
			}
			duration = res.duration
		}

		// Rename the staging table to the final table name
		if stagingTableName != tableName {
			err := e.c.forceRenameTable(ctx, stagingTableName, asView, tableName)
			if err != nil {
				return 0, fmt.Errorf("failed to rename staged model: %w", err)
			}
		}

		// Run the deferred post_exec against the final table name (see deferPostExec above).
		if deferPostExec {
			if !asView {
				if err := e.c.mutateTable(ctx, tableName, inputProps.PreExec, inputProps.PostExec); err != nil {
					return 0, fmt.Errorf("failed to execute post_exec: %w", err)
				}
				return duration, nil
			}

			// A view holds no data to mutate, so re-create it under its final name with the post_exec applied.
			createTableOpts := &createTableOptions{
				view:         asView,
				beforeCreate: inputProps.PreExec, // okay to run pre_exec again since it should be idempotent and may contain important setup statements like attaches
				afterCreate:  inputProps.PostExec,
			}
			if inputProps.InitQueries != "" {
				createTableOpts.initQueries = []string{inputProps.InitQueries}
			}
			_, err := e.c.createTableAsSelect(ctx, tableName, inputProps.SQL, createTableOpts)
			if err != nil {
				return 0, fmt.Errorf("failed to execute post_exec: %w", err)
			}
		}
		return duration, nil
	}
	// Insert into the table
	insertTableOpts := &InsertTableOptions{
		BeforeInsert:   inputProps.PreExec,
		AfterInsert:    inputProps.PostExec,
		ByName:         false,
		Strategy:       outputProps.IncrementalStrategy,
		UniqueKey:      outputProps.UniqueKey,
		PartitionBy:    outputProps.PartitionBy,
		OnSchemaChange: outputProps.OnSchemaChange,
	}
	if inputProps.InitQueries != "" {
		insertTableOpts.InitQueries = []string{inputProps.InitQueries}
	}
	res, err := e.c.insertTableAsSelect(ctx, tableName, inputProps.SQL, insertTableOpts)
	if err != nil {
		return 0, fmt.Errorf("failed to incrementally insert into table: %w", err)
	}
	return res.duration, nil
}

func (e *selfToSelfExecutor) createFromExternalDuckDB(ctx context.Context, inputProps *ModelInputProperties, tbl string) (*rduckdb.TableWriteMetrics, error) {
	safeDBName := safeName(tbl + "_external_db_")
	safeTempTable := safeName(tbl + "__temp__")
	beforeCreateFn := func(ctx context.Context, conn *sqlx.Conn) error {
		if inputProps.PreExec != "" {
			if _, err := conn.ExecContext(ctx, inputProps.PreExec); err != nil {
				return err
			}
		}

		if _, err := conn.ExecContext(ctx, fmt.Sprintf("ATTACH %s AS %s (READ_ONLY)", safeSQLString(inputProps.Database), safeDBName)); err != nil {
			return err
		}

		var localDB, localSchema string
		if err := conn.QueryRowxContext(ctx, "SELECT current_database(),current_schema();").Scan(&localDB, &localSchema); err != nil {
			return err
		}

		if _, err := conn.ExecContext(ctx, fmt.Sprintf("USE %s;", safeDBName)); err != nil {
			return err
		}

		userQuery := strings.TrimSpace(inputProps.SQL)
		userQuery, _ = strings.CutSuffix(userQuery, ";") // trim trailing semi colon
		query := fmt.Sprintf("CREATE OR REPLACE TABLE %s.%s.%s AS (%s\n);", safeName(localDB), safeName(localSchema), safeTempTable, userQuery)
		_, execErr := conn.ExecContext(ctx, query)
		// revert to localdb and schema before returning
		_, err := conn.ExecContext(ctx, fmt.Sprintf("USE %s.%s;", safeName(localDB), safeName(localSchema)))
		return errors.Join(execErr, err)
	}
	afterCreateFn := func(ctx context.Context, conn *sqlx.Conn) error {
		if inputProps.PostExec != "" {
			if _, err := conn.ExecContext(ctx, inputProps.PostExec); err != nil {
				return err
			}
		}
		_, err := conn.ExecContext(ctx, fmt.Sprintf("DROP TABLE IF EXISTS %s", safeTempTable))
		return err
	}
	db, release, err := e.c.acquireWriteDB(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = release()
	}()
	var res *rduckdb.TableWriteMetrics
	err = e.c.withWriteExtensions(func(extensionLoads []string) error {
		var err error
		res, err = db.CreateTableAsSelect(ctx, tbl, fmt.Sprintf("SELECT * FROM %s", safeTempTable), &rduckdb.CreateTableOptions{
			UnrestrictedInitQueries: extensionLoads,
			BeforeCreateFn:          beforeCreateFn,
			AfterCreateFn:           afterCreateFn,
		})
		return err
	})
	return res, err
}

func parseRefFromSQL(sql string) (string, string, *duckdbsql.AST, bool) {
	// Parse AST
	ast, err := duckdbsql.Parse(sql)
	if err != nil {
		// If we can't parse the SQL just let duckdb run on it and give a sql parse error.
		return "", "", nil, false
	}

	// If there is a single table reference check if it is an object store reference.
	refs := ast.GetTableRefs()
	if len(refs) != 1 {
		return "", "", nil, false
	}
	ref := refs[0]
	// Parse the path as a URL (also works for local paths)
	if len(ref.Paths) == 0 {
		return "", "", nil, false
	}
	path := ref.Paths[0]
	uri, err := url.Parse(path)
	if err != nil {
		// DuckDB reads an invalid URL (e.g. "data/50%.csv") as a local path, unless it has another scheme.
		if uriSchemeRegex.MatchString(path) && !strings.HasPrefix(strings.ToLower(path), "file:") {
			return "", "", nil, false
		}
		return "local_file", path, ast, true
	}

	switch uri.Scheme {
	case "s3", "azure", "gcs", "gs", "http", "https":
		if uri.Scheme == "gs" {
			uri.Scheme = "gcs"
		}
		return uri.Scheme, path, ast, true
	case "", "file":
		// DuckDB reads these as local paths, although url.Parse reads "//x" as a host.
		return "local_file", path, ast, true
	}
	return "", "", nil, false
}

func rewriteDuckDBSQL(ctx context.Context, props *ModelInputProperties, inputHandle drivers.Handle, path string, ast *duckdbsql.AST) (release func(), retErr error) {
	fs, ok := inputHandle.AsObjectStore()
	if !ok {
		return nil, fmt.Errorf("internal error: expected object store connector")
	}

	iter, err := fs.DownloadFiles(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		// closing the iterator deletes the files
		// only delete the files if there was an error
		// the caller will call release once the files are no longer needed
		if retErr != nil {
			_ = iter.Close()
		}
	}()

	// We want to batch all the files to avoid issues with schema compatibility and partition_overwrite inserts.
	// If a user encounters performance issues, we should encourage them to use `partitions:` without `incremental:` to break ingestion into smaller batches.
	iter.SetKeepFilesUntilClose()
	var files []string
	for {
		localFiles, err := iter.Next(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		files = append(files, localFiles...)
	}
	if len(files) == 0 {
		return nil, drivers.ErrNoRows
	}

	// Rewrite the SQL
	props.SQL, err = rewriteSQL(ast, files)
	return func() { _ = iter.Close() }, err
}

func rewriteSQL(ast *duckdbsql.AST, allFiles []string) (string, error) {
	err := ast.RewriteTableRefs(func(table *duckdbsql.TableRef) (*duckdbsql.TableRef, bool) {
		return &duckdbsql.TableRef{
			Paths:      allFiles,
			Function:   table.Function,
			Properties: table.Properties,
			Params:     table.Params,
		}, true
	})
	if err != nil {
		return "", err
	}
	sql, err := ast.Format()
	if err != nil {
		return "", err
	}
	return sql, nil
}

// rewriteLocalPaths rewrites a DuckDB SQL statement such that relative paths become absolute paths relative to the basePath,
// and if allowHostAccess is false, returns an error if any of the paths resolve to a path outside of the basePath.
// Glob patterns are kept, not expanded, so views see later file changes; checkLocalGlob confines them.
func (c *connection) rewriteLocalPaths(ctx context.Context, ast *duckdbsql.AST, basePath string, allowHostAccess bool) (string, error) {
	var resolveErr error
	err := ast.RewriteTableRefs(func(t *duckdbsql.TableRef) (*duckdbsql.TableRef, bool) {
		// DuckDB's sqlite extension is not loaded when access is restricted (see commonInitQueries), so fail with a clearer error than DuckDB's.
		if t.Function == "sqlite_scan" && c.config.restrictAccess() {
			resolveErr = errors.New("reading SQLite files is not supported in Rill Cloud: export the table to a Parquet or CSV file instead")
			return nil, false
		}
		res := make([]string, 0, len(t.Paths))
		for _, p := range t.Paths {
			// DuckDB reads "file:" URIs as local paths; refuse them rather than resolve them the same way.
			if strings.HasPrefix(p, "file:") {
				if !allowHostAccess {
					resolveErr = fmt.Errorf("file URI %q: use a path relative to the project instead", p)
					return nil, false
				}
				res = append(res, p)
				continue
			}

			resolved, err := fileutil.ResolveLocalPath(p, basePath, allowHostAccess)
			if err != nil {
				resolveErr = err
				return nil, false
			}
			res = append(res, resolved)

			// sqlite_scan doesn't expand patterns.
			if allowHostAccess || t.Function == "sqlite_scan" || !strings.ContainsAny(resolved, "*?[") {
				continue
			}
			err = c.checkLocalGlob(ctx, resolved, basePath)
			if err != nil {
				resolveErr = fmt.Errorf("glob pattern %q: %w", p, err)
				return nil, false
			}
		}
		return &duckdbsql.TableRef{
			Function:   t.Function,
			Paths:      res,
			Properties: t.Properties,
			Params:     t.Params,
		}, true
	})
	if resolveErr != nil {
		return "", resolveErr
	}
	if err != nil {
		return "", err
	}

	return ast.Format()
}

// checkLocalGlob returns an error if the pattern, resolved inside root, could match files outside root or in .git.
// DuckDB re-expands it on every run (e.g. view queries), so the pattern must be confined, not just today's matches.
func (c *connection) checkLocalGlob(ctx context.Context, pattern, root string) error {
	rel, err := filepath.Rel(filepath.Clean(root), pattern)
	if err != nil {
		return err
	}

	// DuckDB unescapes "\.." to "..", which lexical checks miss; without backslashes, globs never match "." or "..".
	if filepath.Separator == '/' && strings.ContainsRune(rel, '\\') {
		return errors.New("backslashes are not supported in glob patterns")
	}

	// Don't queue behind OLAP queries.
	conn, release, err := c.acquireMetaConn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = release() }()

	// Git can create files in .git later (e.g. config.lock), so the first element must not be able to match ".git".
	// Repo drivers refuse ".git" deeper down. Ask DuckDB so the match uses its glob syntax.
	first, _, _ := strings.Cut(rel, string(filepath.Separator))
	if strings.ContainsAny(first, "*?[") {
		matchesGit := strings.Contains(first, "**")
		if !matchesGit {
			err := conn.QueryRowxContext(ctx, "SELECT '.git' GLOB ?", first).Scan(&matchesGit)
			if err != nil {
				return c.checkErr(err)
			}
		}
		if matchesGit {
			return fmt.Errorf("its first element %q can match the Git metadata directory; start the pattern with a directory name", first)
		}
	}

	// A handle whose access is restricted confines DuckDB to the checkout's files (see restrictedAccess), which covers every expansion of the pattern.
	// Its allowed directories can lag behind the repo (see checkAllowedLocations), so expanding the pattern here could refuse a new directory.
	if c.config.restrictAccess() {
		return nil
	}

	// Check current matches, which covers symlinks.
	rows, err := conn.QueryxContext(ctx, "SELECT file FROM glob(?)", pattern)
	if err != nil {
		return c.checkErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var f string
		err := rows.Scan(&f)
		if err != nil {
			return err
		}
		err = fileutil.EnsureWithinRoot(f, root)
		if err != nil {
			return fmt.Errorf("it matches %q: %w", filepath.Base(f), err)
		}
	}
	return c.checkErr(rows.Err())
}

// connectorsForSecrets returns the list of connectors to be used for secret creation.
// Priority:
// 1. If the model configuration specifies connector names, use those.
// 2. if duckdb connector configuration specifies connector names, use those
// 3. If neither is configured, automatically detect all connectors of type s3, azure, gcs, or https.
// The boolean return value is true if the list of connectors was automatically detected.
func connectorsForSecrets(modelSecrets, duckdbSecrets []string, allConnectors []*runtimev1.Connector) ([]string, bool) {
	var configuredConnectorsForSecrets []string
	if len(modelSecrets) > 0 {
		configuredConnectorsForSecrets = append(configuredConnectorsForSecrets, modelSecrets...)
	} else if len(duckdbSecrets) > 0 {
		configuredConnectorsForSecrets = append(configuredConnectorsForSecrets, duckdbSecrets...)
	}

	// If no connectors are configured, automatically detect all connectors of type s3, azure, gcs, or https from the project.
	// If a single configured value contains a comma-separated list of connector names, split it into individual entries.
	// Otherwise, return the explicitly configured list of connectors.
	if len(configuredConnectorsForSecrets) == 0 {
		var res []string
		for _, c := range allConnectors {
			if c.Type == "s3" || c.Type == "azure" || c.Type == "gcs" || c.Type == "https" {
				res = append(res, c.Name)
			}
		}
		return res, true
	} else if len(configuredConnectorsForSecrets) == 1 && strings.Contains(configuredConnectorsForSecrets[0], ",") {
		res := strings.Split(configuredConnectorsForSecrets[0], ",")
		for i, s := range res {
			res[i] = strings.TrimSpace(s)
		}
		return res, false
	}
	return configuredConnectorsForSecrets, false
}

// generateSecretSQL returns SQL to create and drop a temporary DuckDB secret for the connector's credentials.
// The optionalAdditionalConfig are model properties that may override the connector's properties, except allow_host_access.
// If requireScope is true, it returns errUnscopedSecret for credentials that would be sent to any URL,
// which callers should use for connectors the model did not select explicitly.
func generateSecretSQL(ctx context.Context, opts *drivers.ModelExecuteOptions, connector, optionalBucketURL string, optionalAdditionalConfig map[string]any, requireScope bool, logger *zap.Logger) (string, string, string, error) {
	handle, release, err := opts.Env.AcquireConnector(ctx, connector)
	if err != nil {
		return "", "", "", err
	}
	defer release()

	safeSecretName := safeName(fmt.Sprintf("%s__%s__secret", opts.ModelName, connector))
	dropSecretSQL := fmt.Sprintf("DROP SECRET IF EXISTS %s", safeSecretName)
	connectorType := handle.Driver()

	switch connectorType {
	case "s3":
		conn, ok := handle.(*s3.Connection)
		if !ok {
			return "", "", "", fmt.Errorf("internal error: expected s3 connector handle")
		}
		s3Config := conn.ParsedConfig()
		err := mapstructure.WeakDecode(optionalAdditionalConfig, s3Config)
		if err != nil {
			return "", "", "", fmt.Errorf("failed to parse s3 config properties: %w", err)
		}
		// Host access is a property of the runtime, which models must not be able to override.
		s3Config.AllowHostAccess = opts.Env.AllowHostAccess
		if s3Config.RoleARN != "" {
			// We need to retrieve temporary credentials and pass it to duckdb inline
			// DuckDB does not support inlining initial key_id and secret used to retrieve temporary credentials
			cfg, err := s3.GetConfigWithTemporaryCredentials(ctx, s3Config, logger)
			if err != nil {
				return "", "", "", fmt.Errorf("failed to get temporary credentials for s3 connector: %w", err)
			}
			s3Config.AccessKeyID = cfg.AccessKeyID
			s3Config.SecretAccessKey = cfg.SecretAccessKey
			s3Config.SessionToken = cfg.SessionToken
			// clear role_arn so that subsequent calls like, to resolve region, do not fetch creds again
			// next partition/model refresh will fetch new temporary credentials if needed
			s3Config.RoleARN = ""
		}
		var sb strings.Builder
		sb.WriteString("CREATE OR REPLACE TEMPORARY SECRET ")
		sb.WriteString(safeSecretName)
		sb.WriteString(" (TYPE S3")
		// workaround for issue : https://github.com/duckdb/duckdb-python/issues/398#issuecomment-4258043324
		sb.WriteString(", URL_STYLE path")

		if s3Config.AccessKeyID != "" {
			fmt.Fprintf(&sb, ", KEY_ID %s, SECRET %s", safeSQLString(s3Config.AccessKeyID), safeSQLString(s3Config.SecretAccessKey))
		} else if s3Config.AllowHostAccess {
			sb.WriteString(", PROVIDER CREDENTIAL_CHAIN, VALIDATION 'none'")
		}

		if s3Config.SessionToken != "" {
			fmt.Fprintf(&sb, ", SESSION_TOKEN %s", safeSQLString(s3Config.SessionToken))
		}
		if s3Config.Endpoint != "" {
			uri, err := url.Parse(s3Config.Endpoint)
			if err == nil && uri.Scheme != "" { // let duckdb raise an error if the endpoint is invalid
				// for duckdb the endpoint should not have a scheme
				s3Config.Endpoint = strings.TrimPrefix(s3Config.Endpoint, uri.Scheme+"://")
				if uri.Scheme == "http" {
					sb.WriteString(", USE_SSL false")
				}
			}
			sb.WriteString(", ENDPOINT ")
			sb.WriteString(safeSQLString(s3Config.Endpoint))
		}
		if s3Config.Region != "" {
			sb.WriteString(", REGION ")
			sb.WriteString(safeSQLString(s3Config.Region))
		} else if optionalBucketURL != "" {
			// DuckDB does not automatically resolve the region as of 1.2.0 so we try to detect and set the region.
			uri, err := globutil.ParseBucketURL(optionalBucketURL)
			if err != nil {
				return "", "", "", fmt.Errorf("failed to parse path %q: %w", optionalBucketURL, err)
			}
			reg, err := s3.BucketRegion(ctx, s3Config, uri.Host, logger)
			if err != nil {
				return "", "", "", err
			}
			sb.WriteString(", REGION ")
			sb.WriteString(safeSQLString(reg))
		}
		writeScope(&sb, s3Config.PathPrefixes)
		sb.WriteRune(')')
		return sb.String(), dropSecretSQL, connectorType, nil
	case "gcs":
		// GCS works via S3 compatibility mode.
		// This means we that gcsConfig.KeyID and gcsConfig.Secret should be set instead of gcsConfig.SecretJSON.
		gcsConnectorProp := handle.Config()
		gcsConfig, err := gcs.NewConfigProperties(gcsConnectorProp)
		if err != nil {
			return "", "", "", fmt.Errorf("failed to load gcs base config: %w", err)
		}
		if err := mapstructure.WeakDecode(optionalAdditionalConfig, gcsConfig); err != nil {
			return "", "", "", fmt.Errorf("failed to parse gcs config properties: %w", err)
		}
		// Host access is a property of the runtime, which models must not be able to override.
		gcsConfig.AllowHostAccess = opts.Env.AllowHostAccess
		// If no credentials are provided we assume that the user wants to use the native credentials
		if gcsConfig.SecretJSON != "" || (gcsConfig.KeyID == "" && gcsConfig.Secret == "") {
			return "", "", "", errGCSUsesNativeCreds
		}
		var sb strings.Builder
		sb.WriteString("CREATE OR REPLACE TEMPORARY SECRET ")
		sb.WriteString(safeSecretName)
		sb.WriteString(" (TYPE GCS")
		if gcsConfig.KeyID != "" {
			fmt.Fprintf(&sb, ", KEY_ID %s, SECRET %s", safeSQLString(gcsConfig.KeyID), safeSQLString(gcsConfig.Secret))
		} else if gcsConfig.AllowHostAccess {
			sb.WriteString(", PROVIDER CREDENTIAL_CHAIN, VALIDATION 'none'")
		}
		writeScope(&sb, gcsConfig.PathPrefixes)
		sb.WriteRune(')')
		return sb.String(), dropSecretSQL, connectorType, nil
	case "azure":
		conn, ok := handle.(*azure.Connection)
		if !ok {
			return "", "", "", fmt.Errorf("internal error: expected azure connector handle")
		}
		azureConfig := conn.ParsedConfig()
		err := mapstructure.WeakDecode(optionalAdditionalConfig, azureConfig)
		if err != nil {
			return "", "", "", fmt.Errorf("failed to parse azure config properties: %w", err)
		}
		// Host access is a property of the runtime, which models must not be able to override.
		azureConfig.AllowHostAccess = opts.Env.AllowHostAccess
		var sb strings.Builder
		sb.WriteString("CREATE OR REPLACE TEMPORARY SECRET ")
		sb.WriteString(safeSecretName)
		sb.WriteString(" (TYPE AZURE")
		// if connection string is set then use that and fall back to env credentials only if host access is allowed and connection string is not set
		connectionString := azureConfig.GetConnectionString()
		if connectionString != "" {
			fmt.Fprintf(&sb, ", CONNECTION_STRING %s", safeSQLString(connectionString))
		} else if azureConfig.AllowHostAccess {
			// duckdb will use default defaultazurecredential https://github.com/Azure/azure-sdk-for-cpp/blob/azure-identity_1.6.0/sdk/identity/azure-identity/README.md#defaultazurecredential
			sb.WriteString(", PROVIDER CREDENTIAL_CHAIN")
		}
		if azureConfig.GetAccount() != "" {
			fmt.Fprintf(&sb, ", ACCOUNT_NAME %s", safeSQLString(azureConfig.GetAccount()))
		}
		writeScope(&sb, azureConfig.PathPrefixes)
		sb.WriteRune(')')
		return sb.String(), dropSecretSQL, connectorType, nil
	case "https":
		httpConfig, err := https.NewConfigProperties(handle.Config())
		if err != nil {
			return "", "", "", fmt.Errorf("failed to load http connector properties: %w", err)
		}
		if err := mapstructure.WeakDecode(optionalAdditionalConfig, httpConfig); err != nil {
			return "", "", "", fmt.Errorf("failed to parse http model properties: %w", err)
		}
		// Without a scope, DuckDB sends the headers to every http(s) URL the model reads.
		if requireScope && len(httpConfig.Headers) > 0 && len(httpConfig.PathPrefixes) == 0 {
			return "", "", "", errUnscopedSecret
		}
		var sb strings.Builder
		sb.WriteString("CREATE OR REPLACE TEMPORARY SECRET ")
		sb.WriteString(safeSecretName)
		sb.WriteString(" (TYPE HTTP")
		if len(httpConfig.Headers) > 0 {
			var headerStrings []string
			for key, value := range httpConfig.Headers {
				headerStrings = append(headerStrings, fmt.Sprintf("%s : %s", safeSQLString(key), safeSQLString(value)))
			}
			fmt.Fprintf(&sb, ", EXTRA_HTTP_HEADERS MAP { %s } ", strings.Join(headerStrings, ", "))
		}
		writeScope(&sb, httpConfig.PathPrefixes)
		sb.WriteRune(')')
		return sb.String(), dropSecretSQL, connectorType, nil
	default:
		return "", "", "", fmt.Errorf("internal error: secret generation is not supported for connector %q", handle.Driver())
	}
}

func writeScope(sb *strings.Builder, prefixes []string) {
	if len(prefixes) == 0 {
		return
	}
	sb.WriteString(", SCOPE [")
	for i, p := range prefixes {
		sb.WriteString(safeSQLString(p))
		if i < len(prefixes)-1 {
			sb.WriteString(", ")
		}
	}
	sb.WriteString("]")
}
