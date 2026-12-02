package ai

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/parser"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const GetMetricsViewName = "get_metrics_view"

// getMetricsViewFullMaxBytes is the size budget for returning a metrics view's full spec.
// It is well below the default maximum message size:
// agents get the spec in every conversation about the metrics view, so a larger one is returned in a compact form instead.
// It does not apply when the caller asks for specific fields.
const getMetricsViewFullMaxBytes = 64 << 10

// getMetricsViewDescriptionCuts are the lengths in characters that a compact result cuts descriptions to, tried in order until the result fits.
// The first one keeps descriptions whole and the last one leaves them out.
var getMetricsViewDescriptionCuts = []int{-1, 100, 50, 25, 0}

type GetMetricsView struct {
	Runtime *runtime.Runtime
}

var _ Tool[*GetMetricsViewArgs, *GetMetricsViewResult] = (*GetMetricsView)(nil)

type GetMetricsViewArgs struct {
	MetricsView string   `json:"metrics_view" jsonschema:"Name of the metrics view"`
	Fields      []string `json:"fields,omitempty" jsonschema:"Optional names of dimensions and measures. If set, only these are returned. Use it to get the full definition of specific fields when the result is compact."`
}

type GetMetricsViewResult struct {
	// Compact is true if the metrics view is too large to return in full, in which case Note describes the compact form.
	// They come before Spec so that a model reads them first.
	Compact bool   `json:"compact,omitempty"`
	Note    string `json:"note,omitempty"`
	// Spec is the metrics view's spec.
	// In a compact result, it has no dimensions and measures: they are listed in Dimensions and Measures instead.
	Spec map[string]any `json:"spec"`
	// Dimensions and Measures list the metrics view's fields as CSV in a compact result.
	Dimensions string `json:"dimensions,omitempty"`
	Measures   string `json:"measures,omitempty"`
}

func (t *GetMetricsView) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:  GetMetricsViewName,
		Title: "Get Metrics View",
		Description: "Get the specification for a given metrics view, including available measures and dimensions. " +
			"A large metrics view is returned in a compact form, marked with 'compact', that lists every dimension and measure as CSV without SQL expressions and other details; " +
			"pass 'fields' to get the full definition of specific dimensions and measures.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    true,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Getting metrics definition...",
			"openai/toolInvocation/invoked":  "Found metrics definition",
		},
	}
}

func (t *GetMetricsView) CheckAccess(ctx context.Context) (bool, error) {
	s := GetSession(ctx)
	return s.Claims().Can(runtime.ReadObjects), nil
}

func (t *GetMetricsView) Handler(ctx context.Context, args *GetMetricsViewArgs) (*GetMetricsViewResult, error) {
	session := GetSession(ctx)

	ctrl, err := t.Runtime.Controller(ctx, session.InstanceID())
	if err != nil {
		return nil, err
	}

	r, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: args.MetricsView}, false)
	if err != nil {
		return nil, err
	}

	r, access, err := t.Runtime.ApplySecurityPolicy(ctx, session.InstanceID(), session.Claims(), r)
	if err != nil {
		return nil, err
	}
	if !access {
		return nil, fmt.Errorf("resource not found")
	}

	spec := r.GetMetricsView().State.ValidSpec
	if spec == nil {
		return nil, fmt.Errorf("metrics view %q is invalid", args.MetricsView)
	}

	// Narrow the spec to the requested fields.
	// The rollups, annotations and security rules are dropped as well: each can list every field of the metrics view, which would crowd out the requested ones.
	if len(args.Fields) > 0 {
		spec = proto.Clone(spec).(*runtimev1.MetricsViewSpec)
		spec.Rollups, spec.Annotations, spec.SecurityRules = nil, nil, nil

		found := make(map[string]bool, len(args.Fields))
		spec.Dimensions = slices.DeleteFunc(spec.Dimensions, func(d *runtimev1.MetricsViewSpec_Dimension) bool {
			found[d.Name] = slices.Contains(args.Fields, d.Name)
			return !found[d.Name]
		})
		spec.Measures = slices.DeleteFunc(spec.Measures, func(m *runtimev1.MetricsViewSpec_Measure) bool {
			found[m.Name] = slices.Contains(args.Fields, m.Name)
			return !found[m.Name]
		})

		var missing []string
		for _, f := range args.Fields {
			if !found[f] {
				missing = append(missing, f)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("metrics view %q has no dimension or measure named: %s", args.MetricsView, strings.Join(missing, ", "))
		}
	}

	cfg, err := t.Runtime.InstanceConfig(ctx, session.InstanceID())
	if err != nil {
		return nil, err
	}
	maxBytes := int(cfg.AIMaxMessageSizeBytes)

	// Return the full spec if it fits.
	// The tighter budget is for the spec that agents get in every conversation, not for fields a caller asked for.
	res := &GetMetricsViewResult{}
	res.Spec, err = specToMap(spec)
	if err != nil {
		return nil, err
	}
	budget := maxBytes
	if len(args.Fields) == 0 {
		budget = min(maxBytes, getMetricsViewFullMaxBytes)
	}
	fits, err := resultFits(res, budget)
	if err != nil {
		return nil, err
	}
	if fits {
		return res, nil
	}

	// Requested fields are only useful in full, so the caller should ask for fewer of them instead of getting a compact form.
	if len(args.Fields) > 0 {
		return nil, fmt.Errorf("the full definitions of the requested fields exceed the maximum result size of %d bytes: request fewer fields at a time", maxBytes)
	}

	// Otherwise, return the spec without its dimensions and measures,
	// and list the fields as CSV with the longest descriptions that fit the maximum message size.
	// The rollups, annotations and security rules are left out as well, since each can list every field again.
	top := proto.Clone(spec).(*runtimev1.MetricsViewSpec)
	top.Dimensions, top.Measures, top.Rollups, top.Annotations, top.SecurityRules = nil, nil, nil, nil, nil
	res.Spec, err = specToMap(top)
	if err != nil {
		return nil, err
	}
	res.Compact = true
	for _, cut := range getMetricsViewDescriptionCuts {
		res.Dimensions, res.Measures, err = metricsViewFieldsCSV(spec, cut)
		if err != nil {
			return nil, err
		}

		res.Note = "This metrics view is large, so the result is compact: 'dimensions' and 'measures' list every field as CSV, without SQL expressions and other details."
		if cut == 0 {
			res.Note += " Descriptions are left out."
		} else if cut > 0 {
			res.Note += fmt.Sprintf(" Descriptions are cut to %d characters.", cut)
		}
		res.Note += " A blank display_name means the name in title case, and a blank type means a categorical dimension." +
			" A query that uses a measure with required_dimensions must group by those dimensions, at the given time grain if any." +
			" To get the full definition of specific dimensions and measures, call 'get_metrics_view' again with their names in 'fields' (a few dozen at most)."

		fits, err := resultFits(res, maxBytes)
		if err != nil {
			return nil, err
		}
		if fits {
			return res, nil
		}
	}

	return nil, fmt.Errorf("metrics view %q is too large: even the names of its dimensions and measures exceed the maximum result size of %d bytes", args.MetricsView, maxBytes)
}

