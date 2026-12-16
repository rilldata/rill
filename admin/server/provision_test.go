package server_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/rilldata/rill/admin/provisioner"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestProvision(t *testing.T) {
	ctx := t.Context()
	fix := testadmin.New(t)
	_, _ = fix.NewUser(t) // The first user is a superuser
	_, uc := fix.NewUser(t)
	fix.Admin.ProvisionerSet["fake-clickhouse"] = fakeClickHouseProvisioner{}

	org, err := uc.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	newDeployment := func(name string) string {
		proj, err := uc.CreateProject(ctx, &adminv1.CreateProjectRequest{Org: org.Organization.Name, Project: name, ProdSlots: 1, SkipDeploy: true})
		require.NoError(t, err)
		depl, err := uc.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{Org: org.Organization.Name, Project: proj.Project.Name, Environment: "prod"})
		require.NoError(t, err)
		return depl.Deployment.Id
	}
	provision := func(deploymentID, name string) error {
		_, err := uc.Provision(ctx, &adminv1.ProvisionRequest{
			DeploymentId: deploymentID,
			Type:         string(provisioner.ResourceTypeClickHouse),
			Name:         name,
		})
		return err
	}
	countResources := func(deploymentID string) int {
		prs, err := fix.Admin.DB.FindProvisionerResourcesForDeployment(ctx, deploymentID)
		require.NoError(t, err)
		return len(prs)
	}

	t.Run("rejects runtimes", func(t *testing.T) {
		deplID := newDeployment("runtime")
		args, err := structpb.NewStruct(map[string]any{"slots": 500000, "version": "latest"})
		require.NoError(t, err)
		_, err = uc.Provision(ctx, &adminv1.ProvisionRequest{
			DeploymentId: deplID,
			Type:         string(provisioner.ResourceTypeRuntime),
			Name:         "extra",
			Args:         args,
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, err, `resources of type "runtime" can't be provisioned through this API`)
		require.Zero(t, countResources(deplID))
	})

	t.Run("limit", func(t *testing.T) {
		deplID := newDeployment("limit")
		for i := 0; i < 10; i++ {
			require.NoError(t, provision(deplID, fmt.Sprintf("conn%d", i)))
		}

		err := provision(deplID, "conn10")
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
		require.ErrorContains(t, err, "a deployment can have at most 10 provisioned resources")
		require.Equal(t, 10, countResources(deplID))

		// Existing resources are still returned.
		require.NoError(t, provision(deplID, "conn3"))
	})
}

// fakeClickHouseProvisioner provisions ClickHouse resources without a ClickHouse cluster.
type fakeClickHouseProvisioner struct{}

func (fakeClickHouseProvisioner) Type() string { return "fake-clickhouse" }

func (fakeClickHouseProvisioner) Close() error { return nil }

func (fakeClickHouseProvisioner) Supports(rt provisioner.ResourceType) bool {
	return rt == provisioner.ResourceTypeClickHouse
}

func (fakeClickHouseProvisioner) Provision(ctx context.Context, r *provisioner.Resource, opts *provisioner.ResourceOptions) (*provisioner.Resource, error) {
	return &provisioner.Resource{ID: r.ID, Type: r.Type, State: map[string]any{}, Config: map[string]any{}}, nil
}

func (fakeClickHouseProvisioner) Hibernate(ctx context.Context, r *provisioner.Resource) (*provisioner.Resource, error) {
	return r, nil
}

func (fakeClickHouseProvisioner) Deprovision(ctx context.Context, r *provisioner.Resource) error {
	return nil
}

func (fakeClickHouseProvisioner) SetRuntimeAccessToken(ctx context.Context, r *provisioner.Resource, token string) error {
	return nil
}

func (fakeClickHouseProvisioner) AwaitReady(ctx context.Context, r *provisioner.Resource) error {
	return nil
}

func (fakeClickHouseProvisioner) Check(ctx context.Context) error { return nil }

func (fakeClickHouseProvisioner) CheckResource(ctx context.Context, r *provisioner.Resource, opts *provisioner.ResourceOptions) (*provisioner.Resource, error) {
	return r, nil
}
