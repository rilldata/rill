package resolvers

import (
	"testing"
	"time"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestMetricsResolverRelativeTimeRange(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceForProject(t, "ad_bids_2rows")

	for _, expr := range []string{"7D", "7D as of now", "7D as of latest"} {
		t.Run(expr, func(t *testing.T) {
			before := time.Now().UTC().Truncate(24 * time.Hour)
			res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
				InstanceID: instanceID,
				Resolver:   "metrics",
				ResolverProperties: map[string]any{
					"metrics_view": "ad_bids_metrics",
					"measures":     []map[string]any{{"name": "measure_1"}},
					"time_range":   map[string]any{"expression": expr},
				},
				Claims: &runtime.SecurityClaims{},
			})
			require.NoError(t, err)
			defer res.Close()

			tr, ok := res.Meta()["time_range"].(*metricsview.TimeRange)
			require.True(t, ok)
			require.Equal(t, 7*24*time.Hour, tr.End.Sub(tr.Start))
			if expr == "7D as of latest" {
				// The last bid in the fixture is on January 2, 2022.
				require.Equal(t, 2022, tr.End.Year())
				return
			}
			require.False(t, tr.End.Before(before), "relative range ended in the past: %v", tr.End)
			require.False(t, tr.End.After(time.Now().UTC()))
		})
	}
}
