package resolvers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/duckdbsql"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
	"github.com/rilldata/rill/runtime/queries"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/types/known/structpb"
)

func init() {
	runtime.RegisterResolverInitializer("sql", newSQL)
}

type sqlResolver struct {
	runtime     *runtime.Runtime
	instanceID  string
	sql         string
	refs        []*runtimev1.ResourceName
	olap        drivers.OLAPStore
	olapRelease func()
	rowCap      int64
	priority    int
}

type sqlProps struct {
	Connector string `mapstructure:"connector"`
	SQL       string `mapstructure:"sql"`
	Limit     int64  `mapstructure:"limit"`
}

type sqlArgs struct {
	Priority int `mapstructure:"priority"`
	// NOTE: Not exhaustive. Any other args are passed to the "args" property when resolving the SQL template.
}

// newSQL creates a resolver that executes a SQL query.
// It supports the use of templating in the SQL string to inject user attributes and args into the SQL query.
func newSQL(ctx context.Context, opts *runtime.ResolverOptions) (runtime.Resolver, error) {
	props := &sqlProps{}
	if err := mapstructureutil.WeakDecode(opts.Properties, props); err != nil {
		return nil, err
	}

	span := trace.SpanFromContext(ctx)
	if span.SpanContext().IsValid() {
		span.SetAttributes(attribute.String("sql", props.SQL))
	}

	// trim semicolon
	props.SQL = strings.TrimSuffix(strings.TrimSpace(props.SQL), ";")

	args := &sqlArgs{}
	if err := mapstructureutil.WeakDecode(opts.Args, args); err != nil {
		return nil, err
	}

	inst, err := opts.Runtime.Instance(ctx, opts.InstanceID)
	if err != nil {
		return nil, err
	}

	olap, release, err := opts.Runtime.OLAP(ctx, opts.InstanceID, props.Connector)
	if err != nil {
		return nil, err
	}

	// Resolve the SQL template
	sql, refs, err := resolveTemplate(ctx, props.SQL, olap.Dialect(), inst, opts)
	if err != nil {
		return nil, err
	}

	// For DuckDB, we can do ref inference using the SQL AST (similar to the parser).
	if olap.Dialect().String() == drivers.DialectNameDuckDB {
		ast, err := duckdbsql.Parse(sql)
		if err != nil {
			return nil, err
		}
		for _, t := range ast.GetTableRefs() {
			if !t.LocalAlias && t.Name != "" && t.Function == "" && len(t.Paths) == 0 {
				// We don't know if it's a model, but add it anyway. Refs are just approximate.
				refs = append(refs, &runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: t.Name})
			}
		}
	}

	// Normalize the refs
	refs = normalizeRefs(refs)

	// Compute row cap (limit after which we return an error in interactive queries).
	var rowCap int64
	if !opts.ForExport {
		cfg, err := inst.Config()
		if err != nil {
			return nil, err
		}
		rowCap = cfg.InteractiveSQLRowLimit
	}

	// Compute limit (maximum number of rows to return; unlike cap, this doesn't error if exceeded).
	limit := props.Limit
	if rowCap != 0 {
		if limit > rowCap {
			return nil, fmt.Errorf("requested row limit %d exceeds the maximum interactive limit of %d", limit, rowCap)
		} else if limit <= 0 {
			limit = rowCap + 1 // Optimization so the DB doesn't compute more rows than necessary to detect that we hit the cap.
		}
	}

	// Wrap the SQL with an outer SELECT to apply the limit.
	if limit > 0 {
		if olap.Dialect().String() == drivers.DialectNameMySQL {
			// subqueries in MySQL require an alias
			sql = fmt.Sprintf("SELECT * FROM (\n%s\n) AS subquery LIMIT %d", sql, limit)
		} else {
			sql = fmt.Sprintf("SELECT * FROM (%s\n) LIMIT %d", sql, limit)
		}
	}

	return &sqlResolver{
		runtime:     opts.Runtime,
		instanceID:  opts.InstanceID,
		sql:         sql,
		refs:        refs,
		olap:        olap,
		olapRelease: release,
		rowCap:      rowCap,
		priority:    args.Priority,
	}, nil
}

func (r *sqlResolver) Close() error {
	r.olapRelease()
	return nil
}

func (r *sqlResolver) CacheKey(ctx context.Context) ([]byte, bool, error) {
	if r.olap.Dialect().String() == drivers.DialectNameDuckDB || r.olap.Dialect().String() == drivers.DialectNameClickHouse {
		return []byte(r.sql), len(r.refs) != 0, nil
	}
	return nil, false, nil
}

func (r *sqlResolver) Refs() []*runtimev1.ResourceName {
	return r.refs
}

func (r *sqlResolver) Validate(ctx context.Context) error {
	return nil
}

func (r *sqlResolver) ResolveInteractive(ctx context.Context) (runtime.ResolverResult, error) {
	res, err := r.olap.Query(ctx, &drivers.Statement{
		Query:    r.sql,
		Priority: r.priority,
	})
	if err != nil {
		return nil, err
	}

	if r.rowCap != 0 {
		res.SetCap(r.rowCap)
	}

	return runtime.NewDriverResolverResult(res, nil), nil
}

