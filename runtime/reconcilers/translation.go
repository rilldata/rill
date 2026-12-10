package reconcilers

import (
	"context"
	"errors"
	"fmt"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
)

func init() {
	runtime.RegisterReconcilerInitializer(runtime.ResourceKindTranslation, newTranslationReconciler)
}

// TranslationReconciler is a no-op reconciler; translations are fully validated by the parser.
type TranslationReconciler struct {
	C *runtime.Controller
}

func newTranslationReconciler(ctx context.Context, c *runtime.Controller) (runtime.Reconciler, error) {
	return &TranslationReconciler{C: c}, nil
}

func (r *TranslationReconciler) Close(ctx context.Context) error {
	return nil
}

func (r *TranslationReconciler) AssignSpec(from, to *runtimev1.Resource) error {
	a := from.GetTranslation()
	b := to.GetTranslation()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign spec from %T to %T", from.Resource, to.Resource)
	}
	b.Spec = a.Spec
	return nil
}

func (r *TranslationReconciler) AssignState(from, to *runtimev1.Resource) error {
	a := from.GetTranslation()
	b := to.GetTranslation()
	if a == nil || b == nil {
		return fmt.Errorf("cannot assign state from %T to %T", from.Resource, to.Resource)
	}
	b.State = a.State
	return nil
}

func (r *TranslationReconciler) ResetState(res *runtimev1.Resource) error {
	return nil
}

func (r *TranslationReconciler) Reconcile(ctx context.Context, n *runtimev1.ResourceName) runtime.ReconcileResult {
	self, err := r.C.Get(ctx, n, true)
	if err != nil {
		return runtime.ReconcileResult{Err: err}
	}
	if self.GetTranslation() == nil {
		return runtime.ReconcileResult{Err: errors.New("not a translation")}
	}
	return runtime.ReconcileResult{}
}

func (r *TranslationReconciler) ResolveTransitiveAccess(ctx context.Context, claims *runtime.SecurityClaims, res *runtimev1.Resource) ([]*runtimev1.SecurityRule, error) {
	if res.GetTranslation() == nil {
		return nil, fmt.Errorf("not a translation resource")
	}
	return []*runtimev1.SecurityRule{{Rule: runtime.SelfAllowRuleAccess(res)}}, nil
}
