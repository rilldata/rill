package semanticimport

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rilldata/rill/runtime/pkg/ossie"
	"github.com/stretchr/testify/require"
)

// A dependency of the reconcile test registers -update, so the golden flag has its own name.
var update = flag.Bool("update-golden", false, "update golden files")

// goldenCase is an Ossie document imported with some options.
type goldenCase struct {
	name  string
	file  string
	parse ossie.ParseOptions
	opts  OssieOptions
}

// goldenCases lists every vendored semantic model document, imported for DuckDB, and a few documents imported for other engines.
func goldenCases(t *testing.T) []goldenCase {
	var res []goldenCase
	for _, pattern := range []string{
		"../pkg/ossie/testdata/apache-ossie/examples/*.yaml",
		"../pkg/ossie/testdata/apache-ossie/compliance/portability/*/*.ossie.yaml",
		"testdata/ossie-converters/*/*/*/*.yaml",
		"testdata/ossie-converters/*/*/*/*/*.yaml",
		"testdata/ossie-converters/*/*/*/*/*/*.yaml",
		"testdata/ossie/*.yaml",
		"testdata/dbt/*/osi_document.json",
	} {
		files, err := filepath.Glob(pattern)
		require.NoError(t, err)
		for _, f := range files {
			data, err := os.ReadFile(f)
			require.NoError(t, err)
			if strings.Contains(string(data), "\nontology:") || strings.Contains(string(data), "\nconcept_mappings:") {
				continue // Not semantic models; covered by ossie.TestParseUpstreamDocuments
			}
			res = append(res, goldenCase{name: caseName(f), file: f, opts: OssieOptions{Dialect: ossie.DialectDuckDB}})
		}
	}
	res = append(res,
		goldenCase{
			name: "snowflake_0_1_1_for_snowflake",
			file: "testdata/ossie-converters/microsoft/tests/fixtures/snowflake_semantic_view_0_1_1.yaml",
			opts: OssieOptions{Dialect: ossie.DialectSnowflake, Connector: "snowflake"},
		},
		goldenCase{
			name: "databricks_first_for_databricks",
			file: "testdata/ossie-converters/databricks/tests/fixtures/databricks_first.ossie.yaml",
			opts: OssieOptions{Dialect: ossie.DialectDatabricks, Connector: "databricks", Prefix: "dbx_"},
		},
		goldenCase{
			name:  "dbt__shop__osi_document_source_dialect_duckdb",
			file:  "testdata/dbt/shop/osi_document.json",
			parse: ossie.ParseOptions{SourceDialect: ossie.DialectDuckDB},
			opts:  OssieOptions{Dialect: ossie.DialectDuckDB},
		},
	)
	return res
}

func caseName(file string) string {
	file = strings.TrimPrefix(file, "../pkg/ossie/testdata/")
	file = strings.TrimPrefix(file, "testdata/")
	file = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(file, ".json"), ".yaml"), ".ossie")
	for _, s := range []string{"/tests/fixtures/", "/fixtures/", "/compliance/portability/"} {
		file = strings.Replace(file, s, "/", 1)
	}
	file = strings.TrimSuffix(file, "/input")
	file = strings.Replace(file, "interop/contracts/", "contracts/", 1)
	file = strings.Replace(file, "apache-ossie/examples/", "apache-ossie/", 1)
	return strings.NewReplacer("/", "__", "-", "_", ".", "_").Replace(file)
}

// TestGolden imports every document and compares the generated files and the issue report with golden files.
// Run with -update-golden to rewrite them.
func TestGolden(t *testing.T) {
	cases := goldenCases(t)
	var names []string
	for _, tc := range cases {
		names = append(names, tc.name)
		t.Run(tc.name, func(t *testing.T) {
			files, issues := importFile(t, tc.file, &tc.parse, &tc.opts)

			// Generation is deterministic.
			again, againIssues := importFile(t, tc.file, &tc.parse, &tc.opts)
			require.Equal(t, files, again)
			require.Equal(t, issues, againIssues)

			// Project files reach the importer too, so messages must not name CLI flags.
			for _, is := range issues {
				require.NotContains(t, is.Message, " --", is.Path)
			}

			dir := filepath.Join("testdata", "golden", tc.name)
			want := map[string][]byte{"issues.txt": []byte(formatIssues(issues))}
			for _, f := range files {
				want[path.Base(f.Path)] = f.Data
			}
			if *update {
				require.NoError(t, os.RemoveAll(dir))
				require.NoError(t, os.MkdirAll(dir, 0o755))
				for name, data := range want {
					require.NoError(t, os.WriteFile(filepath.Join(dir, name), data, 0o644))
				}
				return
			}
			entries, err := os.ReadDir(dir)
			require.NoError(t, err, "missing golden files; run with -update-golden")
			got := map[string][]byte{}
			for _, e := range entries {
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				require.NoError(t, err)
				got[e.Name()] = data
			}
			require.Equal(t, len(got), len(want), "golden files differ; run with -update-golden")
			for name, data := range want {
				require.Equal(t, string(got[name]), string(data), "%s differs; run with -update-golden", name)
			}
		})
	}

	// No stale golden directories.
	if !*update {
		entries, err := os.ReadDir(filepath.Join("testdata", "golden"))
		require.NoError(t, err)
		for _, e := range entries {
			require.True(t, slices.Contains(names, e.Name()), "stale golden directory %s", e.Name())
		}
	}
}

// importFile imports a document the way the CLI does, with a fixed source path and generator version.
func importFile(t *testing.T, file string, parse *ossie.ParseOptions, opts *OssieOptions) ([]*File, []ossie.Issue) {
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	sum := sha256.Sum256(data)
	o := *opts
	o.Source = "ossie/" + path.Base(file)
	o.SHA256 = hex.EncodeToString(sum[:])
	o.GeneratorVersion = "test"
	// Connectors named by RILL extensions are read as driver names, as the CLI does for connectors the project does not define.
	o.ConnectorDialect = DialectForDriver

	doc := ossie.Parse(data, parse)
	m, issues := FromOssie(doc, &o)
	if m == nil {
		return nil, issues
	}
	files, err := Files(m, "metrics/ossie/"+m.Name, Provenance{Command: OssieCommand, Source: o.Source, SHA256: o.SHA256})
	require.NoError(t, err)
	return files, issues
}

func formatIssues(issues []ossie.Issue) string {
	var b strings.Builder
	for _, i := range issues {
		p := i.Path
		if p == "" {
			p = "(document)"
		}
		fmt.Fprintf(&b, "%s %s %s %s: %s\n", i.Severity, i.Action, i.Code, p, i.Message)
	}
	return b.String()
}
