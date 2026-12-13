package resolvers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers/mysql"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/mapstructureutil"
)

func init() {
	runtime.RegisterResolverInitializer("text", newText)
}

// textProps contains the static properties for the text resolver.
type textProps struct {
	Text                         string                             `mapstructure:"text"`
	UseFormatTokens              bool                               `mapstructure:"use_format_tokens"`
	TimeZone                     string                             `mapstructure:"time_zone"`
	AdditionalWhereByMetricsView map[string]*metricsview.Expression `mapstructure:"additional_where_by_metrics_view"`
	AdditionalTimeRange          *metricsview.TimeRange             `mapstructure:"additional_time_range"`
}

func newText(ctx context.Context, opts *runtime.ResolverOptions) (runtime.Resolver, error) {
	props := &textProps{}
	if err := mapstructureutil.WeakDecode(opts.Properties, props); err != nil {
		return nil, err
	}

	inst, err := opts.Runtime.Instance(ctx, opts.InstanceID)
	if err != nil {
		return nil, err
	}

	variables, err := opts.TemplateVariables(inst, props.Text)
	if err != nil {
		return nil, err
	}

	r := &textResolver{
		rt:              opts.Runtime,
		instanceID:      opts.InstanceID,
		claims:          opts.Claims,
		props:           props,
		projectDeclared: opts.ProjectDeclared,
		variables:       variables,
	}

	r.analyzeAndPopulateRefs(ctx)

	return r, nil
}

// textMaxMetricsSQLCalls is the most metrics_sql and metrics_sql_rows calls that one evaluation of a text template may make.
// Each call runs a query, but the template limits count it as a cheap function call,
// so without this a template submitted by a viewer could run hundreds of thousands of queries in a loop.
const textMaxMetricsSQLCalls = 1000

type textResolver struct {
	rt         *runtime.Runtime
	instanceID string
	claims     *runtime.SecurityClaims
	props      *textProps
	// projectDeclared is set when the text was declared in the project's source files. It is propagated to the nested metrics_sql resolvers,
	// since the SQL in a metrics_sql template call has the same author as the text around it.
	projectDeclared bool
	// variables are the project variables the template may access. See ResolverOptions.TemplateVariables.
	variables map[string]string
	refs      []*runtimev1.ResourceName
}

var _ runtime.Resolver = &textResolver{}

func (r *textResolver) Close() error {
	return nil
}

func (r *textResolver) CacheKey(ctx context.Context) ([]byte, bool, error) {
	return nil, false, nil
}

func (r *textResolver) Refs() []*runtimev1.ResourceName {
	return r.refs
}

func (r *textResolver) Validate(ctx context.Context) error {
	return nil
}

