package server_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/client"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/provisioner"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

// TestAlertsAndReportsForUser tests creating and deleting alerts and reports for a user through a runtime's admin service, as the AI tools do.
// The admin service writes them like the dialogs do, and the runtime parses and reconciles them.
func TestAlertsAndReportsForUser(t *testing.T) {
	f := newForUserFixture(t)
	ctx := t.Context()

	alertOpts := func(emails ...string) *adminv1.AlertOptions {
		return &adminv1.AlertOptions{
			DisplayName:     "Revenue drop",
			MetricsViewName: "mv1",
			QueryName:       "MetricsViewAggregation",
			QueryArgsJson:   `{"metrics_view":"mv1","measures":[{"name":"revenue"}],"having":{"cond":{"op":"OPERATION_LT","exprs":[{"ident":"revenue"},{"val":0}]}}}`,
			EmailRecipients: emails,
			WebOpenPath:     "/explore/e1",
		}
	}

	t.Run("creates an alert owned by the user that notifies them", func(t *testing.T) {
		name, err := f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, alertOpts())
		require.NoError(t, err)

		spec := testruntime.GetResource(t, f.fix.Runtime, f.instance.ID, runtime.ResourceKindAlert, name).GetAlert().Spec
		require.Equal(t, f.viewerUser.ID, spec.Annotations["admin_owner_user_id"])
		require.Equal(t, f.viewerUser.ID, spec.GetQueryForUserId())
		require.Len(t, spec.Notifiers, 1)
		require.Equal(t, []any{f.viewerUser.Email}, spec.Notifiers[0].Properties.AsMap()["recipients"])
	})

	t.Run("only sends to project members and Slack channels", func(t *testing.T) {
		// Other project members are allowed
		_, err := f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, alertOpts(f.viewerUser.Email, f.ownerUser.Email))
		require.NoError(t, err)

		_, err = f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, alertOpts(f.outsiderUser.Email))
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, alertOpts("someone@example.com"))
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		// Slack channels are in the workspace the project's admin configured, and stand in for the user's email
		opts := alertOpts()
		opts.SlackChannels = []string{"alerts"}
		name, err := f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, opts)
		require.NoError(t, err)
		notifiers := testruntime.GetResource(t, f.fix.Runtime, f.instance.ID, runtime.ResourceKindAlert, name).GetAlert().Spec.Notifiers
		require.Len(t, notifiers, 1)
		require.Equal(t, "slack", notifiers[0].Connector)
		require.Equal(t, []any{"alerts"}, notifiers[0].Properties.AsMap()["channels"])

		// Direct messages, which Slack also takes as a channel, would reach people who aren't members of the project
		for _, destination := range []string{"@someone", "U0123ABCD", "#W0123ABCD", "D0123ABCD"} {
			opts.SlackChannels = []string{destination}
			_, err = f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, opts)
			require.Equal(t, codes.InvalidArgument, status.Code(err), destination)
		}

		// Webhooks can be any URL
		opts.SlackChannels, opts.SlackWebhooks = nil, []string{"https://hooks.example.com/services/1"}
		_, err = f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, opts)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("only acts for users of the project, and only from its primary deployment", func(t *testing.T) {
		_, err := f.adm.CreateAlertForUser(ctx, f.outsiderUser.ID, alertOpts())
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		_, err = f.adm.CreateAlertForUser(ctx, "ext_8c1f0c2b", alertOpts())
		require.Equal(t, codes.PermissionDenied, status.Code(err))

		_, err = f.viewer.CreateAlertForUser(ctx, &adminv1.CreateAlertForUserRequest{ProjectId: f.proj.ID, UserId: f.viewerUser.ID, Options: alertOpts()})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	t.Run("deletes only the user's own alerts", func(t *testing.T) {
		theirs, err := f.owner.CreateAlert(ctx, &adminv1.CreateAlertRequest{Org: f.org, Project: f.project, Options: alertOpts()})
		require.NoError(t, err)
		err = f.adm.DeleteAlertForUser(ctx, f.viewerUser.ID, theirs.Name)
		require.Equal(t, codes.PermissionDenied, status.Code(err))

		name, err := f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, alertOpts())
		require.NoError(t, err)
		require.NoError(t, f.adm.DeleteAlertForUser(ctx, f.viewerUser.ID, name))
		ctrl, err := f.fix.Runtime.Controller(ctx, f.instance.ID)
		require.NoError(t, err)
		_, err = ctrl.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindAlert, Name: name}, false)
		require.ErrorIs(t, err, drivers.ErrResourceNotFound)
	})

	t.Run("doesn't delete for a user who lost access to the project", func(t *testing.T) {
		formerUser, _ := f.fix.NewUser(t)
		_, err := f.owner.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: f.org, Project: f.project, Email: formerUser.Email, Role: database.ProjectRoleNameViewer})
		require.NoError(t, err)
		name, err := f.adm.CreateAlertForUser(ctx, formerUser.ID, alertOpts())
		require.NoError(t, err)

		_, err = f.owner.RemoveProjectMemberUser(ctx, &adminv1.RemoveProjectMemberUserRequest{Org: f.org, Project: f.project, Email: formerUser.Email})
		require.NoError(t, err)
		require.Equal(t, codes.PermissionDenied, status.Code(f.adm.DeleteAlertForUser(ctx, formerUser.ID, name)))
	})

	t.Run("creates and deletes reports", func(t *testing.T) {
		opts := &adminv1.ReportOptions{
			DisplayName:   "Weekly revenue",
			RefreshCron:   "0 9 * * 1",
			QueryName:     "MetricsViewAggregation",                                 // nolint:staticcheck // backwards compatibility
			QueryArgsJson: `{"metrics_view":"mv1","measures":[{"name":"revenue"}]}`, // nolint:staticcheck // backwards compatibility
			ExportFormat:  runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
			Explore:       "e1",
			WebOpenMode:   "recipient",
		}
		name, err := f.adm.CreateReportForUser(ctx, f.viewerUser.ID, opts)
		require.NoError(t, err)
		spec := testruntime.GetResource(t, f.fix.Runtime, f.instance.ID, runtime.ResourceKindReport, name).GetReport().Spec
		require.Equal(t, f.viewerUser.ID, spec.Annotations["admin_owner_user_id"])
		require.Equal(t, []any{f.viewerUser.Email}, spec.Notifiers[0].Properties.AsMap()["recipients"])

		opts.EmailRecipients = []string{f.outsiderUser.Email}
		_, err = f.adm.CreateReportForUser(ctx, f.viewerUser.ID, opts)
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		require.Equal(t, codes.PermissionDenied, status.Code(f.adm.DeleteReportForUser(ctx, f.ownerUser.ID, name)))
		require.NoError(t, f.adm.DeleteReportForUser(ctx, f.viewerUser.ID, name))
	})

	t.Run("only uses a query or the ai resolver", func(t *testing.T) {
		// Other resolvers query the project's data without applying its security policies, which would let the user read all of it.
		rejected := []struct {
			resolver string
			props    map[string]any
		}{
			{resolver: "glob", props: map[string]any{"path": "file://*.csv", "transform_sql": "SELECT * FROM bar"}},
			{resolver: "sql", props: map[string]any{"sql": "SELECT * FROM bar"}},
			{resolver: "metrics", props: map[string]any{"metrics_view": "mv1", "measures": []any{"revenue"}}},
			{resolver: "unknown", props: map[string]any{"sql": "SELECT * FROM bar"}},
		}
		aiProps := map[string]any{"prompt": "Revenue drops unusually", "explore": "e1"}
		newStruct := func(props map[string]any) *structpb.Struct {
			s, err := structpb.NewStruct(props)
			require.NoError(t, err)
			return s
		}
		// storedFiles returns the data of the project's virtual files by path.
		storedFiles := func() map[string]string {
			files, err := f.fix.Admin.DB.FindVirtualFiles(ctx, f.proj.ID, "prod", time.Time{}, "", 1000)
			require.NoError(t, err)
			res := map[string]string{}
			for _, vf := range files {
				if !vf.Deleted {
					res[vf.Path] = string(vf.Data)
				}
			}
			return res
		}
		// requireRejected checks that do fails for each rejected resolver without changing the stored files:
		// a rejected create stores no file, and a rejected edit keeps the previous one.
		requireRejected := func(t *testing.T, do func(resolver string, props *structpb.Struct) error) {
			for _, r := range rejected {
				before := storedFiles()
				err := do(r.resolver, newStruct(r.props))
				require.Equal(t, codes.InvalidArgument, status.Code(err), r.resolver)
				require.ErrorContains(t, err, fmt.Sprintf(`resolver %q is not supported: use a query or the "ai" resolver`, r.resolver))
				require.Equal(t, before, storedFiles(), r.resolver)
			}
		}

		alertWith := func(resolver string, props *structpb.Struct) *adminv1.AlertOptions {
			opts := alertOpts()
			opts.QueryName, opts.QueryArgsJson = "", ""
			opts.Resolver, opts.ResolverProperties = resolver, props
			opts.RefreshCron = "0 9 * * *"
			return opts
		}
		edited, err := f.viewer.CreateAlert(ctx, &adminv1.CreateAlertRequest{Org: f.org, Project: f.project, Options: alertOpts()})
		require.NoError(t, err)
		alertCalls := []struct {
			name string
			do   func(opts *adminv1.AlertOptions) error
		}{
			{name: "CreateAlert", do: func(opts *adminv1.AlertOptions) error {
				_, err := f.viewer.CreateAlert(ctx, &adminv1.CreateAlertRequest{Org: f.org, Project: f.project, Options: opts})
				return err
			}},
			{name: "EditAlert", do: func(opts *adminv1.AlertOptions) error {
				_, err := f.viewer.EditAlert(ctx, &adminv1.EditAlertRequest{Org: f.org, Project: f.project, Name: edited.Name, Options: opts})
				return err
			}},
			{name: "CreateAlertForUser", do: func(opts *adminv1.AlertOptions) error {
				_, err := f.adm.CreateAlertForUser(ctx, f.viewerUser.ID, opts)
				return err
			}},
		}
		for _, c := range alertCalls {
			t.Run(c.name, func(t *testing.T) {
				requireRejected(t, func(resolver string, props *structpb.Struct) error { return c.do(alertWith(resolver, props)) })
				require.NoError(t, c.do(alertWith("ai", newStruct(aiProps))))
				require.NoError(t, c.do(alertOpts()))
			})
		}

		reportOpts := func() *adminv1.ReportOptions {
			return &adminv1.ReportOptions{
				DisplayName:     "Weekly revenue",
				RefreshCron:     "0 9 * * 1",
				QueryName:       "MetricsViewAggregation",                                 // nolint:staticcheck // backwards compatibility
				QueryArgsJson:   `{"metrics_view":"mv1","measures":[{"name":"revenue"}]}`, // nolint:staticcheck // backwards compatibility
				ExportFormat:    runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
				Explore:         "e1",
				WebOpenMode:     "recipient",
				EmailRecipients: []string{f.viewerUser.Email},
			}
		}
		reportWith := func(resolver string, props *structpb.Struct) *adminv1.ReportOptions {
			opts := reportOpts()
			opts.QueryName, opts.QueryArgsJson = "", "" // nolint:staticcheck // backwards compatibility
			opts.ExportFormat = runtimev1.ExportFormat_EXPORT_FORMAT_UNSPECIFIED
			opts.Resolver, opts.ResolverProperties = resolver, props
			return opts
		}
		editedReport, err := f.viewer.CreateReport(ctx, &adminv1.CreateReportRequest{Org: f.org, Project: f.project, Options: reportOpts()})
		require.NoError(t, err)
		reportCalls := []struct {
			name string
			do   func(opts *adminv1.ReportOptions) error
		}{
			{name: "CreateReport", do: func(opts *adminv1.ReportOptions) error {
				_, err := f.viewer.CreateReport(ctx, &adminv1.CreateReportRequest{Org: f.org, Project: f.project, Options: opts})
				return err
			}},
			{name: "EditReport", do: func(opts *adminv1.ReportOptions) error {
				_, err := f.viewer.EditReport(ctx, &adminv1.EditReportRequest{Org: f.org, Project: f.project, Name: editedReport.Name, Options: opts})
				return err
			}},
			{name: "CreateReportForUser", do: func(opts *adminv1.ReportOptions) error {
				_, err := f.adm.CreateReportForUser(ctx, f.viewerUser.ID, opts)
				return err
			}},
		}
		for _, c := range reportCalls {
			t.Run(c.name, func(t *testing.T) {
				requireRejected(t, func(resolver string, props *structpb.Struct) error { return c.do(reportWith(resolver, props)) })
				require.NoError(t, c.do(reportWith("ai", newStruct(aiProps))))
				require.NoError(t, c.do(reportOpts()))
			})
		}
	})
	t.Run("deletes or replaces alerts and reports the runtime rejected", func(t *testing.T) {
		// storeResolver overwrites the stored file of an alert or report with resolver data, keeping its annotations,
		// like an admin service that didn't check resolvers could store it.
		storeResolver := func(path string, data map[string]any) {
			vf, err := f.fix.Admin.DB.FindVirtualFile(ctx, f.proj.ID, "prod", path)
			require.NoError(t, err)
			var doc map[string]any
			require.NoError(t, yaml.Unmarshal(vf.Data, &doc))
			delete(doc, "query")
			doc["data"] = data
			b, err := yaml.Marshal(doc)
			require.NoError(t, err)
			require.NoError(t, f.fix.Admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{ProjectID: f.proj.ID, Environment: "prod", Path: path, Data: b}))
		}
		// awaitRejected waits until the runtime rejects the file at path and removes its resource from the catalog.
		awaitRejected := func(kind, name, path string) {
			require.Eventually(t, func() bool {
				ctrl, err := f.fix.Runtime.Controller(ctx, f.instance.ID)
				if err != nil {
					return false
				}
				if _, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: kind, Name: name}, false); !errors.Is(err, drivers.ErrResourceNotFound) {
					return false
				}
				pp, err := ctrl.Get(ctx, runtime.GlobalProjectParserName, false)
				if err != nil {
					return false
				}
				return slices.ContainsFunc(pp.GetProjectParser().State.ParseErrors, func(pe *runtimev1.ParseError) bool {
					return pe.FilePath == "/"+drivers.VirtualFilesDir+"/"+path && strings.Contains(pe.Message, `can only use "query" or the "ai" resolver`)
				})
			}, 30*time.Second, 100*time.Millisecond)
		}
		glob := map[string]any{"glob": map[string]any{"path": "file://*.csv", "transform_sql": "SELECT * FROM bar"}}

		// The owner replaces a rejected alert, then deletes it once it's rejected again.
		alert, err := f.viewer.CreateAlert(ctx, &adminv1.CreateAlertRequest{Org: f.org, Project: f.project, Options: alertOpts()})
		require.NoError(t, err)
		alertPath := "alerts/" + alert.Name + ".yaml"
		// An admin service that stores the file without checking it, as before this check, learns that its edit removed the alert.
		depl, err := f.fix.Admin.DB.FindDeployment(ctx, *f.proj.PrimaryDeploymentID)
		require.NoError(t, err)
		f.awaitMirror(t)
		storeResolver(alertPath, glob)
		err = f.fix.Admin.TriggerParserAndAwaitResource(ctx, depl, alert.Name, runtime.ResourceKindAlert, alertPath)
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
		require.ErrorContains(t, err, "was removed instead of updated")
		require.ErrorContains(t, err, `can only use "query" or the "ai" resolver`)
		awaitRejected(runtime.ResourceKindAlert, alert.Name, alertPath)
		_, err = f.viewer.EditAlert(ctx, &adminv1.EditAlertRequest{Org: f.org, Project: f.project, Name: alert.Name, Options: alertOpts()})
		require.NoError(t, err)
		require.Equal(t, "legacy_metrics", testruntime.GetResource(t, f.fix.Runtime, f.instance.ID, runtime.ResourceKindAlert, alert.Name).GetAlert().Spec.Resolver)
		storeResolver(alertPath, glob)
		awaitRejected(runtime.ResourceKindAlert, alert.Name, alertPath)
		_, err = f.viewer.DeleteAlert(ctx, &adminv1.DeleteAlertRequest{Org: f.org, Project: f.project, Name: alert.Name})
		require.NoError(t, err)
		vf, err := f.fix.Admin.DB.FindVirtualFile(ctx, f.proj.ID, "prod", alertPath)
		require.NoError(t, err)
		require.True(t, vf.Deleted)

		// Only the owner (or a user who manages reports) can delete a rejected report.
		report, err := f.viewer.CreateReport(ctx, &adminv1.CreateReportRequest{Org: f.org, Project: f.project, Options: &adminv1.ReportOptions{
			DisplayName:     "Weekly revenue",
			RefreshCron:     "0 9 * * 1",
			QueryName:       "MetricsViewAggregation",                                 // nolint:staticcheck // backwards compatibility
			QueryArgsJson:   `{"metrics_view":"mv1","measures":[{"name":"revenue"}]}`, // nolint:staticcheck // backwards compatibility
			ExportFormat:    runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
			EmailRecipients: []string{f.viewerUser.Email},
		}})
		require.NoError(t, err)
		reportPath := "reports/" + report.Name + ".yaml"
		storeResolver(reportPath, map[string]any{"sql": "SELECT * FROM bar"})
		awaitRejected(runtime.ResourceKindReport, report.Name, reportPath)
		require.Equal(t, codes.PermissionDenied, status.Code(f.adm.DeleteReportForUser(ctx, f.ownerUser.ID, report.Name)))
		require.NoError(t, f.adm.DeleteReportForUser(ctx, f.viewerUser.ID, report.Name))
		vf, err = f.fix.Admin.DB.FindVirtualFile(ctx, f.proj.ID, "prod", reportPath)
		require.NoError(t, err)
		require.True(t, vf.Deleted)
	})

}

