package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/server/auth"
)

func (s *Server) PushEnv(ctx context.Context, req *runtimev1.PushEnvRequest) (*runtimev1.PushEnvResponse, error) {
	if !auth.GetClaims(ctx, req.InstanceId).Can(runtime.EditRepo) {
		return nil, ErrForbidden
	}

	inst, err := s.runtime.Instance(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}

	repo, release, err := s.runtime.Repo(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	defer release()

	admin, release, err := s.runtime.Admin(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	defer release()

	// Parse local .env files
	p, err := parser.Parse(ctx, repo, req.InstanceId, inst.Environment, inst.OLAPConnector, false)
	if err != nil {
		return nil, fmt.Errorf("failed to parse project: %w", err)
	}

	localPerEnv := p.GetDotEnvPerEnvironment()

	// Fetch existing cloud variables
	cfg, err := admin.GetConfig(ctx)
	if err != nil && !errors.Is(err, drivers.ErrNotAuthenticated) {
		return nil, fmt.Errorf("failed to get project variables: %w", err)
	}
	var cloudPerEnv map[string]map[string]string
	if cfg != nil {
		cloudPerEnv = cfg.Variables
	}
	if cloudPerEnv == nil {
		cloudPerEnv = make(map[string]map[string]string)
	}

	var addedCount, changedCount int32

	for env, local := range envVariablesToPush(inst.Environment, localPerEnv, cloudPerEnv) {
		cloud := cloudPerEnv[env]

		// Merge: start with cloud, overlay local; track what changed
		merged := make(map[string]string)
		maps.Copy(merged, cloud)
		var added, changed int32
		for k, v := range local {
			if _, exists := cloud[k]; !exists {
				added++
			} else if cloud[k] != v {
				changed++
			}
			merged[k] = v
		}

		if added == 0 && changed == 0 {
			continue
		}

		err = admin.UpdateProjectVariables(ctx, env, merged)
		if err != nil {
			return nil, fmt.Errorf("failed to update project variables for environment %q: %w", env, err)
		}

		addedCount += added
		changedCount += changed
	}

	return &runtimev1.PushEnvResponse{
		AddedCount:   addedCount,
		ChangedCount: changedCount,
	}, nil
}

// envVariablesToPush returns the local variables to push, keyed by the environment they are pushed to.
//
// Shared variables (the empty environment) apply to prod, so changing them requires permission to manage prod.
// A prod instance pushes the base .env file to the shared variables and its .prod.env file to the prod variables.
// Any other instance pushes to its own environment only, which is all that an editable dev deployment is allowed to change:
//   - Its .<environment>.env file is authoritative for the names it sets, like when the project is parsed.
//   - From the base .env file, it only pushes names that the environment doesn't set, locally or in the cloud,
//     and whose value differs from the shared variable, so that shared values don't become overrides in the environment.
//
// The base file can't be compared with the shared variables for names the environment sets,
// because the admin service leaves shared variables out of the config when the environment overrides them (comparing names case-insensitively),
// and the config reloader then leaves their old values in the base file.
// Deciding per name this way also makes a second push of unchanged files a no-op.
func envVariablesToPush(environment string, localPerEnv, cloudPerEnv map[string]map[string]string) map[string]map[string]string {
	if environment == "" || environment == "prod" {
		res := map[string]map[string]string{"": localPerEnv[""]}
		if environment != "" {
			res[environment] = localPerEnv[environment]
		}
		return res
	}

	local := localPerEnv[environment]
	envNames := make(map[string]bool)
	for k := range local {
		envNames[strings.ToLower(k)] = true
	}
	for k := range cloudPerEnv[environment] {
		envNames[strings.ToLower(k)] = true
	}

	// Variable names are compared case-insensitively, like in the admin service.
	shared := make(map[string]string)
	for k, v := range cloudPerEnv[""] {
		shared[strings.ToLower(k)] = v
	}

	res := maps.Clone(local)
	if res == nil {
		res = make(map[string]string)
	}
	for k, v := range localPerEnv[""] {
		if envNames[strings.ToLower(k)] {
			continue
		}
		if s, ok := shared[strings.ToLower(k)]; ok && s == v {
			continue
		}
		res[k] = v
	}
	return map[string]map[string]string{environment: res}
}
