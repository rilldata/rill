package ai

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/rilldata/rill/runtime/parser"
	"google.golang.org/protobuf/types/known/structpb"
)

const CreateReportName = "create_report"

// CreateReport creates a scheduled report for the current user through the admin service, as the report dialog creates it:
// the report is owned by the user, listed in their reports, and they can delete it on its page, and edit it there unless it's an AI report.
type CreateReport struct {
	Runtime *runtime.Runtime
}

var _ Tool[*CreateReportArgs, *CreatedResource] = (*CreateReport)(nil)

type CreateReportArgs struct {
	DisplayName string `json:"display_name" jsonschema:"Display name of the report."`
	Kind        string `json:"kind" jsonschema:"What the report sends: 'explore_data' an export of an explore dashboard's data (CSV, XLSX or Parquet); 'ai' an analysis written by the AI with its insights; 'canvas' a PDF export of a canvas dashboard."`
	Explore     string `json:"explore,omitempty" jsonschema:"Name of the explore dashboard. Required for 'explore_data'; optional for 'ai', to focus the analysis on it."`
	// Data of explore_data reports
	Measures   []string      `json:"measures,omitempty" jsonschema:"For 'explore_data': measures to export. At least one."`
	Dimensions []string      `json:"dimensions,omitempty" jsonschema:"For 'explore_data': dimensions to break the data down by."`
	Export     *ReportExport `json:"export,omitempty" jsonschema:"For 'explore_data': the export's format and options."`
	// Data of ai reports
	Prompt     string `json:"prompt,omitempty" jsonschema:"For 'ai': what the analysis should focus on. Without it, it's a general analysis of the key metrics."`
	Comparison string `json:"comparison,omitempty" jsonschema:"For 'ai': compare the time range with an earlier period, 'previous_period' (the period of the same length right before), 'previous_day', 'previous_week', 'previous_month', 'previous_quarter' or 'previous_year'. Needs a time_range."`
	// Shared
	TimeRange string            `json:"time_range,omitempty" jsonschema:"Time range of the data, as a Rill time expression relative to the latest data, for example '7D as of latest/D' for the last 7 complete days. Required for 'explore_data'."`
	Where     []DimensionFilter `json:"where,omitempty" jsonschema:"Filters on dimensions of the explore."`
	// Data of canvas reports
	Canvas              string         `json:"canvas,omitempty" jsonschema:"For 'canvas': name of the canvas to export."`
	WherePerMetricsView []CanvasFilter `json:"where_per_metrics_view,omitempty" jsonschema:"For 'canvas': filters scoped to each metrics view. Each item has a metrics_view and a frontend filter expression string."`
	Tabs                string         `json:"tabs,omitempty" jsonschema:"For 'canvas': the canvas tabs URL parameter, for example 'overview.detail'."`
	CanvasTimeZone      string         `json:"canvas_time_zone,omitempty" jsonschema:"For 'canvas': IANA timezone for the canvas data, for example 'America/Los_Angeles'. Omit to use the project's configured frontend default; this is independent of the schedule timezone."`
	PDFIncludeFilters   *bool          `json:"pdf_include_filters,omitempty" jsonschema:"For 'canvas': include filters in the PDF; defaults to true."`
	PDFAllTabs          *bool          `json:"pdf_all_tabs,omitempty" jsonschema:"For 'canvas': export all tabs; defaults to true."`
	Schedule            *Schedule      `json:"schedule" jsonschema:"When to send the report."`
	Recipients          *Recipients    `json:"recipients,omitempty" jsonschema:"Who to send it to. Defaults to the user."`
	Template            string         `json:"template,omitempty" jsonschema:"Name of the project's notification template that designs the report's emails. Only set it when the user asks for a template or a design, and name it in the preview. Leave it empty for the project's default."`
	OpenMode            string         `json:"open_mode,omitempty" jsonschema:"Whose permissions the report opens with: 'recipient' (default) each recipient's own, after logging in; 'creator' the user's own, so anyone with the report's link sees the data the user can see, without logging in, including people it's forwarded to. Only use 'creator' when the user chooses it knowing this; it's required to send to Slack or to attach the export."`
}

// CanvasFilter is deliberately schema-safe. The public tool schema must not expose the
// recursive metricsview.Expression type; Filter is parsed and validated before use.
type CanvasFilter struct {
	MetricsView string `json:"metrics_view" jsonschema:"Metrics view name."`
	Filter      string `json:"filter,omitempty" jsonschema:"Filter expression using SQL-like filter syntax, for example country IN ('US','CA') AND revenue >= 100."`
}

