package reconcilers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/canvas"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/pathutil"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func init() {
	runtime.RegisterReconcilerInitializer(runtime.ResourceKindCanvas, newCanvasReconciler)
}

type CanvasReconciler struct {
	C *runtime.Controller
}

func newCanvasReconciler(ctx context.Context, c *runtime.Controller) (runtime.Reconciler, error) {
	return &CanvasReconciler{C: c}, nil
}

func (r *CanvasReconciler) Close(ctx context.Context) error {
	return nil
}

func (r *CanvasReconciler) AssignSpec(from, to *runtimev1.Resource) error {
	a := from.GetCanvas()
	b := to.GetCanvas()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign spec from %T to %T", from.Resource, to.Resource)
	}
	b.Spec = a.Spec
	return nil
}

func (r *CanvasReconciler) AssignState(from, to *runtimev1.Resource) error {
	a := from.GetCanvas()
	b := to.GetCanvas()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign state from %T to %T", from.Resource, to.Resource)
	}
	b.State = a.State
	return nil
}

func (r *CanvasReconciler) ResetState(res *runtimev1.Resource) error {
	res.GetCanvas().State = &runtimev1.CanvasState{}
	return nil
}

func (r *CanvasReconciler) Reconcile(ctx context.Context, n *runtimev1.ResourceName) runtime.ReconcileResult {
	self, err := r.C.Get(ctx, n, true)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}
	c := self.GetCanvas()
	if c == nil {
		return runtime.ReconcileResult{Err: errors.New("not a canvas")}
	}

	// Exit early for deletion
	if self.Meta.DeletedOn != nil {
		return runtime.ReconcileResult{}
	}

	// Get instance config
	cfg, err := r.C.Runtime.InstanceConfig(ctx, r.C.InstanceID)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}

	// Get all referenced components.
	// If a referenced component is not found, we still add it to the map with a nil value.
	components := make(map[string]*runtimev1.Resource)
	for _, ref := range self.Meta.Refs {
		if ref.Kind != runtime.ResourceKindComponent {
			continue
		}
		res, err := r.C.Get(ctx, ref, false)
		if err != nil {
			if !errors.Is(err, drivers.ErrResourceNotFound) {
				return runtime.ReconcileResult{Err: err}
			}
			components[ref.Name] = nil // Component not found, add it to the map with nil value
		} else {
			components[ref.Name] = res
		}
	}

	// Find most recent data refresh time across all components.
	var dataRefreshedOn *timestamppb.Timestamp
	for _, c := range components {
		if c == nil {
			continue
		}
		t := c.GetComponent().State.DataRefreshedOn
		if t == nil {
			continue
		}
		if dataRefreshedOn == nil || t.AsTime().After(dataRefreshedOn.AsTime()) {
			dataRefreshedOn = t
		}
	}

	// Validate refs
	validSpec := c.Spec
	var controlsErr error
	validateErr := checkRefs(ctx, r.C, self.Meta.Refs)
	metricsViews := r.getReferencedMetricsViews(ctx, components)
	if validateErr == nil {
		// Markdown components are left out: their queries may only run in a branch most viewers never enter (see ComponentReconciler),
		// so a metrics view that only Markdown queries doesn't fail the canvas over its time settings.
		nonMarkdown := maps.Clone(components)
		maps.DeleteFunc(nonMarkdown, func(_ string, res *runtimev1.Resource) bool {
			return res.GetComponent().GetSpec().GetRenderer() == "markdown"
		})
		validateErr = r.validateMetricsViewTimeConsistency(r.getReferencedMetricsViews(ctx, nonMarkdown))
	}
	if validateErr == nil {
		validateErr = r.validateFilterConfig(ctx, c.Spec, components)
	}
	if validateErr == nil {
		validateErr = r.validateItemParamBindings(ctx, c.Spec, components)
	}
	if validateErr == nil {
		validateErr = r.validateDefaultFilters(c.Spec, metricsViews)
	}
	if validateErr == nil {
		componentSpecs := make(map[string]*runtimev1.ComponentSpec, len(components))
		for name, res := range components {
			if res != nil {
				componentSpecs[name] = res.GetComponent().Spec
			}
		}
		mvSpecs := make(map[string]*runtimev1.MetricsViewSpec, len(metricsViews))
		for name, res := range metricsViews {
			mvSpecs[name] = res.GetMetricsView().State.ValidSpec
		}
		// Invalid controls don't fail the canvas: they are left out of its valid spec and reported as the reconcile error.
		validSpec, controlsErr = canvas.ValidateControls(c.Spec, componentSpecs, mvSpecs)
	}

	// Capture the valid spec in the state
	if validateErr == nil {
		c.State.ValidSpec = validSpec
		c.State.DataRefreshedOn = dataRefreshedOn
	} else if cfg.StageChanges && r.checkAnyComponentHasValidSpec(components) {
		// When StageChanges is enabled, we want to make a best effort to serve the canvas anyway.
		// If any of the components referenced by the spec have a ValidSpec, we'll try to serve the canvas.
		c.State.ValidSpec = c.Spec
		c.State.DataRefreshedOn = dataRefreshedOn
	} else {
		c.State.ValidSpec = nil
		c.State.DataRefreshedOn = nil
	}

	// Update state. Even if the validation result is unchanged, we always update the state to ensure the state version is incremented.
	err = r.C.UpdateState(ctx, self.Meta.Name, self)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}

	return runtime.ReconcileResult{Err: errors.Join(validateErr, controlsErr)}
}

