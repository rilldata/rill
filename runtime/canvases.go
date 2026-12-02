package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/canvas"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.uber.org/zap"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// CollectCanvasComponentNames collects the names of all components referenced by the given rows,
// including the rows of tab groups and containers.
func CollectCanvasComponentNames(rows []*runtimev1.CanvasRow, out map[string]bool) {
	canvas.WalkRows(rows, canvas.Visit{Item: func(item *runtimev1.CanvasItem) { out[item.Component] = true }})
}

// CollectCanvasItems collects all items in the given rows,
// including the rows of tab groups and containers.
func CollectCanvasItems(rows []*runtimev1.CanvasRow, out *[]*runtimev1.CanvasItem) {
	canvas.WalkRows(rows, canvas.Visit{Item: func(item *runtimev1.CanvasItem) { *out = append(*out, item) }})
}

// ResolveCanvasOptions configures ResolveCanvas.
type ResolveCanvasOptions struct {
	// Unsafe falls back to the canvas's unvalidated spec when it has no valid spec.
	// Only the visual editor sets it; it must never be set by Rill Cloud viewers, read-only previews, shared token access, or embedded viewers.
	Unsafe bool
	// IncludeHidden returns the canvas without removing the content hidden from the claims, and lists that content in ResolveCanvasResult.HiddenPaths.
	// The visual editor needs it, because it maps canvas elements to their position in the YAML.
	// It requires permission to edit the canvas; ResolveCanvas returns ErrForbidden otherwise.
	IncludeHidden bool
}

type ResolveCanvasResult struct {
	Canvas                 *runtimev1.Resource
	ResolvedComponents     map[string]*runtimev1.Resource
	ReferencedMetricsViews map[string]*runtimev1.Resource
	// HiddenPaths are the YAML paths of the canvas elements hidden from the claims, such as "rows.0.items.1", "rows.3.tabs.0" or "rows.2.rows.1".
	// It's only set when ResolveCanvasOptions.IncludeHidden is set.
	HiddenPaths []string
}