// ReportExport are the export options of an explore data report.
type ReportExport struct {
	Format        string `json:"format,omitempty" jsonschema:"'csv' (default), 'xlsx' or 'parquet'."`
	Limit         uint64 `json:"limit,omitempty" jsonschema:"Maximum number of rows. 0 for no limit."`
	IncludeHeader bool   `json:"include_header,omitempty" jsonschema:"For CSV and XLSX: add a header with the report's name, filters and time range above the data."`
	Attach        bool   `json:"attach,omitempty" jsonschema:"Attach the export to the email instead of only linking to it. Requires open_mode 'creator'. Slack messages only link to it, so when sending to Slack it also needs an email recipient."`
}

func (t *CreateReport) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:  CreateReportName,
		Title: "Create scheduled report",
		Description: "Creates a scheduled report for the current user: an export of an explore dashboard's data, or an analysis written by the AI, sent by email or Slack on a schedule. " +
			"Use it when the user asks to be sent data or a summary regularly, for example 'send me the sales by country every Monday'. " +
			"The report belongs to the user, and they can delete it on its page, and edit an 'explore_data' report there. Only create a file in the project's code instead when the user explicitly asks for that. " +
			confirmBeforeCreating +
			"Reports open with each recipient's own permissions by default (open_mode 'recipient'). " +
			"Sending to Slack users or channels, or attaching the export, needs open_mode 'creator': when the user asks for either, say so in the preview, explaining that with 'creator' anyone with the report's link sees the data with the user's permissions, without logging in, including people it's forwarded to, and only use it if they agree. " +
			"This tool can't change reports: to change an 'explore_data' report, give the user the URL of its page from list_reports, where they can edit it; to change an 'ai' report, which its page can't edit, create a new one and delete the old one. " +
			"Canvas PDF reports accept SQL-like filters (for example country IN ('US') or revenue >= 100), time_range and canvas_time_zone, plus tabs and PDF options. Canvas state currently does not expose grain, td/time-dimension selection, compare_tr or highlighted_tr, and does not accept arbitrary existing or compressed web_open_state parameters; it therefore does not claim complete frontend URL-state parity. IN LIST and other frontend-only filter modes are not accepted. " +
			"Give the user the report's URL from the response.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(false),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(true), // It notifies people
			ReadOnlyHint:    false,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Creating report...",
			"openai/toolInvocation/invoked":  "Created report",
		},
	}
}

func (t *CreateReport) CheckAccess(ctx context.Context) (bool, error) {
	return checkAlertReportAccess(ctx, t.Runtime)
}

func (t *CreateReport) Handler(ctx context.Context, args *CreateReportArgs) (*CreatedResource, error) {
	if args.DisplayName == "" {
		return nil, errors.New("invalid input: display_name is required")
	}
	if args.Schedule == nil {
		return nil, errors.New("invalid input: schedule is required")
	}
	if err := checkSchedule(args.Schedule); err != nil {
		return nil, err
	}
	if args.TimeRange != "" {
		if err := checkTimeRange(args.TimeRange); err != nil {
			return nil, err
		}
	}

	opts := &adminv1.ReportOptions{
		DisplayName:     args.DisplayName,
		RefreshCron:     args.Schedule.Cron,
		RefreshTimeZone: args.Schedule.TimeZone,
		WebOpenMode:     args.OpenMode,
	}
	switch args.OpenMode {
	case "":
		opts.WebOpenMode = "recipient"
	case "recipient", "creator":
	default:
		return nil, fmt.Errorf("invalid open_mode %q: use 'recipient' or 'creator'", args.OpenMode)
	}
	if args.Recipients != nil {
		opts.EmailRecipients = args.Recipients.Emails
		opts.SlackUsers = args.Recipients.SlackUsers
		opts.SlackChannels = args.Recipients.SlackChannels
	}
	if args.Recipients.hasSlack() && opts.WebOpenMode != "creator" {
		return nil, errors.New("invalid input: sending to Slack needs open_mode 'creator', since Slack recipients can't log in to open the report: ask the user")
	}
	if args.Template != "" {
		if err := checkNotificationTemplate(ctx, t.Runtime, args.Template, parser.NotificationKindReport); err != nil {
			return nil, err
		}
		opts.NotificationTemplate = args.Template
	}

	var err error
	switch args.Kind {
	case "explore_data":
		err = t.setExploreData(ctx, args, opts)
	case "ai":
		err = t.setAI(ctx, args, opts)
	case "canvas":
		err = t.setCanvas(ctx, args, opts)
	default:
		err = fmt.Errorf("invalid kind %q: use 'explore_data', 'ai' or 'canvas'", args.Kind)
	}
	if err != nil {
		return nil, err
	}
	if err := checkSlackConfigured(ctx, t.Runtime, args.Recipients); err != nil {
		return nil, err
	}

	s := GetSession(ctx)
	admin, release, err := t.Runtime.Admin(ctx, s.InstanceID())
	if err != nil {
		return nil, err
	}
	defer release()
	name, err := admin.CreateReportForUser(ctx, s.Claims().UserID, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to create report: %w", err)
	}
	url, err := resourcePageURL(ctx, t.Runtime, "reports", name)
	if err != nil {
		return nil, err
	}
	return createdResource(ctx, t.Runtime, runtime.ResourceKindReport, name, url)
}

