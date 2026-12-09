package ossie

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// rillExtensionVersion is the version of the data in RILL extensions, written as `_v`.
// The data's keys are metrics view YAML keys at the same level (view, dimension or measure), with YAML values,
// so a reader applies an extension by merging it into the YAML it generates for the element.
// A dataset's extension may also hold `dimensions` and `measures`: complete YAML definitions of elements that are not exported as fields or metrics.
const rillExtensionVersion = 1

// MetricsViewExport is a metrics view to export as an Ossie dataset.
type MetricsViewExport struct {
	// Name is the metrics view's name, which becomes the dataset's name.
	Name string
	// Spec is the metrics view's valid spec, with the caller's security policy applied.
	Spec *runtimev1.MetricsViewSpec
	// Dialect is the Ossie dialect token of the metrics view's OLAP engine, such as DialectDuckDB.
	// Expressions other than plain columns are written under this token.
	Dialect string
	// DefaultConnector is the project's default OLAP connector. The spec's connector is only exported when it differs.
	DefaultConnector string
	// Columns are the names of the columns of the metrics view's table.
	// Measure expressions are scanned for them to declare the fields that dataset-scoped metrics must reference.
	Columns []string
	// Source is the Ossie document the metrics view was imported from, if any.
	// The foreign nonportable extensions of its elements are exported again.
	Source *ExportSource
}

// ExportSource is the Ossie document a metrics view was imported from.
type ExportSource struct {
	Model *Model
	// Dataset is the name of the dataset in Model that the metrics view was generated from.
	Dataset string
}

// ExportOptions configures ExportMetricsViews.
type ExportOptions struct {
	// ModelName is the name of the semantic model. It is required.
	ModelName string
	WriteOptions
	// Strict reports warnings as errors, including every setting that only a RILL extension can carry.
	Strict bool
	// Issues are issues the caller found while collecting the metrics views, such as metrics views it could not export.
	// They are reported along with the export's own issues.
	Issues []Issue
}

// ExportMetricsViews exports metrics views as an Ossie document: it maps them to a model (see ModelFromMetricsViews) and writes it (see Write).
// It returns the document with the issues of both steps, sorted.
// The export is incomplete or not portable when an issue has SeverityError; the document is returned anyway.
func ExportMetricsViews(views []*MetricsViewExport, opts ExportOptions) ([]byte, []Issue, error) {
	if opts.ModelName == "" {
		return nil, nil, fmt.Errorf("a model name is required")
	}
	m, issues := ModelFromMetricsViews(opts.ModelName, views)
	data, wi, err := Write(m, opts.WriteOptions)
	if err != nil {
		return nil, nil, err
	}
	issues = append(issues, wi...)
	issues = append(issues, opts.Issues...)
	// 0.1.1 cannot carry the RILL extension (see toV011), so what NOT_PORTABLE reports as kept there is lost,
	// and renamed metrics lose their original names.
	if opts.Version == Version011 {
		for i := range issues {
			switch {
			case issues[i].Code == CodeNotPortable && issues[i].Action == ActionKept:
				issues[i].Action = ActionLost
				issues[i].Message = strings.Replace(issues[i].Message, keptInRillExtension, "is lost: 0.1.1 cannot carry the RILL extension", 1)
			case issues[i].Code == CodeNameConflict:
				issues[i].Message = strings.TrimSuffix(issues[i].Message, nameKeptInRillExtension)
			}
		}
	}
	if opts.Strict {
		promoteWarnings(issues)
	}
	SortIssues(issues)
	return data, issues, nil
}

// Message parts that ExportMetricsViews rewrites for 0.1.1, which cannot carry the RILL extension.
const (
	// keptInRillExtension ends the message of every CodeNotPortable issue whose setting goes into a RILL extension.
	keptInRillExtension = "is kept only in the RILL extension"
	// nameKeptInRillExtension ends the message of every CodeNameConflict issue.
	nameKeptInRillExtension = "; the RILL extension keeps its name"
)

// ModelFromMetricsViews maps metrics views to an Ossie model of SpecVersion, with one dataset per metrics view.
//
// Dimensions become fields with a `dimension`: a `column` as portable SQL, an `expression` under the engine's dialect.
// Columns that measures read become fields without a `dimension`, because dataset-scoped metrics may only reference declared fields;
// where a field or metric of the same name means something else, the measure reads the column as `source.<column>` instead.
// Simple measures become dataset-scoped metrics, and derived measures model-scoped metrics that compose them with `AGG(<dataset>.<measure>)`.
// Dimensions and measures that Ossie cannot express with the same values (unnest, lookups, windows, `per`, `requires` on dimensions, time comparisons)
// are not exported as fields or metrics: their YAML definitions go into the dataset's RILL extension.
// Rill-only settings of exported elements go into the element's RILL extension. Each of these is reported as CodeNotPortable.
// Security policies are never exported.
func ModelFromMetricsViews(name string, views []*MetricsViewExport) (*Model, []Issue) {
	m := &Model{Version: SpecVersion, Name: name}
	var issues []Issue
	var pending []pendingMetric
	seenExtensions := make(map[string]bool)
	for _, v := range views {
		x := newViewExporter(v)
		x.export()
		m.Datasets = append(m.Datasets, *x.ds)
		issues = append(issues, x.issues...)
		pending = append(pending, x.modelMetrics...)

		if v.Source != nil && v.Source.Model != nil {
			for _, e := range v.Source.Model.NonportableExtensions {
				if strings.EqualFold(e.VendorName, VendorRill) {
					continue
				}
				if key, err := json.Marshal(e); err == nil {
					if seenExtensions[string(key)] {
						continue
					}
					seenExtensions[string(key)] = true
				}
				m.NonportableExtensions = append(m.NonportableExtensions, e)
				issues = append(issues, Issue{Code: CodeExtensionPreserved, Severity: SeverityInfo, Action: ActionKept, Message: fmt.Sprintf("the %s extension of the source document's model is exported again unchanged", e.VendorName)})
			}
		}
	}

	// Model-scoped metrics share one namespace, so derived measures of the same name in several metrics views are renamed.
	// Unique names are reserved first, so that a generated name never takes the name of another metric.
	counts := make(map[string]int)
	for i := range pending {
		counts[strings.ToLower(pending[i].metric.Name)]++
	}
	taken := make(map[string]bool)
	for i := range pending {
		if counts[strings.ToLower(pending[i].metric.Name)] == 1 {
			taken[strings.ToLower(pending[i].metric.Name)] = true
		}
	}
	for i := range pending {
		p := &pending[i]
		mt := p.metric
		if counts[strings.ToLower(mt.Name)] > 1 {
			rillName := mt.Name
			mt.Name = claimName(taken, p.dataset+"__"+rillName)
			mt.NonportableExtensions = setRillData(mt.NonportableExtensions, "name", rillName)
			issues = append(issues, Issue{Code: CodeNameConflict, Severity: SeverityWarning, Path: MetricPath(mt.Name), Action: ActionApproximated, Message: fmt.Sprintf("several metrics views have a derived measure named %q, so the one of %q is exported as %q"+nameKeptInRillExtension, rillName, p.dataset, mt.Name)})
		}
		for _, is := range p.issues {
			is.Path = MetricPath(mt.Name) + is.Path
			issues = append(issues, is)
		}
		m.Metrics = append(m.Metrics, mt)
	}
	return m, issues
}

