package ossie

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// upstreamSemanticModels lists the vendored apache/ossie documents that are semantic models.
// The other vendored examples are ontology and mapping documents.
func upstreamSemanticModels(t *testing.T) []string {
	examples := []string{
		"examples/flights.semantic_model.yaml",
		"examples/minimal.json",
		"examples/minimal.yaml",
		"examples/people.semantic_model.yaml",
		"examples/renamed_fields.yaml",
		"examples/sap_business_partner.semantic_model.yaml",
		"examples/tpcds_semantic_model.yaml",
	}
	portability, err := filepath.Glob("testdata/apache-ossie/compliance/portability/*/*.ossie.yaml")
	require.NoError(t, err)
	require.Len(t, portability, 16)

	var res []string
	for _, e := range examples {
		res = append(res, filepath.Join("testdata/apache-ossie", e))
	}
	return append(res, portability...)
}

func TestValidateUpstreamDocuments(t *testing.T) {
	for _, path := range upstreamSemanticModels(t) {
		t.Run(strings.TrimPrefix(path, "testdata/apache-ossie/"), func(t *testing.T) {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			var generic any
			require.NoError(t, yaml.Unmarshal(data, &generic)) // YAML is a superset of JSON

			issues, err := Validate(generic)
			require.NoError(t, err)
			require.Empty(t, issues)

			// The typed model decodes the document and encodes it back without losing or renaming anything.
			var m Model
			require.NoError(t, yaml.Unmarshal(data, &m))
			require.Equal(t, SpecVersion, m.Version)
			require.JSONEq(t, mustJSON(t, generic), mustJSON(t, m))

			issues, err = Validate(&m)
			require.NoError(t, err)
			require.Empty(t, issues)

			// The same holds when decoding from JSON and encoding to YAML.
			var fromJSON Model
			require.NoError(t, json.Unmarshal([]byte(mustJSON(t, generic)), &fromJSON))
			out, err := yaml.Marshal(&fromJSON)
			require.NoError(t, err)
			var roundTripped any
			require.NoError(t, yaml.Unmarshal(out, &roundTripped))
			require.JSONEq(t, mustJSON(t, generic), mustJSON(t, roundTripped))
		})
	}
}

func TestValidateInvalidDocuments(t *testing.T) {
	tests := []struct {
		name    string
		doc     string
		path    string
		message string
		// v011 validates against the 0.1.1 schema, as Write does for 0.1.1 documents.
		v011 bool
	}{
		{
			name:    "missing version",
			doc:     `{name: m, datasets: [{name: orders, source: orders}]}`,
			path:    "",
			message: "missing properties: 'version'",
		},
		{
			name:    "wrong version",
			doc:     `{version: "0.1.1", name: m, datasets: [{name: orders, source: orders}]}`,
			path:    "version",
			message: "value must be",
		},
		{
			name:    "unknown dataset property",
			doc:     `{version: 0.3.0.dev0, name: m, datasets: [{name: orders, source: orders, table: orders}]}`,
			path:    "datasets[orders]",
			message: "additionalProperties 'table' not allowed",
		},
		{
			name:    "bad data type",
			doc:     `{version: 0.3.0.dev0, name: m, datasets: [{name: orders, source: orders, fields: [{name: id, expression: {sql: id}, datatype: Number}]}]}`,
			path:    "datasets[orders].fields[id].datatype",
			message: "value must be one of",
		},
		{
			name:    "empty expression",
			doc:     `{version: 0.3.0.dev0, name: m, datasets: [{name: orders, source: orders}], metrics: [{name: n, expression: {}}]}`,
			path:    "metrics[n].expression",
			message: "missing properties: 'sql'",
		},
		{
			name:    "unnamed array element",
			doc:     `{version: 0.3.0.dev0, name: m, datasets: [{name: orders, source: orders, primary_key: [id, id]}]}`,
			path:    "datasets[orders].primary_key",
			message: "items at index 0 and 1 are equal",
		},
		{
			name:    "0.1.1 dataset without source",
			doc:     `{version: "0.1.1", semantic_model: [{name: m, datasets: [{name: orders}]}]}`,
			path:    "semantic_model[m].datasets[orders]",
			message: "missing properties: 'source'",
			v011:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var generic any
			require.NoError(t, yaml.Unmarshal([]byte(tt.doc), &generic))
			var issues []Issue
			var err error
			if tt.v011 {
				s, serr := v011Schema()
				require.NoError(t, serr)
				issues, err = validateAgainst(s, generic)
			} else {
				issues, err = Validate(generic)
			}
			require.NoError(t, err)
			require.NotEmpty(t, issues)

			var found bool
			for _, i := range issues {
				require.Equal(t, CodeSchemaViolation, i.Code)
				require.Equal(t, SeverityError, i.Severity)
				require.Equal(t, ActionRefused, i.Action)
				if i.Path == tt.path && strings.Contains(i.Message, tt.message) {
					found = true
				}
			}
			require.True(t, found, "no issue at %q containing %q in %+v", tt.path, tt.message, issues)
		})
	}
}

func TestAIContextForms(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want AIContext
	}{
		{
			name: "string",
			yaml: `Use for revenue questions`,
			want: AIContext{Text: "Use for revenue questions"},
		},
		{
			name: "object",
			yaml: `{instructions: Prefer net revenue, synonyms: [sales, turnover], examples: ["Revenue by month?"], owner: finance}`,
			want: AIContext{
				Instructions: "Prefer net revenue",
				Synonyms:     []string{"sales", "turnover"},
				Examples:     []string{"Revenue by month?"},
				Extra:        map[string]any{"owner": "finance"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fromYAML AIContext
			require.NoError(t, yaml.Unmarshal([]byte(tt.yaml), &fromYAML))
			require.Equal(t, tt.want, fromYAML)

			var original any
			require.NoError(t, yaml.Unmarshal([]byte(tt.yaml), &original))

			out, err := yaml.Marshal(fromYAML)
			require.NoError(t, err)
			var fromOut any
			require.NoError(t, yaml.Unmarshal(out, &fromOut))
			require.Equal(t, original, fromOut)

			var fromJSON AIContext
			require.NoError(t, json.Unmarshal([]byte(mustJSON(t, original)), &fromJSON))
			require.Equal(t, tt.want, fromJSON)
			require.JSONEq(t, mustJSON(t, original), mustJSON(t, fromJSON))
		})
	}

	// The object form writes the spec's properties first.
	out, err := yaml.Marshal(AIContext{Instructions: "i", Synonyms: []string{"s"}, Extra: map[string]any{"a": 1}})
	require.NoError(t, err)
	require.Equal(t, "instructions: i\nsynonyms:\n    - s\na: 1\n", string(out))
}

func TestIsTimeDimension(t *testing.T) {
	yes, no := true, false
	tests := []struct {
		field Field
		want  bool
	}{
		{Field{DataType: DataTypeDate}, false},
		{Field{Dimension: &Dimension{}, DataType: DataTypeDateTimeTz}, true},
		{Field{Dimension: &Dimension{}, DataType: DataTypeInteger}, false},
		{Field{Dimension: &Dimension{IsTime: &yes}, DataType: DataTypeInteger}, true},
		{Field{Dimension: &Dimension{IsTime: &no}, DataType: DataTypeDateTime}, false},
	}
	for _, tt := range tests {
		require.Equal(t, tt.want, tt.field.IsTimeDimension(), "%+v", tt.field)
	}
}

func mustJSON(t *testing.T, v any) string {
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return string(data)
}
