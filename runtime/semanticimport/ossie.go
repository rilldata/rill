package semanticimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/rilldata/rill/runtime/pkg/ossie"
)

// OssieCommand is the command recorded in the header of files generated from Ossie documents.
const OssieCommand = "rill semantic import ossie"

// OssieOptions configures FromOssie.
type OssieOptions struct {
	// Source is the document's path relative to the project root, with forward slashes. It is recorded in provenance.
	Source string
	// SHA256 is the hex SHA-256 of the document's bytes. It is recorded in provenance.
	SHA256 string
	// Connector is written as every metrics view's `connector`. When empty, the project's default OLAP connector is used.
	Connector string
	// Dialect is the Ossie dialect token of the target engine, such as DUCKDB (see DialectForDriver).
	// Expression variants labelled with it are preferred over portable ones.
	Dialect string
	// ConnectorDialect returns the dialect token of a connector named by a RILL extension, which applies when Connector is empty.
	// When nil, or when it returns "", Dialect applies.
	ConnectorDialect func(connector string) string
	// Timeseries names the field to use as the time dimension of every metrics view that has it.
	Timeseries string
	// Prefix is prepended to every metrics view name.
	Prefix string
	// GeneratorVersion is the Rill version recorded in provenance.
	GeneratorVersion string
}

// DialectForDriver returns the Ossie dialect token of a Rill connector driver, or "" if there is none.
func DialectForDriver(driver string) string {
	switch strings.ToLower(driver) {
	case "duckdb", "motherduck":
		return ossie.DialectDuckDB
	case "clickhouse":
		return ossie.DialectClickHouse
	case "snowflake":
		return ossie.DialectSnowflake
	case "bigquery":
		return ossie.DialectBigQuery
	case "databricks":
		return ossie.DialectDatabricks
	case "postgres":
		return ossie.DialectPostgres
	case "redshift":
		return ossie.DialectRedshift
	case "athena", "trino":
		return ossie.DialectTrino
	case "druid", "pinot", "starrocks", "mysql":
		return strings.ToUpper(driver)
	}
	return ""
}

// FromOssie converts a parsed Ossie document into metrics views, one per dataset.
// It returns the document's issues together with an issue for every element of the model, sorted,
// so the result accounts for the whole document (see the README).
// The returned model is nil if the document could not be read.
func FromOssie(doc *ossie.Document, opts *OssieOptions) (*Model, []ossie.Issue) {
	issues := slices.Clone(doc.Issues)
	if doc.Model == nil {
		ossie.SortIssues(issues)
		return nil, issues
	}
	c := &converter{
		opts:               opts,
		doc:                doc,
		m:                  doc.Model,
		modelMetrics:       make(map[string]*metric),
		viewNames:          nameSet{},
		labelIsDisplayName: doc.Producer == ossie.ProducerDBT || doc.Producer == ossie.ProducerDBTConverter,
	}
	res := c.convert()
	issues = append(issues, c.issues...)
	ossie.SortIssues(issues)
	return res, issues
}

// converter holds the state of one FromOssie conversion.
type converter struct {
	opts   *OssieOptions
	doc    *ossie.Document
	m      *ossie.Model
	issues []ossie.Issue
	// modelTextRefused is set when the model's own text contains template syntax, so its description and instructions are not used.
	modelTextRefused bool
	datasets         []*dataset
	// metrics lists dataset-scoped metrics (by dataset) and then model-scoped metrics, in document order.
	metrics            []*metric
	modelMetrics       map[string]*metric
	viewNames          nameSet
	labelIsDisplayName bool
	timeseriesMatched  bool
}

type dataset struct {
	src  *ossie.Dataset
	path string
	// dialect is the dialect token of the metrics view's engine.
	dialect string
	// view is nil when the dataset is refused.
	view    *MetricsView
	fields  []*field
	metrics []*metric
	// names holds the lowercase names used by the view's dimensions and measures.
	names nameSet
	// renamed maps Rill names to the Ossie names they were derived from, when they differ.
	renamed map[string]string
	// issues are reported only if the view is generated, because they describe elements carried over into it.
	issues []ossie.Issue
}

type field struct {
	ds   *dataset
	src  *ossie.Field
	path string
	// sql is the chosen expression without `source.` qualifiers. It is empty when the field is refused.
	sql string
	// column is set when the expression is a single column, with quoted is true if it was quoted.
	column  string
	quoted  bool
	dialect string
	// used is set when an imported metric references the field.
	used bool
	// dim is the dimension made from the field, if any.
	dim *Dimension
}

type metric struct {
	// scope is the dataset of a dataset-scoped metric, and nil for a model-scoped metric.
	scope   *dataset
	src     *ossie.Metric
	path    string
	state   int
	failed  bool
	home    *dataset
	pieces  []piece
	refs    []*metric
	derived bool
	dialect string
	measure *Measure
}

const (
	unresolved = iota
	resolving
	resolved
)

// piece is part of a rewritten expression: text, or a reference to a field or a metric.
type piece struct {
	text   string
	field  *field
	metric *metric
}

