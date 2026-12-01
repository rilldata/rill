package ai

import (
	"context"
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

const (
	// getMetricsViewFullMaxBytes is the size budget for returning a metrics view's full spec.
	// It is well below the default maximum message size:
	// agents get the spec in every conversation about the metrics view, so a larger one is returned in a compact form instead.
	// It does not apply when the caller asks for specific fields.
	getMetricsViewFullMaxBytes = 64 << 10
	// getMetricsViewBriefDescriptionLen is the length in characters that descriptions are truncated to at metricsViewDetailBrief.
	getMetricsViewBriefDescriptionLen = 100
)

// metricsViewDetail is a level of detail for a metrics view's spec in a get_metrics_view result.
// The levels are ordered from most to least detailed, and every level lists all the dimensions and measures.
type metricsViewDetail int

const (
	// metricsViewDetailFull is the spec as is.
	metricsViewDetailFull metricsViewDetail = iota
	// metricsViewDetailCompact has what an agent needs to choose and query fields, without SQL expressions and other implementation details.
	metricsViewDetailCompact
	// metricsViewDetailBrief is metricsViewDetailCompact with long descriptions truncated.
	metricsViewDetailBrief
	// metricsViewDetailNames has only the names of the dimensions and measures.
	metricsViewDetailNames
)

// metricsViewDetailNotes tell the model what the spec leaves out at each level of detail below metricsViewDetailFull.
var metricsViewDetailNotes = map[metricsViewDetail]string{
	metricsViewDetailCompact: "This metrics view is large, so its spec is compact: it lists every dimension and measure, but without SQL expressions and other implementation details." +
		" Defaults are omitted: a dimension without a 'type' is categorical, and a field without a 'displayName' is displayed as its name in title case." +
		" A measure that defines an exact expression has 'hasExactExpression'.",
	metricsViewDetailBrief: "This metrics view is large, so its spec is compact: it lists every dimension and measure, but without SQL expressions and other implementation details, and with long descriptions truncated." +
		" Defaults are omitted: a dimension without a 'type' is categorical, and a field without a 'displayName' is displayed as its name in title case." +
		" A measure that defines an exact expression has 'hasExactExpression'.",
	metricsViewDetailNames: "This metrics view is very large, so its spec is compact: it lists only the names of the dimensions and measures." +
		" A dimension without a 'type' is categorical.",
}

type GetMetricsView struct {
	Runtime *runtime.Runtime
}

var _ Tool[*GetMetricsViewArgs, *GetMetricsViewResult] = (*GetMetricsView)(nil)

type GetMetricsViewArgs struct {
	MetricsView string   `json:"metrics_view" jsonschema:"Name of the metrics view"`
	Fields      []string `json:"fields,omitempty" jsonschema:"Optional names of dimensions and measures. If set, only these are returned. Use it to get the full definition of specific fields when the result is compact."`
}

type GetMetricsViewResult struct {
	// Compact is true if Spec is a compact form of the metrics view's spec, in which case Note describes what it leaves out.
	// They come before Spec so that a model reads them first.
	Compact bool           `json:"compact,omitempty"`
	Note    string         `json:"note,omitempty"`
	Spec    map[string]any `json:"spec"`
}

func (t *GetMetricsView) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:  GetMetricsViewName,
		Title: "Get Metrics View",
		Description: "Get the specification for a given metrics view, including available measures and dimensions. " +
			"A large metrics view is returned in a compact form, marked with 'compact', that lists every dimension and measure but leaves out SQL expressions and other details; " +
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

	// Return the spec at the highest level of detail that fits the size budget.
	// The compact forms may take up the maximum message size, but the full spec of the metrics view has a tighter budget (see getMetricsViewFullMaxBytes).
	for detail := metricsViewDetailFull; detail <= metricsViewDetailNames; detail++ {
		res := &GetMetricsViewResult{}
		maxBytes := int(cfg.AIMaxMessageSizeBytes)
		switch {
		case detail != metricsViewDetailFull:
			res.Compact = true
			res.Note = metricsViewDetailNotes[detail] + " To get the full definition of specific dimensions and measures, call 'get_metrics_view' again with their names in 'fields' (a few dozen at most)."
		case len(args.Fields) == 0:
			// The tighter budget is for the spec that agents get in every conversation, not for fields a caller asked for.
			maxBytes = min(maxBytes, getMetricsViewFullMaxBytes)
		}

		specJSON, err := protojson.Marshal(metricsViewSpecAtDetail(spec, detail))
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(specJSON, &res.Spec)
		if err != nil {
			return nil, err
		}

		// A compact spec has no SQL, so it only flags the measures that define an exact expression:
		// that is what an agent needs to know to decide whether a query can ask for exact values.
		// The measures are in the same order as in spec.
		if detail == metricsViewDetailCompact || detail == metricsViewDetailBrief {
			measures, _ := res.Spec["measures"].([]any)
			for i, m := range spec.Measures {
				if m.ExactExpression != "" {
					measures[i].(map[string]any)["hasExactExpression"] = true
				}
			}
		}

		// Measure the result as the session does when it enforces the maximum message size.
		resJSON, err := json.Marshal(res)
		if err != nil {
			return nil, err
		}
		if len(resJSON) <= maxBytes {
			return res, nil
		}

		// Requested fields are only useful in full, so the caller should ask for fewer of them instead of getting a compact form.
		if len(args.Fields) > 0 {
			return nil, fmt.Errorf("the full definitions of the requested fields exceed the maximum result size of %d bytes: request fewer fields at a time", maxBytes)
		}
	}

	return nil, fmt.Errorf("metrics view %q is too large: even the names of its dimensions and measures exceed the maximum result size of %d bytes", args.MetricsView, cfg.AIMaxMessageSizeBytes)
}

