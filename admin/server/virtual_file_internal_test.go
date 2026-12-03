package server

import (
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	_ "github.com/rilldata/rill/runtime/drivers/file"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

func TestYAMLForPersonalFileOnBehalf(t *testing.T) {
	// The caller tries to take over the file and share it.
	data := `
type: canvas
display_name: Sales
rows: []
annotations:
  admin_owner_user_id: someone-else
  admin_shared: "true"
`

	t.Run("the owner comes from the request and the caller's annotations are dropped", func(t *testing.T) {
		out, err := yamlForPersonalFileOnBehalf("", "the-user", runtime.ResourceKindCanvas, data, nil)
		require.NoError(t, err)

		var doc struct {
			DisplayName string         `yaml:"display_name"`
			Annotations map[string]any `yaml:"annotations"`
		}
		require.NoError(t, yaml.Unmarshal(out, &doc))
		require.Equal(t, "Sales", doc.DisplayName)
		require.Equal(t, "the-user", doc.Annotations["admin_owner_user_id"])
		require.NotContains(t, doc.Annotations, "admin_shared")
		require.Empty(t, personalFileAnnotations(out)["admin_shared"])
	})

	t.Run("keeps the file's sharing state", func(t *testing.T) {
		out, err := yamlForPersonalFileOnBehalf("", "the-user", runtime.ResourceKindCanvas, data, map[string]string{"admin_shared": "true"})
		require.NoError(t, err)
		require.Equal(t, "true", personalFileAnnotations(out)["admin_shared"])
	})

	t.Run("rejects empty or invalid YAML", func(t *testing.T) {
		_, err := yamlForPersonalFileOnBehalf("", "the-user", runtime.ResourceKindCanvas, "", nil)
		require.Error(t, err)
		_, err = yamlForPersonalFileOnBehalf("", "the-user", runtime.ResourceKindCanvas, "rows: [", nil)
		require.Error(t, err)
	})
}

func TestYAMLForPersonalFileOnBehalfParsed(t *testing.T) {
	// Each YAML tries to change the canvas through a key the parser honors besides the annotations.
	cases := map[string]string{
		"prod override shares":           "prod:\n  annotations:\n    admin_shared: \"true\"\n",
		"env override changes the owner": "env:\n  prod:\n    annotations:\n      admin_owner_user_id: someone-else\n",
		"environment_overrides unmanage": "environment_overrides:\n  prod:\n    annotations:\n      admin_managed: \"false\"\n",
		"prod override changes the type": "prod:\n  type: metrics_view\n",
		"name":                           "name: sales\n",
		"namespace":                      "namespace: team\n",
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			final, err := yamlForPersonalFileOnBehalf("", "the-user", runtime.ResourceKindCanvas, "type: canvas\ndisplay_name: Sales\nrows: []\n"+extra, nil)
			require.NoError(t, err)

			// Parse it as the runtime of a project's primary deployment does.
			root := t.TempDir()
			h, err := drivers.Open(t.Context(), "file", "", "default", map[string]any{"dsn": root}, storage.MustNew(root, nil), activity.NewNoopClient(), zap.NewNop())
			require.NoError(t, err)
			repo, ok := h.AsRepoStore("")
			require.True(t, ok)
			require.NoError(t, repo.Put(t.Context(), "rill.yaml", strings.NewReader("")))
			require.NoError(t, repo.Put(t.Context(), virtualFilePathForPersonalFile("sales-abc123"), strings.NewReader(string(final))))
			p, err := parser.Parse(t.Context(), repo, "default", "prod", "duckdb", false)
			require.NoError(t, err)
			require.Empty(t, p.Errors)
			require.Len(t, p.Resources, 1)

			for _, r := range p.Resources {
				require.Equal(t, "sales-abc123", r.Name.Name)
				require.NotNil(t, r.CanvasSpec)
				require.Equal(t, map[string]string{
					"admin_owner_user_id": "the-user",
					"admin_managed":       "true",
					"admin_nonce":         r.CanvasSpec.Annotations["admin_nonce"],
				}, r.CanvasSpec.Annotations)
			}
		})
	}
}
