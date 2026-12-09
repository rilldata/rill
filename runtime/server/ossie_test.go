package server_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ossie"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/semanticimport"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"
)

func init() {
	// gotest.tools/v3, a dependency of this test binary, already registers -update; reuse it rather than redefining it.
	if flag.Lookup("update") == nil {
		flag.Bool("update", false, "update the golden files of Ossie exports")
	}
}

// ossieDuckDBFiles is a DuckDB project with a metrics view of every kind of element, a security policy,
// an Ossie source document with several models and foreign extensions, and a metrics view with errors.
var ossieDuckDBFiles = map[string]string{
	"rill.yaml": "display_name: Acme Sales\n",
	"orders.sql": `
SELECT * FROM (VALUES
  (TIMESTAMP '2024-01-01 10:00:00', DATE '2024-01-02', 'US', 'web', 100.0, 60.0, 1, ['a', 'b'], 'completed'),
  (TIMESTAMP '2024-01-01 11:00:00', DATE '2024-01-03', 'DE', 'store', 50.0, 20.0, 2, ['b'], 'refunded'),
  (TIMESTAMP '2024-01-02 09:00:00', DATE '2024-01-04', 'US', 'store', 70.0, 30.0, 1, [], 'completed')
) AS t(created_at, ship_date, country, channel, amount, cost, user_id, tags, status)
`,
	"orders_metrics.yaml": `
type: metrics_view
version: 1
model: orders
display_name: Orders
description: One row per order.
ai_instructions: Amounts are in USD.
timeseries: created_at
smallest_time_grain: hour
metadata:
  ossie_source: ossie/sales.ossie.json
  ossie_model: sales
  ossie_dataset: orders
dimensions:
  - name: country
    column: country
    tags: [Geography]
  - name: channel_label
    display_name: Channel
    expression: upper(channel)
  - name: ship_date
    column: ship_date
  - name: tags
    column: tags
    unnest: true
measures:
  - name: revenue
    expression: sum(amount)
    format_preset: currency_usd
  - name: cost_total
    expression: sum(cost)
    lower_is_better: true
  - name: orders
    expression: count(*)
  - name: buyers
    expression: count(distinct user_id)
  - name: completed_revenue
    expression: sum(amount) filter (where status = 'completed')
  - name: margin
    type: derived
    expression: revenue - cost_total
    requires: [revenue, cost_total]
  - name: margin_pct
    type: derived
    expression: margin / nullif(revenue, 0)
    requires: [margin, revenue]
    format_preset: percentage
  - name: revenue_running
    type: derived
    expression: sum(revenue)
    requires: [revenue]
    window:
      order: created_at
      frame: RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW
security:
  access: true
  exclude:
    - if: "'{{ .user.domain }}' != 'example.com'"
      names: [cost_total, created_at]
`,
	// A 0.1.1 document with several models: the metrics view's provenance names the one it was imported from.
	"ossie/sales.ossie.json": `{
  "version": "0.1.1",
  "semantic_model": [
    {
      "name": "inventory",
      "datasets": [{"name": "stock", "source": "stock", "fields": [{"name": "sku", "expression": {"dialects": [{"dialect": "ANSI_SQL", "expression": "sku"}]}}]}]
    },
    {
      "name": "sales",
      "datasets": [{
        "name": "orders",
        "source": "orders",
        "fields": [{"name": "country", "expression": {"dialects": [{"dialect": "ANSI_SQL", "expression": "country"}]}, "custom_extensions": [{"vendor_name": "DBT", "data": "{\"config\": {\"meta\": {\"owner\": \"growth\"}}}"}]}],
        "custom_extensions": [{"vendor_name": "SNOWFLAKE", "data": "{\"synonyms\": [\"sales orders\"]}"}]
      }]
    }
  ]
}
`,
	"broken_metrics.yaml": `
type: metrics_view
version: 1
model: orders
dimensions:
  - name: missing
    column: no_such_column
measures:
  - name: total
    expression: sum(amount)
`,
}

