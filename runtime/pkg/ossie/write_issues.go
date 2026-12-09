package ossie

// Codes used by exports, in addition to the shared codes in issues.go.
const (
	// CodeNotInVersion: the requested Ossie version cannot hold the element or property.
	CodeNotInVersion Code = "NOT_IN_VERSION"
	// CodeSettingNotExported: a setting is deliberately left out of exports, such as templated query attributes.
	CodeSettingNotExported Code = "SETTING_NOT_EXPORTED"
	// CodeMetricsViewInvalid: a metrics view has errors, or its table cannot be looked up, so it is not exported.
	CodeMetricsViewInvalid Code = "METRICS_VIEW_INVALID"
)

// promoteWarnings turns every warning into an error, which is what strict exports do.
func promoteWarnings(issues []Issue) {
	for i := range issues {
		if issues[i].Severity == SeverityWarning {
			issues[i].Severity = SeverityError
		}
	}
}