// pendingMetric is a model-scoped metric whose final name is only known once all metrics views are mapped.
type pendingMetric struct {
	dataset string
	metric  Metric
	// issues about the metric, with paths relative to it.
	issues []Issue
}

// viewExporter maps one metrics view to a dataset and its model-scoped metrics.
type viewExporter struct {
	v    *MetricsViewExport
	spec *runtimev1.MetricsViewSpec
	ds   *Dataset
	// issues found so far.
	issues []Issue
	// rill is the data of the dataset's RILL extension.
	rill map[string]any
	// srcDataset and srcModel are the dataset and model of the source document, if any.
	srcDataset *Dataset
	srcModel   *Model

	// columns maps column keys (see colKey) to the table's column names.
	columns map[string]string
	// fields maps lowercase field names to their index in ds.Fields.
	fields map[string]int
	// dims holds the lowercase names of the dimensions the caller can access.
	dims map[string]bool
	// measures maps lowercase names to the measures the caller can access.
	measures map[string]*runtimev1.MetricsViewSpec_Measure
	// tokens caches the tokens of measure expressions by lowercase measure name; it holds nil for expressions that could not be tokenized.
	tokens map[string][]Token
	// dropped caches whether a measure is left out because it depends on something the caller cannot access.
	dropped map[string]bool
	// portable caches whether a measure is exported as a metric; the key is absent while it is being decided.
	portable map[string]bool
	// metricNames holds the lowercase names of the dataset-scoped metrics.
	metricNames map[string]bool
	// derivedSQL caches the rewritten expressions of derived measures exported as model-scoped metrics.
	derivedSQL map[string]string
	// modelMetrics are the model-scoped metrics of this metrics view.
	modelMetrics []pendingMetric
}

func newViewExporter(v *MetricsViewExport) *viewExporter {
	x := &viewExporter{
		v:           v,
		spec:        v.Spec,
		rill:        make(map[string]any),
		columns:     make(map[string]string),
		fields:      make(map[string]int),
		dims:        make(map[string]bool),
		measures:    make(map[string]*runtimev1.MetricsViewSpec_Measure),
		tokens:      make(map[string][]Token),
		dropped:     make(map[string]bool),
		portable:    make(map[string]bool),
		metricNames: make(map[string]bool),
		derivedSQL:  make(map[string]string),
	}
	for _, c := range v.Columns {
		// Prefer an exact match when engines that ignore case list columns that differ only in case.
		if _, ok := x.columns[x.colKey(c)]; !ok || x.colKey(c) == c {
			x.columns[x.colKey(c)] = c
		}
	}
	for _, d := range v.Spec.Dimensions {
		x.dims[strings.ToLower(d.Name)] = true
	}
	for _, m := range v.Spec.Measures {
		x.measures[strings.ToLower(m.Name)] = m
	}
	if v.Source != nil && v.Source.Model != nil {
		x.srcModel = v.Source.Model
		for i := range x.srcModel.Datasets {
			if x.srcModel.Datasets[i].Name == v.Source.Dataset {
				x.srcDataset = &x.srcModel.Datasets[i]
				break
			}
		}
	}
	return x
}

func (x *viewExporter) export() {
	source := sourceRef(x.spec.Database, x.spec.DatabaseSchema, x.spec.Table)
	x.ds = &Dataset{
		Name:        x.v.Name,
		Source:      source,
		Description: x.spec.Description,
	}
	if x.spec.AiInstructions != "" {
		x.ds.AIContext = &AIContext{Instructions: x.spec.AiInstructions}
	}
	x.info(DatasetPath(x.v.Name), "the metrics view maps to a dataset over %s", source)

	x.exportDimensions()
	x.exportMeasures()
	x.exportViewSettings()

	var foreign []NonportableExtension
	if x.srcDataset != nil {
		foreign = x.srcDataset.NonportableExtensions
	}
	x.ds.NonportableExtensions = x.extensions(x.rill, foreign, DatasetPath(x.v.Name))
}

