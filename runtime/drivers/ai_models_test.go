package drivers

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewAIModels(t *testing.T) {
	cases := []struct {
		name    string
		opts    *AIModelsOptions
		want    *AIModels
		wantErr string
	}{
		{
			name: "fallback model only",
			opts: &AIModelsOptions{FallbackModel: "claude-opus-4-5-20251101", SupportsEffort: true},
			want: &AIModels{
				DefaultModel: "claude-opus-4-5-20251101",
				Models:       []*AIModel{{ID: "claude-opus-4-5-20251101", DisplayName: "claude-opus-4-5-20251101"}},
			},
		},
		{
			// Connectors could set an effort before models could be listed, so the default model keeps sending it.
			name: "configured effort without listed efforts",
			opts: &AIModelsOptions{Model: "gpt-5.2", SupportsEffort: true, Config: &AIModelsConfig{Effort: "Medium"}},
			want: &AIModels{
				DefaultModel: "gpt-5.2",
				Models:       []*AIModel{{ID: "gpt-5.2", DisplayName: "gpt-5.2", DefaultEffort: "medium"}},
			},
		},
		{
			name: "models with names and efforts",
			opts: &AIModelsOptions{
				Model:          "claude-sonnet-5-5",
				SupportsEffort: true,
				Config: &AIModelsConfig{
					Effort: "medium",
					Models: []any{
						"claude-haiku-4-5",
						map[string]any{"id": "claude-sonnet-5-5", "name": "Sonnet", "efforts": []any{"low", "medium", "high"}},
						map[string]any{"id": "claude-opus-5-5", "name": "Opus", "efforts": []any{"high", "MAX"}},
					},
				},
			},
			want: &AIModels{
				DefaultModel: "claude-sonnet-5-5",
				Models: []*AIModel{
					{ID: "claude-haiku-4-5", DisplayName: "claude-haiku-4-5"},
					{ID: "claude-sonnet-5-5", DisplayName: "Sonnet", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "medium"},
					{ID: "claude-opus-5-5", DisplayName: "Opus", Efforts: []string{"high", "max"}, DefaultEffort: "high"},
				},
			},
		},
		{
			name: "default model is the first listed model",
			opts: &AIModelsOptions{
				FallbackModel:  "gpt-5.2",
				SupportsEffort: true,
				Config:         &AIModelsConfig{Models: []any{"gpt-5-mini", map[string]any{"id": "gpt-5.2", "efforts": []any{"none", "low"}}}},
			},
			want: &AIModels{
				DefaultModel: "gpt-5-mini",
				Models: []*AIModel{
					{ID: "gpt-5-mini", DisplayName: "gpt-5-mini"},
					{ID: "gpt-5.2", DisplayName: "gpt-5.2", Efforts: []string{"none", "low"}, DefaultEffort: "none"},
				},
			},
		},
		{
			name: "bedrock models without effort",
			opts: &AIModelsOptions{Config: &AIModelsConfig{Models: []any{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "meta.llama4-maverick-17b-instruct-v1:0"}}},
			want: &AIModels{
				DefaultModel: "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
				Models: []*AIModel{
					{ID: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", DisplayName: "us.anthropic.claude-sonnet-4-5-20250929-v1:0"},
					{ID: "meta.llama4-maverick-17b-instruct-v1:0", DisplayName: "meta.llama4-maverick-17b-instruct-v1:0"},
				},
			},
		},
		{
			name:    "default model not in models",
			opts:    &AIModelsOptions{Model: "claude-opus-5-5", SupportsEffort: true, Config: &AIModelsConfig{Models: []any{"claude-sonnet-5-5"}}},
			wantErr: `model "claude-opus-5-5" must be one of models`,
		},
		{
			name:    "unknown effort",
			opts:    &AIModelsOptions{Model: "claude-opus-5-5", SupportsEffort: true, Config: &AIModelsConfig{Effort: "extreme"}},
			wantErr: `invalid effort "extreme"`,
		},
		{
			name:    "unknown effort in a model entry",
			opts:    &AIModelsOptions{SupportsEffort: true, Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "efforts": []any{"low", "extreme"}}}}},
			wantErr: `unknown effort "extreme"`,
		},
		{
			name:    "effort on a driver without effort support",
			opts:    &AIModelsOptions{Model: "us.anthropic.claude-sonnet-5-5", Config: &AIModelsConfig{Effort: "high"}},
			wantErr: "doesn't support setting an effort",
		},
		{
			name:    "model efforts on a driver without effort support",
			opts:    &AIModelsOptions{Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "efforts": []any{"low"}}}}},
			wantErr: "doesn't support setting an effort",
		},
		{
			name:    "duplicate model",
			opts:    &AIModelsOptions{SupportsEffort: true, Config: &AIModelsConfig{Models: []any{"claude-opus-5-5", "claude-opus-5-5"}}},
			wantErr: "listed twice",
		},
		{
			name:    "duplicate effort",
			opts:    &AIModelsOptions{SupportsEffort: true, Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "efforts": []any{"low", "LOW"}}}}},
			wantErr: "listed twice",
		},
		{
			name:    "unknown key in a model entry",
			opts:    &AIModelsOptions{SupportsEffort: true, Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "effort": "low"}}}},
			wantErr: "invalid models[0]",
		},
		{
			name:    "non-string effort in a model entry",
			opts:    &AIModelsOptions{SupportsEffort: true, Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "efforts": []any{"low", 3}}}}},
			wantErr: "invalid models[0]",
		},
		{
			name:    "no model",
			opts:    &AIModelsOptions{},
			wantErr: "no model configured",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewAIModels(tc.opts)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestAIModelsResolve(t *testing.T) {
	models, err := NewAIModels(&AIModelsOptions{
		Model:          "sonnet",
		SupportsEffort: true,
		Config: &AIModelsConfig{
			Effort: "medium",
			Models: []any{
				map[string]any{"id": "opus", "efforts": []any{"high", "max"}},
				map[string]any{"id": "sonnet", "efforts": []any{"low", "medium", "high"}},
				"haiku",
			},
		},
	})
	require.NoError(t, err)

	cases := []struct {
		model, effort         string
		wantModel, wantEffort string
	}{
		{"", "", "sonnet", "medium"},
		{"", "high", "sonnet", "high"},
		{"opus", "max", "opus", "max"},
		// The model's default effort applies when no effort is chosen, or the model doesn't offer it.
		{"opus", "", "opus", "high"},
		{"opus", "low", "opus", "high"},
		{"haiku", "high", "haiku", ""},
		// A model that isn't offered falls back to the default model.
		{"gpt-5.2", "high", "sonnet", "high"},
	}
	for _, tc := range cases {
		model, effort := models.Resolve(tc.model, tc.effort)
		require.Equal(t, tc.wantModel, model, "model for %q/%q", tc.model, tc.effort)
		require.Equal(t, tc.wantEffort, effort, "effort for %q/%q", tc.model, tc.effort)
	}
}