func TestExportMetricsViewsOssie(t *testing.T) {
	// Staged changes keep serving a metrics view's last valid spec after it breaks, which the "dropped table" case needs.
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: ossieDuckDBFiles, StageChanges: true})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 1, 0)
	srv := newOssieTestServer(t, rt)

	// A user the security policy lets see everything, who can also read the repo for the source document.
	full := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserAttributes: map[string]any{"domain": "example.com"},
		Permissions:    []runtime.Permission{runtime.ReadObjects, runtime.ReadRepo},
	})

	t.Run("0.3.0.dev0", func(t *testing.T) {
		res, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"orders_metrics"}})
		require.NoError(t, err)
		requireOssieGolden(t, "duckdb", res)
		requireNoSchemaViolations(t, res)
	})

	t.Run("0.1.1", func(t *testing.T) {
		res, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"orders_metrics"}, OssieVersion: ossie.Version011})
		require.NoError(t, err)
		requireOssieGolden(t, "duckdb.v011", res)
		requireNoSchemaViolations(t, res)
	})

	t.Run("strict", func(t *testing.T) {
		lenient, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"orders_metrics"}})
		require.NoError(t, err)
		strict, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"orders_metrics"}, Strict: true})
		require.NoError(t, err)
		require.Equal(t, lenient.Document, strict.Document)
		require.Equal(t, countSeverity(lenient, "error")+countSeverity(lenient, "warning"), countSeverity(strict, "error"))
		require.Zero(t, countSeverity(strict, "warning"))
		require.Positive(t, countSeverity(strict, "error"))
	})

	t.Run("json", func(t *testing.T) {
		res, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"orders_metrics"}, Format: runtimev1.ExportMetricsViewsOssieRequest_FORMAT_JSON})
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(res.Document, "{\n"))
		doc := ossie.Parse([]byte(res.Document), nil)
		require.NotNil(t, doc.Model)
		require.Equal(t, "orders_metrics", doc.Model.Name)
	})

	t.Run("security", func(t *testing.T) {
		// cost_total is hidden from this user, so margin and margin_pct, which depend on it, are left out without naming it.
		// The time dimension is hidden too, so it is not named as the timeseries, and revenue_running, which is ordered by it, is left out.
		// The repo is not readable, so the source document's foreign extensions are not exported again.
		ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
			UserAttributes: map[string]any{"domain": "other.com"},
			Permissions:    []runtime.Permission{runtime.ReadObjects},
		})
		res, err := srv.ExportMetricsViewsOssie(ctx, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"orders_metrics"}})
		require.NoError(t, err)
		require.NotContains(t, res.Document, "cost")
		require.NotContains(t, res.Document, "margin")
		require.NotContains(t, res.Document, "created_at")
		require.NotContains(t, res.Document, "SNOWFLAKE")
		for _, is := range res.Issues {
			require.NotContains(t, is.Message, "cost")
			require.NotContains(t, is.Message, "created_at")
		}
		require.Equal(t, 3, countCode(res, "REFERENCE_UNRESOLVED"))
		require.Equal(t, 1, countCode(res, "SECURITY_NOT_EXPORTED"))

		ctx = auth.WithClaims(t.Context(), &runtime.SecurityClaims{})
		_, err = srv.ExportMetricsViewsOssie(ctx, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	t.Run("all metrics views", func(t *testing.T) {
		res, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID})
		require.NoError(t, err)
		doc := ossie.Parse([]byte(res.Document), nil)
		require.NotNil(t, doc.Model)
		// Named after the project, with the metrics view that has errors reported and left out.
		require.Equal(t, "acme_sales", doc.Model.Name)
		require.Len(t, doc.Model.Datasets, 1)
		require.Equal(t, 1, countCode(res, "METRICS_VIEW_INVALID"))

		_, err = srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"broken_metrics"}})
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
		_, err = srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"nope"}})
		require.Equal(t, codes.NotFound, status.Code(err))
		_, err = srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, OssieVersion: "0.2.0"})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("dropped table", func(t *testing.T) {
		// Deleting the model drops its table, while the metrics view keeps its last valid spec:
		// an export of all metrics views leaves it out, and an export of it alone fails.
		testruntime.PutFiles(t, rt, instanceID, map[string]string{
			"returns.sql":          "SELECT 'damaged' AS reason, 10.0 AS refund",
			"returns_metrics.yaml": "type: metrics_view\nversion: 1\nmodel: returns\nmeasures:\n  - name: refunds\n    expression: sum(refund)\n",
		})
		testruntime.ReconcileParserAndWait(t, rt, instanceID)
		testruntime.DeleteFiles(t, rt, instanceID, "returns.sql")
		testruntime.ReconcileParserAndWait(t, rt, instanceID)

		res, err := srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID})
		require.NoError(t, err)
		doc := ossie.Parse([]byte(res.Document), nil)
		require.NotNil(t, doc.Model)
		require.Len(t, doc.Model.Datasets, 1)
		require.Equal(t, 2, countCode(res, "METRICS_VIEW_INVALID"))
		require.True(t, slices.ContainsFunc(res.Issues, func(is *runtimev1.ExportMetricsViewsOssieResponse_Issue) bool {
			return is.Code == "METRICS_VIEW_INVALID" && is.Path == "datasets[returns_metrics]"
		}))

		_, err = srv.ExportMetricsViewsOssie(full, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"returns_metrics"}})
		require.Error(t, err)
	})
}

