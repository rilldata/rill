package clickhouse

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
)

type fileStoreInputProps struct {
	Path           string            `mapstructure:"path"`
	Format         string            `mapstructure:"format"`
	Headers        map[string]string `mapstructure:"headers"`
	LocalFilesHash string            `mapstructure:"local_files_hash"` // set internally. Added here to not generate invalid fields warnings.
}

type fileStoreToSelfExecutor struct {
	fileStore drivers.Handle
	c         *Connection
}

var _ drivers.ModelExecutor = &selfToSelfExecutor{}

func (e *fileStoreToSelfExecutor) Concurrency(desired int) (int, bool) {
	if desired > 1 {
		return desired, true
	}
	return _defaultConcurrentInserts, true
}

func (e *fileStoreToSelfExecutor) Execute(ctx context.Context, opts *drivers.ModelExecuteOptions) (*drivers.ModelResult, error) {
	from, ok := e.fileStore.AsFileStore()

	driver := opts.InputHandle.Driver()
	if !ok {
		return nil, fmt.Errorf("input handle %q does not implement filestore", driver)
	}

	if opts.IncrementalRun {
		return nil, fmt.Errorf("clickhouse: incremental models are not supported for %q connector", driver)
	}

	// Parse the input and output properties
	inputProps := &fileStoreInputProps{}
	if err := mapstructure.WeakDecode(opts.InputHandle.Config(), inputProps); err != nil {
		return nil, fmt.Errorf("failed to parse input properties: %w", err)
	}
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

	inputPropsMap := map[string]any{}
	if err := mapstructure.WeakDecode(inputProps, &inputPropsMap); err != nil {
		return nil, fmt.Errorf("failed to parse input properties: %w", err)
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

	// Require materialization for fileStore
	if outputProps.Materialize != nil && !*outputProps.Materialize {
		return nil, fmt.Errorf("models with input connector %q must be materialized", driver)
	}
	outputProps.Materialize = boolptr(true)

	// Validate the output properties
	err = e.c.validateAndApplyDefaults(opts, nil, outputProps)
	if err != nil {
		return nil, fmt.Errorf("invalid model properties: %w", err)
	}

	// Extra validation: the model should be a table or dictionary
	if outputProps.Typ != "TABLE" && outputProps.Typ != "DICTIONARY" {
		return nil, fmt.Errorf("models with input connector %q must be materialized as `TABLE` or `DICTIONARY`", driver)
	}

	// get the fileStore path
	localPaths, release, err := from.FilePaths(ctx, inputPropsMap)
	if err != nil {
		return nil, err
	}
	defer release()
	if len(localPaths) == 0 {
		return nil, fmt.Errorf("no files to ingest")
	}

	// Infer the format if not provided
	if inputProps.Format == "" {
		inputProps.Format, err = fileExtToFormat(fileutil.FullExt(localPaths[0]))
		if err != nil {
			return nil, fmt.Errorf("failed to infer format: %w", err)
		}
	}

	// Infer the schema if not provided
	if outputProps.Columns == "" {
		outputProps.Columns, err = e.inferColumns(ctx, opts, inputProps.Format, localPaths)
		if err != nil {
			return nil, fmt.Errorf("failed to infer columns: %w", err)
		}
	}

	usedModelName := false
	if outputProps.Table == "" {
		outputProps.Table = opts.ModelName
		usedModelName = true
	}
	tableName := outputProps.Table

	// Prepare for ingesting into the staging view/table.
	// NOTE: This intentionally drops the end table if not staging changes.
	stagingTableName := tableName
	if opts.Env.StageChanges || outputProps.Typ == "DICTIONARY" {
		stagingTableName = stagingTableNameFor(tableName)
	}
	_ = e.c.dropTable(ctx, stagingTableName)

	// create the table
	err = e.c.createTable(ctx, stagingTableName, "", outputProps)
	if err != nil {
		_ = e.c.dropTable(ctx, stagingTableName)
		return nil, fmt.Errorf("failed to create model: %w", err)
	}

	// ingest the data
	for _, path := range localPaths {
		contents, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read file %q: %w", path, err)
		}

		query := fmt.Sprintf("INSERT INTO %s FORMAT %s\n", safeSQLName(stagingTableName), inputProps.Format) + string(contents)
		_, err = e.c.writeDB.DB.ExecContext(ctx, query)
		if err != nil {
			return nil, fmt.Errorf("failed to insert data: %w", err)
		}
	}

	if outputProps.Typ == "DICTIONARY" {
		err = e.c.createDictionary(ctx, tableName, fmt.Sprintf("SELECT * FROM %s", safeSQLName(stagingTableName)), outputProps)
		// drop the temp table
		_ = e.c.dropTable(ctx, stagingTableName)
		if err != nil {
			return nil, fmt.Errorf("failed to create dictionary: %w", err)
		}
	} else if stagingTableName != tableName {
		// Rename the staging table to the final table name
		err = e.c.forceRenameTable(ctx, stagingTableName, false, tableName)
		if err != nil {
			return nil, fmt.Errorf("failed to rename staged model: %w", err)
		}
	}

	// Build result props
	resultPropsMap := map[string]interface{}{}
	err = mapstructure.WeakDecode(&ModelResultProperties{
		Table:         tableName,
		View:          false,
		Typ:           outputProps.Typ,
		UsedModelName: usedModelName,
	}, &resultPropsMap)
	if err != nil {
		return nil, fmt.Errorf("failed to encode result properties: %w", err)
	}

	// Done
	return &drivers.ModelResult{
		Connector:  opts.OutputConnector,
		Properties: resultPropsMap,
		Table:      tableName,
		Warnings:   warnings,
	}, nil
}

