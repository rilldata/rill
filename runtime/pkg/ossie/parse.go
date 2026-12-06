package ossie

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Limits on imported documents, which are untrusted input.
const (
	// MaxDocumentSize is the largest document Parse reads, in bytes.
	MaxDocumentSize = 16 << 20
	maxModels       = 100
	maxDatasets     = 1000
	maxFields       = 10000 // Per dataset
	maxMetrics      = 10000 // Per dataset, and for the model
	maxNameLength   = 255
	maxTextLength   = 64 << 10 // For expressions and other strings
)

// ParseOptions configures Parse.
type ParseOptions struct {
	// Model selects one model by name when the document wraps several models in a `semantic_model` array (0.1.x and early 0.2.0.dev0 documents).
	// It is required when there are several. For a document with one model, it must be empty or match the model's name.
	Model string
	// SourceDialect relabels expressions labelled ANSI_SQL with this dialect token.
	// Producers such as dbt label warehouse SQL as ANSI_SQL whatever the warehouse; this states which dialect it really is.
	SourceDialect string
}

// Document is the result of Parse.
type Document struct {
	// Model is the document's model, normalized to SpecVersion.
	// It is nil if the document could not be read; Issues then explain why.
	Model *Model
	// DeclaredVersion is the version the document declared, before normalization.
	DeclaredVersion string
	// Producer is the tool that produced the document, if it could be detected.
	Producer Producer
	// Issues found while reading: version conversions, schema violations, exceeded limits and producer checks.
	Issues []Issue
}

// Producer is a tool that produces Ossie documents and whose output needs specific checks.
type Producer string

const (
	ProducerUnknown Producer = ""
	// ProducerDBT is dbt-core's own export (`target/osi_document.json`, dbt 1.12 and later), which writes 0.1.x documents.
	ProducerDBT Producer = "dbt"
	// ProducerDBTConverter is the dbt converter in apache/ossie-converters (`ossie-dbt msi-to-ossie`).
	ProducerDBTConverter Producer = "ossie-dbt"
)

