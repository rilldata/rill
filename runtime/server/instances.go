package server

import (
	"context"
	"errors"
	"fmt"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ListInstances implements RuntimeService.
func (s *Server) ListInstances(ctx context.Context, req *runtimev1.ListInstancesRequest) (*runtimev1.ListInstancesResponse, error) {
	claims := auth.GetClaims(ctx, "")
	if !claims.Can(runtime.ManageInstances) {
		return nil, ErrForbidden
	}

	instances, err := s.runtime.Instances(ctx)
	if err != nil {
		return nil, err
	}

	pbs := make([]*runtimev1.Instance, 0, len(instances))
	for _, inst := range instances {
		// Skips flags for instances that wait for their variables, like GetInstance does for management callers.
		// Re-reads loaded instances, since one listed before its load has no variables.
		loaded, err := s.runtime.InstanceLoaded(inst.ID)
		if err == nil && loaded {
			inst, err = s.runtime.Instance(ctx, inst.ID)
		}
		if errors.Is(err, drivers.ErrNotFound) {
			continue // Deleted since it was listed
		}
		if err != nil {
			return nil, err
		}
		var featureFlags map[string]bool
		if loaded {
			featureFlags, err = runtime.ResolveFeatureFlags(inst, claims.UserAttributes, true)
			if err != nil {
				return nil, status.Error(codes.InvalidArgument, err.Error())
			}
		}
		pbs = append(pbs, instanceToPB(inst, featureFlags, true))
	}

	return &runtimev1.ListInstancesResponse{Instances: pbs}, nil
}

// GetInstance implements RuntimeService.
func (s *Server) GetInstance(ctx context.Context, req *runtimev1.GetInstanceRequest) (*runtimev1.GetInstanceResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
	)
	s.addInstanceRequestAttributes(ctx, req.InstanceId)

	claims := auth.GetClaims(ctx, req.InstanceId)
	sensitiveAccess := claims.Can(runtime.ReadInstance)
	if !sensitiveAccess {
		// Regular project viewers can access non-sensitive instance information.
		// NOTE: ReadObjects is not the right permission to use, but it's the closest permission that regular project viewers have.
		// TODO: We should split ReadInstance into an admin-level and viewer-level permission instead.
		if !claims.Can(runtime.ReadObjects) {
			return nil, ErrForbidden
		}
	}

	if req.Sensitive && !sensitiveAccess {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to request sensitive instance information")
	}

	// While a restored instance waits for its variables, flags that use them may fail to evaluate.
	// The admin service still needs the instance to resume it or push it a new token, so management callers get it without flags.
	// Other callers keep getting the error, since a missing flag falls back to its default, which may enable a feature.
	// Checked before reading the instance, so a load in between can't pair loaded with the instance from before it.
	loaded, err := s.runtime.InstanceLoaded(req.InstanceId)
	if err != nil {
		return nil, err
	}
	inst, err := s.runtime.Instance(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	var featureFlags map[string]bool
	if loaded || !claims.Can(runtime.ManageInstances) {
		featureFlags, err = runtime.ResolveFeatureFlags(inst, claims.UserAttributes, true)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}

	pb := instanceToPB(inst, featureFlags, req.Sensitive)
	// The admin connector's access token authenticates the deployment to the admin service, so only instance managers get it.
	if req.Sensitive && !claims.Can(runtime.ManageInstances) {
		connectors := make([]*runtimev1.Connector, len(pb.Connectors))
		for i, c := range pb.Connectors {
			if c.Name == inst.AdminConnector && c.Config.GetFields()["access_token"] != nil {
				c = proto.Clone(c).(*runtimev1.Connector)
				delete(c.Config.Fields, "access_token")
			}
			connectors[i] = c
		}
		pb.Connectors = connectors
	}

	return &runtimev1.GetInstanceResponse{
		Instance: pb,
	}, nil
}

// CreateInstance implements RuntimeService.
func (s *Server) CreateInstance(ctx context.Context, req *runtimev1.CreateInstanceRequest) (*runtimev1.CreateInstanceResponse, error) {
	s.addInstanceRequestAttributes(ctx, req.InstanceId)
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.String("args.olap_connector", req.OlapConnector),
		attribute.String("args.repo_connector", req.RepoConnector),
		attribute.String("args.admin_connector", req.AdminConnector),
		attribute.String("args.ai_connector", req.AiConnector),
		attribute.StringSlice("args.connectors", connectorsStrings(req.Connectors)),
	)

	claims := auth.GetClaims(ctx, "")
	if !claims.Can(runtime.ManageInstances) {
		return nil, ErrForbidden
	}

	inst := &drivers.Instance{
		ID:              req.InstanceId,
		Environment:     req.Environment,
		OLAPConnector:   req.OlapConnector,
		RepoConnector:   req.RepoConnector,
		AdminConnector:  req.AdminConnector,
		AIConnector:     req.AiConnector,
		Connectors:      req.Connectors,
		SystemVariables: req.SystemVariables,
		Annotations:     req.Annotations,
		FrontendURL:     req.FrontendUrl,
	}

	err := s.runtime.CreateInstance(ctx, inst)
	if err != nil {
		return nil, err
	}

	featureFlags, err := runtime.ResolveFeatureFlags(inst, claims.UserAttributes, true)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	return &runtimev1.CreateInstanceResponse{
		Instance: instanceToPB(inst, featureFlags, true),
	}, nil
}

