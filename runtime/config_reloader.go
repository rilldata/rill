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

// getConfigTimeout bounds the admin service calls made while holding configReloader.mu,
// so an unreachable admin service doesn't block the other reloads, such as the one that recovers an instance with a new token.
const getConfigTimeout = 30 * time.Second

// configReloader handles reloading instance configurations from admin service
// periodically reload configs in background
// config reloads happen in following scenarios:
// 1. via rt.ReloadConfig whenever admin wants runtime to reload its configs
// 2. whenever runtime is started to pick up any configs changed while it was down
// 3. periodically every hour to pick up any changes done outside of runtime. This just adds extra resilience
type configReloader struct {
	rt *Runtime
	// cancel background operations on close
	ctx    context.Context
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

type reloadResult struct {
	varsCount    int
	varsModified bool
	// triggerParser is set if the deployment changed without restarting the controller.
	// The deployment's updatedOn must then be recorded once the parser is triggered.
	triggerParser bool
	updatedOn     time.Time
}

func newConfigReloader(rt *Runtime) *configReloader {
	bgctx, bgcancel := context.WithCancel(context.Background())
	return &configReloader{
		rt:        rt,
		ctx:       bgctx,
		cancel:    bgcancel,
		mu:        ctxsync.NewRWMutex(),
		updatedOn: make(map[string]time.Time),

		envVariables: make(map[string]map[string]map[string]string),
	}
}

func (r *configReloader) start() {
	go r.periodicallyReloadConfigs(r.ctx)
}

func (r *configReloader) reloadConfig(ctx context.Context, instanceID string) (varsCount int, modified bool, err error) {
	loadedNow, err := r.ensureLoaded(ctx, instanceID)
	if err != nil || loadedNow {
		return 0, false, err
	}

	res, err := r.reloadConfigLocked(ctx, instanceID)
	if err != nil {
		return 0, false, err
	}

	// The parser is triggered without holding r.mu, since waiting for the controller under it could deadlock:
	// the controller of a restored instance takes r.mu to check whether its first config load is done.
	if res.triggerParser {
		ctrl, err := r.rt.Controller(ctx, instanceID)
		if err != nil {
			return 0, false, err
		}
		err = ctrl.Reconcile(ctx, GlobalProjectParserName)
		if err != nil {
			return 0, false, fmt.Errorf("failed to trigger parser: %w", err)
		}

		// Record the deployment's update only once its changes are applied, so a retry after a failure redoes them
		err = r.mu.Lock(ctx)
		if err != nil {
			return 0, false, err
		}
		if !r.updatedOn[instanceID].After(res.updatedOn) {
			r.updatedOn[instanceID] = res.updatedOn
		}
		r.mu.Unlock()
	}

	return res.varsCount, res.varsModified, nil
}

// ensureLoaded does the first config load of a held instance (see instanceWithController.loaded).
// It returns whether this call did the load.
func (r *configReloader) ensureLoaded(ctx context.Context, instanceID string) (bool, error) {
	// Checked before and after taking the lock, so reloads of loaded instances don't take it twice.
	loaded, err := r.rt.registryCache.isLoaded(instanceID)
	if err != nil || loaded {
		return false, err
	}

	err = r.mu.Lock(ctx)
	if err != nil {
		return false, err
	}
	defer r.mu.Unlock()

	loaded, err = r.rt.registryCache.isLoaded(instanceID)
	if err != nil || loaded {
		return false, err
	}

	inst, err := r.rt.Instance(ctx, instanceID)
	if err != nil {
		return false, err
	}

	getCtx, cancel := context.WithTimeout(ctx, getConfigTimeout)
	defer cancel()
	admin, release, err := r.rt.adminFromInstance(getCtx, inst)
	if err != nil {
		return false, err
	}
	cfg, err := admin.GetConfig(getCtx)
	release()
	if err != nil {
		return false, err
	}

	// The controller parses the project when it starts, so there's no parser to trigger.
	// Editable deployments aren't recoverable, so there are no env files to write.
	_, _, err = r.applyConfig(ctx, instanceID, cfg, true)
	if err != nil {
		return false, err
	}
	r.updatedOn[instanceID] = cfg.UpdatedOn
	r.rt.registryCache.markLoaded(instanceID)
	return true, nil
}

func (r *configReloader) reloadConfigLocked(ctx context.Context, instanceID string) (*reloadResult, error) {
	err := r.mu.Lock(ctx)
	if err != nil {
		return nil, err
	}
	defer r.mu.Unlock()

	inst, err := r.rt.Instance(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	// Nothing to reload without an admin connector (just a defensive check, usually always configured if configReloader is enabled)
	if inst.AdminConnector == "" {
		return &reloadResult{}, nil
	}

	admin, release, err := r.rt.Admin(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	defer release()

	r.rt.Logger.Debug("Reloading config for instance", zap.String("instance_id", instanceID), observability.ZapCtx(ctx))

	getCtx, cancel := context.WithTimeout(ctx, getConfigTimeout)
	cfg, err := admin.GetConfig(getCtx)
	cancel()
	if err != nil {
		return nil, err
	}

	// Force the repo to refresh its handshake if the deployment has changed
	updatedOn, ok := r.updatedOn[instanceID]
	deploymentChanged := !ok || cfg.UpdatedOn.After(updatedOn)
	if deploymentChanged {
		repo, release, err := r.rt.Repo(ctx, inst.ID)
		if err != nil {
			return nil, err
		}
		defer release()

		err = repo.Pull(ctx, &drivers.PullOptions{ForceHandshake: true})
		if err != nil {
			r.rt.Logger.Error("ReloadConfig: failed to pull repo", zap.String("instance_id", inst.ID), zap.Error(err), observability.ZapCtx(ctx))
		}
	}

	varsChanged, restartController, err := r.applyConfig(ctx, instanceID, cfg, deploymentChanged)
	if err != nil {
		return nil, err
	}

	// retrigger parser to pick up the deployment's changes, unless the restart reparses the project anyway
	res := &reloadResult{
		triggerParser: deploymentChanged && !restartController,
		updatedOn:     cfg.UpdatedOn,
	}
	if deploymentChanged && !res.triggerParser {
		r.updatedOn[instanceID] = cfg.UpdatedOn
	}

	if !cfg.Editable {
		return res, nil
	}

	// The instance's variables are not updated for editable deployments,
	// so varsChanged misses a variable that was deleted or changed back to the value the instance was created with.
	// The env files are therefore also rewritten when the variables differ from the ones last written to them.
	// Otherwise the old value would stay in its file, and PushEnv would push it as a variable of the instance's environment.
	written, ok := r.envVariables[instanceID]
	if !varsChanged && (!ok || maps.EqualFunc(written, cfg.Variables, maps.Equal)) {
		return res, nil
	}

	// write variables to .env files for editable deployments. This will also trigger controller restart via repo watcher
	repo, release, err := r.rt.Repo(ctx, inst.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	// An environment that no longer has variables gets an empty file
	envs := make(map[string]map[string]string, len(cfg.Variables))
	for env := range written {
		envs[env] = nil
	}
	maps.Copy(envs, cfg.Variables)
	for env, vars := range envs {
		res.varsCount += len(vars)
		err = writeEnv(ctx, env, vars, repo)
		if err != nil {
			return nil, fmt.Errorf("failed to write env file for %q: %w", env, err)
		}
	}
	r.envVariables[instanceID] = cfg.Variables
	res.varsModified = true
	return res, nil
}

func (r *configReloader) applyConfig(ctx context.Context, instanceID string, cfg *drivers.Config, deploymentChanged bool) (varsChanged, restartController bool, err error) {
	duckdbConfig, err := structpb.NewStruct(cfg.DuckdbConnectorConfig)
	if err != nil {
		return false, false, err
	}

	err = r.rt.registryCache.update(ctx, instanceID, func(inst *drivers.Instance) bool {
		// Update variables: default first, then overlay env specific
		vars := make(map[string]string)
		maps.Copy(vars, cfg.Variables[""])
		maps.Copy(vars, cfg.Variables[inst.Environment])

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
		return false, false, err
	}
	return varsChanged, restartController, nil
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
