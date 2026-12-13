package resolvers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

// TestSQLAPIArgsEscaping checks that an API can render its arguments into SQL without letting them change the query.
// The arguments come from the API's callers, so anything short of escaping them as values lets a caller read every table in the project.
func TestSQLAPIArgsEscaping(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"models/visits.sql": `
SELECT 'a.com' AS domain, 'Google' AS publisher, 1 AS visits
UNION ALL SELECT 'b.com', 'Yahoo', 2
UNION ALL SELECT 'o''brien.com', 'Microsoft', 3
UNION ALL SELECT 'back\slash.com', 'Meta', 4
`,
			"models/secrets.sql": `SELECT 'hunter2' AS password`,
			"apis/visits.yaml": `
type: api
sql: |
  SELECT domain, publisher, visits FROM visits
  WHERE true
  {{ if hasKey .args "domain" }} AND domain = {{ as_sql_string .args.domain }} {{ end }}
  {{ if hasKey .args "publishers" }} AND publisher IN {{ as_sql_list .args.publishers }} {{ end }}
  ORDER BY {{ as_sql_identifier (default "visits" .args.sort) }}
  LIMIT {{ default 10 .args.limit | int }}
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	api, err := rt.APIForName(context.Background(), instanceID, "visits", &runtime.SecurityClaims{})
	require.NoError(t, err)

	resolve := func(args map[string]any) ([]map[string]any, error) {
		res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
			InstanceID:         instanceID,
			Resolver:           api.Spec.Resolver,
			ResolverProperties: api.Spec.ResolverProperties.AsMap(),
			Args:               args,
			Claims:             &runtime.SecurityClaims{},
		})
		if err != nil {
			return nil, err
		}
		defer res.Close()
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
		return rows, nil
	}
	domains := func(rows []map[string]any) []any {
		res := make([]any, len(rows))
		for i, row := range rows {
			res[i] = row["domain"]
		}
		return res
	}

	// Values are matched as given, including the characters that are special in SQL
	rows, err := resolve(nil)
	require.NoError(t, err)
	require.Len(t, rows, 4)
	rows, err = resolve(map[string]any{"domain": "a.com"})
	require.NoError(t, err)
	require.Equal(t, []any{"a.com"}, domains(rows))
	rows, err = resolve(map[string]any{"domain": "o'brien.com"})
	require.NoError(t, err)
	require.Equal(t, []any{"o'brien.com"}, domains(rows))
	rows, err = resolve(map[string]any{"domain": `back\slash.com`})
	require.NoError(t, err)
	require.Equal(t, []any{`back\slash.com`}, domains(rows))
	rows, err = resolve(map[string]any{"publishers": []any{"Google", "Meta"}, "sort": "domain", "limit": "1"})
	require.NoError(t, err)
	require.Equal(t, []any{"a.com"}, domains(rows))

	// Values that try to change the query only ever match nothing or fail
	for _, payload := range []string{
		`' OR '1'='1`,
		`' OR 1=1 --`,
		`\' OR 1=1 --`,
		`' UNION ALL SELECT password, password, 1 FROM secrets --`,
		`a.com'; DROP TABLE visits; --`,
	} {
		rows, err = resolve(map[string]any{"domain": payload})
		require.NoError(t, err, payload)
		require.Empty(t, rows, payload)

		rows, err = resolve(map[string]any{"publishers": []any{payload}})
		require.NoError(t, err, payload)
		require.Empty(t, rows, payload)

		// The payload is taken as the name of a column, which doesn't exist
		_, err = resolve(map[string]any{"sort": payload})
		require.Error(t, err, payload)

		// The payload is not a number
		rows, err = resolve(map[string]any{"limit": "1 " + payload})
		require.NoError(t, err, payload)
		require.Empty(t, rows, payload)
	}
	rows, err = resolve(map[string]any{"sort": `visits" DESC, (SELECT password FROM secrets) --`})
	require.Error(t, err)
	require.Empty(t, rows)

	// The table is still there
	rows, err = resolve(nil)
	require.NoError(t, err)
	require.Len(t, rows, 4)
}

