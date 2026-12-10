package river

import (
	"context"
	"errors"
	"fmt"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/attribute"
)

type DeleteEmbedUserArgs struct {
	EmbedUserID string
}

func (DeleteEmbedUserArgs) Kind() string { return "delete_embed_user" }

// DeleteEmbedUserWorker deletes an embed user that was marked as deleting, along with the resources they created.
// It soft-deletes the user's virtual files one by one, triggers the parser so the runtime drops the resources, and finally deletes the user, which cascades to their bookmarks.
// Every step is idempotent, so a failed run is completed by a retry.
// If a virtual file is written for the user after the files are listed, the final delete fails on the virtual files' foreign key,
// and the retry deletes that file too.
type DeleteEmbedUserWorker struct {
	river.WorkerDefaults[DeleteEmbedUserArgs]
	admin *admin.Service
}

// NewDeleteEmbedUserWorker creates a new DeleteEmbedUserWorker. Only to be used in tests to trigger the worker directly.
func NewDeleteEmbedUserWorker(admin *admin.Service) *DeleteEmbedUserWorker {
	return &DeleteEmbedUserWorker{admin: admin}
}

func (w *DeleteEmbedUserWorker) Work(ctx context.Context, job *river.Job[DeleteEmbedUserArgs]) error {
	observability.AddRequestAttributes(ctx, attribute.String("args.embed_user_id", job.Args.EmbedUserID))

	embedUser, err := w.admin.DB.FindEmbedUserIncludingDeleted(ctx, job.Args.EmbedUserID)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			// Already deleted
			return nil
		}
		return err
	}
	if embedUser.DeletedOn == nil {
		// The user was deleted and then recreated by GetIFrame, so this job is stale.
		return nil
	}

	files, err := w.admin.DB.FindVirtualFilesByEmbedOwner(ctx, embedUser.ProjectID, "", embedUser.ID)
	if err != nil {
		return err
	}
	// Only trigger deployments in environments that may hold the user's files,
	// so an unreachable deployment elsewhere doesn't block the deletion.
	// Embed users only create files in prod, which is included even when no files are found,
	// so a retry after a failed trigger still notifies the runtime of the files deleted by the earlier run.
	envs := map[string]bool{"prod": true}
	for _, f := range files {
		err := w.admin.DB.UpdateVirtualFileDeleted(ctx, embedUser.ProjectID, f.Environment, f.Path)
		if err != nil && !errors.Is(err, database.ErrNotFound) {
			return err
		}
		envs[f.Environment] = true
	}

	depls, err := w.admin.DB.FindDeploymentsForProject(ctx, embedUser.ProjectID, "", "")
	if err != nil {
		return err
	}
	for _, depl := range depls {
		if !envs[depl.Environment] {
			continue
		}
		// Editable deployments are pulled manually, so triggering their parser could pull unrelated changes.
		if depl.Editable {
			continue
		}
		// Deployments that aren't ready pull all virtual files when they start.
		if depl.Status != database.DeploymentStatusRunning && depl.Status != database.DeploymentStatusUpdating {
			continue
		}
		err := w.admin.TriggerParser(ctx, depl)
		if err != nil {
			return fmt.Errorf("failed to trigger parser for deployment %q: %w", depl.ID, err)
		}
	}

	err = w.admin.DB.DeleteEmbedUser(ctx, embedUser.ID)
	if err != nil && !errors.Is(err, database.ErrNotFound) {
		return err
	}
	return nil
}
