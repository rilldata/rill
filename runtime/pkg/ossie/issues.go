package ossie

import (
	"cmp"
	"slices"
)

// Issue is one finding about one element of a document, reported by any Ossie feature (import, export, validation).
// Reports account for every element of the input, so an issue is not necessarily a problem:
// an element carried over unchanged is reported with ActionKept and SeverityInfo.
type Issue struct {
	Code     Code     `json:"code"`
	Severity Severity `json:"severity"`
	// Path locates the element, such as `datasets[orders].fields[amount]` (see the *Path functions).
	// It is empty for the document as a whole.
	Path string `json:"path"`
	// Action is what happened to the element.
	Action  Action `json:"action"`
	Message string `json:"message"`
}

// Severity is how serious an issue is.
type Severity string

const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// Action is what happened to the element an issue is about.
type Action string

const (
	// ActionKept means the element was carried over with the same meaning.
	ActionKept Action = "kept"
	// ActionApproximated means the element was carried over in a weaker or different form.
	ActionApproximated Action = "approximated"
	// ActionLost means the element was not carried over.
	ActionLost Action = "lost"
	// ActionRefused means the element was rejected because it is invalid, unsafe or unsupported.
	ActionRefused Action = "refused"
)

// Code identifies the kind of an issue. Codes are stable: users allow-list them in CI.
type Code string

// Document-level codes.
const (
	// CodeDocumentUnreadable: the document is not a YAML or JSON object, or does not have the shape of a semantic model.
	CodeDocumentUnreadable Code = "DOCUMENT_UNREADABLE"
	// CodeNotSemanticModel: the document is an Ossie ontology or mapping document, not a semantic model.
	CodeNotSemanticModel Code = "NOT_A_SEMANTIC_MODEL"
	// CodeSchemaViolation: the document does not conform to the Ossie JSON schema.
	CodeSchemaViolation Code = "SCHEMA_VIOLATION"
	// CodeVersionUnsupported: the document declares a version the reader does not support.
	CodeVersionUnsupported Code = "VERSION_UNSUPPORTED"
	// CodeVersionConverted: the document was converted from an older version to SpecVersion.
	CodeVersionConverted Code = "VERSION_CONVERTED"
	// CodeLimitExceeded: the document exceeds a size limit.
	CodeLimitExceeded Code = "LIMIT_EXCEEDED"
	// CodeModelNotSelected: the document contains several models and none was selected.
	CodeModelNotSelected Code = "MODEL_NOT_SELECTED"
	// CodeModelSkipped: the document contains several models and this one was not selected.
	CodeModelSkipped Code = "MODEL_SKIPPED"
	// CodeUnknownProperty: a property is not part of the document's spec version.
	CodeUnknownProperty Code = "UNKNOWN_PROPERTY"
	// CodeProducerDetected: the tool that produced the document was recognized, and its checks apply.
	CodeProducerDetected Code = "PRODUCER_DETECTED"
)

// Producer check codes. They flag known defects in the output of specific producers.
const (
	// CodeDialectLabelUnreliable: expressions are labelled ANSI_SQL by a producer that labels all warehouse SQL that way.
	CodeDialectLabelUnreliable Code = "DIALECT_LABEL_UNRELIABLE"
	// CodeFanoutRelationship: a relationship joins on columns that are not a key of its `to` dataset, so following it duplicates rows.
	CodeFanoutRelationship Code = "FANOUT_RELATIONSHIP"
	// CodeUnguardedDivision: a metric divides without guarding against a zero denominator (no NULLIF).
	CodeUnguardedDivision Code = "UNGUARDED_DIVISION"
)

