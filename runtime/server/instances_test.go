package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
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
