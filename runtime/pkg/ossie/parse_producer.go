package ossie

import (
	"fmt"
	"slices"
	"strings"
)

// detectProducer recognizes the tool that produced a model.
// sourceDialect is the dialect that ANSI_SQL labels were relabelled to (ParseOptions.SourceDialect), or "".
func detectProducer(m *Model, family, sourceDialect string) Producer {
	// The dbt converter in apache/ossie-converters writes DBT extensions with these keys.
	// Rill's export carries DBT extensions over from imported documents, so documents with RILL extensions are not dbt's.
	hasDBTExtension, hasRillExtension := false, false
	visitExtensions(m, func(_ string, e NonportableExtension) {
		if strings.EqualFold(e.VendorName, VendorRill) {
			hasRillExtension = true
		}
		if !strings.EqualFold(e.VendorName, VendorDBT) {
			return
		}
		for _, k := range []string{"meta", "time_spines", "defaults", "agg_time_dimension"} {
			if _, ok := e.Data[k]; ok {
				hasDBTExtension = true
			}
		}
	})
	if hasRillExtension {
		return ProducerUnknown
	}
	if hasDBTExtension {
		return ProducerDBTConverter
	}

	// dbt-core's own export writes 0.1.x, names the model "semantic_model", and labels every expression ANSI_SQL.
	// Relabelling with --source-dialect does not hide it: that is what the option is for.
	if family != "0.1" || m.Name != "semantic_model" {
		return ProducerUnknown
	}
	allANSI := true
	visitExpressions(m, func(_ string, e *Expression) {
		if e.SQL != "" {
			allANSI = false
		}
		for _, d := range e.NonportableDialects {
			if !strings.EqualFold(d.Dialect, DialectANSISQL) && (sourceDialect == "" || !strings.EqualFold(d.Dialect, sourceDialect)) {
				allANSI = false
			}
		}
	})
	if allANSI {
		return ProducerDBT
	}
	return ProducerUnknown
}

// checkProducer applies the checks for a producer's known defects.
func checkProducer(m *Model, p Producer, relabelled bool) []Issue {
	if p == ProducerUnknown {
		return nil
	}
	issues := []Issue{{
		Code:     CodeProducerDetected,
		Severity: SeverityInfo,
		Action:   ActionKept,
		Message:  fmt.Sprintf("the document looks like the output of %s, so its checks apply", producerDescription(p)),
	}}

	// Both dbt paths label warehouse SQL as ANSI_SQL (the converter does so for expressions it cannot make portable).
	if !relabelled {
		ansi := 0
		visitExpressions(m, func(_ string, e *Expression) {
			if _, ok := e.ForDialect(DialectANSISQL); ok {
				ansi++
			}
		})
		if ansi > 0 {
			issues = append(issues, Issue{
				Code:     CodeDialectLabelUnreliable,
				Severity: SeverityWarning,
				Action:   ActionApproximated,
				Message:  fmt.Sprintf("%d expressions are labelled ANSI_SQL, but dbt writes them in the warehouse's dialect; they are used as written; set the source dialect to label them with the warehouse's dialect", ansi),
			})
		}
	}

	if p != ProducerDBT {
		return issues
	}

	// dbt-core joins every pair of datasets that share an entity name, including two foreign keys, which fans out.
	datasets := make(map[string]*Dataset, len(m.Datasets))
	for i := range m.Datasets {
		datasets[m.Datasets[i].Name] = &m.Datasets[i]
	}
	for i := range m.Relationships {
		r := &m.Relationships[i]
		to, ok := datasets[r.To]
		if !ok || isKey(to, r.ToColumns) {
			continue
		}
		issues = append(issues, Issue{
			Code:     CodeFanoutRelationship,
			Severity: SeverityWarning,
			Path:     RelationshipPath(r.Name),
			Action:   ActionKept,
			Message:  fmt.Sprintf("the relationship joins on %s, which is not a declared key of %q; dbt emits such joins between two foreign keys, and following one duplicates rows", strings.Join(r.ToColumns, ", "), r.To),
		})
	}

	// dbt-core divides ratio metrics without NULLIF.
	visitMetrics(m, func(path string, mt *Metric) {
		for _, text := range expressionTexts(&mt.Expression) {
			toks, err := Tokenize(text)
			if err != nil {
				continue
			}
			divides, guarded := false, false
			for _, t := range toks {
				if t.Kind == TokenPunct && t.Text == "/" {
					divides = true
				}
				if t.Kind == TokenIdent && strings.EqualFold(t.Text, "NULLIF") {
					guarded = true
				}
			}
			if divides && !guarded {
				issues = append(issues, Issue{
					Code:     CodeUnguardedDivision,
					Severity: SeverityWarning,
					Path:     path,
					Action:   ActionKept,
					Message:  "the metric divides without NULLIF, as dbt writes ratio metrics; a zero denominator makes the query fail or return infinity on some engines",
				})
				return
			}
		}
	})
	return issues
}

