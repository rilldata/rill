package parser

import (
	"context"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/stretchr/testify/require"
)

func TestTranslation(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		// Valid translations
		`locales/es.json`:    `{"adtech_avg_bid_floor": "Precio mínimo medio", "adtech_impressions": "Impresiones"}`,
		`locales/pt-BR.json`: `{}`,
		// Ignored: JSON files outside the locales directory, or nested inside it
		`data/es.json`:           `not a translation`,
		`locales/nested/fr.json`: `not a translation`,
		`locales/README.md`:      `not a translation`,
		// Invalid: not a JSON object
		`locales/de.json`: `["not", "an", "object"]`,
		`locales/fr.json`: `null`,
		// Invalid: nested values are not supported
		`locales/it.json`: `{"adtech": {"avg_bid_floor": "Prezzo minimo medio"}}`,
		// Invalid: empty message key
		`locales/nl.json`: `{"": "Leeg"}`,
		// Invalid: the file name is not a locale
		`locales/not_a_locale.json`: `{}`,
	})

	resources := []*Resource{
		{
			Name:  ResourceName{Kind: ResourceKindTranslation, Name: "es"},
			Paths: []string{"/locales/es.json"},
			TranslationSpec: &runtimev1.TranslationSpec{
				Messages: map[string]string{
					"adtech_avg_bid_floor": "Precio mínimo medio",
					"adtech_impressions":   "Impresiones",
				},
			},
		},
		{
			Name:            ResourceName{Kind: ResourceKindTranslation, Name: "pt-BR"},
			Paths:           []string{"/locales/pt-BR.json"},
			TranslationSpec: &runtimev1.TranslationSpec{Messages: map[string]string{}},
		},
	}
	perrors := []*runtimev1.ParseError{
		{FilePath: "/locales/de.json", Message: "invalid JSON"},
		{FilePath: "/locales/fr.json", Message: "must contain a JSON object"},
		{FilePath: "/locales/it.json", Message: `invalid value for message "adtech": expected a string`},
		{FilePath: "/locales/nl.json", Message: "message keys must not be empty"},
		{FilePath: "/locales/not_a_locale.json", Message: `invalid locale "not_a_locale"`},
	}

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)
	requireResourcesAndErrors(t, p, resources, perrors)

	require.False(t, p.IsSkippable("/locales/es.json"))
	require.True(t, p.IsSkippable("/data/es.json"))

	// Incremental reparse: edit a translation
	putRepo(t, repo, map[string]string{
		`locales/es.json`: `{"adtech_avg_bid_floor": "Precio mínimo promedio"}`,
	})
	diff, err := p.Reparse(ctx, []string{"/locales/es.json"})
	require.NoError(t, err)
	require.Equal(t, []ResourceName{{Kind: ResourceKindTranslation, Name: "es"}}, diff.Modified)
	require.Equal(t, map[string]string{"adtech_avg_bid_floor": "Precio mínimo promedio"}, p.Resources[ResourceName{Kind: ResourceKindTranslation, Name: "es"}.Normalized()].TranslationSpec.Messages)

	// Incremental reparse: add a translation
	putRepo(t, repo, map[string]string{
		`locales/ja.json`: `{"adtech_avg_bid_floor": "平均入札下限"}`,
	})
	diff, err = p.Reparse(ctx, []string{"/locales/ja.json"})
	require.NoError(t, err)
	require.Equal(t, []ResourceName{{Kind: ResourceKindTranslation, Name: "ja"}}, diff.Added)

	// Incremental reparse: delete a translation
	deleteRepo(t, repo, "/locales/es.json")
	diff, err = p.Reparse(ctx, []string{"/locales/es.json"})
	require.NoError(t, err)
	require.Equal(t, []ResourceName{{Kind: ResourceKindTranslation, Name: "es"}}, diff.Deleted)
}