func (r *Runtime) ResolveCanvas(ctx context.Context, instanceID, canvasName string, claims *SecurityClaims, opts *ResolveCanvasOptions) (*ResolveCanvasResult, error) {
	// Find the canvas resource
	ctrl, err := r.Controller(ctx, instanceID)
	if err != nil {
		return nil, err
	}
	res, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: ResourceKindCanvas, Name: canvasName}, false)
	if err != nil {
		return nil, err
	}

	// Check if the user has access to the canvas
	sec, err := r.ResolveSecurity(ctx, instanceID, claims, res)
	if err != nil {
		return nil, fmt.Errorf("failed to apply security policy: %w", err)
	}
	if !sec.CanAccess() {
		return nil, ErrForbidden
	}

	// The visual editor gets the canvas with the content hidden from the claims.
	// Older editors only send unsafe, so it also includes hidden content for callers who may edit the canvas.
	includeHidden := opts.IncludeHidden
	if opts.IncludeHidden || opts.Unsafe {
		allowed := canIncludeHiddenCanvasContent(claims, res)
		if opts.IncludeHidden && !allowed {
			return nil, ErrForbidden
		}
		includeHidden = allowed
	}
	if !includeHidden {
		res = r.applyCanvasSecurity(res, sec)
	}

	// Use the valid spec if available. If unsafe is set, fall back to the unvalidated spec.
	spec := res.GetCanvas().State.ValidSpec
	if spec == nil && opts.Unsafe {
		spec = res.GetCanvas().Spec
	}
	if spec == nil {
		return &ResolveCanvasResult{
			Canvas: res,
		}, nil
	}

	components := make(map[string]*runtimev1.Resource)

	// Collect all referenced component names, descending into tab groups and containers.
	componentNames := make(map[string]bool)
	CollectCanvasComponentNames(spec.Rows, componentNames)

	missingComponents := make(map[string]bool)
	for componentName := range componentNames {
		// Get component resource.
		cmp, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: ResourceKindComponent, Name: componentName}, false)
		if err != nil {
			if errors.Is(err, drivers.ErrResourceNotFound) {
				// The visual editor maps items to their YAML paths by position,
				// so removing the items of missing components (see below) would point its edits at other items.
				if includeHidden {
					return nil, fmt.Errorf("component %q in valid spec not found", componentName)
				}
				missingComponents[componentName] = true
				continue
			}
			return nil, err
		}

		// Add to map without resolving templates. Use ResolveTemplatedString RPC for template resolution.
		components[componentName] = cmp
	}

	// The valid spec can reference components that no longer exist while a new version of the canvas reconciles.
	// For example, inline components are named by their position, so a layout change deletes the old ones,
	// but the canvas only replaces its valid spec once its components, metrics views and models have reconciled.
	// Viewers get the canvas without the items of the missing components, so it keeps serving the rest of its last valid version.
	if len(missingComponents) > 0 {
		res = pruneCanvasItems(res, components, func(item *runtimev1.CanvasItem) bool { return !missingComponents[item.Component] })
		spec = res.GetCanvas().State.ValidSpec
		if spec == nil && opts.Unsafe {
			spec = res.GetCanvas().Spec
		}
	}

	// Track the components the claims can't see or query; viewers don't get them, and the editor gets their paths.
	// An inline component keeps the `if` conditions of its item wherever it's referenced, including from another canvas.
	// Only its conditions are checked, not the full security policy, since claims granted just this canvas (e.g. alert links) can't access components directly.
	visibility, err := r.VisibilityConditions(ctx, instanceID, claims)
	if err != nil {
		return nil, err
	}
	forbiddenComponents := make(map[string]bool)
	for componentName, cmp := range components {
		if !visibility.ComponentMet(cmp) {
			forbiddenComponents[componentName] = true
		}
	}

	// Resolve each metrics view and its security once.
	// Resolving security expands the claims' transitive access rules on every call, even when its result is cached.
	type resolvedMetricsView struct {
		res *runtimev1.Resource
		sec *ResolvedSecurity
		// getErr is set if the metrics view can't be found, and secErr if its security policy fails to evaluate.
		getErr, secErr error
	}
	resolvedMetricsViews := make(map[string]*resolvedMetricsView)
	resolveMetricsView := func(ctx context.Context, name string) *resolvedMetricsView {
		if rmv, ok := resolvedMetricsViews[name]; ok {
			return rmv
		}
		rmv := &resolvedMetricsView{}
		rmv.res, rmv.getErr = ctrl.Get(ctx, &runtimev1.ResourceName{Kind: ResourceKindMetricsView, Name: name}, false)
		if rmv.getErr == nil {
			rmv.sec, rmv.secErr = r.ResolveSecurity(ctx, instanceID, claims, rmv.res)
			// The SQL compiler looks a metrics view up by the name in the query, but returns queries with its resource name.
			resolvedMetricsViews[rmv.res.Meta.Name.Name] = rmv
		}
		resolvedMetricsViews[name] = rmv
		return rmv
	}

	// Extract metrics view names from components.
	// Components with a metrics_sql query the claims can't run are added to forbiddenComponents.
	// unknownReferences is set if a component the viewer gets has metrics views that can't be determined,
	// because it has no spec to use or a metrics_sql query that fails to parse.
	var msqlParser *metricssql.Compiler
	metricsViews := make(map[string]bool)
	var unknownReferences bool
	for componentName, cmp := range components {
		// Viewers don't get the metrics views of components hidden from them.
		if forbiddenComponents[componentName] && !includeHidden {
			continue
		}

		validSpec := cmp.GetComponent().State.ValidSpec
		if validSpec == nil && opts.Unsafe {
			validSpec = cmp.GetComponent().Spec
		}
		if validSpec == nil {
			unknownReferences = true
			continue
		}
		if validSpec.RendererProperties == nil {
			continue
		}

		// A Markdown component queries metrics views through the metrics_sql and metrics_sql_rows functions in its content,
		// so its metrics views are on the canvas like those of other components: the filter bar and time range apply to them.
		// Unlike for a metrics_sql property, a query the claims can't run doesn't remove the component:
		// the static analysis also finds queries in branches the template doesn't run for the claims, and the component shows the query's error.
		if validSpec.Renderer == "markdown" {
			var user map[string]any
			if claims != nil {
				user = claims.UserAttributes
			}
			content := validSpec.RendererProperties.Fields["content"].GetStringValue()
			names, complete := parser.MetricsSQLMetricsViews(content, &parser.TemplateData{User: user})
			if !complete {
				unknownReferences = true
			}
			for _, name := range names {
				if rmv := resolveMetricsView(ctx, name); rmv.getErr == nil {
					// A query on an invalid metrics view fails when it runs, so it has no filters to offer.
					// The component stays valid with it (see the component reconciler), so it may be in a branch most viewers never enter.
					if rmv.res.GetMetricsView().GetState().GetValidSpec() == nil {
						continue
					}
					// Metrics view names are case-insensitive; use the resource name, as the compiler does for metrics_sql queries.
					name = rmv.res.Meta.Name.Name
				}
				metricsViews[name] = true
			}
		}

		for k, v := range validSpec.RendererProperties.Fields {
			switch k {
			case "metrics_view":
				// Skip templated values (e.g. {{ .params.metrics_view }}):
				// metrics views bound to params are collected from the canvas items below.
				if name := v.GetStringValue(); name != "" && !canvas.IsTemplated(name) {
					metricsViews[name] = true
				}
			case "metrics_sql":
				// Instantiate a metrics SQL parser
				if msqlParser == nil {
					msqlParser = metricssql.New(&metricssql.CompilerOptions{
						GetMetricsView: func(ctx context.Context, name string) (*runtimev1.Resource, error) {
							rmv := resolveMetricsView(ctx, name)
							if rmv.getErr != nil {
								return nil, rmv.getErr
							}
							if rmv.secErr != nil {
								if ctx.Err() != nil {
									return nil, ctx.Err()
								}
								// A policy that fails to evaluate denies access, as for the metrics views below.
								return nil, ErrForbidden
							}
							if !rmv.sec.CanAccess() {
								return nil, ErrForbidden
							}
							return rmv.res, nil
						},
					})
				}

				// Create list of queries to analyze
				var queries []string
				if s := v.GetStringValue(); s != "" {
					queries = append(queries, s)
				} else if vals := v.GetListValue(); vals != nil {
					for _, val := range vals.Values {
						if s := val.GetStringValue(); s != "" {
							queries = append(queries, s)
						}
					}
				}

				// Analyze each query
				filter := validSpec.RendererProperties.Fields["dimension_filters"].GetStringValue()
				for _, sql := range queries {
					q, err := msqlParser.Parse(ctx, sql)
					if errors.Is(err, ErrForbidden) {
						forbiddenComponents[componentName] = true
						continue
					}
					if err != nil {
						unknownReferences = true
						continue
					}
					if q.MetricsView == "" {
						continue
					}
					metricsViews[q.MetricsView] = true

					// A query that selects or filters on a field the claims can't access fails, so the component can't render.
					// The frontend adds the component's own filter to each of its queries, so it's checked against each query's metrics view.
					// The compiler has already resolved that metrics view, and checked that the claims can access it.
					rmv := resolveMetricsView(ctx, q.MetricsView)
					if rmv.sec.CanAccessAllFields() {
						continue
					}
					timeDimension := rmv.res.GetMetricsView().GetState().GetValidSpec().GetTimeDimension()
					if canvas.QueryReferencesRestrictedFields(q, timeDimension, rmv.sec.CanAccessField) ||
						canvas.FilterReferencesRestrictedFields(filter, timeDimension, rmv.sec.CanAccessField) {
						forbiddenComponents[componentName] = true
					}
				}
			}
		}
	}

	// Extract metrics views bound to component params by canvas items.
	var items []*runtimev1.CanvasItem
	CollectCanvasItems(spec.Rows, &items)
	for _, item := range items {
		cmp := components[item.Component]
		if cmp == nil {
			continue
		}
		validSpec := cmp.GetComponent().State.ValidSpec
		if validSpec == nil && opts.Unsafe {
			validSpec = cmp.GetComponent().Spec
		}
		if validSpec == nil {
			continue
		}
		var bound map[string]any
		if item.Params != nil {
			bound = item.Params.AsMap()
		}
		for _, name := range canvas.BoundMetricsViewNames(validSpec.Params, bound) {
			metricsViews[name] = true
		}
	}

	// Lookup the metrics views and apply their security policies.
	// A metrics view whose policy fails to evaluate for the claims is treated as inaccessible instead of failing the canvas.
	// For example, a policy like '{{ .user.admin }}' doesn't evaluate for an embed token that carries no 'admin' attribute.
	// A metrics view that no longer exists is treated as inaccessible too;
	// like a missing component, it's referenced by a valid spec that a new version of the project is replacing (e.g. after renaming the metrics view).
	referencedMetricsViews := make(map[string]*runtimev1.Resource, len(metricsViews))
	securities := make(map[string]*ResolvedSecurity, len(metricsViews))
	for name := range metricsViews {
		rmv := resolveMetricsView(ctx, name)
		if rmv.getErr != nil {
			if errors.Is(rmv.getErr, drivers.ErrResourceNotFound) {
				continue
			}
			return nil, rmv.getErr
		}
		if rmv.secErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			r.Logger.Warn("treating metrics view as inaccessible because its security policy failed to evaluate", zap.String("instance_id", instanceID), zap.String("canvas", canvasName), zap.String("metrics_view", name), zap.Error(rmv.secErr), observability.ZapCtx(ctx))
			continue
		}
		if !rmv.sec.CanAccess() {
			continue
		}
		referencedMetricsViews[name] = r.applyMetricsViewSecurity(rmv.res, rmv.sec)
		securities[name] = rmv.sec
	}

	// The visual editor gets the full canvas and the paths of the content hidden from the claims:
	// the elements whose `if` conditions aren't met, and the components the claims can't query.
	// canvasNames returns the names the canvas uses for the metrics view of a default filter.
	// Metrics view names are case-insensitive, and the canvas can use several spellings of one:
	// a metrics_view property keeps its spelling, while queries use the resource name.
	namesByResource := make(map[string][]string)
	for name, mv := range referencedMetricsViews {
		namesByResource[mv.Meta.Name.Name] = append(namesByResource[mv.Meta.Name.Name], name)
	}
	canvasNames := func(name string) []string {
		rmv := resolveMetricsView(ctx, name)
		if rmv.getErr != nil {
			return nil
		}
		return namesByResource[rmv.res.Meta.Name.Name]
	}

	if includeHidden {
		// The editor saves the default filters back to the YAML, so it gets them under their keys as written,
		// and also under the names the canvas uses for their metrics views, which the canvas and the defaults panel look them up by.
		res = pruneDefaultFilters(res, func(name string) []string {
			return append([]string{name}, canvasNames(name)...)
		})

		removed, _ := inaccessibleComponents(components, referencedMetricsViews, securities, forbiddenComponents, opts.Unsafe)
		keep := visibility.Keep()
		itemMet := keep.Item
		keep.Item = func(item *runtimev1.CanvasItem) bool {
			return itemMet(item) && !removed[item.Component] && !inaccessibleItem(item, components, referencedMetricsViews, opts.Unsafe)
		}
		_, hiddenPaths := canvas.PruneRows(spec.Rows, keep)
		for name, cmp := range components {
			components[name] = stripComponentCondition(cmp)
		}
		return &ResolveCanvasResult{
			Canvas:                 res,
			ResolvedComponents:     components,
			ReferencedMetricsViews: referencedMetricsViews,
			HiddenPaths:            hiddenPaths,
		}, nil
	}

	// Remove the fields and components the claims can't query, so viewers don't see errors for content they aren't allowed to see.
	res = pruneInaccessibleContent(res, components, referencedMetricsViews, securities, forbiddenComponents, opts.Unsafe)

	// Key each default filter by the names the canvas uses for its metrics view, and remove the filters for metrics views that are no longer on the canvas for the claims.
	// If some component's metrics views are unknown, the filters for any metrics view the claims can access are kept, since that component may use them.
	res = pruneDefaultFilters(res, func(name string) []string {
		if names := canvasNames(name); len(names) > 0 {
			return names
		}
		if !unknownReferences {
			return nil
		}
		rmv := resolveMetricsView(ctx, name)
		if rmv.getErr == nil && rmv.secErr == nil && rmv.sec.CanAccess() {
			return []string{name}
		}
		return nil
	})

	// The components' inherited `if` conditions aren't sent to clients, like the canvas's own conditions.
	for name, cmp := range components {
		components[name] = stripComponentCondition(cmp)
	}

	// Return the response
	return &ResolveCanvasResult{
		Canvas:                 res,
		ResolvedComponents:     components,
		ReferencedMetricsViews: referencedMetricsViews,
	}, nil
}

