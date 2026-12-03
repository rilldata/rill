package river_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs/river"
	"github.com/rilldata/rill/admin/provisioner"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	riverqueue "github.com/riverqueue/river"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func TestReconcileDeploymentRequeuesOnDesiredStatusChange(t *testing.T) {
	fix := testadmin.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// Create a deployment that should be stopped, with a provisioned resource that stopping it hibernates.
	_, c := fix.NewUser(t)
	_, err := c.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: "requeue-test"})
	require.NoError(t, err)
	_, err = c.CreateProject(ctx, &adminv1.CreateProjectRequest{Org: "requeue-test", Project: "requeue-project", ProdSlots: 1, SkipDeploy: true})
	require.NoError(t, err)
	res, err := c.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{Org: "requeue-test", Project: "requeue-project", Environment: "prod"})
	require.NoError(t, err)
	_, err = fix.Admin.DB.UpdateDeploymentDesiredStatus(ctx, res.Deployment.Id, database.DeploymentStatusStopped)
	require.NoError(t, err)
	pr, err := fix.Admin.DB.InsertProvisionerResource(ctx, &database.InsertProvisionerResourceOptions{
		ID:           uuid.NewString(),
		DeploymentID: res.Deployment.Id,
		Type:         string(provisioner.ResourceTypeRuntime),
		Status:       database.ProvisionerResourceStatusOK,
		Provisioner:  "static",
	})
	require.NoError(t, err)

	// Lock the provisioned resource, so the worker blocks when it hibernates it.
	// The transaction uses the bounded ctx, so it rolls back and frees the worker at the deadline even if the test is stuck.
	txCtx, tx, err := fix.Admin.DB.NewTx(ctx, false)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	_, err = fix.Admin.DB.UpdateProvisionerResource(txCtx, pr.ID, &database.UpdateProvisionerResourceOptions{
		Status:      database.ProvisionerResourceStatusOK,
		Provisioner: "static",
	})
	require.NoError(t, err)

	jobs, ok := fix.Admin.Jobs.(*river.Client)
	require.True(t, ok)
	listParams := riverqueue.NewJobListParams().Kinds(river.ReconcileDeploymentArgs{}.Kind())
	before, err := jobs.RiverClient().JobList(ctx, listParams)
	require.NoError(t, err)

	// Once the worker has started stopping the deployment, start it again (as a restart does) and release the lock.
	// The goroutine only returns errors; the test goroutine checks them, and if the test exits early, the deferred cancel stops it and the cleanup joins it.
	var g errgroup.Group
	g.Go(func() error {
		defer func() { _ = tx.Rollback() }()
		for {
			depl, err := fix.Admin.DB.FindDeployment(ctx, res.Deployment.Id)
			if err != nil {
				return err
			}
			if depl.Status == database.DeploymentStatusStopping {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		_, err := fix.Admin.DB.UpdateDeploymentDesiredStatus(ctx, res.Deployment.Id, database.DeploymentStatusRunning)
		return err
	})
	t.Cleanup(func() { _ = g.Wait() })
	depl := fix.TriggerDeployment(t, "requeue-test", "requeue-project")
	require.NoError(t, g.Wait())
	require.Equal(t, database.DeploymentStatusStopped, depl.Status)

	// The worker should have re-queued itself to reconcile the change it missed.
	after, err := jobs.RiverClient().JobList(ctx, listParams)
	require.NoError(t, err)
	require.Len(t, after.Jobs, len(before.Jobs)+1)
}