func (x *viewExporter) exportDimensions() {
	for _, d := range x.spec.Dimensions {
		path := FieldPath(x.v.Name, d.Name)
		switch {
		case d.Unnest:
			x.rillElement("dimensions", d.Name, dimensionYAML(d), "unnests its values into one row per element")
			continue
		case d.LookupTable != "":
			x.rillElement("dimensions", d.Name, dimensionYAML(d), "looks up its values in a dictionary")
			continue
		}

		f := Field{
			Name:        d.Name,
			DisplayName: d.DisplayName,
			Description: d.Description,
			DataType:    dataTypeOf(d.DataType, x.v.Dialect),
			Dimension:   &Dimension{},
		}
		if d.Expression != "" {
			f.Expression.NonportableDialects = []DialectExpression{{Dialect: x.v.Dialect, Expression: d.Expression}}
			x.info(path, "the dimension maps to a field; its expression is engine SQL, written under %s only", x.v.Dialect)
		} else {
			column := d.Column
			if column == "" {
				column = d.Name
			}
			f.Expression.SQL = quoteIdent(column)
			x.info(path, "the dimension maps to a field over column %q", column)
		}
		code := typeCode(d.DataType)
		switch {
		case d.Type == runtimev1.MetricsViewSpec_DIMENSION_TYPE_TIME:
			f.Dimension.IsTime = ptr(true)
		case f.DataType.IsTemporal() || code == runtimev1.Type_CODE_DATE || code == runtimev1.Type_CODE_TIMESTAMP || code == runtimev1.Type_CODE_TIME:
			// Ossie treats fields with temporal data types as time dimensions unless told otherwise.
			f.Dimension.IsTime = ptr(false)
		}
		if len(d.Tags) > 0 {
			f.ExtendedMetadata = &FieldExtendedMetadata{GroupLabels: d.Tags}
		}

		ext := make(map[string]any)
		if d.Uri != "" {
			x.setting(ext, path, "uri", d.Uri)
		}
		if def := defaultDimensionGrain(code); d.SmallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && d.SmallestTimeGrain != def {
			x.setting(ext, path, "smallest_time_grain", timeGrainYAML(d.SmallestTimeGrain))
		}
		if t := dimensionTypeYAML(d); t != "" {
			x.setting(ext, path, "type", t)
		}
		var foreign []NonportableExtension
		if sf := x.sourceField(d.Name); sf != nil {
			foreign = sf.NonportableExtensions
		}
		f.NonportableExtensions = x.extensions(ext, foreign, path)

		x.fields[strings.ToLower(f.Name)] = len(x.ds.Fields)
		x.ds.Fields = append(x.ds.Fields, f)
	}
}

func (x *viewExporter) exportMeasures() {
	// Decide which measures become metrics before rewriting any expression:
	// column references are rewritten to `source.<column>` when a metric of the same name exists.
	for _, m := range x.spec.Measures {
		k := strings.ToLower(m.Name)
		if x.isDropped(m) {
			path := DatasetMetricPath(x.v.Name, m.Name)
			if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE {
				path = MetricPath(m.Name)
			}
			x.issues = append(x.issues, Issue{Code: CodeReferenceUnresolved, Severity: SeverityWarning, Path: path, Action: ActionLost, Message: "the measure depends on a dimension or measure that is not available to you, so it is left out"})
			continue
		}
		if x.isPortable(m) && m.Type == runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE {
			x.metricNames[k] = true
		}
	}

	for _, m := range x.spec.Measures {
		k := strings.ToLower(m.Name)
		switch {
		case x.dropped[k]:
			continue
		case !x.isPortable(m):
			x.rillElement("measures", m.Name, measureYAML(m), x.notPortableReason(m))
		case m.Type == runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE:
			x.exportSimpleMeasure(m)
		default:
			x.exportDerivedMeasure(m)
		}
	}
}

// isDropped reports whether a measure depends on a dimension or measure that the caller cannot access.
// Security policies remove those from the spec, so exporting the measure would reference something that is not there.
func (x *viewExporter) isDropped(m *runtimev1.MetricsViewSpec_Measure) bool {
	k := strings.ToLower(m.Name)
	if d, ok := x.dropped[k]; ok {
		return d
	}
	x.dropped[k] = false // Guards against cycles, which valid specs do not have.
	dropped := false
	for _, ref := range m.ReferencedMeasures {
		r, ok := x.measures[strings.ToLower(ref)]
		if !ok || x.isDropped(r) {
			dropped = true
		}
	}
	var selectors []*runtimev1.MetricsViewSpec_DimensionSelector
	selectors = append(selectors, m.PerDimensions...)
	selectors = append(selectors, m.RequiredDimensions...)
	if m.Window != nil {
		selectors = append(selectors, m.Window.OrderBy...)
	}
	for _, s := range selectors {
		if !x.dims[strings.ToLower(s.Name)] {
			dropped = true
		}
	}
	x.dropped[k] = dropped
	return dropped
}

// isPortable reports whether a measure can be exported as an Ossie metric with the same values.
func (x *viewExporter) isPortable(m *runtimev1.MetricsViewSpec_Measure) bool {
	k := strings.ToLower(m.Name)
	if p, ok := x.portable[k]; ok {
		return p
	}
	x.portable[k] = false // Guards against cycles, which valid specs do not have.
	p := x.notPortableReason(m) == ""
	x.portable[k] = p
	return p
}

// notPortableReason explains why a measure cannot be exported as an Ossie metric, or returns "" if it can.
func (x *viewExporter) notPortableReason(m *runtimev1.MetricsViewSpec_Measure) string {
	switch {
	case m.Type == runtimev1.MetricsViewSpec_MEASURE_TYPE_TIME_COMPARISON:
		return "compares with another time range"
	case m.Window != nil:
		return "is computed over a window"
	case len(m.PerDimensions) > 0:
		return "is computed per dimension (`per`)"
	case len(m.RequiredDimensions) > 0:
		return "requires dimensions (`requires`)"
	}
	toks := x.measureTokens(m)
	if toks == nil {
		return "has an expression that could not be analyzed"
	}
	if m.Type != runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED {
		return ""
	}
	for _, ref := range x.measureRefs(m, toks) {
		if !x.isPortable(ref) {
			return fmt.Sprintf("is derived from measure %q, which is not exported as a metric", ref.Name)
		}
	}
	return ""
}

