package semanticimport_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/ossie"
	"github.com/rilldata/rill/runtime/semanticimport"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"

	_ "github.com/rilldata/rill/runtime/resolvers"
)

// TestReconcile imports a document, reconciles the generated metrics views on DuckDB, and checks the values of their measures.
func TestReconcile(t *testing.T) {
	data, err := os.ReadFile("testdata/ossie/sales.ossie.yaml")
	require.NoError(t, err)
	sum := sha256.Sum256(data)
	p := semanticimport.Provenance{Command: semanticimport.OssieCommand, Source: "sales.ossie.yaml", SHA256: hex.EncodeToString(sum[:])}

	m, _ := semanticimport.FromOssie(ossie.Parse(data, nil), &semanticimport.OssieOptions{
		Source:  p.Source,
		SHA256:  p.SHA256,
		Dialect: semanticimport.DialectForDriver("duckdb"),
		Prefix:  "sales_",
	})
	require.NotNil(t, m)
	files, err := semanticimport.Files(m, "metrics/ossie/"+m.Name, p)
	require.NoError(t, err)

	projectFiles := map[string]string{
		"rill.yaml": "",
		// The source document lives in the project; the parser skips it.
		"sales.ossie.yaml": string(data),
		"orders.sql": `
SELECT * FROM (VALUES
  (1, DATE '2026-01-05', 'east', 'web', 'complete', 100.0),
  (2, DATE '2026-01-06', 'east', 'store', 'returned', 50.0),
  (3, DATE '2026-02-01', 'west', 'web', 'complete', 200.0),
  (4, DATE '2026-02-03', 'west', 'web', 'complete', 25.0),
  (5, DATE '2026-02-10', 'east', 'web', 'complete', 80.0)
) AS t(order_id, order_date, region, channel, status, amount)`,
		"refunds.sql": `SELECT 1 AS refund_id, 2 AS order_id, 50.0 AS amount`,
	}
	for _, f := range files {
		projectFiles[f.Path] = string(f.Data)
	}
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: projectFiles})
	// The parser, two models and two metrics views; imports generate no explores.
	testruntime.RequireReconcileState(t, rt, id, 5, 0, 0)

	query := func(view string, measures ...string) map[string]map[string]any {
		var ms []map[string]any
		for _, name := range measures {
			ms = append(ms, map[string]any{"name": name})
		}
		props := map[string]any{"metrics_view": view, "measures": ms}
		if view == "sales_orders" {
			props["dimensions"] = []map[string]any{{"name": "region"}}
		}
		res, _, err := rt.Resolve(t.Context(), &runtime.ResolveOptions{
			InstanceID:         id,
			Resolver:           "metrics",
			ResolverProperties: props,
			Claims:             &runtime.SecurityClaims{SkipChecks: true},
		})
		require.NoError(t, err)
		defer res.Close()
		rows := map[string]map[string]any{}
		for {
			row, err := res.Next()
			if err != nil {
				break
			}
			key, _ := row["region"].(string)
			rows[key] = row
		}
		return rows
	}

	rows := query("sales_orders", "revenue", "order_count", "completed_revenue", "median_amount", "average_order_value", "net_revenue", "east_share")
	want := map[string]map[string]float64{
		"east": {"revenue": 230, "order_count": 3, "completed_revenue": 180, "median_amount": 80, "average_order_value": 230.0 / 3, "net_revenue": 207, "east_share": 1},
		"west": {"revenue": 225, "order_count": 2, "completed_revenue": 225, "median_amount": 112.5, "average_order_value": 112.5, "net_revenue": 202.5},
	}
	require.Len(t, rows, 2)
	for region, measures := range want {
		for name, v := range measures {
			require.InDelta(t, v, toFloat(t, rows[region][name]), 1e-9, "%s %s", region, name)
		}
	}
	require.Nil(t, rows["west"]["east_share"])

	rows = query("sales_refunds", "refund_total")
	require.InDelta(t, 50.0, toFloat(t, rows[""]["refund_total"]), 1e-9)
}

func toFloat(t *testing.T, v any) float64 {
	switch v := v.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int64:
		return float64(v)
	case int32:
		return float64(v)
	case int:
		return float64(v)
	}
	require.Failf(t, "not a number", "%T %v", v, v)
	return 0
}
