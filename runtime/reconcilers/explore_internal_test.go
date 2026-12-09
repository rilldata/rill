package reconcilers

import (
	"testing"

	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/stretchr/testify/require"
)

func TestValidateSingleSelectDefaultFilter(t *testing.T) {
	const (
		oneValue     = `"foo" is a single-select filter, which holds one included value, so its condition must be "foo = '<value>'"`
		oneCondition = `"foo" is a single-select filter, which holds one value, so the default filter can only have one condition on it`
		underOr      = `"foo" is a single-select filter, which holds one value, so the default filter can't have a condition on it under an OR`
	)
	for _, tt := range []struct {
		filter string
		// The start of the error, or empty when the filter is valid.
		err string
	}{
		{filter: "foo = 'a'"},
		{filter: "foo IN ('a') AND bar IN ('a', 'b')"},
		{filter: "foo IN (SELECT foo FROM mv1 HAVING x > 1)"},
		{filter: "foo IN ('a') AND foo IN (SELECT foo FROM mv1 HAVING x > 1)"},
		// A condition under an OR can match other values.
		{filter: "foo = 'a' OR foo = 'b'", err: underOr},
		{filter: "(foo = 'a' OR bar = 'x') AND baz = 'y'", err: underOr},
		{filter: "(bar = 'x' OR baz = 'y') AND foo = 'a'"},
		{filter: "foo IN ('a', 'b')", err: oneValue},
		{filter: "foo != 'a'", err: oneValue},
		{filter: "foo NOT IN ('a')", err: oneValue},
		{filter: "foo LIKE '%a%'", err: oneValue},
		{filter: "foo > 'a'", err: oneValue},
		{filter: "foo IS NULL", err: oneValue},
		// The frontend reads the dimension from the first operand, so it leaves a reversed condition alone.
		{filter: "'a' = foo", err: oneValue},
		{filter: "'a' != foo", err: oneValue},
		// Three or more conditions parse as nested ANDs.
		{filter: "bar = 'x' AND foo IN ('a') AND baz IN ('y', 'z')"},
		{filter: "foo IN ('a', 'b') AND bar = 'x' AND baz = 'y'", err: oneValue},
		{filter: "bar = 'x' AND foo != 'a' AND baz = 'y'", err: oneValue},
		{filter: "foo LIKE '%a%' AND bar = 'x' AND baz = 'y'", err: oneValue},
		// A second condition on the dimension would be a second value.
		{filter: "foo = 'a' AND foo = 'b'", err: oneCondition},
		{filter: "foo = 'a' AND bar = 'x' AND foo = 'b'", err: oneCondition},
	} {
		t.Run(tt.filter, func(t *testing.T) {
			expr, err := metricssql.ParseFilter(tt.filter)
			require.NoError(t, err)
			err = validateSingleSelectDefaultFilter(metricsview.ExpressionToProto(expr), []string{"foo"})
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.err)
			}
		})
	}
}
