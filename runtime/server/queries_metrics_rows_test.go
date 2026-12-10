package server_test

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/extensions"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/apache/arrow-go/v18/parquet"

	"github.com/apache/arrow-go/v18/parquet/file"
	"github.com/apache/arrow-go/v18/parquet/pqarrow"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/queries"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/xuri/excelize/v2"
)

func TestServer_MetricsViewRows(t *testing.T) {
	t.Parallel()
	server, instanceId := getMetricsTestServer(t, "ad_bids_2rows")

	tr, err := server.MetricsViewRows(testCtx(), &runtimev1.MetricsViewRowsRequest{
		InstanceId:      instanceId,
		MetricsViewName: "ad_bids_metrics",
	})
	require.NoError(t, err)
	require.Equal(t, 2, len(tr.Data))
	require.Equal(t, 11, len(tr.Meta))

}

func TestServer_MetricsViewRows_Granularity(t *testing.T) {
	t.Parallel()
	server, instanceId := getMetricsTestServer(t, "ad_bids_2rows")

	tr, err := server.MetricsViewRows(testCtx(), &runtimev1.MetricsViewRowsRequest{
		InstanceId:      instanceId,
		MetricsViewName: "ad_bids_metrics",
	})
	require.NoError(t, err)
	require.Equal(t, 2, len(tr.Data))
	require.Equal(t, 11, len(tr.Meta))
}

/*
|id |timestamp               |publisher|domain   |bid_price|volume|impressions|ad words|clicks|device|
|---|------------------------|---------|---------|---------|------|-----------|--------|------|------|
|0  |2022-01-01T14:49:50.459Z|         |msn.com  |2        |4     |2          |cars    |      |iphone|
|1  |2022-01-02T11:58:12.475Z|Yahoo    |yahoo.com|2        |4     |1          |cars    |1     |      |
*/
func TestServer_MetricsViewRows_Granularity_Kathmandu(t *testing.T) {
	t.Parallel()
	server, instanceId := getMetricsTestServer(t, "ad_bids_2rows")

	tr, err := server.MetricsViewRows(testCtx(), &runtimev1.MetricsViewRowsRequest{
		InstanceId:      instanceId,
		MetricsViewName: "ad_bids_metrics",
		TimeStart:       parseTimeToProtoTimeStamps(t, "2022-01-01T14:15:00Z"),
		TimeEnd:         parseTimeToProtoTimeStamps(t, "2022-01-01T15:15:00Z"),
		TimeZone:        "Asia/Kathmandu",
	})
	require.NoError(t, err)
	require.Equal(t, 1, len(tr.Data))
}

