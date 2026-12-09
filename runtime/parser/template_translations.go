package parser

import (
	"errors"
	"fmt"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/Masterminds/sprig/v3"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// Translatable fields are user-facing strings, such as display names and descriptions, that can be localized with the project's translations:
//
//	display_name: '{{ t "adtech_avg_bid_floor" "Avg Bid Floor" }}'
//
// The "t" function takes a message key and an optional default.
// It returns the message for the key in the request's locale, falling back to the default, or to the key if there is no default.
// A field is a template only if it calls "t"; other values, including ones with "{{", are literal text.
// Apart from "t", translatable fields support a small allowlist of Sprig string helpers (see translationFuncNames).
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
	fields := []struct {
		name string
		val  *string
	}{
		{translatableFieldDisplayName, displayName},
		{translatableFieldDescription, description},
	}
	for _, f := range fields {
		if f.val == nil || !isTranslationTemplate(*f.val) {
			continue
		}
		resolved, err := resolveTranslationTemplate(*f.val, nil)
		if err != nil {
			return nil, fmt.Errorf("invalid template in %q: %w", f.name, err)
		}
		if templates == nil {
			templates = make(map[string]string)
		}
		templates[f.name] = *f.val
		*f.val = resolved
	}
	return templates, nil
}

// isTranslationTemplate returns true if a translatable field's value is a template that calls the "t" function.
// Other values, including ones with "{{" that don't call "t", are literal text,
// which keeps display names and descriptions written before translations were supported working as is.
func isTranslationTemplate(val string) bool {
	if !strings.Contains(val, "{{") {
		return false
	}
	tree := parse.New("")
	tree.Mode = parse.SkipFuncCheck
	_, err := tree.Parse(val, "", "", make(map[string]*parse.Tree))
	if err != nil {
		return false
	}
	return callsTranslationFunc(tree.Root)
}

// callsTranslationFunc returns true if the template node or any of its children reference the "t" function.
func callsTranslationFunc(node parse.Node) bool {
	switch n := node.(type) {
	case *parse.IdentifierNode:
		return n.Ident == "t"
	case *parse.ListNode:
		if n == nil {
			return false
		}
		for _, c := range n.Nodes {
			if callsTranslationFunc(c) {
				return true
			}
		}
	case *parse.ActionNode:
		return callsTranslationFunc(n.Pipe)
	case *parse.PipeNode:
		if n == nil {
			return false
		}
		for _, c := range n.Cmds {
			if callsTranslationFunc(c) {
				return true
			}
		}
	case *parse.CommandNode:
		for _, c := range n.Args {
			if callsTranslationFunc(c) {
				return true
			}
		}
	case *parse.IfNode:
		return callsTranslationFunc(n.Pipe) || callsTranslationFunc(n.List) || callsTranslationFunc(n.ElseList)
	case *parse.RangeNode:
		return callsTranslationFunc(n.Pipe) || callsTranslationFunc(n.List) || callsTranslationFunc(n.ElseList)
	case *parse.WithNode:
		return callsTranslationFunc(n.Pipe) || callsTranslationFunc(n.List) || callsTranslationFunc(n.ElseList)
	}
	return false
}

// LocalizeSpec re-resolves the translation templates in a metrics view, explore or canvas spec using the provided messages, in-place.
// Other specs are left as is.
// A field whose template fails to resolve with the messages keeps its default,
// so a bad message only affects the field that uses it.
func LocalizeSpec(spec any, messages map[string]string) {
	switch spec := spec.(type) {
	case *runtimev1.MetricsViewSpec:
		if spec == nil {
			return
		}
		localizeFields(spec.TranslationTemplates, messages, &spec.DisplayName, &spec.Description)
		for _, d := range spec.Dimensions {
			localizeFields(d.TranslationTemplates, messages, &d.DisplayName, &d.Description)
		}
		for _, m := range spec.Measures {
			localizeFields(m.TranslationTemplates, messages, &m.DisplayName, &m.Description)
		}
	case *runtimev1.ExploreSpec:
		if spec == nil {
			return
		}
		localizeFields(spec.TranslationTemplates, messages, &spec.DisplayName, &spec.Description)
	case *runtimev1.CanvasSpec:
		if spec == nil {
			return
		}
		localizeFields(spec.TranslationTemplates, messages, &spec.DisplayName, nil)
	}
}

// localizeFields re-resolves the templates of the provided translatable fields using the provided messages.
// Fields whose template fails to resolve keep their current value.
func localizeFields(templates, messages map[string]string, displayName, description *string) {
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
			continue
		}
		*dst = resolved
	}
}

// resolveTranslationTemplate resolves a template in a translatable field using the provided messages.
func resolveTranslationTemplate(tmpl string, messages map[string]string) (string, error) {
	funcMap := translationFuncMap()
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

// translationFuncNames are the Sprig functions available in translatable fields apart from "t".
// It's an allowlist of string helpers because templates are resolved with their defaults once at parse time,
// so a function that isn't deterministic would make the default and localized text diverge;
// for example, Sprig's "date" formats the current time when passed a string.
var translationFuncNames = []string{
	"upper", "lower", "title", "untitle", "trim", "trimPrefix", "trimSuffix", "trunc", "abbrev", "nospace",
	"replace", "repeat", "substr", "cat", "quote", "squote", "contains", "hasPrefix", "hasSuffix",
	"default", "empty", "coalesce", "ternary", "toString",
	"toJson", "mustToJson", "fromJson", "mustFromJson",
}

// translationFuncMap returns the functions available in translatable fields apart from "t".
func translationFuncMap() template.FuncMap {
	sprigFuncs := sprig.TxtFuncMap()
	funcMap := make(template.FuncMap, len(translationFuncNames)+1)
	for _, name := range translationFuncNames {
		funcMap[name] = sprigFuncs[name]
	}
	return funcMap
}
