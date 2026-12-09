package ossie

import runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"

// Codes used by exports, in addition to the shared codes in issues.go.
const (
	// CodeNotInVersion: the requested Ossie version cannot hold the element or property.
	CodeNotInVersion Code = "NOT_IN_VERSION"
	// CodeSettingNotExported: a setting is deliberately left out of exports, such as templated query attributes.
	CodeSettingNotExported Code = "SETTING_NOT_EXPORTED"
	// CodeMetricsViewInvalid: a metrics view has errors, or its table cannot be looked up, so it is not exported.
	CodeMetricsViewInvalid Code = "METRICS_VIEW_INVALID"
)

// IssueToProto converts an issue to the message that RuntimeService.ExportMetricsViewsOssie returns.
func IssueToProto(i Issue) *runtimev1.ExportMetricsViewsOssieResponse_Issue {
	return &runtimev1.ExportMetricsViewsOssieResponse_Issue{
		Code:     string(i.Code),
		Severity: protoSeverities[i.Severity],
		Path:     i.Path,
		Action:   protoActions[i.Action],
		Message:  i.Message,
	}
}

// IssueFromProto converts a message that RuntimeService.ExportMetricsViewsOssie returns back to an issue.
func IssueFromProto(p *runtimev1.ExportMetricsViewsOssieResponse_Issue) Issue {
	i := Issue{Code: Code(p.Code), Path: p.Path, Message: p.Message}
	for s, e := range protoSeverities {
		if e == p.Severity {
			i.Severity = s
		}
	}
	for a, e := range protoActions {
		if e == p.Action {
			i.Action = a
		}
	}
	return i
}

// protoSeverities and protoActions map severities and actions to their API enums, for both IssueToProto and IssueFromProto.
var (
	protoSeverities = map[Severity]runtimev1.ExportMetricsViewsOssieResponse_Issue_Severity{
		SeverityInfo:    runtimev1.ExportMetricsViewsOssieResponse_Issue_SEVERITY_INFO,
		SeverityWarning: runtimev1.ExportMetricsViewsOssieResponse_Issue_SEVERITY_WARNING,
		SeverityError:   runtimev1.ExportMetricsViewsOssieResponse_Issue_SEVERITY_ERROR,
	}
	protoActions = map[Action]runtimev1.ExportMetricsViewsOssieResponse_Issue_Action{
		ActionKept:         runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_KEPT,
		ActionApproximated: runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_APPROXIMATED,
		ActionLost:         runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_LOST,
		ActionRefused:      runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_REFUSED,
	}
)
