package duckdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
)

type mdToSelfInputProps struct {
	SQL   string `mapstructure:"sql"`
	Token string `mapstructure:"motherduck_token"`
	DB    string `mapstructure:"db"`
	DSN   string `mapstructure:"dsn"`
}

type mdConfigProps struct {
	Path            string `mapstructure:"path"`
	Token           string `mapstructure:"token"`
	AllowHostAccess bool   `mapstructure:"allow_host_access"`
}

func (p *mdToSelfInputProps) Validate() error {
	if p.SQL == "" {
		return fmt.Errorf("missing property 'sql'")
	}
	if p.DSN != "" && p.DB != "" {
		return fmt.Errorf("cannot set both 'dsn' and 'db'")
	}
	return nil
}

type mdToSelfExecutor struct {
	c *connection
}

var _ drivers.ModelExecutor = &mdToSelfExecutor{}

func (e *mdToSelfExecutor) Concurrency(desired int) (int, bool) {
	if desired > 1 {
		return 0, false
	}
	return 1, true
}

func (e *mdToSelfExecutor) Execute(ctx context.Context, opts *drivers.ModelExecuteOptions) (*drivers.ModelResult, error) {
	inputProps := &mdToSelfInputProps{}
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

	mdConfig := &mdConfigProps{}
	err = mapstructure.WeakDecode(opts.InputHandle.Config(), mdConfig)
	if err != nil {
		return nil, err
	}

	// get dsn
	var dsn string
	if inputProps.DSN != "" {
		dsn = inputProps.DSN
	} else if inputProps.DB != "" {
		dsn = inputProps.DB
	} else if mdConfig.Path != "" {
		dsn = mdConfig.Path
	}

	// get token
	var token string
	if inputProps.Token != "" {
		token = inputProps.Token
	} else if mdConfig.Token != "" {
		token = mdConfig.Token
	} else if mdConfig.AllowHostAccess {
		token = os.Getenv("motherduck_token")
	}
	if token == "" {
		return nil, fmt.Errorf("no motherduck token found. Refer to this documentation for instructions: https://docs.rilldata.com/developers/build/connectors/olap/motherduck")
	}

	setup := fmt.Sprintf("INSTALL 'motherduck'; LOAD 'motherduck'; SET motherduck_token=%s; ATTACH %s", safeSQLString(token), safeSQLString(dsn))
	m := &ModelInputProperties{}
	if !e.c.config.restrictAccess() {
		m.InitQueries = setup
		m.SQL = inputProps.SQL
	} else {
		// DuckDB refuses to load the motherduck extension once access is restricted, so the model's data is staged in a DuckDB file first (see stageQuery).
		// The extension is loaded before the restriction there, so check that the DSN attaches a MotherDuck database and not a local file.
		if !strings.HasPrefix(dsn, "md:") && !strings.HasPrefix(dsn, "motherduck:") {
			// The DSN may contain a token, so it is not included in the error.
			return nil, errors.New(`invalid MotherDuck database: it must start with "md:"`)
		}
		tempDir, err := e.c.storage.RandomTempDir("motherduck-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tempDir)
		stagePath := filepath.Join(tempDir, "stage.db")
		if err := e.c.stageQuery(ctx, stagePath, []string{setup + " (TYPE motherduck)"}, inputProps.SQL); err != nil {
			return nil, err
		}
		stageName := safeName(fmt.Sprintf("%s__motherduck", opts.ModelName))
		m.PreExec = fmt.Sprintf("ATTACH OR REPLACE %s AS %s (READ_ONLY)", safeSQLString(stagePath), stageName)
		m.SQL = fmt.Sprintf("SELECT * FROM %s.data", stageName)
		m.PostExec = fmt.Sprintf("DETACH DATABASE IF EXISTS %s", stageName)
	}
	var props map[string]any
	err = mapstructure.Decode(m, &props)
	if err != nil {
		return nil, fmt.Errorf("failed to parse input properties: %w", err)
	}
	clone := *opts
	clone.InputProperties = props

	executor := &selfToSelfExecutor{c: e.c}
	res, err := executor.Execute(ctx, &clone)
	if err != nil {
		return nil, err
	}
	res.Warnings = append(res.Warnings, warnings...)
	return res, nil
}