// measureTokens returns the cached tokens of a measure's expression, or nil if it cannot be tokenized.
func (x *viewExporter) measureTokens(m *runtimev1.MetricsViewSpec_Measure) []Token {
	k := strings.ToLower(m.Name)
	if toks, ok := x.tokens[k]; ok {
		return toks
	}
	toks, err := Tokenize(m.Expression)
	if err != nil || len(toks) == 0 {
		toks = nil
	}
	x.tokens[k] = toks
	return toks
}

// measureRefs returns the measures a derived measure references, from its `requires` and from its expression.
func (x *viewExporter) measureRefs(m *runtimev1.MetricsViewSpec_Measure, toks []Token) []*runtimev1.MetricsViewSpec_Measure {
	var res []*runtimev1.MetricsViewSpec_Measure
	seen := make(map[string]bool)
	add := func(name string) {
		k := strings.ToLower(name)
		if r, ok := x.measures[k]; ok && !seen[k] && r != m {
			seen[k] = true
			res = append(res, r)
		}
	}
	for _, ref := range m.ReferencedMeasures {
		add(ref)
	}
	for i := range toks {
		if isReference(toks, i) {
			add(toks[i].Name())
		}
	}
	return res
}

// exportSimpleMeasure exports a simple measure as a dataset-scoped metric.
// Its column references must resolve to fields of the same meaning, so it declares pass-through fields for them,
// or reads them as `source.<column>` when a field or metric of the same name means something else.
func (x *viewExporter) exportSimpleMeasure(m *runtimev1.MetricsViewSpec_Measure) {
	path := DatasetMetricPath(x.v.Name, m.Name)
	toks := x.measureTokens(m)
	repl := make(map[int]string)
	for i := range toks {
		if !isReference(toks, i) {
			continue
		}
		col, ok := x.columns[x.colKey(toks[i].Name())]
		if !ok {
			continue
		}
		k := strings.ToLower(col)
		if fi, ok := x.fields[k]; ok {
			if x.ds.Fields[fi].Expression.SQL != quoteIdent(col) {
				repl[i] = "source." + toks[i].Text
			}
			continue
		}
		if x.metricNames[k] {
			repl[i] = "source." + toks[i].Text
			continue
		}
		x.fields[k] = len(x.ds.Fields)
		x.ds.Fields = append(x.ds.Fields, Field{Name: col, Expression: Expression{SQL: quoteIdent(col)}})
		x.info(FieldPath(x.v.Name, col), "column %q, which measures read, is declared as a field without a dimension", col)
	}

	mt, ext := x.metric(m, path)
	mt.Expression.NonportableDialects = []DialectExpression{{Dialect: x.v.Dialect, Expression: joinTokens(toks, repl)}}
	var foreign []NonportableExtension
	if sm := x.sourceMetric(m.Name, true); sm != nil {
		foreign = sm.NonportableExtensions
	}
	mt.NonportableExtensions = x.extensions(ext, foreign, path)
	x.ds.Metrics = append(x.ds.Metrics, mt)
	x.info(path, "the simple measure maps to a dataset-scoped metric; its expression is engine SQL, written under %s only", x.v.Dialect)
}

// exportDerivedMeasure exports a derived measure as a model-scoped metric.
func (x *viewExporter) exportDerivedMeasure(m *runtimev1.MetricsViewSpec_Measure) {
	// Collect the issues apart: their paths depend on the metric's final name (see ModelFromMetricsViews).
	outer := x.issues
	x.issues = nil
	mt, ext := x.metric(m, "")
	mt.Expression.NonportableDialects = []DialectExpression{{Dialect: x.v.Dialect, Expression: x.derivedExpression(m)}}
	var foreign []NonportableExtension
	if sm := x.sourceMetric(m.Name, false); sm != nil {
		foreign = sm.NonportableExtensions
	}
	mt.NonportableExtensions = x.extensions(ext, foreign, "")
	x.info("", "the derived measure of %q maps to a model-scoped metric that composes its measures with AGG; its expression is engine SQL, written under %s only", x.v.Name, x.v.Dialect)
	x.modelMetrics = append(x.modelMetrics, pendingMetric{dataset: x.v.Name, metric: mt, issues: x.issues})
	x.issues = outer
}

// derivedExpression rewrites a derived measure's expression for a model-scoped metric:
// references to simple measures become `AGG(<dataset>.<measure>)`, and references to derived measures are inlined in parentheses,
// since a model-scoped metric cannot aggregate another model-scoped metric.
func (x *viewExporter) derivedExpression(m *runtimev1.MetricsViewSpec_Measure) string {
	k := strings.ToLower(m.Name)
	if s, ok := x.derivedSQL[k]; ok {
		return s
	}
	toks := x.measureTokens(m)
	repl := make(map[int]string)
	for i := range toks {
		if !isReference(toks, i) {
			continue
		}
		ref, ok := x.measures[strings.ToLower(toks[i].Name())]
		if !ok || ref == m {
			continue
		}
		if ref.Type == runtimev1.MetricsViewSpec_MEASURE_TYPE_SIMPLE {
			repl[i] = "AGG(" + quoteIdent(x.v.Name) + "." + quoteIdent(ref.Name) + ")"
		} else {
			repl[i] = parenthesize(x.derivedExpression(ref))
		}
	}
	s := joinTokens(toks, repl)
	x.derivedSQL[k] = s
	return s
}