func (t *CreateReport) setCanvas(ctx context.Context, args *CreateReportArgs, opts *adminv1.ReportOptions) error {
	if args.Explore != "" || args.Measures != nil || args.Dimensions != nil || args.Export != nil || args.Prompt != "" || args.Comparison != "" || len(args.Where) > 0 {
		return errors.New("invalid input: canvas reports only accept canvas, where_per_metrics_view, tabs, time_range and PDF options")
	}
	if args.Canvas == "" {
		return errors.New("invalid input: a 'canvas' report needs a canvas")
	}
	canvas, views, err := (&AnalystAgent{Runtime: t.Runtime}).getValidCanvasAndMetricsViews(ctx, args.Canvas)
	if err != nil {
		return err
	}
	if canvas.GetCanvas().State.GetValidSpec() == nil {
		return fmt.Errorf("canvas %q is not valid", args.Canvas)
	}
	filters := make(map[string]*runtimev1.Expression, len(args.WherePerMetricsView))
	seen := make(map[string]string, len(args.WherePerMetricsView))
	for _, input := range args.WherePerMetricsView {
		name := input.MetricsView
		if name == "" {
			return errors.New("invalid canvas filter: metrics_view is required")
		}
		lower := strings.ToLower(name)
		if previous, exists := seen[lower]; exists {
			return fmt.Errorf("duplicate canvas filters for metrics view %q and %q", previous, name)
		}
		seen[lower] = name
		view, ok := views[name]
		if !ok {
			for actual, candidate := range views {
				if strings.EqualFold(actual, name) {
					view, ok = candidate, true
					name = actual
					break
				}
			}
		}
		if !ok || view.GetMetricsView().State.GetValidSpec() == nil {
			return fmt.Errorf("metrics view %q is not referenced by canvas %q", name, args.Canvas)
		}
		expr, err := parseCanvasFilter(input.Filter)
		if err != nil {
			return fmt.Errorf("invalid filter for metrics view %q: %w", name, err)
		}
		if expr == nil {
			continue
		}
		protoExpr := metricsview.ExpressionToProto(expr)
		if err := validateCanvasFilter(protoExpr, view.GetMetricsView().State.ValidSpec); err != nil {
			return fmt.Errorf("invalid filter for metrics view %q: %w", name, err)
		}
		filters[name] = protoExpr
	}
	webOpenState, err := canvasWebOpenState(args, filters)
	if err != nil {
		return err
	}
	opts.Canvas, opts.ExportFormat, opts.WebOpenState, opts.MetricsViewFilters = args.Canvas, runtimev1.ExportFormat_EXPORT_FORMAT_PDF, webOpenState, filters
	return nil
}

