package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/httputil"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"go.uber.org/zap"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestExportWorkbookHandler(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			// The flag is templated per user, as a project may do, so the handler must resolve it for the caller.
			"rill.yaml": `
features:
  canvas_excel_export: '{{ not .user.embed }}'
`,
			"m1.sql": "SELECT 'US' AS country",
			"mv1.yaml": `
type: metrics_view
version: 1
model: m1
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
`,
			"c1.yaml": `
type: canvas
rows:
- items:
  - kpi:
      metrics_view: mv1
      measure: count
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 5, 0, 0)

	srv, err := NewServer(context.Background(), &Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	serve := func(ctx context.Context, claims *runtime.SecurityClaims, body io.Reader) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", body).WithContext(auth.WithClaims(ctx, claims))
		req.SetPathValue("instance_id", instanceID)
		httputil.Handler(srv.exportWorkbookHandler).ServeHTTP(rec, req)
		return rec
	}
	call := func(claims *runtime.SecurityClaims, body []byte) *httptest.ResponseRecorder {
		return serve(context.Background(), claims, bytes.NewReader(body))
	}

	workbookRequest := func(canvas string) []byte {
		rows, err := structpb.NewList([]any{"US", 1})
		require.NoError(t, err)
		data, err := protojson.Marshal(&runtimev1.CanvasWorkbookExportRequest{
			Canvas: canvas,
			Meta:   &runtimev1.WorkbookMeta{Title: "Countries"},
			DashboardSheets: []*runtimev1.WorkbookDashboardSheet{{
				Title: "Countries",
				Blocks: []*runtimev1.WorkbookBlock{{
					Component: "c1--component-0-0",
					Title:     "Count by country",
					Geometry:  &runtimev1.WorkbookGeometry{WidthPx: 400, HeightPx: 300},
					Content: &runtimev1.WorkbookBlock_Chart{Chart: &runtimev1.WorkbookChartBlock{
						DataSheetId:    "d1",
						Type:           runtimev1.WorkbookChartType_WORKBOOK_CHART_TYPE_COLUMN,
						CategoryColumn: "country",
						Series:         []*runtimev1.WorkbookChartSeries{{Column: "count"}},
					}},
				}},
			}},
			DataSheets: []*runtimev1.WorkbookDataSheet{{
				Id:    "d1",
				Title: "Count by country",
				Columns: []*runtimev1.WorkbookColumn{
					{Name: "country", DisplayName: "Country", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_STRING},
					{Name: "count", DisplayName: "Count", Type: runtimev1.WorkbookColumnType_WORKBOOK_COLUMN_TYPE_NUMBER},
				},
				Rows: []*structpb.ListValue{rows},
			}},
		})
		require.NoError(t, err)
		return data
	}

	reader := &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadMetrics}}

	t.Run("renders a workbook", func(t *testing.T) {
		rec := call(reader, workbookRequest("c1"))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", rec.Header().Get("Content-Type"))
		require.Regexp(t, `^attachment; filename="Countries_\d{14}\.xlsx"$`, rec.Header().Get("Content-Disposition"))
		f, err := excelize.OpenReader(bytes.NewReader(rec.Body.Bytes()))
		require.NoError(t, err)
		defer f.Close()
		require.Equal(t, []string{"Countries", "Data - Count by country"}, f.GetSheetList())
		v, err := f.GetCellValue("Data - Count by country", "A2")
		require.NoError(t, err)
		require.Equal(t, "US", v)
	})

	t.Run("requires the feature flag", func(t *testing.T) {
		embed := &runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadMetrics}, UserAttributes: map[string]any{"embed": true}}
		rec := call(embed, workbookRequest("c1"))
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.Contains(t, rec.Body.String(), "not enabled")
	})

	t.Run("requires the read metrics permission", func(t *testing.T) {
		rec := call(&runtime.SecurityClaims{Permissions: []runtime.Permission{runtime.ReadAPI}}, workbookRequest("c1"))
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("rejects an unknown canvas", func(t *testing.T) {
		rec := call(reader, workbookRequest("nope"))
		require.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("rejects a malformed body", func(t *testing.T) {
		rec := call(reader, []byte(`{"canvas": `))
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("rejects a body with more rows than a request at the caps holds", func(t *testing.T) {
		// 4 MB of empty rows, which the decoder stops at before it holds any.
		rows := strings.TrimSuffix(strings.Repeat("[],", 1_250_001), ",")
		rec := call(reader, []byte(`{"canvas":"c1","dataSheets":[{"id":"d","rows":[`+rows+`]}]}`))
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), "the data sheets hold more than 1000000 cells")
	})

	t.Run("rejects a request that fails validation", func(t *testing.T) {
		rec := call(reader, []byte(`{"canvas": "c1"}`))
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), "at least one dashboard sheet")
	})

	t.Run("answers 499 once the client has gone away, and 503 once the deadline has passed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rec := serve(ctx, reader, bytes.NewReader(workbookRequest("c1")))
		require.Equal(t, statusClientClosedRequest, rec.Code, rec.Body.String())
		ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		rec = serve(ctx, reader, bytes.NewReader(workbookRequest("c1")))
		require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	})

	t.Run("gives the places and slots of failed exports back", func(t *testing.T) {
		for range maxConcurrentWorkbookExports + 1 {
			rec := call(reader, []byte(`{"canvas": "c1"}`))
			require.Equal(t, http.StatusBadRequest, rec.Code)
		}
		require.Zero(t, srv.workbookExports.admitted)
		require.True(t, srv.workbookExports.slots.TryAcquire(maxConcurrentWorkbookExports))
		srv.workbookExports.slots.Release(maxConcurrentWorkbookExports)
	})

	t.Run("admits one export of a user at a time, before reading its body", func(t *testing.T) {
		// The user's first export, and one without a user ID, are admitted and hold their places while their bodies arrive.
		user := &runtime.SecurityClaims{UserID: "u0", Permissions: []runtime.Permission{runtime.ReadMetrics}}
		var uploads []*io.PipeWriter
		var firsts []chan *httptest.ResponseRecorder
		for _, claims := range []*runtime.SecurityClaims{user, reader} {
			body, upload := io.Pipe()
			defer upload.Close()
			first := make(chan *httptest.ResponseRecorder, 1)
			go func() { first <- serve(context.Background(), claims, body) }()
			uploads = append(uploads, upload)
			firsts = append(firsts, first)
		}
		require.Eventually(t, func() bool {
			srv.workbookExports.mu.Lock()
			defer srv.workbookExports.mu.Unlock()
			return srv.workbookExports.admitted == 2
		}, 10*time.Second, 10*time.Millisecond)

		// The user's concurrent exports get 429 without their bodies being read.
		bodies := make([]*trackedBody, 3)
		recs := make([]*httptest.ResponseRecorder, len(bodies))
		var wg sync.WaitGroup
		for i := range bodies {
			bodies[i] = &trackedBody{Reader: bytes.NewReader(workbookRequest("c1"))}
			wg.Go(func() { recs[i] = serve(context.Background(), user, bodies[i]) })
		}
		wg.Wait()
		for i, rec := range recs {
			require.Equal(t, http.StatusTooManyRequests, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "a workbook export of yours is in progress")
			require.False(t, bodies[i].read.Load())
		}

		// Other users still export, and so do other callers without a user ID, which can't be told apart.
		// The first exports render once their bodies have arrived.
		other := &runtime.SecurityClaims{UserID: "u1", Permissions: []runtime.Permission{runtime.ReadMetrics}}
		for _, claims := range []*runtime.SecurityClaims{other, reader} {
			rec := call(claims, workbookRequest("c1"))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		}
		for i, upload := range uploads {
			_, err := upload.Write(workbookRequest("c1"))
			require.NoError(t, err)
			require.NoError(t, upload.Close())
			rec := <-firsts[i]
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		}
	})

	t.Run("answers 503 at once while too many exports are admitted", func(t *testing.T) {
		for i := range maxAdmittedWorkbookExports {
			require.NoError(t, srv.workbookExports.admit(fmt.Sprintf("u%d", i)))
			defer srv.workbookExports.leave(fmt.Sprintf("u%d", i))
		}
		start := time.Now()
		body := &trackedBody{Reader: bytes.NewReader(workbookRequest("c1"))}
		rec := serve(context.Background(), reader, body)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Contains(t, rec.Body.String(), "too many workbook exports are in progress")
		require.Equal(t, "5", rec.Header().Get("Retry-After"))
		require.Less(t, time.Since(start), workbookExportSlotWait)
		require.False(t, body.read.Load())
	})

	t.Run("answers 503 while every slot is busy, and exports once one is free", func(t *testing.T) {
		srv.workbookExports.slotWait = 100 * time.Millisecond
		defer func() { srv.workbookExports.slotWait = workbookExportSlotWait }()
		require.True(t, srv.workbookExports.slots.TryAcquire(maxConcurrentWorkbookExports))
		rec := call(reader, workbookRequest("c1"))
		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.Contains(t, rec.Body.String(), "too many workbook exports are in progress")
		require.Equal(t, "5", rec.Header().Get("Retry-After"))
		srv.workbookExports.slots.Release(maxConcurrentWorkbookExports)
		rec = call(reader, workbookRequest("c1"))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	})

	t.Run("answers 408 and gives the place back once an upload stalls or takes too long, but not while it keeps arriving or once it has", func(t *testing.T) {
		srv.workbookExports.uploadIdleTimeout = 300 * time.Millisecond
		srv.workbookExports.uploadTimeout = 2500 * time.Millisecond
		defer func() {
			srv.workbookExports.uploadIdleTimeout = workbookUploadIdleTimeout
			srv.workbookExports.uploadTimeout = workbookUploadTimeout
		}()
		// The deadline is set through the middlewares the route is served with, so it needs a real server.
		handler, err := srv.HTTPHandler(context.Background(), nil, false)
		require.NoError(t, err)
		ts := httptest.NewUnstartedServer(handler)
		ts.Config.Protocols = new(http.Protocols)
		ts.Config.Protocols.SetHTTP1(true)
		ts.Config.Protocols.SetUnencryptedHTTP2(true)
		ts.Start()
		defer ts.Close()
		url := fmt.Sprintf("%s/v1/instances/%s/exports/workbook", ts.URL, instanceID)

		for _, http2 := range []bool{false, true} {
			protocols := new(http.Protocols)
			protocols.SetHTTP1(!http2)
			protocols.SetUnencryptedHTTP2(http2)
			client := &http.Client{Transport: &http.Transport{Protocols: protocols}}

			// The upload stalls after its first bytes.
			// It ends after 10 s in case the deadline doesn't, so the export gets a 400 instead.
			body, upload := io.Pipe()
			go func() { _, _ = upload.Write([]byte(`{"canvas": "c1"`)) }()
			time.AfterFunc(10*time.Second, func() { upload.Close() })
			res, err := client.Post(url, "application/json", body)
			require.NoError(t, err)
			msg, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			res.Body.Close()
			upload.Close()
			require.Equal(t, http.StatusRequestTimeout, res.StatusCode, string(msg))
			require.Contains(t, string(msg), "the upload stalled for longer than 300ms")
			require.Zero(t, srv.workbookExports.admitted)

			// An upload that keeps arriving, a byte every 60 ms, but for longer than the total deadline gets 408 too.
			// It ends after 10 s in case the deadline doesn't, so the export gets a 400 instead.
			trickle, trickleUpload := io.Pipe()
			time.AfterFunc(10*time.Second, func() { trickleUpload.Close() })
			go func() {
				if _, err := trickleUpload.Write([]byte(`{"canvas": "c1"`)); err != nil {
					return
				}
				for {
					time.Sleep(60 * time.Millisecond)
					if _, err := trickleUpload.Write([]byte(" ")); err != nil {
						return
					}
				}
			}()
			start := time.Now()
			res, err = client.Post(url, "application/json", trickle)
			require.NoError(t, err)
			msg, err = io.ReadAll(res.Body)
			require.NoError(t, err)
			res.Body.Close()
			trickleUpload.Close()
			require.Equal(t, http.StatusRequestTimeout, res.StatusCode, string(msg))
			require.Contains(t, string(msg), "the upload took longer than 2.5s")
			require.GreaterOrEqual(t, time.Since(start), srv.workbookExports.uploadTimeout)
			require.Zero(t, srv.workbookExports.admitted)

			// An upload that takes longer than the deadline but keeps arriving renders: 20 parts, 60 ms apart.
			slow, slowUpload := io.Pipe()
			data := workbookRequest("c1")
			go func() {
				defer slowUpload.Close()
				for chunk := range slices.Chunk(data, len(data)/20+1) {
					time.Sleep(60 * time.Millisecond)
					if _, err := slowUpload.Write(chunk); err != nil {
						return
					}
				}
			}()
			start = time.Now()
			res, err = client.Post(url, "application/json", slow)
			require.NoError(t, err)
			msg, err = io.ReadAll(res.Body)
			require.NoError(t, err)
			res.Body.Close()
			require.Equal(t, http.StatusOK, res.StatusCode, string(msg))
			require.Greater(t, time.Since(start), 3*srv.workbookExports.uploadIdleTimeout)

			// An export that waits for a slot past the upload's deadline still renders.
			require.True(t, srv.workbookExports.slots.TryAcquire(maxConcurrentWorkbookExports))
			time.AfterFunc(time.Second, func() { srv.workbookExports.slots.Release(maxConcurrentWorkbookExports) })
			res, err = client.Post(url, "application/json", bytes.NewReader(workbookRequest("c1")))
			require.NoError(t, err)
			msg, err = io.ReadAll(res.Body)
			require.NoError(t, err)
			res.Body.Close()
			require.Equal(t, http.StatusOK, res.StatusCode, string(msg))
			require.Equal(t, http2, res.ProtoMajor == 2)
		}
	})
}

// trackedBody is a request body that records whether the handler read it.
type trackedBody struct {
	io.Reader
	read atomic.Bool
}

func (b *trackedBody) Read(p []byte) (int, error) {
	b.read.Store(true)
	return b.Reader.Read(p)
}