func (r *textResolver) ResolveInteractive(ctx context.Context) (runtime.ResolverResult, error) {
	// The metrics_sql resolver resolves the SQL of each metrics_sql call as a template.
	// Those templates share the budget of the text template, so that calling metrics_sql in a loop doesn't multiply it.
	ctx = parser.WithTemplateBudget(ctx)

	// Cache for looking up whether a field is a measure.
	measuresCache := make(map[string]map[string]bool)
	isMeasure := func(metricsView, field string) (bool, error) {
		if metricsView == "" {
			return false, nil
		}
		measures, ok := measuresCache[metricsView]
		if !ok {
			_, mv, err := lookupMetricsView(ctx, r.rt, r.instanceID, metricsView)
			if err != nil {
				return false, err
			}
			measures = make(map[string]bool)
			for _, m := range mv.ValidSpec.Measures {
				measures[m.Name] = true
			}
			measuresCache[metricsView] = measures
		}
		_, ok = measures[field]
		return ok, nil
	}

	// Utility function for resolving metrics SQL.
	var calls int
	resolveMetricsSQL := func(sql string, unary bool) ([]map[string]any, error) {
		calls++
		if calls > textMaxMetricsSQLCalls {
			return nil, fmt.Errorf("the template calls metrics_sql more than %d times", textMaxMetricsSQLCalls)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		resolveRes, _, err := r.rt.Resolve(ctx, &runtime.ResolveOptions{
			InstanceID: r.instanceID,
			Resolver:   "metrics_sql",
			ResolverProperties: map[string]any{
				"sql":                              sql,
				"time_zone":                        r.props.TimeZone,
				"additional_where_by_metrics_view": r.props.AdditionalWhereByMetricsView,
				"additional_time_range":            r.props.AdditionalTimeRange,
			},
			ProjectDeclared: r.projectDeclared,
			Claims:          r.claims,
		})
		if err != nil {
			return nil, err
		}
		defer resolveRes.Close()

		// Read the rows as JSON values, which is how a cached result holds them,
		// so the template gets the same values whether or not the metrics view caches its results.
		// It also keeps the driver's own types away from the template, such as big integers and decimals, whose methods can do unbounded work.
		data, err := resolveRes.MarshalJSON()
		if err != nil {
			return nil, fmt.Errorf("failed to get result: %w", err)
		}
		var rows []map[string]any
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, fmt.Errorf("failed to get result: %w", err)
		}
		for _, row := range rows {
			textValue(row)
		}

		if unary {
			if len(rows) > 1 {
				return nil, fmt.Errorf("metrics_sql in templating must return one row, but the query returned multiple")
			}
			if len(rows) == 0 {
				return nil, fmt.Errorf("metrics_sql in templating must return one row, got none")
			}
			if len(rows[0]) != 1 {
				return nil, fmt.Errorf("metrics_sql in templating only allows one result field, got %d", len(rows[0]))
			}
		}

		// When using format tokens, wrap each measure value with a format token.
		if r.props.UseFormatTokens {
			var mv string
			if meta := resolveRes.Meta(); meta != nil {
				mv, _ = meta["metrics_view"].(string)
			}

			for _, row := range rows {
				for field, val := range row {
					ok, err := isMeasure(mv, field)
					if err != nil {
						return nil, err
					}
					if !ok {
						continue
					}

					data, err := json.Marshal(textFormatToken{MetricsView: mv, Field: field, Value: val})
					if err != nil {
						return nil, fmt.Errorf("failed to marshal measure value %v as JSON: %w", val, err)
					}
					row[field] = fmt.Sprintf("__RILL__FORMAT__(%s)", string(data))
				}
			}
		}

		return rows, nil
	}

	templateData := parser.TemplateData{
		User:      r.claims.UserAttributes,
		Variables: r.variables,
		State:     make(map[string]any),
		// The text itself isn't SQL, but the queries it builds for metrics_sql and metrics_sql_rows are, in the MySQL dialect (see the metrics_sql resolver).
		Dialect:    mysql.DialectMySQL,
		TextOutput: true,
		Resolve: func(ref parser.ResourceName) (string, error) {
			return ref.Name, nil
		},
		ExtraFuncs: map[string]any{
			"metrics_sql": func(sql string) (string, error) {
				rows, err := resolveMetricsSQL(sql, true)
				if err != nil {
					return "", err
				}

				if len(rows) > 0 {
					for _, val := range rows[0] {
						if val, ok := val.(string); ok {
							return val, nil
						}
						return fmt.Sprintf("%v", val), nil
					}
				}
				return "", fmt.Errorf("unreachable: no value in single-column single-row result")
			},
			"metrics_sql_rows": func(sql string) (any, error) {
				return resolveMetricsSQL(sql, false)
			},
		},
	}

	text, err := parser.ResolveTemplateContext(ctx, r.props.Text, templateData, false)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve template: %w", err)
	}

	rows := []map[string]any{{"text": text}}
	schema := &runtimev1.StructType{
		Fields: []*runtimev1.StructType_Field{
			{Name: "text", Type: &runtimev1.Type{Code: runtimev1.Type_CODE_STRING}},
		},
	}
	return runtime.NewMapsResolverResult(rows, schema), nil
}

func (r *textResolver) ResolveExport(ctx context.Context, w io.Writer, opts *runtime.ResolverExportOptions) error {
	return fmt.Errorf("text resolver does not support export")
}

func (r *textResolver) InferRequiredSecurityRules() ([]*runtimev1.SecurityRule, error) {
	return nil, nil
}

