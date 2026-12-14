package river_test

import (
	"context"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/jobs/river"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	riverqueue "github.com/riverqueue/river"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCreditBalanceDepletedBlocksDeployments(t *testing.T) {
	fix := testadmin.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// Create an org on the credit trial with a project.
	_, c := fix.NewSuperuser(t)
	_, err := c.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: "depleted"})
	require.NoError(t, err)
	_, err = c.CreateProject(ctx, &adminv1.CreateProjectRequest{Org: "depleted", Project: "proj", ProdSlots: 1, SkipDeploy: true})
	require.NoError(t, err)
	customerID := "cus-depleted"
	_, err = c.SudoUpdateOrganizationBillingCustomer(ctx, &adminv1.SudoUpdateOrganizationBillingCustomerRequest{Org: "depleted", BillingCustomerId: &customerID})
	require.NoError(t, err)
	org, err := fix.Admin.DB.FindOrganizationByName(ctx, "depleted")
	require.NoError(t, err)
	_, err = fix.Admin.DB.UpsertBillingIssue(ctx, &database.UpsertBillingIssueOptions{
		OrgID:     org.ID,
		Type:      database.BillingIssueTypeOnCreditTrial,
		Metadata:  &database.BillingIssueMetadataOnCreditTrial{},
		EventTime: time.Now(),
	})
	require.NoError(t, err)

	// The noop biller reports a zero balance, so the worker treats the credits as depleted.
	err = river.NewCreditBalanceDepletedWorker(fix.Admin, zap.NewNop()).Work(ctx, &riverqueue.Job[river.CreditBalanceDepletedArgs]{
		Args: river.CreditBalanceDepletedArgs{BillingCustomerID: customerID},
	})
	require.NoError(t, err)

	org, err = fix.Admin.DB.FindOrganization(ctx, org.ID)
	require.NoError(t, err)
	require.Zero(t, org.QuotaProjects)
	require.Zero(t, org.QuotaDeployments)
	require.Zero(t, org.QuotaSlotsTotal)
	require.Zero(t, org.QuotaSlotsPerDeployment)
	require.Zero(t, org.QuotaOutstandingInvites)
	require.Zero(t, org.QuotaStorageLimitBytesPerDeployment)
	require.Zero(t, org.QuotaSeats)

	_, err = fix.Admin.DB.FindBillingIssueByTypeForOrg(ctx, org.ID, database.BillingIssueTypeTrialCreditsDepleted)
	require.NoError(t, err)
	_, err = fix.Admin.DB.FindBillingIssueByTypeForOrg(ctx, org.ID, database.BillingIssueTypeOnCreditTrial)
	require.ErrorIs(t, err, database.ErrNotFound)

	// CreateDeployment doesn't check billing issues, so the zero quota is what blocks it.
	_, err = c.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{Org: "depleted", Project: "proj", Environment: "prod"})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.ErrorContains(t, err, "quota exceeded")
}