func (c *converter) convert() *Model {
	c.checkModelText()
	for i := range c.m.Datasets {
		c.addDataset(&c.m.Datasets[i])
	}
	for i := range c.m.Metrics {
		mt := &c.m.Metrics[i]
		m := &metric{src: mt, path: ossie.MetricPath(mt.Name)}
		c.metrics = append(c.metrics, m)
		if _, ok := c.modelMetrics[mt.Name]; !ok {
			c.modelMetrics[mt.Name] = m
		}
	}
	for _, m := range c.metrics {
		c.resolve(m)
	}
	for _, m := range c.metrics {
		c.addMeasure(m)
	}
	for _, m := range c.metrics {
		if m.measure != nil {
			c.renderMeasure(m)
		}
	}
	for _, ds := range c.datasets {
		c.addDimensions(ds)
	}
	for _, ds := range c.datasets {
		c.applyRillExtension(ds)
		c.setTimeseries(ds)
	}
	if c.opts.Timeseries != "" && !c.timeseriesMatched {
		c.issues = append(c.issues, ossie.Issue{
			Code:     ossie.CodeTimeseriesNotSet,
			Severity: ossie.SeverityWarning,
			Action:   ossie.ActionLost,
			Message:  fmt.Sprintf("the timeseries %q does not name a dimension of any dataset", c.opts.Timeseries),
		})
	}
	c.reportModel()

	res := &Model{Name: normalizeName(c.m.Name)}
	for _, ds := range c.datasets {
		if ds.view == nil {
			continue
		}
		if len(ds.view.Measures) == 0 {
			c.issues = append(c.issues, ossie.Issue{
				Code:     ossie.CodeNoMeasures,
				Severity: ossie.SeverityWarning,
				Path:     ds.path,
				Action:   ossie.ActionLost,
				Message:  fmt.Sprintf("the dataset has no metrics that could be imported, and a metrics view needs at least one measure, so it is not imported (fields: %d)", len(ds.fields)),
			})
			continue
		}
		c.issues = append(c.issues, ds.issues...)
		c.issues = append(c.issues, ossie.Issue{
			Code:     ossie.CodeMapped,
			Severity: ossie.SeverityInfo,
			Path:     ds.path,
			Action:   ossie.ActionKept,
			Message:  fmt.Sprintf("metrics view %q over %s", ds.view.Name, ds.src.Source),
		})
		ds.view.Metadata = map[string]string{
			"ossie_source":      c.opts.Source,
			"ossie_sha256":      c.opts.SHA256,
			"ossie_version":     c.doc.DeclaredVersion,
			modelMetadataKey:    c.m.Name,
			"ossie_dataset":     ds.src.Name,
			"generator_version": c.opts.GeneratorVersion,
		}
		if len(ds.renamed) > 0 {
			names, err := json.Marshal(ds.renamed)
			if err == nil {
				ds.view.Metadata["ossie_names"] = string(names)
			}
		}
		res.MetricsViews = append(res.MetricsViews, ds.view)
	}
	return res
}

// checkModelText refuses the model's own text (description, AI context, extensions) if it contains template syntax.
func (c *converter) checkModelText() {
	own := *c.m
	own.Datasets, own.Metrics, own.Relationships = nil, nil, nil
	if hasTemplate(own) {
		c.modelTextRefused = true
		c.issues = append(c.issues, templateIssue("", "the model's description, AI context and extensions"))
	}
}

func (c *converter) addDataset(src *ossie.Dataset) {
	ds := &dataset{src: src, path: ossie.DatasetPath(src.Name), dialect: c.opts.Dialect, names: nameSet{}, renamed: map[string]string{}}
	c.datasets = append(c.datasets, ds)
	for i := range src.Fields {
		f := &src.Fields[i]
		ds.fields = append(ds.fields, &field{ds: ds, src: f, path: ossie.FieldPath(src.Name, f.Name)})
	}
	for i := range src.Metrics {
		mt := &src.Metrics[i]
		m := &metric{scope: ds, src: mt, path: ossie.DatasetMetricPath(src.Name, mt.Name)}
		ds.metrics = append(ds.metrics, m)
		c.metrics = append(c.metrics, m)
	}

	own := *src
	own.Fields, own.Metrics = nil, nil
	if hasTemplate(own) {
		c.issues = append(c.issues, templateIssue(ds.path, "the dataset's source, description, AI context or extensions"))
		return
	}
	parts, err := ossie.SplitSource(src.Source)
	if err != nil {
		msg := fmt.Sprintf("source %q is not a table reference (%v), so the dataset is not imported", truncate(src.Source, 80), err)
		if errors.Is(err, ossie.ErrSourceIsQuery) {
			msg = "source is a SQL query, which Rill can't import as a table: only table references of the form [database.][schema.]table are supported, so the dataset is not imported"
		}
		c.issues = append(c.issues, ossie.Issue{
			Code:     ossie.CodeSourceRefused,
			Severity: ossie.SeverityError,
			Path:     ds.path,
			Action:   ossie.ActionRefused,
			Message:  fmt.Sprintf("%s (fields: %d, metrics: %d)", msg, len(src.Fields), len(src.Metrics)),
		})
		return
	}

	name := c.opts.Prefix + normalizeName(src.Name)
	view := &MetricsView{Name: c.viewNames.claim(name), Connector: c.opts.Connector}
	// A RILL extension can name the connector, which decides the dialect, so it applies before expressions are chosen.
	if conn, ok := c.rillExtension(nil, ds.path, src.NonportableExtensions)["connector"].(string); ok && conn != "" {
		if c.opts.Connector != "" {
			ds.issues = append(ds.issues, ossie.Issue{
				Code:     ossie.CodeMetadataNotApplied,
				Severity: ossie.SeverityInfo,
				Path:     ds.path,
				Action:   ossie.ActionLost,
				Message:  fmt.Sprintf("the RILL extension's connector %q is replaced by the import's connector %q", conn, c.opts.Connector),
			})
		} else {
			view.Connector = conn
			if c.opts.ConnectorDialect != nil {
				if d := c.opts.ConnectorDialect(conn); d != "" {
					ds.dialect = d
				}
			}
		}
	}
	if view.Name != name {
		ds.issues = append(ds.issues, conflictIssue(ds.path, name, view.Name, "metrics view"))
	}
	view.Table = parts[len(parts)-1]
	if len(parts) >= 2 {
		view.DatabaseSchema = parts[len(parts)-2]
	}
	if len(parts) == 3 {
		view.Database = parts[0]
	}
	if normalizeName(src.Name) != src.Name {
		view.DisplayName = src.Name
	}

	view.Description = src.Description
	if view.Description == "" && len(c.m.Datasets) == 1 && !c.modelTextRefused {
		view.Description = c.m.Description
	}
	var instructions []string
	if c.m.AIContext != nil && !c.modelTextRefused {
		instructions = append(instructions, aiInstructions(c.m.AIContext))
	}
	if src.AIContext != nil {
		instructions = append(instructions, aiInstructions(src.AIContext))
		view.Description = c.appendAIContext(&ds.issues, ds.path, view.Description, src.AIContext, false)
	}
	view.AIInstructions = strings.Join(slices.DeleteFunc(instructions, func(s string) bool { return s == "" }), "\n\n")

	if len(src.PrimaryKey) > 0 || len(src.UniqueKeys) > 0 {
		ds.issues = append(ds.issues, ossie.Issue{
			Code:     ossie.CodeMetadataNotApplied,
			Severity: ossie.SeverityInfo,
			Path:     ds.path,
			Action:   ossie.ActionLost,
			Message:  "primary and unique keys are not applied: metrics views do not declare keys",
		})
	}
	c.reportExtensions(&ds.issues, ds.path, src.NonportableExtensions)
	ds.view = view

	for _, f := range ds.fields {
		c.prepareField(f)
	}
}

