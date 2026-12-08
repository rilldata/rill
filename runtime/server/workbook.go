package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/httputil"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/workbook"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/sync/semaphore"
)

const (
	// maxWorkbookRequestBytes caps the body of a workbook export: the data sheets and PNG snapshots of a large canvas.
	maxWorkbookRequestBytes = 64 << 20
	// maxConcurrentWorkbookExports caps the exports the runtime decodes and renders at once; others wait for a slot.
	maxConcurrentWorkbookExports = 2
	// maxAdmittedWorkbookExports caps the exports admitted at once, reading their bodies, waiting for a slot or rendering,
	// so the bodies the runtime holds are bounded too.
	maxAdmittedWorkbookExports = 4
	// workbookExportSlotWait is how long an export waits for a slot before the handler answers 503,
	// so a busy runtime answers quickly rather than once a proxy in front of it gives up.
	workbookExportSlotWait = 5 * time.Second
	// workbookUploadIdleTimeout bounds how long an export's body may stop arriving, so an upload that stalls gives its place back.
	// It's renewed as the body arrives, so a slow upload of a large body isn't cut off.
	workbookUploadIdleTimeout = time.Minute
	// workbookUploadTimeout bounds how long an export's body may take to arrive in all, so an upload that trickles in gives its place back too.
	// A body at the size limit takes about 9 minutes at 1 Mbps.
	workbookUploadTimeout = 10 * time.Minute
	// workbookExportTimeout bounds an export once its body is read: the wait for a slot, decoding and rendering.
	workbookExportTimeout = 2 * time.Minute
	// statusClientClosedRequest is the status of an export whose client went away (nginx's 499),
	// which the gRPC gateway answers for a cancelled call too.
	statusClientClosedRequest = 499
)

// errTooManyWorkbookExports turns an export away while the runtime is busy with others.
// The handler answers it with 503 and a Retry-After header.
var errTooManyWorkbookExports = errors.New("too many workbook exports are in progress, try again shortly")

// exportWorkbookHandler renders a canvas dashboard as an Excel workbook.
// The body is a protojson-encoded CanvasWorkbookExportRequest (see proto/rill/runtime/v1/workbook.proto)
// that the browser builds from the data it already displays, so the handler only formats it;
// it requires the caller to be able to open the canvas, which keeps the endpoint from serving as a generic formatter.
// The export is behind the canvas_excel_export feature flag, which the handler checks for the caller like the UI does.
func (s *Server) exportWorkbookHandler(w http.ResponseWriter, req *http.Request) error {
	ctx := req.Context()
	instanceID := req.PathValue("instance_id")
	observability.AddRequestAttributes(ctx, attribute.String("args.instance_id", instanceID))
	s.addInstanceRequestAttributes(ctx, instanceID)

	claims := auth.GetClaims(ctx, instanceID)
	if !claims.Can(runtime.ReadMetrics) {
		return httputil.Errorf(http.StatusUnauthorized, "action not allowed")
	}

	flags, err := s.runtime.FeatureFlags(ctx, instanceID, claims)
	if err != nil {
		return workbookExportError(http.StatusInternalServerError, err)
	}
	if !flags["canvas_excel_export"] {
		return httputil.Errorf(http.StatusForbidden, "exporting canvases as Excel workbooks is not enabled")
	}

	wb, buf, err := s.renderWorkbook(ctx, instanceID, claims, http.NewResponseController(w), http.MaxBytesReader(w, req.Body, maxWorkbookRequestBytes))
	if err != nil {
		if errors.Is(err, errTooManyWorkbookExports) {
			// A slot is likely to come free within the time an export waits for one.
			w.Header().Set("Retry-After", strconv.Itoa(int(workbookExportSlotWait/time.Second)))
		}
		return err
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.xlsx\"", workbookFilename(wb)))
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	_, err = w.Write(buf.Bytes())
	return err
}