// metricsViewFieldsCSV lists the dimensions and measures of a metrics view as CSV,
// with the properties an agent needs to choose and query them.
// It cuts descriptions to the given length in characters, unless it is -1.
// Columns that are blank in every row are left out.
func metricsViewFieldsCSV(spec *runtimev1.MetricsViewSpec, descriptionCut int) (string, string, error) {
	// The parser derives a display name from the name when none is set, so such a display name adds nothing.
	displayName := func(name, s string) string {
		if s == parser.ToDisplayName(name) {
			return ""
		}
		return s
	}
	description := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		runes := []rune(s)
		if descriptionCut < 0 || len(runes) <= descriptionCut {
			return s
		}
		if descriptionCut == 0 {
			return ""
		}
		return string(runes[:descriptionCut]) + "..."
	}

	dims := [][]string{{"name", "type", "display_name", "description"}}
	for _, d := range spec.Dimensions {
		var typ string
		if d.Type != runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL && d.Type != runtimev1.MetricsViewSpec_DIMENSION_TYPE_UNSPECIFIED {
			typ = strings.ToLower(strings.TrimPrefix(d.Type.String(), "DIMENSION_TYPE_"))
		}
		dims = append(dims, []string{d.Name, typ, displayName(d.Name, d.DisplayName), description(d.Description)})
	}

	measures := [][]string{{"name", "display_name", "required_dimensions", "has_exact_expression", "description"}}
	for _, m := range spec.Measures {
		required := make([]string, len(m.RequiredDimensions))
		for i, rd := range m.RequiredDimensions {
			required[i] = rd.Name
			if rd.TimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
				required[i] += ":" + strings.ToLower(strings.TrimPrefix(rd.TimeGrain.String(), "TIME_GRAIN_"))
			}
		}
		var exact string
		if m.ExactExpression != "" {
			exact = "true"
		}
		measures = append(measures, []string{m.Name, displayName(m.Name, m.DisplayName), strings.Join(required, " "), exact, description(m.Description)})
	}

	dimsCSV, err := nonBlankColumnsCSV(dims)
	if err != nil {
		return "", "", err
	}
	measuresCSV, err := nonBlankColumnsCSV(measures)
	if err != nil {
		return "", "", err
	}
	return dimsCSV, measuresCSV, nil
}

// nonBlankColumnsCSV renders rows as CSV, where the first row is the header.
// It leaves out the columns that are blank in every row other than the header.
func nonBlankColumnsCSV(rows [][]string) (string, error) {
	var keep []int
	for col := range rows[0] {
		if slices.ContainsFunc(rows[1:], func(row []string) bool { return row[col] != "" }) {
			keep = append(keep, col)
		}
	}

	var sb strings.Builder
	w := csv.NewWriter(&sb)
	for _, row := range rows {
		kept := make([]string, len(keep))
		for i, col := range keep {
			kept[i] = row[col]
		}
		if err := w.Write(kept); err != nil {
			return "", err
		}
	}
	w.Flush()
	return sb.String(), w.Error()
}

// specToMap converts a metrics view spec to a map in its protojson form.
func specToMap(spec *runtimev1.MetricsViewSpec) (map[string]any, error) {
	specJSON, err := protojson.Marshal(spec)
	if err != nil {
		return nil, err
	}
	var res map[string]any
	err = json.Unmarshal(specJSON, &res)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// resultFits reports whether res is within maxBytes, measured as the session does when it enforces the maximum message size.
func resultFits(res *GetMetricsViewResult, maxBytes int) (bool, error) {
	resJSON, err := json.Marshal(res)
	if err != nil {
		return false, err
	}
	return len(resJSON) <= maxBytes, nil
}