// metricsViewSpecAtDetail returns spec at the given level of detail.
// Below metricsViewDetailFull, the result is a copy that keeps every dimension and measure, but only with the properties an agent needs to choose and query them.
// It leaves out SQL expressions, lookups, the data types of measures and properties with default values,
// as well as the spec's rollups, annotations and security rules, which can each list every field again.
func metricsViewSpecAtDetail(spec *runtimev1.MetricsViewSpec, detail metricsViewDetail) *runtimev1.MetricsViewSpec {
	if detail == metricsViewDetailFull {
		return spec
	}

	res := proto.Clone(spec).(*runtimev1.MetricsViewSpec)
	res.Rollups, res.Annotations, res.SecurityRules = nil, nil, nil

	// The parser derives a display name from the name when none is set, so such a display name adds nothing.
	displayName := func(name, s string) string {
		if s == parser.ToDisplayName(name) {
			return ""
		}
		return s
	}
	description := func(s string) string {
		if detail < metricsViewDetailBrief {
			return s
		}
		runes := []rune(s)
		if len(runes) <= getMetricsViewBriefDescriptionLen {
			return s
		}
		return string(runes[:getMetricsViewBriefDescriptionLen]) + "..."
	}

	for i, d := range spec.Dimensions {
		c := &runtimev1.MetricsViewSpec_Dimension{Name: d.Name}
		// Categorical is the default, so only other types are stated; they matter at every level, since they decide how a dimension can be queried.
		if d.Type != runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL {
			c.Type = d.Type
			c.SmallestTimeGrain = d.SmallestTimeGrain
		}
		if detail < metricsViewDetailNames {
			c.DisplayName = displayName(d.Name, d.DisplayName)
			c.Description = description(d.Description)
			c.Tags = d.Tags
			c.Unnest = d.Unnest
			// The data type tells how to write filter values; its code is enough for that.
			if d.DataType != nil {
				c.DataType = &runtimev1.Type{Code: d.DataType.Code}
			}
		}
		res.Dimensions[i] = c
	}

	for i, m := range spec.Measures {
		c := &runtimev1.MetricsViewSpec_Measure{Name: m.Name}
		if detail < metricsViewDetailNames {
			c.DisplayName = displayName(m.Name, m.DisplayName)
			c.Description = description(m.Description)
			c.Tags = m.Tags
			// Simple is the default, so only other types are stated.
			if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE {
				c.Type = m.Type
			}
			c.RequiredDimensions = m.RequiredDimensions
			c.FormatPreset = m.FormatPreset
			c.FormatD3 = m.FormatD3
			c.ValidPercentOfTotal = m.ValidPercentOfTotal
			c.LowerIsBetter = m.LowerIsBetter
		}
		res.Measures[i] = c
	}

	return res
}