// metric maps the properties that simple and derived measures share, and returns the data of the metric's RILL extension.
// The caller sets the expression and the extensions.
func (x *viewExporter) metric(m *runtimev1.MetricsViewSpec_Measure, path string) (Metric, map[string]any) {
	mt := Metric{
		Name:        m.Name,
		DisplayName: m.DisplayName,
		Description: m.Description,
		DataType:    dataTypeOf(m.DataType, x.v.Dialect),
	}
	if m.LowerIsBetter || len(m.Tags) > 0 {
		mt.ExtendedMetadata = &MetricExtendedMetadata{GroupLabels: m.Tags}
		if m.LowerIsBetter {
			mt.ExtendedMetadata.DesiredDirection = DesiredDirectionLowerIsBetter
		}
	}

	ext := make(map[string]any)
	if m.FormatPreset != "" {
		x.setting(ext, path, "format_preset", m.FormatPreset)
	}
	if m.FormatD3 != "" {
		x.setting(ext, path, "format_d3", m.FormatD3)
	}
	if m.FormatD3Locale != nil {
		x.setting(ext, path, "format_d3_locale", m.FormatD3Locale.AsMap())
	}
	if m.ValidPercentOfTotal {
		x.setting(ext, path, "valid_percent_of_total", true)
	}
	if m.TreatNullsAs != "" {
		x.setting(ext, path, "treat_nulls_as", m.TreatNullsAs)
	}
	if m.ExactExpression != "" {
		x.setting(ext, path, "exact_expression", m.ExactExpression)
	}
	return mt, ext
}

// exportViewSettings records the metrics view's Rill-only settings in the dataset's RILL extension.
func (x *viewExporter) exportViewSettings() {
	spec := x.spec
	path := DatasetPath(x.v.Name)

	// The display name only changes presentation, so it is not worth failing a strict export over.
	if spec.DisplayName != "" {
		x.rill["display_name"] = spec.DisplayName
		x.issues = append(x.issues, Issue{Code: CodeNotPortable, Severity: SeverityInfo, Path: path, Action: ActionKept, Message: "datasets have no display name, so `display_name` " + keptInRillExtension})
	}
	if spec.Connector != "" && spec.Connector != x.v.DefaultConnector {
		x.setting(x.rill, path, "connector", spec.Connector)
	}

	// The time dimension is implied when it is the only time dimension exported.
	// A security policy may hide it, which removes it from the dimensions but not from TimeDimension.
	if spec.TimeDimension != "" && x.hasDimension(spec.TimeDimension) {
		var timeFields []string
		for i := range x.ds.Fields {
			if d := x.ds.Fields[i].Dimension; d != nil && d.IsTime != nil && *d.IsTime {
				timeFields = append(timeFields, x.ds.Fields[i].Name)
			}
		}
		if len(timeFields) != 1 || !strings.EqualFold(timeFields[0], spec.TimeDimension) {
			x.setting(x.rill, path, "timeseries", spec.TimeDimension)
		}

		def := runtimev1.TimeGrain_TIME_GRAIN_SECOND
		for _, d := range spec.Dimensions {
			if strings.EqualFold(d.Name, spec.TimeDimension) && typeCode(d.DataType) == runtimev1.Type_CODE_DATE {
				def = runtimev1.TimeGrain_TIME_GRAIN_DAY
			}
		}
		if spec.SmallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && spec.SmallestTimeGrain != def {
			x.setting(x.rill, path, "smallest_time_grain", timeGrainYAML(spec.SmallestTimeGrain))
		}
	}
	if len(spec.TimeGrains) > 0 {
		grains := make([]any, len(spec.TimeGrains))
		for i, tg := range spec.TimeGrains {
			grains[i] = timeGrainYAML(tg)
		}
		x.setting(x.rill, path, "time_grains", grains)
	}
	if spec.BaseTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
		x.setting(x.rill, path, "base_time_grain", timeGrainYAML(spec.BaseTimeGrain))
	}
	if spec.BaseTimeZone != "" {
		x.setting(x.rill, path, "base_time_zone", spec.BaseTimeZone)
	}
	if spec.WatermarkExpression != "" {
		x.setting(x.rill, path, "watermark", spec.WatermarkExpression)
	}
	if spec.DataTimeRange != "" {
		x.setting(x.rill, path, "data_time_range", spec.DataTimeRange)
	}
	if spec.MaxQueryTimeRange != "" {
		x.setting(x.rill, path, "max_query_time_range", spec.MaxQueryTimeRange)
	}
	if spec.FirstDayOfWeek != 0 {
		x.setting(x.rill, path, "first_day_of_week", int(spec.FirstDayOfWeek))
	}
	if spec.FirstMonthOfYear != 0 {
		x.setting(x.rill, path, "first_month_of_year", int(spec.FirstMonthOfYear))
	}
	if len(spec.TagOrder) > 0 {
		x.setting(x.rill, path, "tag_order", stringsToAny(spec.TagOrder))
	}
	if len(spec.Annotations) > 0 {
		var res []any
		for _, a := range spec.Annotations {
			y := map[string]any{"name": a.Name}
			addTableYAML(y, a.Connector, a.Model, a.Database, a.DatabaseSchema, a.Table)
			if s := x.selectorYAML(a.MeasuresSelector, a.Measures, x.hasMeasure); s != nil {
				y["measures"] = s
			}
			res = append(res, y)
		}
		x.setting(x.rill, path, "annotations", res)
	}
	if len(spec.Rollups) > 0 {
		var res []any
		for _, r := range spec.Rollups {
			y := make(map[string]any)
			addTableYAML(y, "", r.Model, r.Database, r.DatabaseSchema, r.Table)
			if r.TimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
				y["time_grain"] = timeGrainYAML(r.TimeGrain)
			}
			if r.TimeZone != "" {
				y["time_zone"] = r.TimeZone
			}
			if r.DataTimeRange != "" {
				y["data_time_range"] = r.DataTimeRange
			}
			if s := x.selectorYAML(r.DimensionsSelector, r.Dimensions, x.hasDimension); s != nil {
				y["dimensions"] = s
			}
			if s := x.selectorYAML(r.MeasuresSelector, r.Measures, x.hasMeasure); s != nil {
				y["measures"] = s
			}
			res = append(res, y)
		}
		x.setting(x.rill, path, "rollups", res)
	}
	cache := make(map[string]any)
	if spec.CacheEnabled != nil {
		cache["enabled"] = *spec.CacheEnabled
	}
	if spec.CacheKeySql != "" {
		cache["key_sql"] = spec.CacheKeySql
	}
	if spec.CacheKeyTtlSeconds != 0 {
		cache["key_ttl"] = (time.Duration(spec.CacheKeyTtlSeconds) * time.Second).String()
	}
	if spec.CacheTimestampsTtlSeconds != 0 {
		cache["timestamps_ttl"] = (time.Duration(spec.CacheTimestampsTtlSeconds) * time.Second).String()
	}
	if len(cache) > 0 {
		x.setting(x.rill, path, "cache", cache)
	}

	if len(spec.QueryAttributes) > 0 {
		x.issues = append(x.issues, Issue{Code: CodeSettingNotExported, Severity: SeverityWarning, Path: path, Action: ActionLost, Message: "`query_attributes` are not exported: they are templated with the querying user's attributes and can act as access policies"})
	}
	if len(spec.SecurityRules) > 0 {
		x.issues = append(x.issues, Issue{Code: CodeSecurityNotExported, Severity: SeverityInfo, Path: path, Action: ActionLost, Message: "the metrics view's security policy is not exported; attach one to the importing project"})
	}
}