// checkAnyComponentHasValidSpec returns true if one or more components have a valid spec.
func (r *CanvasReconciler) checkAnyComponentHasValidSpec(components map[string]*runtimev1.Resource) bool {
	for _, res := range components {
		if res == nil {
			// Component not found, skip it
			continue
		}
		if res.GetComponent().State.ValidSpec != nil {
			// Found component ref with a valid spec
			return true
		}
	}
	return false
}

func (r *CanvasReconciler) ResolveTransitiveAccess(ctx context.Context, claims *runtime.SecurityClaims, res *runtimev1.Resource) ([]*runtimev1.SecurityRule, error) {
	conditionResources, err := canvasTransitiveConditionResources(ctx, r.C, claims, res)
	if err != nil {
		return nil, err
	}

	// Build a security rule based on the collected references.
	return []*runtimev1.SecurityRule{{
		Rule: &runtimev1.SecurityRule_Access{
			Access: &runtimev1.SecurityRuleAccess{
				ConditionKinds:     dashboardConditionKinds(claims),
				ConditionResources: conditionResources,
				Allow:              true,
				Exclusive:          true,
			},
		},
	}}, nil
}

// canvasTransitiveConditionResources returns the resources needed to render the given canvas:
// the canvas itself, its components, and all resources referenced by component renderers (e.g. metrics views).
// It is used to build transitive access rules for canvases; also for reports that reference a canvas.
func canvasTransitiveConditionResources(ctx context.Context, c *runtime.Controller, claims *runtime.SecurityClaims, res *runtimev1.Resource) ([]*runtimev1.ResourceName, error) {
	var conditionResources []*runtimev1.ResourceName
	refs := &rendererRefs{
		rt:           c.Runtime,
		instanceID:   c.InstanceID,
		claims:       claims,
		metricsViews: make(map[string]bool),
	}

	canvasResource := res.GetCanvas()
	if canvasResource == nil {
		return nil, fmt.Errorf("resource is not a canvas")
	}
	spec := canvasResource.GetState().GetValidSpec()
	if spec == nil {
		spec = canvasResource.GetSpec() // Fallback to spec if ValidSpec is not available
	}
	if spec == nil {
		return nil, fmt.Errorf("canvas spec is nil")
	}

	// explicitly allow access to the canvas itself
	conditionResources = append(conditionResources, res.Meta.Name)

	// Only grant the content that the canvas's `if` conditions show to these claims.
	// The conditions are evaluated directly, since going through the security engine would recurse into this function.
	// The evaluator is cached per claims and memoizes its results, so expanding the transitive rule on every security check stays cheap.
	visibility, err := c.Runtime.VisibilityConditions(ctx, c.InstanceID, claims)
	if err != nil {
		return nil, err
	}
	rows, _ := canvas.PruneRows(spec.Rows, visibility.Keep())

	// Collect all items referenced by the canvas (including those nested in tab groups and containers)
	var items []*runtimev1.CanvasItem
	runtime.CollectCanvasItems(rows, &items)

	// Process each item
	seenComponents := make(map[string]bool, len(items))
	for _, item := range items {
		// Track metrics views bound to the item's params.
		if item.Params != nil {
			for _, name := range canvas.MetricsViewNamesFromBindings(item.Params.AsMap()) {
				refs.metricsViews[name] = true
			}
		}

		if seenComponents[item.Component] {
			continue
		}
		seenComponents[item.Component] = true

		componentRef := &runtimev1.ResourceName{
			Kind: runtime.ResourceKindComponent,
			Name: item.Component,
		}

		// Get component resource
		componentRes, err := c.Get(ctx, componentRef, false)
		if err != nil {
			// If component is not found, skip it but still allow access to the component name
			conditionResources = append(conditionResources, componentRef)
			continue
		}

		// Skip a component whose own `if` conditions hide it from these claims,
		// such as an inline component of another canvas referenced by name.
		if !visibility.ComponentMet(componentRes) {
			continue
		}

		// Allow access to the component itself
		conditionResources = append(conditionResources, componentRef)

		// Get component spec to extract renderer properties
		componentSpec := componentRes.GetComponent().State.ValidSpec
		if componentSpec == nil {
			componentSpec = componentRes.GetComponent().Spec
		}

		// Track metrics views set as defaults of the component's declared metrics_view params.
		for _, name := range canvas.BoundMetricsViewNames(componentSpec.Params, nil) {
			refs.metricsViews[name] = true
		}

		if componentSpec.RendererProperties == nil {
			continue
		}

		// Track refs.
		// We silently ignore parse errors because some components may be malformed, which we don't want to block access to the entire canvas.
		// Hopefully the parse errors were caught in normal validation; otherwise, the UI will probably fail the component at render time.
		_ = refs.populateRendererRefs(ctx, componentSpec.Renderer, componentSpec.RendererProperties.AsMap())
		if ctx.Err() != nil { // Return ctx errors immediately.
			return nil, ctx.Err()
		}
	}

	// Add the discovered refs to the condition resources.
	conditionResources = append(conditionResources, refs.result()...)

	return conditionResources, nil
}