// TestMetricsSQLAPIArgsEscaping checks the same for an API that uses metrics SQL.
// Metrics SQL has backslash escapes in its string literals, so doubling the quotes is not enough there:
// the backslash in the value \' would escape the first of the two quotes, and the second would end the literal.
func TestMetricsSQLAPIArgsEscaping(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "",
			"models/visits.sql": `
SELECT 'a.com' AS domain, 'Google' AS publisher, 1 AS visits
UNION ALL SELECT 'b.com', 'Yahoo', 2
UNION ALL SELECT 'o''brien.com', 'Microsoft', 3
UNION ALL SELECT 'back\slash.com', 'Meta', 4
`,
			"metrics/visits_metrics.yaml": `
type: metrics_view
version: 1
model: visits
dimensions:
- column: domain
- column: publisher
measures:
- name: total_visits
  expression: SUM(visits)
`,
			"apis/by_domain.yaml": `
type: api
metrics_sql: |
  SELECT domain, total_visits FROM visits_metrics
  WHERE domain = {{ as_sql_string .args.domain }}
`,
			"apis/by_domains.yaml": `
type: api
metrics_sql: |
  SELECT domain, total_visits FROM visits_metrics
  WHERE domain IN {{ as_sql_list .args.domains }}
`,
			// Args printed as is must be numbers (see runtime/parser/template_sql_args.go)
			"apis/by_domain_raw.yaml": `
type: api
metrics_sql: |
  SELECT domain, total_visits FROM visits_metrics
  WHERE domain = '{{ .args.domain }}'
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	resolve := func(name string, args map[string]any) ([]map[string]any, error) {
		api, err := rt.APIForName(context.Background(), instanceID, name, &runtime.SecurityClaims{})
		require.NoError(t, err)
		res, _, err := rt.Resolve(context.Background(), &runtime.ResolveOptions{
			InstanceID:         instanceID,
			Resolver:           api.Spec.Resolver,
			ResolverProperties: api.Spec.ResolverProperties.AsMap(),
			Args:               args,
			Claims:             &runtime.SecurityClaims{},
		})
		if err != nil {
			return nil, err
		}
		defer res.Close()
		var rows []map[string]any
		require.NoError(t, json.Unmarshal(must(res.MarshalJSON()), &rows))
		return rows, nil
	}

	// Values are matched as given, including the characters that are special in metrics SQL
	for _, domain := range []string{"a.com", "o'brien.com", `back\slash.com`} {
		rows, err := resolve("by_domain", map[string]any{"domain": domain})
		require.NoError(t, err, domain)
		require.Len(t, rows, 1, domain)
		require.Equal(t, domain, rows[0]["domain"])

		rows, err = resolve("by_domains", map[string]any{"domains": []any{domain, "nope"}})
		require.NoError(t, err, domain)
		require.Len(t, rows, 1, domain)
		require.Equal(t, domain, rows[0]["domain"])
	}

	// Values that try to change the query only ever match nothing
	for _, payload := range []string{
		`' OR domain IS NOT NULL OR domain = '`,
		`\' OR domain IS NOT NULL OR domain = \'`,
		`\') OR domain IS NOT NULL OR domain IN (\'`,
		`\') OR domain IS NOT NULL -- `,
		`\') OR domain IS NOT NULL #`,
		`\' OR domain IS NOT NULL -- `,
		`\`,
	} {
		rows, err := resolve("by_domain", map[string]any{"domain": payload})
		require.NoError(t, err, payload)
		require.Empty(t, rows, payload)

		rows, err = resolve("by_domains", map[string]any{"domains": []any{payload}})
		require.NoError(t, err, payload)
		require.Empty(t, rows, payload)
	}

	// A string printed as is fails the call, unless an admin turned the checks off for the project
	_, err := resolve("by_domain_raw", map[string]any{"domain": "a.com"})
	require.ErrorContains(t, err, "must be a number")
	inst, err := rt.Instance(t.Context(), instanceID)
	require.NoError(t, err)
	unchecked := *inst
	unchecked.Annotations = map[string]string{runtime.UncheckedTemplateArgsAnnotation: "true"}
	require.NoError(t, rt.EditInstance(t.Context(), &unchecked, false))
	rows, err := resolve("by_domain_raw", map[string]any{"domain": "a.com"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
}