// rillElement keeps a dimension or measure that Ossie cannot express only in the dataset's RILL extension, under list ("dimensions" or "measures").
func (x *viewExporter) rillElement(list, name string, def map[string]any, reason string) {
	items, _ := x.rill[list].([]any)
	x.rill[list] = append(items, def)
	path := DatasetPath(x.v.Name) + ".nonportable_extensions[" + VendorRill + "]." + list + "[" + name + "]"
	x.issues = append(x.issues, Issue{Code: CodeNotPortable, Severity: SeverityWarning, Path: path, Action: ActionKept, Message: fmt.Sprintf("the %s %s; Ossie cannot express it with the same values, so it %s", strings.TrimSuffix(list, "s"), reason, keptInRillExtension)})
}

// setting records a Rill-only setting in an element's RILL extension data and reports it as not portable.
func (x *viewExporter) setting(data map[string]any, path, key string, val any) {
	data[key] = val
	x.issues = append(x.issues, Issue{Code: CodeNotPortable, Severity: SeverityWarning, Path: path, Action: ActionKept, Message: fmt.Sprintf("`%s` has no Ossie counterpart and %s", key, keptInRillExtension)})
}

// extensions returns an element's nonportable extensions: its RILL extension, if it has data,
// followed by the foreign extensions of its counterpart in the source document.
func (x *viewExporter) extensions(rill map[string]any, foreign []NonportableExtension, path string) []NonportableExtension {
	var res []NonportableExtension
	if len(rill) > 0 {
		rill["_v"] = rillExtensionVersion
		res = append(res, NonportableExtension{VendorName: VendorRill, Data: rill})
	}
	for _, e := range foreign {
		if strings.EqualFold(e.VendorName, VendorRill) {
			continue
		}
		res = append(res, e)
		x.issues = append(x.issues, Issue{Code: CodeExtensionPreserved, Severity: SeverityInfo, Path: path, Action: ActionKept, Message: fmt.Sprintf("the %s extension of the source document is exported again unchanged", e.VendorName)})
	}
	return res
}

// sourceField returns the field of the source document's dataset with the given name, if any.
func (x *viewExporter) sourceField(name string) *Field {
	if x.srcDataset == nil {
		return nil
	}
	for i := range x.srcDataset.Fields {
		if strings.EqualFold(x.srcDataset.Fields[i].Name, name) {
			return &x.srcDataset.Fields[i]
		}
	}
	return nil
}

// sourceMetric returns the metric of the source document with the given name: a metric of its dataset when datasetScoped, else a model-scoped metric.
func (x *viewExporter) sourceMetric(name string, datasetScoped bool) *Metric {
	var metrics []Metric
	switch {
	case datasetScoped && x.srcDataset != nil:
		metrics = x.srcDataset.Metrics
	case !datasetScoped && x.srcModel != nil:
		metrics = x.srcModel.Metrics
	}
	for i := range metrics {
		if strings.EqualFold(metrics[i].Name, name) {
			return &metrics[i]
		}
	}
	return nil
}

// selectorYAML writes a field selector, or a list of names when there is no selector, as YAML.
// Names the caller cannot access are left out, so the export does not reveal them.
func (x *viewExporter) selectorYAML(sel *runtimev1.FieldSelector, names []string, visible func(string) bool) any {
	visibleNames := func(names []string) []any {
		res := []any{}
		for _, n := range names {
			if visible(n) {
				res = append(res, n)
			}
		}
		return res
	}
	if sel == nil {
		if len(names) == 0 {
			return nil
		}
		return visibleNames(names)
	}
	var res any
	switch s := sel.Selector.(type) {
	case *runtimev1.FieldSelector_All:
		res = "*"
	case *runtimev1.FieldSelector_Fields:
		res = visibleNames(s.Fields.GetValues())
	case *runtimev1.FieldSelector_Regex:
		res = map[string]any{"regex": s.Regex}
	case *runtimev1.FieldSelector_DuckdbExpression:
		res = map[string]any{"expr": s.DuckdbExpression}
	default:
		return nil
	}
	if sel.Invert {
		return map[string]any{"exclude": res}
	}
	return res
}

func (x *viewExporter) hasDimension(name string) bool {
	return x.dims[strings.ToLower(name)]
}

func (x *viewExporter) hasMeasure(name string) bool {
	_, ok := x.measures[strings.ToLower(name)]
	return ok
}

// colKey returns the key under which a column name is looked up.
// ClickHouse identifiers are case-sensitive; the other engines Rill supports match unquoted identifiers regardless of case.
func (x *viewExporter) colKey(name string) string {
	if strings.EqualFold(x.v.Dialect, DialectClickHouse) {
		return name
	}
	return strings.ToLower(name)
}

