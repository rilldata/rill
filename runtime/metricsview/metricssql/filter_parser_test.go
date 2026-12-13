package metricssql_test

import (
	"strings"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/stretchr/testify/require"
)

func TestParseFilter(t *testing.T) {
	tests := []struct {
		name    string
		sql     string
		want    *metricsview.Expression
		wantErr bool
	}{
		{
			"equal expression",
			"dim = 'val'",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorEq,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Value: "val",
						},
					},
				},
			},
			false,
		},
		{
			"in expression",
			"dim IN ('helllo', 'world')",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Value: []any{"helllo", "world"},
						},
					},
				},
			},
			false,
		},
		{
			"in expression",
			"dim NOT IN ('helllo', 'world')",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorNin,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Value: []any{"helllo", "world"},
						},
					},
				},
			},
			false,
		},
		{
			"greater than decimal expression",
			"measure > 10.5",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorGt,
					Expressions: []*metricsview.Expression{
						{
							Name: "measure",
						},
						{
							Value: 10.5,
						},
					},
				},
			},
			false,
		},
		{
			"in decimal expression",
			"measure IN (1.5, 2.5)",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "measure",
						},
						{
							Value: []any{1.5, 2.5},
						},
					},
				},
			},
			false,
		},
		{
			"subquery expression with having",
			"dim IN (SELECT dim FROM mv HAVING count > 10)",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Subquery: &metricsview.Subquery{
								Dimension: metricsview.Dimension{Name: "dim"},
								Measures:  []metricsview.Measure{{Name: "count"}},
								Having: &metricsview.Expression{
									Condition: &metricsview.Condition{
										Operator: metricsview.OperatorGt,
										Expressions: []*metricsview.Expression{
											{
												Name: "count",
											},
											{
												Value: 10,
											},
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"subquery expression without filters",
			"dim IN (SELECT dim FROM mv)",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Subquery: &metricsview.Subquery{
								Dimension: metricsview.Dimension{Name: "dim"},
							},
						},
					},
				},
			},
			false,
		},
		{
			"subquery expression with where and having",
			"dim IN (SELECT dim FROM mv WHERE country = 'US' HAVING count > 10 AND sales > 100)",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Subquery: &metricsview.Subquery{
								Dimension: metricsview.Dimension{Name: "dim"},
								Measures:  []metricsview.Measure{{Name: "count"}, {Name: "sales"}},
								Where: &metricsview.Expression{
									Condition: &metricsview.Condition{
										Operator: metricsview.OperatorEq,
										Expressions: []*metricsview.Expression{
											{
												Name: "country",
											},
											{
												Value: "US",
											},
										},
									},
								},
								Having: &metricsview.Expression{
									Condition: &metricsview.Condition{
										Operator: metricsview.OperatorAnd,
										Expressions: []*metricsview.Expression{
											{
												Condition: &metricsview.Condition{
													Operator: metricsview.OperatorGt,
													Expressions: []*metricsview.Expression{
														{
															Name: "count",
														},
														{
															Value: 10,
														},
													},
												},
											},
											{
												Condition: &metricsview.Condition{
													Operator: metricsview.OperatorGt,
													Expressions: []*metricsview.Expression{
														{
															Name: "sales",
														},
														{
															Value: 100,
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"between expression",
			"x BETWEEN 1 AND 10",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorAnd,
					Expressions: []*metricsview.Expression{
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorGte,
								Expressions: []*metricsview.Expression{
									{
										Name: "x",
									},
									{
										Value: 1,
									},
								},
							},
						},
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorLte,
								Expressions: []*metricsview.Expression{
									{
										Name: "x",
									},
									{
										Value: 10,
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"not between expression",
			"x NOT BETWEEN 1 AND 10",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorOr,
					Expressions: []*metricsview.Expression{
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorLt,
								Expressions: []*metricsview.Expression{
									{
										Name: "x",
									},
									{
										Value: 1,
									},
								},
							},
						},
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorGt,
								Expressions: []*metricsview.Expression{
									{
										Name: "x",
									},
									{
										Value: 10,
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"subquery expression with distinct",
			"dim IN (SELECT DISTINCT dim FROM mv)",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Subquery: &metricsview.Subquery{
								Dimension: metricsview.Dimension{Name: "dim"},
							},
						},
					},
				},
			},
			false,
		},
		{
			"subquery expression with matching group by",
			"dim IN (SELECT dim FROM mv GROUP BY dim)",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorIn,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Subquery: &metricsview.Subquery{
								Dimension: metricsview.Dimension{Name: "dim"},
							},
						},
					},
				},
			},
			false,
		},
		{
			"is true expression",
			"dim IS TRUE",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorEq,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Value: true,
						},
					},
				},
			},
			false,
		},
		{
			"is false expression",
			"dim IS FALSE",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorEq,
					Expressions: []*metricsview.Expression{
						{
							Name: "dim",
						},
						{
							Value: false,
						},
					},
				},
			},
			false,
		},
		{
			"is not true expression",
			"dim IS NOT TRUE",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorOr,
					Expressions: []*metricsview.Expression{
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorNeq,
								Expressions: []*metricsview.Expression{
									{
										Name: "dim",
									},
									{
										Value: true,
									},
								},
							},
						},
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorEq,
								Expressions: []*metricsview.Expression{
									{
										Name: "dim",
									},
									{
										Value: nil,
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"is not false expression",
			"dim IS NOT FALSE",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorOr,
					Expressions: []*metricsview.Expression{
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorNeq,
								Expressions: []*metricsview.Expression{
									{
										Name: "dim",
									},
									{
										Value: false,
									},
								},
							},
						},
						{
							Condition: &metricsview.Condition{
								Operator: metricsview.OperatorEq,
								Expressions: []*metricsview.Expression{
									{
										Name: "dim",
									},
									{
										Value: nil,
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"date_add expression",
			"time >= '2021-01-01' + INTERVAL 1 DAY",
			&metricsview.Expression{
				Condition: &metricsview.Condition{
					Operator: metricsview.OperatorGte,
					Expressions: []*metricsview.Expression{
						{
							Name: "time",
						},
						{
							Value: "2021-01-02T00:00:00Z",
						},
					},
				},
			},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := metricssql.ParseFilter(tt.sql)
			if tt.wantErr {
				require.Equal(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				require.EqualValues(t, got, tt.want)
			}
		})
	}
}

func TestParseFilterNowIsUTC(t *testing.T) {
	// Some OLAP engines ignore the offset in timestamp strings, so now() must produce a UTC timestamp regardless of the server's time zone
	expr, err := metricssql.ParseFilter("timestamp < now()")
	require.NoError(t, err)
	val, ok := expr.Condition.Expressions[1].Value.(string)
	require.True(t, ok)
	require.True(t, strings.HasSuffix(val, "Z"), "got %q", val)
}

// TestParseFilterNestedBetween checks that BETWEEN, which holds its operand twice once it's expanded into two comparisons,
// can't be nested in its own operand to build an expression that doubles in size at every level.
func TestParseFilterNestedBetween(t *testing.T) {
	// An operand that is a column, a value or a cast stays supported.
	for _, sql := range []string{
		"x BETWEEN 1 AND 10",
		"5 BETWEEN x AND y",
		"CAST(ts AS DATETIME) BETWEEN '2024-01-01' AND '2024-02-01'",
		"x BETWEEN 1 AND 10 AND y NOT BETWEEN 2 AND 3",
	} {
		_, err := metricssql.ParseFilter(sql)
		require.NoError(t, err, sql)
	}

	// Each level doubles the expression; at 40 levels it would hold about 2^40 nodes once expanded.
	sql := "x"
	for range 40 {
		sql = "(" + sql + " BETWEEN 1 AND 2)"
	}
	_, err := metricssql.ParseFilter(sql)
	require.ErrorContains(t, err, "BETWEEN")

	// The same through a cast, which can wrap any expression.
	sql = "x"
	for range 40 {
		sql = "CAST((" + sql + " BETWEEN 1 AND 2) AS DATETIME)"
	}
	_, err = metricssql.ParseFilter(sql)
	require.ErrorContains(t, err, "BETWEEN")
}

// TestParseFilterNestedDuplicatedOperands checks filters whose operand the SQL builder writes twice, such as NOT IN, IN with NULL and NOT ILIKE.
// The parsed expression stays linear, so it's the SQL generated from it that must not grow with every level of nesting.
func TestParseFilterNestedDuplicatedOperands(t *testing.T) {
	mv := &runtimev1.MetricsViewSpec{
		Table:      "t",
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "x", Column: "x"}},
		Measures:   []*runtimev1.MetricsViewSpec_Measure{{Name: "count", Expression: "count(*)", Type: runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE}},
	}
	for _, tail := range []string{" NOT IN ('a'))", " IN ('a', NULL))", " NOT ILIKE 'a%')"} {
		// One level is a valid filter; nesting a condition as the operand is rejected,
		// both just below the depth that used to pass the SQL size budget and far beyond it.
		for _, depth := range []int{1, 2, 18, 40} {
			sql := "x"
			for range depth {
				sql = "(" + sql + tail
			}
			where, err := metricssql.ParseFilter(sql)
			require.NoError(t, err)
			_, err = metricsview.NewAST(mv, openSecurity{}, &metricsview.Query{MetricsView: "mv", Measures: []metricsview.Measure{{Name: "count"}}, Where: where}, duckdb.DialectDuckDB)
			if depth == 1 {
				require.NoError(t, err, tail)
			} else {
				require.ErrorContains(t, err, "the left side of an IN or LIKE condition must be", tail)
			}
		}
	}
}

// openSecurity is a metricsview.MetricsViewSecurity that grants access to everything.
type openSecurity struct{}

func (openSecurity) CanAccessField(string) bool                { return true }
func (openSecurity) RowFilter(drivers.Dialect) (string, error) { return "", nil }
func (openSecurity) QueryFilter() *runtimev1.Expression        { return nil }