// renderWorkbook admits a workbook export, reads its body and waits for a slot,
// then decodes the body, checks that the claims can open its canvas, and renders it.
// It renders into memory, so a failure returns an error status instead of a truncated file.
// The export is admitted before its body is read, so a user makes the runtime hold one body at a time;
// it takes a slot once the body is read, so a slow upload holds its place but no slot;
// and it gives both back before the file is sent, so a slow download holds neither.
// The body is read under rc's read deadline, so an upload that stalls or takes too long in all gives its place back too.
func (s *Server) renderWorkbook(ctx context.Context, instanceID string, claims *runtime.SecurityClaims, rc *http.ResponseController, body io.Reader) (*runtimev1.CanvasWorkbookExportRequest, *bytes.Buffer, error) {
	if err := s.workbookExports.admit(claims.UserID); err != nil {
		return nil, nil, err
	}
	defer s.workbookExports.leave(claims.UserID)

	// The server sets no read timeout, and the request's context lasts until the client goes away.
	// net/http lifts the deadline once the body has been read, so it doesn't bound the rest of the export.
	upload := &uploadDeadlineReader{body: body, rc: rc, idle: s.workbookExports.uploadIdleTimeout, end: time.Now().Add(s.workbookExports.uploadTimeout)}
	data, err := io.ReadAll(upload)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, nil, httputil.Errorf(http.StatusRequestEntityTooLarge, "the export is larger than the limit of %d bytes", maxWorkbookRequestBytes)
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			if !time.Now().Before(upload.end) {
				return nil, nil, httputil.Errorf(http.StatusRequestTimeout, "the upload took longer than %s", s.workbookExports.uploadTimeout)
			}
			return nil, nil, httputil.Errorf(http.StatusRequestTimeout, "the upload stalled for longer than %s", s.workbookExports.uploadIdleTimeout)
		}
		return nil, nil, httputil.Errorf(http.StatusBadRequest, "failed to read request: %s", err)
	}

	// The request's context ends when the client goes away; the deadline bounds the rest.
	ctx, cancel := context.WithTimeout(ctx, workbookExportTimeout)
	defer cancel()
	if err := s.workbookExports.acquire(ctx); err != nil {
		return nil, nil, err
	}
	// Deferred, so an export that panics (and is recovered by the logging middleware) gives its slot back too.
	defer s.workbookExports.slots.Release(1)

	wb, err := workbook.Unmarshal(data)
	if err != nil {
		return nil, nil, httputil.Error(http.StatusBadRequest, err)
	}
	if wb.Canvas == "" {
		return nil, nil, httputil.Errorf(http.StatusBadRequest, "canvas is required")
	}

	_, err = s.runtime.ResolveCanvas(ctx, instanceID, wb.Canvas, claims, &runtime.ResolveCanvasOptions{})
	if err != nil {
		if errors.Is(err, runtime.ErrForbidden) {
			return nil, nil, httputil.Errorf(http.StatusForbidden, "action not allowed")
		}
		if errors.Is(err, drivers.ErrResourceNotFound) {
			return nil, nil, httputil.Errorf(http.StatusNotFound, "canvas %q not found", wb.Canvas)
		}
		return nil, nil, workbookExportError(http.StatusInternalServerError, err)
	}

	buf := &bytes.Buffer{}
	if err := workbook.Write(ctx, buf, wb); err != nil {
		if workbook.IsValidationError(err) {
			return nil, nil, httputil.Error(http.StatusBadRequest, err)
		}
		return nil, nil, workbookExportError(http.StatusInternalServerError, err)
	}
	return wb, buf, nil
}

// workbookExportLimiter admits workbook exports and hands out the slots they are decoded and rendered in.
// A user has one export admitted at a time, so one user can't hold every place,
// and at most maxAdmittedWorkbookExports are admitted, so the runtime holds few bodies at once.
type workbookExportLimiter struct {
	slots *semaphore.Weighted
	// How long an export waits for a slot (workbookExportSlotWait, shorter in tests).
	slotWait time.Duration
	// How long an export's body may stop arriving, and take in all (workbookUploadIdleTimeout and workbookUploadTimeout, shorter in tests).
	uploadIdleTimeout, uploadTimeout time.Duration

	mu sync.Mutex
	// The exports admitted, and the users they're of.
	admitted int
	users    map[string]bool
}

