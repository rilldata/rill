package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/rilldata/rill/cli/pkg/version"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/conncache"
	"github.com/rilldata/rill/runtime/pkg/email"
	"github.com/rilldata/rill/runtime/pkg/gitutil"
	"github.com/rilldata/rill/runtime/storage"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

var tracer = otel.Tracer("github.com/rilldata/rill/runtime")

type Options struct {
	MetastoreConnector           string
	SystemConnectors             []*runtimev1.Connector
	ConnectionCacheSize          int
	QueryCacheSizeBytes          int64
	SecurityEngineCacheSize      int
	ControllerLogBufferCapacity  int
	ControllerLogBufferSizeBytes int64
	AllowHostAccess              bool
	Version                      version.Version
	EnableConfigReloader         bool
	// AdminAccessToken overrides the access token of each instance's admin connector when the runtime starts.
	// Hosted runtimes get it from their provisioner since they don't persist it (see registryCache.persisted).
	AdminAccessToken string
	// PersistAdminAccessToken makes hosted runtimes save the admin access token, for provisioners that don't pass AdminAccessToken.
	PersistAdminAccessToken bool
}

type Runtime struct {
	Email          *email.Client
	opts           *Options
	Logger         *zap.Logger
	storage        *storage.Client
	activity       *activity.Client
	metastore      drivers.Handle
	registryCache  *registryCache
	connCache      conncache.Cache
	queryCache     *queryCache
	securityEngine *securityEngine
	configReloader *configReloader
	fatalErr       chan error
}

func New(ctx context.Context, opts *Options, logger *zap.Logger, st *storage.Client, ac *activity.Client, emailClient *email.Client) (*Runtime, error) {
	if emailClient == nil {
		emailClient = email.New(email.NewNoopSender())
	}

	rt := &Runtime{
		Email:      emailClient,
		opts:       opts,
		Logger:     logger,
		storage:    st,
		activity:   ac,
		queryCache: newQueryCache(opts.QueryCacheSizeBytes),
		fatalErr:   make(chan error, 1),
	}
	rt.securityEngine = newSecurityEngine(opts.SecurityEngineCacheSize, logger, rt)

	rt.connCache = rt.newConnectionCache()

	store, _, err := rt.AcquireSystemHandle(ctx, opts.MetastoreConnector)
	if err != nil {
		return nil, err
	}
	rt.metastore = store
	reg, ok := rt.metastore.AsRegistry()
	if !ok {
		return nil, fmt.Errorf("metastore must be a valid registry")
	}

	// The reloader must exist before init starts the controllers of restored instances, which may wait for their first config load,
	// and its periodic reloads must start after init, so they see the restored instances.
	if opts.EnableConfigReloader {
		rt.configReloader = newConfigReloader(rt)
	}
	rt.registryCache = newRegistryCache(rt, reg, logger, ac)
	err = rt.registryCache.init(ctx)
	if err != nil {
		return nil, err
	}
	if rt.configReloader != nil {
		rt.configReloader.start()
	}

	return rt, nil
}

// Fatal returns a channel that receives an error the runtime can't recover from in-process.
// The caller should restart the process when it receives it.
func (r *Runtime) Fatal() <-chan error {
	return r.fatalErr
}

func (r *Runtime) AllowHostAccess() bool {
	return r.opts.AllowHostAccess
}

func (r *Runtime) Version() version.Version {
	return r.opts.Version
}

func (r *Runtime) Activity() *activity.Client {
	return r.activity
}

func (r *Runtime) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if r.configReloader != nil {
		r.configReloader.close()
	}
	r.registryCache.close(ctx)
	err1 := r.queryCache.close()
	err2 := r.connCache.Close(ctx) // Also closes metastore // TODO: Propagate ctx cancellation
	return errors.Join(err1, err2)
}

func (r *Runtime) ResolveSecurity(ctx context.Context, instanceID string, claims *SecurityClaims, res *runtimev1.Resource) (*ResolvedSecurity, error) {
	inst, err := r.Instance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	vars := inst.ResolveVariables(false)
	return r.securityEngine.resolveSecurity(ctx, instanceID, inst.Environment, vars, UncheckedTemplateArgs(inst), claims, res)
}