// pruneInaccessibleContent removes the fields that the claims can't query from the components' renderer properties,
// and removes the items that can't render without them (see inaccessibleComponents and inaccessibleItem),
// along with the components that no remaining item references.
// It updates components in place, but the provided resources are not modified; anything that changes is cloned.
func pruneInaccessibleContent(canvasRes *runtimev1.Resource, components, metricsViews map[string]*runtimev1.Resource, securities map[string]*ResolvedSecurity, forbiddenComponents map[string]bool, unsafe bool) *runtimev1.Resource {
	removed, pruned := inaccessibleComponents(components, metricsViews, securities, forbiddenComponents, unsafe)
	for name, cmp := range pruned {
		components[name] = cmp
	}
	return pruneCanvasItems(canvasRes, components, func(item *runtimev1.CanvasItem) bool {
		return !removed[item.Component] && !inaccessibleItem(item, components, metricsViews, unsafe)
	})
}

// pruneCanvasItems removes the items that keep rejects from the canvas's spec and valid spec,
// along with the rows, tabs, tab groups and containers left without content (see canvas.PruneRows).
// The components that neither spec references anymore are removed from the canvas's refs and from components.
// The provided canvas is not modified; it's cloned if anything changes.
func pruneCanvasItems(canvasRes *runtimev1.Resource, components map[string]*runtimev1.Resource, keep func(item *runtimev1.CanvasItem) bool) *runtimev1.Resource {
	k := canvas.Keep{Item: keep}
	validRows, validPaths := canvas.PruneRows(canvasRes.GetCanvas().GetState().GetValidSpec().GetRows(), k)
	rows, paths := canvas.PruneRows(canvasRes.GetCanvas().GetSpec().GetRows(), k)
	if len(validPaths) == 0 && len(paths) == 0 {
		return canvasRes
	}

	canvasRes = proto.Clone(canvasRes).(*runtimev1.Resource)
	referenced := make(map[string]bool)
	if spec := canvasRes.GetCanvas().State.ValidSpec; spec != nil {
		spec.Rows = validRows
		CollectCanvasComponentNames(spec.Rows, referenced)
	}
	if spec := canvasRes.GetCanvas().Spec; spec != nil {
		spec.Rows = rows
		CollectCanvasComponentNames(spec.Rows, referenced)
	}
	for name := range components {
		if !referenced[name] {
			delete(components, name)
		}
	}
	refs := canvasRes.Meta.Refs[:0]
	for _, ref := range canvasRes.Meta.Refs {
		if ref.Kind == ResourceKindComponent && !referenced[ref.Name] {
			continue
		}
		refs = append(refs, ref)
	}
	canvasRes.Meta.Refs = refs

	return canvasRes
}