func (r *sqlResolver) ResolveExport(ctx context.Context, w io.Writer, opts *runtime.ResolverExportOptions) error {
	exportOpts := &runtime.ExportOptions{
		Format:       opts.Format,
		Priority:     r.priority,
		PreWriteHook: opts.PreWriteHook,
	}

	filename := "api_export_" + time.Now().Format("2006-01-02T15-04-05.000Z")

	switch r.olap.Dialect().String() {
	case drivers.DialectNameDuckDB:
		if opts.Format == runtimev1.ExportFormat_EXPORT_FORMAT_CSV || opts.Format == runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET {
			tempDir, err := r.runtime.TempDir(r.instanceID)
			if err != nil {
				return err
			}
			return queries.DuckDBCopyExport(ctx, w, exportOpts, tempDir, r.sql, nil, filename, r.olap, opts.Format)
		}
		return r.generalExport(ctx, w, filename, exportOpts)
	case drivers.DialectNameDruid, drivers.DialectNameClickHouse:
		return r.generalExport(ctx, w, filename, exportOpts)
	default:
		return fmt.Errorf("export not available for dialect %q", r.olap.Dialect().String())
	}
}

func (r *sqlResolver) InferRequiredSecurityRules() ([]*runtimev1.SecurityRule, error) {
	// NOTE - This is the regular SQL resolver, so the only refs would be to models, which don't have security policies / access checks
	return nil, errors.New("security rule inference not implemented")
}

func (r *sqlResolver) generalExport(ctx context.Context, w io.Writer, filename string, opts *runtime.ExportOptions) error {
	res, err := r.olap.Query(ctx, &drivers.Statement{
		Query:    r.sql,
		Priority: opts.Priority,
	})
	if err != nil {
		return err
	}
	defer res.Close()

	meta := make([]*runtimev1.MetricsViewColumn, len(res.Schema.Fields))
	for i, f := range res.Schema.Fields {
		meta[i] = &runtimev1.MetricsViewColumn{
			Name: f.Name,
			Type: f.Type.Code.String(),
		}
	}

	var data []*structpb.Struct
	for res.Rows.Next() {
		row := make(map[string]any)
		err = res.Rows.MapScan(row)
		if err != nil {
			return err
		}
		curr, err := structpb.NewStruct(row)
		if err != nil {
			return err
		}
		data = append(data, curr)
	}

	if opts.PreWriteHook != nil {
		err = opts.PreWriteHook(filename)
		if err != nil {
			return err
		}
	}

	switch opts.Format {
	case runtimev1.ExportFormat_EXPORT_FORMAT_UNSPECIFIED:
		return fmt.Errorf("unspecified format")
	case runtimev1.ExportFormat_EXPORT_FORMAT_CSV:
		return queries.WriteCSV(meta, data, w)
	case runtimev1.ExportFormat_EXPORT_FORMAT_XLSX:
		return queries.WriteXLSX(meta, data, w)
	case runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET:
		return queries.WriteParquet(meta, data, w)
	}

	return nil
}

// uncheckedArgsAnnotation is an admin-managed project annotation that turns off the checks of the request args that the project's SQL templates print as is
// (see runtime/parser/template_sql_args.go), which lets the callers of its APIs inject SQL.
// It is for projects that need time to move their templates to the as_sql_* functions. Set it with "rill sudo annotations set".
const uncheckedArgsAnnotation = "unsafe_unchecked_template_args"

// resolveTemplate resolves the templating in a SQL string.
// The dialect is that of the SQL, which the template's as_sql_* functions escape values for, such as the request's args:
// they are rendered into the SQL text, so they must be escaped to stay values.
// The args that the template prints as is must be numbers, unless the project has uncheckedArgsAnnotation.
// Project variables are only available to templates declared in the project, see ResolverOptions.TemplateVariables.
// The evaluation stops when ctx is done, and spends from the template budget that ctx carries, if any (see parser.WithTemplateBudget).
func resolveTemplate(ctx context.Context, sqlTemplate string, dialect drivers.Dialect, inst *drivers.Instance, opts *runtime.ResolverOptions) (string, []*runtimev1.ResourceName, error) {
	variables, err := opts.TemplateVariables(inst, sqlTemplate)
	if err != nil {
		return "", nil, err
	}

	// The args are always set, so that the template can access .args when there are none.
	args := opts.Args
	if args == nil {
		args = map[string]any{}
	}

	uncheckedArgs, _ := strconv.ParseBool(inst.Annotations[uncheckedArgsAnnotation])

	var refs []*runtimev1.ResourceName
	sql, err := parser.ResolveTemplateContext(ctx, sqlTemplate, parser.TemplateData{
		Environment:   inst.Environment,
		User:          opts.Claims.UserAttributes,
		Args:          args,
		UncheckedArgs: uncheckedArgs,
		Variables:     variables,
		ExtraProps: map[string]any{
			"export": opts.ForExport,
		},
		Dialect: dialect,
		Resolve: func(ref parser.ResourceName) (string, error) {
			// Add to the list of potential refs
			if ref.Kind == parser.ResourceKindUnspecified {
				// We don't know if it's a source or model (or neither), so we add both. Refs are just approximate.
				refs = append(refs,
					&runtimev1.ResourceName{Kind: runtime.ResourceKindSource, Name: ref.Name},
					&runtimev1.ResourceName{Kind: runtime.ResourceKindModel, Name: ref.Name},
				)
			} else {
				refs = append(refs, runtime.ResourceNameFromParser(ref))
			}

			// Return the escaped identifier
			// TODO: As of now it is using `DialectDuckDB` in all cases since in certain cases like metrics_sql it is not possible to identify OLAP connector before template resolution.
			return duckdb.DialectDuckDB.EscapeIdentifier(ref.Name), nil
		},
	}, false)
	if err != nil {
		return "", nil, err
	}
	return sql, refs, nil
}