func canvasWebOpenState(args *CreateReportArgs, filters map[string]*runtimev1.Expression) (string, error) {
	params := url.Values{}
	if args.TimeRange != "" {
		params.Set("tr", args.TimeRange)
	}
	if args.CanvasTimeZone != "" && args.CanvasTimeZone != "UTC" {
		params.Set("tz", args.CanvasTimeZone)
	}
	for _, name := range canonicalCanvasNames(filters) {
		value, err := canvasFilterParam(filters[name])
		if err != nil {
			return "", fmt.Errorf("invalid filter for metrics view %q: %w", name, err)
		}
		params.Set("f."+name, value)
	}
	if args.Tabs != "" {
		params.Set("tabs", args.Tabs)
	}
	include, all := true, true
	if args.PDFIncludeFilters != nil {
		include = *args.PDFIncludeFilters
	}
	if args.PDFAllTabs != nil {
		all = *args.PDFAllTabs
	}
	params.Set("pdf_include_filters", fmt.Sprint(include))
	params.Set("pdf_all_tabs", fmt.Sprint(all))
	return params.Encode(), nil
}

func parseCanvasFilter(input string) (*metricsview.Expression, error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil
	}
	return metricssql.ParseFilter(input)
}

func validateCanvasFilter(e *runtimev1.Expression, spec *runtimev1.MetricsViewSpec) error {
	if e == nil {
		return errors.New("expression is empty")
	}
	if id := e.GetIdent(); id != "" {
		if !slices.ContainsFunc(spec.Dimensions, func(d *runtimev1.MetricsViewSpec_Dimension) bool { return d.Name == id }) {
			return fmt.Errorf("dimension %q is not available", id)
		}
		return nil
	}
	if subquery := e.GetSubquery(); subquery != nil {
		if subquery.Dimension != "" && !slices.ContainsFunc(spec.Dimensions, func(d *runtimev1.MetricsViewSpec_Dimension) bool { return d.Name == subquery.Dimension }) {
			return fmt.Errorf("subquery dimension %q is not available", subquery.Dimension)
		}
		for _, measure := range subquery.Measures {
			if !slices.ContainsFunc(spec.Measures, func(m *runtimev1.MetricsViewSpec_Measure) bool { return m.Name == measure }) {
				return fmt.Errorf("subquery measure %q is not available", measure)
			}
		}
		if subquery.Where != nil {
			if err := validateCanvasFilter(subquery.Where, spec); err != nil {
				return err
			}
		}
		if subquery.Having != nil {
			if err := validateCanvasFilter(subquery.Having, spec); err != nil {
				return err
			}
		}
		return nil
	}
	if c := e.GetCond(); c != nil {
		for _, child := range c.Exprs {
			if err := validateCanvasFilter(child, spec); err != nil {
				return err
			}
		}
	}
	return nil
}

