package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/queries"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// maxDownloadTokenSize is the maximum allowed size for a download token.
// This is necessary to prevent large URLs in GET requests, which cause obtuse browser or load balancer errors.
// It appears 8 KB is a safe HTTP header limit, so setting this to 7.5 KB to leave room for other header components.
const maxDownloadTokenSize int = 7.5 * 1024 // 7.5 KB

func (s *Server) Export(ctx context.Context, req *runtimev1.ExportRequest) (*runtimev1.ExportResponse, error) {
	if !auth.GetClaims(ctx, req.InstanceId).Can(runtime.ReadMetrics) {
		return nil, ErrForbidden
	}

	tkn, err := s.generateDownloadToken(req, auth.GetClaims(ctx, req.InstanceId))
	if err != nil {
		return nil, err
	}

	out := fmt.Sprintf("/v1/download?token=%s", tkn)

	return &runtimev1.ExportResponse{
		DownloadUrlPath: out,
	}, nil
}

func (s *Server) ExportReport(ctx context.Context, req *runtimev1.ExportReportRequest) (*runtimev1.ExportReportResponse, error) {
	// The report's security policy is evaluated with the user attributes, which don't depend on the instance,
	// so the caller's permissions for the instance must be checked first.
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.ReadMetrics) {
		return nil, ErrForbidden
	}

	c, err := s.runtime.Controller(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}

	res, err := c.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindReport, Name: req.Report}, false)
	if err != nil {
		return nil, err
	}

	r, access, err := s.runtime.ApplySecurityPolicy(ctx, req.InstanceId, claims, res)
	if err != nil {
		return nil, mapGRPCErrorWithFallback(err, codes.InvalidArgument)
	}
	if !access {
		return nil, ErrForbidden
	}

	if r.GetReport() == nil {
		return nil, status.Errorf(codes.InvalidArgument, "resource is not a report")
	}

	rep := r.GetReport()
	t := req.ExecutionTime.AsTime()

	// Get legacy query info back from resolver because currently resolvers does not all options like include headers and also not all resolvers support exports so until then. TODO change UI to support resolver props to open report like alerts
	var queryName string
	var queryArgsJSON string
	var ok bool
	if rep.Spec.Resolver != "legacy_metrics" {
		return nil, status.Errorf(codes.InvalidArgument, "unsupported report resolver: %s", rep.Spec.Resolver)
	}
	props := rep.Spec.ResolverProperties.AsMap()
	if props["query_name"] == nil || props["query_args_json"] == nil {
		return nil, status.Errorf(codes.InvalidArgument, "missing query_name or query_args_json in resolver properties")
	}
	if queryName, ok = props["query_name"].(string); !ok {
		return nil, status.Errorf(codes.InvalidArgument, "query_name must be a string")
	}
	if queryArgsJSON, ok = props["query_args_json"].(string); !ok {
		return nil, status.Errorf(codes.InvalidArgument, "query_args_json must be a string")
	}

	qry, err := queries.ProtoFromJSON(queryName, queryArgsJSON, &t)
	if err != nil {
		return nil, fmt.Errorf("failed to build export request: %w", err)
	}

	// Parse contextual information from the report annotations.
	var originDashboard *runtimev1.ResourceName
	var originURL string
	if rep.Spec.Annotations != nil {
		if explore, ok := rep.Spec.Annotations["explore"]; ok && explore != "" {
			originDashboard = &runtimev1.ResourceName{Kind: runtime.ResourceKindExplore, Name: explore}
		}
		if canvas, ok := rep.Spec.Annotations["canvas"]; ok && canvas != "" {
			originDashboard = &runtimev1.ResourceName{Kind: runtime.ResourceKindCanvas, Name: canvas}
		}
		if openPath, ok := rep.Spec.Annotations["web_open_path"]; ok && openPath != "" {
			var err error
			originURL, err = url.JoinPath(req.OriginBaseUrl, openPath)
			if err != nil {
				s.logger.Error("ExportReport: failed to join origin URL path", zap.Error(err), zap.String("open_path", openPath), zap.String("origin_base_url", req.OriginBaseUrl), zap.String("report", req.Report), observability.ZapCtx(ctx))
			}
		}
	}

	// Reports delivered in "creator mode" are accessed using claims that contain AdditionalRules that grant transitive access to the report.
	// The transitive rule resolves into a RowFilter rule for the underlying metrics view that contains the filters in the query above.
	// This means that the filters will be applied twice, which can impact the accuracy of subquery filters.
	// On the frontend, this is handled by not adding the report's filters to the dashboard when it's opened.
	// On the backend however, since we know the download token is scoped to a specific query, it is easier to just create a download token that doesn't have the transitive access rule.
	// This ensures the report's filters don't get applied twice in the query.
	// All other rules are kept, so restrictions such as the row filters and field access rules of a magic auth token still apply to the export.
	downloadClaims := &runtime.SecurityClaims{
		UserID:          claims.UserID,
		UserAttributes:  claims.UserAttributes,
		Permissions:     claims.Permissions,
		AdditionalRules: nil, // Will be populated below
		SkipChecks:      claims.SkipChecks,
	}
	for _, r := range claims.AdditionalRules {
		ta := r.GetTransitiveAccess()
		if ta != nil && ta.GetResource().GetKind() == runtime.ResourceKindReport && strings.EqualFold(ta.GetResource().GetName(), req.Report) {
			continue
		}
		downloadClaims.AdditionalRules = append(downloadClaims.AdditionalRules, r)
	}

	// Note - We are passing caller's user attributes to generateDownloadToken which may not always be the creator's attributes in case of external user's magic token. This is different from the alerts use case.
	tkn, err := s.generateDownloadToken(&runtimev1.ExportRequest{
		InstanceId:      req.InstanceId,
		Limit:           int64(rep.Spec.ExportLimit),
		Format:          rep.Spec.ExportFormat,
		Query:           qry,
		IncludeHeader:   rep.Spec.ExportIncludeHeader,
		OriginDashboard: originDashboard,
		OriginUrl:       originURL,
		ExecutionTime:   valOrNullTime(t),
	}, downloadClaims)
	if err != nil {
		return nil, err
	}

	out := fmt.Sprintf("/v1/download?token=%s", tkn)

	return &runtimev1.ExportReportResponse{
		DownloadUrlPath: out,
	}, nil
}