// forUserFixture is a project with a runtime instance that acts as its primary deployment, and the users of the project.
type forUserFixture struct {
	fix          *testadmin.Fixture
	org, project string
	proj         *database.Project
	instance     *drivers.Instance
	// parsesPending counts the parser runs that mirrorVirtualFiles has scheduled and not yet triggered.
	parsesPending atomic.Int32
	// adm is the instance's admin service, which is this admin service.
	adm          drivers.AdminService
	ownerUser    *database.User
	owner        *client.Client
	viewerUser   *database.User
	viewer       *client.Client
	outsiderUser *database.User
}

// newForUserFixture creates a project owned by a user, with another user as viewer and a third user outside the project,
// and a runtime instance whose admin service is this admin service, acting as the project's primary deployment.
// The instance has the explores "e1" and "Revenue #1" (whose name needs escaping in URLs) on the metrics view "mv1", with the measure "revenue" and the dimension "country".
func newForUserFixture(t *testing.T) *forUserFixture {
	fix := testadmin.NewWithOptionalRuntime(t, true)
	ctx := t.Context()

	// The first user becomes a superuser, so the second one owns the org and project to avoid confounding effects.
	_, _ = fix.NewUser(t)
	ownerUser, owner := fix.NewUser(t)
	org, err := owner.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	project, err := owner.CreateProject(ctx, &adminv1.CreateProjectRequest{Org: org.Organization.Name, Project: "for-user", ProdSlots: 1, SkipDeploy: true})
	require.NoError(t, err)
	viewerUser, viewer := fix.NewUser(t)
	_, err = owner.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{Org: org.Organization.Name, Project: project.Project.Name, Email: viewerUser.Email, Role: database.ProjectRoleNameViewer})
	require.NoError(t, err)
	outsiderUser, _ := fix.NewUser(t)

	// Create a runtime instance whose admin service is this admin service, acting as the project's primary deployment.
	// The instance is not provisioned by the admin service (which requires deploying a project), so it doesn't sync the project's virtual files:
	// mirrorVirtualFiles copies them to its repo instead.
	depl, err := owner.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{Org: org.Organization.Name, Project: project.Project.Name, Environment: "prod"})
	require.NoError(t, err)
	proj, err := fix.Admin.DB.FindProject(ctx, project.Project.Id)
	require.NoError(t, err)
	require.Equal(t, depl.Deployment.Id, *proj.PrimaryDeploymentID)
	tkn, err := fix.Admin.IssueDeploymentAuthToken(ctx, depl.Deployment.Id, nil)
	require.NoError(t, err)

	repoDir := t.TempDir()
	for path, data := range map[string]string{
		"rill.yaml":                "",
		"models/bar.sql":           `SELECT '2024-01-01T00:00:00Z'::TIMESTAMP AS __time, 'Denmark' AS country, 1 AS revenue`,
		"metrics/mv1.yaml":         "version: 1\ntype: metrics_view\nmodel: bar\ntimeseries: __time\ndimensions:\n- column: country\nmeasures:\n- name: revenue\n  expression: sum(revenue)\n",
		"explores/e1.yaml":         "type: explore\nmetrics_view: mv1\n",
		"explores/Revenue #1.yaml": "type: explore\nmetrics_view: mv1\n",
	} {
		abs := filepath.Join(repoDir, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), os.ModePerm))
		require.NoError(t, os.WriteFile(abs, []byte(data), 0o644))
	}
	instanceID := randomName()
	_, err = fix.Admin.DB.InsertProvisionerResource(ctx, &database.InsertProvisionerResourceOptions{
		ID:           uuid.NewString(),
		DeploymentID: depl.Deployment.Id,
		Type:         string(provisioner.ResourceTypeRuntime),
		Status:       database.ProvisionerResourceStatusOK,
		Provisioner:  "static",
		Config:       map[string]any{"host": fix.RuntimeURL(), "audience": fix.RuntimeURL()},
	})
	require.NoError(t, err)
	_, err = fix.Admin.DB.UpdateDeploymentUnsafe(ctx, depl.Deployment.Id, &database.UpdateDeploymentUnsafeOptions{
		RuntimeHost:       fix.RuntimeURL(),
		RuntimeInstanceID: instanceID,
		RuntimeAudience:   fix.RuntimeURL(),
		Status:            database.DeploymentStatusRunning,
		StatusMessage:     "Running",
	})
	require.NoError(t, err)
	inst := &drivers.Instance{
		ID:               instanceID,
		Environment:      "prod",
		OLAPConnector:    "duckdb",
		RepoConnector:    "repo",
		CatalogConnector: "catalog",
		AdminConnector:   "admin",
		Connectors: []*runtimev1.Connector{
			{Type: "file", Name: "repo", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": repoDir}))},
			{Type: "duckdb", Name: "duckdb", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": ":memory:", "mode": "readwrite"}))},
			{Type: "sqlite", Name: "catalog", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": fmt.Sprintf("file:%s-catalog?mode=memory&cache=shared", t.Name())}))},
			{Type: "admin", Name: "admin", Config: testruntime.Must(structpb.NewStruct(map[string]any{"admin_url": fix.ExternalURL(), "access_token": tkn.Token().String(), "project_id": proj.ID}))},
		},
	}
	require.NoError(t, fix.Runtime.CreateInstance(ctx, inst))
	// Creating the instance applies the deployment's config from the admin service, which restarts its controller, so this waits for the new one.
	// A wait on the old controller never ends once it's closed, so each wait is bounded and the next try gets the new one.
	require.Eventually(t, func() bool {
		ctrl, err := fix.Runtime.Controller(ctx, inst.ID)
		if err != nil {
			return false
		}
		waitCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if ctrl.WaitUntilIdle(waitCtx, false) != nil {
			return false
		}
		rs, err := ctrl.List(ctx, "", "", false)
		return err == nil && len(rs) == 5
	}, 30*time.Second, 100*time.Millisecond)
	testruntime.RequireReconcileState(t, fix.Runtime, inst.ID, 5, 0, 0)

	adm, release, err := fix.Runtime.Admin(ctx, inst.ID)
	require.NoError(t, err)
	t.Cleanup(release)

	f := &forUserFixture{
		fix:          fix,
		org:          org.Organization.Name,
		project:      project.Project.Name,
		proj:         proj,
		instance:     inst,
		adm:          adm,
		ownerUser:    ownerUser,
		owner:        owner,
		viewerUser:   viewerUser,
		viewer:       viewer,
		outsiderUser: outsiderUser,
	}
	go f.mirrorVirtualFiles(ctx, repoDir)
	return f
}

// mirrorVirtualFiles copies the project's virtual files to the drivers.VirtualFilesDir directory of the instance's repo until ctx is done,
// like the repo of a deployed runtime syncs them when the admin service triggers its project parser.
// The copy can lose the race with that trigger, so it triggers the parser itself a second after a change:
// late enough for the admin service to have looked up the resource it awaits, so it sees the change.
func (f *forUserFixture) mirrorVirtualFiles(ctx context.Context, repoDir string) {
	for {
		files, err := f.fix.Admin.DB.FindVirtualFiles(ctx, f.proj.ID, "prod", time.Time{}, "", 1000)
		if err != nil {
			return
		}
		changed := false
		for _, vf := range files {
			path := filepath.Join(repoDir, drivers.VirtualFilesDir, vf.Path)
			data, err := os.ReadFile(path)
			exists := err == nil
			switch {
			case vf.Deleted && exists:
				_ = os.Remove(path)
				changed = true
			case !vf.Deleted && (!exists || string(data) != string(vf.Data)):
				// Write a temporary file that the parser ignores and rename it, so a parser run never reads a partly written file.
				_ = os.MkdirAll(filepath.Dir(path), os.ModePerm)
				if os.WriteFile(path+".tmp", vf.Data, 0o644) == nil {
					_ = os.Rename(path+".tmp", path)
				}
				changed = true
			}
		}
		if changed {
			f.parsesPending.Add(1)
			time.AfterFunc(time.Second, func() {
				defer f.parsesPending.Add(-1)
				if ctrl, err := f.fix.Runtime.Controller(ctx, f.instance.ID); err == nil {
					_ = ctrl.Reconcile(ctx, runtime.GlobalProjectParserName)
				}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// awaitMirror waits until the parser runs that mirrorVirtualFiles scheduled have been triggered and the instance is idle.
// A test that changes a stored file and then awaits the change calls it first:
// otherwise a parser run scheduled for an earlier change can pick up the new file before the await looks up the resource.
func (f *forUserFixture) awaitMirror(t *testing.T) {
	require.Eventually(t, func() bool {
		if f.parsesPending.Load() > 0 {
			return false
		}
		ctrl, err := f.fix.Runtime.Controller(t.Context(), f.instance.ID)
		if err != nil {
			return false
		}
		waitCtx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		return ctrl.WaitUntilIdle(waitCtx, false) == nil
	}, 30*time.Second, 100*time.Millisecond)
}
