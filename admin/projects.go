package admin

import (
	"context"
	"fmt"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rilldata/rill/admin/database"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.uber.org/multierr"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TODO: The functions in this file are not truly fault tolerant. They should be refactored to run as idempotent, retryable background tasks.

// CreateProject creates a new project and provisions and reconciles a prod deployment for it.
func (s *Service) CreateProject(ctx context.Context, org *database.Organization, opts *database.InsertProjectOptions, deploy bool) (*database.Project, error) {
	// Get roles for initial setup
	adminRole, err := s.DB.FindProjectRole(ctx, database.ProjectRoleNameAdmin)
	if err != nil {
		return nil, err
	}

	// Get the autogroup:members group
	allMembers, err := s.DB.FindUsergroupByName(ctx, org.Name, database.UsergroupNameAutogroupMembers)
	if err != nil {
		return nil, err
	}

	// Create the project and add initial members using a transaction.
	// The transaction is not used for provisioning and deployments, since they involve external services.
	txCtx, tx, err := s.DB.NewTx(ctx, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	proj, err := s.DB.InsertProject(txCtx, opts)
	if err != nil {
		return nil, err
	}

	// The creating user becomes project admin
	if opts.CreatedByUserID != nil {
		err = s.InsertProjectMemberUser(txCtx, org.ID, proj.ID, *opts.CreatedByUserID, adminRole.ID, nil, false, nil)
		if err != nil {
			return nil, err
		}
	}

	// Add the system-managed autogroup:members group to the project with the org.DefaultProjectRoleID role (if configured)
	if org.DefaultProjectRoleID != nil {
		err = s.DB.InsertProjectMemberUsergroup(txCtx, allMembers.ID, proj.ID, *org.DefaultProjectRoleID, false, nil)
		if err != nil {
			return nil, err
		}
	}

	err = tx.Commit()
	if err != nil {
		return nil, err
	}

	var createdByID, createdByEmail string
	if opts.CreatedByUserID != nil {
		user, err := s.DB.FindUser(ctx, *proj.CreatedByUserID)
		if err == nil {
			createdByID = user.ID
			createdByEmail = user.Email
		}
	}

	s.Logger.Info("created project", zap.String("id", proj.ID), zap.String("name", proj.Name), zap.String("org", org.Name), zap.String("user_id", createdByID), zap.String("user_email", createdByEmail))

	// Exit early if not deploying
	if !deploy {
		return proj, nil
	}

	// Check if the project has an archive or git info
	hasArchive := opts.ArchiveAssetID != nil
	hasGitInfo := opts.GitRemote != nil && opts.GithubInstallationID != nil && opts.PrimaryBranch != ""
	if !hasArchive && !hasGitInfo {
		return nil, fmt.Errorf("failed to deploy project: either an archive or git info must be provided")
	}

	// Provision prod deployment.
	// Start using original context again since transaction in txCtx is done.
	depl, err := s.CreateDeployment(ctx, &CreateDeploymentOptions{
		ProjectID:   proj.ID,
		OwnerUserID: nil,
		Environment: "prod",
		Branch:      proj.PrimaryBranch,
		Editable:    false,
	})
	if err != nil {
		return nil, err
	}

	// Update prod deployment on project
	res, err := s.DB.UpdateProject(ctx, proj.ID, &database.UpdateProjectOptions{
		Name:                 proj.Name,
		Description:          proj.Description,
		Public:               proj.Public,
		DirectoryName:        proj.DirectoryName,
		ArchiveAssetID:       proj.ArchiveAssetID,
		GitRemote:            proj.GitRemote,
		GithubInstallationID: proj.GithubInstallationID,
		GithubRepoID:         proj.GithubRepoID,
		ManagedGitRepoID:     proj.ManagedGitRepoID,
		Provisioner:          proj.Provisioner,
		ProdVersion:          proj.ProdVersion,
		PrimaryBranch:        proj.PrimaryBranch,
		Subpath:              proj.Subpath,
		ProdSlots:            proj.ProdSlots,
		ProdTTLSeconds:       proj.ProdTTLSeconds,
		PrimaryDeploymentID:  &depl.ID,
		DevSlots:             proj.DevSlots,
		DevTTLSeconds:        proj.DevTTLSeconds,
		OverrideDiskGB:       proj.OverrideDiskGB,
		Annotations:          proj.Annotations,
	})
	if err != nil {
		return nil, err
	}

	return res, nil
}

// TeardownProject tears down a project and all its deployments.
func (s *Service) TeardownProject(ctx context.Context, p *database.Project) error {
	ds, err := s.DB.FindDeploymentsForProject(ctx, p.ID, "", "")
	if err != nil {
		return err
	}

	// Teardown all deployments in background jobs.
	for _, d := range ds {
		err := s.TeardownDeployment(ctx, d)
		if err != nil {
			return err
		}
	}

	// Poll until all deployments are deleted with a timeout.
	pollCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		select {
		case <-pollCtx.Done():
			return pollCtx.Err()
		case <-time.After(2 * time.Second):
			// Ready to check again.
		}
		depls, err := s.DB.FindDeploymentsForProject(ctx, p.ID, "", "")
		if err != nil {
			return err
		}
		if len(depls) == 0 {
			break
		}
	}

	err = s.DB.DeleteProject(ctx, p.ID)
	if err != nil {
		return err
	}

	return nil
}

// UpdateProject updates a project and any impacted deployments.
// It runs a reconcile if deployment parameters (like branch or variables) have been changed and reconcileDeployment is set.
func (s *Service) UpdateProject(ctx context.Context, oldProj *database.Project, opts *database.UpdateProjectOptions) (*database.Project, error) {
	// check if there is an existing dev deployment for the new primary branch
	depls, err := s.DB.FindDeploymentsForProject(ctx, oldProj.ID, "", opts.PrimaryBranch)
	if err != nil {
		return nil, err
	}
	for _, d := range depls {
		if d.Environment != "prod" {
			return nil, fmt.Errorf("cannot change primary branch to %q as there is an existing non-production deployment for this branch. Delete that deployment first", opts.PrimaryBranch)
		}
	}

	proj, err := s.DB.UpdateProject(ctx, oldProj.ID, opts)
	if err != nil {
		return nil, err
	}

	impactsAllDeployments := (oldProj.ProdVersion != opts.ProdVersion) ||
		(oldProj.Name != opts.Name) ||
		(oldProj.Subpath != opts.Subpath) ||
		(oldProj.PrimaryBranch != opts.PrimaryBranch) ||
		!reflect.DeepEqual(oldProj.Annotations, opts.Annotations) ||
		!reflect.DeepEqual(oldProj.GitRemote, opts.GitRemote) ||
		!reflect.DeepEqual(oldProj.GithubInstallationID, opts.GithubInstallationID) ||
		!reflect.DeepEqual(oldProj.ArchiveAssetID, opts.ArchiveAssetID) ||
		!reflect.DeepEqual(oldProj.OverrideDiskGB, opts.OverrideDiskGB)

	prodSlotsChanged := oldProj.ProdSlots != opts.ProdSlots
	devSlotsChanged := oldProj.DevSlots != opts.DevSlots
	if !impactsAllDeployments && !prodSlotsChanged && !devSlotsChanged {
		return proj, nil
	}

	s.Logger.Info("update project: updating deployments", observability.ZapCtx(ctx))

	// if there is an existing prod deployment for the new branch then update the project use that as its primary deployment
	if oldProj.PrimaryBranch != opts.PrimaryBranch {
		for _, d := range depls {
			if d.Environment != "prod" {
				continue
			}
			proj, err = s.DB.UpdateProject(ctx, proj.ID, &database.UpdateProjectOptions{
				Name:                 proj.Name,
				Description:          proj.Description,
				Public:               proj.Public,
				DirectoryName:        proj.DirectoryName,
				Provisioner:          proj.Provisioner,
				ArchiveAssetID:       proj.ArchiveAssetID,
				GitRemote:            proj.GitRemote,
				GithubInstallationID: proj.GithubInstallationID,
				GithubRepoID:         proj.GithubRepoID,
				ManagedGitRepoID:     proj.ManagedGitRepoID,
				ProdVersion:          proj.ProdVersion,
				PrimaryBranch:        proj.PrimaryBranch,
				Subpath:              proj.Subpath,
				PrimaryDeploymentID:  &d.ID,
				ProdSlots:            proj.ProdSlots,
				ProdTTLSeconds:       proj.ProdTTLSeconds,
				DevSlots:             proj.DevSlots,
				DevTTLSeconds:        proj.DevTTLSeconds,
				OverrideDiskGB:       proj.OverrideDiskGB,
				Annotations:          proj.Annotations,
			})
			if err != nil {
				return nil, err
			}
		}
	}

	// Slot-only changes should only reconcile deployments in the affected environment.
	// An empty environment updates all deployments for shared changes or changes to both slot counts.
	environment := ""
	if !impactsAllDeployments {
		if prodSlotsChanged && !devSlotsChanged {
			environment = "prod"
		} else if devSlotsChanged && !prodSlotsChanged {
			environment = "dev"
		}
	}
	err = s.UpdateDeploymentsForProject(ctx, proj, environment)
	if err != nil {
		return nil, err
	}

	return proj, nil
}

// UpdateProjectVariables updates a project's variables and runs reconcile on the deployments.
func (s *Service) UpdateProjectVariables(ctx context.Context, project *database.Project, environment string, vars map[string]string, unsetVars []string, userID string) error {
	if len(vars) == 0 && len(unsetVars) == 0 {
		return nil
	}
	txCtx, tx, err := s.DB.NewTx(ctx, false)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// Upsert variables
	if len(vars) > 0 {
		_, err = s.DB.UpsertProjectVariable(txCtx, project.ID, environment, vars, userID)
		if err != nil {
			return err
		}
	}

	// Delete unset variables
	if len(unsetVars) > 0 {
		err = s.DB.DeleteProjectVariables(txCtx, project.ID, environment, unsetVars)
		if err != nil {
			return err
		}
	}

	// Commit transaction
	err = tx.Commit()
	if err != nil {
		return err
	}

	// Update deployments
	s.Logger.Info("update project variables: updating deployments", observability.ZapCtx(ctx))

	err = s.UpdateDeploymentsForProject(ctx, project, "")
	if err != nil {
		return err
	}

	return nil
}

// UpdateOrgDeploymentAnnotations iterates over projects of the given org and
// updates annotations of corresponding deployments with the new organization name
// NOTE : this does not trigger reconcile.
func (s *Service) UpdateOrgDeploymentAnnotations(ctx context.Context, org *database.Organization) error {
	limit := 10
	afterProjectName := ""
	for {
		projs, err := s.DB.FindProjectsForOrganization(ctx, org.ID, nil, afterProjectName, limit)
		if err != nil {
			return err
		}

		for _, proj := range projs {
			err := s.UpdateDeploymentsForProject(ctx, proj, "")
			if err != nil {
				return err
			}

			afterProjectName = proj.Name
		}

		if len(projs) < limit {
			break
		}
	}

	return nil
}

// RedeployProject de-provisions and re-provisions a project's deployment.
// If prevDepl is nil, it provisions a new prod deployment based on primary_branch.
func (s *Service) RedeployProject(ctx context.Context, proj *database.Project, prevDepl *database.Deployment) (*database.Project, error) {
	// Provision new deployment
	var branch, environment string
	var editable bool
	if prevDepl != nil {
		branch = prevDepl.Branch
		environment = prevDepl.Environment
		editable = prevDepl.Editable
	} else {
		branch = proj.PrimaryBranch
		environment = "prod"
	}
	newDepl, err := s.CreateDeployment(ctx, &CreateDeploymentOptions{
		ProjectID:   proj.ID,
		OwnerUserID: nil,
		Environment: environment,
		Branch:      branch,
		Editable:    editable,
	})
	if err != nil {
		return nil, err
	}

	if environment != "prod" || branch != proj.PrimaryBranch {
		// Delete old prod deployment if exists
		if prevDepl != nil {
			err := s.TeardownDeployment(ctx, prevDepl)
			if err != nil {
				s.Logger.Error("trigger redeploy: could not teardown old deployment", zap.String("deployment_id", prevDepl.ID), zap.Error(err), observability.ZapCtx(ctx))
			}
		}
		return proj, nil
	}

	// Update prod deployment on project
	proj, err = s.DB.UpdateProject(ctx, proj.ID, &database.UpdateProjectOptions{
		Name:                 proj.Name,
		Description:          proj.Description,
		Public:               proj.Public,
		DirectoryName:        proj.DirectoryName,
		Provisioner:          proj.Provisioner,
		ArchiveAssetID:       proj.ArchiveAssetID,
		GitRemote:            proj.GitRemote,
		GithubInstallationID: proj.GithubInstallationID,
		GithubRepoID:         proj.GithubRepoID,
		ManagedGitRepoID:     proj.ManagedGitRepoID,
		ProdVersion:          proj.ProdVersion,
		PrimaryBranch:        proj.PrimaryBranch,
		Subpath:              proj.Subpath,
		PrimaryDeploymentID:  &newDepl.ID,
		ProdSlots:            proj.ProdSlots,
		ProdTTLSeconds:       proj.ProdTTLSeconds,
		DevSlots:             proj.DevSlots,
		DevTTLSeconds:        proj.DevTTLSeconds,
		OverrideDiskGB:       proj.OverrideDiskGB,
		Annotations:          proj.Annotations,
	})
	if err != nil {
		err2 := s.TeardownDeployment(ctx, newDepl)
		return nil, multierr.Combine(err, err2)
	}
	// Delete old prod deployment if exists
	if prevDepl != nil {
		err := s.TeardownDeployment(ctx, prevDepl)
		if err != nil {
			s.Logger.Error("trigger redeploy: could not teardown old deployment", zap.String("deployment_id", prevDepl.ID), zap.Error(err), observability.ZapCtx(ctx))
		}
	}
	// also delete stopped deployments, if any
	stoppedDepls, err := s.DB.FindDeploymentsForProject(ctx, proj.ID, environment, branch)
	if err != nil {
		s.Logger.Error("trigger redeploy: could not find stopped deployments", zap.String("project_id", proj.ID), zap.Error(err), observability.ZapCtx(ctx))
		return proj, nil
	}
	for _, d := range stoppedDepls {
		if d.Status == database.DeploymentStatusStopped {
			err := s.TeardownDeployment(ctx, d)
			if err != nil {
				s.Logger.Error("trigger redeploy: could not teardown old stopped deployment", zap.String("deployment_id", d.ID), zap.Error(err), observability.ZapCtx(ctx))
			}
		}
	}

	return proj, nil
}

// HibernateProject hibernates a project by tearing down its deployment.
func (s *Service) HibernateProject(ctx context.Context, proj *database.Project) (*database.Project, error) {
	depls, err := s.DB.FindDeploymentsForProject(ctx, proj.ID, "", "")
	if err != nil {
		return nil, err
	}

	for _, depl := range depls {
		err = s.StopDeployment(ctx, depl)
		if err != nil {
			return nil, err
		}
	}

	proj, err = s.DB.UpdateProject(ctx, proj.ID, &database.UpdateProjectOptions{
		Name:                 proj.Name,
		Description:          proj.Description,
		Public:               proj.Public,
		DirectoryName:        proj.DirectoryName,
		Provisioner:          proj.Provisioner,
		ArchiveAssetID:       proj.ArchiveAssetID,
		GitRemote:            proj.GitRemote,
		GithubInstallationID: proj.GithubInstallationID,
		GithubRepoID:         proj.GithubRepoID,
		ManagedGitRepoID:     proj.ManagedGitRepoID,
		ProdVersion:          proj.ProdVersion,
		PrimaryBranch:        proj.PrimaryBranch,
		Subpath:              proj.Subpath,
		PrimaryDeploymentID:  nil,
		ProdSlots:            proj.ProdSlots,
		ProdTTLSeconds:       proj.ProdTTLSeconds,
		DevSlots:             proj.DevSlots,
		DevTTLSeconds:        proj.DevTTLSeconds,
		OverrideDiskGB:       proj.OverrideDiskGB,
		Annotations:          proj.Annotations,
	})
	if err != nil {
		return nil, err
	}

	return proj, nil
}

// TriggerParser triggers the deployment's project parser to do a new pull and parse.
func (s *Service) TriggerParser(ctx context.Context, depl *database.Deployment) (err error) {
	s.Logger.Info("reconcile: triggering pull", zap.String("deployment_id", depl.ID), observability.ZapCtx(ctx))
	defer func() {
		if err != nil {
			s.Logger.Error("reconcile: trigger pull failed", zap.String("deployment_id", depl.ID), zap.Error(err), observability.ZapCtx(ctx))
		} else {
			s.Logger.Info("reconcile: trigger pull completed", zap.String("deployment_id", depl.ID), observability.ZapCtx(ctx))
		}
	}()

	rt, err := s.OpenRuntimeClient(depl)
	if err != nil {
		return err
	}
	defer rt.Close()

	_, err = rt.CreateTrigger(ctx, &runtimev1.CreateTriggerRequest{
		InstanceId: depl.RuntimeInstanceID,
		Parser:     true,
	})
	return err
}

// TriggerParserAndAwaitResource triggers the parser and polls the runtime until the given resource has been created or its spec version has been updated (or ctx is canceled).
// The virtualPath is the path of the resource's virtual file (see database.VirtualFile).
// If the resource existed and the parser rejects that file instead of updating the resource, it returns a FailedPrecondition error with the parse error.
func (s *Service) TriggerParserAndAwaitResource(ctx context.Context, depl *database.Deployment, name, kind, virtualPath string) error {
	return s.triggerParserAndAwait(ctx, depl, name, kind, virtualPath, false)
}

// TriggerParserAndAwaitResourceDeleted triggers the parser and polls the runtime until the given resource no longer exists (or ctx is canceled).
// It also succeeds when the resource didn't exist to begin with, for example because the runtime rejected its file.
func (s *Service) TriggerParserAndAwaitResourceDeleted(ctx context.Context, depl *database.Deployment, name, kind string) error {
	return s.triggerParserAndAwait(ctx, depl, name, kind, "", true)
}

// triggerParserAndAwait implements TriggerParserAndAwaitResource and, if deleted is true, TriggerParserAndAwaitResourceDeleted.
func (s *Service) triggerParserAndAwait(ctx context.Context, depl *database.Deployment, name, kind, virtualPath string, deleted bool) error {
	rt, err := s.OpenRuntimeClient(depl)
	if err != nil {
		return err
	}
	defer rt.Close()

	resourceReq := &runtimev1.GetResourceRequest{
		InstanceId: depl.RuntimeInstanceID,
		Name: &runtimev1.ResourceName{
			Kind: kind,
			Name: name,
		},
	}

	// Get old spec version
	var oldSpecVersion *int64
	r, err := rt.GetResource(ctx, resourceReq)
	if err == nil {
		oldSpecVersion = &r.Resource.Meta.SpecVersion
	}

	// Trigger parser
	_, err = rt.CreateTrigger(ctx, &runtimev1.CreateTriggerRequest{
		InstanceId: depl.RuntimeInstanceID,
		Parser:     true,
	})
	if err != nil {
		return err
	}

	// Poll every 1 seconds until the resource is found or the ctx is cancelled or times out
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	missing := oldSpecVersion == nil
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}

		r, err := rt.GetResource(ctx, resourceReq)
		if err != nil {
			if st, ok := status.FromError(err); !ok || st.Code() != codes.NotFound {
				return fmt.Errorf("failed to poll for resource: %w", err)
			}
			if deleted {
				// Success - the resource doesn't exist (anymore)
				return nil
			}
			if oldSpecVersion != nil {
				// The resource existed, but now it's missing.
				// That's a failure if the parser rejected its file.
				// The parser records its parse errors before it removes resources, so they're up to date here.
				// Otherwise, the resource may only be missing for a moment, for example while the catalog is rebuilt, so we keep polling.
				p, err := rt.GetResource(ctx, &runtimev1.GetResourceRequest{
					InstanceId: depl.RuntimeInstanceID,
					Name:       runtime.GlobalProjectParserName,
				})
				if err != nil {
					return fmt.Errorf("failed to get the project parser: %w", err)
				}
				filePath := "/" + path.Join(drivers.VirtualFilesDir, virtualPath)
				for _, pe := range p.Resource.GetProjectParser().GetState().GetParseErrors() {
					if pe.FilePath == filePath && !pe.Warning {
						return status.Errorf(codes.FailedPrecondition, "%q was removed instead of updated because its new definition has errors: %s", name, pe.Message)
					}
				}
			}
			// Continue polling
			missing = true
			continue
		}
		if deleted {
			// Continue polling until the parser removes the resource
			continue
		}
		if missing {
			// Success - the resource was missing (before or while polling), now we found one
			return nil
		}
		if *oldSpecVersion != r.Resource.Meta.SpecVersion {
			// Success - the spec version has changed
			return nil
		}
	}
}

// ResolveVariables resolves the project's variables for the given environment.
// It fetches the variable specific to the environment plus the default variables not set exclusively for the environment.
// The returned list is sorted by environment name for consistent ordering, with default variables (empty environment) first.
func (s *Service) ResolveVariables(ctx context.Context, depl *database.Deployment) ([]*database.ProjectVariable, map[string]string, error) {
	vars, err := s.DB.FindProjectVariables(ctx, depl.ProjectID, &depl.Environment)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(vars, func(a, b *database.ProjectVariable) int {
		return strings.Compare(a.Environment, b.Environment)
	})
	// Enable the file watcher for editable deployments.
	systemVars := map[string]string{
		"rill.watch_repo": strconv.FormatBool(depl.Editable),
	}
	return vars, systemVars, nil
}
