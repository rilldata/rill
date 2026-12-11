package admin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/authtoken"
	"github.com/rilldata/rill/admin/provisioner"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/client"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// ErrDeploymentNotReady is returned when a deployment's runtime is not yet available.
var ErrDeploymentNotReady = errors.New("deployment not ready")

type CreateDeploymentOptions struct {
	ProjectID   string
	OwnerUserID *string
	Environment string
	Branch      string
	Editable    bool
}

func (s *Service) CreateDeployment(ctx context.Context, opts *CreateDeploymentOptions) (*database.Deployment, error) {
	// Create the deployment
	depl, err := s.DB.InsertDeployment(ctx, &database.InsertDeploymentOptions{
		ProjectID:         opts.ProjectID,
		OwnerUserID:       opts.OwnerUserID,
		Environment:       opts.Environment,
		Branch:            opts.Branch,
		Editable:          opts.Editable,
		RuntimeHost:       "",                               // Will be populated after provisioning in startDeploymentInner
		RuntimeInstanceID: "",                               // Will be populated after provisioning in startDeploymentInner
		RuntimeAudience:   "",                               // Will be populated after provisioning in startDeploymentInner
		Status:            database.DeploymentStatusPending, // Initial status is pending so we can return a valid deployment state immediately
		StatusMessage:     "Provisioning...",
		DesiredStatus:     database.DeploymentStatusRunning,
	})
	if err != nil {
		return nil, err
	}

	// Trigger reconcile deployment job
	err = s.triggerDeploymentReconcileJob(ctx, depl.ID)
	if err != nil {
		return nil, err
	}

	return depl, nil
}

func (s *Service) StartDeployment(ctx context.Context, depl *database.Deployment) (*database.Deployment, error) {
	// Update the desired deployment status to running
	depl1, err := s.DB.UpdateDeploymentDesiredStatus(ctx, depl.ID, database.DeploymentStatusRunning)
	if err != nil {
		return nil, err
	}

	// Trigger reconcile deployment job
	err = s.triggerDeploymentReconcileJob(ctx, depl.ID)
	if err != nil {
		return nil, err
	}

	return depl1, nil
}

func (s *Service) StopDeployment(ctx context.Context, depl *database.Deployment) error {
	// Update the deployment desired status to stopped
	_, err := s.DB.UpdateDeploymentDesiredStatus(ctx, depl.ID, database.DeploymentStatusStopped)
	if err != nil {
		return err
	}

	// Trigger reconcile deployment job
	err = s.triggerDeploymentReconcileJob(ctx, depl.ID)
	if err != nil {
		return err
	}

	return nil
}

func (s *Service) UpdateDeployment(ctx context.Context, depl *database.Deployment, branch string) error {
	// Update the deployment with the new branch (or existing branch) and set existing desired status to retrigger reconcile flow
	var err error
	if branch != depl.Branch {
		_, err = s.DB.UpdateDeploymentSafe(ctx, depl.ID, &database.UpdateDeploymentSafeOptions{
			DesiredStatus: depl.DesiredStatus,
			Branch:        branch,
		})
	} else {
		_, err = s.DB.UpdateDeploymentDesiredStatus(ctx, depl.ID, depl.DesiredStatus)
	}
	if err != nil {
		return err
	}

	// Trigger reconcile deployment job
	err = s.triggerDeploymentReconcileJob(ctx, depl.ID)
	if err != nil {
		return err
	}

	return nil
}

func (s *Service) TeardownDeployment(ctx context.Context, depl *database.Deployment) error {
	// Update the desired deployment status to deleted
	_, err := s.DB.UpdateDeploymentDesiredStatus(ctx, depl.ID, database.DeploymentStatusDeleted)
	if err != nil {
		return err
	}

	// Trigger reconcile deployment job
	err = s.triggerDeploymentReconcileJob(ctx, depl.ID)
	if err != nil {
		return err
	}

	return nil
}

// UpdateDeploymentsForProject updates the deployments of a project.
// An empty environment updates deployments in all environments.
// Care must be taken to avoid one broken deployment from blocking updates to other healthy deployments.
func (s *Service) UpdateDeploymentsForProject(ctx context.Context, p *database.Project, environment string) error {
	ds, err := s.DB.FindDeploymentsForProject(ctx, p.ID, environment, "")
	if err != nil {
		return err
	}

	grp, ctx := errgroup.WithContext(ctx)
	grp.SetLimit(100)
	var prodErr error
	for _, d := range ds {
		grp.Go(func() error {
			// If this is the primary prod deployment and the primary branch has changed, update the deployment branch too.
			branch := d.Branch
			if p.PrimaryDeploymentID != nil && *p.PrimaryDeploymentID == d.ID && p.PrimaryBranch != d.Branch {
				branch = p.PrimaryBranch
			}
			err := s.UpdateDeployment(ctx, d, branch)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if p.PrimaryDeploymentID != nil && *p.PrimaryDeploymentID == d.ID {
					prodErr = err
				}
				s.Logger.Warn("failed to update deployment", zap.String("deployment_id", d.ID), zap.Error(err), observability.ZapCtx(ctx))
			}
			return nil
		})
	}

	err = grp.Wait()
	if err != nil {
		return err
	}

	return prodErr
}

