package runtime

import (
	"context"
	"errors"
	"maps"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"google.golang.org/protobuf/proto"
)

// TranslationMessages returns the messages of the project's translations for a locale, or nil if the locale is empty or the project has none.
// See MergeTranslationMessages for how translations for less specific locales are used as fallbacks.
//
// Callers that localize several resources should look up the messages once and pass them to LocalizeResource for each resource.
func (r *Runtime) TranslationMessages(ctx context.Context, instanceID, locale string) (map[string]string, error) {
	specs, err := r.TranslationSpecs(ctx, instanceID, locale)
	if err != nil {
		return nil, err
	}
	return MergeTranslationMessages(locale, specs), nil
}

// TranslationSpecs returns the specs of the project's translations that apply to a locale (see TranslationLocales), keyed by their lowercased locale.
func (r *Runtime) TranslationSpecs(ctx context.Context, instanceID, locale string) (map[string]*runtimev1.TranslationSpec, error) {
	if locale == "" {
		return nil, nil
	}

	ctrl, err := r.Controller(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	specs := make(map[string]*runtimev1.TranslationSpec)
	for _, l := range TranslationLocales(locale) {
		res, err := ctrl.Get(ctx, &runtimev1.ResourceName{Kind: ResourceKindTranslation, Name: l}, false)
		if err != nil {
			if errors.Is(err, drivers.ErrResourceNotFound) {
				continue
			}
			return nil, err
		}
		specs[strings.ToLower(l)] = res.GetTranslation().Spec
	}
	return specs, nil
}

// TranslationLocales returns the locales whose translations apply to a locale, from least to most specific.
// For example, for "zh-Hant-TW" it returns "zh", "zh-Hant" and "zh-Hant-TW".
func TranslationLocales(locale string) []string {
	if locale == "" {
		return nil
	}
	var res []string
	for i, c := range locale {
		if c == '-' {
			res = append(res, locale[:i])
		}
	}
	return append(res, locale)
}

// MergeTranslationMessages merges the messages of the translations that apply to a locale (see TranslationLocales).
// The specs are keyed by their lowercased locale, as returned by TranslationSpecs.
// Messages from more specific translations take precedence, so a regional translation such as "pt-BR" only needs the keys that differ from "pt".
// It returns nil if none of the specs apply to the locale.
func MergeTranslationMessages(locale string, specs map[string]*runtimev1.TranslationSpec) map[string]string {
	var messages map[string]string
	for _, l := range TranslationLocales(locale) {
		spec, ok := specs[strings.ToLower(l)]
		if !ok || spec == nil {
			continue
		}
		if messages == nil {
			messages = make(map[string]string)
		}
		maps.Copy(messages, spec.Messages)
	}
	return messages
}

// LocalizeResource localizes the translatable fields of a metrics view, explore or canvas,
// such as display names and descriptions, using translation messages from TranslationMessages (see parser.LocalizeSpec).
// It returns the resource as is if the messages are nil, in which case the fields hold the defaults from their templates.
// The input resource is not modified in-place.
//
// Callers should apply it after ApplySecurityPolicy, so it only localizes fields the caller can access.
func LocalizeResource(res *runtimev1.Resource, messages map[string]string) *runtimev1.Resource {
	if messages == nil {
		return res
	}
	switch res.Resource.(type) {
	case *runtimev1.Resource_MetricsView, *runtimev1.Resource_Explore, *runtimev1.Resource_Canvas:
	default:
		return res
	}

	res = proto.Clone(res).(*runtimev1.Resource)
	switch rr := res.Resource.(type) {
	case *runtimev1.Resource_MetricsView:
		parser.LocalizeSpec(rr.MetricsView.Spec, messages)
		parser.LocalizeSpec(rr.MetricsView.State.GetValidSpec(), messages)
	case *runtimev1.Resource_Explore:
		parser.LocalizeSpec(rr.Explore.Spec, messages)
		parser.LocalizeSpec(rr.Explore.State.GetValidSpec(), messages)
	case *runtimev1.Resource_Canvas:
		parser.LocalizeSpec(rr.Canvas.Spec, messages)
		parser.LocalizeSpec(rr.Canvas.State.GetValidSpec(), messages)
	}
	return res
}