func (r *CanvasReconciler) getReferencedMetricsViews(ctx context.Context, components map[string]*runtimev1.Resource) map[string]*runtimev1.Resource {
	metricsViews := make(map[string]*runtimev1.Resource)
	for _, component := range components {
		if component == nil {
			// Component not found, skip it
			continue
		}

		// Skip non-metrics view refs
		for _, ref := range component.Meta.Refs {
			if ref.Kind != runtime.ResourceKindMetricsView {
				continue
			}
			// Skip if the metrics view is already in the map
			if _, ok := metricsViews[ref.Name]; ok {
				continue
			}
			// Get the metrics view
			mv, err := r.C.Get(ctx, ref, false)
			if err != nil {
				continue
			}

			// Skip if the metrics view is not valid
			mvSpec := mv.GetMetricsView().State.ValidSpec
			if mvSpec == nil {
				continue
			}

			metricsViews[ref.Name] = mv
		}
	}

	return metricsViews
}

// validateMetricsViewTimeConsistency checks that all the metrics views referenced by the canvas' components have the same first_day_of_week and first_month_of_year.
func (r *CanvasReconciler) validateMetricsViewTimeConsistency(metricsViews map[string]*runtimev1.Resource) error {
	// Validate all metrics views have consistent first_day_of_week or first_month_of_year
	if len(metricsViews) > 0 {
		first := false
		var firstDayOfWeek uint32
		var firstMonthOfYear uint32
		var firstViewName string

		for mvName, mv := range metricsViews {
			mvSpec := mv.GetMetricsView().State.ValidSpec
			if mvSpec == nil {
				continue
			}

			if !first {
				// This is the first metrics view, store its settings as reference
				first = true
				firstDayOfWeek = mvSpec.FirstDayOfWeek
				firstMonthOfYear = mvSpec.FirstMonthOfYear
				firstViewName = mvName
			} else {
				// Compare subsequent views with the first one
				if firstDayOfWeek != mvSpec.FirstDayOfWeek {
					return fmt.Errorf("metrics views %q and %q have inconsistent first_day_of_week", firstViewName, mvName)
				} else if firstMonthOfYear != mvSpec.FirstMonthOfYear {
					return fmt.Errorf("metrics views %q and %q have inconsistent first_month_of_year", firstViewName, mvName)
				}
			}
		}
	}

	return nil
}

