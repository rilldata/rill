package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/expressionpb"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestExportReportSecurity checks that a report export can't access more data than the caller's claims allow.
func TestExportReportSecurity(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":    "",
			"models/m.sql": "SELECT * FROM (VALUES ('a', 'secret-1', 1), ('b', 'secret-2', 3)) AS t(org_id, ssn, n)",
			"metrics/mv.yaml": `
type: metrics_view
model: m
dimensions:
  - column: org_id
  - column: ssn
measures:
  - name: total
    expression: sum(n)
explore:
  skip: true
`,
			"explores/e.yaml": `
type: explore
metrics_view: mv
`,
			"reports/by_org.yaml": `
type: report
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv
    dimensions:
    - name: org_id
    measures:
    - name: total
export:
  format: csv
notify:
  email:
    recipients:
    - owner@example.com
annotations:
  admin_owner_user_id: owner
`,
			"reports/by_ssn.yaml": `
type: report
query:
  name: MetricsViewAggregation
  args:
    metrics_view: mv
    dimensions:
    - name: ssn
    measures:
    - name: total
export:
  format: csv
notify:
  email:
    recipients:
    - owner@example.com
annotations:
  admin_owner_user_id: owner
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	srv, err := NewServer(context.Background(), &Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// download fetches the export at a download URL path and returns the HTTP status and body.
	download := func(path string) (int, string) {
		u, err := url.Parse(path)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		srv.downloadHandler(rec, httptest.NewRequest(http.MethodGet, u.String(), nil))
		return rec.Code, rec.Body.String()
	}

	exportReport := func(claims *runtime.SecurityClaims, report string) (*runtimev1.ExportReportResponse, error) {
		return srv.ExportReport(auth.WithClaims(context.Background(), claims), &runtimev1.ExportReportRequest{
			InstanceId:    instanceID,
			Report:        report,
			ExecutionTime: timestamppb.Now(),
		})
	}

	t.Run("share link restrictions apply to the export", func(t *testing.T) {
		// The claims of a share link created by an admin for the explore, with a row filter and a field allow-list.
		claims := &runtime.SecurityClaims{
			UserID:         "share-link",
			UserAttributes: map[string]any{"admin": true, "email": "owner@example.com"},
			Permissions:    []runtime.Permission{runtime.ReadAPI, runtime.ReadMetrics, runtime.ReadObjects},
			AdditionalRules: []*runtimev1.SecurityRule{
				{Rule: &runtimev1.SecurityRule_TransitiveAccess{TransitiveAccess: &runtimev1.SecurityRuleTransitiveAccess{
					Resource: &runtimev1.ResourceName{Kind: runtime.ResourceKindExplore, Name: "e"},
				}}},
				{Rule: &runtimev1.SecurityRule_RowFilter{RowFilter: &runtimev1.SecurityRuleRowFilter{
					ConditionResources: []*runtimev1.ResourceName{{Kind: runtime.ResourceKindMetricsView, Name: "mv"}},
					Expression:         expressionpb.Eq("org_id", "a"),
				}}},
				{Rule: &runtimev1.SecurityRule_FieldAccess{FieldAccess: &runtimev1.SecurityRuleFieldAccess{
					Fields:    []string{"org_id", "total"},
					Allow:     true,
					Exclusive: true,
				}}},
			},
		}

		res, err := exportReport(claims, "by_org")
		require.NoError(t, err)
		code, body := download(res.DownloadUrlPath)
		require.Equal(t, http.StatusOK, code, body)
		require.Contains(t, body, "a,1")
		require.NotContains(t, body, "b,3")

		res, err = exportReport(claims, "by_ssn")
		require.NoError(t, err)
		code, body = download(res.DownloadUrlPath)
		require.NotEqual(t, http.StatusOK, code)
		require.NotContains(t, body, "secret")
	})

	t.Run("claims without permissions for the instance can't export", func(t *testing.T) {
		// The claims of a JWT issued for another instance on the same runtime, where the user is an admin.
		claims := &runtime.SecurityClaims{
			UserID:         "other-instance-admin",
			UserAttributes: map[string]any{"admin": true},
		}

		_, err := exportReport(claims, "by_org")
		require.Equal(t, codes.PermissionDenied, status.Code(err))

		// A download token for such claims doesn't work either.
		tkn, err := srv.generateDownloadToken(&runtimev1.ExportRequest{
			InstanceId: instanceID,
			Format:     runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
			Query: &runtimev1.Query{Query: &runtimev1.Query_MetricsViewAggregationRequest{MetricsViewAggregationRequest: &runtimev1.MetricsViewAggregationRequest{
				InstanceId:  instanceID,
				MetricsView: "mv",
				Dimensions:  []*runtimev1.MetricsViewAggregationDimension{{Name: "ssn"}},
				Measures:    []*runtimev1.MetricsViewAggregationMeasure{{Name: "total"}},
			}}},
		}, claims)
		require.NoError(t, err)
		code, body := download("/v1/download?token=" + tkn)
		require.Equal(t, http.StatusUnauthorized, code)
		require.NotContains(t, body, "secret")
	})
}
