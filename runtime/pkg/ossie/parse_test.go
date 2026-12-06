package ossie

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseUpstreamDocuments(t *testing.T) {
	for _, path := range upstreamSemanticModels(t) {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		doc := Parse(data, nil)
		require.NotNil(t, doc.Model, path)
		require.Empty(t, doc.Issues, path)
		require.Equal(t, SpecVersion, doc.DeclaredVersion)
	}

	// Ontology and mapping documents are refused with a specific code.
	for _, name := range []string{"flights.yaml", "flights.ontology.yaml", "flights.mapping.yaml", "foaf_owl_import.yaml", "people.mapping.yaml", "people.ontology.yaml", "sap_business_partner.mapping.yaml", "sap_business_partner.ontology.yaml"} {
		data, err := os.ReadFile(filepath.Join("testdata/apache-ossie/examples", name))
		require.NoError(t, err)
		doc := Parse(data, nil)
		require.Nil(t, doc.Model, name)
		require.Len(t, doc.Issues, 1, name)
		require.Equal(t, CodeNotSemanticModel, doc.Issues[0].Code, name)
	}
}

func TestParseVersions(t *testing.T) {
	// The same model in the shapes of 0.1.1, early 0.2.0.dev0 and 0.3.0.dev0 normalizes to the same Model.
	v01 := `
version: "0.1.1"
dialects: [ANSI_SQL, SNOWFLAKE]
vendors: [SNOWFLAKE]
semantic_model:
  - name: sales
    datasets:
      - name: orders
        source: db.public.orders
        fields:
          - name: amount
            expression:
              dialects:
                - dialect: ANSI_SQL
                  expression: amount
        custom_extensions:
          - vendor_name: SNOWFLAKE
            data: '{"warehouse": "wh"}'
    metrics:
      - name: revenue
        expression:
          dialects:
            - dialect: ANSI_SQL
              expression: SUM(orders.amount)
`
	v02 := `
version: "0.2.0.dev0"
semantic_model:
  - name: sales
    datasets:
      - name: orders
        source: db.public.orders
        fields:
          - name: amount
            expression:
              dialects:
                - dialect: ANSI_SQL
                  expression: amount
        custom_extensions:
          - vendor: SNOWFLAKE
            content: '{"warehouse": "wh"}'
    metrics:
      - name: revenue
        expression:
          dialects:
            - dialect: ANSI_SQL
              expression: SUM(orders.amount)
`
	v03 := `
version: "0.3.0.dev0"
name: sales
datasets:
  - name: orders
    source: db.public.orders
    fields:
      - name: amount
        expression:
          nonportable_dialects:
            - dialect: ANSI_SQL
              expression: amount
    nonportable_extensions:
      - vendor_name: SNOWFLAKE
        data: {warehouse: wh}
metrics:
  - name: revenue
    expression:
      nonportable_dialects:
        - dialect: ANSI_SQL
          expression: SUM(orders.amount)
`
	want := Parse([]byte(v03), nil)
	require.Empty(t, want.Issues)
	require.NotNil(t, want.Model)

	for _, tt := range []struct {
		version string
		doc     string
	}{{"0.1.1", v01}, {"0.2.0.dev0", v02}} {
		got := Parse([]byte(tt.doc), nil)
		require.Equal(t, want.Model, got.Model, tt.version)
		require.Equal(t, tt.version, got.DeclaredVersion)
		require.Len(t, got.Issues, 1, "%+v", got.Issues)
		require.Equal(t, CodeVersionConverted, got.Issues[0].Code)
		require.Equal(t, SeverityInfo, got.Issues[0].Severity)
	}

	// A model in the wrapper's position is selected by name; the others are reported.
	twoModels := strings.Replace(v01, "semantic_model:\n", "semantic_model:\n  - name: other\n    datasets: [{name: x, source: x}]\n", 1)
	doc := Parse([]byte(twoModels), nil)
	require.Nil(t, doc.Model)
	require.Equal(t, CodeModelNotSelected, doc.Issues[0].Code)
	require.Contains(t, doc.Issues[0].Message, "other, sales")
	require.NotContains(t, doc.Issues[0].Message, "--", "messages must not name CLI flags: project files reach the importer too")
	doc = Parse([]byte(twoModels), &ParseOptions{Model: "sales"})
	require.Equal(t, want.Model, doc.Model)
	require.Equal(t, CodeModelSkipped, doc.Issues[0].Code)
	require.Equal(t, "semantic_model[other]", doc.Issues[0].Path)

	// Unsupported versions and missing versions are refused.
	for _, v := range []string{"0.4.0", "2.0", ""} {
		doc := Parse([]byte(strings.Replace(v03, `version: "0.3.0.dev0"`, "version: "+v, 1)), nil)
		require.Nil(t, doc.Model, v)
		require.Equal(t, CodeVersionUnsupported, doc.Issues[0].Code, v)
	}
	// The pre-release label 1.0 is read as 0.1.1, even unquoted.
	doc = Parse([]byte(strings.Replace(v01, `version: "0.1.1"`, "version: 1.0", 1)), nil)
	require.Equal(t, want.Model, doc.Model)
	require.Equal(t, "1.0", doc.DeclaredVersion)
}

