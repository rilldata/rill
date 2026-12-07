package ossie

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/rilldata/rill/runtime/pkg/jsonschemautil"
)

// v011Document is an Ossie 0.1.1 document, which wraps its models in a `semantic_model` array.
type v011Document struct {
	Version       string      `yaml:"version" json:"version"`
	SemanticModel []v011Model `yaml:"semantic_model" json:"semantic_model"`
}

type v011Model struct {
	Name             string          `yaml:"name" json:"name"`
	Description      string          `yaml:"description,omitempty" json:"description,omitempty"`
	AIContext        *AIContext      `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	Datasets         []v011Dataset   `yaml:"datasets" json:"datasets"`
	Metrics          []v011Metric    `yaml:"metrics,omitempty" json:"metrics,omitempty"`
	CustomExtensions []v011Extension `yaml:"custom_extensions,omitempty" json:"custom_extensions,omitempty"`
}

type v011Dataset struct {
	Name             string          `yaml:"name" json:"name"`
	Source           string          `yaml:"source" json:"source"`
	PrimaryKey       []string        `yaml:"primary_key,omitempty" json:"primary_key,omitempty"`
	UniqueKeys       [][]string      `yaml:"unique_keys,omitempty" json:"unique_keys,omitempty"`
	Description      string          `yaml:"description,omitempty" json:"description,omitempty"`
	AIContext        *AIContext      `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	Fields           []v011Field     `yaml:"fields,omitempty" json:"fields,omitempty"`
	CustomExtensions []v011Extension `yaml:"custom_extensions,omitempty" json:"custom_extensions,omitempty"`
}

type v011Field struct {
	Name             string          `yaml:"name" json:"name"`
	Expression       v011Expression  `yaml:"expression" json:"expression"`
	Dimension        *Dimension      `yaml:"dimension,omitempty" json:"dimension,omitempty"`
	Label            string          `yaml:"label,omitempty" json:"label,omitempty"`
	Description      string          `yaml:"description,omitempty" json:"description,omitempty"`
	AIContext        *AIContext      `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	CustomExtensions []v011Extension `yaml:"custom_extensions,omitempty" json:"custom_extensions,omitempty"`
}

type v011Metric struct {
	Name             string          `yaml:"name" json:"name"`
	Expression       v011Expression  `yaml:"expression" json:"expression"`
	Description      string          `yaml:"description,omitempty" json:"description,omitempty"`
	AIContext        *AIContext      `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	CustomExtensions []v011Extension `yaml:"custom_extensions,omitempty" json:"custom_extensions,omitempty"`
}

type v011Expression struct {
	Dialects []DialectExpression `yaml:"dialects" json:"dialects"`
}

// v011Extension is a vendor extension, whose data 0.1.1 encodes as a JSON string.
type v011Extension struct {
	VendorName string `yaml:"vendor_name" json:"vendor_name"`
	Data       string `yaml:"data" json:"data"`
}

// v011Dialects and v011Vendors are the tokens 0.1.1's schema allows; it rejects any other.
var (
	v011Dialects = []string{DialectANSISQL, DialectSnowflake, "MDX", "TABLEAU", DialectDatabricks, "MAQL"}
	v011Vendors  = []string{"COMMON", VendorSnowflake, "SALESFORCE", VendorDBT, VendorDatabricks, "GOODDATA"}
)