func TestTranslationTemplates(t *testing.T) {
	ctx := context.Background()
	repo := makeRepo(t, map[string]string{
		`rill.yaml`: ``,
		`metrics/mv1.yaml`: `
type: metrics_view
version: 1
model: m1
display_name: '{{ t "mv_display_name" "Ad Bids" }}'
description: Not templated
dimensions:
- column: publisher
  display_name: '{{ t "publisher" }}'
  description: '{{ t "publisher_description" "The publisher" }} (raw)'
- column: domain
  description: 'Literal {{ braces }} without "t"'
measures:
- name: avg_bid_floor
  expression: AVG(bid_floor)
  display_name: '{{ t "avg_bid_floor" "Avg Bid Floor" }}'
- name: bids
  expression: COUNT(*)
  display_name: '{{ t "bids" "{}" | mustFromJson | len }} bids'
`,
		// A metrics view without a version emits an explore that copies its display name and description.
		`metrics/mv2.yaml`: `
type: metrics_view
model: m1
display_name: '{{ t "mv2" "Legacy" }}'
measures:
- expression: COUNT(*)
`,
		`explores/e1.yaml`: `
type: explore
metrics_view: mv1
display_name: '{{ t "e1" "Explore" }}'
description: '{{ t "e1_description" "Explore description" }}'
`,
		`canvases/c1.yaml`: `
type: canvas
display_name: '{{ t "c1" "Canvas" }}'
rows: []
`,
		// Invalid: "t" requires a key
		`explores/e2.yaml`: `
type: explore
metrics_view: mv1
display_name: '{{ t }}'
`,
		// Invalid: only "t" and an allowlist of deterministic Sprig functions are available in translatable fields
		`explores/e3.yaml`: `
type: explore
metrics_view: mv1
display_name: '{{ t "date" "2026-01-01" | date "2006-01-02" }}'
`,
	})

	p, err := Parse(ctx, repo, "", "", "duckdb", true)
	require.NoError(t, err)

	require.Len(t, p.Errors, 2)
	errs := map[string]string{}
	for _, e := range p.Errors {
		errs[e.FilePath] = e.Message
	}
	require.Contains(t, errs["/explores/e2.yaml"], `invalid template in "display_name"`)
	require.Contains(t, errs["/explores/e3.yaml"], `function "date" not defined`)

	// The fields hold the templates resolved with their defaults, and the unresolved templates are kept alongside.
	mv := p.Resources[ResourceName{Kind: ResourceKindMetricsView, Name: "mv1"}.Normalized()].MetricsViewSpec
	require.Equal(t, "Ad Bids", mv.DisplayName)
	require.Equal(t, "Not templated", mv.Description)
	require.Equal(t, map[string]string{"display_name": `{{ t "mv_display_name" "Ad Bids" }}`}, mv.TranslationTemplates)
	require.Equal(t, "publisher", mv.Dimensions[0].DisplayName)
	require.Equal(t, "The publisher (raw)", mv.Dimensions[0].Description)
	require.Equal(t, map[string]string{
		"display_name": `{{ t "publisher" }}`,
		"description":  `{{ t "publisher_description" "The publisher" }} (raw)`,
	}, mv.Dimensions[0].TranslationTemplates)
	// Values that don't call "t" are literal text, even if they contain "{{".
	require.Equal(t, "Domain", mv.Dimensions[1].DisplayName)
	require.Equal(t, `Literal {{ braces }} without "t"`, mv.Dimensions[1].Description)
	require.Nil(t, mv.Dimensions[1].TranslationTemplates)
	require.Equal(t, "Avg Bid Floor", mv.Measures[0].DisplayName)
	require.Equal(t, map[string]string{"display_name": `{{ t "avg_bid_floor" "Avg Bid Floor" }}`}, mv.Measures[0].TranslationTemplates)

	e2 := p.Resources[ResourceName{Kind: ResourceKindExplore, Name: "mv2"}.Normalized()].ExploreSpec
	require.Equal(t, "Legacy", e2.DisplayName)
	require.Equal(t, map[string]string{"display_name": `{{ t "mv2" "Legacy" }}`}, e2.TranslationTemplates)

	e1 := p.Resources[ResourceName{Kind: ResourceKindExplore, Name: "e1"}.Normalized()].ExploreSpec
	require.Equal(t, "Explore", e1.DisplayName)
	require.Equal(t, "Explore description", e1.Description)
	require.Len(t, e1.TranslationTemplates, 2)

	c1 := p.Resources[ResourceName{Kind: ResourceKindCanvas, Name: "c1"}.Normalized()].CanvasSpec
	require.Equal(t, "Canvas", c1.DisplayName)
	require.Equal(t, map[string]string{"display_name": `{{ t "c1" "Canvas" }}`}, c1.TranslationTemplates)

	// Localizing re-resolves the templates with the messages, falling back to the defaults, or to the keys.
	// A field whose template fails with its message keeps its default.
	require.Equal(t, "0 bids", mv.Measures[1].DisplayName)
	LocalizeSpec(mv, map[string]string{"mv_display_name": "Pujas", "publisher_description": "El editor", "bids": "not json"})
	require.Equal(t, "Pujas", mv.DisplayName)
	require.Equal(t, "Not templated", mv.Description)
	require.Equal(t, "publisher", mv.Dimensions[0].DisplayName)
	require.Equal(t, "El editor (raw)", mv.Dimensions[0].Description)
	require.Equal(t, "Domain", mv.Dimensions[1].DisplayName)
	require.Equal(t, "Avg Bid Floor", mv.Measures[0].DisplayName)
	require.Equal(t, "0 bids", mv.Measures[1].DisplayName)

	LocalizeSpec(c1, map[string]string{"c1": "Lienzo"})
	require.Equal(t, "Lienzo", c1.DisplayName)
}