func TestParseRefusals(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		code Code
	}{
		{"not yaml", "version: [", CodeDocumentUnreadable},
		{"not an object", "- a\n- b", CodeDocumentUnreadable},
		{"duplicate keys", `{"version": "0.3.0.dev0", "name": "a", "name": "b", "datasets": []}`, CodeDocumentUnreadable},
		{"wrong shape", `{version: 0.3.0.dev0, name: m, datasets: {orders: x}}`, CodeSchemaViolation},
		{"wrong expression shape", `{version: 0.3.0.dev0, name: m, datasets: [{name: d, source: d, fields: [{name: f, expression: x}]}]}`, CodeSchemaViolation},
		{"long name", `{version: 0.3.0.dev0, name: ` + strings.Repeat("n", 300) + `, datasets: [{name: d, source: d}]}`, CodeLimitExceeded},
		{"model not found", `{version: 0.3.0.dev0, name: m, datasets: [{name: d, source: d}]}`, CodeModelNotSelected},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := &ParseOptions{}
			if tt.code == CodeModelNotSelected {
				opts.Model = "other"
			}
			doc := Parse([]byte(tt.doc), opts)
			require.Nil(t, doc.Model)
			require.NotEmpty(t, doc.Issues)
			require.Equal(t, tt.code, doc.Issues[len(doc.Issues)-1].Code, "%+v", doc.Issues)
			if tt.code == CodeSchemaViolation {
				// The schema violations explain a document of the wrong shape; no decoder error repeats them.
				for _, is := range doc.Issues {
					require.NotEqual(t, CodeDocumentUnreadable, is.Code, is.Message)
				}
			}
		})
	}

	// Schema violations are reported, but the model is still read.
	doc := Parse([]byte(`{version: 0.3.0.dev0, name: m, datasets: [{name: d, source: d, table: d}]}`), nil)
	require.NotNil(t, doc.Model)
	require.Len(t, doc.Issues, 1)
	require.Equal(t, CodeSchemaViolation, doc.Issues[0].Code)
	require.Equal(t, "datasets[d]", doc.Issues[0].Path)

	// Extension data that is not a JSON object is dropped and reported.
	doc = Parse([]byte(`
version: 0.1.1
semantic_model:
  - name: m
    datasets: [{name: d, source: d, custom_extensions: [{vendor_name: X, data: "not json"}]}]
`), nil)
	require.NotNil(t, doc.Model)
	require.Empty(t, doc.Model.Datasets[0].NonportableExtensions)
	require.Equal(t, CodeExtensionUnreadable, doc.Issues[0].Code)
	require.Equal(t, ActionLost, doc.Issues[0].Action)
}

func TestParseDBT(t *testing.T) {
	// The shape of dbt-core's own export: 0.1.1, a model named semantic_model, every expression labelled ANSI_SQL.
	native := `
version: 0.1.1
semantic_model:
  - name: semantic_model
    datasets:
      - name: orders
        source: analytics.public.orders
        primary_key: [order_id]
        fields:
          - {name: order_id, expression: {dialects: [{dialect: ANSI_SQL, expression: order_id}]}}
          - {name: customer, expression: {dialects: [{dialect: ANSI_SQL, expression: customer_id}]}}
      - name: payments
        source: analytics.public.payments
        fields:
          - {name: customer, expression: {dialects: [{dialect: ANSI_SQL, expression: customer_id}]}}
    relationships:
      - {name: orders__payments__customer, from: orders, to: payments, from_columns: [customer], to_columns: [customer]}
    metrics:
      - name: average_amount
        expression:
          dialects: [{dialect: ANSI_SQL, expression: (SUM(orders.amount)) / (COUNT(orders.order_id))}]
      - name: safe_average
        expression:
          dialects: [{dialect: ANSI_SQL, expression: "SUM(orders.amount) / NULLIF(COUNT(orders.order_id), 0)"}]
`
	doc := Parse([]byte(native), nil)
	require.NotNil(t, doc.Model)
	require.Equal(t, ProducerDBT, doc.Producer)
	codes := map[Code][]string{}
	for _, i := range doc.Issues {
		codes[i.Code] = append(codes[i.Code], i.Path)
	}
	require.Equal(t, map[Code][]string{
		CodeVersionConverted:       {""},
		CodeProducerDetected:       {""},
		CodeDialectLabelUnreliable: {""},
		CodeFanoutRelationship:     {"relationships[orders__payments__customer]"},
		CodeUnguardedDivision:      {"metrics[average_amount]"},
	}, codes)

	// Naming the source dialect relabels the expressions and silences the label warning; the document is still dbt's.
	doc = Parse([]byte(native), &ParseOptions{SourceDialect: DialectSnowflake})
	require.Equal(t, DialectSnowflake, doc.Model.Datasets[0].Fields[0].Expression.NonportableDialects[0].Dialect)
	require.Equal(t, ProducerDBT, doc.Producer)
	for _, i := range doc.Issues {
		require.NotEqual(t, CodeDialectLabelUnreliable, i.Code)
	}

	// The dbt converter is recognized by its DBT extensions; only the label check applies to it.
	converter := `
version: 0.3.0.dev0
name: jaffle
datasets:
  - name: orders
    source: orders
    nonportable_extensions: [{vendor_name: DBT, data: {defaults: {agg_time_dimension: ordered_at}}}]
    fields:
      - {name: amount, expression: {nonportable_dialects: [{dialect: ANSI_SQL, expression: amount}]}}
metrics:
  - {name: ratio, expression: {sql: SUM(orders.amount) / COUNT(orders.amount)}}
`
	doc = Parse([]byte(converter), nil)
	require.Equal(t, ProducerDBTConverter, doc.Producer)
	codes = map[Code][]string{}
	for _, i := range doc.Issues {
		codes[i.Code] = append(codes[i.Code], i.Path)
	}
	require.Equal(t, map[Code][]string{CodeProducerDetected: {""}, CodeDialectLabelUnreliable: {""}}, codes)
}

