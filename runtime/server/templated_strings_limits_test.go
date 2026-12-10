package server_test

import (
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestRequestTemplateLimits checks that the templates that a viewer can submit are evaluated within limits.
// A viewer can submit a template as the body of ResolveTemplatedString and as the SQL of a metrics_sql query.
// Without limits, each of the templates below exhausts the memory of the runtime, keeps a CPU busy for hours,
// or, for the value that contains itself, overflows the stack and terminates the process.
func TestRequestTemplateLimits(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"model.sql": `SELECT 'US' AS country, 100::HUGEINT AS revenue`,
			"mv.yaml": `
type: metrics_view
version: 1
model: model
dimensions:
- column: country
measures:
- name: total_revenue
  expression: SUM(revenue)
`,
			// Without the cache, query results come as the driver returns them, such as *big.Int for a HUGEINT, whose methods can do unbounded work.
			// The cache decodes them from JSON, as float64, and so does the text resolver for an uncached view.
			"mv_uncached.yaml": `
type: metrics_view
version: 1
model: model
cache:
  enabled: false
dimensions:
- column: country
measures:
- name: total_revenue
  expression: SUM(revenue)
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// The permissions of a viewer
	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "viewer",
		Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.ReadAPI},
	})

	// The template gets a number from JSON, like that of a cached view, rather than the big integer itself.
	res, err := srv.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId: instanceID,
		Body:       `{{ range metrics_sql_rows "SELECT total_revenue FROM mv_uncached" }}{{ kindOf .total_revenue }}{{ end }}`,
	})
	require.NoError(t, err)
	require.Equal(t, "float64", res.Body)

	templates := []string{
		`{{ repeat 2000000000 "xxxxx" }}`,
		`{{ until 1000000000 }}`,
		`{{ $x := "a" }}{{ range until 40 }}{{ $x = print $x $x }}{{ end }}`,
		`{{ range 1000000000000 }}{{ end }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ metrics_sql (print "SELECT total_revenue FROM mv" $d) }}`,
		`{{ range metrics_sql_rows "SELECT total_revenue FROM mv_uncached" }}{{ .total_revenue.Lsh .total_revenue 8000000000 }}{{ end }}`,
		// A pipeline passes its value as the last argument of the method; SetInt64 makes the receiver a large prime first.
		`{{ range metrics_sql_rows "SELECT total_revenue FROM mv_uncached" }}{{ with .total_revenue }}{{ $_ := int64 1000000007 | .SetInt64 }}{{ 2000000000 | .ProbablyPrime }}{{ end }}{{ end }}`,
		// Format does work in proportion to its layout, which is passed directly or through a pipeline.
		`{{ $l := repeat 1000000 "2006" }}{{ $t := now }}{{ range 3000 }}{{ $_ := $t.Format $l }}{{ end }}`,
		`{{ $l := repeat 1000000 "2006" }}{{ range 1000 }}{{ $_ := $l | (now).Format }}{{ end }}`,
		// Ranging over a map sorts its keys before the body runs, which breaks out at once.
		`{{ $m := split "," (repeat 300000 ",") }}{{ range 100 }}{{ range $m }}{{ break }}{{ end }}{{ end }}`,
		// Add grows a big integer by a bit per call, and String takes time in proportion to its size.
		`{{ range metrics_sql_rows "SELECT total_revenue FROM mv_uncached" }}{{ $v := .total_revenue }}{{ range 200000 }}{{ $_ := $v.Add $v $v }}{{ end }}{{ range 3000 }}{{ $_ := $v.String }}{{ end }}{{ $v.BitLen }}{{ end }}`,
	}
	for _, tmpl := range templates {
		start := time.Now()
		_, err := srv.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
			InstanceId: instanceID,
			Body:       tmpl,
		})
		require.Error(t, err, tmpl)
		require.Less(t, time.Since(start), 30*time.Second, tmpl)

		start = time.Now()
		_, err = srv.QueryResolver(ctx, &runtimev1.QueryResolverRequest{
			InstanceId:         instanceID,
			Resolver:           "metrics_sql",
			ResolverProperties: must(structpb.NewStruct(map[string]any{"sql": "SELECT total_revenue FROM mv " + tmpl})),
		})
		require.Error(t, err, tmpl)
		require.Less(t, time.Since(start), 30*time.Second, tmpl)
	}

	// The metrics_sql resolver resolves the SQL of each metrics_sql call as a template too.
	// Those templates share the budget of the text template, so calling metrics_sql in a loop can't multiply it.
	for _, tmpl := range []string{
		`{{ range 100 }}{{ $_ := metrics_sql "SELECT total_revenue FROM mv {{ range 1900000 }}{{ end }}" }}{{ end }}done`,
		// Distinct SQL, which the analysis pass that finds the metrics views resolves for each call
		`{{ range $i := until 40 }}{{ $_ := metrics_sql (print "SELECT total_revenue FROM mv {{ range 100000000 }}{{ end }} -- " $i) }}{{ end }}`,
	} {
		start := time.Now()
		_, err := srv.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
			InstanceId: instanceID,
			Body:       tmpl,
		})
		require.ErrorContains(t, err, "template is too expensive to evaluate", tmpl)
		require.Less(t, time.Since(start), 10*time.Second, tmpl)
	}

	// Templates that stay within the limits still resolve.
	res, err = srv.ResolveTemplatedString(ctx, &runtimev1.ResolveTemplatedStringRequest{
		InstanceId: instanceID,
		Body:       `Revenue: {{ metrics_sql "SELECT total_revenue FROM mv" }}{{ range metrics_sql_rows "SELECT country, total_revenue FROM mv" }}, {{ .country }}: {{ .total_revenue }}{{ end }}`,
	})
	require.NoError(t, err)
	require.Equal(t, "Revenue: 100, US: 100", res.Body)
}