// Element-level codes.
const (
	// CodeMapped: the element maps directly onto its counterpart.
	CodeMapped Code = "MAPPED"
	// CodeTemplateRefused: imported text contains template syntax, which is never evaluated.
	CodeTemplateRefused Code = "TEMPLATE_REFUSED"
	// CodeSourceRefused: a dataset source is not a plain table reference.
	CodeSourceRefused Code = "SOURCE_REFUSED"
	// CodeExpressionDialectMissing: an expression has no variant usable for the target engine.
	CodeExpressionDialectMissing Code = "EXPRESSION_DIALECT_MISSING"
	// CodeExpressionUnsupported: an expression uses a construct the target cannot represent, such as a window function.
	CodeExpressionUnsupported Code = "EXPRESSION_UNSUPPORTED"
	// CodeReferenceUnresolved: an expression references a field or metric that does not exist or was not carried over.
	CodeReferenceUnresolved Code = "REFERENCE_UNRESOLVED"
	// CodeFieldInlined: a field without dimension metadata is used by metrics, so it is inlined into their expressions instead of becoming a dimension.
	CodeFieldInlined Code = "FIELD_INLINED"
	// CodeRelationshipNotApplied: a relationship (join) is not applied.
	CodeRelationshipNotApplied Code = "RELATIONSHIP_NOT_APPLIED"
	// CodeCrossDatasetMetric: a metric combines several datasets.
	CodeCrossDatasetMetric Code = "CROSS_DATASET_METRIC"
	// CodeMetricUnplaced: a model-scoped metric references no dataset, and the model has several, so it has no home.
	CodeMetricUnplaced Code = "METRIC_UNPLACED"
	// CodeNoMeasures: a dataset has no metrics, and the target needs at least one measure per dataset.
	CodeNoMeasures Code = "NO_MEASURES"
	// CodeTimeseriesNotSet: a dataset has several time dimensions and none was selected as the primary one.
	CodeTimeseriesNotSet Code = "TIMESERIES_NOT_SET"
	// CodeNameConflict: two elements map to the same name.
	CodeNameConflict Code = "NAME_CONFLICT"
	// CodeMetadataNotApplied: descriptive metadata has no counterpart in the target.
	CodeMetadataNotApplied Code = "METADATA_NOT_APPLIED"
	// CodeMetadataApproximated: descriptive metadata was carried over in another form, such as synonyms appended to a description.
	CodeMetadataApproximated Code = "METADATA_APPROXIMATED"
	// CodeExtensionUnreadable: an extension's data cannot be read.
	CodeExtensionUnreadable Code = "EXTENSION_UNREADABLE"
	// CodeExtensionPreserved: a foreign nonportable extension is carried along without being interpreted.
	CodeExtensionPreserved Code = "EXTENSION_PRESERVED"
	// CodeNotPortable: a setting has no portable Ossie counterpart and is only kept in a vendor extension.
	CodeNotPortable Code = "NOT_PORTABLE"
	// CodeSecurityNotExported: access policies are never exported.
	CodeSecurityNotExported Code = "SECURITY_NOT_EXPORTED"
)

// DatasetPath returns the issue path of a dataset.
func DatasetPath(dataset string) string {
	return "datasets[" + dataset + "]"
}

// FieldPath returns the issue path of a dataset's field.
func FieldPath(dataset, field string) string {
	return DatasetPath(dataset) + ".fields[" + field + "]"
}

// DatasetMetricPath returns the issue path of a dataset-scoped metric.
func DatasetMetricPath(dataset, metric string) string {
	return DatasetPath(dataset) + ".metrics[" + metric + "]"
}

// MetricPath returns the issue path of a model-scoped metric.
func MetricPath(metric string) string {
	return "metrics[" + metric + "]"
}

// RelationshipPath returns the issue path of a relationship.
func RelationshipPath(relationship string) string {
	return "relationships[" + relationship + "]"
}

// SortIssues sorts issues by path, then code, then message, so reports are deterministic.
// Issues that compare equal keep their order.
func SortIssues(issues []Issue) {
	slices.SortStableFunc(issues, func(a, b Issue) int {
		return cmp.Or(
			cmp.Compare(a.Path, b.Path),
			cmp.Compare(a.Code, b.Code),
			cmp.Compare(a.Message, b.Message),
		)
	})
}