// EditInstance implements RuntimeService.
func (s *Server) EditInstance(ctx context.Context, req *runtimev1.EditInstanceRequest) (*runtimev1.EditInstanceResponse, error) {
	s.addInstanceRequestAttributes(ctx, req.InstanceId)
	observability.AddRequestAttributes(ctx, attribute.String("args.instance_id", req.InstanceId))
	if req.OlapConnector != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.olap_connector", *req.OlapConnector))
	}
	if req.RepoConnector != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.repo_connector", *req.RepoConnector))
	}
	if req.AdminConnector != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.admin_connector", *req.AdminConnector))
	}
	if req.AiConnector != nil {
		observability.AddRequestAttributes(ctx, attribute.String("args.ai_connector", *req.AiConnector))
	}
	if len(req.Connectors) > 0 {
		observability.AddRequestAttributes(ctx, attribute.StringSlice("args.connectors", connectorsStrings(req.Connectors)))
	}

	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.ManageInstances) {
		return nil, ErrForbidden
	}

	// The request's fields are applied to the instance as it is now, so a concurrent config load isn't reverted.
	err := s.runtime.UpdateInstance(ctx, req.InstanceId, func(inst *drivers.Instance) {
		inst.Environment = valOrDefault(req.Environment, inst.Environment)
		inst.OLAPConnector = valOrDefault(req.OlapConnector, inst.OLAPConnector)
		inst.RepoConnector = valOrDefault(req.RepoConnector, inst.RepoConnector)
		inst.AdminConnector = valOrDefault(req.AdminConnector, inst.AdminConnector)
		inst.AIConnector = valOrDefault(req.AiConnector, inst.AIConnector)
		if len(req.Connectors) > 0 {
			inst.Connectors = req.Connectors
		}
	}, true)
	if err != nil {
		return nil, err
	}

	_, err = s.runtime.ReloadConfig(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}

	inst, err := s.runtime.Instance(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	featureFlags, err := runtime.ResolveFeatureFlags(inst, claims.UserAttributes, true)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	return &runtimev1.EditInstanceResponse{
		Instance: instanceToPB(inst, featureFlags, true),
	}, nil
}

// DeleteInstance implements RuntimeService.
func (s *Server) DeleteInstance(ctx context.Context, req *runtimev1.DeleteInstanceRequest) (*runtimev1.DeleteInstanceResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
	)
	s.addInstanceRequestAttributes(ctx, req.InstanceId)

	if !auth.GetClaims(ctx, req.InstanceId).Can(runtime.ManageInstances) {
		return nil, ErrForbidden
	}

	err := s.runtime.DeleteInstance(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}

	return &runtimev1.DeleteInstanceResponse{}, nil
}

// GetLogs implements runtimev1.RuntimeServiceServer
func (s *Server) GetLogs(ctx context.Context, req *runtimev1.GetLogsRequest) (*runtimev1.GetLogsResponse, error) {
	s.addInstanceRequestAttributes(ctx, req.InstanceId)
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.Bool("args.ascending", req.Ascending),
		attribute.Int("args.limit", int(req.Limit)),
		attribute.String("args.level", req.Level.String()),
	)

	// Logs are status information, so they need ReadInstance (granted with status access) rather than ReadObjects (granted to every viewer).
	if !auth.GetClaims(ctx, req.InstanceId).Can(runtime.ReadInstance) {
		return nil, ErrForbidden
	}

	lvl := req.Level
	if lvl == runtimev1.LogLevel_LOG_LEVEL_UNSPECIFIED {
		lvl = runtimev1.LogLevel_LOG_LEVEL_INFO // backward compatibility
	}

	logBuffer, err := s.runtime.InstanceLogs(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	return &runtimev1.GetLogsResponse{Logs: logBuffer.GetLogs(req.Ascending, int(req.Limit), lvl)}, nil
}

