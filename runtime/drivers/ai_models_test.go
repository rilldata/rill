package drivers

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewAIModels(t *testing.T) {
	full := []string{"low", "medium", "high", "xhigh", "max"}
	cases := []struct {
		name    string
		opts    *AIModelsOptions
		want    *AIModels
		wantErr string
	}{
		{
			name: "fallback model only",
			opts: &AIModelsOptions{Provider: "claude", FallbackModel: "claude-opus-4-5-20251101", SupportsEffort: true},
			want: &AIModels{
				DefaultModel: "claude-opus-4-5-20251101",
				Models: []*AIModel{
					{ID: "claude-opus-4-5-20251101", DisplayName: "Claude Opus 4.5", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "high"},
				},
			},
		},
		{
			name: "models with names and efforts from the catalog",
			opts: &AIModelsOptions{
				Provider:       "claude",
				Model:          "claude-sonnet-5-5",
				SupportsEffort: true,
				Config: &AIModelsConfig{
					Effort: "medium",
					Models: []any{"claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-4-5"},
				},
			},
			want: &AIModels{
				DefaultModel: "claude-sonnet-5-5",
				Models: []*AIModel{
					{ID: "claude-opus-5-5", DisplayName: "Claude Opus 5.5", Efforts: full, DefaultEffort: "medium", sendDefaultEffort: true},
					{ID: "claude-sonnet-5-5", DisplayName: "Claude Sonnet 5.5", Efforts: full, DefaultEffort: "medium", sendDefaultEffort: true},
					{ID: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5"},
				},
			},
		},
		{
			name: "default model is the first listed model",
			opts: &AIModelsOptions{
				Provider:       "openai",
				FallbackModel:  "gpt-5.2",
				SupportsEffort: true,
				Config:         &AIModelsConfig{Models: []any{"gpt-5-mini", "gpt-5.2"}},
			},
			want: &AIModels{
				DefaultModel: "gpt-5-mini",
				Models: []*AIModel{
					{ID: "gpt-5-mini", DisplayName: "GPT-5 mini", Efforts: []string{"minimal", "low", "medium", "high"}, DefaultEffort: "medium"},
					{ID: "gpt-5.2", DisplayName: "GPT-5.2", Efforts: []string{"none", "low", "medium", "high", "xhigh"}, DefaultEffort: "none"},
				},
			},
		},
		{
			name: "declared names and efforts, capped",
			opts: &AIModelsOptions{
				Provider:       "openai",
				Model:          "analytics-default",
				SupportsEffort: true,
				Config: &AIModelsConfig{
					Efforts: []string{"high", "LOW", "medium"},
					Models: []any{
						map[string]any{"id": "analytics-default", "name": "Analytics", "efforts": []any{"max", "low", "high"}},
						map[string]any{"id": "internal-small"},
					},
				},
			},
			want: &AIModels{
				DefaultModel: "analytics-default",
				Models: []*AIModel{
					{ID: "analytics-default", DisplayName: "Analytics", Efforts: []string{"low", "high"}, DefaultEffort: "low", sendDefaultEffort: true},
					{ID: "internal-small", DisplayName: "internal-small"},
				},
			},
		},
		{
			// Connectors set an effort for any model before models were listed, so an unknown default model keeps it.
			name: "unknown default model keeps the configured effort",
			opts: &AIModelsOptions{Provider: "openai", Model: "my-azure-deployment", SupportsEffort: true, Config: &AIModelsConfig{Effort: "medium"}},
			want: &AIModels{
				DefaultModel: "my-azure-deployment",
				Models: []*AIModel{
					{ID: "my-azure-deployment", DisplayName: "my-azure-deployment", Efforts: []string{"medium"}, DefaultEffort: "medium", sendDefaultEffort: true},
				},
			},
		},
		{
			name: "driver's fallback effort is the default",
			opts: &AIModelsOptions{Provider: "gemini", FallbackModel: "gemini-3-flash-preview", FallbackEffort: "low", SupportsEffort: true},
			want: &AIModels{
				DefaultModel: "gemini-3-flash-preview",
				Models: []*AIModel{
					{ID: "gemini-3-flash-preview", DisplayName: "Gemini 3 Flash", Efforts: []string{"minimal", "low", "medium", "high"}, DefaultEffort: "low"},
				},
			},
		},
		{
			// The cap rules out the driver's low fallback, so the shown default is sent rather than left to the driver.
			name: "capped efforts send the shown default",
			opts: &AIModelsOptions{
				Provider:       "gemini",
				FallbackModel:  "gemini-3-flash-preview",
				FallbackEffort: "low",
				SupportsEffort: true,
				Config:         &AIModelsConfig{Efforts: []string{"medium", "high"}},
			},
			want: &AIModels{
				DefaultModel: "gemini-3-flash-preview",
				Models: []*AIModel{
					{ID: "gemini-3-flash-preview", DisplayName: "Gemini 3 Flash", Efforts: []string{"medium", "high"}, DefaultEffort: "high", sendDefaultEffort: true},
				},
			},
		},
		{
			name: "declared empty efforts",
			opts: &AIModelsOptions{
				Provider:       "claude",
				SupportsEffort: true,
				Config:         &AIModelsConfig{Models: []any{map[string]any{"id": "claude-sonnet-5-5", "efforts": []any{}}}},
			},
			want: &AIModels{
				DefaultModel: "claude-sonnet-5-5",
				Models: []*AIModel{
					{ID: "claude-sonnet-5-5", DisplayName: "Claude Sonnet 5.5", Efforts: []string{}},
				},
			},
		},
		{
			name: "bedrock names Claude models but offers no effort",
			opts: &AIModelsOptions{
				Provider: "bedrock",
				Config:   &AIModelsConfig{Models: []any{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", "meta.llama4-maverick-17b-instruct-v1:0"}},
			},
			want: &AIModels{
				DefaultModel: "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
				Models: []*AIModel{
					{ID: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", DisplayName: "Claude Sonnet 4.5"},
					{ID: "meta.llama4-maverick-17b-instruct-v1:0", DisplayName: "meta.llama4-maverick-17b-instruct-v1:0"},
				},
			},
		},
		{
			name:    "default model not in models",
			opts:    &AIModelsOptions{Provider: "claude", Model: "claude-opus-5-5", SupportsEffort: true, Config: &AIModelsConfig{Models: []any{"claude-sonnet-5-5"}}},
			wantErr: `model "claude-opus-5-5" must be one of models`,
		},
		{
			name:    "effort not supported by the default model",
			opts:    &AIModelsOptions{Provider: "openai", Model: "gpt-5.2", SupportsEffort: true, Config: &AIModelsConfig{Effort: "minimal"}},
			wantErr: `effort "minimal" is not available for model "gpt-5.2"`,
		},
		{
			name:    "unknown effort",
			opts:    &AIModelsOptions{Provider: "claude", Model: "claude-opus-5-5", SupportsEffort: true, Config: &AIModelsConfig{Effort: "extreme"}},
			wantErr: `invalid effort "extreme"`,
		},
		{
			name:    "effort outside the cap",
			opts:    &AIModelsOptions{Provider: "claude", Model: "claude-opus-5-5", SupportsEffort: true, Config: &AIModelsConfig{Effort: "max", Efforts: []string{"low", "high"}}},
			wantErr: `effort "max" must be one of efforts`,
		},
		{
			name:    "effort on a driver without effort support",
			opts:    &AIModelsOptions{Provider: "bedrock", Model: "us.anthropic.claude-sonnet-5-5", Config: &AIModelsConfig{Effort: "high"}},
			wantErr: "doesn't support setting an effort",
		},
		{
			name:    "duplicate model",
			opts:    &AIModelsOptions{Provider: "claude", SupportsEffort: true, Config: &AIModelsConfig{Models: []any{"claude-opus-5-5", "claude-opus-5-5"}}},
			wantErr: "listed twice",
		},
		{
			name:    "unknown key in a model entry",
			opts:    &AIModelsOptions{Provider: "claude", SupportsEffort: true, Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "effort": "low"}}}},
			wantErr: "invalid models[0]",
		},
		{
			name:    "non-string effort in a model entry",
			opts:    &AIModelsOptions{Provider: "claude", SupportsEffort: true, Config: &AIModelsConfig{Models: []any{map[string]any{"id": "x", "efforts": []any{"low", 3}}}}},
			wantErr: "invalid models[0]",
		},
		{
			name:    "no model",
			opts:    &AIModelsOptions{Provider: "bedrock"},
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

func TestAIModelsValidateAndResolve(t *testing.T) {
	models, err := NewAIModels(&AIModelsOptions{
		Provider:       "claude",
		Model:          "claude-sonnet-5-5",
		SupportsEffort: true,
		Config: &AIModelsConfig{
			Effort: "medium",
			Models: []any{"claude-opus-4-6", "claude-sonnet-5-5", "claude-haiku-4-5"},
		},
	})
	require.NoError(t, err)

	// Validate accepts offered models and their efforts; empty values mean the defaults.
	require.NoError(t, models.Validate("", ""))
	require.NoError(t, models.Validate("", "xhigh"))
	require.NoError(t, models.Validate("claude-opus-4-6", "max"))
	require.NoError(t, models.Validate("claude-haiku-4-5", ""))
	require.ErrorContains(t, models.Validate("claude-opus-5-5", ""), "not offered")
	require.ErrorContains(t, models.Validate("claude-opus-4-6", "xhigh"), "not available")
	require.ErrorContains(t, models.Validate("claude-haiku-4-5", "low"), "no effort setting")

	// Resolve never fails: it falls back to the defaults.
	cases := []struct {
		model, effort         string
		wantModel, wantEffort string
	}{
		{"", "", "claude-sonnet-5-5", "medium"},
		{"claude-opus-4-6", "max", "claude-opus-4-6", "max"},
		{"claude-opus-4-6", "", "claude-opus-4-6", "medium"},
		{"claude-opus-4-6", "xhigh", "claude-opus-4-6", "medium"},
		{"claude-haiku-4-5", "high", "claude-haiku-4-5", ""},
		{"claude-opus-5-5", "high", "claude-sonnet-5-5", "high"},
	}
	for _, tc := range cases {
		model, effort := models.Resolve(tc.model, tc.effort)
		require.Equal(t, tc.wantModel, model, "model for %q/%q", tc.model, tc.effort)
		require.Equal(t, tc.wantEffort, effort, "effort for %q/%q", tc.model, tc.effort)
	}

	// Without a configured effort, the model's own default applies, so no effort is sent.
	models, err = NewAIModels(&AIModelsOptions{Provider: "claude", Model: "claude-opus-5-5", SupportsEffort: true})
	require.NoError(t, err)
	model, effort := models.Resolve("", "")
	require.Equal(t, "claude-opus-5-5", model)
	require.Empty(t, effort)

	// When a cap rules out the model's own default, the shown default is sent.
	models, err = NewAIModels(&AIModelsOptions{
		Provider:       "claude",
		Model:          "claude-sonnet-5-5",
		SupportsEffort: true,
		Config:         &AIModelsConfig{Efforts: []string{"low", "medium"}},
	})
	require.NoError(t, err)
	sonnet, _ := models.Model("claude-sonnet-5-5")
	require.Equal(t, "medium", sonnet.DefaultEffort)
	model, effort = models.Resolve("", "")
	require.Equal(t, "claude-sonnet-5-5", model)
	require.Equal(t, "medium", effort)
}

func TestLookupKnownAIModel(t *testing.T) {
	cases := []struct {
		provider, id string
		wantName     string
	}{
		{"claude", "claude-opus-4-5-20251101", "Claude Opus 4.5"},
		{"claude", "claude-opus-4-5@20251101", "Claude Opus 4.5"},
		{"claude", "CLAUDE-SONNET-5-5", "Claude Sonnet 5.5"},
		{"openai", "gpt-5.2-2025-12-11", "GPT-5.2"},
		{"gemini", "gemini-3.1-pro-preview", "Gemini 3.1 Pro"},
		{"bedrock", "global.anthropic.claude-haiku-5-5", "Claude Haiku 5.5"},
		{"bedrock", "us-gov.anthropic.claude-opus-4-6-v1:0", "Claude Opus 4.6"},
		{"bedrock", "anthropic.claude-sonnet-4-6", "Claude Sonnet 4.6"},
		{"bedrock", "meta.llama4-maverick-17b-instruct-v1:0", ""},
		{"openai", "claude-sonnet-5-5", ""},
		{"mock", "claude-sonnet-5-5", ""},
	}
	for _, tc := range cases {
		m, ok := lookupKnownAIModel(tc.provider, tc.id)
		require.Equal(t, tc.wantName != "", ok, "%s/%s", tc.provider, tc.id)
		require.Equal(t, tc.wantName, m.name, "%s/%s", tc.provider, tc.id)
	}
}