// validateFilterConfig checks the names in `filters.required` and `filters.single_select`
// against the metrics views referenced by the canvas' components.
// A required filter must be a dimension or measure on at least one of them,
// and a single-select filter must be a dimension on at least one of them.
// This catches typos, since the fields have no inline UI.
//
// If none of the referenced metrics views have a valid spec yet (still
// reconciling, or all invalid), validation is skipped to avoid spurious
// failures during initial reconciliation.
func (r *CanvasReconciler) validateFilterConfig(ctx context.Context, spec *runtimev1.CanvasSpec, components map[string]*runtimev1.Resource) error {
	if spec == nil || (len(spec.RequiredFilters) == 0 && len(spec.SingleSelectFilters) == 0) {
		return nil
	}

	dimensions := make(map[string]bool)
	measures := make(map[string]bool)
	hasResolvedView := false
	for _, component := range components {
		if component == nil {
			continue
		}
		for _, ref := range component.Meta.Refs {
			if ref.Kind != runtime.ResourceKindMetricsView {
				continue
			}
			mv, err := r.C.Get(ctx, ref, false)
			if err != nil {
				continue
			}
			mvSpec := mv.GetMetricsView().State.ValidSpec
			if mvSpec == nil {
				continue
			}
			hasResolvedView = true
			for _, d := range mvSpec.Dimensions {
				dimensions[d.Name] = true
			}
			for _, m := range mvSpec.Measures {
				measures[m.Name] = true
			}
		}
	}

	if !hasResolvedView {
		return nil
	}

	for _, name := range spec.RequiredFilters {
		if !dimensions[name] && !measures[name] {
			return fmt.Errorf("required filter %q is not a dimension or measure on any metrics view referenced by this canvas", name)
		}
	}
	for _, name := range spec.SingleSelectFilters {
		if !dimensions[name] {
			return fmt.Errorf("single-select filter %q is not a dimension on any metrics view referenced by this canvas", name)
		}
	}
	return nil
}