// TestExportMetricsViewsOssieRoundTrip imports an Ossie document, exports the generated metrics views, and imports the export again.
// Both imports must reconcile to the same metrics views: `rill semantic import ossie` and `rill semantic export ossie` are a fixed point.
// Only the order of measures may change, because Ossie lists derived measures as model metrics after the dataset metrics.
func TestExportMetricsViewsOssieRoundTrip(t *testing.T) {
	// The importer's own fixture: dataset and model metrics, metric references, dialect variants, a RILL extension and foreign extensions.
	doc, err := os.ReadFile(filepath.Join("..", "semanticimport", "testdata", "ossie", "sales.ossie.yaml"))
	require.NoError(t, err)
	// Add an extension of another vendor, which the export must find through the generated metrics view's provenance.
	var tree map[string]any
	require.NoError(t, yaml.Unmarshal(doc, &tree))
	ds := tree["datasets"].([]any)[0].(map[string]any)
	exts, _ := ds["nonportable_extensions"].([]any)
	ds["nonportable_extensions"] = append(exts, map[string]any{"vendor_name": "SNOWFLAKE", "data": map[string]any{"synonyms": []any{"sales orders"}}})
	doc, err = yaml.Marshal(tree)
	require.NoError(t, err)
	data := map[string]string{
		"rill.yaml": "display_name: Sales\n",
		"orders.sql": `
SELECT * FROM (VALUES
  (1, DATE '2026-01-05', 'east', 'web', 'complete', 100.0),
  (2, DATE '2026-01-06', 'east', 'store', 'returned', 50.0),
  (3, DATE '2026-02-01', 'west', 'web', 'complete', 200.0)
) AS t(order_id, order_date, region, channel, status, amount)`,
		"refunds.sql": `SELECT 1 AS refund_id, 2 AS order_id, 50.0 AS amount`,
	}

	// importDoc imports a document kept at source in a project with the data models.
	// It returns the reconciled metrics views by name and the import's issues.
	importDoc := func(doc []byte, source, prefix string) (*runtime.Runtime, string, map[string]*runtimev1.MetricsViewSpec, []ossie.Issue) {
		sum := sha256.Sum256(doc)
		p := semanticimport.Provenance{Command: semanticimport.OssieCommand, Source: source, SHA256: hex.EncodeToString(sum[:])}
		m, issues := semanticimport.FromOssie(ossie.Parse(doc, nil), &semanticimport.OssieOptions{
			Source:  p.Source,
			SHA256:  p.SHA256,
			Dialect: semanticimport.DialectForDriver("duckdb"),
			Prefix:  prefix,
		})
		require.NotNil(t, m)
		files, err := semanticimport.Files(m, "metrics", p)
		require.NoError(t, err)

		project := map[string]string{source: string(doc)}
		for k, v := range data {
			project[k] = v
		}
		for _, f := range files {
			project[f.Path] = string(f.Data)
		}
		rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: project})
		// The parser, two models and two metrics views.
		testruntime.RequireReconcileState(t, rt, id, 5, 0, 0)

		ctrl, err := rt.Controller(t.Context(), id)
		require.NoError(t, err)
		rs, err := ctrl.List(t.Context(), runtime.ResourceKindMetricsView, "", false)
		require.NoError(t, err)
		specs := make(map[string]*runtimev1.MetricsViewSpec)
		for _, r := range rs {
			specs[r.Meta.Name.Name] = r.GetMetricsView().State.ValidSpec
		}
		return rt, id, specs, issues
	}

	rt, id, first, _ := importDoc(doc, "sales.ossie.yaml", "sales_")
	srv := newOssieTestServer(t, rt)
	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadRepo}})
	res, err := srv.ExportMetricsViewsOssie(ctx, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: id})
	require.NoError(t, err)
	require.Zero(t, countSeverity(res, "error"), res.Issues)
	require.Equal(t, 1, countCode(res, "EXTENSION_PRESERVED"), res.Issues)
	require.Contains(t, res.Document, "sales orders")

	// The export names its datasets after the metrics views, which already carry the prefix.
	_, _, second, issues := importDoc([]byte(res.Document), "sales_export.ossie.yaml", "")
	// The importer applies everything the export contains.
	for _, is := range issues {
		require.Equal(t, ossie.SeverityInfo, is.Severity, "%s %s: %s", is.Code, is.Path, is.Message)
	}
	require.Len(t, second, len(first))
	for name, want := range first {
		got := second[name]
		require.NotNil(t, got, "metrics view %q is missing after the round trip", name)
		want, got = sortedMeasures(want), sortedMeasures(got)
		require.True(t, proto.Equal(want, got), "metrics view %q differs after the round trip:\nfirst:  %s\nsecond: %s", name, protojson.Format(want), protojson.Format(got))
	}
}