// prepareField chooses a field's expression and checks it.
func (c *converter) prepareField(f *field) {
	if hasTemplate(f.src) {
		c.issues = append(c.issues, templateIssue(f.path, "the field"))
		return
	}
	sql, dialect, ok := pickExpression(&f.src.Expression, f.ds.dialect)
	if !ok {
		c.issues = append(c.issues, dialectIssue(f.path, &f.src.Expression, f.ds.dialect))
		return
	}
	toks, err := ossie.Tokenize(sql)
	if err != nil {
		c.issues = append(c.issues, unsupportedIssue(f.path, fmt.Sprintf("the expression cannot be read: %v", err)))
		return
	}
	if hasKeyword(toks, "OVER") {
		c.issues = append(c.issues, unsupportedIssue(f.path, "window functions (OVER) are not supported in dimensions"))
		return
	}
	toks = stripSourceQualifier(toks)
	f.sql = strings.TrimSpace(joinTokens(toks))
	f.dialect = dialect
	if t, ok := singleIdentifier(toks); ok {
		f.column = t.Name()
		f.quoted = t.Kind == ossie.TokenQuotedIdent
	}
}

// resolve rewrites a metric's expression, resolves the fields and metrics it references, and decides which dataset it belongs to.
func (c *converter) resolve(m *metric) {
	if m.state != unresolved {
		return
	}
	m.state = resolving
	defer func() { m.state = resolved }()

	if m.scope != nil && m.scope.view == nil {
		// The dataset's own issue covers its metrics.
		m.failed = true
		return
	}
	if hasTemplate(m.src) {
		m.failed = true
		c.issues = append(c.issues, templateIssue(m.path, "the metric"))
		return
	}
	// Model-scoped metrics have no dataset yet, so any dataset's dialect is acceptable, the default one first.
	targets := []string{c.opts.Dialect}
	if m.scope != nil {
		targets = []string{m.scope.dialect}
	} else {
		for _, ds := range c.datasets {
			if !slices.Contains(targets, ds.dialect) {
				targets = append(targets, ds.dialect)
			}
		}
	}
	sql, dialect, ok := pickExpression(&m.src.Expression, targets...)
	if !ok {
		m.failed = true
		c.issues = append(c.issues, dialectIssue(m.path, &m.src.Expression, targets[0]))
		return
	}
	r, home, ok := c.place(m, sql)
	if !ok {
		return
	}
	// A model-scoped metric's expression was picked before its dataset was known,
	// and the dataset can be on a connector with another dialect, so use the expression for that dialect.
	if m.scope == nil {
		homeSQL, homeDialect, found := pickExpression(&m.src.Expression, home.dialect)
		if !found {
			m.failed = true
			c.issues = append(c.issues, dialectIssue(m.path, &m.src.Expression, home.dialect))
			return
		}
		if homeSQL != sql {
			var again *dataset
			if r, again, ok = c.place(m, homeSQL); !ok {
				return
			}
			if again != home {
				c.fail(m, ossie.CodeExpressionUnsupported, ossie.ActionRefused, fmt.Sprintf("the metric's expression for %s uses another dataset than the one it was placed on", homeDialect))
				return
			}
		}
		dialect = homeDialect
	}
	m.home = home

	if len(r.metrics) > 0 {
		if len(r.fields) == 0 && !r.columns {
			m.derived = true
		} else {
			// Mixing column aggregates with metric references: inline the referenced metrics, which works only for simple ones.
			for _, ref := range r.metrics {
				if ref.derived {
					c.fail(m, ossie.CodeExpressionUnsupported, ossie.ActionRefused, fmt.Sprintf("the metric aggregates columns and also uses %s, which is computed from other metrics", ref.path))
					return
				}
			}
		}
	}
	m.pieces, m.refs, m.dialect = r.pieces, r.metrics, dialect
	for _, f := range r.fields {
		f.used = true
	}
}

// place rewrites a metric's expression and finds the dataset whose metrics view the metric belongs to.
// It reports why the metric cannot be imported and returns false if there is none.
func (c *converter) place(m *metric, sql string) (*rewritten, *dataset, bool) {
	r, err := c.rewrite(sql, m.scope)
	if err != nil {
		c.fail(m, ossie.CodeExpressionUnsupported, ossie.ActionRefused, fmt.Sprintf("the expression cannot be read: %v", err))
		return nil, nil, false
	}
	if r.window {
		c.fail(m, ossie.CodeExpressionUnsupported, ossie.ActionRefused, "window functions (OVER) are not supported in measures")
		return nil, nil, false
	}
	if len(r.unresolved) > 0 {
		c.fail(m, ossie.CodeReferenceUnresolved, ossie.ActionRefused, fmt.Sprintf("the expression references %s, which the model does not define", strings.Join(r.unresolved, ", ")))
		return nil, nil, false
	}

	var home *dataset
	var touched []*dataset
	touch := func(ds *dataset) {
		if !slices.Contains(touched, ds) {
			touched = append(touched, ds)
		}
	}
	if m.scope != nil {
		touch(m.scope)
	}
	for _, f := range r.fields {
		if f.ds.view == nil || f.sql == "" {
			c.fail(m, ossie.CodeReferenceUnresolved, ossie.ActionLost, fmt.Sprintf("the metric uses %s, which is not imported", f.path))
			return nil, nil, false
		}
		touch(f.ds)
	}
	for _, ref := range r.metrics {
		if ref.state == resolving {
			c.fail(m, ossie.CodeReferenceUnresolved, ossie.ActionRefused, fmt.Sprintf("the metric has a circular reference through %s", ref.path))
			return nil, nil, false
		}
		c.resolve(ref)
		if ref.failed {
			c.fail(m, ossie.CodeReferenceUnresolved, ossie.ActionLost, fmt.Sprintf("the metric uses %s, which is not imported", ref.path))
			return nil, nil, false
		}
		touch(ref.home)
	}

	switch {
	case len(touched) > 1:
		names := make([]string, len(touched))
		for i, ds := range touched {
			names[i] = ds.src.Name
		}
		c.fail(m, ossie.CodeCrossDatasetMetric, ossie.ActionLost, fmt.Sprintf("the metric combines datasets %s; a metrics view reads one table, and relationships are not applied", strings.Join(names, ", ")))
		return nil, nil, false
	case len(touched) == 1:
		home = touched[0]
	case len(c.datasets) == 1:
		home = c.datasets[0]
	default:
		c.fail(m, ossie.CodeMetricUnplaced, ossie.ActionLost, "the metric references no dataset, and the model has several, so it has no metrics view to belong to")
		return nil, nil, false
	}
	if home.view == nil {
		c.fail(m, ossie.CodeReferenceUnresolved, ossie.ActionLost, fmt.Sprintf("the metric belongs to %s, which is not imported", home.path))
		return nil, nil, false
	}
	return r, home, true
}

