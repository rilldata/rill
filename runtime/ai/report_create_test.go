package ai

import (
	"net/url"
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestCanvasFilterParamMatchesFrontendGrammar(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"membership", `country IN ('US','CA')`, `country IN ('US','CA')`},
		{"not membership", `country NOT IN ('US','CA')`, `country NIN ('US','CA')`},
		{"nested", `country IN ('US') AND (state = 'New York' OR state = 'New\\York')`, `country IN ('US') AND (state EQ 'New York' OR state EQ 'New\\York')`},
		{"special identifier", `"country name" = 'O''Reilly'`, `"country name" EQ 'O\'Reilly'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, err := parseCanvasFilter(tt.input)
			require.NoError(t, err)
			got, err := canvasFilterParam(metricsview.ExpressionToProto(expr))
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestCanvasWebOpenState(t *testing.T) {
	include, all := false, false
	filters := map[string]*runtimev1.Expression{}
	first, err := parseCanvasFilter(`country IN ('US','CA')`)
	require.NoError(t, err)
	second, err := parseCanvasFilter(`"sales region" = 'West & North'`)
	require.NoError(t, err)
	filters["Sales MV"] = metricsview.ExpressionToProto(first)
	filters["targets_mv"] = metricsview.ExpressionToProto(second)
	state, err := canvasWebOpenState(&CreateReportArgs{
		TimeRange:         "P7D",
		CanvasTimeZone:    "America/Los_Angeles",
		Schedule:          &Schedule{TimeZone: "Asia/Tokyo"},
		Tabs:              "deep_dive.detail",
		PDFIncludeFilters: &include,
		PDFAllTabs:        &all,
	}, filters)
	require.NoError(t, err)
	params := parseQuery(t, state)
	require.Equal(t, "P7D", params.Get("tr"))
	require.Equal(t, "America/Los_Angeles", params.Get("tz"))
	require.Equal(t, "deep_dive.detail", params.Get("tabs"))
	require.Equal(t, "false", params.Get("pdf_include_filters"))
	require.Equal(t, "false", params.Get("pdf_all_tabs"))
	require.Equal(t, "country IN ('US','CA')", params.Get("f.Sales MV"))
	require.Equal(t, `"sales region" EQ 'West & North'`, params.Get("f.targets_mv"))

	defaultState, err := canvasWebOpenState(&CreateReportArgs{}, nil)
	require.NoError(t, err)
	defaults := parseQuery(t, defaultState)
	require.Equal(t, "true", defaults.Get("pdf_include_filters"))
	require.Equal(t, "true", defaults.Get("pdf_all_tabs"))
	require.Empty(t, defaults.Get("tz"))
}

func TestCanvasFilterRejectsUnsupportedExpressions(t *testing.T) {
	objectExpr, err := parseCanvasFilter(`country IN ({'US':['NY']})`)
	require.Error(t, err)
	_ = objectExpr

	_, err = canvasFilterParam(&runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
		Op:    runtimev1.Operation_OPERATION_EQ,
		Exprs: []*runtimev1.Expression{{Expression: &runtimev1.Expression_Ident{Ident: "country"}}},
	}}})
	require.ErrorContains(t, err, "exactly two operands")

	_, err = canvasFilterParam(&runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
		Op:    runtimev1.Operation_OPERATION_CAST,
		Exprs: []*runtimev1.Expression{{Expression: &runtimev1.Expression_Ident{Ident: "country"}}, {Expression: &runtimev1.Expression_Val{Val: structpb.NewStringValue("x")}}},
	}}})
	require.ErrorContains(t, err, "unsupported operator")
}

func TestCanvasFilterValidationErrors(t *testing.T) {
	spec := &runtimev1.MetricsViewSpec{
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "country"}},
		Measures:   []*runtimev1.MetricsViewSpec_Measure{{Name: "revenue"}},
	}
	badSubquery := func() *runtimev1.Expression {
		return &runtimev1.Expression{Expression: &runtimev1.Expression_Subquery{Subquery: &runtimev1.Subquery{
			Dimension: "missing_dimension",
			Measures:  []string{"missing_measure"},
			Having: &runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
				Op: runtimev1.Operation_OPERATION_EQ,
				Exprs: []*runtimev1.Expression{
					{Expression: &runtimev1.Expression_Ident{Ident: "missing_having_dimension"}},
					{Expression: &runtimev1.Expression_Val{Val: structpb.NewStringValue("x")}},
				},
			}}},
		}}}
	}
	require.ErrorContains(t, validateCanvasFilter(badSubquery(), spec), `subquery dimension "missing_dimension"`)

	badMeasure := badSubquery()
	badMeasure.GetSubquery().Dimension = "country"
	require.ErrorContains(t, validateCanvasFilter(badMeasure, spec), `subquery measure "missing_measure"`)

	badHaving := badSubquery()
	badHaving.GetSubquery().Dimension = "country"
	badHaving.GetSubquery().Measures = nil
	require.ErrorContains(t, validateCanvasFilter(badHaving, spec), `dimension "missing_having_dimension"`)

	emptyIn := &runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
		Op:    runtimev1.Operation_OPERATION_IN,
		Exprs: []*runtimev1.Expression{{Expression: &runtimev1.Expression_Ident{Ident: "country"}}},
	}}}
	_, err := canvasFilterParam(emptyIn)
	require.ErrorContains(t, err, "requires values")

	nested := &runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
		Op:    runtimev1.Operation_OPERATION_AND,
		Exprs: []*runtimev1.Expression{{}},
	}}}
	_, err = canvasFilterParam(nested)
	require.ErrorContains(t, err, "unsupported expression node")

	ninSubquery := &runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{
		Op: runtimev1.Operation_OPERATION_NIN,
		Exprs: []*runtimev1.Expression{
			{Expression: &runtimev1.Expression_Ident{Ident: "country"}},
			{Expression: &runtimev1.Expression_Subquery{Subquery: &runtimev1.Subquery{Having: &runtimev1.Expression{Expression: &runtimev1.Expression_Cond{Cond: &runtimev1.Condition{Op: runtimev1.Operation_OPERATION_EQ, Exprs: []*runtimev1.Expression{{Expression: &runtimev1.Expression_Ident{Ident: "country"}}, {Expression: &runtimev1.Expression_Val{Val: structpb.NewStringValue("x")}}}}}}}}},
		},
	}}}
	_, err = canvasFilterParam(ninSubquery)
	require.ErrorContains(t, err, "NIN subqueries")
}

func TestCanvasWebOpenStateURLSearchParamsEncoding(t *testing.T) {
	names := []string{"space mv", "sales&mv", "sales=mv", "sales%mv", "销售"}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			expr, err := parseCanvasFilter(`country = 'US'`)
			require.NoError(t, err)
			state, err := canvasWebOpenState(&CreateReportArgs{}, map[string]*runtimev1.Expression{name: metricsview.ExpressionToProto(expr)})
			require.NoError(t, err)
			// These are the URLSearchParams spellings: spaces become '+', and
			// reserved/non-ASCII bytes are percent encoded.
			wantKey := url.QueryEscape("f." + name)
			require.Contains(t, state, wantKey+"=")
			params, err := url.ParseQuery(state)
			require.NoError(t, err)
			require.Equal(t, "country EQ 'US'", params.Get("f."+name))
		})
	}
}

func parseQuery(t *testing.T, state string) mapQuery {
	t.Helper()
	return mapQuery{state}
}

type mapQuery struct{ raw string }

func (q mapQuery) Get(key string) string {
	for _, part := range strings.Split(q.raw, "&") {
		pair := strings.SplitN(part, "=", 2)
		if len(pair) == 2 && pair[0] == url.QueryEscape(key) {
			value, _ := url.QueryUnescape(pair[1])
			return value
		}
	}
	return ""
}