// Parse reads an Ossie document from YAML or JSON and normalizes it into a Model of SpecVersion.
// It accepts the shapes of 0.1.x (including dbt's 0.1.0 and the pre-release label 1.0), 0.2.0.dev0 and 0.3.x:
// it unwraps a `semantic_model` array, renames `dialects` to `nonportable_dialects` and `custom_extensions` to `nonportable_extensions`,
// decodes extension data written as a JSON string, and accepts `vendor` and `content` as aliases of `vendor_name` and `data`.
// It then validates the normalized document against the embedded schema, detects the producer and applies its checks.
// Parse does not fail on bad input: it returns a Document whose Issues explain what is wrong, and whose Model is nil if nothing could be read.
func Parse(data []byte, opts *ParseOptions) *Document {
	if opts == nil {
		opts = &ParseOptions{}
	}
	doc := &Document{}
	fatal := func(code Code, msg string, args ...any) *Document {
		doc.Issues = append(doc.Issues, Issue{Code: code, Severity: SeverityError, Action: ActionRefused, Message: fmt.Sprintf(msg, args...)})
		return doc
	}

	if len(data) > MaxDocumentSize {
		return fatal(CodeLimitExceeded, "the document is %d bytes, larger than the limit of %d bytes", len(data), MaxDocumentSize)
	}

	// YAML is a superset of JSON, so this reads both. Unlike encoding/json, it also rejects duplicate keys.
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fatal(CodeDocumentUnreadable, "the document is not valid YAML or JSON: %v", err)
	}
	if len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return fatal(CodeDocumentUnreadable, "the document must be a YAML or JSON object")
	}
	var raw map[string]any
	if err := root.Content[0].Decode(&raw); err != nil {
		return fatal(CodeDocumentUnreadable, "the document could not be decoded: %v", err)
	}

	// Ontology and mapping documents share the version scheme but are not semantic models.
	_, hasDatasets := raw["datasets"]
	_, hasModels := raw["semantic_model"]
	if !hasDatasets && !hasModels {
		for _, k := range []string{"ontology", "ontology_mappings", "concept_mappings"} {
			if _, ok := raw[k]; ok {
				return fatal(CodeNotSemanticModel, "this is an Ossie ontology or mapping document (it has %q); only semantic models can be imported", k)
			}
		}
	}

	// Dispatch on the declared version's major.minor. The raw scalar is used so that an unquoted `1.0` is not read as a number.
	doc.DeclaredVersion = scalarValue(root.Content[0], "version")
	if doc.DeclaredVersion == "" {
		return fatal(CodeVersionUnsupported, "the document has no version")
	}
	family, ok := versionFamily(doc.DeclaredVersion)
	if !ok {
		return fatal(CodeVersionUnsupported, "version %q is not supported; supported versions are 0.1.x, 0.2.x and 0.3.x", doc.DeclaredVersion)
	}

	n := &normalizer{sourceDialect: opts.SourceDialect}

	// Unwrap the semantic_model array of older documents.
	if hasModels {
		m, ok := n.unwrap(raw, opts.Model)
		doc.Issues = append(doc.Issues, n.issues...)
		n.issues = nil
		if !ok {
			return doc
		}
		raw = m
	} else if opts.Model != "" {
		if name, _ := raw["name"].(string); name != opts.Model {
			return fatal(CodeModelNotSelected, "the document's model is named %q, not %q", name, opts.Model)
		}
	}

	if !n.checkLimits(raw) {
		doc.Issues = append(doc.Issues, n.issues...)
		return doc
	}
	n.model(raw)
	raw["version"] = SpecVersion
	if family != "0.3" || len(n.changes) > 0 {
		msg := fmt.Sprintf("read version %s as %s", doc.DeclaredVersion, SpecVersion)
		if len(n.changes) > 0 {
			msg += ": " + strings.Join(n.changes, "; ")
		}
		n.issues = append(n.issues, Issue{Code: CodeVersionConverted, Severity: SeverityInfo, Action: ActionKept, Message: msg})
	}
	doc.Issues = append(doc.Issues, n.issues...)

	schemaIssues, err := Validate(raw)
	if err != nil {
		return fatal(CodeDocumentUnreadable, "the document could not be validated: %v", err)
	}
	doc.Issues = append(doc.Issues, schemaIssues...)

	// Decode into the typed model through JSON, which tolerates the schema violations already reported (such as unknown properties).
	buf, err := json.Marshal(raw)
	if err != nil {
		return fatal(CodeDocumentUnreadable, "the document could not be decoded: %v", err)
	}
	var m Model
	if err := json.Unmarshal(buf, &m); err != nil {
		// The schema violations already say why the document has the wrong shape; the decoder's error would only repeat them in Go terms.
		if len(schemaIssues) > 0 {
			return doc
		}
		return fatal(CodeDocumentUnreadable, "the document does not have the shape of a semantic model: %v", err)
	}
	doc.Model = &m

	doc.Producer = detectProducer(&m, family, opts.SourceDialect)
	doc.Issues = append(doc.Issues, checkProducer(&m, doc.Producer, opts.SourceDialect != "")...)
	return doc
}

// versionFamily maps a declared version to its major.minor family.
// The pre-release label "1.0" was renamed to 0.1.1, so it belongs to 0.1.
func versionFamily(v string) (string, bool) {
	if v == "1.0" {
		return "0.1", true
	}
	for _, f := range []string{"0.1", "0.2", "0.3"} {
		if v == f || strings.HasPrefix(v, f+".") || strings.HasPrefix(v, f+"-") {
			return f, true
		}
	}
	return "", false
}

// scalarValue returns the raw text of a scalar value in a YAML mapping node, or "" if the key is absent or not a scalar.
func scalarValue(m *yaml.Node, key string) string {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key && m.Content[i+1].Kind == yaml.ScalarNode {
			return m.Content[i+1].Value
		}
	}
	return ""
}

// normalizer converts a decoded document of any supported version into the shape of SpecVersion, in place.
type normalizer struct {
	sourceDialect string
	issues        []Issue
	// changes lists the conversions applied, as counted descriptions for the VERSION_CONVERTED issue.
	changes []string
	counts  map[string]int
}