func producerDescription(p Producer) string {
	switch p {
	case ProducerDBT:
		return "dbt's own Ossie export (osi_document.json)"
	case ProducerDBTConverter:
		return "the dbt converter of apache/ossie-converters"
	}
	return string(p)
}

// isKey reports whether columns are exactly the dataset's primary key or one of its unique keys, in any order.
func isKey(d *Dataset, columns []string) bool {
	same := func(key []string) bool {
		if len(key) == 0 || len(key) != len(columns) {
			return false
		}
		for _, c := range columns {
			if !slices.Contains(key, c) {
				return false
			}
		}
		return true
	}
	if same(d.PrimaryKey) {
		return true
	}
	return slices.ContainsFunc(d.UniqueKeys, same)
}

// visitMetrics calls fn for every dataset-scoped and model-scoped metric, with its issue path.
func visitMetrics(m *Model, fn func(path string, mt *Metric)) {
	for i := range m.Datasets {
		d := &m.Datasets[i]
		for j := range d.Metrics {
			fn(DatasetMetricPath(d.Name, d.Metrics[j].Name), &d.Metrics[j])
		}
	}
	for i := range m.Metrics {
		fn(MetricPath(m.Metrics[i].Name), &m.Metrics[i])
	}
}

// visitExpressions calls fn for every field and metric expression, with the issue path of its element.
func visitExpressions(m *Model, fn func(path string, e *Expression)) {
	for i := range m.Datasets {
		d := &m.Datasets[i]
		for j := range d.Fields {
			fn(FieldPath(d.Name, d.Fields[j].Name), &d.Fields[j].Expression)
		}
	}
	visitMetrics(m, func(path string, mt *Metric) {
		fn(path, &mt.Expression)
	})
}

// visitExtensions calls fn for every nonportable extension in the model, with the issue path of its element.
func visitExtensions(m *Model, fn func(path string, e NonportableExtension)) {
	visit := func(path string, exts []NonportableExtension) {
		for _, e := range exts {
			fn(path, e)
		}
	}
	visit("", m.NonportableExtensions)
	for i := range m.Datasets {
		d := &m.Datasets[i]
		visit(DatasetPath(d.Name), d.NonportableExtensions)
		for j := range d.Fields {
			visit(FieldPath(d.Name, d.Fields[j].Name), d.Fields[j].NonportableExtensions)
		}
		for j := range d.Metrics {
			visit(DatasetMetricPath(d.Name, d.Metrics[j].Name), d.Metrics[j].NonportableExtensions)
		}
	}
	for i := range m.Metrics {
		visit(MetricPath(m.Metrics[i].Name), m.Metrics[i].NonportableExtensions)
	}
	for i := range m.Relationships {
		visit(RelationshipPath(m.Relationships[i].Name), m.Relationships[i].NonportableExtensions)
	}
}

// expressionTexts returns the portable SQL and every dialect variant of an expression.
func expressionTexts(e *Expression) []string {
	var res []string
	if e.SQL != "" {
		res = append(res, e.SQL)
	}
	for _, d := range e.NonportableDialects {
		res = append(res, d.Expression)
	}
	return res
}
