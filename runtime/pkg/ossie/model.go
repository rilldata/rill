package ossie

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Model is an Ossie semantic model document of version SpecVersion.
// Its YAML and JSON tags use the spec's property names, so it decodes and encodes documents directly.
// Documents of older versions must be normalized into this shape before decoding (see Parse).
type Model struct {
	// Version is the Ossie spec version the document declares.
	Version     string     `yaml:"version" json:"version"`
	Name        string     `yaml:"name" json:"name"`
	Description string     `yaml:"description,omitempty" json:"description,omitempty"`
	AIContext   *AIContext `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	Datasets    []Dataset  `yaml:"datasets" json:"datasets"`
	// Relationships are equality joins between the fields of two datasets.
	Relationships []Relationship `yaml:"relationships,omitempty" json:"relationships,omitempty"`
	// Metrics are model-scoped metrics.
	// Their expressions reference fields as dataset.field and dataset-scoped metrics as AGG(dataset.metric).
	Metrics               []Metric               `yaml:"metrics,omitempty" json:"metrics,omitempty"`
	NonportableExtensions []NonportableExtension `yaml:"nonportable_extensions,omitempty" json:"nonportable_extensions,omitempty"`
}

// Dataset is a logical dataset backed by a table, a view or a query.
type Dataset struct {
	Name string `yaml:"name" json:"name"`
	// Source references the underlying relation, usually as database.schema.table.
	Source      string     `yaml:"source" json:"source"`
	PrimaryKey  []string   `yaml:"primary_key,omitempty" json:"primary_key,omitempty"`
	UniqueKeys  [][]string `yaml:"unique_keys,omitempty" json:"unique_keys,omitempty"`
	Description string     `yaml:"description,omitempty" json:"description,omitempty"`
	AIContext   *AIContext `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	Fields      []Field    `yaml:"fields,omitempty" json:"fields,omitempty"`
	// Metrics are dataset-scoped metrics.
	// Their expressions reference the dataset's fields by unqualified name.
	Metrics               []Metric               `yaml:"metrics,omitempty" json:"metrics,omitempty"`
	NonportableExtensions []NonportableExtension `yaml:"nonportable_extensions,omitempty" json:"nonportable_extensions,omitempty"`
}

// Field is a row-level attribute of a dataset.
// A field with a Dimension can be used for grouping and filtering;
// a field without one can only be referenced in metric expressions.
type Field struct {
	Name       string     `yaml:"name" json:"name"`
	Expression Expression `yaml:"expression" json:"expression"`
	// Dimension marks the field as a dimension. An empty dimension (`dimension: {}`) is a non-time dimension.
	Dimension   *Dimension `yaml:"dimension,omitempty" json:"dimension,omitempty"`
	Label       string     `yaml:"label,omitempty" json:"label,omitempty"`
	DisplayName string     `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Description string     `yaml:"description,omitempty" json:"description,omitempty"`
	DataType    DataType   `yaml:"datatype,omitempty" json:"datatype,omitempty"`
	AIContext   *AIContext `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	// ExtendedMetadata holds presentation hints that do not change query results.
	ExtendedMetadata      *FieldExtendedMetadata `yaml:"extended_metadata,omitempty" json:"extended_metadata,omitempty"`
	NonportableExtensions []NonportableExtension `yaml:"nonportable_extensions,omitempty" json:"nonportable_extensions,omitempty"`
}

// IsTimeDimension reports whether the field is a time dimension.
// It applies the spec's default: when is_time is unset, a field with a temporal data type is a time dimension.
func (f *Field) IsTimeDimension() bool {
	if f.Dimension == nil {
		return false
	}
	if f.Dimension.IsTime != nil {
		return *f.Dimension.IsTime
	}
	return f.DataType.IsTemporal()
}

// Dimension is the dimension metadata of a field.
type Dimension struct {
	// IsTime marks a time dimension. When nil, the field's data type decides (see Field.IsTimeDimension).
	IsTime *bool `yaml:"is_time,omitempty" json:"is_time,omitempty"`
}

// Metric is an aggregation over the rows of one or more datasets.
type Metric struct {
	Name        string     `yaml:"name" json:"name"`
	Expression  Expression `yaml:"expression" json:"expression"`
	DisplayName string     `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Description string     `yaml:"description,omitempty" json:"description,omitempty"`
	DataType    DataType   `yaml:"datatype,omitempty" json:"datatype,omitempty"`
	AIContext   *AIContext `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	// ExtendedMetadata holds presentation hints that do not change query results.
	ExtendedMetadata      *MetricExtendedMetadata `yaml:"extended_metadata,omitempty" json:"extended_metadata,omitempty"`
	NonportableExtensions []NonportableExtension  `yaml:"nonportable_extensions,omitempty" json:"nonportable_extensions,omitempty"`
}

