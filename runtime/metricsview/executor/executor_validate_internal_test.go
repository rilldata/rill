package executor

import (
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestValidateIndividualRecordsPanic checks that a panic while validating a single dimension or measure fails validation.
// The goroutines report errors through res, so a panic recovered by the errgroup must not be dropped and let the metrics view pass.
func TestValidateIndividualRecordsPanic(t *testing.T) {
	// Without an OLAP connection, validating a dimension that has an expression panics on the nil handle.
	e := &Executor{rt: &runtime.Runtime{Logger: zap.NewNop()}}
	mv := &runtimev1.MetricsViewSpec{
		Dimensions: []*runtimev1.MetricsViewSpec_Dimension{{Name: "d", Expression: "upper(x)"}},
	}
	res := &ValidateMetricsViewResult{}
	e.validateIndividualDimensionsAndMeasures(t.Context(), nil, mv, nil, res)
	require.Len(t, res.OtherErrs, 1)
	require.ErrorContains(t, res.OtherErrs[0], "panic")
}
