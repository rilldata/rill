package server_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestEditInstance checks that EditInstance preserves the instance fields that aren't in the request.
func TestEditInstance(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Variables:   map[string]string{"foo": "bar"},
		FrontendURL: "https://example.com",
	})
	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	inst, err := rt.Instance(t.Context(), instanceID)
	require.NoError(t, err)
	extra := &runtimev1.Connector{Name: "extra", Type: "duckdb", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": ":memory:"}))}
	_, err = srv.EditInstance(testCtx(), &runtimev1.EditInstanceRequest{
		InstanceId: instanceID,
		Connectors: append(slices.Clone(inst.Connectors), extra),
	})
	require.NoError(t, err)

	inst, err = rt.Instance(t.Context(), instanceID)
	require.NoError(t, err)
	require.Equal(t, "extra", inst.Connectors[len(inst.Connectors)-1].Name)
	require.Equal(t, "bar", inst.Variables["foo"])
	require.Equal(t, "https://example.com", inst.FrontendURL)
}

// TestGetInstanceAdminAccessToken checks that only instance managers get the admin connector's access token.
func TestGetInstanceAdminAccessToken(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	inst, err := rt.Instance(t.Context(), instanceID)
	require.NoError(t, err)
	admin := &runtimev1.Connector{Name: "noop_admin", Type: "noop_admin", Config: testruntime.Must(structpb.NewStruct(map[string]any{"access_token": "tok"}))}
	_, err = srv.EditInstance(testCtx(), &runtimev1.EditInstanceRequest{
		InstanceId: instanceID,
		Connectors: append(slices.Clone(inst.Connectors), admin),
	})
	require.NoError(t, err)

	accessToken := func(ctx context.Context) *structpb.Value {
		res, err := srv.GetInstance(ctx, &runtimev1.GetInstanceRequest{InstanceId: instanceID, Sensitive: true})
		require.NoError(t, err)
		for _, c := range res.Instance.Connectors {
			if c.Name == "noop_admin" {
				return c.Config.Fields["access_token"]
			}
		}
		return nil
	}
	statusCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadInstance}})
	require.Nil(t, accessToken(statusCtx))
	require.Equal(t, "tok", accessToken(testCtx()).GetStringValue())
}

// TestCreateInstanceWaitsForVariables checks that CreateInstance returns without waiting for the admin service,
// and that the new instance loads its variables from it before it starts.
func TestCreateInstanceWaitsForVariables(t *testing.T) {
	rt := testruntime.New(t, false)
	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	admin := &switchableAdmin{config: drivers.Config{Variables: map[string]map[string]string{"": {"foo": "bar"}}}}

	ctx, cancel := context.WithTimeout(testCtx(), 10*time.Second)
	defer cancel()
	res, err := srv.CreateInstance(ctx, &runtimev1.CreateInstanceRequest{
		Environment:    "test",
		OlapConnector:  "duckdb",
		RepoConnector:  "repo",
		AdminConnector: "noop_admin",
		Connectors: []*runtimev1.Connector{
			{Type: "file", Name: "repo", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": t.TempDir()}))},
			{Type: "duckdb", Name: "duckdb", Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": ":memory:"}))},
			testruntime.AdminServiceConnector(t, admin),
		},
		Variables: map[string]string{"ignored": "true"},
	})
	require.NoError(t, err)
	id := res.Instance.InstanceId
	loaded, err := rt.InstanceLoaded(id)
	require.NoError(t, err)
	require.False(t, loaded)

	admin.setAvailable()
	_, err = rt.Controller(ctx, id)
	require.NoError(t, err)
	inst, err := rt.Instance(ctx, id)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"foo": "bar"}, inst.Variables)
}