// StartDeploymentInner provisions a runtime and initializes an instance on it.
// The implementation is idempotent, enabling it to be called from a retryable background job.
func (s *Service) StartDeploymentInner(ctx context.Context, depl *database.Deployment) error {
	// Find project and organization
	proj, err := s.DB.FindProject(ctx, depl.ProjectID)
	if err != nil {
		return err
	}

	org, err := s.DB.FindOrganization(ctx, proj.OrganizationID)
	if err != nil {
		return err
	}

	// Prepare deployment annotations
	annotations := s.NewDeploymentAnnotations(org, proj, depl.Environment)

	// Resolve slots based on environment
	slots, err := resolveSlots(proj, depl.Environment)
	if err != nil {
		return err
	}

	// Resolve the provisioner.
	// The project-level provisioner takes precedence, then the org-level default, then the global default.
	// If the runtime was previously provisioned, a project-level or org-level provisioner that differs from its current provisioner moves it to the new provisioner.
	// The global default only applies to newly provisioned runtimes, so changing it doesn't move every existing deployment.
	provisionerName := proj.Provisioner
	if provisionerName == "" {
		provisionerName = org.DefaultProvisioner
	}
	pr, ok, err := s.FindProvisionedRuntimeResource(ctx, depl.ID)
	if err != nil {
		return err
	}
	if ok {
		if provisionerName == "" {
			provisionerName = pr.Provisioner
		} else if pr.Provisioner != provisionerName {
			// Switch the provisioner resource over to the new provisioner before provisioning it.
			// This happens when the project's or org's provisioner was changed while the deployment was stopped.
			// (Running deployments keep their current provisioner; see UpdateDeploymentInner.)
			err = s.switchRuntimeProvisioner(ctx, depl, pr, provisionerName)
			if err != nil {
				return err
			}
		}
	}
	if provisionerName == "" {
		provisionerName = s.opts.DefaultProvisioner
	}

	// Provision the runtime
	r, err := s.provisionRuntime(ctx, &provisionRuntimeOptions{
		DeploymentID:   depl.ID,
		Environment:    depl.Environment,
		Provisioner:    provisionerName,
		Slots:          slots,
		Version:        proj.ProdVersion,
		OverrideDiskGB: proj.OverrideDiskGB,
		Annotations:    annotations.ToMap(),
	})
	if err != nil {
		return err
	}
	cfg, err := provisioner.NewRuntimeConfig(r.Config)
	if err != nil {
		return err
	}

	// Update the deployment with the runtime details
	instanceID := strings.ReplaceAll(r.ID, "-", "") // Use the provisioned resource ID without dashes as the instance ID
	depl, err = s.DB.UpdateDeploymentUnsafe(ctx, depl.ID, &database.UpdateDeploymentUnsafeOptions{
		RuntimeHost:       cfg.Host,
		RuntimeInstanceID: instanceID,
		RuntimeAudience:   cfg.Audience,
		Status:            database.DeploymentStatusPending,
		StatusMessage:     "Creating instance...",
	})
	if err != nil {
		return err
	}

	// Connect to the runtime
	rt, err := s.OpenRuntimeClient(depl)
	if err != nil {
		return err
	}
	defer rt.Close()

	// If the instance already exists, we can return now.
	// This happens when the deployment is being resumed from hibernation (provisioner resource was hibernated, not deprovisioned).
	// It can also happen since the operation is idempotent and may be retried.
	_, err = rt.GetInstance(ctx, &runtimev1.GetInstanceRequest{InstanceId: instanceID})
	if err != nil && status.Code(err) != codes.NotFound {
		return err
	}
	if err == nil {
		// Instance already exists (resumed from hibernation). Call ReloadConfig to pick up any variable or config changes that occurred while stopped.
		// We rotate the token since the provisioner may not have it (e.g. after the deployment moved to another provisioner).
		err = s.rotateDeploymentAuthTokens(ctx, depl, rt)
		if err != nil {
			return err
		}
		_, err = rt.ReloadConfig(ctx, &runtimev1.ReloadConfigRequest{InstanceId: instanceID})
		if err != nil {
			return err
		}
		return nil
	}

	// Create an access token that it can use to authenticate with the admin server.
	dat, err := s.issueRuntimeAuthToken(ctx, depl)
	if err != nil {
		return err
	}

	// Prepare connectors
	adminConfig, err := structpb.NewStruct(map[string]any{
		"admin_url":    s.opts.ExternalURL,
		"access_token": dat.Token().String(),
		"project_id":   depl.ProjectID,
	})
	if err != nil {
		return err
	}

	duckdbConfig, err := cfg.DuckdbConfig().AsMap()
	if err != nil {
		return err
	}
	duckdbConfigPb, err := structpb.NewStruct(duckdbConfig)
	if err != nil {
		return err
	}
	connectors := []*runtimev1.Connector{
		// The admin connector
		{
			Name:   "admin",
			Type:   "admin",
			Config: adminConfig,
		},
		// Always configure a DuckDB connector, even if it's not set as the default OLAP connector
		{
			Name:   "duckdb",
			Type:   "duckdb",
			Config: duckdbConfigPb,
		},
	}

	// Construct the full frontend URL including custom domain (if any) and org/project path
	frontendURL := s.URLs.WithCustomDomain(org.CustomDomain).Project(org.Name, proj.Name)

	// Resolve variables based on environment
	vars, systemVars, err := s.ResolveVariables(ctx, depl)
	if err != nil {
		return err
	}
	// base variables are returned first followed by environment specific variables, so we can just iterate once and overlay them in order
	v := map[string]string{}
	for _, variable := range vars {
		v[variable.Name] = variable.Value
	}

	// Create the instance
	_, err = rt.CreateInstance(ctx, &runtimev1.CreateInstanceRequest{
		InstanceId:      instanceID,
		Environment:     depl.Environment,
		OlapConnector:   "duckdb", // Default OLAP connector for backwards compatibility with projects that don't specify olap_connector in rill.yaml
		RepoConnector:   "admin",
		AdminConnector:  "admin",
		AiConnector:     "admin",
		Connectors:      connectors,
		Variables:       v,
		SystemVariables: systemVars,
		Annotations:     annotations.ToMap(),
		FrontendUrl:     frontendURL,
	})
	if err != nil {
		return err
	}

	// Revoke tokens from before a provisioner switch, which discards the old instance.
	err = s.DB.DeleteDeploymentAuthTokensForDeployment(ctx, depl.ID, dat.Token().ID.String())
	if err != nil {
		return err
	}

	// Deployment is ready to use
	return nil
}

