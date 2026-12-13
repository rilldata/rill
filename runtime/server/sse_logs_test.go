package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestSSELogsReplayWithoutLimit checks the SSE log stream with logs_replay=true and no logs_replay_limit,
// which any token with ReadObjects can request. Its replay used to panic in a stream goroutine that nothing recovered,
// which crashed the runtime process.
func TestSSELogsReplayWithoutLimit(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{"rill.yaml": "", "models/m.sql": "SELECT 1 AS x"},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 2, 0, 0)
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// The stream runs until the client goes away.
	ctx, cancel := context.WithCancel(auth.WithClaims(t.Context(), &runtime.SecurityClaims{SkipChecks: true}))
	defer cancel()
	time.AfterFunc(500*time.Millisecond, cancel)
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/v1/instances/"+instanceID+"/sse?events=log&logs_replay=true", http.NoBody)
	req.SetPathValue("instance_id", instanceID)
	rec := httptest.NewRecorder()
	srv.SSEHandler(rec, req)

	// The stream ends with an error event for the cancellation; a panic in a stream goroutine would show up there instead of crashing the runtime.
	require.Equal(t, http.StatusOK, rec.Code)
	require.True(t, strings.HasPrefix(rec.Body.String(), ":ok"), rec.Body.String())
	require.NotContains(t, rec.Body.String(), "panic")
}