func (e *fileStoreToSelfExecutor) inferColumns(ctx context.Context, opts *drivers.ModelExecuteOptions, format string, localPaths []string) (string, error) {
	tempDir, err := os.MkdirTemp(opts.TempDir, "duckdb")
	if err != nil {
		return "", fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tempDir)
	connector, err := duckdb.NewConnector(filepath.Join(tempDir, "temp.db?threads=1&max_memory=256MB"), func(execer sqldriver.ExecerContext) error {
		_, err = execer.ExecContext(ctx, "SET autoinstall_known_extensions=1; SET autoload_known_extensions=1;", nil)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("failed to create duckdb connector: %w", err)
	}
	defer connector.Close()

	db := sql.OpenDB(connector)
	defer db.Close()

	// DuckDB only needs to read the input files, so confine it to them.
	// It cannot load extensions once external access is disabled, so load the readers' extensions first.
	allowedPaths := make([]string, len(localPaths))
	for i, p := range localPaths {
		allowedPaths[i] = fmt.Sprintf("'%s'", strings.ReplaceAll(p, "'", "''"))
	}
	_, err = db.ExecContext(ctx, fmt.Sprintf("INSTALL json; LOAD json; INSTALL parquet; LOAD parquet; SET allowed_paths = [%s]; SET enable_external_access = false", strings.Join(allowedPaths, ", ")))
	if err != nil {
		return "", fmt.Errorf("failed to restrict duckdb access: %w", err)
	}

	src, err := sourceReader(localPaths, format)
	if err != nil {
		return "", fmt.Errorf("failed to create source reader: %w", err)
	}

	// identify the columns and types
	rows, err := db.QueryContext(ctx, fmt.Sprintf("SELECT column_name, column_type FROM (DESCRIBE SELECT * FROM %s)", src))
	if err != nil {
		return "", fmt.Errorf("failed to describe table: %w", err)
	}
	defer rows.Close()

	var columns strings.Builder
	columns.WriteString("(")
	var name, typ string
	for rows.Next() {
		if err := rows.Scan(&name, &typ); err != nil {
			return "", fmt.Errorf("failed to scan row: %w", err)
		}
		if columns.Len() > 1 {
			columns.WriteString(", ")
		}
		columns.WriteString(fmt.Sprintf("%s %s", safeSQLName(name), typeFromDuckDBType(typ)))
	}
	if rows.Err() != nil {
		return "", fmt.Errorf("failed to iterate rows: %w", rows.Err())
	}
	columns.WriteString(")")
	return columns.String(), nil
}

func sourceReader(paths []string, format string) (string, error) {
	// Generate a "read" statement
	if containsAny(format, []string{"csv", "CSV", "TabSeparated"}) {
		// CSV reader
		return fmt.Sprintf("read_csv_auto(%s)", convertToStatementParamsStr(paths)), nil
	} else if containsAny(format, []string{"parquet", "Parquet"}) {
		// Parquet reader
		return fmt.Sprintf("read_parquet(%s)", convertToStatementParamsStr(paths)), nil
	} else if containsAny(format, []string{"json", "JSON", "JSONEachRow"}) {
		// JSON reader
		return fmt.Sprintf("read_json_auto(%s)", convertToStatementParamsStr(paths)), nil
	}
	return "", fmt.Errorf("file type not supported : %s", format)
}

func containsAny(s string, targets []string) bool {
	for _, target := range targets {
		if strings.Contains(s, target) {
			return true
		}
	}
	return false
}

// convertToStatementParamsStr returns a DuckDB list literal of the paths.
func convertToStatementParamsStr(paths []string) string {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = drivers.EscapeStringValue(p)
	}
	return fmt.Sprintf("[%s]", strings.Join(quoted, ", "))
}

func typeFromDuckDBType(typ string) string {
	switch strings.ToLower(typ) {
	case "boolean":
		return "Bool"
	case "bigint":
		return "BIGINT"
	case "double":
		return "Float64"
	case "time":
		return "String"
	case "date":
		return "Date"
	case "varchar":
		return "String"
	case "timestamp":
		return "DateTime"
	default:
		return "String"
	}
}

func fileExtToFormat(ext string) (string, error) {
	switch strings.ToLower(ext) {
	case ".csv":
		return "CSV", nil
	case ".tsv":
		return "TabSeparated", nil
	case ".txt":
		return "CSV", nil
	case ".parquet":
		return "Parquet", nil
	case ".json":
		return "JSON", nil
	case ".ndjson":
		return "JSONEachRow", nil
	default:
		return "", fmt.Errorf("unsupported file extension: %s, must be one of ['.csv', '.tsv', '.txt', '.parquet', '.json', '.ndjson'] for models that ingest from 'local_file' into 'clickhouse'", ext)
	}
}

func boolptr(b bool) *bool {
	return &b
}
