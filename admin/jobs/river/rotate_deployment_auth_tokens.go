package river

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/riverqueue/river"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

// RotateDeploymentAuthTokensArgs is a manually triggered job that revokes all deployment auth tokens and issues new ones (see admin.RotateDeploymentAuthTokens).
// Failed deployments keep working on their old tokens and are logged; rerun the job to retry them.
type RotateDeploymentAuthTokensArgs struct{}

func (RotateDeploymentAuthTokensArgs) Kind() string { return "rotate_deployment_auth_tokens" }

// InsertOpts disables retries since a retry rotates every deployment's token again.
func (RotateDeploymentAuthTokensArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 1}
}

const rotateDeploymentAuthTokensTimeout = 5 * time.Minute

type RotateDeploymentAuthTokensWorker struct {
	river.WorkerDefaults[RotateDeploymentAuthTokensArgs]
	admin *admin.Service
}

func (w *RotateDeploymentAuthTokensWorker) Work(ctx context.Context, job *river.Job[RotateDeploymentAuthTokensArgs]) error {
	var rotated, failed atomic.Int64
	limit := 100
	afterID := ""
	for {
		depls, err := w.admin.DB.FindDeployments(ctx, afterID, limit)
		if err != nil {
			return err
		}

		// Each rotation restarts a runtime controller, so we limit concurrency.
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(10)
		for _, d := range depls {
			g.Go(func() error {
				// Bound each deployment so a stalled runtime doesn't block the rest of the fleet.
				ctx, cancel := context.WithTimeout(gctx, rotateDeploymentAuthTokensTimeout)
				defer cancel()

				// Re-fetch the deployment since its status may have changed since the batch was fetched.
				depl, err := w.admin.DB.FindDeployment(ctx, d.ID)
				if err == nil {
					err = w.admin.RotateDeploymentAuthTokens(ctx, depl)
				}
				if err != nil {
					failed.Add(1)
					w.admin.Logger.Error("rotate deployment auth tokens: failed", zap.String("deployment_id", d.ID), zap.Error(err), observability.ZapCtx(gctx))
					return nil
				}
				rotated.Add(1)
				return nil
			})
		}
		_ = g.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if len(depls) < limit {
			break
		}
		afterID = depls[len(depls)-1].ID
	}

	w.admin.Logger.Info("rotate deployment auth tokens: done", zap.Int64("rotated", rotated.Load()), zap.Int64("failed", failed.Load()), observability.ZapCtx(ctx))
	return nil
}