// unwrap selects one model from a document with a `semantic_model` array and returns it as a flat document.
func (n *normalizer) unwrap(raw map[string]any, selected string) (map[string]any, bool) {
	refuse := func(code Code, msg string, args ...any) (map[string]any, bool) {
		n.issues = append(n.issues, Issue{Code: code, Severity: SeverityError, Action: ActionRefused, Message: fmt.Sprintf(msg, args...)})
		return nil, false
	}
	if _, ok := raw["datasets"]; ok {
		return refuse(CodeSchemaViolation, "the document has both a semantic_model array and top-level datasets")
	}
	list, ok := raw["semantic_model"].([]any)
	if !ok {
		return refuse(CodeSchemaViolation, "semantic_model must be an array of models")
	}
	if len(list) > maxModels {
		return refuse(CodeLimitExceeded, "the document has %d models, more than the limit of %d", len(list), maxModels)
	}

	var names []string
	var models []map[string]any
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return refuse(CodeSchemaViolation, "each element of semantic_model must be an object")
		}
		name, _ := m["name"].(string)
		names = append(names, name)
		models = append(models, m)
	}
	if len(models) == 0 {
		return refuse(CodeSchemaViolation, "semantic_model is empty")
	}

	idx := 0
	if selected != "" {
		idx = slices.Index(names, selected)
		if idx < 0 {
			return refuse(CodeModelNotSelected, "the document has no model named %q (models: %s)", selected, strings.Join(names, ", "))
		}
	} else if len(models) > 1 {
		return refuse(CodeModelNotSelected, "the document has %d models (%s); select one of them by name", len(models), strings.Join(names, ", "))
	}
	for i, name := range names {
		if i != idx {
			n.issues = append(n.issues, Issue{
				Code:     CodeModelSkipped,
				Severity: SeverityInfo,
				Path:     "semantic_model[" + name + "]",
				Action:   ActionLost,
				Message:  fmt.Sprintf("model %q is not imported because model %q was selected", name, names[idx]),
			})
		}
	}

	// Top-level `dialects` and `vendors` only enumerated the allowed tokens; they carry nothing about the model.
	for _, k := range []string{"dialects", "vendors"} {
		if _, ok := raw[k]; ok {
			n.change("dropped the top-level %s list, which only enumerated allowed tokens", k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		if k != "version" && k != "semantic_model" && k != "dialects" && k != "vendors" {
			n.issues = append(n.issues, Issue{Code: CodeUnknownProperty, Severity: SeverityWarning, Path: k, Action: ActionLost, Message: fmt.Sprintf("property %q is not part of any supported version and is ignored", k)})
		}
	}
	n.change("unwrapped the semantic_model array")
	return models[idx], true
}

// checkLimits enforces the size limits on the number of elements and the length of strings.
func (n *normalizer) checkLimits(m map[string]any) bool {
	exceeded := func(path, msg string, args ...any) bool {
		n.issues = append(n.issues, Issue{Code: CodeLimitExceeded, Severity: SeverityError, Path: path, Action: ActionRefused, Message: fmt.Sprintf(msg, args...)})
		return false
	}
	datasets, _ := m["datasets"].([]any)
	if len(datasets) > maxDatasets {
		return exceeded("datasets", "the model has %d datasets, more than the limit of %d", len(datasets), maxDatasets)
	}
	if metrics, _ := m["metrics"].([]any); len(metrics) > maxMetrics {
		return exceeded("metrics", "the model has %d metrics, more than the limit of %d", len(metrics), maxMetrics)
	}
	for _, d := range datasets {
		d, _ := d.(map[string]any)
		name, _ := d["name"].(string)
		if fields, _ := d["fields"].([]any); len(fields) > maxFields {
			return exceeded(DatasetPath(name), "the dataset has %d fields, more than the limit of %d", len(fields), maxFields)
		}
		if metrics, _ := d["metrics"].([]any); len(metrics) > maxMetrics {
			return exceeded(DatasetPath(name), "the dataset has %d metrics, more than the limit of %d", len(metrics), maxMetrics)
		}
	}

	// Strings: names are short, other text is bounded.
	ok := true
	var walk func(v any, key, path string)
	walk = func(v any, key, path string) {
		switch v := v.(type) {
		case string:
			limit := maxTextLength
			if key == "name" {
				limit = maxNameLength
			}
			if len(v) > limit {
				ok = exceeded(path, "%q is %d bytes long, more than the limit of %d", key, len(v), limit)
			}
		case map[string]any:
			for k, c := range v {
				walk(c, k, path)
			}
		case []any:
			for _, c := range v {
				walk(c, key, path)
			}
		}
	}
	walk(m, "", "")
	return ok
}

// model normalizes the model and every element in it.
func (n *normalizer) model(m map[string]any) {
	n.element(m, "")
	for _, d := range objects(m["datasets"]) {
		path := DatasetPath(str(d["name"]))
		n.element(d, path)
		for _, f := range objects(d["fields"]) {
			n.element(f, path+".fields["+str(f["name"])+"]")
		}
		for _, mt := range objects(d["metrics"]) {
			n.element(mt, path+".metrics["+str(mt["name"])+"]")
		}
	}
	for _, mt := range objects(m["metrics"]) {
		n.element(mt, MetricPath(str(mt["name"])))
	}
	for _, r := range objects(m["relationships"]) {
		n.element(r, RelationshipPath(str(r["name"])))
	}
	for desc, count := range n.counts {
		n.changes = append(n.changes, fmt.Sprintf("%s (%d)", desc, count))
	}
	slices.Sort(n.changes)
}

// element renames the extension and expression properties of older versions on one element.
func (n *normalizer) element(m map[string]any, path string) {
	if v, ok := m["custom_extensions"]; ok {
		if _, ok := m["nonportable_extensions"]; ok {
			n.issues = append(n.issues, Issue{Code: CodeSchemaViolation, Severity: SeverityError, Path: path, Action: ActionRefused, Message: "both custom_extensions and nonportable_extensions are set"})
		} else {
			m["nonportable_extensions"] = v
			n.count("renamed custom_extensions to nonportable_extensions")
		}
		delete(m, "custom_extensions")
	}
	if exts, ok := m["nonportable_extensions"].([]any); ok {
		kept := exts[:0]
		for _, e := range exts {
			if n.extension(e, path) {
				kept = append(kept, e)
			}
		}
		m["nonportable_extensions"] = kept
	}

	expr, ok := m["expression"].(map[string]any)
	if !ok {
		return
	}
	if v, ok := expr["dialects"]; ok {
		if _, ok := expr["nonportable_dialects"]; ok {
			n.issues = append(n.issues, Issue{Code: CodeSchemaViolation, Severity: SeverityError, Path: path + ".expression", Action: ActionRefused, Message: "both dialects and nonportable_dialects are set"})
		} else {
			expr["nonportable_dialects"] = v
			n.count("renamed expression dialects to nonportable_dialects")
		}
		delete(expr, "dialects")
	}
	if n.sourceDialect != "" {
		for _, d := range objects(expr["nonportable_dialects"]) {
			if strings.EqualFold(str(d["dialect"]), DialectANSISQL) {
				d["dialect"] = n.sourceDialect
				n.count("relabelled ANSI_SQL expressions as " + n.sourceDialect)
			}
		}
	}
}

// extension normalizes one extension in place. It returns false if the extension cannot be read and must be dropped.
func (n *normalizer) extension(v any, path string) bool {
	e, ok := v.(map[string]any)
	if !ok {
		return true // Left for schema validation to report
	}
	for alias, key := range map[string]string{"vendor": "vendor_name", "content": "data"} {
		if a, ok := e[alias]; ok {
			if _, ok := e[key]; !ok {
				e[key] = a
				delete(e, alias)
				n.count(fmt.Sprintf("read extension %s as %s", alias, key))
			}
		}
	}
	s, ok := e["data"].(string)
	if !ok {
		return true
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(s), &data); err != nil || data == nil {
		n.issues = append(n.issues, Issue{
			Code:     CodeExtensionUnreadable,
			Severity: SeverityWarning,
			Path:     path,
			Action:   ActionLost,
			Message:  fmt.Sprintf("the data of the %s extension is a string that is not a JSON object, so the extension is dropped", str(e["vendor_name"])),
		})
		return false
	}
	e["data"] = data
	n.count("decoded extension data written as a JSON string")
	return true
}

func (n *normalizer) change(msg string, args ...any) {
	n.changes = append(n.changes, fmt.Sprintf(msg, args...))
}

func (n *normalizer) count(desc string) {
	if n.counts == nil {
		n.counts = make(map[string]int)
	}
	n.counts[desc]++
}

// objects returns the objects in a decoded array, skipping other values.
func objects(v any) []map[string]any {
	items, _ := v.([]any)
	var res []map[string]any
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			res = append(res, m)
		}
	}
	return res
}

// str returns a decoded value as a string, formatting scalars that are not strings.
func str(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case nil:
		return ""
	case int:
		return strconv.Itoa(v)
	default:
		return fmt.Sprint(v)
	}
}