// toV011 downgrades a model to an Ossie 0.1.1 document.
//
// 0.1.1 has no portable SQL, no dataset-scoped metrics and closed lists of dialects and vendors. So:
//   - Portable `sql` becomes an ANSI_SQL expression, and other dialects are kept only when 0.1.1 lists them.
//     An expression in an unlisted dialect such as DUCKDB or CLICKHOUSE is never relabelled; an element left with no expression is refused.
//   - Dataset-scoped metrics become model-scoped metrics whose field references are qualified with the dataset's name,
//     and `AGG(<dataset>.<metric>)` in model-scoped metrics is replaced by the metric's expression.
//   - Extensions of unlisted vendors, such as RILL, are lost. The others keep their data as a JSON string.
//   - Properties that 0.1.1 does not have (display_name, datatype, extended_metadata) are lost.
func toV011(m *Model) (*v011Document, []Issue) {
	w := &v011Writer{}
	out := v011Model{
		Name:             m.Name,
		Description:      m.Description,
		AIContext:        m.AIContext,
		CustomExtensions: w.extensions(m.NonportableExtensions, ""),
	}

	// Model-scoped metrics keep their names; dataset-scoped metrics moving up are renamed if they clash.
	// The names that stay unchanged are reserved first, so that a generated name never takes the name of another metric.
	// Pass-through fields added for source columns avoid all metric names, since engines such as Snowflake share one namespace per table.
	taken := make(map[string]bool)
	metricNames := make(map[string]bool)
	for i := range m.Metrics {
		taken[strings.ToLower(m.Metrics[i].Name)] = true
		metricNames[strings.ToLower(m.Metrics[i].Name)] = true
	}
	renamed := make(map[*Metric]bool)
	for i := range m.Datasets {
		for j := range m.Datasets[i].Metrics {
			mt := &m.Datasets[i].Metrics[j]
			metricNames[strings.ToLower(mt.Name)] = true
			if taken[strings.ToLower(mt.Name)] {
				renamed[mt] = true
			} else {
				taken[strings.ToLower(mt.Name)] = true
			}
		}
	}

	// datasetMetrics maps "<dataset>.<metric>" (lowercase) to the qualified expressions of a dataset-scoped metric by dialect.
	datasetMetrics := make(map[string]map[string]string)
	var promoted []v011Metric
	for i := range m.Datasets {
		ds := &m.Datasets[i]
		od := v011Dataset{
			Name:             ds.Name,
			Source:           ds.Source,
			PrimaryKey:       ds.PrimaryKey,
			UniqueKeys:       ds.UniqueKeys,
			Description:      ds.Description,
			AIContext:        ds.AIContext,
			CustomExtensions: w.extensions(ds.NonportableExtensions, DatasetPath(ds.Name)),
		}
		fieldExprs := make(map[string]string) // Lowercase field name to its ANSI_SQL expression
		for j := range ds.Fields {
			f := &ds.Fields[j]
			path := FieldPath(ds.Name, f.Name)
			expr, ok := w.expression(f.Expression, path)
			if !ok {
				continue
			}
			w.lostProperties(path, f.DisplayName != "", f.DataType != "", f.ExtendedMetadata != nil)
			od.Fields = append(od.Fields, v011Field{
				Name:             f.Name,
				Expression:       expr,
				Dimension:        f.Dimension,
				Label:            f.Label,
				Description:      f.Description,
				AIContext:        f.AIContext,
				CustomExtensions: w.extensions(f.NonportableExtensions, path),
			})
			fieldExprs[strings.ToLower(f.Name)] = ansiExpression(expr)
		}

		for j := range ds.Metrics {
			mt := &ds.Metrics[j]
			path := DatasetMetricPath(ds.Name, mt.Name)
			expr, ok := w.expression(mt.Expression, path)
			if !ok {
				continue
			}
			qualified := make(map[string]string)
			for _, d := range expr.Dialects {
				q, err := w.qualify(d.Expression, &od, fieldExprs, metricNames)
				if err != nil {
					w.issue(path, SeverityWarning, ActionLost, "the %s expression is left out: %v", d.Dialect, err)
					continue
				}
				qualified[d.Dialect] = q
			}
			if len(qualified) == 0 {
				w.issue(path, SeverityError, ActionRefused, "the metric is left out: none of its expressions can be written as a model-scoped metric in 0.1.1")
				continue
			}
			datasetMetrics[strings.ToLower(ds.Name+"."+mt.Name)] = qualified

			name := mt.Name
			if renamed[mt] {
				name = claimName(taken, ds.Name+"__"+mt.Name)
				w.issues = append(w.issues, Issue{Code: CodeNameConflict, Severity: SeverityWarning, Path: path, Action: ActionApproximated, Message: fmt.Sprintf("0.1.1 has no dataset-scoped metrics, and another metric is named %q, so this one is written as model-scoped metric %q", mt.Name, name)})
			}
			w.lostProperties(path, mt.DisplayName != "", mt.DataType != "", mt.ExtendedMetadata != nil)
			promoted = append(promoted, v011Metric{
				Name:             name,
				Expression:       v011Expression{Dialects: dialectList(expr.Dialects, qualified)},
				Description:      mt.Description,
				AIContext:        mt.AIContext,
				CustomExtensions: w.extensions(mt.NonportableExtensions, path),
			})
		}
		out.Datasets = append(out.Datasets, od)
	}

	for i := range m.Metrics {
		mt := &m.Metrics[i]
		path := MetricPath(mt.Name)
		expr, ok := w.expression(mt.Expression, path)
		if !ok {
			continue
		}
		inlined := make(map[string]string)
		for _, d := range expr.Dialects {
			s, err := inlineAgg(d.Expression, d.Dialect, datasetMetrics)
			if err != nil {
				w.issue(path, SeverityWarning, ActionLost, "the %s expression is left out: %v", d.Dialect, err)
				continue
			}
			inlined[d.Dialect] = s
		}
		if len(inlined) == 0 {
			w.issue(path, SeverityError, ActionRefused, "the metric is left out: none of its expressions can be written in 0.1.1")
			continue
		}
		w.lostProperties(path, mt.DisplayName != "", mt.DataType != "", mt.ExtendedMetadata != nil)
		out.Metrics = append(out.Metrics, v011Metric{
			Name:             mt.Name,
			Expression:       v011Expression{Dialects: dialectList(expr.Dialects, inlined)},
			Description:      mt.Description,
			AIContext:        mt.AIContext,
			CustomExtensions: w.extensions(mt.NonportableExtensions, path),
		})
	}
	out.Metrics = append(out.Metrics, promoted...)

	if len(m.Relationships) > 0 {
		w.issue("relationships", SeverityWarning, ActionLost, "relationships are not written to 0.1.1 documents")
	}

	return &v011Document{Version: Version011, SemanticModel: []v011Model{out}}, w.issues
}

