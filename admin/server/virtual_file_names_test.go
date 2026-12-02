package server_test

import (
	"context"
	"testing"

	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestManagedResourceNameValidation checks that the RPCs that build a virtual file path from an alert or report name reject names with a "/".
// Such names would let the path escape the virtual directory on the runtime.
// The check is the validate rule on the request messages' name field.
func TestManagedResourceNameValidation(t *testing.T) {
	fix := testadmin.New(t)
	_, uc := fix.NewUser(t)

	org, err := uc.CreateOrganization(t.Context(), &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	proj, err := uc.CreateProject(t.Context(), &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    randomName(),
		SkipDeploy: true,
	})
	require.NoError(t, err)
	o, p := org.Organization.Name, proj.Project.Name

	calls := map[string]func(ctx context.Context, name string) error{
		"EditAlert": func(ctx context.Context, name string) error {
			_, err := uc.EditAlert(ctx, &adminv1.EditAlertRequest{Org: o, Project: p, Name: name, Options: &adminv1.AlertOptions{}})
			return err
		},
		"UnsubscribeAlert": func(ctx context.Context, name string) error {
			_, err := uc.UnsubscribeAlert(ctx, &adminv1.UnsubscribeAlertRequest{Org: o, Project: p, Name: name})
			return err
		},
		"DeleteAlert": func(ctx context.Context, name string) error {
			_, err := uc.DeleteAlert(ctx, &adminv1.DeleteAlertRequest{Org: o, Project: p, Name: name})
			return err
		},
		"EditReport": func(ctx context.Context, name string) error {
			_, err := uc.EditReport(ctx, &adminv1.EditReportRequest{Org: o, Project: p, Name: name, Options: &adminv1.ReportOptions{}})
			return err
		},
		"UnsubscribeReport": func(ctx context.Context, name string) error {
			_, err := uc.UnsubscribeReport(ctx, &adminv1.UnsubscribeReportRequest{Org: o, Project: p, Name: name})
			return err
		},
		"DeleteReport": func(ctx context.Context, name string) error {
			_, err := uc.DeleteReport(ctx, &adminv1.DeleteReportRequest{Org: o, Project: p, Name: name})
			return err
		},
	}
	for method, call := range calls {
		for _, name := range []string{"../../../../other/models/pwn", "a/b", "/abs", "..//x"} {
			err := call(t.Context(), name)
			require.Equal(t, codes.InvalidArgument, status.Code(err), "%s(%q): %v", method, name, err)
		}
		// A valid name passes validation and fails later, because the project has no deployment.
		err := call(t.Context(), "my-alert-1a2b3c4d")
		require.NotEqual(t, codes.InvalidArgument, status.Code(err), "%s: %v", method, err)
	}
}
