package semanticimport

// Model is a semantic model to generate Rill metrics views from.
// It is independent of the format it was read from: front ends (such as FromOssie) produce it, and Render writes it.
type Model struct {
	// Name is the source model's name. It names the default output directory.
	Name string
	// MetricsViews are the metrics views to generate, one file each.
	MetricsViews []*MetricsView
}

// MetricsView is one metrics view to generate.
type MetricsView struct {
	// Name is the metrics view's name, which is also its file name without the extension.
	Name           string
	DisplayName    string
	Description    string
	AIInstructions string
	// Connector is the OLAP connector to query. When empty, the project's default OLAP connector is used.
	Connector      string
	Database       string
	DatabaseSchema string
	Table          string
	// TimeDimension names the dimension used as the metrics view's `timeseries`.
	TimeDimension string
	Dimensions    []*Dimension
	Measures      []*Measure
	// Extra holds further top-level properties to write as they are, such as settings from a vendor extension.
	Extra map[string]any
	// Metadata is written to `metadata:`. It records where the metrics view came from.
	Metadata map[string]string
}

// Dimension is a dimension of a metrics view. Exactly one of Column and Expression is set.
type Dimension struct {
	Name        string
	DisplayName string
	Description string
	// Type is "time" for time dimensions, or empty.
	Type       string
	Column     string
	Expression string
	Tags       []string
	// Extra holds further properties to write as they are.
	Extra map[string]any
}

// Measure is a measure of a metrics view.
type Measure struct {
	Name        string
	DisplayName string
	Description string
	Expression  string
	// Type is "derived" for measures computed from other measures, or empty.
	Type string
	// Requires names the measures a derived measure is computed from.
	Requires      []string
	LowerIsBetter bool
	Tags          []string
	// Extra holds further properties to write as they are.
	Extra map[string]any
}