func (c *converter) fail(m *metric, code ossie.Code, action ossie.Action, msg string) {
	m.failed = true
	c.issues = append(c.issues, ossie.Issue{Code: code, Severity: ossie.SeverityWarning, Path: m.path, Action: action, Message: msg})
}

// addMeasure names a resolved metric's measure and adds it to its metrics view.
// Measures are named before dimensions, so a dimension yields its name to a measure.
func (c *converter) addMeasure(m *metric) {
	if m.failed || m.home == nil {
		return
	}
	ds := m.home
	ext := c.rillExtension(&ds.issues, m.path, m.src.NonportableExtensions)

	original := m.src.Name
	if name, ok := ext["name"].(string); ok && name != "" {
		original = name
	}
	name := normalizeName(original)
	meas := &Measure{Name: ds.names.claim(name)}
	if meas.Name != name {
		ds.issues = append(ds.issues, conflictIssue(m.path, name, meas.Name, "measure"))
	}
	if meas.Name != m.src.Name {
		ds.renamed[meas.Name] = m.src.Name
	}
	meas.DisplayName = m.src.DisplayName
	if meas.DisplayName == "" && name != original {
		meas.DisplayName = original
	}
	meas.Description = m.src.Description
	if m.src.AIContext != nil {
		meas.Description = c.appendAIContext(&ds.issues, m.path, meas.Description, m.src.AIContext, true)
	}
	if em := m.src.ExtendedMetadata; em != nil {
		meas.LowerIsBetter = em.DesiredDirection == ossie.DesiredDirectionLowerIsBetter
		meas.Tags = slices.Clone(em.GroupLabels)
		if em.Hidden != nil && *em.Hidden {
			ds.issues = append(ds.issues, notAppliedIssue(m.path, "hidden"))
		}
	}
	c.applyExtensionKeys(&ds.issues, m.path, ext, meas, nil)
	c.reportExtensions(&ds.issues, m.path, m.src.NonportableExtensions)
	m.measure = meas
	ds.view.Measures = append(ds.view.Measures, meas)
}

// renderMeasure writes a measure's expression from the rewritten pieces, now that every measure has its final name.
func (c *converter) renderMeasure(m *metric) {
	m.measure.Expression = c.renderExpression(m)
	if m.derived {
		m.measure.Type = "derived"
		for _, ref := range m.refs {
			if !slices.Contains(m.measure.Requires, ref.measure.Name) {
				m.measure.Requires = append(m.measure.Requires, ref.measure.Name)
			}
		}
	}
	msg := fmt.Sprintf("measure %q in metrics view %q", m.measure.Name, m.home.view.Name)
	if m.derived {
		msg += fmt.Sprintf(", derived from %s", strings.Join(m.measure.Requires, ", "))
	}
	m.home.issues = append(m.home.issues, ossie.Issue{
		Code:     ossie.CodeMapped,
		Severity: ossie.SeverityInfo,
		Path:     m.path,
		Action:   ossie.ActionKept,
		Message:  fmt.Sprintf("%s (expression from %s)", msg, m.dialect),
	})
}

func (c *converter) renderExpression(m *metric) string {
	var b strings.Builder
	for _, p := range m.pieces {
		switch {
		case p.metric != nil && m.derived:
			b.WriteString(p.metric.measure.Name)
		case p.metric != nil:
			b.WriteString("(" + c.renderExpression(p.metric) + ")")
		case p.field != nil && p.field.column != "":
			b.WriteString(quoteIdentifier(p.field.column, p.field.quoted, p.field.ds.dialect))
		case p.field != nil:
			b.WriteString("(" + p.field.sql + ")")
		default:
			b.WriteString(p.text)
		}
	}
	return strings.TrimSpace(b.String())
}

// addDimensions turns a dataset's fields into dimensions.
// Fields with dimension metadata always become dimensions.
// Fields without it become dimensions too, unless metrics use them and their data type is numeric or unknown:
// those are facts, which are only inlined into the metrics.
func (c *converter) addDimensions(ds *dataset) {
	if ds.view == nil {
		return
	}
	for _, f := range ds.fields {
		if f.sql == "" {
			continue // Refused, and reported
		}
		// dbt's own export marks every dimension, writes each measure as a field without dimension metadata,
		// and repeats the measure's expression in its metrics; so only key fields (entities) without the metadata are dimensions.
		if f.src.Dimension == nil && c.doc.Producer == ossie.ProducerDBT && !c.isKeyField(ds, f) {
			ds.issues = append(ds.issues, ossie.Issue{
				Code:     ossie.CodeFieldInlined,
				Severity: ossie.SeverityInfo,
				Path:     f.path,
				Action:   ossie.ActionKept,
				Message:  "dbt exports measures as fields without dimension metadata and repeats their expressions in metrics, so the field is not a dimension",
			})
			continue
		}
		if f.src.Dimension == nil && f.used && !dimensionLike(f.src.DataType) {
			ds.issues = append(ds.issues, ossie.Issue{
				Code:     ossie.CodeFieldInlined,
				Severity: ossie.SeverityInfo,
				Path:     f.path,
				Action:   ossie.ActionKept,
				Message:  "the field has no dimension metadata and metrics use it, so it is inlined into their expressions instead of becoming a dimension",
			})
			continue
		}

		name := normalizeName(f.src.Name)
		dim := &Dimension{Name: ds.names.claim(name)}
		if dim.Name != name {
			ds.issues = append(ds.issues, conflictIssue(f.path, name, dim.Name, "dimension"))
		}
		if dim.Name != f.src.Name {
			ds.renamed[dim.Name] = f.src.Name
		}
		if f.column != "" {
			dim.Column = f.column
		} else {
			dim.Expression = f.sql
		}
		if f.src.IsTimeDimension() || (f.src.Dimension == nil && f.src.DataType.IsTemporal()) {
			dim.Type = "time"
		}
		dim.DisplayName = f.src.DisplayName
		if f.src.Label != "" {
			if c.labelIsDisplayName && dim.DisplayName == "" {
				dim.DisplayName = f.src.Label
			} else if !c.labelIsDisplayName {
				dim.Tags = append(dim.Tags, f.src.Label)
			}
		}
		if dim.DisplayName == "" && name != f.src.Name {
			dim.DisplayName = f.src.Name
		}
		dim.Description = f.src.Description
		if f.src.AIContext != nil {
			dim.Description = c.appendAIContext(&ds.issues, f.path, dim.Description, f.src.AIContext, true)
		}
		if em := f.src.ExtendedMetadata; em != nil {
			dim.Tags = append(dim.Tags, em.GroupLabels...)
			var hints []string
			if em.Hidden != nil && *em.Hidden {
				hints = append(hints, "hidden")
			}
			if em.DefaultAggregation != "" {
				hints = append(hints, "default_aggregation")
			}
			if em.DefaultTimeGranularity != "" {
				hints = append(hints, "default_time_granularity")
			}
			if len(hints) > 0 {
				ds.issues = append(ds.issues, notAppliedIssue(f.path, hints...))
			}
		}
		ext := c.rillExtension(&ds.issues, f.path, f.src.NonportableExtensions)
		c.applyExtensionKeys(&ds.issues, f.path, ext, nil, dim)
		c.reportExtensions(&ds.issues, f.path, f.src.NonportableExtensions)

		desc := fmt.Sprintf("column %q", dim.Column)
		if dim.Column == "" {
			desc = "expression"
		}
		ds.issues = append(ds.issues, ossie.Issue{
			Code:     ossie.CodeMapped,
			Severity: ossie.SeverityInfo,
			Path:     f.path,
			Action:   ossie.ActionKept,
			Message:  fmt.Sprintf("dimension %q with %s (expression from %s)", dim.Name, desc, f.dialect),
		})
		f.dim = dim
		ds.view.Dimensions = append(ds.view.Dimensions, dim)
	}
}

