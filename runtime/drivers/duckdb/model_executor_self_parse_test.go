package duckdb

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseRefFromSQL(t *testing.T) {
	cases := []struct {
		path string
		typ  string // "" if parseRefFromSQL returns false
	}{
		{path: "data/a.csv", typ: "local_file"},
		{path: "/abs/a.csv", typ: "local_file"},
		// DuckDB reads these as local files, although url.Parse rejects them or reads them as URLs.
		{path: "data/50%.csv", typ: "local_file"},
		{path: "//abs/a.csv", typ: "local_file"},
		{path: "file:///abs/a.csv", typ: "local_file"},
		{path: "file:///abs/50%.csv", typ: "local_file"},
		// Remote paths stay remote, also when url.Parse rejects them.
		{path: "s3://bucket/a.parquet", typ: "s3"},
		{path: "gs://bucket/a.parquet", typ: "gcs"},
		{path: "https://example.com/a.csv", typ: "https"},
		{path: "s3://bucket/sales_50%.parquet"},
		{path: "hf://datasets/a.parquet"},
	}
	for _, tc := range cases {
		typ, _, _, ok := parseRefFromSQL(fmt.Sprintf("SELECT * FROM read_parquet('%s')", tc.path))
		if tc.typ == "" {
			require.False(t, ok, "path %q classified as %q", tc.path, typ)
			continue
		}
		require.True(t, ok, "path %q", tc.path)
		require.Equal(t, tc.typ, typ, "path %q", tc.path)
	}
}