func (s *Server) downloadHandler(w http.ResponseWriter, req *http.Request) {
	// fail writes the error and records it on the request's span and in the logs;
	// the response body is otherwise the only record of why a download failed.
	fail := func(msg string, code int) {
		trace.SpanFromContext(req.Context()).SetAttributes(attribute.String("err", msg))
		s.logger.Warn("download failed", zap.Int("http.status", code), zap.String("err", msg), observability.ZapCtx(req.Context()))
		http.Error(w, msg, code)
	}

	rawTkn := req.URL.Query().Get("token")
	request, claims, err := s.parseDownloadToken(rawTkn)
	if err != nil {
		fail(fmt.Sprintf("failed to parse download token: %s", err.Error()), http.StatusBadRequest)
		return
	}

	// Download tokens are only issued to callers with ReadMetrics (see Export and ExportReport).
	// Checking it again rejects tokens issued before those checks were complete.
	if !claims.Can(runtime.ReadMetrics) {
		fail("action not allowed", http.StatusUnauthorized)
		return
	}

	var execTime *time.Time
	if request.ExecutionTime != nil && request.ExecutionTime.IsValid() {
		t := request.ExecutionTime.AsTime()
		execTime = &t
	}

	q, err := queries.ProtoToExportQuery(request.Query, claims, request.Limit, execTime)
	if err != nil {
		if errors.Is(err, queries.ErrForbidden) {
			fail("action not allowed", http.StatusUnauthorized)
			return
		}
		fail(err.Error(), http.StatusBadRequest)
		return
	}

	// Exports execute the query directly via q.Export (bypassing runtime.Query/Resolve), so emit the billable query
	// metric here. The request source ("ui") is already set on the context by ActivityHTTPMiddleware on the /v1/download route.
	queryAttrs := append(s.runtime.GetInstanceAttributes(req.Context(), request.InstanceId), attribute.String("source", string(runtime.RequestSourceFromContext(req.Context()))))
	s.activity.RecordMetric(req.Context(), "query", 1, queryAttrs...)

	err = q.Export(req.Context(), s.runtime, request.InstanceId, w, &runtime.ExportOptions{
		Format: request.Format,
		PreWriteHook: func(filename string) error {
			var contentType, extension string
			switch request.Format {
			case runtimev1.ExportFormat_EXPORT_FORMAT_CSV:
				contentType, extension = "text/csv", "csv"
			case runtimev1.ExportFormat_EXPORT_FORMAT_XLSX:
				contentType, extension = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "xlsx"
			case runtimev1.ExportFormat_EXPORT_FORMAT_PARQUET:
				contentType, extension = "application/octet-stream", "parquet"
			default:
				return fmt.Errorf("unsupported format %q", request.Format.String())
			}
			filename = fmt.Sprintf("%s_%s.%s", filename, time.Now().Format("20060102150405"), extension)

			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Type", contentType)
			// FormatMediaType puts a non-ASCII name in an encoded filename* parameter:
			// fetch reads raw header bytes as Latin-1, so a UTF-8 name would arrive garbled.
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
			return nil
		},
		IncludeHeader:   request.IncludeHeader,
		OriginDashboard: request.OriginDashboard,
		OriginURL:       request.OriginUrl,
	})
	if err != nil {
		if errors.Is(err, queries.ErrForbidden) {
			fail("action not allowed", http.StatusUnauthorized)
			return
		}
		fail(err.Error(), http.StatusInternalServerError)
		return
	}
}