// setTimeseries chooses the metrics view's time dimension:
// the --timeseries flag, then a RILL extension, then dbt's agg_time_dimension, then the only time dimension.
func (c *converter) setTimeseries(ds *dataset) {
	if ds.view == nil {
		return
	}
	byName := func(name string) *Dimension {
		if name == "" {
			return nil
		}
		for _, f := range ds.fields {
			if f.dim != nil && strings.EqualFold(f.src.Name, name) {
				return f.dim
			}
		}
		for _, d := range ds.view.Dimensions {
			if strings.EqualFold(d.Name, name) {
				return d
			}
		}
		return nil
	}

	var chosen *Dimension
	if d := byName(c.opts.Timeseries); d != nil {
		chosen = d
		c.timeseriesMatched = true
	} else if d := byName(ds.view.TimeDimension); d != nil {
		chosen = d
	} else if d := byName(dbtAggTimeDimension(ds.src.NonportableExtensions)); d != nil {
		chosen = d
	}
	if chosen != nil {
		chosen.Type = "time"
		ds.view.TimeDimension = chosen.Name
		return
	}
	ds.view.TimeDimension = ""

	var times []string
	for _, d := range ds.view.Dimensions {
		if d.Type == "time" {
			times = append(times, d.Name)
		}
	}
	switch len(times) {
	case 0:
	case 1:
		ds.view.TimeDimension = times[0]
	default:
		ds.issues = append(ds.issues, ossie.Issue{
			Code:     ossie.CodeTimeseriesNotSet,
			Severity: ossie.SeverityInfo,
			Path:     ds.path,
			Action:   ossie.ActionApproximated,
			Message:  fmt.Sprintf("the dataset has several time dimensions (%s), so none is the primary one unless the timeseries is set", strings.Join(times, ", ")),
		})
	}
}

// reportModel reports the model-level elements that do not map onto a metrics view.
func (c *converter) reportModel() {
	if !c.modelTextRefused {
		if c.m.Description != "" && len(c.m.Datasets) > 1 {
			c.issues = append(c.issues, ossie.Issue{
				Code:     ossie.CodeMetadataNotApplied,
				Severity: ossie.SeverityInfo,
				Action:   ossie.ActionLost,
				Message:  "the model's description is not applied: there is no model-level object in Rill",
			})
		}
		if ai := c.m.AIContext; ai != nil && aiInstructions(ai) != "" {
			c.issues = append(c.issues, ossie.Issue{
				Code:     ossie.CodeMetadataApproximated,
				Severity: ossie.SeverityInfo,
				Action:   ossie.ActionApproximated,
				Message:  "the model's AI instructions are added to the ai_instructions of every metrics view",
			})
		}
		if ai := c.m.AIContext; ai != nil && (len(ai.Synonyms) > 0 || len(ai.Examples) > 0 || len(ai.Extra) > 0) {
			c.issues = append(c.issues, notAppliedIssue("", "ai_context synonyms, examples and other properties"))
		}
		ext := c.rillExtension(&c.issues, "", c.m.NonportableExtensions)
		for k := range ext {
			if k != "_v" {
				c.issues = append(c.issues, extensionKeyIssue("", k))
			}
		}
		c.reportExtensions(&c.issues, "", c.m.NonportableExtensions)
	}
	for i := range c.m.Relationships {
		r := &c.m.Relationships[i]
		path := ossie.RelationshipPath(r.Name)
		c.issues = append(c.issues, ossie.Issue{
			Code:     ossie.CodeRelationshipNotApplied,
			Severity: ossie.SeverityWarning,
			Path:     path,
			Action:   ossie.ActionLost,
			Message:  fmt.Sprintf("the join from %s to %s is not applied: a metrics view reads one table, so fields of %s cannot be used with metrics of %s", r.From, r.To, r.To, r.From),
		})
		c.reportExtensions(&c.issues, path, r.NonportableExtensions)
	}
}

// appendAIContext appends AI context that has no Rill property to a description, and reports it.
// When withInstructions is true, instructions are appended too (dimensions and measures have no ai_instructions).
func (c *converter) appendAIContext(issues *[]ossie.Issue, path, desc string, ai *ossie.AIContext, withInstructions bool) string {
	var parts, what []string
	if desc != "" {
		parts = append(parts, desc)
	}
	if text := aiInstructions(ai); withInstructions && text != "" {
		parts = append(parts, "AI instructions: "+text)
		what = append(what, "instructions")
	}
	if len(ai.Synonyms) > 0 {
		parts = append(parts, "Synonyms: "+strings.Join(ai.Synonyms, ", "))
		what = append(what, "synonyms")
	}
	if len(ai.Examples) > 0 {
		parts = append(parts, "Examples: "+strings.Join(ai.Examples, "; "))
		what = append(what, "examples")
	}
	if len(what) > 0 {
		*issues = append(*issues, ossie.Issue{
			Code:     ossie.CodeMetadataApproximated,
			Severity: ossie.SeverityInfo,
			Path:     path,
			Action:   ossie.ActionApproximated,
			Message:  fmt.Sprintf("AI context %s are appended to the description", strings.Join(what, " and ")),
		})
	}
	if len(ai.Extra) > 0 {
		keys := slices.Sorted(maps.Keys(ai.Extra))
		*issues = append(*issues, notAppliedIssue(path, "ai_context properties "+strings.Join(keys, ", ")))
	}
	return strings.Join(parts, "\n\n")
}

