package server

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/pkg/ossie"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Metadata keys that `rill semantic import ossie` sets on the metrics views it generates.
const (
	// ossieSourceMetadataKey is the path of the Ossie document a metrics view was generated from, relative to the project root.
	ossieSourceMetadataKey = "ossie_source"
	// ossieModelMetadataKey is the name of the model in that document, which selects it when the document has several.
	ossieModelMetadataKey = "ossie_model"
	// ossieDatasetMetadataKey is the name of the dataset in that model.
	ossieDatasetMetadataKey = "ossie_dataset"
)

// ExportMetricsViewsOssie implements runtimev1.RuntimeServiceServer.
func (s *Server) ExportMetricsViewsOssie(ctx context.Context, req *runtimev1.ExportMetricsViewsOssieRequest) (*runtimev1.ExportMetricsViewsOssieResponse, error) {
	s.addInstanceRequestAttributes(ctx, req.InstanceId)
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", req.InstanceId),
		attribute.StringSlice("args.metrics_views", req.MetricsViews),
		attribute.String("args.ossie_version", req.OssieVersion),
		attribute.String("args.format", req.Format.String()),
		attribute.Bool("args.strict", req.Strict),
	)

	// Exports contain the same expressions as the resources, so they need the same permission as reading them.
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.ReadObjects) {
		return nil, ErrForbidden
	}

	switch req.OssieVersion {
	case "", ossie.SpecVersion, ossie.Version011:
	default:
		return nil, status.Errorf(codes.InvalidArgument, "unsupported Ossie version %q: supported versions are %q and %q", req.OssieVersion, ossie.SpecVersion, ossie.Version011)
	}
	format := ossie.FormatYAML
	switch req.Format {
	case runtimev1.ExportMetricsViewsOssieRequest_FORMAT_UNSPECIFIED, runtimev1.ExportMetricsViewsOssieRequest_FORMAT_YAML:
	case runtimev1.ExportMetricsViewsOssieRequest_FORMAT_JSON:
		format = ossie.FormatJSON
	default:
		return nil, status.Errorf(codes.InvalidArgument, "unsupported format %v", req.Format)
	}

	inst, err := s.runtime.Instance(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	ctrl, err := s.runtime.Controller(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}

	// Named metrics views are exported in the requested order; all metrics views in order of name.
	named := len(req.MetricsViews) > 0
	var resources []*runtimev1.Resource
	if named {
		seen := make(map[string]bool)
		for _, name := range req.MetricsViews {
			if seen[strings.ToLower(name)] {
				continue
			}
			seen[strings.ToLower(name)] = true
			r, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: name}, false)
			if err != nil {
				if errors.Is(err, drivers.ErrResourceNotFound) {
					return nil, status.Errorf(codes.NotFound, "metrics view %q not found", name)
				}
				return nil, err
			}
			resources = append(resources, r)
		}
	} else {
		resources, err = ctrl.List(ctx, runtime.ResourceKindMetricsView, "", false)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(resources, func(a, b *runtimev1.Resource) int {
			return strings.Compare(a.Meta.Name.Name, b.Meta.Name.Name)
		})
	}

	var views []*ossie.MetricsViewExport
	var issues []ossie.Issue
	for _, r := range resources {
		name := r.Meta.Name.Name
		r, access, err := s.runtime.ApplySecurityPolicy(ctx, req.InstanceId, claims, r)
		if err != nil {
			return nil, mapGRPCErrorWithFallback(err, codes.InvalidArgument)
		}
		if !access {
			// Like ListResources, an export of all metrics views leaves out the ones the caller cannot access.
			if named {
				return nil, ErrForbidden
			}
			continue
		}

		spec := r.GetMetricsView().State.ValidSpec
		if spec == nil {
			if named {
				return nil, status.Errorf(codes.FailedPrecondition, "metrics view %q has errors, so it cannot be exported", name)
			}
			issues = append(issues, ossie.Issue{Code: ossie.CodeMetricsViewInvalid, Severity: ossie.SeverityWarning, Path: ossie.DatasetPath(name), Action: ossie.ActionLost, Message: "the metrics view has errors, so it is not exported"})
			continue
		}

		v, err := s.ossieMetricsView(ctx, inst, claims, r, spec, &issues)
		if err != nil {
			// A metrics view whose table cannot be looked up, such as one dropped since it was reconciled, is left out like one with errors.
			if named || ctx.Err() != nil {
				return nil, err
			}
			issues = append(issues, ossie.Issue{Code: ossie.CodeMetricsViewInvalid, Severity: ossie.SeverityWarning, Path: ossie.DatasetPath(name), Action: ossie.ActionLost, Message: fmt.Sprintf("the metrics view is not exported: %v", err)})
			continue
		}
		views = append(views, v)
	}
	if len(views) == 0 {
		return nil, status.Error(codes.FailedPrecondition, "there are no valid metrics views to export")
	}

	// A model of one named metrics view takes its name;
	// a model of all metrics views takes the project's, so its name doesn't change as metrics views are added.
	modelName := req.ModelName
	if modelName == "" && named && len(resources) == 1 {
		modelName = resources[0].Meta.Name.Name
	}
	if modelName == "" {
		modelName = strings.Trim(nonIdentCharsRegex.ReplaceAllString(strings.ToLower(inst.ProjectDisplayName), "_"), "_")
	}
	if modelName == "" {
		modelName = "rill"
	}

	data, issues, err := ossie.ExportMetricsViews(views, ossie.ExportOptions{
		ModelName:    modelName,
		WriteOptions: ossie.WriteOptions{Version: req.OssieVersion, Format: format},
		Strict:       req.Strict,
		Issues:       issues,
	})
	if err != nil {
		return nil, err
	}

	res := &runtimev1.ExportMetricsViewsOssieResponse{Document: string(data)}
	for _, is := range issues {
		res.Issues = append(res.Issues, &runtimev1.ExportMetricsViewsOssieResponse_Issue{
			Code:     string(is.Code),
			Severity: ossieSeverities[is.Severity],
			Path:     is.Path,
			Action:   ossieActions[is.Action],
			Message:  is.Message,
		})
	}
	return res, nil
}

