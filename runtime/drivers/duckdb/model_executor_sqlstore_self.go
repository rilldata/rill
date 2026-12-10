package duckdb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	rillmysql "github.com/rilldata/rill/runtime/drivers/mysql"
	"github.com/rilldata/rill/runtime/drivers/postgres"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
)

type sqlStoreToSelfInputProps struct {
	SQL         string `mapstructure:"sql"`
	DSN         string `mapstructure:"dsn"`
	DatabaseURL string `mapstructure:"database_url"`
}

func (p *sqlStoreToSelfInputProps) resolveDSN() string {
	if p.DSN != "" {
		return p.DSN
	}
	return p.DatabaseURL
}

func (p *sqlStoreToSelfInputProps) Validate() error {
	if p.SQL == "" {
		return fmt.Errorf("missing property 'sql'")
	}
	if p.DSN != "" && p.DatabaseURL != "" {
		return fmt.Errorf("cannot set both 'dsn' and 'database_url'")
	}
	return nil
}

type sqlStoreToSelfExecutor struct {
	c *connection
}

var _ drivers.ModelExecutor = &sqlStoreToSelfExecutor{}

func (e *sqlStoreToSelfExecutor) Concurrency(desired int) (int, bool) {
	if desired > 1 {
		return 0, false
	}
	return 1, true
}

func (e *sqlStoreToSelfExecutor) Execute(ctx context.Context, opts *drivers.ModelExecuteOptions) (*drivers.ModelResult, error) {
	inputProps := &sqlStoreToSelfInputProps{}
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
	if err := inputProps.Validate(); err != nil {
		return nil, fmt.Errorf("invalid input properties: %w", err)
	}

	// Holds files referenced by the input DSN, such as postgres certificates, and the staged data (see below).
	tempDir, err := e.c.storage.RandomTempDir("sqlstore-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)

	// Build the model executor options with updated input properties
	clone := *opts
	newInputProps, err := e.modelInputProperties(ctx, opts.ModelName, opts.InputConnector, opts.InputHandle, inputProps, tempDir)
	if err != nil {
		return nil, err
	}
	clone.InputProperties = newInputProps
	newOpts := &clone

	// execute
	executor := &selfToSelfExecutor{c: e.c}
	res, err := executor.Execute(ctx, newOpts)
	if err != nil {
		return nil, err
	}
	res.Warnings = append(res.Warnings, warnings...)
	return res, nil
}

// modelInputProperties returns the input properties for the selfToSelfExecutor.
// If DuckDB's access is not restricted, the model attaches the external database itself.
// Otherwise, DuckDB refuses to attach it once access is restricted, so the data is first staged in a DuckDB file that the model reads (see stageQuery).
func (e *sqlStoreToSelfExecutor) modelInputProperties(ctx context.Context, modelName, inputConnector string, inputHandle drivers.Handle, inputProps *sqlStoreToSelfInputProps, tempDir string) (map[string]any, error) {
	dbName := fmt.Sprintf("%s__%s", modelName, inputConnector)
	safeDBName := safeName(dbName)
	userQuery, _ := strings.CutSuffix(inputProps.SQL, ";") // trim trailing semi colon
	var dsn string
	switch inputHandle.Driver() {
	case "mysql":
		dsn = inputProps.resolveDSN()
		if dsn == "" {
			// may be configured via a connector
			var config *rillmysql.ConfigProperties
			if err := mapstructure.WeakDecode(inputHandle.Config(), &config); err != nil {
				return nil, err
			}
			var err error
			dsn, err = config.ResolveDSN()
			if err != nil {
				return nil, err
			}
		}
		if dsn == "" {
			return nil, fmt.Errorf("must set `dsn` for models that transfer data from `mysql` to `duckdb`")
		}
	case "postgres":
		dsn = inputProps.resolveDSN()
		if dsn == "" {
			// may be configured via a connector
			var config *postgres.ConfigProperties
			if err := mapstructure.WeakDecode(inputHandle.Config(), &config); err != nil {
				return nil, err
			}
			var err error
			dsn, err = config.ResolveLibpqDSN(tempDir)
			if err != nil {
				return nil, err
			}
		}
		if dsn == "" {
			return nil, fmt.Errorf("must set `database_url` or `dsn` for models that transfer data from `postgres` to `duckdb`")
		}
	default:
		return nil, fmt.Errorf("internal error: unsupported external database: %s", inputHandle.Driver())
	}
	// The client libraries can access local files, so the connection string is checked before it is attached ahead of the restriction.
	dsn, err := e.c.checkPreRestrictionConnectionString(inputHandle.Driver(), dsn)
	if err != nil {
		return nil, err
	}
	attach := fmt.Sprintf("INSTALL %[1]s; LOAD %[1]s; ATTACH OR REPLACE %[2]s AS %[3]s (TYPE %[4]s, READ_ONLY)", safeSQLString(inputHandle.Driver()), safeSQLString(dsn), safeDBName, inputHandle.Driver())
	query := fmt.Sprintf("SELECT * FROM %s_query(%s, %s)", inputHandle.Driver(), safeSQLString(dbName), safeSQLString(userQuery))

	m := &ModelInputProperties{}
	if !e.c.config.restrictAccess() {
		m.PreExec = attach
		m.SQL = query
	} else {
		stagePath := filepath.Join(tempDir, "stage.db")
		if err := e.c.stageQuery(ctx, stagePath, []string{attach}, query); err != nil {
			return nil, err
		}
		// OR REPLACE, since pre_exec runs again when post_exec is deferred, and a DuckLake or external DuckDB keeps the database attached in between.
		m.PreExec = fmt.Sprintf("ATTACH OR REPLACE %s AS %s (READ_ONLY)", safeSQLString(stagePath), safeDBName)
		m.SQL = fmt.Sprintf("SELECT * FROM %s.data", safeDBName)
	}
	// The post_exec may run on a write handle that did not attach the database, such as when it is deferred until a staged table is renamed.
	m.PostExec = fmt.Sprintf("DETACH DATABASE IF EXISTS %s", safeDBName)
	propsMap := make(map[string]any)
	if err := mapstructure.Decode(m, &propsMap); err != nil {
		return nil, err
	}
	return propsMap, nil
}