// Relationship is an equality join between the fields of two datasets.
type Relationship struct {
	Name        string   `yaml:"name" json:"name"`
	From        string   `yaml:"from" json:"from"`
	To          string   `yaml:"to" json:"to"`
	FromColumns []string `yaml:"from_columns" json:"from_columns"`
	ToColumns   []string `yaml:"to_columns" json:"to_columns"`
	// Cardinality is informational and implies no join type. Empty means CardinalityManyToOne.
	Cardinality           Cardinality            `yaml:"cardinality,omitempty" json:"cardinality,omitempty"`
	AIContext             *AIContext             `yaml:"ai_context,omitempty" json:"ai_context,omitempty"`
	NonportableExtensions []NonportableExtension `yaml:"nonportable_extensions,omitempty" json:"nonportable_extensions,omitempty"`
}

// Expression is a field or metric expression with optional dialect-specific variants.
// At least one of SQL and NonportableDialects is set.
type Expression struct {
	// SQL is the portable expression, written in OSSIE_SQL_2026.
	// When an OSSIE_SQL_2026 entry also exists in NonportableDialects, SQL is authoritative.
	SQL                 string              `yaml:"sql,omitempty" json:"sql,omitempty"`
	NonportableDialects []DialectExpression `yaml:"nonportable_dialects,omitempty" json:"nonportable_dialects,omitempty"`
}

// ForDialect returns the expression for a dialect token from NonportableDialects.
// Tokens are compared case-insensitively. It does not fall back to the portable SQL.
func (e *Expression) ForDialect(dialect string) (string, bool) {
	for _, d := range e.NonportableDialects {
		if strings.EqualFold(d.Dialect, dialect) {
			return d.Expression, true
		}
	}
	return "", false
}

// DialectExpression is an expression in a specific dialect.
type DialectExpression struct {
	Dialect    string `yaml:"dialect" json:"dialect"`
	Expression string `yaml:"expression" json:"expression"`
}

// NonportableExtension is vendor-specific state that Ossie carries without interpreting.
type NonportableExtension struct {
	VendorName string `yaml:"vendor_name" json:"vendor_name"`
	// Data is the vendor-defined object. The spec requires an object, so it must be non-nil when encoding.
	Data map[string]any `yaml:"data" json:"data"`
}

// FieldExtendedMetadata holds optional field metadata that does not change query results.
type FieldExtendedMetadata struct {
	DefaultAggregation     DefaultAggregation     `yaml:"default_aggregation,omitempty" json:"default_aggregation,omitempty"`
	DefaultTimeGranularity DefaultTimeGranularity `yaml:"default_time_granularity,omitempty" json:"default_time_granularity,omitempty"`
	// Hidden omits the field from field lists. It is not access control.
	Hidden      *bool    `yaml:"hidden,omitempty" json:"hidden,omitempty"`
	GroupLabels []string `yaml:"group_labels,omitempty" json:"group_labels,omitempty"`
}

// MetricExtendedMetadata holds optional metric metadata that does not change query results.
type MetricExtendedMetadata struct {
	DesiredDirection DesiredDirection `yaml:"desired_direction,omitempty" json:"desired_direction,omitempty"`
	// Hidden omits the metric from field lists. It is not access control.
	Hidden      *bool    `yaml:"hidden,omitempty" json:"hidden,omitempty"`
	GroupLabels []string `yaml:"group_labels,omitempty" json:"group_labels,omitempty"`
}

// AIContext is additional context for AI tools.
// The spec allows either a plain string or an object.
// Text holds the string form; the other fields hold the object form. Only one form is set.
type AIContext struct {
	// Text is the string form. When it is non-empty, the context encodes as a string and the other fields are ignored.
	Text         string
	Instructions string
	Synonyms     []string
	Examples     []string
	// Extra holds the object form's properties other than instructions, synonyms and examples.
	// The spec allows any additional properties there.
	Extra map[string]any
}

// MarshalJSON implements json.Marshaler.
func (c AIContext) MarshalJSON() ([]byte, error) {
	if c.Text != "" {
		return json.Marshal(c.Text)
	}
	m := make(map[string]any, len(c.Extra)+3)
	maps.Copy(m, c.Extra)
	if c.Instructions != "" {
		m["instructions"] = c.Instructions
	}
	if c.Synonyms != nil {
		m["synonyms"] = c.Synonyms
	}
	if c.Examples != nil {
		m["examples"] = c.Examples
	}
	return json.Marshal(m)
}

// UnmarshalJSON implements json.Unmarshaler.
func (c *AIContext) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		*c = AIContext{Text: text}
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("ai_context must be a string or an object: %w", err)
	}
	return c.fromMap(m)
}