// analyzeAndPopulateRefs runs a stub template resolution to discover metrics_sql calls,
// then initializes metrics_sql resolvers to discover the metrics view refs they depend on.
func (r *textResolver) analyzeAndPopulateRefs(ctx context.Context) {
	// The templates that the metrics_sql resolvers below resolve share the budget of the text template, as in ResolveInteractive.
	ctx = parser.WithTemplateBudget(ctx)

	// Collect SQL strings by running the template with stub functions.
	// The stubs stop the template where resolving it would fail, so the analysis does no more work than the resolution.
	sqls := make(map[string]bool)
	var calls int
	collect := func(sql string) error {
		calls++
		if calls > textMaxMetricsSQLCalls {
			return fmt.Errorf("the template calls metrics_sql more than %d times", textMaxMetricsSQLCalls)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		sqls[sql] = true
		return nil
	}
	stubs := map[string]any{
		"metrics_sql": func(sql string) (string, error) {
			return "", collect(sql)
		},
		"metrics_sql_rows": func(sql string) (any, error) {
			return []map[string]any{}, collect(sql)
		},
	}

	td := parser.TemplateData{
		User:       r.claims.UserAttributes,
		Variables:  r.variables,
		State:      make(map[string]any),
		Dialect:    mysql.DialectMySQL,
		TextOutput: true,
		Resolve: func(ref parser.ResourceName) (string, error) {
			return ref.Name, nil
		},
		ExtraFuncs: stubs,
	}

	// Ignore errors; we only care about collecting SQL strings.
	_, _ = parser.ResolveTemplateContext(ctx, r.props.Text, td, false)

	// For each collected SQL, initialize a metrics_sql resolver to discover refs.
	initializer, ok := runtime.ResolverInitializers["metrics_sql"]
	if !ok {
		return
	}

	seen := make(map[string]bool)
	for sql := range sqls {
		if ctx.Err() != nil {
			return
		}
		res, err := initializer(ctx, &runtime.ResolverOptions{
			Runtime:         r.rt,
			InstanceID:      r.instanceID,
			Properties:      map[string]any{"sql": sql},
			ProjectDeclared: r.projectDeclared,
			Claims: &runtime.SecurityClaims{
				UserID:         r.claims.UserID,
				UserAttributes: r.claims.UserAttributes,
				SkipChecks:     true,
			},
		})
		if err != nil {
			continue // Skip SQL strings that fail to parse
		}
		for _, ref := range res.Refs() {
			if ref.Kind == runtime.ResourceKindMetricsView {
				seen[ref.Name] = true
			}
		}
		res.Close()
	}

	for name := range seen {
		r.refs = append(r.refs, &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: name})
	}
}

// textNumber is a number in a metrics_sql result, which a template gets as a float64 that prints without an exponent.
// fmt prints a float64 of a million or more with an exponent, so a template would show 7500000 as 7.5e+06.
// It is still a float64 to the template's comparisons and to Sprig's functions, which convert numbers by their kind.
type textNumber float64

// Format implements fmt.Formatter. It prints the number in full for %v, which is how a template prints a value,
// a whole number like an integer for the integer verbs, such as %d, and like a float64 otherwise.
func (n textNumber) Format(s fmt.State, verb rune) {
	f := float64(n)
	if _, ok := s.Precision(); verb == 'v' && !ok && !s.Flag('#') && !s.Flag('+') {
		_, _ = fmt.Fprintf(s, fmt.FormatString(s, 's'), strconv.FormatFloat(f, 'f', -1, 64))
		return
	}
	if strings.ContainsRune("bdoOxX", verb) && f == math.Trunc(f) && math.Abs(f) < math.MaxInt64 {
		_, _ = fmt.Fprintf(s, fmt.FormatString(s, verb), int64(f))
		return
	}
	_, _ = fmt.Fprintf(s, fmt.FormatString(s, verb), f)
}

// textValue changes the numbers in a value that the JSON of a metrics_sql result decoded to into textNumber, in place, and returns the value.
func textValue(v any) any {
	switch v := v.(type) {
	case float64:
		return textNumber(v)
	case []any:
		for i, e := range v {
			v[i] = textValue(e)
		}
	case map[string]any:
		for k, e := range v {
			v[k] = textValue(e)
		}
	}
	return v
}

// textFormatToken is the payload inside a __RILL__FORMAT__(...) token generated by the text resolver.
type textFormatToken struct {
	MetricsView string `json:"metrics_view"`
	Field       string `json:"field"`
	Value       any    `json:"value"`
}