// TestInstanceWhileWaitingForVariables checks the instance APIs that the admin service uses on a restored instance that waits for its variables,
// with feature flags that need them.
func TestInstanceWhileWaitingForVariables(t *testing.T) {
	admin := &switchableAdmin{config: drivers.Config{Variables: map[string]map[string]string{"": {"limit": "10"}}}}
	rt, instanceID := testruntime.NewRestoredInstance(t, testruntime.InstanceOptions{
		AdminService: admin,
		Files:        map[string]string{"rill.yaml": "features:\n  limited: \"{{ .env.limit }} > 5\"\n"},
	}, nil)
	srv, err := server.NewServer(t.Context(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	loaded, err := rt.InstanceLoaded(instanceID)
	require.NoError(t, err)
	require.False(t, loaded)

	// The admin service gets the instance without flags, to resume the deployment or push it a new token.
	// Other callers get the error, since a missing flag falls back to its default.
	res, err := srv.GetInstance(testCtx(), &runtimev1.GetInstanceRequest{InstanceId: instanceID, Sensitive: true})
	require.NoError(t, err)
	require.Empty(t, res.Instance.FeatureFlags)
	viewerCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadObjects}})
	_, err = srv.GetInstance(viewerCtx, &runtimev1.GetInstanceRequest{InstanceId: instanceID})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	list, err := srv.ListInstances(testCtx(), &runtimev1.ListInstancesRequest{})
	require.NoError(t, err)
	require.Len(t, list.Instances, 1)
	require.Empty(t, list.Instances[0].FeatureFlags)

	// Pushing a new token loads the instance, which the response reflects.
	admin.setAvailable()
	edited, err := srv.EditInstance(testCtx(), &runtimev1.EditInstanceRequest{InstanceId: instanceID, Connectors: res.Instance.Connectors})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"limit": "10"}, edited.Instance.Variables)
	require.True(t, edited.Instance.FeatureFlags["limited"])
	list, err = srv.ListInstances(testCtx(), &runtimev1.ListInstancesRequest{})
	require.NoError(t, err)
	require.True(t, list.Instances[0].FeatureFlags["limited"])
}

func TestLogsAccess(t *testing.T) {
	srv, instanceID := getTestServer(t)

	// Claims matching a Rill Cloud project viewer, an embed or a share link; logs are status information they must not see.
	viewerCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		Permissions: []runtime.Permission{runtime.ReadAPI, runtime.ReadMetrics, runtime.ReadObjects, runtime.UseAI},
	})

	// Claims with ReadInstance, as granted to users with status or manage access.
	adminCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		Permissions: []runtime.Permission{runtime.ReadInstance},
	})

	t.Run("GetLogs", func(t *testing.T) {
		req := &runtimev1.GetLogsRequest{InstanceId: instanceID, Limit: -1, Level: runtimev1.LogLevel_LOG_LEVEL_DEBUG}

		_, err := srv.GetLogs(viewerCtx, req)
		require.ErrorIs(t, err, server.ErrForbidden)

		res, err := srv.GetLogs(adminCtx, req)
		require.NoError(t, err)
		require.NotEmpty(t, res.Logs)
	})

	// The SSE endpoint is the path the web UI uses; it serves WatchLogs.
	t.Run("WatchLogs", func(t *testing.T) {
		body := watchLogsSSE(t, viewerCtx, srv, instanceID)
		require.Contains(t, body, "event: error")
		require.Contains(t, body, "PermissionDenied")
		require.NotContains(t, body, "event: log")

		body = watchLogsSSE(t, adminCtx, srv, instanceID)
		require.NotContains(t, body, "PermissionDenied")
		require.Contains(t, body, "event: log")
	})
}

// watchLogsSSE subscribes to the instance's log events over SSE with replay, and returns what the server sent within a second.
func watchLogsSSE(t *testing.T, ctx context.Context, srv *server.Server, instanceID string) string {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/instances/"+instanceID+"/sse?events=log&logs_replay=true&logs_replay_limit=100&logs_level=LOG_LEVEL_DEBUG", http.NoBody)
	req.SetPathValue("instance_id", instanceID)

	// The handler returns after an error event, or when the context is cancelled.
	rec := httptest.NewRecorder()
	srv.SSEHandler(rec, req)

	body, err := io.ReadAll(rec.Result().Body)
	require.NoError(t, err)
	return string(body)
}

// switchableAdmin is an admin service that is unavailable until setAvailable is called, like one that rejects a revoked token.
type switchableAdmin struct {
	drivers.AdminService // Not implemented; calls to methods that are not overridden panic

	mu        sync.Mutex
	available bool
	config    drivers.Config
}

func (a *switchableAdmin) setAvailable() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.available = true
}

func (a *switchableAdmin) GetConfig(ctx context.Context) (*drivers.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.available {
		return nil, errors.New("admin service unavailable")
	}
	cfg := a.config
	return &cfg, nil
}