// MarshalYAML implements yaml.Marshaler.
// The object form lists instructions, synonyms and examples first, then the extra properties sorted by name.
func (c AIContext) MarshalYAML() (any, error) {
	if c.Text != "" {
		return c.Text, nil
	}
	n := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, val any) error {
		var v yaml.Node
		if err := v.Encode(val); err != nil {
			return err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, &v)
		return nil
	}
	if c.Instructions != "" {
		if err := add("instructions", c.Instructions); err != nil {
			return nil, err
		}
	}
	if c.Synonyms != nil {
		if err := add("synonyms", c.Synonyms); err != nil {
			return nil, err
		}
	}
	if c.Examples != nil {
		if err := add("examples", c.Examples); err != nil {
			return nil, err
		}
	}
	for _, k := range slices.Sorted(maps.Keys(c.Extra)) {
		if err := add(k, c.Extra[k]); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (c *AIContext) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		var text string
		if err := node.Decode(&text); err != nil {
			return err
		}
		*c = AIContext{Text: text}
		return nil
	}
	var m map[string]any
	if err := node.Decode(&m); err != nil {
		return fmt.Errorf("ai_context must be a string or an object: %w", err)
	}
	return c.fromMap(m)
}

// fromMap sets the object form from a decoded object.
func (c *AIContext) fromMap(m map[string]any) error {
	*c = AIContext{}
	var err error
	for k, v := range m {
		switch k {
		case "instructions":
			s, ok := v.(string)
			if !ok {
				return fmt.Errorf("ai_context.instructions must be a string")
			}
			c.Instructions = s
		case "synonyms":
			c.Synonyms, err = stringList(v)
			if err != nil {
				return fmt.Errorf("ai_context.synonyms: %w", err)
			}
		case "examples":
			c.Examples, err = stringList(v)
			if err != nil {
				return fmt.Errorf("ai_context.examples: %w", err)
			}
		default:
			if c.Extra == nil {
				c.Extra = make(map[string]any)
			}
			c.Extra[k] = v
		}
	}
	return nil
}

// DataType is a logical data type of a field or metric.
type DataType string

const (
	DataTypeString     DataType = "String"
	DataTypeInteger    DataType = "Integer"
	DataTypeDecimal    DataType = "Decimal"
	DataTypeFloat      DataType = "Float"
	DataTypeBoolean    DataType = "Boolean"
	DataTypeDate       DataType = "Date"
	DataTypeTime       DataType = "Time"
	DataTypeDateTime   DataType = "DateTime"
	DataTypeDateTimeTz DataType = "DateTimeTz"
	// DataTypeOpaque is a type outside the portable vocabulary.
	DataTypeOpaque DataType = "Opaque"
)

// IsTemporal reports whether the data type is a date, a time or a timestamp.
func (t DataType) IsTemporal() bool {
	switch t {
	case DataTypeDate, DataTypeTime, DataTypeDateTime, DataTypeDateTimeTz:
		return true
	}
	return false
}

// Cardinality is a relationship's cardinality from its `from` dataset to its `to` dataset.
type Cardinality string

const (
	// CardinalityManyToOne means each `from` row matches at most one `to` row. It is the default.
	CardinalityManyToOne Cardinality = "ManyToOne"
	// CardinalityOneToOne means each row on either side matches at most one row on the other.
	CardinalityOneToOne Cardinality = "OneToOne"
	// CardinalityOneToMany means each `to` row matches at most one `from` row.
	CardinalityOneToMany Cardinality = "OneToMany"
)

// DesiredDirection says whether a higher value of a metric is better.
type DesiredDirection string

const (
	DesiredDirectionHigherIsBetter DesiredDirection = "higher_is_better"
	DesiredDirectionLowerIsBetter  DesiredDirection = "lower_is_better"
	DesiredDirectionNeutral        DesiredDirection = "neutral"
)

// DefaultAggregation is the aggregation a consumer should suggest for a field.
type DefaultAggregation string

const (
	DefaultAggregationSum           DefaultAggregation = "sum"
	DefaultAggregationAvg           DefaultAggregation = "avg"
	DefaultAggregationMin           DefaultAggregation = "min"
	DefaultAggregationMax           DefaultAggregation = "max"
	DefaultAggregationCount         DefaultAggregation = "count"
	DefaultAggregationCountDistinct DefaultAggregation = "count_distinct"
	DefaultAggregationMedian        DefaultAggregation = "median"
	DefaultAggregationStddev        DefaultAggregation = "stddev"
	DefaultAggregationVariance      DefaultAggregation = "variance"
	// DefaultAggregationNone means the field should not be aggregated implicitly.
	DefaultAggregationNone DefaultAggregation = "none"
)

// DefaultTimeGranularity is the time bucket a consumer should suggest for a time dimension.
type DefaultTimeGranularity string

const (
	DefaultTimeGranularityDay     DefaultTimeGranularity = "day"
	DefaultTimeGranularityWeek    DefaultTimeGranularity = "week"
	DefaultTimeGranularityMonth   DefaultTimeGranularity = "month"
	DefaultTimeGranularityQuarter DefaultTimeGranularity = "quarter"
	DefaultTimeGranularityYear    DefaultTimeGranularity = "year"
	// DefaultTimeGranularityAuto means the consumer chooses from the query's time range.
	DefaultTimeGranularityAuto DefaultTimeGranularity = "auto"
)

// stringList converts a decoded JSON or YAML array of strings.
func stringList(v any) ([]string, error) {
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("must be an array of strings")
	}
	res := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("must be an array of strings")
		}
		res[i] = s
	}
	return res, nil
}