// switchRuntimeProvisioner moves a deployment's runtime provisioner resource to a different provisioner.
// It deprovisions the resource with its current provisioner, then resets it to a pending resource for the new provisioner.
// The resource keeps its ID, which preserves the deployment's instance ID and other identifiers derived from it (such as the runtime's metastore backups).
// The caller is responsible for provisioning the resource with the new provisioner afterwards.
//
// It must only be called from StartDeploymentInner.
// The implementation is idempotent: if it fails after deprovisioning, a retry deprovisions again (which is a no-op) before resetting the resource.
func (s *Service) switchRuntimeProvisioner(ctx context.Context, depl *database.Deployment, pr *database.ProvisionerResource, newProvisioner string) error {
	// Check the new provisioner is valid before tearing down the old resource.
	newP, ok := s.ProvisionerSet[newProvisioner]
	if !ok {
		return fmt.Errorf("provisioner: the requested provisioner %q is not in the provisioner set", newProvisioner)
	}
	if !newP.Supports(provisioner.ResourceType(pr.Type)) {
		return fmt.Errorf("provisioner: the requested provisioner %q does not support resource type %q", newProvisioner, pr.Type)
	}

	s.Logger.Info("start deployment: switching runtime provisioner", zap.String("deployment_id", depl.ID), zap.String("provision_id", pr.ID), zap.String("old_provisioner", pr.Provisioner), zap.String("new_provisioner", newProvisioner), observability.ZapCtx(ctx))

	// Deprovision the resource with the old provisioner.
	// This is best effort: a failure leaks the old resource, which is an internal issue that shouldn't block the deployment from starting.
	// NOTE: Unlike DeleteDeploymentInner, we don't call DeleteInstance on the old runtime.
	// It deletes the instance's data in object storage, which the new runtime may need to restore from.
	oldP, ok := s.ProvisionerSet[pr.Provisioner]
	if !ok {
		s.Logger.Warn("provisioner: deprovisioning skipped, provisioner not found", zap.String("deployment_id", depl.ID), zap.String("provisioner", pr.Provisioner), zap.String("provision_id", pr.ID), observability.ZapCtx(ctx))
	} else {
		err := oldP.Deprovision(ctx, &provisioner.Resource{
			ID:     pr.ID,
			Type:   provisioner.ResourceType(pr.Type),
			State:  pr.State,
			Config: pr.Config,
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.Logger.Error("provisioner: failed to deprovision resource with old provisioner, it may need to be cleaned up manually", zap.String("deployment_id", depl.ID), zap.String("provisioner", pr.Provisioner), zap.String("provision_id", pr.ID), zap.Error(err), observability.ZapCtx(ctx))
		}
	}

	// Reset the resource for the new provisioner.
	// The state and config must be cleared since they are specific to the old provisioner.
	_, err := s.DB.UpdateProvisionerResource(ctx, pr.ID, &database.UpdateProvisionerResourceOptions{
		Status:        database.ProvisionerResourceStatusPending,
		StatusMessage: "Provisioning...",
		Provisioner:   newProvisioner,
		Args:          pr.Args,
		State:         nil,
		Config:        nil,
	})
	if err != nil {
		return err
	}

	s.Logger.Info("start deployment: switched runtime provisioner", zap.String("deployment_id", depl.ID), zap.String("provision_id", pr.ID), zap.String("old_provisioner", pr.Provisioner), zap.String("new_provisioner", newProvisioner), observability.ZapCtx(ctx))
	return nil
}

// StopDeploymentInner stops a deployment by checkpointing it and hibernating its provisioner resources.
// Persistent state (e.g. the runtime's PVC) is preserved across stop/start so that restarts are fast.
// The implementation is idempotent, enabling it to be called from a retryable background job.
func (s *Service) StopDeploymentInner(ctx context.Context, depl *database.Deployment) error {
	// Connect to the deployment's runtime and checkpoint repo changes if editable.
	// Best effort: if the runtime is unreachable (e.g. already gone or partially torn down), we proceed to hibernate the provisioner resources anyway.
	if depl.Editable {
		rt, err := s.OpenRuntimeClient(depl)
		if err != nil {
			s.Logger.Info("failed to open runtime client for deployment stop", zap.String("deployment_id", depl.ID), zap.String("runtime_instance_id", depl.RuntimeInstanceID), zap.Error(err), observability.ZapCtx(ctx))
		} else {
			defer rt.Close()

			_, err = rt.GitPush(ctx, &runtimev1.GitPushRequest{
				InstanceId:    depl.RuntimeInstanceID,
				CommitMessage: "Auto checkpoint",
			})
			if err != nil {
				s.Logger.Error("failed to checkpoint repo changes", zap.String("deployment_id", depl.ID), zap.String("runtime_instance_id", depl.RuntimeInstanceID), zap.Error(err), observability.ZapCtx(ctx))
			}
		}
	}

	// Hibernate all provisioned resources for the deployment.
	// Hibernation is a lighter-weight alternative to deprovisioning that attempts to preserve persistent state.
	prs, err := s.DB.FindProvisionerResourcesForDeployment(ctx, depl.ID)
	if err != nil {
		return err
	}
	for _, pr := range prs {
		p, ok := s.ProvisionerSet[pr.Provisioner]
		if !ok {
			s.Logger.Warn("provisioner: hibernation skipped, provisioner not found", zap.String("deployment_id", depl.ID), zap.String("provisioner", pr.Provisioner), zap.String("provision_id", pr.ID), observability.ZapCtx(ctx))
			continue
		}

		r, err := p.Hibernate(ctx, &provisioner.Resource{
			ID:     pr.ID,
			Type:   provisioner.ResourceType(pr.Type),
			State:  pr.State,
			Config: pr.Config,
		})
		if err != nil {
			return err
		}

		_, err = s.DB.UpdateProvisionerResource(ctx, pr.ID, &database.UpdateProvisionerResourceOptions{
			Status:        database.ProvisionerResourceStatusOK,
			StatusMessage: "",
			Provisioner:   pr.Provisioner,
			Args:          pr.Args,
			State:         r.State,
			Config:        r.Config,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// DeleteDeploymentInner deletes a deployment by deprovisioning its runtime instance and resources.
// Unlike StopDeploymentInner, this deletes all provisioned resources, wiping persistent state.
// The implementation is idempotent, enabling it to be called from a retryable background job.
func (s *Service) DeleteDeploymentInner(ctx context.Context, depl *database.Deployment) error {
	// If the deployment is running, try to do a graceful delete.
	// It may not be running if it was previously stopped/hibernated.
	// Best effort is okay here since instance deletion is not really that important when using the Kubernetes provisioner.
	if depl.RuntimeHost != "" && depl.RuntimeInstanceID != "" {
		rt, err := s.OpenRuntimeClient(depl)
		if err != nil {
			s.Logger.Info("failed to open runtime client for deployment deletion", zap.String("deployment_id", depl.ID), zap.String("runtime_instance_id", depl.RuntimeInstanceID), zap.Error(err), observability.ZapCtx(ctx))
		} else {
			defer rt.Close()

			// Mirrors the checkpointing from StopDeploymentInner.
			if depl.Editable {
				_, err = rt.GitPush(ctx, &runtimev1.GitPushRequest{
					InstanceId:    depl.RuntimeInstanceID,
					CommitMessage: "Auto checkpoint",
				})
				if err != nil {
					s.Logger.Warn("failed to checkpoint repo changes", zap.String("deployment_id", depl.ID), zap.String("runtime_instance_id", depl.RuntimeInstanceID), zap.Error(err), observability.ZapCtx(ctx))
				}
			}

			// Graceful instance deletion.
			// (In practice, with the Kubernetes provisioner where we anyway delete the disk, this isn't that important.)
			_, err = rt.DeleteInstance(ctx, &runtimev1.DeleteInstanceRequest{
				InstanceId: depl.RuntimeInstanceID,
			})
			if err != nil {
				s.Logger.Warn("failed to delete instance", zap.String("deployment_id", depl.ID), zap.String("runtime_instance_id", depl.RuntimeInstanceID), zap.Error(err), observability.ZapCtx(ctx))
			}
		}
	}

	// Deprovision and delete all provisioned resources for the deployment.
	prs, err := s.DB.FindProvisionerResourcesForDeployment(ctx, depl.ID)
	if err != nil {
		return err
	}
	for _, pr := range prs {
		p, ok := s.ProvisionerSet[pr.Provisioner]
		if !ok {
			s.Logger.Warn("provisioner: deprovisioning skipped, provisioner not found", zap.String("deployment_id", depl.ID), zap.String("provisioner", pr.Provisioner), zap.String("provision_id", pr.ID), observability.ZapCtx(ctx))
		} else {
			err = p.Deprovision(ctx, &provisioner.Resource{
				ID:     pr.ID,
				Type:   provisioner.ResourceType(pr.Type),
				State:  pr.State,
				Config: pr.Config,
			})
			if err != nil {
				return err
			}
		}

		err = s.DB.DeleteProvisionerResource(ctx, pr.ID)
		if err != nil {
			return err
		}
	}

	// delete the deployment's branch if it is an editable deployment
	if depl.Editable {
		proj, err := s.DB.FindProject(ctx, depl.ProjectID)
		if err != nil {
			return err
		}
		if depl.Branch != "" && depl.Branch != proj.PrimaryBranch && proj.GithubInstallationID != nil && proj.GithubRepoID != nil && proj.GitRemote != nil {
			err = s.Github.DeleteBranch(ctx, *proj.GithubInstallationID, *proj.GithubRepoID, *proj.GitRemote, depl.Branch)
			if err != nil && !errors.Is(err, ErrBranchNotFound) {
				return err
			}
		}
	}

	// Delete the deployment from the database.
	err = s.DB.DeleteDeployment(ctx, depl.ID)
	if err != nil {
		return err
	}

	return nil
}

// UpdateDeploymentInner reconciles a running deployment towards its desired configuration.
// It compares the deployment's desired provisioning args against the currently provisioned args
// and only reprovisions the runtime when they differ (e.g. slots, version or disk changed).
// Otherwise it runs a lightweight, drift-aware health check of the deployment's provisioner resources.
// In both cases it reloads the runtime config, which is itself change-aware and cheap when nothing has changed,
// so that variable/branch/annotation changes still propagate promptly.
// The implementation is idempotent, enabling it to be called from a retryable background job
// (both for explicit updates and for periodic reconciliation).
func (s *Service) UpdateDeploymentInner(ctx context.Context, d *database.Deployment) error {
	// Find project and organization
	proj, err := s.DB.FindProject(ctx, d.ProjectID)
	if err != nil {
		return err
	}

	org, err := s.DB.FindOrganization(ctx, proj.OrganizationID)
	if err != nil {
		return err
	}

	// Find the runtime provisioned for this deployment
	pr, ok, err := s.FindProvisionedRuntimeResource(ctx, d.ID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("can't update deployment %q because its runtime has not been initialized yet", d.ID)
	}

	// Resolve slots based on environment
	slots, err := resolveSlots(proj, d.Environment)
	if err != nil {
		return err
	}

	// Determine the desired provisioning args and compare them against the currently provisioned args.
	// s.Provision persists the provisioned args on the resource, so this is a stable, stateless way to detect
	// whether the runtime actually needs to be reprovisioned. Other kinds of drift (e.g. templates, billing plan,
	// custom domain) are handled by the drift-aware resource check below.
	desiredArgs := &provisioner.RuntimeArgs{
		Slots:          slots,
		Version:        proj.ProdVersion,
		Environment:    d.Environment,
		OverrideDiskGB: proj.OverrideDiskGB,
	}
	currentArgs, err := provisioner.NewRuntimeArgs(pr.Args)
	if err != nil {
		return err
	}

	if reflect.DeepEqual(desiredArgs, currentArgs) {
		// No provisioning args changed. Run a drift-aware health check of the deployment's provisioner
		// resources instead of reprovisioning.
		err = s.CheckDeploymentInner(ctx, d)
		if err != nil {
			return err
		}
	} else {
		// Provisioning args changed. Mark the deployment as updating while we reprovision the runtime.
		d, err = s.DB.UpdateDeploymentStatus(ctx, d.ID, database.DeploymentStatusUpdating, "Updating...")
		if err != nil {
			return err
		}

		// Reprovision the runtime.
		// This is idempotent and will (partially) update the existing provisioned runtime.
		annotations := s.NewDeploymentAnnotations(org, proj, d.Environment)
		_, err = s.provisionRuntime(ctx, &provisionRuntimeOptions{
			DeploymentID: d.ID,
			Environment:  d.Environment,
			// NOTE: Passing the already provisioned resource's provisioner (not the project's or org's).
			// Running deployments keep their current provisioner.
			// A change to the project's or org's provisioner is applied by StartDeploymentInner the next time the deployment is (re)started.
			Provisioner:    pr.Provisioner,
			Slots:          slots,
			Version:        proj.ProdVersion,
			OverrideDiskGB: proj.OverrideDiskGB,
			Annotations:    annotations.ToMap(),
		})
		if err != nil {
			return err
		}
	}

	// Connect to the runtime and call ReloadConfig.
	// The runtime will pull the latest variables, annotations, and frontend_url from the admin service,
	// and will also force a repo pull if the deployment config has changed.
	// ReloadConfig is change-aware and cheap (no repo pull or controller restart) when nothing has changed.
	rt, err := s.OpenRuntimeClient(d)
	if err != nil {
		return err
	}
	defer rt.Close()
	err = s.ensureDeploymentAuthToken(ctx, d, rt)
	if err != nil {
		return err
	}
	_, err = rt.ReloadConfig(ctx, &runtimev1.ReloadConfigRequest{
		InstanceId: d.RuntimeInstanceID,
	})
	if err != nil {
		return err
	}

	return nil
}

// RotateDeploymentAuthTokens revokes a deployment's auth tokens.
// If the deployment has a runtime instance, it first pushes a new token to it, so the instance never holds a revoked token.
// Stopped deployments get a new token when they're resumed (see StartDeploymentInner).
func (s *Service) RotateDeploymentAuthTokens(ctx context.Context, depl *database.Deployment) error {
	switch depl.Status {
	case database.DeploymentStatusStopped, database.DeploymentStatusDeleted:
		return s.DB.DeleteDeploymentAuthTokensForDeployment(ctx, depl.ID, "")
	case database.DeploymentStatusRunning, database.DeploymentStatusUpdating, database.DeploymentStatusErrored:
	default:
		return fmt.Errorf("deployment is %s; retry once it's settled", depl.Status)
	}

	rt, err := s.OpenRuntimeClient(depl)
	if err != nil {
		return err
	}
	defer rt.Close()

	return s.rotateDeploymentAuthTokens(ctx, depl, rt)
}

func (s *Service) rotateDeploymentAuthTokens(ctx context.Context, depl *database.Deployment, rt *client.Client) error {
	tkn, err := s.pushDeploymentAuthToken(ctx, depl, rt)
	if err != nil {
		// Keep the old and new tokens since the instance may hold either.
		return err
	}
	return s.DB.DeleteDeploymentAuthTokensForDeployment(ctx, depl.ID, tkn.Token().ID.String())
}

// ensureDeploymentAuthToken rotates the deployment's auth tokens if its runtime instance doesn't hold a valid one.
// This happens after tokens are deleted directly from the database,
// if the runtime restarted before its provisioner had a token (e.g. before the rotation that follows enabling Kubernetes Secrets),
// or if a concurrent rotation revoked the token the instance holds.
func (s *Service) ensureDeploymentAuthToken(ctx context.Context, depl *database.Deployment, rt *client.Client) error {
	res, err := rt.GetInstance(ctx, &runtimev1.GetInstanceRequest{InstanceId: depl.RuntimeInstanceID, Sensitive: true})
	if err != nil {
		return err
	}
	for _, c := range res.Instance.Connectors {
		if c.Name != res.Instance.AdminConnector {
			continue
		}
		tkn, _ := c.Config.AsMap()["access_token"].(string)
		parsed, err := authtoken.FromString(tkn)
		if err != nil || parsed.Type != authtoken.TypeDeployment {
			break
		}
		dat, err := s.DB.FindDeploymentAuthToken(ctx, parsed.ID.String())
		if errors.Is(err, database.ErrNotFound) {
			break
		}
		if err != nil {
			// Don't replace a working token because of a failed lookup.
			return err
		}
		if dat.DeploymentID == depl.ID && bytes.Equal(dat.SecretHash, parsed.SecretHash()) && (dat.ExpiresOn == nil || dat.ExpiresOn.After(time.Now())) {
			return nil
		}
	}
	return s.rotateDeploymentAuthTokens(ctx, depl, rt)
}

// pushDeploymentAuthToken issues a new deployment auth token and sets it on the runtime instance's admin connector.
func (s *Service) pushDeploymentAuthToken(ctx context.Context, depl *database.Deployment, rt *client.Client) (AuthToken, error) {
	res, err := rt.GetInstance(ctx, &runtimev1.GetInstanceRequest{InstanceId: depl.RuntimeInstanceID, Sensitive: true})
	if err != nil {
		return nil, err
	}

	var conn *runtimev1.Connector
	for _, c := range res.Instance.Connectors {
		if c.Name == res.Instance.AdminConnector && c.Config != nil {
			conn = c
		}
	}
	if conn == nil {
		return nil, fmt.Errorf("admin connector %q not found on instance %q", res.Instance.AdminConnector, depl.RuntimeInstanceID)
	}

	dat, err := s.issueRuntimeAuthToken(ctx, depl)
	if err != nil {
		return nil, err
	}

	if conn.Config.Fields == nil {
		conn.Config.Fields = make(map[string]*structpb.Value)
	}
	conn.Config.Fields["access_token"] = structpb.NewStringValue(dat.Token().String())

	_, err = rt.EditInstance(ctx, &runtimev1.EditInstanceRequest{
		InstanceId: depl.RuntimeInstanceID,
		Connectors: res.Instance.Connectors,
	})
	if err != nil {
		// EditInstance saves the edit before reloading config, which can fail on connections closed by the controller restart it triggers.
		// So we check whether the new token was saved.
		res, err2 := rt.GetInstance(ctx, &runtimev1.GetInstanceRequest{InstanceId: depl.RuntimeInstanceID, Sensitive: true})
		if err2 != nil {
			return nil, errors.Join(err, err2)
		}
		saved := false
		for _, c := range res.Instance.Connectors {
			if c.Name == res.Instance.AdminConnector && c.Config.AsMap()["access_token"] == dat.Token().String() {
				saved = true
			}
		}
		if !saved {
			return nil, err
		}
	}

	s.Logger.Info("pushed new deployment auth token", zap.String("deployment_id", depl.ID), observability.ZapCtx(ctx))
	return dat, nil
}

// issueRuntimeAuthToken issues a new deployment auth token and stores it with the runtime's provisioner,
// which passes it to the runtime when it starts, so the runtime doesn't persist it.
func (s *Service) issueRuntimeAuthToken(ctx context.Context, depl *database.Deployment) (AuthToken, error) {
	pr, ok, err := s.FindProvisionedRuntimeResource(ctx, depl.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("deployment %q has no provisioned runtime", depl.ID)
	}
	p, ok := s.ProvisionerSet[pr.Provisioner]
	if !ok {
		return nil, fmt.Errorf("provisioner %q is not in the provisioner set", pr.Provisioner)
	}

	dat, err := s.IssueDeploymentAuthToken(ctx, depl.ID, nil)
	if err != nil {
		return nil, err
	}

	r := &provisioner.Resource{
		ID:     pr.ID,
		Type:   provisioner.ResourceType(pr.Type),
		State:  pr.State,
		Config: pr.Config,
	}
	err = p.SetRuntimeAccessToken(ctx, r, dat.Token().String())
	if err != nil {
		return nil, err
	}
	return dat, nil
}

// CheckDeploymentInner health checks all provisioner resources for a deployment.
// The check is drift-aware (it only reprovisions when the underlying resource has actually drifted) and is
// therefore safe to run periodically. It must only be called from within the reconcile loop so that provisioner
// resources are never modified concurrently with other deployment operations.
// The implementation is idempotent, enabling it to be called from a retryable background job.
func (s *Service) CheckDeploymentInner(ctx context.Context, depl *database.Deployment) error {
	// Find project and organization, we need this to build the deployment annotations
	proj, err := s.DB.FindProject(ctx, depl.ProjectID)
	if err != nil {
		return err
	}

	org, err := s.DB.FindOrganization(ctx, proj.OrganizationID)
	if err != nil {
		return err
	}

	// Retrieve the deployment's provisioned resources
	prs, err := s.DB.FindProvisionerResourcesForDeployment(ctx, depl.ID)
	if err != nil {
		return err
	}
	if len(prs) == 0 {
		return nil
	}

	// Build annotations for the deployment
	annotations := s.NewDeploymentAnnotations(org, proj, depl.Environment)

	// Validate each provisioned resource
	for _, pr := range prs {
		s.Logger.Info("check deployment: checking resource", zap.String("organization_id", org.ID), zap.String("project_id", proj.ID), zap.String("deployment_id", depl.ID), zap.String("instance_id", depl.RuntimeInstanceID), zap.String("resource_id", pr.ID), zap.String("provisioner", pr.Provisioner), observability.ZapCtx(ctx))
		err := s.CheckProvisionerResource(ctx, pr, annotations)
		if err != nil {
			// We log the error, but continue to the next resource
			s.Logger.Error("check deployment: failed to check resource", zap.String("organization_id", org.ID), zap.String("project_id", proj.ID), zap.String("deployment_id", depl.ID), zap.String("instance_id", depl.RuntimeInstanceID), zap.String("resource_id", pr.ID), zap.String("provisioner", pr.Provisioner), zap.Error(err), observability.ZapCtx(ctx))
			continue
		}
		s.Logger.Info("check deployment: checked resource", zap.String("organization_id", org.ID), zap.String("project_id", proj.ID), zap.String("deployment_id", depl.ID), zap.String("instance_id", depl.RuntimeInstanceID), zap.String("resource_id", pr.ID), zap.String("provisioner", pr.Provisioner), observability.ZapCtx(ctx))
	}

	return nil
}

func (s *Service) CheckProvisionerResource(ctx context.Context, pr *database.ProvisionerResource, annotations DeploymentAnnotations) error {
	// Find the provisioner
	p, ok := s.ProvisionerSet[pr.Provisioner]
	if !ok {
		return fmt.Errorf("provisioner: %q is not in the provisioner set", pr.Provisioner)
	}

	// Run a check
	r := &provisioner.Resource{
		ID:     pr.ID,
		Type:   provisioner.ResourceType(pr.Type),
		State:  pr.State,
		Config: pr.Config,
	}
	r, err := p.CheckResource(ctx, r, &provisioner.ResourceOptions{
		Args:        pr.Args,
		Annotations: annotations.ToMap(),
		RillVersion: s.resolveRillVersion(),
	})
	if err != nil {
		// For cancellations, we exit early without updating the status in the DB
		if errors.Is(err, ctx.Err()) {
			return err
		}

		// Set the status as errored
		_, err2 := s.DB.UpdateProvisionerResource(ctx, pr.ID, &database.UpdateProvisionerResourceOptions{
			Status:        database.ProvisionerResourceStatusError,
			StatusMessage: fmt.Sprintf("check failed: %s", err.Error()),
			Provisioner:   pr.Provisioner,
			Args:          pr.Args,
			State:         pr.State,
			Config:        pr.Config,
		})
		if err2 != nil {
			return errors.Join(err, err2)
		}

		return err
	}

	// The returned resource's state may have been updated, so we update the database accordingly.
	_, err = s.DB.UpdateProvisionerResource(ctx, pr.ID, &database.UpdateProvisionerResourceOptions{
		Status:        database.ProvisionerResourceStatusOK,
		StatusMessage: "",
		Provisioner:   pr.Provisioner,
		Args:          pr.Args,
		State:         r.State,
		Config:        r.Config,
	})
	if err != nil {
		return err
	}

	return nil
}

func (s *Service) OpenRuntimeClient(depl *database.Deployment) (*client.Client, error) {
	if depl.RuntimeHost == "" {
		if depl.Status == database.DeploymentStatusErrored {
			return nil, fmt.Errorf("%w: deployment %q has no runtime host: %s", ErrDeploymentNotReady, depl.ID, depl.StatusMessage)
		}
		return nil, fmt.Errorf("%w: deployment %q has no runtime host", ErrDeploymentNotReady, depl.ID)
	}

	jwt, err := s.IssueRuntimeManagementToken(depl.RuntimeAudience)
	if err != nil {
		return nil, err
	}

	rt, err := client.New(depl.RuntimeHost, jwt)
	if err != nil {
		return nil, err
	}

	return rt, nil
}

func (s *Service) IssueRuntimeManagementToken(aud string) (string, error) {
	jwt, err := s.issuer.NewToken(auth.TokenOptions{
		AudienceURL:       aud,
		Subject:           "admin-service",
		ExpiresOn:         time.Now().Add(time.Hour),
		SystemPermissions: []runtime.Permission{runtime.ManageInstances, runtime.ReadInstance, runtime.ManageInstance, runtime.EditTrigger, runtime.ReadObjects},
	})
	if err != nil {
		return "", err
	}

	return jwt, nil
}

func (s *Service) NewDeploymentAnnotations(org *database.Organization, proj *database.Project, environment string) DeploymentAnnotations {
	var orgBillingPlanName string
	if org.BillingPlanName != nil {
		orgBillingPlanName = *org.BillingPlanName
	}
	da := DeploymentAnnotations{
		orgID:              org.ID,
		orgName:            org.Name,
		orgBillingPlanName: orgBillingPlanName,
		orgCustomDomain:    org.CustomDomain,
		projID:             proj.ID,
		projName:           proj.Name,
		projProvisioner:    proj.Provisioner,
		projAnnotations:    proj.Annotations,
	}
	slots, _ := resolveSlots(proj, environment)
	da.slots = fmt.Sprint(slots)
	return da
}

func (s *Service) FindProvisionedRuntimeResource(ctx context.Context, deploymentID string) (*database.ProvisionerResource, bool, error) {
	pr, err := s.DB.FindProvisionerResourceByTypeAndName(ctx, deploymentID, string(provisioner.ResourceTypeRuntime), "")
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return pr, true, nil
}

type DeploymentAnnotations struct {
	orgID              string
	orgName            string
	orgBillingPlanName string
	orgCustomDomain    string
	projID             string
	projName           string
	slots              string
	projProvisioner    string
	projAnnotations    map[string]string
}

func (da *DeploymentAnnotations) ToMap() map[string]string {
	res := make(map[string]string, len(da.projAnnotations)+8)
	for k, v := range da.projAnnotations {
		res[k] = v
	}
	res["organization_id"] = da.orgID
	res["organization_name"] = da.orgName
	res["organization_plan"] = da.orgBillingPlanName
	res["organization_custom_domain"] = da.orgCustomDomain
	res["project_id"] = da.projID
	res["project_name"] = da.projName
	res["slots"] = da.slots
	res["project_provisioner"] = da.projProvisioner
	return res
}

// resolveSlots returns the appropriate slot count for the given environment.
func resolveSlots(proj *database.Project, environment string) (int, error) {
	switch environment {
	case "prod":
		return proj.ProdSlots, nil
	case "dev":
		return proj.DevSlots, nil
	default:
		return 0, fmt.Errorf("invalid environment %q; must be 'prod' or 'dev'", environment)
	}
}

type provisionRuntimeOptions struct {
	DeploymentID   string
	Environment    string
	Provisioner    string
	Slots          int
	Version        string
	OverrideDiskGB *int64
	Annotations    map[string]string
}

// triggerDeploymentReconcileJob triggers a reconcile deployment job for the given deployment ID.
// For more details, see the comments in the ReconcileDeployment job.
func (s *Service) triggerDeploymentReconcileJob(ctx context.Context, deploymentID string) error {
	// Trigger reconcile deployment job
	_, err := s.Jobs.ReconcileDeployment(ctx, deploymentID)
	if err != nil {
		// If the job fails to be added, we update the deployment status to error.
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err2 := s.DB.UpdateDeploymentStatus(ctx, deploymentID, database.DeploymentStatusErrored, fmt.Sprintf("Failed to Trigger reconcile deployment job: %v", err))
		s.Logger.Error("failed to schedule reconcile deployment job", zap.String("deployment_id", deploymentID), zap.Error(err), observability.ZapCtx(ctx))
		return errors.Join(err, err2)
	}
	return nil
}

func (s *Service) provisionRuntime(ctx context.Context, opts *provisionRuntimeOptions) (*database.ProvisionerResource, error) {
	// Create provisioner args
	args := &provisioner.RuntimeArgs{
		Slots:          opts.Slots,
		Version:        opts.Version,
		Environment:    opts.Environment,
		OverrideDiskGB: opts.OverrideDiskGB,
	}

	// Call into the generic provision function
	pr, err := s.Provision(ctx, &ProvisionOptions{
		DeploymentID: opts.DeploymentID,
		Type:         provisioner.ResourceTypeRuntime,
		Name:         "", // Not giving runtime resources a name since there should only be one per deployment.
		Provisioner:  opts.Provisioner,
		Args:         args.AsMap(),
		Annotations:  opts.Annotations,
	})
	if err != nil {
		return nil, err
	}

	return pr, nil
}

func (s *Service) resolveRillVersion() string {
	if s.Version.Number != "" {
		return s.Version.Number
	}
	if s.Version.Commit != "" {
		return s.Version.Commit
	}
	return "latest"
}