// TestServer_MetricsViewRows_RowFilterCache checks that cached results are not shared between callers with different row filters.
func TestServer_MetricsViewRows_RowFilterCache(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":    "",
			"models/m.sql": "SELECT * FROM (VALUES ('a', 1), ('a', 2), ('b', 3)) AS t(org_id, n)",
			"metrics/mv.yaml": `
type: metrics_view
model: m
dimensions:
  - column: org_id
measures:
  - name: total
    expression: sum(n)
security:
  access: true
  row_filter: "org_id = '{{ .user.org_id }}'"
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, nil, ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	query := func(orgID string) (*runtimev1.MetricsViewRowsResponse, error) {
		ctx := auth.WithClaims(context.Background(), &runtime.SecurityClaims{
			UserAttributes: map[string]any{"org_id": orgID},
			Permissions:    []runtime.Permission{runtime.ReadMetrics},
		})
		return srv.MetricsViewRows(ctx, &runtimev1.MetricsViewRowsRequest{
			InstanceId:      instanceID,
			MetricsViewName: "mv",
			Limit:           10,
		})
	}

	orgIDs := func(res *runtimev1.MetricsViewRowsResponse) []string {
		var ids []string
		for _, row := range res.Data {
			ids = append(ids, row.Fields["org_id"].GetStringValue())
		}
		return ids
	}

	// Cache writes are asynchronous, so poll until the caller's result is served from the cache.
	// A cache hit returns the cached response object itself,
	// so two consecutive queries returning the same object confirm the hit.
	// Comparing against the first response is racy: a miss while polling can overwrite the cached object.
	requireCached := func(orgID string) {
		require.Eventually(t, func() bool {
			r1, err1 := query(orgID)
			r2, err2 := query(orgID)
			return err1 == nil && err2 == nil && r1 == r2
		}, 5*time.Second, 10*time.Millisecond)
	}

	a, err := query("a")
	require.NoError(t, err)
	require.Equal(t, []string{"a", "a"}, orgIDs(a))
	requireCached("a")

	// The same request with a different row filter must not be served a's cached result.
	b, err := query("b")
	require.NoError(t, err)
	require.Equal(t, []string{"b"}, orgIDs(b))
	requireCached("b")

	// Both callers keep getting their own cached results.
	a, err = query("a")
	require.NoError(t, err)
	require.Equal(t, []string{"a", "a"}, orgIDs(a))
}

// TestServer_MetricsViewRows_FieldAccess checks that rows mode does not return the underlying columns of fields hidden by the security policy.
func TestServer_MetricsViewRows_FieldAccess(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":    "",
			"models/m.sql": "SELECT * FROM (VALUES ('a', 'secret-1', 1), ('b', 'secret-2', 3)) AS t(org_id, ssn, n)",
			"metrics/mv.yaml": `
type: metrics_view
model: m
dimensions:
  - column: org_id
  - column: ssn
measures:
  - name: total
    expression: sum(n)
security:
  access: true
  include:
    - if: true
      names: [org_id, total]
    - if: "{{ .user.admin }}"
      names: '*'
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, nil, ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	ctxFor := func(admin bool) context.Context {
		return auth.WithClaims(context.Background(), &runtime.SecurityClaims{
			UserAttributes: map[string]any{"admin": admin},
			Permissions:    []runtime.Permission{runtime.ReadMetrics},
		})
	}

	// A user who can't access every field can't query rows, through any API.
	_, err = srv.MetricsViewRows(ctxFor(false), &runtimev1.MetricsViewRowsRequest{
		InstanceId:      instanceID,
		MetricsViewName: "mv",
		Limit:           10,
	})
	require.ErrorContains(t, err, "action not allowed")

	_, err = srv.MetricsViewAggregation(ctxFor(false), &runtimev1.MetricsViewAggregationRequest{
		InstanceId:  instanceID,
		MetricsView: "mv",
		Rows:        true,
	})
	require.ErrorContains(t, err, "action not allowed")

	props, err := structpb.NewStruct(map[string]any{"metrics_view": "mv", "rows": true})
	require.NoError(t, err)
	_, err = srv.QueryResolver(ctxFor(false), &runtimev1.QueryResolverRequest{
		InstanceId:         instanceID,
		Resolver:           "metrics",
		ResolverProperties: props,
	})
	require.ErrorContains(t, err, "action not allowed")

	// A user who can access every field gets the underlying rows.
	res, err := srv.MetricsViewRows(ctxFor(true), &runtimev1.MetricsViewRowsRequest{
		InstanceId:      instanceID,
		MetricsViewName: "mv",
		Limit:           10,
	})
	require.NoError(t, err)
	require.Len(t, res.Data, 2)
	require.Contains(t, res.Data[0].Fields, "ssn")
}

func TestServer_MetricsViewRows_export_xlsx(t *testing.T) {
	t.Parallel()
	rt, instanceId := testruntime.NewInstanceForProject(t, "ad_bids_2rows")

	ctx := testCtx()
	mvName := "ad_bids_metrics"

	q := &queries.MetricsViewRows{
		MetricsViewName: mvName,
		SecurityClaims:  testClaims(),
	}

	var buf bytes.Buffer

	err := q.Export(ctx, rt, instanceId, &buf, &runtime.ExportOptions{
		Format: runtimev1.ExportFormat_EXPORT_FORMAT_XLSX,
	})
	require.NoError(t, err)

	file, err := excelize.OpenReader(&buf)
	rows, err := file.GetRows("Sheet1")
	require.NoError(t, err)

	require.Equal(t, 3, len(rows))
	require.Equal(t, []string{"timestamp", "publisher", "domain", "bid_price", "volume", "impressions", "ad words", "clicks", "numeric_dim", "device"}, rows[0][1:])
	require.Equal(t, []string{"1/1/22 14:49", "", "msn.com", "2", "4", "2", "cars", "", "1", "iphone"}, rows[1][1:])
	require.Equal(t, []string{"1/2/22 11:58", "Yahoo", "yahoo.com", "2", "4", "1", "cars", "1", "1"}, rows[2][1:])
}

func getColumnChunk(tbl arrow.Table, col int) arrow.Array {
	return tbl.Column(col).Data().Chunk(0)
}