func newWorkbookExportLimiter() *workbookExportLimiter {
	return &workbookExportLimiter{
		slots:             semaphore.NewWeighted(maxConcurrentWorkbookExports),
		slotWait:          workbookExportSlotWait,
		uploadIdleTimeout: workbookUploadIdleTimeout,
		uploadTimeout:     workbookUploadTimeout,
		users:             make(map[string]bool),
	}
}

// admit admits an export of the user with userID. It answers 429 at once if the user has an export admitted,
// and 503 if maxAdmittedWorkbookExports are. An admitted export calls leave once it's rendered.
// Callers without a user ID, such as embeds without an external user ID, can't be told apart,
// so only maxAdmittedWorkbookExports bounds their exports.
func (l *workbookExportLimiter) admit(userID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if userID != "" && l.users[userID] {
		return httputil.Errorf(http.StatusTooManyRequests, "a workbook export of yours is in progress, try again once it's done")
	}
	if l.admitted >= maxAdmittedWorkbookExports {
		return httputil.Error(http.StatusServiceUnavailable, errTooManyWorkbookExports)
	}
	l.admitted++
	if userID != "" {
		l.users[userID] = true
	}
	return nil
}

func (l *workbookExportLimiter) leave(userID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.admitted--
	delete(l.users, userID)
}

// acquire waits up to slotWait for a slot, and answers 503 if none comes free. The caller releases the slot when it's done.
func (l *workbookExportLimiter) acquire(ctx context.Context) error {
	waitCtx, cancel := context.WithTimeout(ctx, l.slotWait)
	defer cancel()
	if err := l.slots.Acquire(waitCtx, 1); err != nil {
		if ctx.Err() != nil {
			return workbookExportError(http.StatusServiceUnavailable, ctx.Err())
		}
		return httputil.Error(http.StatusServiceUnavailable, errTooManyWorkbookExports)
	}
	return nil
}

// workbookExportError returns err with status, unless the export's context caused it:
// then the status is 499 once the client has gone away, and 503 once the export's deadline has passed,
// so neither shows up as a server error.
func workbookExportError(status int, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return httputil.Error(statusClientClosedRequest, err)
	case errors.Is(err, context.DeadlineExceeded):
		return httputil.Errorf(http.StatusServiceUnavailable, "the export took longer than %s. Try exporting fewer tabs at a time", workbookExportTimeout)
	default:
		return httputil.Error(status, err)
	}
}

// uploadDeadlineReader reads a request's body under a read deadline that it renews before each read, up to end,
// so a body that stops arriving for idle, or is still arriving at end, fails with os.ErrDeadlineExceeded.
type uploadDeadlineReader struct {
	body io.Reader
	rc   *http.ResponseController
	idle time.Duration
	end  time.Time
}

func (r *uploadDeadlineReader) Read(p []byte) (int, error) {
	deadline := time.Now().Add(r.idle)
	if deadline.After(r.end) {
		deadline = r.end
	}
	// A writer that can't set it (such as a test's recorder) reads the body without one.
	_ = r.rc.SetReadDeadline(deadline)
	return r.body.Read(p)
}

// workbookFilename derives a header-safe file name from the workbook title (or the canvas name) plus a timestamp,
// like the query export downloads.
func workbookFilename(wb *runtimev1.CanvasWorkbookExportRequest) string {
	name := strings.TrimSpace(wb.Meta.GetTitle())
	if name == "" {
		name = wb.Canvas
	}
	name = strings.Map(func(r rune) rune {
		if r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return r
		}
		return '_'
	}, name)
	return name + "_" + time.Now().Format("20060102150405")
}