// TestExportMetricsViewsOssieClickHouse exports a ClickHouse metrics view with a lookup dimension backed by a dictionary.
func TestExportMetricsViewsOssieClickHouse(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"clickhouse"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: clickhouse\n",
			"events.sql": `
-- @connector: clickhouse
select toDateTime64('2024-01-01 00:00:00', 3, 'UTC') + toIntervalHour(number) as event_time,
  toDate('2024-01-01') + intDiv(number, 24) as event_date,
  ['a', 'b', 'c'][1 + number % 3] as country_code,
  toUInt32(number % 7) as user_id,
  toFloat64(number % 10) as price
from numbers(100)
`,
			"countries.yaml": `
type: model
connector: clickhouse
sql: select 'a' as code, 'Austria' as name union all select 'b' as code, 'Belgium' as name union all select 'c' as code, 'Chile' as name
output:
  connector: clickhouse
  type: DICTIONARY
  primary_key: code
  dictionary_source_user: default
  dictionary_source_password: default
`,
			"events_metrics.yaml": `
type: metrics_view
version: 1
model: events
timeseries: event_time
dimensions:
  - name: country_code
    column: country_code
  - name: country
    column: country_code
    lookup_table: countries
    lookup_key_column: code
    lookup_value_column: name
  - name: event_date
    column: event_date
measures:
  - name: revenue
    expression: sum(price)
  - name: users
    expression: uniq(user_id)
  - name: revenue_per_user
    type: derived
    expression: revenue / users
    requires: [revenue, users]
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)
	srv := newOssieTestServer(t, rt)

	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadObjects}})
	res, err := srv.ExportMetricsViewsOssie(ctx, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"events_metrics"}})
	require.NoError(t, err)
	requireOssieGolden(t, "clickhouse", res)
	requireNoSchemaViolations(t, res)
}

// TestExportMetricsViewsOssieSnowflake checks that Snowflake accepts a 0.1.1 export of a Snowflake metrics view.
// SYSTEM$CREATE_SEMANTIC_VIEW_FROM_OSSIE_YAML has no verify-only mode, so the test creates a uniquely named semantic view and drops it.
func TestExportMetricsViewsOssieSnowflake(t *testing.T) {
	t.Skip("skipping due to inactive Snowflake account")
	testmode.Expensive(t)

	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		TestConnectors: []string{"snowflake"},
		Files: map[string]string{
			"rill.yaml": "olap_connector: snowflake\n",
			"ad_bids_metrics.yaml": `
type: metrics_view
version: 1
table: ad_bids
database: integration_test
database_schema: public
timeseries: timestamp
dimensions:
  - name: publisher
    column: publisher
  - name: domain
    column: domain
measures:
  - name: bids
    expression: count(*)
  - name: avg_bid_price
    expression: avg(bid_price)
  - name: total_bid_price
    expression: sum(bid_price)
  - name: price_per_bid
    type: derived
    expression: total_bid_price / nullif(bids, 0)
    requires: [total_bid_price, bids]
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 2, 0, 0)
	srv := newOssieTestServer(t, rt)

	name := fmt.Sprintf("rill_ossie_export_test_%d", time.Now().UnixNano())
	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadObjects}})
	res, err := srv.ExportMetricsViewsOssie(ctx, &runtimev1.ExportMetricsViewsOssieRequest{InstanceId: instanceID, MetricsViews: []string{"ad_bids_metrics"}, OssieVersion: ossie.Version011, ModelName: name})
	require.NoError(t, err)
	require.Zero(t, countSeverity(res, "error"), res.Issues)

	olap, release, err := rt.OLAP(t.Context(), instanceID, "")
	require.NoError(t, err)
	defer release()
	t.Cleanup(func() {
		_ = olap.Exec(context.Background(), &drivers.Statement{Query: fmt.Sprintf("DROP SEMANTIC VIEW IF EXISTS integration_test.public.%s", name)})
	})
	rows, err := olap.Query(t.Context(), &drivers.Statement{
		Query: "CALL SYSTEM$CREATE_SEMANTIC_VIEW_FROM_OSSIE_YAML('integration_test.public', ?)",
		Args:  []any{res.Document},
	})
	require.NoError(t, err)
	require.NoError(t, rows.Close())
}