// v011Writer collects the issues of a downgrade to 0.1.1.
type v011Writer struct {
	issues []Issue
}

// expression converts an expression to 0.1.1 dialects. It reports the dialects that are lost,
// and refuses the element when none is left; ok is then false.
func (w *v011Writer) expression(e Expression, path string) (v011Expression, bool) {
	var res []DialectExpression
	if e.SQL != "" {
		res = append(res, DialectExpression{Dialect: DialectANSISQL, Expression: e.SQL})
	}
	var lost []string
	for _, d := range e.NonportableDialects {
		token := strings.ToUpper(d.Dialect)
		switch {
		case token == DialectOssieSQL2026 || token == DialectANSISQL:
			// Portable SQL is authoritative over an explicit OSSIE_SQL_2026 entry; either is written as ANSI_SQL.
			if e.SQL == "" && !slices.ContainsFunc(res, func(r DialectExpression) bool { return r.Dialect == DialectANSISQL }) {
				res = append(res, DialectExpression{Dialect: DialectANSISQL, Expression: d.Expression})
			}
		case slices.Contains(v011Dialects, token):
			res = append(res, DialectExpression{Dialect: token, Expression: d.Expression})
		default:
			lost = append(lost, d.Dialect)
		}
	}
	if len(res) == 0 {
		w.issue(path, SeverityError, ActionRefused, "the element is left out: its expression is only written in %s, and 0.1.1 only allows the dialects %s", strings.Join(lost, ", "), strings.Join(v011Dialects, ", "))
		return v011Expression{}, false
	}
	if len(lost) > 0 {
		w.issue(path, SeverityWarning, ActionApproximated, "the %s expression is left out: 0.1.1 only allows the dialects %s", strings.Join(lost, ", "), strings.Join(v011Dialects, ", "))
	}
	return v011Expression{Dialects: res}, true
}