// reportExtensions reports foreign extensions, which are not interpreted but stay in the source document.
func (c *converter) reportExtensions(issues *[]ossie.Issue, path string, exts []ossie.NonportableExtension) {
	for _, e := range exts {
		if strings.EqualFold(e.VendorName, ossie.VendorRill) {
			continue
		}
		*issues = append(*issues, ossie.Issue{
			Code:     ossie.CodeExtensionPreserved,
			Severity: ossie.SeverityInfo,
			Path:     path,
			Action:   ossie.ActionKept,
			Message:  fmt.Sprintf("the %s extension is not interpreted; it stays in the source document named by metadata.ossie_source", e.VendorName),
		})
	}
}

// rewritten is a metric expression with its references resolved.
type rewritten struct {
	pieces     []piece
	fields     []*field
	metrics    []*metric
	columns    bool
	window     bool
	unresolved []string
}

func (r *rewritten) text(s string) {
	r.pieces = append(r.pieces, piece{text: s})
}

func (r *rewritten) field(f *field) {
	r.pieces = append(r.pieces, piece{field: f})
	if !slices.Contains(r.fields, f) {
		r.fields = append(r.fields, f)
	}
}

func (r *rewritten) metric(m *metric) {
	r.pieces = append(r.pieces, piece{metric: m})
	if !slices.Contains(r.metrics, m) {
		r.metrics = append(r.metrics, m)
	}
}

// rewrite tokenizes a metric expression and resolves its references to fields and metrics.
// scope is the dataset of a dataset-scoped metric, or nil for a model-scoped metric.
//
// Dataset-scoped metrics reference fields and metrics by bare name, and source columns as `source.column`.
// Model-scoped metrics reference them as `dataset.name`, and other model-scoped metrics by bare name.
// `AGG(x)` and `MEASURE(x)` reference metrics.
// Other identifiers, such as function names and columns, are kept as they are; columns are noted, because a derived measure cannot read them.
func (c *converter) rewrite(sql string, scope *dataset) (*rewritten, error) {
	toks, err := ossie.Tokenize(sql)
	if err != nil {
		return nil, err
	}
	next := func(i int) int {
		for j := i + 1; j < len(toks); j++ {
			if toks[j].Kind != ossie.TokenSpace && toks[j].Kind != ossie.TokenComment {
				return j
			}
		}
		return -1
	}
	prev := func(i int) int {
		for j := i - 1; j >= 0; j-- {
			if toks[j].Kind != ossie.TokenSpace && toks[j].Kind != ossie.TokenComment {
				return j
			}
		}
		return -1
	}
	isPunct := func(i int, s string) bool {
		return i >= 0 && toks[i].Kind == ossie.TokenPunct && toks[i].Text == s
	}
	isKeyword := func(i int, kw string) bool {
		return i >= 0 && toks[i].Kind == ossie.TokenIdent && strings.EqualFold(toks[i].Text, kw)
	}

	r := &rewritten{}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if !t.IsIdent() {
			r.text(t.Text)
			continue
		}
		upper := strings.ToUpper(t.Text)
		if t.Kind == ossie.TokenIdent && upper == "OVER" {
			r.window = true
		}
		p, n := prev(i), next(i)
		switch {
		// The tail of a longer dotted name, a keyword, a type name after AS, a sort modifier after NULLS,
		// an EXTRACT field, or an INTERVAL unit.
		case isPunct(p, "."),
			t.Kind == ossie.TokenIdent && sqlKeywords[upper],
			isKeyword(p, "AS"), isKeyword(p, "NULLS"),
			isPunct(p, "(") && isKeyword(prev(p), "EXTRACT"),
			p >= 0 && (toks[p].Kind == ossie.TokenString || toks[p].Kind == ossie.TokenNumber) && isKeyword(prev(p), "INTERVAL"):
			r.text(t.Text)
			continue
		}

		// Function calls, including the metric references AGG(x) and MEASURE(x).
		if t.Kind == ossie.TokenIdent && isPunct(n, "(") {
			if upper == "AGG" || upper == "MEASURE" {
				if qual, name, end, ok := parseReferenceArgument(toks, n, next); ok {
					if m := c.lookupMetricReference(scope, qual, name); m != nil {
						r.metric(m)
						i = end
						continue
					}
					r.unresolved = append(r.unresolved, strings.TrimSpace(joinTokens(toks[i:end+1])))
				}
			}
			r.text(t.Text)
			continue
		}

		// Qualified names.
		if isPunct(n, ".") {
			j := next(n)
			if j >= 0 && toks[j].IsIdent() && !isPunct(next(j), ".") {
				qual, name := t, toks[j]
				if scope != nil && t.Kind == ossie.TokenIdent && strings.EqualFold(t.Text, "source") {
					r.columns = true
					r.text(name.Text)
					i = j
					continue
				}
				if ds := c.lookupDataset(qual); ds != nil {
					if f := lookup(ds.fields, func(f *field) string { return f.src.Name }, name); f != nil {
						r.field(f)
						i = j
						continue
					}
					if m := lookup(ds.metrics, func(m *metric) string { return m.src.Name }, name); m != nil {
						r.metric(m)
						i = j
						continue
					}
					r.unresolved = append(r.unresolved, qual.Text+"."+name.Text)
				} else if scope == nil {
					r.unresolved = append(r.unresolved, qual.Text+"."+name.Text)
				}
			}
			r.text(t.Text)
			continue
		}

		// Bare names.
		if f, m := c.lookupBare(scope, t); f != nil {
			r.field(f)
		} else if m != nil {
			r.metric(m)
		} else {
			// dbt writes references through entities as entity__dimension, which only resolve with joins.
			if c.doc.Producer == ossie.ProducerDBT && strings.Contains(t.Name(), "__") {
				r.unresolved = append(r.unresolved, t.Text)
			}
			// Any other name that is not a keyword or a function is a column of the source.
			r.columns = true
			r.text(t.Text)
		}
	}
	return r, nil
}

