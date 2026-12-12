package parser

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseConnectorNames(t *testing.T) {
	tests := []struct {
		name     string
		files    map[string]string
		wantName string
		wantErr  string
	}{
		{
			name:     "name from file stem",
			files:    map[string]string{"connectors/my-clickhouse.yaml": "type: connector\ndriver: clickhouse\n"},
			wantName: "my-clickhouse",
		},
		{
			name:     "name with dots and spaces",
			files:    map[string]string{"connectors/c.yaml": "type: connector\nname: my conn.v2\ndriver: clickhouse\n"},
			wantName: "my conn.v2",
		},
		{
			name:     "namespaced name",
			files:    map[string]string{"connectors/c.yaml": "type: connector\nnamespace: ns\ndriver: clickhouse\n"},
			wantName: "ns:c",
		},
		{
			name:    "reserved name from file stem",
			files:   map[string]string{"connectors/admin.yaml": "type: connector\ndriver: file\ndsn: /\n"},
			wantErr: `connector name "admin" is reserved`,
		},
		{
			name:    "reserved name from YAML",
			files:   map[string]string{"connectors/c.yaml": "type: connector\nname: repo\ndriver: file\ndsn: /\n"},
			wantErr: `connector name "repo" is reserved`,
		},
		{
			name:    "reserved catalog name",
			files:   map[string]string{"connectors/catalog.yaml": "type: connector\ndriver: duckdb\n"},
			wantErr: `connector name "catalog" is reserved`,
		},
		{
			name:    "reserved metastore name",
			files:   map[string]string{"connectors/metastore.yaml": "type: connector\ndriver: sqlite\n"},
			wantErr: `connector name "metastore" is reserved`,
		},
		{
			name:    "parent directory",
			files:   map[string]string{"connectors/c.yaml": "type: connector\nname: ..\ndriver: duckdb\n"},
			wantErr: `invalid connector name ".."`,
		},
		{
			name:    "current directory",
			files:   map[string]string{"connectors/c.yaml": "type: connector\nname: .\ndriver: duckdb\n"},
			wantErr: `invalid connector name "."`,
		},
		{
			name:    "path with slash",
			files:   map[string]string{"connectors/c.yaml": "type: connector\nname: ../other/duckdb\ndriver: duckdb\n"},
			wantErr: `invalid connector name "../other/duckdb"`,
		},
		{
			name:    "path with backslash",
			files:   map[string]string{"connectors/c.yaml": "type: connector\nname: a\\b\ndriver: duckdb\n"},
			wantErr: `invalid connector name "a\\b"`,
		},
		{
			name:    "namespace with slash",
			files:   map[string]string{"connectors/c.yaml": "type: connector\nnamespace: ../x\ndriver: duckdb\n"},
			wantErr: `invalid connector name "../x:c"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"rill.yaml": ""}
			for k, v := range tt.files {
				files[k] = v
			}
			p, err := Parse(t.Context(), makeRepo(t, files), "", "", "duckdb", true)
			require.NoError(t, err)

			var connectors []string
			for _, r := range p.Resources {
				if r.ConnectorSpec != nil {
					connectors = append(connectors, r.Name.Name)
				}
			}

			if tt.wantErr == "" {
				require.Empty(t, p.Errors)
				require.Equal(t, []string{tt.wantName}, connectors)
				return
			}
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, tt.wantErr)
			require.Empty(t, connectors)
		})
	}
}

func TestParseRillYAMLConnectorNames(t *testing.T) {
	tests := []struct {
		name    string
		rill    string
		wantErr string
	}{
		{
			name: "valid name",
			rill: "connectors:\n- name: my-s3\n  type: s3\n",
		},
		{
			name:    "reserved name",
			rill:    "connectors:\n- name: admin\n  type: file\n",
			wantErr: `connector name "admin" is reserved`,
		},
		{
			name:    "parent directory",
			rill:    "connectors:\n- name: ..\n  type: duckdb\n",
			wantErr: `invalid connector name ".."`,
		},
		{
			name:    "path with slash",
			rill:    "connectors:\n- name: ../x\n  type: duckdb\n",
			wantErr: `invalid connector name "../x"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse(t.Context(), makeRepo(t, map[string]string{"rill.yaml": tt.rill}), "", "", "duckdb", true)
			if tt.wantErr == "" {
				require.NoError(t, err)
				require.Empty(t, p.Errors)
				return
			}
			if err != nil {
				require.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.Len(t, p.Errors, 1)
			require.Contains(t, p.Errors[0].Message, tt.wantErr)
		})
	}
}
