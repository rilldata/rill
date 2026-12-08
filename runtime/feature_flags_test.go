package runtime

import (
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/stretchr/testify/require"
)

func Test_ResolveFeatureFlags(t *testing.T) {
	featureFlagTemplates := map[string]string{
		"dimension_search": `{{if eq (.user.domain) "rilldata.com"}}true{{end}}`,
		"alerts":           `'{{.user.domain}}' = 'rilldata.com'`,
		"reports":          `'{{.user.domain}}' in ['rilldata.com', 'gmail.com']`,
		"chat":             `{{not .user.embed}}`,
		"dashboard_chat":   `{{.user.embed}}`,
	}

	tests := []struct {
		name         string
		userAttrs    map[string]any
		featureFlags map[string]bool
	}{
		{
			name: "rilldata user",
			userAttrs: map[string]any{
				"domain": "rilldata.com",
			},
			featureFlags: map[string]bool{
				"exports":                         true,
				"cloudDataViewer":                 false,
				"dimensionSearch":                 true,
				"twoTieredNavigation":             false,
				"rillTime":                        true,
				"publicUrl":                       true,
				"exportHeader":                    false,
				"alerts":                          true,
				"reports":                         true,
				"chat":                            true,
				"chatMemory":                      true,
				"chatModelPicker":                 true,
				"dashboardChat":                   false,
				"developerChat":                   true,
				"chatCharts":                      true,
				"mcpCharts":                       true,
				"deploy":                          true,
				"developerAgent":                  true,
				"stickyDashboardState":            false,
				"cloudEditing":                    false,
				"canvasControls":                  false,
				"customCharts":                    false,
				"customComponents":                false,
				"personalCanvases":                false,
				"embeddedBookmarks":               false,
				"canvasExcelExport":               false,
				"disablePersistentDashboardState": false,
			},
		},
		{
			name: "gmail user",
			userAttrs: map[string]any{
				"domain": "gmail.com",
			},
			featureFlags: map[string]bool{
				"exports":                         true,
				"cloudDataViewer":                 false,
				"dimensionSearch":                 false,
				"twoTieredNavigation":             false,
				"rillTime":                        true,
				"publicUrl":                       true,
				"exportHeader":                    false,
				"alerts":                          false,
				"reports":                         true,
				"chat":                            true,
				"chatMemory":                      true,
				"chatModelPicker":                 true,
				"dashboardChat":                   false,
				"developerChat":                   true,
				"chatCharts":                      true,
				"mcpCharts":                       true,
				"deploy":                          true,
				"developerAgent":                  true,
				"stickyDashboardState":            false,
				"cloudEditing":                    false,
				"canvasControls":                  false,
				"customCharts":                    false,
				"customComponents":                false,
				"personalCanvases":                false,
				"embeddedBookmarks":               false,
				"canvasExcelExport":               false,
				"disablePersistentDashboardState": false,
			},
		},
		{
			name: "yahoo user",
			userAttrs: map[string]any{
				"domain": "yahoo.com",
			},
			featureFlags: map[string]bool{
				"exports":                         true,
				"cloudDataViewer":                 false,
				"dimensionSearch":                 false,
				"twoTieredNavigation":             false,
				"rillTime":                        true,
				"publicUrl":                       true,
				"exportHeader":                    false,
				"alerts":                          false,
				"reports":                         false,
				"chat":                            true,
				"chatMemory":                      true,
				"chatModelPicker":                 true,
				"dashboardChat":                   false,
				"developerChat":                   true,
				"chatCharts":                      true,
				"mcpCharts":                       true,
				"deploy":                          true,
				"developerAgent":                  true,
				"stickyDashboardState":            false,
				"cloudEditing":                    false,
				"canvasControls":                  false,
				"customCharts":                    false,
				"customComponents":                false,
				"personalCanvases":                false,
				"embeddedBookmarks":               false,
				"canvasExcelExport":               false,
				"disablePersistentDashboardState": false,
			},
		},
		{
			name: "embedded user",
			userAttrs: map[string]any{
				"embed": true,
			},
			featureFlags: map[string]bool{
				"exports":                         true,
				"cloudDataViewer":                 false,
				"dimensionSearch":                 false,
				"twoTieredNavigation":             false,
				"rillTime":                        true,
				"publicUrl":                       true,
				"exportHeader":                    false,
				"alerts":                          false,
				"reports":                         false,
				"chat":                            false,
				"chatMemory":                      false, // forced false because chat is false
				"chatModelPicker":                 false, // hidden in embeds
				"dashboardChat":                   false, // forced false because chat is false
				"developerChat":                   true,
				"chatCharts":                      true,
				"mcpCharts":                       true,
				"deploy":                          true,
				"developerAgent":                  true,
				"stickyDashboardState":            false,
				"cloudEditing":                    false,
				"canvasControls":                  false,
				"customCharts":                    false,
				"customComponents":                false,
				"personalCanvases":                false,
				"embeddedBookmarks":               false,
				"canvasExcelExport":               false,
				"disablePersistentDashboardState": false,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			featureFlags, err := ResolveFeatureFlags(
				&drivers.Instance{
					FeatureFlags: featureFlagTemplates,
				},
				test.userAttrs,
				true,
			)
			require.NoError(t, err)
			require.Equal(t, test.featureFlags, featureFlags)
		})
	}
}

func Test_ResolveFeatureFlags_PublicURL(t *testing.T) {
	tests := []struct {
		name         string
		featureFlags map[string]string
		userAttrs    map[string]any
		expected     bool
	}{
		{name: "default", expected: true},
		{name: "turned off", featureFlags: map[string]string{"public_url": "false"}, expected: false},
		{name: "templated", featureFlags: map[string]string{"public_url": "{{ .user.admin }}"}, userAttrs: map[string]any{"admin": false}, expected: false},
		{name: "legacy hide_public_url", featureFlags: map[string]string{"hide_public_url": "true"}, expected: false},
		{name: "legacy hide_public_url wins", featureFlags: map[string]string{"public_url": "true", "hide_public_url": "true"}, expected: false},
		{name: "legacy hide_public_url false", featureFlags: map[string]string{"hide_public_url": "false"}, expected: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, camelCase := range []bool{false, true} {
				featureFlags, err := ResolveFeatureFlags(&drivers.Instance{FeatureFlags: test.featureFlags}, test.userAttrs, camelCase)
				require.NoError(t, err)

				key := "public_url"
				if camelCase {
					key = "publicUrl"
				}
				require.Equal(t, test.expected, featureFlags[key])
			}
		})
	}
}

func Test_ResolveFeatureFlags_CloudEditingDisabledAnnotation(t *testing.T) {
	tests := []struct {
		name            string
		annotationValue string
		expected        bool
	}{
		{name: "annotation absent", expected: true},
		{name: "annotation false", annotationValue: "false", expected: true},
		{name: "annotation true", annotationValue: "true", expected: false},
		{name: "annotation true case insensitive", annotationValue: "TRUE", expected: false},
		{name: "annotation invalid", annotationValue: "invalid", expected: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			annotations := map[string]string{}
			if test.annotationValue != "" {
				annotations[CloudEditingDisabledAnnotation] = test.annotationValue
			}

			for _, camelCase := range []bool{false, true} {
				featureFlags, err := ResolveFeatureFlags(&drivers.Instance{
					FeatureFlags: map[string]string{"cloud_editing": "true"},
					Annotations:  annotations,
				}, nil, camelCase)
				require.NoError(t, err)

				key := "cloud_editing"
				if camelCase {
					key = "cloudEditing"
				}
				require.Equal(t, test.expected, featureFlags[key])
			}
		})
	}
}