// WatchLogs implements runtimev1.RuntimeServiceServer
func (s *Server) WatchLogs(req *runtimev1.WatchLogsRequest, srv runtimev1.RuntimeService_WatchLogsServer) error {
	ctx := srv.Context()
	s.addInstanceRequestAttributes(ctx, req.InstanceId)
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.Bool("args.replay", req.Replay),
		attribute.Int("args.replay_limit", int(req.ReplayLimit)),
		attribute.String("args.level", req.Level.String()),
	)

	// Logs are status information, so they need ReadInstance (granted with status access) rather than ReadObjects (granted to every viewer).
	if !auth.GetClaims(ctx, req.InstanceId).Can(runtime.ReadInstance) {
		return ErrForbidden
	}

	lvl := req.Level
	if lvl == runtimev1.LogLevel_LOG_LEVEL_UNSPECIFIED {
		lvl = runtimev1.LogLevel_LOG_LEVEL_INFO // backward compatibility
	}

	logBuffer, err := s.runtime.InstanceLogs(ctx, req.InstanceId)
	if err != nil {
		return err
	}
	if req.Replay {
		for _, l := range logBuffer.GetLogs(true, int(req.ReplayLimit), lvl) {
			err := srv.Send(&runtimev1.WatchLogsResponse{Log: l})
			if err != nil {
				return err
			}
		}
	}

	return logBuffer.WatchLogs(srv.Context(), func(item *runtimev1.Log) {
		err := srv.Send(&runtimev1.WatchLogsResponse{Log: item})
		if err != nil {
			s.logger.Info("failed to send log event", zap.Error(err), observability.ZapCtx(ctx))
		}
	}, lvl)
}

func (s *Server) ReloadConfig(ctx context.Context, req *runtimev1.ReloadConfigRequest) (*runtimev1.ReloadConfigResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
	)
	s.addInstanceRequestAttributes(ctx, req.InstanceId)

	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.ManageInstance) {
		return nil, ErrForbidden
	}

	summary, err := s.runtime.ReloadConfig(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	return &runtimev1.ReloadConfigResponse{
		VariablesCount: int32(summary.VarsCount),
		Modified:       summary.VarsModified,
	}, nil
}

func instanceToPB(inst *drivers.Instance, featureFlags map[string]bool, sensitive bool) *runtimev1.Instance {
	pb := &runtimev1.Instance{
		InstanceId:         inst.ID,
		Environment:        inst.Environment,
		ProjectDisplayName: inst.ProjectDisplayName,
		CreatedOn:          timestamppb.New(inst.CreatedOn),
		UpdatedOn:          timestamppb.New(inst.UpdatedOn),
		FeatureFlags:       featureFlags,
		AiInstructions:     inst.AIInstructions,
		AiPrompts:          inst.AIPrompts,
		FrontendUrl:        inst.FrontendURL,
		Theme:              inst.Theme,
		EmbedOpenUrl:       inst.EmbedOpenURL,
	}

	if sensitive {
		olapConnector := inst.OLAPConnector
		if inst.ProjectOLAPConnector != "" {
			olapConnector = inst.ProjectOLAPConnector
		}

		aiConnector := inst.AIConnector
		if inst.ProjectAIConnector != "" {
			aiConnector = inst.ProjectAIConnector
		}

		pb.OlapConnector = olapConnector
		pb.RepoConnector = inst.RepoConnector
		pb.AdminConnector = inst.AdminConnector
		pb.AiConnector = aiConnector
		pb.Connectors = inst.Connectors
		pb.ProjectConnectors = inst.ProjectConnectors
		pb.Variables = inst.Variables
		pb.ProjectVariables = inst.ProjectVariables
		pb.Annotations = inst.Annotations
	}

	return pb
}

func valOrDefault[T any](ptr *T, def T) T {
	if ptr != nil {
		return *ptr
	}
	return def
}

func connectorsStrings(connectors []*runtimev1.Connector) []string {
	res := make([]string, len(connectors))
	for i, c := range connectors {
		res[i] = fmt.Sprintf("%s:%s", c.Name, c.Type)
	}
	return res
}
