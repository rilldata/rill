package runtime

import (
	"context"
	"fmt"
	"maps"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/ctxsync"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// configReloader handles reloading instance configurations from admin service
// periodically reload configs in background
// config reloads happen in following scenarios:
// 1. via rt.ReloadConfig whenever admin wants runtime to reload its configs
// 2. whenever runtime is started to pick up any configs changed while it was down
// 3. periodically every hour to pick up any changes done outside of runtime. This just adds extra resilience
type configReloader struct {
	rt *Runtime
	// cancel background operations on close
	cancel context.CancelFunc
	mu     ctxsync.RWMutex
	// to avoid repo handshake refresh on each reload we track last updatedon of each deployment
	// if the deployment has not changed skip the repo pull
	//
	// this can further be optimised to only check for properties that affect repo like url, branch etc but keeping it simple for now
	updatedOn map[string]time.Time
	// envVariables has the variables last written to the env files of each editable deployment, keyed by instance ID and then by environment
	envVariables map[string]map[string]map[string]string
}

func newConfigReloader(rt *Runtime) *configReloader {
	bgctx, bgcancel := context.WithCancel(context.Background())
	c := &configReloader{
		rt:        rt,
		cancel:    bgcancel,
		mu:        ctxsync.NewRWMutex(),
		updatedOn: make(map[string]time.Time),

		envVariables: make(map[string]map[string]map[string]string),
	}

	go c.periodicallyReloadConfigs(bgctx)
	return c
}

func (r *configReloader) reloadConfig(ctx context.Context, instanceID string) (varsCount int, modified bool, err error) {
	err = r.mu.Lock(ctx)
	if err != nil {
		return 0, false, err
	}
	defer r.mu.Unlock()

	inst, err := r.rt.Instance(ctx, instanceID)
	if err != nil {
		return 0, false, err
	}

	// Nothing to reload without an admin connector (just a defensive check, usually always configured if configReloader is enabled)
	if inst.AdminConnector == "" {
		return 0, false, nil
	}

	admin, release, err := r.rt.Admin(ctx, instanceID)
	if err != nil {
		return 0, false, err
	}
	defer release()

	r.rt.Logger.Debug("Reloading config for instance", zap.String("instance_id", instanceID), observability.ZapCtx(ctx))

	cfg, err := admin.GetConfig(ctx)
	if err != nil {
		return 0, false, err
	}

	// Update variables
	vars := make(map[string]string)
	// default first
	for k, v := range cfg.Variables[""] {
		vars[k] = v
	}
	// then overlay env specific
	for k, v := range cfg.Variables[inst.Environment] {
		vars[k] = v
	}

	duckdbConfig, err := structpb.NewStruct(cfg.DuckdbConnectorConfig)
	if err != nil {
		return 0, false, err
	}

	// Force the repo to refresh its handshake if the deployment has changed
	updatedOn, ok := r.updatedOn[instanceID]
	deploymentChanged := !ok || cfg.UpdatedOn.After(updatedOn)
	if deploymentChanged {
		repo, release, err := r.rt.Repo(ctx, inst.ID)
		if err != nil {
			return 0, false, err
		}
		defer release()

		err = repo.Pull(ctx, &drivers.PullOptions{ForceHandshake: true})
		if err != nil {
			r.rt.Logger.Error("ReloadConfig: failed to pull repo", zap.String("instance_id", inst.ID), zap.Error(err), observability.ZapCtx(ctx))
		}
	}

	var varsChanged, restartController bool
	err = r.rt.registryCache.update(ctx, instanceID, func(inst *drivers.Instance) bool {
		varsChanged = !maps.Equal(inst.Variables, vars)
		if varsChanged && !cfg.Editable { // for editable deployments we will write vars to `.env` which will also trigger controller restart
			inst.Variables = vars
			restartController = true
		}
		if !maps.Equal(inst.SystemVariables, cfg.SystemVariables) {
			inst.SystemVariables = cfg.SystemVariables
			restartController = true
		}
		// This annotation changes the config of the instance's DuckDB connectors (see ConnectorConfig), which takes effect when their handles are reopened.
		if inst.Annotations[duckdbUnrestrictedAccessAnnotation] != cfg.Annotations[duckdbUnrestrictedAccessAnnotation] {
			restartController = true
		}
		inst.Annotations = cfg.Annotations

		// Create a new connectors slice to avoid modifying cached objects
		newConnectors := make([]*runtimev1.Connector, 0, len(inst.Connectors))
		for _, connector := range inst.Connectors {
			if connector.Type == "duckdb" && !maps.Equal(connector.Config.AsMap(), cfg.DuckdbConnectorConfig) {
				// Create a new Connector with updated config
				connector = &runtimev1.Connector{
					Type:                connector.Type,
					Name:                connector.Name,
					Config:              proto.Clone(duckdbConfig).(*structpb.Struct),
					TemplatedProperties: connector.TemplatedProperties,
					Provision:           connector.Provision,
					ProvisionArgs:       connector.ProvisionArgs,
				}
				restartController = true
			}
			newConnectors = append(newConnectors, connector)
		}
		inst.Connectors = newConnectors

		inst.FrontendURL = cfg.FrontendURL

		// changes in archive asset IDs are correctly propogated via repo connection reopen only
		if deploymentChanged && cfg.UsesArchive {
			restartController = true
		}
		return restartController
	})
	if err != nil {
		return 0, false, err
	}

	// retrigger parser to pick up the deployment's changes, unless the restart reparses the project anyway
	if deploymentChanged && !restartController {
		ctrl, err := r.rt.Controller(ctx, instanceID)
		if err != nil {
			return 0, false, err
		}
		err = ctrl.Reconcile(ctx, GlobalProjectParserName)
		if err != nil {
			return 0, false, fmt.Errorf("failed to trigger parser: %w", err)
		}
	}

	// Update the last updatedOn time, once the deployment's changes are applied, so a retry after a failure redoes them
	if deploymentChanged {
		r.updatedOn[instanceID] = cfg.UpdatedOn
	}

	if !cfg.Editable {
		return 0, false, nil
	}

	// The instance's variables are not updated for editable deployments,
	// so varsChanged misses a variable that was deleted or changed back to the value the instance was created with.
	// The env files are therefore also rewritten when the variables differ from the ones last written to them.
	// Otherwise the old value would stay in its file, and PushEnv would push it as a variable of the instance's environment.
	written, ok := r.envVariables[instanceID]
	if !varsChanged && (!ok || maps.EqualFunc(written, cfg.Variables, maps.Equal)) {
		return 0, false, nil
	}

	// write variables to .env files for editable deployments. This will also trigger controller restart via repo watcher
	var count int
	repo, release, err := r.rt.Repo(ctx, inst.ID)
	if err != nil {
		return 0, false, err
	}
	defer release()
	// An environment that no longer has variables gets an empty file
	envs := make(map[string]map[string]string, len(cfg.Variables))
	for env := range written {
		envs[env] = nil
	}
	maps.Copy(envs, cfg.Variables)
	for env, vars := range envs {
		count += len(vars)
		err = writeEnv(ctx, env, vars, repo)
		if err != nil {
			return 0, false, fmt.Errorf("failed to write env file for %q: %w", env, err)
		}
	}
	r.envVariables[instanceID] = cfg.Variables
	return count, true, nil
}

func (r *configReloader) periodicallyReloadConfigs(ctx context.Context) {
	reloadAllInstances := func() {
		r.rt.Logger.Info("periodicallyReloadConfigs: reloading configs for all instances")
		instances, err := r.rt.Instances(ctx)
		if err != nil {
			r.rt.Logger.Error("periodicallyReloadConfigs: failed to list instances", zap.Error(err))
			return
		}
		for _, inst := range instances {
			_, _, err := r.reloadConfig(ctx, inst.ID)
			if err != nil {
				r.rt.Logger.Error("periodicallyReloadConfigs: failed to reload config", zap.String("instance_id", inst.ID), zap.Error(err))
			}
		}
	}
	// first reload immediately
	reloadAllInstances()

	// then periodically every hour
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			reloadAllInstances()
		case <-ctx.Done():
			return
		}
	}
}

func (r *configReloader) close() {
	r.cancel()
}