// inaccessibleComponents determines which components the claims can't query.
// It returns the names of the components to remove,
// and clones of the components whose renderer properties lost references to restricted fields.
// A component is removed when its metrics view is inaccessible (absent from metricsViews),
// when a metrics_sql query targets a metrics view the claims can't access,
// or when it can't render without its restricted fields (e.g. a chart whose x or y field is restricted).
// If unsafe is set, a component without a valid spec is checked against its unvalidated spec, as ResolveCanvasOptions.Unsafe does.
func inaccessibleComponents(components, metricsViews map[string]*runtimev1.Resource, securities map[string]*ResolvedSecurity, forbiddenComponents map[string]bool, unsafe bool) (map[string]bool, map[string]*runtimev1.Resource) {
	removed := make(map[string]bool)
	pruned := make(map[string]*runtimev1.Resource)
	for name, cmp := range components {
		if forbiddenComponents[name] {
			removed[name] = true
			continue
		}

		validSpec := cmp.GetComponent().State.ValidSpec
		if validSpec == nil && unsafe {
			validSpec = cmp.GetComponent().Spec
		}
		if validSpec == nil || validSpec.RendererProperties == nil {
			continue
		}
		// A component whose metrics view is bound by its items' params is checked per item instead (see inaccessibleItem).
		mvName := validSpec.RendererProperties.Fields["metrics_view"].GetStringValue()
		if mvName == "" || canvas.IsTemplated(mvName) {
			continue
		}
		mv, ok := metricsViews[mvName]
		if !ok {
			removed[name] = true
			continue
		}
		// The renderer properties of a component with params may reference fields through templates (e.g. {{ .params.measure }}),
		// which aren't field names, so its fields are checked per item instead.
		if len(validSpec.Params) > 0 {
			continue
		}
		sec := securities[mvName]
		if sec == nil || sec.CanAccessAllFields() {
			continue
		}

		timeDimension := mv.GetMetricsView().State.ValidSpec.GetTimeDimension()
		props := validSpec.RendererProperties.AsMap()
		keep, changed := canvas.PruneRendererProperties(validSpec.Renderer, props, timeDimension, sec.CanAccessField)
		if !keep {
			removed[name] = true
			continue
		}
		if !changed {
			continue
		}
		propsPB, err := structpb.NewStruct(props)
		if err != nil {
			removed[name] = true
			continue
		}

		// Both specs get the same pruned properties, so neither leaks the restricted fields.
		cmp = proto.Clone(cmp).(*runtimev1.Resource)
		if spec := cmp.GetComponent().State.ValidSpec; spec != nil {
			spec.RendererProperties = propsPB
		}
		if spec := cmp.GetComponent().Spec; spec != nil {
			spec.RendererProperties = propsPB
		}
		pruned[name] = cmp
	}
	return removed, pruned
}