func canonicalCanvasNames(filters map[string]*runtimev1.Expression) []string {
	names := make([]string, 0, len(filters))
	for name := range filters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func canvasFilterParam(e *runtimev1.Expression) (string, error) {
	return canvasFilterParamAtDepth(e, 0)
}

func canvasFilterParamAtDepth(e *runtimev1.Expression, depth int) (string, error) {
	if e == nil {
		return "", errors.New("empty expression")
	}
	if v := e.GetVal(); v != nil {
		return canvasFilterValue(v.AsInterface())
	}
	if e.GetIdent() != "" {
		return canvasFilterIdentifier(e.GetIdent()), nil
	}
	if c := e.GetCond(); c != nil {
		if c.Op == runtimev1.Operation_OPERATION_AND || c.Op == runtimev1.Operation_OPERATION_OR {
			parts := make([]string, 0, len(c.Exprs))
			for _, child := range c.Exprs {
				s, err := canvasFilterParamAtDepth(child, depth+1)
				if err != nil {
					return "", err
				}
				parts = append(parts, s)
			}
			if len(parts) == 0 {
				return "", fmt.Errorf("empty %s expression", c.Op.String())
			}
			joiner := " AND "
			if c.Op == runtimev1.Operation_OPERATION_OR {
				joiner = " OR "
			}
			result := strings.Join(parts, joiner)
			if depth > 0 {
				return "(" + result + ")", nil
			}
			return result, nil
		}
		if len(c.Exprs) == 0 {
			return "", fmt.Errorf("operator %s has no operands", c.Op.String())
		}
		left, err := canvasFilterParamAtDepth(c.Exprs[0], depth+1)
		if err != nil {
			return "", err
		}
		op := frontendFilterOperator(c.Op)
		if op == "" {
			return "", fmt.Errorf("unsupported operator %s", c.Op.String())
		}
		if c.Op == runtimev1.Operation_OPERATION_IN || c.Op == runtimev1.Operation_OPERATION_NIN {
			if len(c.Exprs) > 1 && c.Exprs[1].GetSubquery() != nil && c.Exprs[1].GetSubquery().GetHaving() != nil {
				if c.Op == runtimev1.Operation_OPERATION_NIN {
					return "", errors.New("NIN subqueries are not supported by the frontend")
				}
				having, err := canvasFilterParamAtDepth(c.Exprs[1].GetSubquery().GetHaving(), 0)
				if err != nil {
					return "", err
				}
				return left + " having (" + having + ")", nil
			}
			if len(c.Exprs) < 2 {
				return "", fmt.Errorf("operator %s requires values", op)
			}
			vals := make([]string, 0, len(c.Exprs)-1)
			if len(c.Exprs) == 2 && c.Exprs[1].GetVal() != nil {
				if list, ok := c.Exprs[1].GetVal().AsInterface().([]any); ok {
					for _, value := range list {
						value, err := canvasFilterValue(value)
						if err != nil {
							return "", err
						}
						vals = append(vals, value)
					}
					result := left + " " + op + " (" + strings.Join(vals, ",") + ")"
					return result, nil
				}
			}
			for _, child := range c.Exprs[1:] {
				value, err := canvasFilterParamAtDepth(child, depth+1)
				if err != nil {
					return "", err
				}
				vals = append(vals, value)
			}
			result := left + " " + op + " (" + strings.Join(vals, ",") + ")"
			return result, nil
		}
		if len(c.Exprs) != 2 {
			return "", fmt.Errorf("operator %s requires exactly two operands, got %d", op, len(c.Exprs))
		}
		right, err := canvasFilterParamAtDepth(c.Exprs[1], depth+1)
		if err != nil {
			return "", err
		}
		return left + " " + op + " " + right, nil
	}
	if e.GetSubquery() != nil {
		return "", errors.New("standalone subqueries are not supported")
	}
	return "", errors.New("unsupported expression node")
}

func frontendFilterOperator(op runtimev1.Operation) string {
	return map[runtimev1.Operation]string{runtimev1.Operation_OPERATION_EQ: "EQ", runtimev1.Operation_OPERATION_NEQ: "NEQ", runtimev1.Operation_OPERATION_LT: "LT", runtimev1.Operation_OPERATION_LTE: "LTE", runtimev1.Operation_OPERATION_GT: "GT", runtimev1.Operation_OPERATION_GTE: "GTE", runtimev1.Operation_OPERATION_IN: "IN", runtimev1.Operation_OPERATION_NIN: "NIN", runtimev1.Operation_OPERATION_LIKE: "LIKE", runtimev1.Operation_OPERATION_NLIKE: "NLIKE"}[op]
}

func canvasFilterIdentifier(s string) string {
	if slices.ContainsFunc([]rune(s), func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) || s == "" || s[0] >= '0' && s[0] <= '9' {
		return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
	}
	return s
}
func canvasFilterValue(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return `'` + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(x, `\`, `\\`), `'`, `\'`), "\n", `\n`) + `'`, nil
	case []any:
		p := make([]string, len(x))
		for i := range x {
			value, err := canvasFilterValue(x[i])
			if err != nil {
				return "", err
			}
			p[i] = value
		}
		return "[" + strings.Join(p, ",") + "]", nil
	case map[string]any:
		return "", errors.New("object-valued filter literals are unsupported because Go cannot preserve frontend object key order")
	default:
		return fmt.Sprint(v), nil
	}
}

// setExploreData sets the report's data to an export of an explore's data, as the report dialog saves it:
// a MetricsViewAggregation query of the measures broken down by the dimensions, sorted by the first measure.
func (t *CreateReport) setExploreData(ctx context.Context, args *CreateReportArgs, opts *adminv1.ReportOptions) error {
	if args.Prompt != "" || args.Comparison != "" {
		return errors.New("invalid input: prompt and comparison only apply to 'ai' reports")
	}
	explore, err := validExplore(ctx, t.Runtime, args.Explore)
	if err != nil {
		return err
	}
	if len(args.Measures) == 0 {
		return errors.New("invalid input: an 'explore_data' report needs at least one measure")
	}
	if args.TimeRange == "" {
		return errors.New("invalid input: an 'explore_data' report needs a time_range")
	}
	where, whereDims, err := filtersExpression(args.Where)
	if err != nil {
		return err
	}
	if err := checkExploreFields(explore, args.Explore, args.Measures, slices.Concat(args.Dimensions, whereDims)); err != nil {
		return err
	}

	q := &runtimev1.MetricsViewAggregationRequest{
		MetricsView: explore.MetricsView,
		Where:       where,
		TimeRange:   &runtimev1.TimeRange{Expression: args.TimeRange, TimeZone: args.Schedule.TimeZone},
		Sort:        []*runtimev1.MetricsViewAggregationSort{{Name: args.Measures[0], Desc: true}},
	}
	for _, m := range args.Measures {
		q.Measures = append(q.Measures, &runtimev1.MetricsViewAggregationMeasure{Name: m})
	}
	for _, d := range args.Dimensions {
		q.Dimensions = append(q.Dimensions, &runtimev1.MetricsViewAggregationDimension{Name: d})
	}

	export := args.Export
	if export == nil {
		export = &ReportExport{}
	}
	format := export.Format
	if format == "" {
		format = "csv"
	}
	opts.ExportFormat, err = parser.ParseExportFormat(format)
	if err != nil || opts.ExportFormat == runtimev1.ExportFormat_EXPORT_FORMAT_UNSPECIFIED || opts.ExportFormat == runtimev1.ExportFormat_EXPORT_FORMAT_PDF {
		return fmt.Errorf("invalid export format %q: use 'csv', 'xlsx' or 'parquet'", export.Format)
	}
	// Like the report dialog, a Parquet export has no header.
	if export.IncludeHeader && opts.ExportFormat == runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET {
		return errors.New("invalid input: a Parquet export can't include a header")
	}
	if export.Attach && opts.WebOpenMode != "creator" {
		return errors.New("invalid input: attaching the export needs open_mode 'creator', since the export is run once for every recipient: ask the user")
	}
	// The report only attaches the export to emails, and the user's email is only the default recipient when there are no others.
	if export.Attach && len(opts.EmailRecipients) == 0 && args.Recipients.hasSlack() {
		return errors.New("invalid input: the export is only attached to emails, and Slack messages link to it: ask the user for an email recipient, or don't attach it")
	}
	opts.ExportLimit = export.Limit
	opts.ExportIncludeHeader = export.IncludeHeader
	opts.ExportAttach = export.Attach

	opts.Explore = args.Explore
	opts.QueryName = "MetricsViewAggregation"         // nolint:staticcheck // The report dialog saves explore reports as queries
	opts.QueryArgsJson, err = aggregationQueryArgs(q) // nolint:staticcheck // The report dialog saves explore reports as queries
	return err
}

// setAI sets the report's data to an analysis by the AI: the properties of the ai resolver, which AI reports run.
func (t *CreateReport) setAI(ctx context.Context, args *CreateReportArgs, opts *adminv1.ReportOptions) error {
	if len(args.Measures) > 0 || len(args.Dimensions) > 0 || args.Export != nil {
		return errors.New("invalid input: measures, dimensions and export only apply to 'explore_data' reports")
	}
	props := map[string]any{}
	if prompt := strings.TrimSpace(args.Prompt); prompt != "" {
		props["prompt"] = prompt
	}
	if args.Explore != "" {
		explore, err := validExplore(ctx, t.Runtime, args.Explore)
		if err != nil {
			return err
		}
		props["explore"] = args.Explore
		opts.Explore = args.Explore
		where, whereDims, err := filtersExpression(args.Where)
		if err != nil {
			return err
		}
		if err := checkExploreFields(explore, args.Explore, nil, whereDims); err != nil {
			return err
		}
		if where != nil {
			props["where"], err = metricsview.NewExpressionFromProto(where).AsMap()
			if err != nil {
				return err
			}
		}
	} else if len(args.Where) > 0 {
		return errors.New("invalid input: filters of an 'ai' report need an explore")
	}
	if args.TimeRange != "" {
		props["time_range"] = map[string]any{"expression": args.TimeRange}
		if args.Schedule.TimeZone != "" {
			props["time_zone"] = args.Schedule.TimeZone
		}
	}
	if args.Comparison != "" {
		if args.TimeRange == "" {
			return errors.New("invalid input: comparing to an earlier period needs a time_range")
		}
		cmp, err := comparisonExpression(args.TimeRange, args.Comparison)
		if err != nil {
			return err
		}
		props["comparison_time_range"] = map[string]any{"expression": cmp}
	}

	var err error
	opts.Resolver = "ai"
	opts.ResolverProperties, err = structpb.NewStruct(props)
	return err
}
