package parser

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestJSONSchemaForRillYAML(t *testing.T) {
	schema, err := JSONSchemaForRillYAML()
	require.NoError(t, err)
	require.NotNil(t, schema)
	require.Equal(t, "Project YAML", schema.Title)
	require.NotEmpty(t, schema.AllOf, "schema should have properties")
}

func TestJSONSchemaForResourceType(t *testing.T) {
	tests := []struct {
		name         string
		resourceType ResourceKind
		wantTitle    string
		wantAllOf    bool
		wantErr      bool
	}{
		{
			name:         "model schema",
			resourceType: ResourceKindModel,
			wantTitle:    "Models YAML",
			wantAllOf:    true,
		},
		{
			name:         "metrics view schema",
			resourceType: ResourceKindMetricsView,
			wantTitle:    "Metrics View YAML",
			wantAllOf:    true,
		},
		{
			name:         "connector schema",
			resourceType: ResourceKindConnector,
			wantTitle:    "Connector YAML",
			wantAllOf:    true,
		},
		{
			name:         "explore schema",
			resourceType: ResourceKindExplore,
			wantTitle:    "Explore Dashboard YAML",
			wantAllOf:    true,
		},
		{
			name:         "canvas schema",
			resourceType: ResourceKindCanvas,
			wantTitle:    "Canvas Dashboard YAML",
			wantAllOf:    true,
		},
		{
			name:         "alert schema",
			resourceType: ResourceKindAlert,
			wantTitle:    "Alert YAML",
			wantAllOf:    true,
		},
		{
			name:         "theme schema",
			resourceType: ResourceKindTheme,
			wantTitle:    "Theme YAML",
			wantAllOf:    true,
		},
		{
			name:         "api schema",
			resourceType: ResourceKindAPI,
			wantTitle:    "API YAML",
			wantAllOf:    true,
		},
		{
			name:         "component schema",
			resourceType: ResourceKindComponent,
			wantTitle:    "Component YAML",
			wantAllOf:    true,
		},
		{
			name:         "unsupported resource type",
			resourceType: ResourceKindMigration,
			wantErr:      true,
		},
		{
			name:         "unspecified resource type",
			resourceType: ResourceKindUnspecified,
			wantErr:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schema, err := JSONSchemaForResourceType(tt.resourceType)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, schema)
			require.Equal(t, tt.wantTitle, schema.Title)

			if tt.wantAllOf {
				require.NotEmpty(t, schema.AllOf, "schema should have allOf")
			}
		})
	}
}

func TestNotifySchemaAcceptsWebhook(t *testing.T) {
	_, err := JSONSchemaForResourceType(ResourceKindAlert)
	require.NoError(t, err)
	notify := parsedResourceYAMLSchema.Definitions["notify_properties"]
	require.NotNil(t, notify)
	resolved, err := notify.Resolve(nil)
	require.NoError(t, err)

	require.NoError(t, resolved.Validate(map[string]any{
		"webhook": map[string]any{"urls": []any{"https://hooks.example.com/rill"}},
	}))
	require.NoError(t, resolved.Validate(map[string]any{
		"webhook": map[string]any{"urls": []any{"https://hooks.example.com/rill"}, "connector": "ops_webhook"},
	}))
	require.Error(t, resolved.Validate(map[string]any{"webhook": map[string]any{}}))

	connector, err := JSONSchemaForResourceType(ResourceKindConnector)
	require.NoError(t, err)
	found := false
	for _, s := range connector.AllOf {
		for _, c := range s.OneOf {
			if c.Title == "Webhook" {
				found = true
			}
		}
	}
	require.True(t, found, "connector schema should document the webhook driver")
}

// TestSchemaExamples checks that the examples in the schema, which are published in the docs, parse as resources of their kind.
func TestSchemaExamples(t *testing.T) {
	tests := []struct {
		kind ResourceKind
		dir  string
	}{
		{kind: ResourceKindTheme, dir: "themes"},
		{kind: ResourceKindAlert, dir: "alerts"},
	}
	for _, tt := range tests {
		t.Run(tt.dir, func(t *testing.T) {
			schema, err := JSONSchemaForResourceType(tt.kind)
			require.NoError(t, err)
			require.NotEmpty(t, schema.Examples)

			files := map[string]string{"rill.yaml": ""}
			for i, example := range schema.Examples {
				data, err := yaml.Marshal(example)
				require.NoError(t, err)
				files[fmt.Sprintf("%s/example_%d.yaml", tt.dir, i)] = string(data)
			}

			p, err := Parse(context.Background(), makeRepo(t, files), "", "", "duckdb", true)
			require.NoError(t, err)
			require.Empty(t, p.Errors)
			require.Len(t, p.Resources, len(schema.Examples))
		})
	}
}
