package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"google.golang.org/protobuf/proto"
)

// LocalizeResource localizes the translatable fields of a metrics view, explore or canvas,
// such as display names and descriptions, using the project's translation for the locale (see parser.LocalizeSpec).
// It returns the resource as is if the locale is empty or the project has no translation for it,
// in which case the fields hold the defaults from their templates.
// The input resource is not modified in-place.
//
// Callers should apply it after ApplySecurityPolicy, so it only localizes fields the caller can access.
func (r *Runtime) LocalizeResource(ctx context.Context, instanceID, locale string, res *runtimev1.Resource) (*runtimev1.Resource, error) {
	if locale == "" {
		return res, nil
	}
	switch res.Resource.(type) {
	case *runtimev1.Resource_MetricsView, *runtimev1.Resource_Explore, *runtimev1.Resource_Canvas:
	default:
		return res, nil
	}

	messages, err := r.translationMessages(ctx, instanceID, locale)
	if err != nil {
		return nil, err
	}
	if messages == nil {
		return res, nil
	}

	res = proto.Clone(res).(*runtimev1.Resource)
	var specs []any
	switch rr := res.Resource.(type) {
	case *runtimev1.Resource_MetricsView:
		specs = []any{rr.MetricsView.Spec, rr.MetricsView.State.GetValidSpec()}
	case *runtimev1.Resource_Explore:
		specs = []any{rr.Explore.Spec, rr.Explore.State.GetValidSpec()}
	case *runtimev1.Resource_Canvas:
		specs = []any{rr.Canvas.Spec, rr.Canvas.State.GetValidSpec()}
	}
	for _, spec := range specs {
		err := parser.LocalizeSpec(spec, messages)
		if err != nil {
			return nil, fmt.Errorf("failed to localize %s %q: %w", res.Meta.Name.Kind, res.Meta.Name.Name, err)
		}
	}
	return res, nil
}

// translationMessages returns the messages of the project's translation for a locale, or nil if the project has none.
// For a regional locale such as "pt-BR", it falls back to the messages of the base language ("pt") for keys the regional translation doesn't have.
func (r *Runtime) translationMessages(ctx context.Context, instanceID, locale string) (map[string]string, error) {
	ctrl, err := r.Controller(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	// Look up the base language first, so the regional translation's messages take precedence when merged.
	names := []string{locale}
	if base, _, ok := strings.Cut(locale, "-"); ok {
		names = []string{base, locale}
	}

	var messages map[string]string
	for _, name := range names {
		res, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: ResourceKindTranslation, Name: name}, false)
		if err != nil {
			if errors.Is(err, drivers.ErrResourceNotFound) {
				continue
			}
			return nil, err
		}
		if messages == nil {
			messages = make(map[string]string)
		}
		maps.Copy(messages, res.GetTranslation().Spec.Messages)
	}
	return messages, nil
}