// validateItemParamBindings validates the param values that canvas items bind to their referenced
// components' declared params, including that field-typed params reference fields that exist in
// the bound metrics views.
func (r *CanvasReconciler) validateItemParamBindings(ctx context.Context, spec *runtimev1.CanvasSpec, components map[string]*runtimev1.Resource) error {
	var items []*runtimev1.CanvasItem
	runtime.CollectCanvasItems(spec.Rows, &items)

	// Cache of valid metrics view specs bound to params, shared across items.
	mvs := make(map[string]*runtimev1.MetricsViewSpec)

	for _, item := range items {
		cmp := components[item.Component]
		if cmp == nil {
			// Missing components are reported by checkRefs.
			continue
		}
		componentSpec := cmp.GetComponent().State.ValidSpec
		if componentSpec == nil {
			componentSpec = cmp.GetComponent().Spec
		}

		var bound map[string]any
		if item.Params != nil {
			bound = item.Params.AsMap()
		}
		if len(bound) == 0 && len(componentSpec.Params) == 0 {
			continue
		}
		if len(bound) > 0 && len(componentSpec.Params) == 0 {
			return fmt.Errorf("item passes params to component %q, which does not declare any params", item.Component)
		}

		// Fetch the specs of the metrics views bound to params.
		// It is safe to fetch them here because the parser added them as refs of the canvas, so DAG ordering holds.
		for _, name := range canvas.BoundMetricsViewNames(componentSpec.Params, bound) {
			if _, ok := mvs[name]; ok {
				continue
			}
			res, err := r.C.Get(ctx, &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: name}, false)
			if err != nil {
				// Not found or invalid; ValidateParamBindings reports it as an invalid metrics view.
				continue
			}
			if mvSpec := res.GetMetricsView().State.ValidSpec; mvSpec != nil {
				mvs[name] = mvSpec
			}
		}

		err := canvas.ValidateParamBindings(componentSpec.Params, bound, mvs)
		if err != nil {
			return fmt.Errorf("invalid params for component %q: %w", item.Component, err)
		}
	}
	return nil
}

// validateDefaultFilters validates that all metrics views referenced in the default filter expression exist,
// and that each filter gives the single-select dimensions one value (see validateSingleSelectDefaultFilter).
// Expressions themselves are validated in parse_canvas.
func (r *CanvasReconciler) validateDefaultFilters(spec *runtimev1.CanvasSpec, metricsViews map[string]*runtimev1.Resource) error {
	if spec.DefaultPreset == nil {
		return nil
	}

	seen := make(map[string]string, len(spec.DefaultPreset.FilterExpr))
	for _, mv := range slices.Sorted(maps.Keys(spec.DefaultPreset.FilterExpr)) {
		// Metrics view names are case-insensitive, so keys that differ only in case would set two filters for one metrics view.
		if other, ok := seen[strings.ToLower(mv)]; ok {
			return fmt.Errorf("default filters %q and %q are for the same metrics view (metrics view names are case-insensitive)", other, mv)
		}
		seen[strings.ToLower(mv)] = mv

		// The components may spell a name differently from the filter.
		found := false
		for name := range metricsViews {
			if strings.EqualFold(name, mv) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("metrics view %q referenced in default filter does not exist", mv)
		}

		err := validateSingleSelectDefaultFilter(spec.DefaultPreset.FilterExpr[mv].GetExpression(), spec.SingleSelectFilters, spec.RequiredFilters)
		if err != nil {
			return fmt.Errorf("invalid default filter for metrics view %q: %w", mv, err)
		}
	}
	return nil
}

// rendererRefs tracks all metrics views found in canvas component renderer properties.
// It currently only tracks metrics views, but in the future we may want to add an option to also track metrics view fields and filters.
// We did that previously, but removed it since such granular security was considered too strict (it also impacts ability to filter by fields not present on the canvas).
// See this PR for details in case we want to reintroduce it: https://github.com/rilldata/rill/pull/8370
type rendererRefs struct {
	rt           *runtime.Runtime
	instanceID   string
	claims       *runtime.SecurityClaims
	metricsViews map[string]bool
}

// result returns the accumulated refs.
func (r *rendererRefs) result() []*runtimev1.ResourceName {
	refs := make([]*runtimev1.ResourceName, 0, len(r.metricsViews))
	for mv := range r.metricsViews {
		refs = append(refs, &runtimev1.ResourceName{Kind: runtime.ResourceKindMetricsView, Name: mv})
	}
	return refs
}