// parseReferenceArgument parses the argument of AGG(...) or MEASURE(...) starting at the opening parenthesis:
// a name, optionally qualified, and the closing parenthesis.
func parseReferenceArgument(toks []ossie.Token, open int, next func(int) int) (qual, name ossie.Token, end int, ok bool) {
	i := next(open)
	if i < 0 || !toks[i].IsIdent() {
		return qual, name, 0, false
	}
	name = toks[i]
	j := next(i)
	if j >= 0 && toks[j].Kind == ossie.TokenPunct && toks[j].Text == "." {
		k := next(j)
		if k < 0 || !toks[k].IsIdent() {
			return qual, name, 0, false
		}
		qual, name = toks[i], toks[k]
		j = next(k)
	}
	if j < 0 || toks[j].Kind != ossie.TokenPunct || toks[j].Text != ")" {
		return qual, name, 0, false
	}
	return qual, name, j, true
}

func (c *converter) lookupDataset(t ossie.Token) *dataset {
	return lookup(c.datasets, func(ds *dataset) string { return ds.src.Name }, t)
}

// lookupMetricReference resolves the argument of AGG or MEASURE.
func (c *converter) lookupMetricReference(scope *dataset, qual, name ossie.Token) *metric {
	byName := func(ms []*metric) *metric {
		return lookup(ms, func(m *metric) string { return m.src.Name }, name)
	}
	switch {
	case qual.Text == "" && scope != nil:
		return byName(scope.metrics)
	case qual.Text == "":
		if m := byName(c.modelMetricList()); m != nil {
			return m
		}
		if len(c.datasets) == 1 {
			return byName(c.datasets[0].metrics)
		}
		return nil
	case scope != nil && qual.Kind == ossie.TokenIdent && strings.EqualFold(qual.Text, "source"):
		return byName(scope.metrics)
	}
	if ds := c.lookupDataset(qual); ds != nil {
		return byName(ds.metrics)
	}
	return nil
}

// lookupBare resolves a bare name to a field or a metric. Fields take precedence.
func (c *converter) lookupBare(scope *dataset, t ossie.Token) (*field, *metric) {
	fieldName := func(f *field) string { return f.src.Name }
	metricName := func(m *metric) string { return m.src.Name }
	if scope != nil {
		if f := lookup(scope.fields, fieldName, t); f != nil {
			return f, nil
		}
		return nil, lookup(scope.metrics, metricName, t)
	}
	if len(c.datasets) == 1 {
		if f := lookup(c.datasets[0].fields, fieldName, t); f != nil {
			return f, nil
		}
	}
	if m := lookup(c.modelMetricList(), metricName, t); m != nil {
		return nil, m
	}
	if len(c.datasets) == 1 {
		return nil, lookup(c.datasets[0].metrics, metricName, t)
	}
	// Producers such as dbt leave field names unqualified in model metrics.
	// A name that only one dataset's fields have is resolved to that field; an ambiguous one is left unresolved.
	var found *field
	for _, ds := range c.datasets {
		if f := lookup(ds.fields, fieldName, t); f != nil {
			if found != nil {
				return nil, nil
			}
			found = f
		}
	}
	return found, nil
}

func (c *converter) modelMetricList() []*metric {
	var res []*metric
	for _, m := range c.metrics {
		if m.scope == nil {
			res = append(res, m)
		}
	}
	return res
}

// lookup finds the item a token names: by exact name, or for unquoted identifiers, by the only case-insensitive match.
func lookup[T any](items []T, name func(T) string, t ossie.Token) T {
	var zero T
	want := t.Name()
	for _, item := range items {
		if name(item) == want {
			return item
		}
	}
	if t.Kind == ossie.TokenQuotedIdent {
		return zero
	}
	var match T
	found := 0
	for _, item := range items {
		if strings.EqualFold(name(item), want) {
			match = item
			found++
		}
	}
	if found == 1 {
		return match
	}
	return zero
}

// pickExpression chooses the variant of an expression to use for the target dialects:
// a target's own variant, then the portable `sql`, then OSSIE_SQL_2026, then ANSI_SQL.
// A single identifier reads the same in every dialect, so any variant that is one is accepted last.
func pickExpression(e *ossie.Expression, targets ...string) (sql, dialect string, ok bool) {
	for _, target := range targets {
		if target == "" {
			continue
		}
		if s, ok := e.ForDialect(target); ok {
			return s, target, true
		}
	}
	if strings.TrimSpace(e.SQL) != "" {
		return e.SQL, "portable sql", true
	}
	for _, d := range []string{ossie.DialectOssieSQL2026, ossie.DialectANSISQL} {
		if s, ok := e.ForDialect(d); ok {
			return s, d, true
		}
	}
	for _, d := range e.NonportableDialects {
		toks, err := ossie.Tokenize(d.Expression)
		if err != nil {
			continue
		}
		if _, ok := singleIdentifier(stripSourceQualifier(toks)); ok {
			return d.Expression, d.Dialect, true
		}
	}
	return "", "", false
}

// sqlKeywords are identifiers that never name a field or metric in an expression.
var sqlKeywords = map[string]bool{
	"AND": true, "AS": true, "ASC": true, "BETWEEN": true, "BY": true, "CASE": true, "CAST": true, "DESC": true,
	"DISTINCT": true, "ELSE": true, "END": true, "EXISTS": true, "EXTRACT": true, "FALSE": true, "FILTER": true,
	"FROM": true, "GROUP": true, "HAVING": true, "ILIKE": true, "IN": true, "INTERVAL": true, "IS": true,
	"LIKE": true, "LIMIT": true, "NOT": true, "NULL": true, "NULLS": true, "OR": true, "ORDER": true, "OVER": true,
	"PARTITION": true, "SELECT": true, "THEN": true, "TRUE": true, "WHEN": true, "WHERE": true,
}

func hasKeyword(toks []ossie.Token, kw string) bool {
	return slices.ContainsFunc(toks, func(t ossie.Token) bool {
		return t.Kind == ossie.TokenIdent && strings.EqualFold(t.Text, kw)
	})
}