func TestServer_MetricsViewRows_parquet_export(t *testing.T) {
	t.Parallel()
	rt, instanceId := testruntime.NewInstanceForProject(t, "ad_bids_2rows")

	ctx := testCtx()
	mvName := "ad_bids_metrics_parquet"

	q := &queries.MetricsViewRows{
		MetricsViewName: mvName,
		SecurityClaims:  testClaims(),
	}

	var buf bytes.Buffer

	err := q.Export(ctx, rt, instanceId, &buf, &runtime.ExportOptions{
		Format: runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET,
	})
	require.NoError(t, err)

	f, err := os.CreateTemp("", "test-export-*")
	require.NoError(t, err)
	defer os.Remove(f.Name())
	defer f.Close()

	f.Write(buf.Bytes())
	mem := memory.NewCheckedAllocator(memory.DefaultAllocator)
	defer mem.AssertSize(t, 0)
	rdr, err := file.OpenParquetFile(f.Name(), false, file.WithReadProps(parquet.NewReaderProperties(mem)))
	require.NoError(t, err)
	defer rdr.Close()

	arrowRdr, err := pqarrow.NewFileReader(rdr, pqarrow.ArrowReadProperties{}, mem)
	require.NoError(t, err)
	tbl, err := arrowRdr.ReadTable(ctx)
	require.NoError(t, err)

	/*
	   -1::INT1 as tint1,
	   -2::INT2 as tint2,
	   -4::INT4 as tint4,
	   -8::INT8 as tint8,
	   1::UTINYINT as tuint1,
	   2::USMALLINT as tuint2,
	   4::UINTEGER as tuint4,
	   8::UBIGINT as tuint8,
	   1::HUGEINT as thugeint,
	   4::FLOAT4 as tfloat4,
	   8::FLOAT8 as tfloat8,
	   1::DECIMAL(18,3) as tdecimal,
	   TRUE as tbool,
	   ['a','b'] as tlist,
	   map {'f1' : 1, 'f2': 2} as tmap,
	   {'f1' : 1, 'f2': { 'f3': 3 }} as tstruct,
	   TIMESTAMP '2023-01-01' as timestamp,
	   uuid() as tuuid
	*/
	index := 0
	flds := arrowRdr.Manifest.Fields

	require.Equal(t, "tint1", flds[index].Field.Name)
	require.Equal(t, arrow.INT8, flds[index].Field.Type.ID())
	tint1 := getColumnChunk(tbl, index).(*array.Int8)
	defer tint1.Release()

	require.Equal(t, int8(-1), tint1.Value(0))
	index++

	require.Equal(t, "tint2", flds[index].Field.Name)
	require.Equal(t, arrow.INT16, flds[index].Field.Type.ID())
	tint2 := getColumnChunk(tbl, index).(*array.Int16)
	defer tint2.Release()
	require.Equal(t, int16(-2), tint2.Value(0))
	index++

	require.Equal(t, "tint4", flds[index].Field.Name)
	require.Equal(t, arrow.INT32, flds[index].Field.Type.ID())
	tint4 := getColumnChunk(tbl, index).(*array.Int32)
	defer tint4.Release()
	require.Equal(t, int32(-4), tint4.Value(0))
	index++

	require.Equal(t, "tint8", flds[index].Field.Name)
	require.Equal(t, arrow.INT64, flds[index].Field.Type.ID())
	tint8 := getColumnChunk(tbl, index).(*array.Int64)
	defer tint8.Release()
	require.Equal(t, int64(-8), tint8.Value(0))
	index++

	require.Equal(t, "tuint1", flds[index].Field.Name)
	require.Equal(t, arrow.UINT8, flds[index].Field.Type.ID())
	tuint1 := getColumnChunk(tbl, index).(*array.Uint8)
	defer tuint1.Release()
	require.Equal(t, uint8(1), tuint1.Value(0))
	index++

	require.Equal(t, "tuint2", flds[index].Field.Name)
	require.Equal(t, arrow.UINT16, flds[index].Field.Type.ID())
	tuint2 := getColumnChunk(tbl, index).(*array.Uint16)
	defer tuint2.Release()
	require.Equal(t, uint16(2), tuint2.Value(0))
	index++

	require.Equal(t, "tuint4", flds[index].Field.Name)
	require.Equal(t, arrow.UINT32, flds[index].Field.Type.ID())
	tuint4 := getColumnChunk(tbl, index).(*array.Uint32)
	defer tuint4.Release()
	require.Equal(t, uint32(4), tuint4.Value(0))
	index++

	require.Equal(t, "tuint8", flds[index].Field.Name)
	require.Equal(t, arrow.UINT64, flds[index].Field.Type.ID())
	tuint8 := getColumnChunk(tbl, index).(*array.Uint64)
	defer tuint8.Release()
	require.Equal(t, uint64(8), tuint8.Value(0))
	index++

	require.Equal(t, "thugeint", flds[index].Field.Name)
	require.Equal(t, arrow.FLOAT64, flds[index].Field.Type.ID())
	thugeint := getColumnChunk(tbl, index).(*array.Float64)
	defer thugeint.Release()
	require.Equal(t, float64(1), thugeint.Value(0))
	index++

	require.Equal(t, "tfloat4", flds[index].Field.Name)
	require.Equal(t, arrow.FLOAT32, flds[index].Field.Type.ID())
	tfloat4 := getColumnChunk(tbl, index).(*array.Float32)
	defer tfloat4.Release()
	require.Equal(t, float32(4), tfloat4.Value(0))
	index++

	require.Equal(t, "tfloat8", flds[index].Field.Name)
	require.Equal(t, arrow.FLOAT64, flds[index].Field.Type.ID())
	tfloat8 := getColumnChunk(tbl, index).(*array.Float64)
	defer tfloat8.Release()
	require.Equal(t, float64(8), tfloat8.Value(0))
	index++

	require.Equal(t, "tdecimal", flds[index].Field.Name)
	require.Equal(t, arrow.DECIMAL128, flds[index].Field.Type.ID())
	tdecimal := getColumnChunk(tbl, index).(*array.Decimal128)
	defer tdecimal.Release()
	require.Equal(t, float32(1), tdecimal.Value(0).ToFloat32(3))
	index++

	require.Equal(t, "tbool", flds[index].Field.Name)
	require.Equal(t, arrow.BOOL, flds[index].Field.Type.ID())
	tbool := getColumnChunk(tbl, index).(*array.Boolean)
	defer tbool.Release()
	require.Equal(t, true, tbool.Value(0))
	index++

	require.Equal(t, "tlist", flds[index].Field.Name)
	require.Equal(t, arrow.LIST, flds[index].Field.Type.ID())
	tlist := getColumnChunk(tbl, index).(*array.List)
	defer tlist.Release()
	strList := tlist.ListValues().(*array.String)
	require.Equal(t, "a", strList.Value(0))
	require.Equal(t, "b", strList.Value(1))
	index++

	require.Equal(t, "tmap", flds[index].Field.Name)
	require.Equal(t, arrow.MAP, flds[index].Field.Type.ID())
	tmap := getColumnChunk(tbl, index).(*array.Map)
	defer tmap.Release()
	keys := tmap.Keys().(*array.String)
	values := tmap.Items().(*array.Int32)
	require.Equal(t, "f1", keys.Value(0))
	require.Equal(t, "f2", keys.Value(1))
	require.Equal(t, int32(1), values.Value(0))
	require.Equal(t, int32(2), values.Value(1))
	index++

	require.Equal(t, "tstruct", flds[index].Field.Name)
	require.Equal(t, arrow.STRUCT, flds[index].Field.Type.ID())
	tstruct := getColumnChunk(tbl, index).(*array.Struct)
	defer tstruct.Release()
	fields := tstruct.Field(0).(*array.Int32)
	require.Equal(t, int32(1), fields.Value(0))
	substruct := tstruct.Field(1).(*array.Struct)
	subfield := substruct.Field(0).(*array.Int32)
	require.Equal(t, int32(3), subfield.Value(0))
	index++

	require.Equal(t, "timestamp", flds[index].Field.Name)
	require.Equal(t, arrow.TIMESTAMP, flds[index].Field.Type.ID())
	ttimestamp := getColumnChunk(tbl, index).(*array.Timestamp)
	defer ttimestamp.Release()
	require.Equal(t, "2023-01-01T00:00:00Z", ttimestamp.Value(0).ToTime(arrow.Microsecond).Format(time.RFC3339))
	index++

	require.Equal(t, "ttime", flds[index].Field.Name)
	require.Equal(t, arrow.TIME64, flds[index].Field.Type.ID())
	ttime := getColumnChunk(tbl, index).(*array.Time64)
	defer ttime.Release()
	require.Equal(t, "12:00:00", ttime.Value(0).ToTime(arrow.Microsecond).Format(time.TimeOnly))
	index++

	require.Equal(t, "tdate", flds[index].Field.Name)
	require.Equal(t, arrow.DATE32, flds[index].Field.Type.ID())
	tdate := getColumnChunk(tbl, index).(*array.Date32)
	defer tdate.Release()
	require.Equal(t, "2023-01-02", tdate.Value(0).FormattedString())
	index++

	require.Equal(t, "tuuid", flds[index].Field.Name)
	extType, ok := flds[index].Field.Type.(arrow.ExtensionType)
	require.True(t, ok)
	require.Equal(t, arrow.FIXED_SIZE_BINARY, extType.StorageType().ID())
	tuuid := getColumnChunk(tbl, index).(*extensions.UUIDArray)
	defer tuuid.Release()
	require.True(t, len(tuuid.Value(0)) > 0)
}

func TestServer_MetricsViewRows_export_csv(t *testing.T) {
	t.Parallel()
	rt, instanceId := testruntime.NewInstanceForProject(t, "ad_bids_2rows")

	ctx := testCtx()
	mvName := "ad_bids_metrics"

	q := &queries.MetricsViewRows{
		MetricsViewName: mvName,
		SecurityClaims:  testClaims(),
	}

	var buf bytes.Buffer

	err := q.Export(ctx, rt, instanceId, &buf, &runtime.ExportOptions{
		Format: runtimev1.ExportFormat_EXPORT_FORMAT_CSV,
	})
	require.NoError(t, err)

	require.True(t, len(buf.Bytes()) > 0)
}