// inaccessibleItem reports whether an item binds a param of its component to a metrics view or field that the claims can't query.
// A parameterized component can be shared by items that bind different values,
// so it's checked per item instead of having its renderer properties pruned like other components.
// metricsViews must contain the metrics views the claims can access, with their security applied;
// the item is then inaccessible exactly when ResolveComponent would reject its bindings.
func inaccessibleItem(item *runtimev1.CanvasItem, components, metricsViews map[string]*runtimev1.Resource, unsafe bool) bool {
	spec := components[item.Component].GetComponent().GetState().GetValidSpec()
	if spec == nil && unsafe {
		spec = components[item.Component].GetComponent().GetSpec()
	}
	if len(spec.GetParams()) == 0 {
		return false
	}
	mvSpecs := make(map[string]*runtimev1.MetricsViewSpec, len(metricsViews))
	for name, mv := range metricsViews {
		if mvSpec := mv.GetMetricsView().GetState().GetValidSpec(); mvSpec != nil {
			mvSpecs[name] = mvSpec
		}
	}
	var bound map[string]any
	if item.Params != nil {
		bound = item.Params.AsMap()
	}
	return canvas.ValidateParamBindings(spec.Params, bound, mvSpecs) != nil
}

// pruneDefaultFilters keys each of the canvas's default filters by the names that keys returns for its metrics view,
// and removes the filters it returns no names for.
// A filter copied to another spelling of its metrics view doesn't replace the filter given for that spelling itself,
// and between two copies, the one from the first key in sorted order wins, so the result doesn't depend on map order.
func pruneDefaultFilters(canvasRes *runtimev1.Resource, keys func(metricsView string) []string) *runtimev1.Resource {
	rekey := func(spec *runtimev1.CanvasSpec) map[string]*runtimev1.DefaultMetricsSQLFilter {
		filters := spec.GetDefaultPreset().GetFilterExpr()
		res := make(map[string]*runtimev1.DefaultMetricsSQLFilter, len(filters))
		for _, mv := range slices.Sorted(maps.Keys(filters)) {
			for _, key := range keys(mv) {
				if _, ok := res[key]; ok && key != mv {
					continue
				}
				res[key] = filters[mv]
			}
		}
		return res
	}
	unchanged := func(spec *runtimev1.CanvasSpec) bool {
		return maps.Equal(spec.GetDefaultPreset().GetFilterExpr(), rekey(spec))
	}
	c := canvasRes.GetCanvas()
	if unchanged(c.GetSpec()) && unchanged(c.GetState().GetValidSpec()) {
		return canvasRes
	}

	canvasRes = proto.Clone(canvasRes).(*runtimev1.Resource)
	c = canvasRes.GetCanvas()
	for _, spec := range []*runtimev1.CanvasSpec{c.GetSpec(), c.GetState().GetValidSpec()} {
		if spec.GetDefaultPreset() != nil {
			spec.DefaultPreset.FilterExpr = rekey(spec)
		}
	}
	return canvasRes
}