func TestSplitSource(t *testing.T) {
	tests := []struct {
		source string
		want   []string
		err    bool
		query  bool
	}{
		{source: "orders", want: []string{"orders"}},
		{source: "sales.public.orders", want: []string{"sales", "public", "orders"}},
		{source: `"My DB"."Sales"."Order Lines"`, want: []string{"My DB", "Sales", "Order Lines"}},
		{source: "`analytics.prod`.`sales.area`.`Orders`", want: []string{"analytics.prod", "sales.area", "Orders"}},
		{source: "`analytics`.`orders.parquet`", err: true},
		{source: `"Order ""Lines"""`, err: true},
		{source: "`proj`.`ds`.`tbl`", want: []string{"proj", "ds", "tbl"}},
		{source: " db . schema . t ", want: []string{"db", "schema", "t"}},
		{source: "a.b.c.d", err: true},
		{source: "SELECT * FROM orders", err: true, query: true},
		{source: "(SELECT 1)", err: true, query: true},
		{source: " \n\tselect*from orders", err: true, query: true},
		{source: "With t AS (SELECT 1) SELECT * FROM t", err: true, query: true},
		{source: "( (with t as (select 1) select * from t))", err: true, query: true},
		{source: "selection", want: []string{"selection"}},
		{source: "with_tax.orders", want: []string{"with_tax", "orders"}},
		{source: "select", want: []string{"select"}},
		{source: `"SELECT x"`, want: []string{"SELECT x"}},
		{source: "read_parquet('s3://bucket/orders.parquet')", err: true},
		{source: "s3://bucket/orders.parquet", err: true},
		{source: "/data/orders.csv", err: true},
		{source: `"orders.csv"`, err: true},
		{source: `"https://example.com/orders"`, err: true},
		{source: "orders; DROP TABLE x", err: true},
		{source: "orders -- comment", err: true},
		{source: "db.", err: true},
		{source: `""`, err: true},
		{source: "", err: true},
	}
	for _, tt := range tests {
		got, err := SplitSource(tt.source)
		require.Equal(t, tt.query, errors.Is(err, ErrSourceIsQuery), tt.source)
		if tt.err {
			require.Error(t, err, tt.source)
			continue
		}
		require.NoError(t, err, tt.source)
		require.Equal(t, tt.want, got, tt.source)
	}
}

func TestTokenizeRoundTrip(t *testing.T) {
	for _, sql := range []string{
		`SUM(amount) FILTER (WHERE status = 'it''s done') / NULLIF(COUNT(*), 0)`,
		`"Order Total" + ` + "`x`" + ` -- trailing comment`,
		"CASE WHEN a > 1.5e3 THEN 'a\\'b' ELSE /* c */ NULL END",
		`ünïcode_col * 2`,
	} {
		toks, err := Tokenize(sql)
		require.NoError(t, err)
		var b strings.Builder
		for _, tok := range toks {
			b.WriteString(tok.Text)
		}
		require.Equal(t, sql, b.String())
	}
	for _, sql := range []string{`'open`, `"open`, `/* open`} {
		_, err := Tokenize(sql)
		require.Error(t, err, sql)
	}
}