// info reports an element that maps cleanly.
func (x *viewExporter) info(path, msg string, args ...any) {
	x.issues = append(x.issues, Issue{Code: CodeMapped, Severity: SeverityInfo, Path: path, Action: ActionKept, Message: fmt.Sprintf(msg, args...)})
}

// setRillData sets a key in the data of the RILL extension among exts, adding the extension if there is none.
func setRillData(exts []NonportableExtension, key string, val any) []NonportableExtension {
	for _, e := range exts {
		if e.VendorName == VendorRill {
			e.Data[key] = val
			return exts
		}
	}
	return append([]NonportableExtension{{VendorName: VendorRill, Data: map[string]any{"_v": rillExtensionVersion, key: val}}}, exts...)
}

// dimensionYAML writes a dimension as metrics view YAML.
func dimensionYAML(d *runtimev1.MetricsViewSpec_Dimension) map[string]any {
	y := map[string]any{"name": d.Name}
	if d.DisplayName != "" {
		y["display_name"] = d.DisplayName
	}
	if d.Description != "" {
		y["description"] = d.Description
	}
	if d.Expression != "" {
		y["expression"] = d.Expression
	} else if d.Column != "" {
		y["column"] = d.Column
	}
	if t := dimensionTypeYAML(d); t != "" {
		y["type"] = t
	}
	if d.Unnest {
		y["unnest"] = true
	}
	if d.Uri != "" {
		y["uri"] = d.Uri
	}
	if d.LookupTable != "" {
		y["lookup_table"] = d.LookupTable
		y["lookup_key_column"] = d.LookupKeyColumn
		y["lookup_value_column"] = d.LookupValueColumn
		if d.LookupDefaultExpression != "" {
			y["lookup_default_expression"] = d.LookupDefaultExpression
		}
		if d.LookupGroupByKey != nil {
			y["lookup_group_by_key"] = *d.LookupGroupByKey
		}
	}
	if def := defaultDimensionGrain(typeCode(d.DataType)); d.SmallestTimeGrain != runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED && d.SmallestTimeGrain != def {
		y["smallest_time_grain"] = timeGrainYAML(d.SmallestTimeGrain)
	}
	if len(d.Tags) > 0 {
		y["tags"] = stringsToAny(d.Tags)
	}
	return y
}

// dimensionTypeYAML returns the dimension's YAML `type` when Rill would not infer it from the data type, or "".
func dimensionTypeYAML(d *runtimev1.MetricsViewSpec_Dimension) string {
	code := typeCode(d.DataType)
	switch d.Type {
	case runtimev1.MetricsViewSpec_DIMENSION_TYPE_GEOSPATIAL:
		if code != runtimev1.Type_CODE_POINT && code != runtimev1.Type_CODE_POLYGON {
			return "geo"
		}
	case runtimev1.MetricsViewSpec_DIMENSION_TYPE_CATEGORICAL:
		if code == runtimev1.Type_CODE_TIMESTAMP || code == runtimev1.Type_CODE_TIME {
			return "categorical"
		}
	}
	return ""
}

// measureYAML writes a measure as metrics view YAML.
func measureYAML(m *runtimev1.MetricsViewSpec_Measure) map[string]any {
	y := map[string]any{"name": m.Name}
	if m.DisplayName != "" {
		y["display_name"] = m.DisplayName
	}
	if m.Description != "" {
		y["description"] = m.Description
	}
	switch m.Type {
	case runtimev1.MetricsViewSpec_MEASURE_TYPE_DERIVED:
		y["type"] = "derived"
	case runtimev1.MetricsViewSpec_MEASURE_TYPE_TIME_COMPARISON:
		y["type"] = "time_comparison"
	}
	y["expression"] = m.Expression
	if m.Window != nil {
		w := map[string]any{"partition": m.Window.Partition}
		if len(m.Window.OrderBy) > 0 {
			w["order"] = selectorsYAML(m.Window.OrderBy)
		}
		if m.Window.FrameExpression != "" {
			w["frame"] = m.Window.FrameExpression
		}
		y["window"] = w
	}
	if len(m.PerDimensions) > 0 {
		y["per"] = selectorsYAML(m.PerDimensions)
	}
	if len(m.RequiredDimensions) > 0 || len(m.ReferencedMeasures) > 0 {
		requires := selectorsYAML(m.RequiredDimensions)
		for _, r := range m.ReferencedMeasures {
			requires = append(requires, r)
		}
		y["requires"] = requires
	}
	if m.FormatPreset != "" {
		y["format_preset"] = m.FormatPreset
	}
	if m.FormatD3 != "" {
		y["format_d3"] = m.FormatD3
	}
	if m.FormatD3Locale != nil {
		y["format_d3_locale"] = m.FormatD3Locale.AsMap()
	}
	if m.ValidPercentOfTotal {
		y["valid_percent_of_total"] = true
	}
	if m.TreatNullsAs != "" {
		y["treat_nulls_as"] = m.TreatNullsAs
	}
	if m.LowerIsBetter {
		y["lower_is_better"] = true
	}
	if m.ExactExpression != "" {
		y["exact_expression"] = m.ExactExpression
	}
	if len(m.Tags) > 0 {
		y["tags"] = stringsToAny(m.Tags)
	}
	return y
}

// selectorsYAML writes dimension selectors as YAML: a name, or a name with a time grain.
// Descending order cannot be written in YAML, so it is not exported.
func selectorsYAML(sels []*runtimev1.MetricsViewSpec_DimensionSelector) []any {
	res := make([]any, 0, len(sels))
	for _, s := range sels {
		if s.TimeGrain == runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED {
			res = append(res, s.Name)
		} else {
			res = append(res, map[string]any{"name": s.Name, "time_grain": timeGrainYAML(s.TimeGrain)})
		}
	}
	return res
}

