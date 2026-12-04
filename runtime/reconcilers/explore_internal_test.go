package reconcilers

import (
	"testing"

	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/stretchr/testify/require"
)

func TestValidateSingleSelectDefaultFilter(t *testing.T) {
	const (
		oneValue      = `"foo" is a single-select filter, which holds one value, so its condition must be`
		oneCondition  = `"foo" is a single-select filter, which holds one value, so the default filter can only have one condition on it`
		includedValue = `"foo" is a required single-select filter, which holds one included value`
	)
	for _, tt := range []struct {
		filter   string
		required bool
		// The start of the error, or empty when the filter is valid.
		err string
	}{
		{filter: "foo = 'a'"},
		{filter: "foo IN ('a') AND bar IN ('a', 'b')"},
		{filter: "foo != 'a'"},
		{filter: "foo NOT IN ('a')"},
		{filter: "foo IN (SELECT foo FROM mv1 HAVING x > 1)"},
		{filter: "foo IN ('a') AND foo IN (SELECT foo FROM mv1 HAVING x > 1)"},
		// A condition under an OR is left alone, as the frontend does.
		{filter: "foo = 'a' OR foo = 'b'"},
		{filter: "(foo IN ('a', 'b') OR bar = 'x') AND baz = 'y'"},
		{filter: "foo IN ('a', 'b')", err: oneValue},
		{filter: "bar = 'b' AND foo NOT IN ('a', 'b')", err: oneValue},
		{filter: "foo LIKE '%a%'", err: oneValue},
		{filter: "foo > 'a'", err: oneValue},
		{filter: "foo IS NULL", err: oneValue},
		// Three or more conditions parse as nested ANDs.
		{filter: "bar = 'x' AND foo != 'a' AND baz IN ('y', 'z')"},
		{filter: "foo IN ('a', 'b') AND bar = 'x' AND baz = 'y'", err: oneValue},
		{filter: "bar = 'x' AND foo NOT IN ('a', 'b') AND baz = 'y'", err: oneValue},
		{filter: "foo LIKE '%a%' AND bar = 'x' AND baz = 'y'", err: oneValue},
		// A second condition on the dimension would be a second value.
		{filter: "foo != 'a' AND foo != 'b'", err: oneCondition},
		{filter: "foo = 'a' AND bar = 'x' AND foo = 'b'", err: oneCondition},
		// A required single-select filter must include its value.
		{filter: "foo = 'a'", required: true},
		{filter: "bar = 'x' AND foo IN ('a') AND baz = 'y'", required: true},
		{filter: "foo != 'a'", required: true, err: includedValue},
		{filter: "foo NOT IN ('a')", required: true, err: includedValue},
		{filter: "bar = 'x' AND foo != 'a' AND baz = 'y'", required: true, err: includedValue},
		{filter: "foo IN ('a', 'b')", required: true, err: includedValue},
	} {
		name := tt.filter
		if tt.required {
			name += " (required)"
		}
		t.Run(name, func(t *testing.T) {
			expr, err := metricssql.ParseFilter(tt.filter)
			require.NoError(t, err)
			var required []string
			if tt.required {
				required = []string{"foo"}
			}
			err = validateSingleSelectDefaultFilter(metricsview.ExpressionToProto(expr), []string{"foo"}, required)
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.err)
			}
		})
	}
}
