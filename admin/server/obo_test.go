package server_test

import (
	"fmt"
	"testing"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestAlertAndReportOBOEmail checks which user the admin service lets alerts and reports run as on connectors that query as the signed-in user (OBO).
// Alerts and reports run as their creator only if the creator made them in Rill Cloud and can still access the project,
// since the owner annotation of a resource can also be set in project files.
func TestAlertAndReportOBOEmail(t *testing.T) {
	fix := testadmin.New(t)
	ctx := t.Context()

	// The first user becomes a superuser, so the second one owns the org to avoid confounding effects.
	_, _ = fix.NewUser(t)
	owner, ownerClient := fix.NewUser(t)
	member, _ := fix.NewUser(t)
	outsider, _ := fix.NewUser(t)

	org, err := ownerClient.CreateOrganization(ctx, &adminv1.CreateOrganizationRequest{Name: randomName()})
	require.NoError(t, err)
	_, err = ownerClient.CreateProject(ctx, &adminv1.CreateProjectRequest{
		Org:        org.Organization.Name,
		Project:    "proj",
		ProdSlots:  1,
		SkipDeploy: true,
	})
	require.NoError(t, err)
	_, err = ownerClient.CreateDeployment(ctx, &adminv1.CreateDeploymentRequest{
		Org:         org.Organization.Name,
		Project:     "proj",
		Environment: "prod",
	})
	require.NoError(t, err)
	proj, err := fix.Admin.DB.FindProjectByName(ctx, org.Organization.Name, "proj")
	require.NoError(t, err)
	_, err = ownerClient.AddProjectMemberUser(ctx, &adminv1.AddProjectMemberUserRequest{
		Org:     org.Organization.Name,
		Project: proj.Name,
		Email:   member.Email,
		Role:    "viewer",
	})
	require.NoError(t, err)

	// createManaged saves the virtual file of an alert or report that ownerID created in Rill Cloud.
	createManaged := func(t *testing.T, path, ownerID string) {
		err := fix.Admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
			ProjectID:    proj.ID,
			Environment:  "prod",
			Path:         path,
			OwnerID:      nil,
			EmbedOwnerID: nil,
			Data:         fmt.Appendf(nil, "type: alert\nannotations:\n  admin_managed: true\n  admin_owner_user_id: %s\n", ownerID),
		})
		require.NoError(t, err)
	}

	// getAlertMeta calls GetAlertMeta the way the runtime does for an alert owned by ownerID that runs for forUserID.
	getAlertMeta := func(t *testing.T, name, ownerID, forUserID string) *adminv1.GetAlertMetaResponse {
		res, err := ownerClient.GetAlertMeta(ctx, &adminv1.GetAlertMetaRequest{
			ProjectId:       proj.ID,
			Alert:           name,
			Annotations:     map[string]string{"admin_owner_user_id": ownerID},
			QueryFor:        &adminv1.GetAlertMetaRequest_QueryForUserId{QueryForUserId: forUserID},
			OwnerId:         ownerID,
			EmailRecipients: []string{member.Email},
		})
		require.NoError(t, err)
		return res
	}

	t.Run("alert created in Rill Cloud runs as its creator", func(t *testing.T) {
		createManaged(t, "alerts/a1.yaml", owner.ID)
		require.Equal(t, owner.Email, getAlertMeta(t, "a1", owner.ID, owner.ID).QueryForOboEmail)
	})

	t.Run("alert does not run as a user it was not created by", func(t *testing.T) {
		// Defined in project files, with an owner annotation.
		require.Empty(t, getAlertMeta(t, "a-code", owner.ID, owner.ID).QueryForOboEmail)

		// Created in Rill Cloud by someone else.
		createManaged(t, "alerts/a2.yaml", member.ID)
		require.Empty(t, getAlertMeta(t, "a2", owner.ID, owner.ID).QueryForOboEmail)

		// Created in Rill Cloud, but runs for another user.
		createManaged(t, "alerts/a3.yaml", owner.ID)
		require.Empty(t, getAlertMeta(t, "a3", owner.ID, member.ID).QueryForOboEmail)

		// Created by a user who can no longer access the project.
		createManaged(t, "alerts/a4.yaml", outsider.ID)
		require.Empty(t, getAlertMeta(t, "a4", outsider.ID, outsider.ID).QueryForOboEmail)
	})

	// getReportMeta calls GetReportMeta the way the runtime does for a report owned by ownerID, and returns the OBO email of each delivery.
	getReportMeta := func(t *testing.T, name, ownerID, webOpenMode string, recipients ...string) map[string]string {
		res, err := ownerClient.GetReportMeta(ctx, &adminv1.GetReportMetaRequest{
			ProjectId:       proj.ID,
			Report:          name,
			OwnerId:         ownerID,
			EmailRecipients: recipients,
			AnonRecipients:  true,
			ExecutionTime:   timestamppb.Now(),
			Resources:       []*adminv1.ResourceName{{Type: runtime.ResourceKindReport, Name: name}},
			WebOpenMode:     webOpenMode,
		})
		require.NoError(t, err)
		emails := make(map[string]string, len(res.DeliveryMeta))
		for recipient, d := range res.DeliveryMeta {
			emails[recipient] = d.OboEmail
		}
		return emails
	}

	t.Run("creator mode report runs as its creator for every recipient", func(t *testing.T) {
		createManaged(t, "reports/r1.yaml", owner.ID)
		got := getReportMeta(t, "r1", owner.ID, "creator", owner.Email, member.Email, "someone@example.com")
		require.Equal(t, map[string]string{
			owner.Email:           owner.Email,
			member.Email:          owner.Email,
			"someone@example.com": owner.Email,
			"":                    owner.Email,
		}, got)

		// Not if the report is defined in project files, since it would send the owner's data to recipients the owner didn't pick.
		got = getReportMeta(t, "r-code", owner.ID, "creator", owner.Email, member.Email)
		require.Equal(t, map[string]string{owner.Email: "", member.Email: "", "": ""}, got)
	})

	t.Run("recipient mode report runs as each recipient", func(t *testing.T) {
		got := getReportMeta(t, "r-code", owner.ID, "recipient", owner.Email, member.Email, outsider.Email, "someone@example.com")
		require.Equal(t, map[string]string{
			owner.Email:           owner.Email,
			member.Email:          member.Email,
			outsider.Email:        "",
			"someone@example.com": "",
			"":                    "",
		}, got)
	})
}