// qualify rewrites a dataset-scoped metric expression for a model-scoped metric:
// field references become `<dataset>.<field>` and source column references `source.<column>` become `<dataset>.<field>`
// for a pass-through field over the column, which it adds to the dataset when there is none.
func (w *v011Writer) qualify(expr string, ds *v011Dataset, fieldExprs map[string]string, metricNames map[string]bool) (string, error) {
	toks, err := Tokenize(expr)
	if err != nil {
		return "", err
	}
	prefix := quoteIdent(ds.Name) + "."
	repl := make(map[int]string)
	for i := range toks {
		if toks[i].Kind == TokenIdent && strings.EqualFold(toks[i].Text, "source") {
			dot, col := nextSignificant(toks, i), -1
			if dot >= 0 && toks[dot].Text == "." {
				col = nextSignificant(toks, dot)
			}
			if p := prevSignificant(toks, i); col < 0 || !toks[col].IsIdent() || (p >= 0 && toks[p].Text == ".") {
				continue
			}
			field, err := w.sourceField(ds, toks[col].Name(), fieldExprs, metricNames)
			if err != nil {
				return "", err
			}
			repl[i] = prefix + quoteIdent(field)
			for j := i + 1; j <= col; j++ {
				repl[j] = ""
			}
			continue
		}
		if isReference(toks, i) {
			if _, ok := fieldExprs[strings.ToLower(toks[i].Name())]; ok {
				repl[i] = prefix + toks[i].Text
			}
		}
	}
	return joinTokens(toks, repl), nil
}

// sourceField returns the name of a field of ds that passes a source column through, adding one if needed.
// The field is named after the column unless that name is taken by a different field or by a model-scoped metric.
func (w *v011Writer) sourceField(ds *v011Dataset, col string, fieldExprs map[string]string, metricNames map[string]bool) (string, error) {
	for _, name := range []string{col, col + "__column"} {
		expr, ok := fieldExprs[strings.ToLower(name)]
		if ok && expr == quoteIdent(col) {
			return name, nil
		}
		if ok || metricNames[strings.ToLower(name)] {
			continue
		}
		fieldExprs[strings.ToLower(name)] = quoteIdent(col)
		ds.Fields = append(ds.Fields, v011Field{Name: name, Expression: v011Expression{Dialects: []DialectExpression{{Dialect: DialectANSISQL, Expression: quoteIdent(col)}}}})
		w.issue(FieldPath(ds.Name, name), SeverityInfo, ActionKept, "0.1.1 metrics cannot read source columns directly, so column %q is declared as a field without a dimension", col)
		return name, nil
	}
	return "", fmt.Errorf("it reads column %q, and the field names for it are taken", col)
}

// lostProperties reports the properties of an element that 0.1.1 does not have.
func (w *v011Writer) lostProperties(path string, displayName, dataType, extendedMetadata bool) {
	var lost []string
	if displayName {
		lost = append(lost, "display_name")
	}
	if dataType {
		lost = append(lost, "datatype")
	}
	if extendedMetadata {
		lost = append(lost, "extended_metadata")
	}
	switch len(lost) {
	case 0:
	case 1:
		w.issue(path, SeverityInfo, ActionLost, "0.1.1 has no `%s`, so it is left out", lost[0])
	default:
		w.issue(path, SeverityInfo, ActionLost, "0.1.1 has no `%s` or `%s`, so they are left out", strings.Join(lost[:len(lost)-1], "`, `"), lost[len(lost)-1])
	}
}

