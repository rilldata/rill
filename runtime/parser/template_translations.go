package parser

import (
	"errors"
	"fmt"
	"strings"
	"text/template"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// Translatable fields are user-facing strings, such as display names and descriptions, that can be localized with the project's translations:
//
//	display_name: '{{ t "adtech_avg_bid_floor" "Avg Bid Floor" }}'
//
// The "t" function takes a message key and an optional default.
// It returns the message for the key in the request's locale, falling back to the default, or to the key if there is no default.
// Apart from "t", translatable fields support the Sprig functions, but not the resource or environment functions of other templates.
//
// The parser resolves the templates with their defaults, so the specs are usable as is by every consumer,
// and keeps the unresolved templates in the specs' translation_templates, keyed by field name.
// LocalizeSpec re-resolves the templates with the messages for a request's locale.
// Storing the templates next to the fields (rather than once per resource) means they are carried along
// when fields are copied between specs, such as when a derived metrics view inherits its parent's dimensions.

// Keys of translatable fields in translation_templates.
const (
	translatableFieldDisplayName = "display_name"
	translatableFieldDescription = "description"
)

// resolveTranslationTemplates resolves the templates in the provided translatable fields with their defaults, in-place.
// It returns the unresolved templates keyed by field name, or nil if none of the fields use templating.
// The description may be nil for specs without a translatable description.
func resolveTranslationTemplates(displayName, description *string) (map[string]string, error) {
	var templates map[string]string
	for field, val := range map[string]*string{translatableFieldDisplayName: displayName, translatableFieldDescription: description} {
		if val == nil || !strings.Contains(*val, "{{") {
			continue
		}
		resolved, err := resolveTranslationTemplate(*val, nil)
		if err != nil {
			return nil, fmt.Errorf("invalid template in %q: %w", field, err)
		}
		if templates == nil {
			templates = make(map[string]string)
		}
		templates[field] = *val
		*val = resolved
	}
	return templates, nil
}

// LocalizeSpec re-resolves the translation templates in a metrics view, explore or canvas spec using the provided messages, in-place.
// Other specs are left as is.
func LocalizeSpec(spec any, messages map[string]string) error {
	switch spec := spec.(type) {
	case *runtimev1.MetricsViewSpec:
		if spec == nil {
			return nil
		}
		err := localizeFields(spec.TranslationTemplates, messages, &spec.DisplayName, &spec.Description)
		if err != nil {
			return err
		}
		for _, d := range spec.Dimensions {
			err := localizeFields(d.TranslationTemplates, messages, &d.DisplayName, &d.Description)
			if err != nil {
				return fmt.Errorf("dimension %q: %w", d.Name, err)
			}
		}
		for _, m := range spec.Measures {
			err := localizeFields(m.TranslationTemplates, messages, &m.DisplayName, &m.Description)
			if err != nil {
				return fmt.Errorf("measure %q: %w", m.Name, err)
			}
		}
	case *runtimev1.ExploreSpec:
		if spec == nil {
			return nil
		}
		return localizeFields(spec.TranslationTemplates, messages, &spec.DisplayName, &spec.Description)
	case *runtimev1.CanvasSpec:
		if spec == nil {
			return nil
		}
		return localizeFields(spec.TranslationTemplates, messages, &spec.DisplayName, nil)
	}
	return nil
}

// localizeFields re-resolves the templates of the provided translatable fields using the provided messages.
func localizeFields(templates, messages map[string]string, displayName, description *string) error {
	for field, tmpl := range templates {
		var dst *string
		switch field {
		case translatableFieldDisplayName:
			dst = displayName
		case translatableFieldDescription:
			dst = description
		}
		if dst == nil {
			continue
		}
		resolved, err := resolveTranslationTemplate(tmpl, messages)
		if err != nil {
			return fmt.Errorf("failed to localize %q: %w", field, err)
		}
		*dst = resolved
	}
	return nil
}

// resolveTranslationTemplate resolves a template in a translatable field using the provided messages.
func resolveTranslationTemplate(tmpl string, messages map[string]string) (string, error) {
	funcMap := newFuncMap("", nil)
	funcMap["t"] = func(key string, def ...string) (string, error) {
		if key == "" {
			return "", errors.New(`"t" requires a message key`)
		}
		if len(def) > 1 {
			return "", errors.New(`"t" takes a message key and an optional default`)
		}
		if msg, ok := messages[key]; ok {
			return msg, nil
		}
		if len(def) == 1 {
			return def[0], nil
		}
		return key, nil
	}

	t, err := template.New("").Funcs(funcMap).Option("missingkey=default").Parse(tmpl)
	if err != nil {
		return "", err
	}
	var res strings.Builder
	err = t.Execute(&res, nil)
	if err != nil {
		return "", err
	}
	return res.String(), nil
}