// downloadTokenTTL determines how long a download token is valid.
const downloadTokenTTL = 1 * time.Hour

// downloadToken is the non-encrypted representation of a download token.
type downloadToken struct {
	Request   []byte    `json:"req"`
	Claims    string    `json:"claims"`
	ExpiresOn time.Time `json:"exp"`
}

// register downloadToken for gob encoding
func init() {
	gob.Register(downloadToken{})
}

// generateDownloadToken generates and encrypts a download token for the given request and attributes.
// NOTE: The error it returns is a gRPC status.Error, so should be propagated as-is in gRPC handlers.
func (s *Server) generateDownloadToken(req *runtimev1.ExportRequest, claims *runtime.SecurityClaims) (string, error) {
	r, err := proto.Marshal(req)
	if err != nil {
		return "", status.Errorf(codes.Internal, "failed to marshal download token: %s", err.Error())
	}

	r, err = gzipCompress(r)
	if err != nil {
		return "", status.Errorf(codes.Internal, "failed to compress download token: %s", err.Error())
	}

	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", status.Errorf(codes.Internal, "failed to marshal claims: %s", err.Error())
	}

	tkn := downloadToken{
		Request:   r,
		Claims:    string(claimsJSON),
		ExpiresOn: time.Now().Add(downloadTokenTTL),
	}

	res, err := s.codec.Encode(tkn)
	if err != nil {
		return "", status.Errorf(codes.Internal, "failed to encode download token: %s", err.Error())
	}

	if len(res) > maxDownloadTokenSize {
		return "", status.Errorf(codes.InvalidArgument, "download token size %d exceeds maximum allowed size of %d bytes (hint: this may be due to too many filter values)", len(res), maxDownloadTokenSize)
	}

	return res, nil
}

// parseDownloadToken decrypts and parses a download token and returns the request and attributes.
func (s *Server) parseDownloadToken(tknStr string) (*runtimev1.ExportRequest, *runtime.SecurityClaims, error) {
	tkn := downloadToken{}
	err := s.codec.Decode(tknStr, &tkn)
	if err != nil {
		return nil, nil, err
	}

	if tkn.ExpiresOn.Before(time.Now()) {
		return nil, nil, fmt.Errorf("download token expired")
	}

	claims := &runtime.SecurityClaims{}
	err = json.Unmarshal([]byte(tkn.Claims), claims)
	if err != nil {
		return nil, nil, err
	}

	r, err := gzipDecompress(tkn.Request)
	if err != nil {
		return nil, nil, err
	}

	req := &runtimev1.ExportRequest{}
	err = proto.Unmarshal(r, req)
	if err != nil {
		return nil, nil, err
	}

	return req, claims, nil
}

// gzipCompress compress the input bytes using gzip.
func gzipCompress(v []byte) ([]byte, error) {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, err := w.Write(v)
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	err = w.Close()
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// gzipDecompress decompresses the input bytes using gzip.
func gzipDecompress(v []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(v))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}