// extensions converts extensions to 0.1.1 custom extensions, whose data is a JSON string.
// Extensions of vendors that 0.1.1 does not list, such as RILL, are lost.
func (w *v011Writer) extensions(exts []NonportableExtension, path string) []v011Extension {
	var res []v011Extension
	for _, e := range exts {
		vendor := strings.ToUpper(e.VendorName)
		if !slices.Contains(v011Vendors, vendor) {
			w.issue(path, SeverityWarning, ActionLost, "the %s extension is left out: 0.1.1 only allows the vendors %s", e.VendorName, strings.Join(v011Vendors, ", "))
			continue
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(e.Data); err != nil {
			w.issue(path, SeverityWarning, ActionLost, "the %s extension is left out: its data cannot be encoded as JSON: %v", e.VendorName, err)
			continue
		}
		res = append(res, v011Extension{VendorName: vendor, Data: strings.TrimSuffix(buf.String(), "\n")})
	}
	return res
}

func (w *v011Writer) issue(path string, sev Severity, action Action, msg string, args ...any) {
	w.issues = append(w.issues, Issue{Code: CodeNotInVersion, Severity: sev, Path: path, Action: action, Message: fmt.Sprintf(msg, args...)})
}

// inlineAgg replaces each `AGG(<dataset>.<metric>)` in a model-scoped metric expression with the dataset-scoped metric's expression in the same dialect, in parentheses.
func inlineAgg(expr, dialect string, datasetMetrics map[string]map[string]string) (string, error) {
	toks, err := Tokenize(expr)
	if err != nil {
		return "", err
	}
	repl := make(map[int]string)
	for i := range toks {
		if toks[i].Kind != TokenIdent || !strings.EqualFold(toks[i].Text, "AGG") {
			continue
		}
		// Match AGG ( <dataset> . <metric> ), allowing whitespace and comments between tokens.
		idx := []int{i}
		for _, want := range []string{"(", "ident", ".", "ident", ")"} {
			j := nextSignificant(toks, idx[len(idx)-1])
			if j < 0 || (want == "ident" && !toks[j].IsIdent()) || (want != "ident" && toks[j].Text != want) {
				return "", fmt.Errorf("unsupported AGG call: AGG must wrap a single <dataset>.<metric> reference")
			}
			idx = append(idx, j)
		}
		ref := toks[idx[2]].Name() + "." + toks[idx[4]].Name()
		exprs, ok := datasetMetrics[strings.ToLower(ref)]
		if !ok {
			return "", fmt.Errorf("metric %q is not written to the document", ref)
		}
		inner, ok := exprs[dialect]
		if !ok {
			return "", fmt.Errorf("metric %q has no %s expression", ref, dialect)
		}
		repl[i] = parenthesize(inner)
		for j := i + 1; j <= idx[5]; j++ {
			repl[j] = ""
		}
	}
	return joinTokens(toks, repl), nil
}

// dialectList returns the dialects of exprs in order, with the expressions replaced by those in rewritten, leaving out dialects that are not there.
func dialectList(exprs []DialectExpression, rewritten map[string]string) []DialectExpression {
	var res []DialectExpression
	for _, d := range exprs {
		if s, ok := rewritten[d.Dialect]; ok {
			res = append(res, DialectExpression{Dialect: d.Dialect, Expression: s})
		}
	}
	return res
}

// ansiExpression returns the ANSI_SQL expression of a 0.1.1 expression, or "".
func ansiExpression(e v011Expression) string {
	for _, d := range e.Dialects {
		if d.Dialect == DialectANSISQL {
			return d.Expression
		}
	}
	return ""
}

var v011SchemaValidator = sync.OnceValues(func() (*jsonschemautil.Validator, error) {
	return jsonschemautil.NewValidator(v011SchemaJSON)
})

// validateV011 checks a 0.1.1 document against the 0.1.1 JSON schema, like Validate does for SpecVersion documents.
func validateV011(doc *v011Document) ([]Issue, error) {
	v, err := v011SchemaValidator()
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal document to JSON: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		return nil, fmt.Errorf("failed to decode document as JSON: %w", err)
	}
	verrs, err := v.Validate(generic)
	if err != nil {
		return nil, err
	}
	issues := make([]Issue, 0, len(verrs))
	for _, e := range verrs {
		issues = append(issues, Issue{Code: CodeSchemaViolation, Severity: SeverityError, Path: namedPath(generic, e.Pointer), Action: ActionRefused, Message: e.Message})
	}
	return issues, nil
}