// addTableYAML adds the YAML keys that reference a table or model.
func addTableYAML(y map[string]any, connector, model, database, schema, table string) {
	if connector != "" {
		y["connector"] = connector
	}
	if model != "" {
		y["model"] = model
		return
	}
	if database != "" {
		y["database"] = database
	}
	if schema != "" {
		y["database_schema"] = schema
	}
	if table != "" {
		y["table"] = table
	}
}

// timeGrainYAML writes a time grain as metrics view YAML.
func timeGrainYAML(tg runtimev1.TimeGrain) string {
	switch tg {
	case runtimev1.TimeGrain_TIME_GRAIN_5_MINUTE:
		return "5m"
	case runtimev1.TimeGrain_TIME_GRAIN_10_MINUTE:
		return "10m"
	case runtimev1.TimeGrain_TIME_GRAIN_15_MINUTE:
		return "15m"
	case runtimev1.TimeGrain_TIME_GRAIN_30_MINUTE:
		return "30m"
	case runtimev1.TimeGrain_TIME_GRAIN_2_HOUR:
		return "2h"
	case runtimev1.TimeGrain_TIME_GRAIN_3_HOUR:
		return "3h"
	case runtimev1.TimeGrain_TIME_GRAIN_4_HOUR:
		return "4h"
	case runtimev1.TimeGrain_TIME_GRAIN_6_HOUR:
		return "6h"
	case runtimev1.TimeGrain_TIME_GRAIN_8_HOUR:
		return "8h"
	case runtimev1.TimeGrain_TIME_GRAIN_12_HOUR:
		return "12h"
	}
	return strings.ToLower(strings.TrimPrefix(tg.String(), "TIME_GRAIN_"))
}

// defaultDimensionGrain returns the smallest time grain Rill applies to a dimension of the given type when none is set.
func defaultDimensionGrain(code runtimev1.Type_Code) runtimev1.TimeGrain {
	switch code {
	case runtimev1.Type_CODE_TIMESTAMP:
		return runtimev1.TimeGrain_TIME_GRAIN_SECOND
	case runtimev1.Type_CODE_DATE:
		return runtimev1.TimeGrain_TIME_GRAIN_DAY
	}
	return runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED
}

// dataTypeOf maps a Rill type to an Ossie data type, or returns "" when the type is unknown.
func dataTypeOf(t *runtimev1.Type, dialect string) DataType {
	switch typeCode(t) {
	case runtimev1.Type_CODE_UNSPECIFIED:
		return ""
	case runtimev1.Type_CODE_BOOL:
		return DataTypeBoolean
	case runtimev1.Type_CODE_INT8, runtimev1.Type_CODE_INT16, runtimev1.Type_CODE_INT32, runtimev1.Type_CODE_INT64, runtimev1.Type_CODE_INT128, runtimev1.Type_CODE_INT256,
		runtimev1.Type_CODE_UINT8, runtimev1.Type_CODE_UINT16, runtimev1.Type_CODE_UINT32, runtimev1.Type_CODE_UINT64, runtimev1.Type_CODE_UINT128, runtimev1.Type_CODE_UINT256:
		return DataTypeInteger
	case runtimev1.Type_CODE_FLOAT32, runtimev1.Type_CODE_FLOAT64:
		return DataTypeFloat
	case runtimev1.Type_CODE_DECIMAL:
		return DataTypeDecimal
	case runtimev1.Type_CODE_STRING:
		return DataTypeString
	case runtimev1.Type_CODE_DATE:
		return DataTypeDate
	case runtimev1.Type_CODE_TIME:
		return DataTypeTime
	case runtimev1.Type_CODE_TIMESTAMP:
		return timestampDataType(t.RawType, dialect)
	}
	return DataTypeOpaque
}

// timestampDataType tells timestamps with and without a time zone apart from the engine's raw type name.
// It returns "" when the engine or the raw type does not tell.
func timestampDataType(raw, dialect string) DataType {
	raw = strings.ToUpper(raw)
	switch strings.ToUpper(dialect) {
	case DialectDuckDB, DialectPostgres:
		switch {
		case strings.Contains(raw, "WITHOUT TIME ZONE"):
			return DataTypeDateTime
		case strings.Contains(raw, "TIME ZONE"), strings.HasPrefix(raw, "TIMESTAMPTZ"):
			return DataTypeDateTimeTz
		case strings.HasPrefix(raw, "TIMESTAMP"):
			return DataTypeDateTime
		}
	case DialectClickHouse:
		// ClickHouse DateTime and DateTime64 values are instants, shown in a column or server time zone.
		if strings.Contains(raw, "DATETIME") {
			return DataTypeDateTimeTz
		}
	case DialectSnowflake:
		switch {
		case strings.Contains(raw, "NTZ"):
			return DataTypeDateTime
		case strings.Contains(raw, "TZ"):
			return DataTypeDateTimeTz
		case strings.HasPrefix(raw, "TIMESTAMP"), strings.HasPrefix(raw, "DATETIME"):
			return DataTypeDateTime
		}
	}
	return ""
}

func typeCode(t *runtimev1.Type) runtimev1.Type_Code {
	if t == nil {
		return runtimev1.Type_CODE_UNSPECIFIED
	}
	return t.Code
}

func stringsToAny(ss []string) []any {
	res := make([]any, len(ss))
	for i, s := range ss {
		res[i] = s
	}
	return res
}

func ptr[T any](v T) *T {
	return &v
}

// claimName marks name as taken and returns it.
// If the name is taken already, it claims the name with the first free numeric suffix instead.
// Names are compared case-insensitively.
func claimName(taken map[string]bool, name string) string {
	res := name
	for i := 2; taken[strings.ToLower(res)]; i++ {
		res = fmt.Sprintf("%s_%d", name, i)
	}
	taken[strings.ToLower(res)] = true
	return res
}
