package project

import (
	"testing"

	"github.com/rilldata/rill/runtime/parser"
	"github.com/stretchr/testify/require"
)

// The row count query is sent to the sql resolver, which resolves templating in it.
// A table's name comes from the database, so it must reach the database as it is instead of being evaluated as template code.
func TestEscapeTemplateDelimiters(t *testing.T) {
	names := []string{
		`orders`,
		`my "table"`,
		`{{ repeat 2000000000 "x" }}`,
		`{{ .env.secret }}`,
		`{{{{ env "secret" }}}}`,
		`a }} b {{ c`,
		`{{/* comment */}}`,
		`{{ "{{" }}`,
	}
	for _, name := range names {
		query := "SELECT COUNT(*) FROM " + escapeTemplateDelimiters(escapeIdentifier(name))

		require.False(t, parser.TemplateReferencesVariables(query), name)
		resolved, err := parser.ResolveTemplate(query, parser.TemplateData{Variables: map[string]string{"secret": "hunter2"}}, true)
		require.NoError(t, err, name)
		require.Equal(t, "SELECT COUNT(*) FROM "+escapeIdentifier(name), resolved, name)
	}
}