// ossieMetricsView gathers what exporting a metrics view needs besides its spec: its engine's dialect, its table's columns and its source document.
func (s *Server) ossieMetricsView(ctx context.Context, inst *drivers.Instance, claims *runtime.SecurityClaims, r *runtimev1.Resource, spec *runtimev1.MetricsViewSpec, issues *[]ossie.Issue) (*ossie.MetricsViewExport, error) {
	name := r.Meta.Name.Name
	olap, release, err := s.runtime.OLAP(ctx, inst.ID, spec.Connector)
	if err != nil {
		return nil, err
	}
	defer release()

	tbl, err := olap.InformationSchema().Lookup(ctx, spec.Database, spec.DatabaseSchema, spec.Table)
	if err != nil {
		return nil, fmt.Errorf("failed to look up the table of metrics view %q: %w", name, err)
	}
	var columns []string
	if tbl.Schema != nil {
		for _, f := range tbl.Schema.Fields {
			columns = append(columns, f.Name)
		}
	}

	v := &ossie.MetricsViewExport{
		Name:             name,
		Spec:             spec,
		Dialect:          strings.ToUpper(olap.Dialect().String()),
		DefaultConnector: inst.ResolveOLAPConnector(),
		Columns:          columns,
	}

	// Foreign extensions come from the source document in the repo, which needs permission to read the repo.
	src := r.Meta.Metadata[ossieSourceMetadataKey]
	if src == "" || !claims.Can(runtime.ReadRepo) {
		return v, nil
	}
	dataset := r.Meta.Metadata[ossieDatasetMetadataKey]
	if dataset == "" {
		dataset = name
	}
	model, err := s.readOssieSource(ctx, inst.ID, src, r.Meta.Metadata[ossieModelMetadataKey])
	if err != nil {
		*issues = append(*issues, ossie.Issue{Code: ossie.CodeDocumentUnreadable, Severity: ossie.SeverityWarning, Path: ossie.DatasetPath(name), Action: ossie.ActionLost, Message: fmt.Sprintf("the metrics view was imported from %q, which cannot be read, so its foreign extensions are not exported again: %v", src, err)})
		return v, nil
	}
	v.Source = &ossie.ExportSource{Model: model, Dataset: dataset}
	return v, nil
}

// readOssieSource reads a model of the Ossie document at a path in the project.
// The model name selects the model in a document that has several; it may be empty for a document with one.
func (s *Server) readOssieSource(ctx context.Context, instanceID, p, model string) (*ossie.Model, error) {
	p = path.Clean("/" + p)
	repo, release, err := s.runtime.Repo(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	defer release()
	data, err := repo.Get(ctx, p)
	if err != nil {
		return nil, err
	}
	doc := ossie.Parse([]byte(data), &ossie.ParseOptions{Model: model})
	if doc.Model == nil {
		var msgs []string
		for _, is := range doc.Issues {
			msgs = append(msgs, is.Message)
		}
		return nil, errors.New(strings.Join(msgs, "; "))
	}
	return doc.Model, nil
}

// ossieSeverities and ossieActions map the severities and actions of issues to their API enums.
var (
	ossieSeverities = map[ossie.Severity]runtimev1.ExportMetricsViewsOssieResponse_Issue_Severity{
		ossie.SeverityInfo:    runtimev1.ExportMetricsViewsOssieResponse_Issue_SEVERITY_INFO,
		ossie.SeverityWarning: runtimev1.ExportMetricsViewsOssieResponse_Issue_SEVERITY_WARNING,
		ossie.SeverityError:   runtimev1.ExportMetricsViewsOssieResponse_Issue_SEVERITY_ERROR,
	}
	ossieActions = map[ossie.Action]runtimev1.ExportMetricsViewsOssieResponse_Issue_Action{
		ossie.ActionKept:         runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_KEPT,
		ossie.ActionApproximated: runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_APPROXIMATED,
		ossie.ActionLost:         runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_LOST,
		ossie.ActionRefused:      runtimev1.ExportMetricsViewsOssieResponse_Issue_ACTION_REFUSED,
	}
)

// nonIdentCharsRegex matches runs of characters that a project's display name needs replaced to become a model name.
var nonIdentCharsRegex = regexp.MustCompile(`[^a-z0-9_]+`)
