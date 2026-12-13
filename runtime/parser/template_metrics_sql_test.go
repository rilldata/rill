package parser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMetricsSQLMetricsViews(t *testing.T) {
	viewer := &TemplateData{User: map[string]any{"email": "rep@example.com", "mv": "dynamic_mv"}}

	tests := []struct {
		name     string
		tmpl     string
		data     *TemplateData
		want     []string
		complete bool
	}{
		{
			name:     "static text",
			tmpl:     "## Revenue {{ .user.email }}",
			complete: true,
		},
		{
			name:     "metrics_sql and metrics_sql_rows",
			tmpl:     `Total {{ metrics_sql "SELECT total FROM a" }} {{ range metrics_sql_rows "SELECT rep, total FROM b LIMIT 5" }}{{ .rep }}{{ end }}`,
			want:     []string{"a", "b"},
			complete: true,
		},
		{
			name:     "branches and loops that may not run",
			tmpl:     `{{ $rows := metrics_sql_rows "SELECT rep FROM a" }}{{ range $rows }}{{ metrics_sql "SELECT total FROM b" }}{{ end }}{{ if .user.admin }}{{ metrics_sql "SELECT total FROM c" }}{{ else if .user.lead }}{{ metrics_sql "SELECT total FROM d" }}{{ else }}{{ with metrics_sql "SELECT total FROM e" }}{{ . }}{{ end }}{{ end }}`,
			want:     []string{"a", "b", "c", "d", "e"},
			complete: true,
		},
		{
			name:     "nested call and pipeline",
			tmpl:     `{{ printf "%s!" (metrics_sql "SELECT total FROM a") }} {{ "SELECT total FROM b" | metrics_sql }}`,
			want:     []string{"a", "b"},
			complete: true,
		},
		{
			name:     "defined template",
			tmpl:     `{{ define "total" }}{{ metrics_sql "SELECT total FROM a" }}{{ end }}{{ template "total" }}`,
			want:     []string{"a"},
			complete: true,
		},
		{
			name:     "names as written, without duplicates",
			tmpl:     `{{ metrics_sql "SELECT total FROM a" }} {{ metrics_sql "SELECT deals FROM a" }} {{ metrics_sql "SELECT deals FROM \"A\"" }}`,
			want:     []string{"a", "A"},
			complete: true,
		},
		{
			name:     "templating in the query",
			tmpl:     `{{ metrics_sql "SELECT total FROM a WHERE rep = '{{ .user.email }}'" }}`,
			want:     []string{"a"},
			complete: true,
		},
		{
			name:     "templating in the query resolved for the viewer",
			tmpl:     `{{ metrics_sql "SELECT total FROM a WHERE rep = '{{ .user.email }}'" }}`,
			data:     viewer,
			want:     []string{"a"},
			complete: true,
		},
		{
			// The query prints a user attribute as is, which fails the checks of the values it prints, as it does when the query runs.
			name:     "templating in the query that fails for the viewer",
			tmpl:     `{{ metrics_sql "SELECT total FROM {{ .user.mv }}" }}`,
			data:     viewer,
			complete: false,
		},
		{
			name:     "built query without data",
			tmpl:     `{{ metrics_sql "SELECT total FROM a" }} {{ metrics_sql (printf "SELECT total FROM %s" .user.mv) }}`,
			want:     []string{"a"},
			complete: false,
		},
		{
			name:     "built query with data",
			tmpl:     `{{ metrics_sql "SELECT total FROM a" }} {{ metrics_sql (printf "SELECT total FROM %s" .user.mv) }}`,
			data:     viewer,
			want:     []string{"a", "dynamic_mv"},
			complete: true,
		},
		{
			name:     "query in a variable",
			tmpl:     `{{ $q := "SELECT total FROM b" }}{{ metrics_sql $q }}`,
			data:     viewer,
			want:     []string{"b"},
			complete: true,
		},
		{
			name:     "built query that fails on empty results",
			tmpl:     `{{ (index (metrics_sql_rows (printf "SELECT rep FROM %s" .user.mv)) 0).rep }} {{ metrics_sql "SELECT total FROM a" }}`,
			data:     viewer,
			want:     []string{"a", "dynamic_mv"},
			complete: false,
		},
		{
			name:     "query that doesn't parse",
			tmpl:     `{{ metrics_sql "SELECT total FROM a" }} {{ metrics_sql "SELECT total FROM" }}`,
			want:     []string{"a"},
			complete: false,
		},
		{
			name:     "template that doesn't parse",
			tmpl:     `{{ metrics_sql "SELECT total FROM a" `,
			complete: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, complete := MetricsSQLMetricsViews(tt.tmpl, tt.data)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.complete, complete)
		})
	}
}