// stripSourceQualifier removes `source.` qualifiers, which name the dataset's source columns.
func stripSourceQualifier(toks []ossie.Token) []ossie.Token {
	var res []ossie.Token
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind == ossie.TokenIdent && strings.EqualFold(t.Text, "source") && i+2 < len(toks) &&
			toks[i+1].Kind == ossie.TokenPunct && toks[i+1].Text == "." && toks[i+2].IsIdent() &&
			(i == 0 || toks[i-1].Kind != ossie.TokenPunct || toks[i-1].Text != ".") {
			i++ // Skip the dot too
			continue
		}
		res = append(res, t)
	}
	return res
}

// singleIdentifier returns the token if the tokens are one identifier, ignoring whitespace and comments.
func singleIdentifier(toks []ossie.Token) (ossie.Token, bool) {
	var res ossie.Token
	n := 0
	for _, t := range toks {
		if t.Kind == ossie.TokenSpace || t.Kind == ossie.TokenComment {
			continue
		}
		res = t
		n++
	}
	return res, n == 1 && res.IsIdent() && !sqlKeywords[strings.ToUpper(res.Text)]
}

func joinTokens(toks []ossie.Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.Text)
	}
	return b.String()
}

var plainIdentifierRegex = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// quoteIdentifier writes a column name for the target dialect, quoting it if it was quoted or needs quotes.
func quoteIdentifier(name string, quoted bool, dialect string) string {
	if !quoted && plainIdentifierRegex.MatchString(name) {
		return name
	}
	q := `"`
	switch dialect {
	case ossie.DialectBigQuery, ossie.DialectDatabricks, "MYSQL":
		q = "`"
	}
	return q + strings.ReplaceAll(name, q, q+q) + q
}

// normalizeName turns a name into a Rill identifier.
// Names that are already identifiers are kept as they are; others are lowercased, with runs of other characters replaced by underscores.
func normalizeName(s string) string {
	if plainIdentifierRegex.MatchString(s) {
		return s
	}
	var b strings.Builder
	underscore := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			underscore = false
		} else if !underscore {
			b.WriteByte('_')
			underscore = true
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return "unnamed"
	}
	if res[0] >= '0' && res[0] <= '9' {
		res = "_" + res
	}
	return res
}

// nameSet tracks the names used in one namespace, case-insensitively.
type nameSet map[string]bool

// claim reserves a name, adding a numeric suffix if it is taken.
func (s nameSet) claim(name string) string {
	res := name
	for i := 2; s[strings.ToLower(res)]; i++ {
		res = fmt.Sprintf("%s_%d", name, i)
	}
	s[strings.ToLower(res)] = true
	return res
}

// truncate shortens a string to at most n bytes for messages.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

// hasTemplate reports whether any text in v contains Rill template syntax.
func hasTemplate(v any) bool {
	b, err := json.Marshal(v)
	return err != nil || bytes.Contains(b, []byte("{{"))
}

// dimensionLike reports whether values of a data type are typically grouped by rather than aggregated.
// isKeyField reports whether a field is a column of a key of its dataset or of a relationship that joins it.
func (c *converter) isKeyField(ds *dataset, f *field) bool {
	is := func(col string) bool { return col == f.src.Name || (f.column != "" && col == f.column) }
	if slices.ContainsFunc(ds.src.PrimaryKey, is) {
		return true
	}
	for _, key := range ds.src.UniqueKeys {
		if slices.ContainsFunc(key, is) {
			return true
		}
	}
	for i := range c.m.Relationships {
		r := &c.m.Relationships[i]
		if (r.From == ds.src.Name && slices.ContainsFunc(r.FromColumns, is)) || (r.To == ds.src.Name && slices.ContainsFunc(r.ToColumns, is)) {
			return true
		}
	}
	return false
}

func dimensionLike(t ossie.DataType) bool {
	return t == ossie.DataTypeString || t == ossie.DataTypeBoolean || t.IsTemporal()
}

func aiInstructions(ai *ossie.AIContext) string {
	if ai.Text != "" {
		return ai.Text
	}
	return ai.Instructions
}

// dbtAggTimeDimension returns the agg_time_dimension a DBT extension declares.
func dbtAggTimeDimension(exts []ossie.NonportableExtension) string {
	for _, e := range exts {
		if !strings.EqualFold(e.VendorName, ossie.VendorDBT) {
			continue
		}
		if s, ok := e.Data["agg_time_dimension"].(string); ok {
			return s
		}
		if defaults, ok := e.Data["defaults"].(map[string]any); ok {
			if s, ok := defaults["agg_time_dimension"].(string); ok {
				return s
			}
		}
	}
	return ""
}

func templateIssue(path, what string) ossie.Issue {
	return ossie.Issue{
		Code:     ossie.CodeTemplateRefused,
		Severity: ossie.SeverityError,
		Path:     path,
		Action:   ossie.ActionRefused,
		Message:  fmt.Sprintf("%s contains template syntax ({{), which imported documents may not use", what),
	}
}

func dialectIssue(path string, e *ossie.Expression, target string) ossie.Issue {
	var dialects []string
	for _, d := range e.NonportableDialects {
		dialects = append(dialects, d.Dialect)
	}
	if target == "" {
		target = "the target engine"
	}
	return ossie.Issue{
		Code:     ossie.CodeExpressionDialectMissing,
		Severity: ossie.SeverityWarning,
		Path:     path,
		Action:   ossie.ActionRefused,
		Message:  fmt.Sprintf("the expression has no variant for %s and no portable one (it has %s)", target, strings.Join(dialects, ", ")),
	}
}

func unsupportedIssue(path, msg string) ossie.Issue {
	return ossie.Issue{Code: ossie.CodeExpressionUnsupported, Severity: ossie.SeverityWarning, Path: path, Action: ossie.ActionRefused, Message: msg}
}

func conflictIssue(path, name, renamed, kind string) ossie.Issue {
	return ossie.Issue{
		Code:     ossie.CodeNameConflict,
		Severity: ossie.SeverityWarning,
		Path:     path,
		Action:   ossie.ActionApproximated,
		Message:  fmt.Sprintf("the %s is named %q because %q is already used (names are case-insensitive)", kind, renamed, name),
	}
}

func notAppliedIssue(path string, what ...string) ossie.Issue {
	return ossie.Issue{
		Code:     ossie.CodeMetadataNotApplied,
		Severity: ossie.SeverityInfo,
		Path:     path,
		Action:   ossie.ActionLost,
		Message:  fmt.Sprintf("%s: no counterpart in a metrics view", strings.Join(what, ", ")),
	}
}
