package server

import (
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestAnalystAgentArgsFromPB(t *testing.T) {
	require.Nil(t, analystAgentArgsFromPB(nil))

	// A context without a time range must not become a time range at the Unix epoch.
	args := analystAgentArgsFromPB(&runtimev1.AnalystAgentContext{DisableCharts: true})
	require.True(t, args.DisableCharts)
	require.True(t, args.TimeStart.IsZero())
	require.True(t, args.TimeEnd.IsZero())

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	args = analystAgentArgsFromPB(&runtimev1.AnalystAgentContext{
		Explore:   "sales",
		TimeStart: timestamppb.New(start),
		TimeEnd:   timestamppb.New(end),
	})
	require.Equal(t, "sales", args.Explore)
	require.False(t, args.DisableCharts)
	require.Equal(t, start, args.TimeStart)
	require.Equal(t, end, args.TimeEnd)
}