// sortedMeasures returns a copy of a spec with its measures sorted by name.
func sortedMeasures(spec *runtimev1.MetricsViewSpec) *runtimev1.MetricsViewSpec {
	spec = proto.Clone(spec).(*runtimev1.MetricsViewSpec)
	slices.SortFunc(spec.Measures, func(a, b *runtimev1.MetricsViewSpec_Measure) int { return strings.Compare(a.Name, b.Name) })
	return spec
}

func newOssieTestServer(t *testing.T, rt *runtime.Runtime) *server.Server {
	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	return srv
}

// requireOssieGolden compares an export's document and issue report with golden files in testdata/ossie.
func requireOssieGolden(t *testing.T, name string, res *runtimev1.ExportMetricsViewsOssieResponse) {
	t.Helper()
	var report strings.Builder
	for _, is := range res.Issues {
		action := strings.ToLower(strings.TrimPrefix(is.Action.String(), "ACTION_"))
		fmt.Fprintf(&report, "%s %s %s %s: %s\n", severityName(is), is.Code, is.Path, action, is.Message)
	}
	for path, got := range map[string]string{
		filepath.Join("testdata", "ossie", name+".yaml"):       res.Document,
		filepath.Join("testdata", "ossie", name+".issues.txt"): report.String(),
	} {
		if flag.Lookup("update").Value.String() == "true" {
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
			require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "run the test with -update to create the golden file")
		require.Equal(t, string(want), got, path)
	}
}

func requireNoSchemaViolations(t *testing.T, res *runtimev1.ExportMetricsViewsOssieResponse) {
	t.Helper()
	require.Zero(t, countCode(res, string(ossie.CodeSchemaViolation)), res.Issues)
}

// countSeverity counts the issues of a severity, named as in the ossie package, such as "error".
func countSeverity(res *runtimev1.ExportMetricsViewsOssieResponse, severity string) int {
	n := 0
	for _, is := range res.Issues {
		if severityName(is) == severity {
			n++
		}
	}
	return n
}

func countCode(res *runtimev1.ExportMetricsViewsOssieResponse, code string) int {
	n := 0
	for _, is := range res.Issues {
		if is.Code == code {
			n++
		}
	}
	return n
}

// severityName returns an issue's severity as the ossie package names it, such as "error".
func severityName(is *runtimev1.ExportMetricsViewsOssieResponse_Issue) string {
	return strings.ToLower(strings.TrimPrefix(is.Severity.String(), "SEVERITY_"))
}