// populateRendererRefs discovers and tracks all metrics views referenced in the renderer properties.
func (r *rendererRefs) populateRendererRefs(ctx context.Context, renderer string, rendererProps map[string]any) error {
	// Check for a direct metrics_view reference.
	if mv, ok := pathutil.GetPath(rendererProps, "metrics_view"); ok {
		return r.metricsView(mv)
	}

	// Check for a metrics_sql reference; use a resolver to discover the referenced metrics views.
	if sql, ok := pathutil.GetPath(rendererProps, "metrics_sql"); ok {
		return r.metricsSQL(ctx, sql)
	}

	// For markdown renderers, analyze the content text for embedded metrics_sql references.
	if renderer == "markdown" {
		if content, ok := pathutil.GetPath(rendererProps, "content"); ok {
			return r.text(ctx, content)
		}
	}

	return nil
}

// metricsView registers a metrics view reference.
// Templated values (e.g. {{ .params.metrics_view }}) are skipped; the metrics views bound to
// params are tracked from the canvas items' params instead.
func (r *rendererRefs) metricsView(mv any) error {
	if mv, ok := mv.(string); ok {
		if !canvas.IsTemplated(mv) {
			r.metricsViews[mv] = true
		}
		return nil
	}
	return fmt.Errorf("metrics view field is not a string")
}

// text initializes a text resolver to discover metrics view references in a template string.
func (r *rendererRefs) text(ctx context.Context, content any) error {
	contentStr, ok := content.(string)
	if !ok {
		return fmt.Errorf("content field is not a string")
	}

	initializer, ok := runtime.ResolverInitializers["text"]
	if !ok {
		return fmt.Errorf("text resolver not registered")
	}
	resolver, err := initializer(ctx, &runtime.ResolverOptions{
		Runtime:         r.rt,
		InstanceID:      r.instanceID,
		Properties:      map[string]any{"text": contentStr},
		ProjectDeclared: false, // Dashboard templates never access project variables (the parser rejects references to them).
		Claims: &runtime.SecurityClaims{
			UserID:         r.claims.UserID,
			UserAttributes: r.claims.UserAttributes,
			SkipChecks:     true,
		},
	})
	if err != nil {
		return fmt.Errorf("failed to initialize text resolver: %w", err)
	}
	defer resolver.Close()

	for _, ref := range resolver.Refs() {
		if ref.Kind == runtime.ResourceKindMetricsView {
			r.metricsViews[ref.Name] = true
		}
	}
	return nil
}

// metricsSQL parses and registers metrics view references found in a metrics_sql property,
// which holds either a single query string or a list of query strings.
func (r *rendererRefs) metricsSQL(ctx context.Context, sql any) error {
	switch v := sql.(type) {
	case string:
		return r.metricsSQLString(ctx, v)
	case []any:
		// Multi-query custom charts: register refs per query, best-effort,
		// so one malformed query doesn't drop refs from the others.
		for _, e := range v {
			if s, ok := e.(string); ok {
				_ = r.metricsSQLString(ctx, s)
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
		}
		return nil
	default:
		return fmt.Errorf("metrics_sql field is not a string or a list of strings")
	}
}

// metricsSQLString parses and registers metrics view references found in a single metrics SQL query.
func (r *rendererRefs) metricsSQLString(ctx context.Context, sqlStr string) error {
	initializer, ok := runtime.ResolverInitializers["metrics_sql"]
	if !ok {
		return fmt.Errorf("metrics_sql resolver not registered")
	}
	resolver, err := initializer(ctx, &runtime.ResolverOptions{
		Runtime:         r.rt,
		InstanceID:      r.instanceID,
		Properties:      map[string]any{"sql": sqlStr},
		ProjectDeclared: false, // Dashboard templates never access project variables (the parser rejects references to them).
		Claims: &runtime.SecurityClaims{
			UserID:         r.claims.UserID,
			UserAttributes: r.claims.UserAttributes,
			SkipChecks:     true, // To avoid infinite recursion
		},
	})
	if err != nil {
		return fmt.Errorf("failed to initialize metrics_sql resolver: %w", err)
	}
	defer resolver.Close()

	for _, ref := range resolver.Refs() {
		if ref.Kind == runtime.ResourceKindMetricsView {
			r.metricsViews[ref.Name] = true
		}
	}
	return nil
}
