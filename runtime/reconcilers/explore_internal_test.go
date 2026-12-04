package reconcilers

import (
	"testing"

	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/stretchr/testify/require"
)

func TestValidateSingleSelectDefaultFilter(t *testing.T) {
	for _, tt := range []struct {
		filter string
		valid  bool
	}{
		{filter: "foo = 'a'", valid: true},
		{filter: "foo IN ('a') AND bar IN ('a', 'b')", valid: true},
		{filter: "foo != 'a'", valid: true},
		{filter: "foo NOT IN ('a')", valid: true},
		{filter: "foo IN (SELECT foo FROM mv1 HAVING x > 1)", valid: true},
		{filter: "foo = 'a' OR foo = 'b'", valid: true}, // A nested condition is left alone, as the frontend does.
		{filter: "foo IN ('a', 'b')"},
		{filter: "bar = 'b' AND foo NOT IN ('a', 'b')"},
		{filter: "foo LIKE '%a%'"},
		{filter: "foo > 'a'"},
		{filter: "foo IS NULL"},
	} {
		t.Run(tt.filter, func(t *testing.T) {
			expr, err := metricssql.ParseFilter(tt.filter)
			require.NoError(t, err)
			err = validateSingleSelectDefaultFilter(metricsview.ExpressionToProto(expr), []string{"foo"})
			if tt.valid {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, `"foo" is a single-select filter, which holds one value`)
			}
		})
	}
}
