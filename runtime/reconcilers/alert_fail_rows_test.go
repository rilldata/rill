package reconcilers

import (
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestNewAlertFailRowsDataError(t *testing.T) {
	schema := &runtimev1.StructType{Fields: []*runtimev1.StructType_Field{
		{Name: "country", Type: &runtimev1.Type{Code: runtimev1.Type_CODE_STRING}},
		{Name: "tags", Type: &runtimev1.Type{Code: runtimev1.Type_CODE_ARRAY, ArrayElementType: &runtimev1.Type{Code: runtimev1.Type_CODE_STRING}}},
	}}
	// A value that doesn't match its field's type can't be converted to JSON.
	rows := []map[string]any{{"country": "Denmark", "tags": struct{ X int }{X: 1}}}

	res := newAlertFailRows(schema, rows, 10)
	require.Nil(t, res.data)
	require.Error(t, res.dataErr)
	// The rows for emails and Slack are still formatted.
	require.Equal(t, []string{"country", "tags"}, res.columns)
	require.Len(t, res.rows, 1)
	require.Equal(t, "Denmark", res.rows[0][0])
}