// ResolveConnectorSecurity resolves the security policy declared on an MCP connector for the given claims.
// tools are the names of the tools the server exposes to the user; the policy's include/exclude rules gate them like fields of a metrics view.
// Unlike ResolveSecurity, a connector without a security policy is open to every user who can use AI, not just admins.
func (r *Runtime) ResolveConnectorSecurity(ctx context.Context, instanceID string, claims *SecurityClaims, res *runtimev1.Resource, tools []string) (*ResolvedSecurity, error) {
	inst, err := r.Instance(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	vars := inst.ResolveVariables(false)
	return r.securityEngine.resolveConnectorSecurity(ctx, instanceID, inst.Environment, vars, UncheckedTemplateArgs(inst), claims, res, tools)
}

// GetInstanceAttributes fetches an instance and converts its annotations to attributes
// nil is returned if an error occurred or instance was not found
func (r *Runtime) GetInstanceAttributes(ctx context.Context, instanceID string) []attribute.KeyValue {
	instance, err := r.Instance(ctx, instanceID)
	if err != nil {
		return nil
	}

	return instanceAnnotationsToAttribs(instance)
}

func (r *Runtime) UpdateInstanceWithRillYAML(ctx context.Context, instanceID string, p *parser.Parser, restartController bool) error {
	if p.RillYAML == nil {
		return errors.New("rill.yaml is required to update an instance")
	}

	rillYAML := p.RillYAML
	dotEnv := p.GetDotEnv()

	// Dedupe connectors
	connMap := make(map[string]*runtimev1.Connector)
	for _, c := range rillYAML.Connectors {
		config, err := structpb.NewStruct(c.Defaults)
		if err != nil {
			return err
		}
		connMap[c.Name] = &runtimev1.Connector{
			Type:   c.Type,
			Name:   c.Name,
			Config: config,
		}
	}
	for _, r := range p.Resources {
		if r.ConnectorSpec != nil {
			connMap[r.Name.Name] = &runtimev1.Connector{
				Name:                r.Name.Name,
				Type:                r.ConnectorSpec.Driver,
				Config:              r.ConnectorSpec.Properties,
				TemplatedProperties: r.ConnectorSpec.TemplatedProperties,
				Provision:           r.ConnectorSpec.Provision,
				ProvisionArgs:       r.ConnectorSpec.ProvisionArgs,
			}
		}
	}

	conns := make([]*runtimev1.Connector, 0, len(connMap))
	for _, c := range connMap {
		conns = append(conns, c)
	}

	vars := make(map[string]string)
	for _, v := range rillYAML.Variables {
		vars[v.Name] = v.Default
	}
	for k, v := range dotEnv {
		vars[k] = v
	}

	// Clone the prompts so the instance doesn't share proto messages with the parser;
	// marshalling mutates their internal state, which breaks the parser's rill.yaml change detection.
	prompts := make([]*runtimev1.AIPrompt, len(rillYAML.AIPrompts))
	for i, p := range rillYAML.AIPrompts {
		prompts[i] = proto.Clone(p).(*runtimev1.AIPrompt)
	}

	return r.registryCache.update(ctx, instanceID, func(inst *drivers.Instance) bool {
		inst.ProjectDisplayName = rillYAML.DisplayName
		inst.ProjectOLAPConnector = rillYAML.OLAPConnector
		inst.ProjectConnectors = conns
		inst.ProjectVariables = vars
		inst.FeatureFlags = rillYAML.FeatureFlags
		inst.PublicPaths = rillYAML.PublicPaths
		inst.EmbedOpenURL = rillYAML.EmbedOpenURL
		inst.AIInstructions = rillYAML.AIInstructions
		inst.AIPrompts = prompts
		inst.ProjectAIConnector = rillYAML.AIConnector
		inst.Theme = rillYAML.Theme
		return restartController
	})
}

// UpdateInstanceConnector upserts or removes a connector from an instance
// If connector is nil, the connector is removed and the handle is closed; otherwise, it is upserted
func (r *Runtime) UpdateInstanceConnector(ctx context.Context, instanceID, name string, connector *runtimev1.ConnectorSpec) error {
	err := r.registryCache.update(ctx, instanceID, func(inst *drivers.Instance) bool {
		// Copy the existing connectors into a new list except the one being updated.
		projConns := make([]*runtimev1.Connector, 0, len(inst.ProjectConnectors))
		for _, c := range inst.ProjectConnectors {
			if c.Name == name {
				continue
			}
			projConns = append(projConns, c)
		}
		// If not removing, append the new/updated connector.
		if connector != nil {
			projConns = append(projConns, &runtimev1.Connector{
				Name:                name,
				Type:                connector.Driver,
				Config:              connector.Properties,
				TemplatedProperties: connector.TemplatedProperties,
				Provision:           connector.Provision,
				ProvisionArgs:       connector.ProvisionArgs,
			})
		}
		inst.ProjectConnectors = projConns
		return false
	})
	if err != nil {
		return err
	}

	// close the connection
	if connector == nil {
		r.connCache.EvictWhere(func(cfg any) bool {
			x := cfg.(cachedConnectionConfig)
			return x.instanceID == instanceID && x.name == name
		})
	}
	return nil
}

type ReloadConfigSummary struct {
	VarsCount    int
	VarsModified bool
}

// ReloadConfig reloads the instance's configuration.
func (r *Runtime) ReloadConfig(ctx context.Context, instanceID string) (ReloadConfigSummary, error) {
	if r.configReloader != nil {
		varsCount, modified, err := r.configReloader.reloadConfig(ctx, instanceID)
		if err != nil {
			return ReloadConfigSummary{}, err
		}
		return ReloadConfigSummary{VarsCount: varsCount, VarsModified: modified}, nil
	}
	// For runtimes without a config reloader (rill developer), pull env from admin service and merge with local .env files
	count, modified, err := r.pullEnv(ctx, instanceID)
	if err != nil {
		return ReloadConfigSummary{}, err
	}
	return ReloadConfigSummary{VarsCount: count, VarsModified: modified}, nil
}

func (r *Runtime) pullEnv(ctx context.Context, instanceID string) (int, bool, error) {
	inst, err := r.Instance(ctx, instanceID)
	if err != nil {
		return 0, false, err
	}

	repo, release, err := r.Repo(ctx, instanceID)
	if err != nil {
		return 0, false, err
	}
	defer release()

	// Fetch cloud variables if an admin connector is configured (not configured only for tests)
	var cloudPerEnv map[string]map[string]string
	if inst.AdminConnector != "" {
		admin, release, err := r.Admin(ctx, instanceID)
		if err != nil {
			return 0, false, err
		}
		defer release()

		cfg, err := admin.GetConfig(ctx)
		if err != nil && !errors.Is(err, drivers.ErrNotAuthenticated) {
			return 0, false, fmt.Errorf("failed to get project variables: %w", err)
		}
		if cfg != nil {
			cloudPerEnv = cfg.Variables
		}
	}

	// Parse local .env files
	p, err := parser.Parse(ctx, repo, instanceID, inst.Environment, inst.OLAPConnector, false)
	if err != nil {
		return 0, false, fmt.Errorf("failed to parse project: %w", err)
	}

	localPerEnv := p.GetDotEnvPerEnvironment()

	// Check if all environments are already up to date
	equal := true
	totalCount := 0
	for env, cloudVars := range cloudPerEnv {
		totalCount += len(cloudVars)
		if !maps.Equal(cloudVars, localPerEnv[env]) {
			equal = false
			break
		}
	}

	if equal {
		return totalCount, false, nil
	}

	// Write merged variables per environment
	for env, cloudVars := range cloudPerEnv {
		merged := make(map[string]string)
		maps.Copy(merged, localPerEnv[env])
		maps.Copy(merged, cloudVars)

		err = writeEnv(ctx, env, merged, repo)
		if err != nil {
			return 0, false, fmt.Errorf("failed to write env file for %q: %w", env, err)
		}
	}
	return totalCount, true, nil
}

func writeEnv(ctx context.Context, env string, vars map[string]string, repo drivers.RepoStore) error {
	var path string
	if env == "" {
		path = ".env"
	} else {
		path = fmt.Sprintf(".%s.env", env)
	}
	contents, err := godotenv.Marshal(vars)
	if err != nil {
		return fmt.Errorf("failed to marshal env vars: %w", err)
	}
	err = repo.Put(ctx, path, strings.NewReader(contents))
	if err != nil {
		return fmt.Errorf("failed to write %q: %w", path, err)
	}
	_, err = gitutil.EnsureGitignoreHas(ctx, repo, path)
	if err != nil {
		return fmt.Errorf("failed to update .gitignore for %q: %w", path, err)
	}
	return nil
}

func instanceAnnotationsToAttribs(instance *drivers.Instance) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, len(instance.Annotations)+2)
	attrs = append(attrs, attribute.String("instance_id", instance.ID), attribute.String("environment", instance.Environment))
	for k, v := range instance.Annotations {
		attrs = append(attrs, attribute.String(k, v))
	}
	return attrs
}
