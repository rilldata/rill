package drivers

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mitchellh/mapstructure"
)

// AI effort levels, from the least to the most reasoning.
// Effort controls how much a model reasons before answering; each model supports a subset of the levels.
const (
	AIEffortNone    = "none"
	AIEffortMinimal = "minimal"
	AIEffortLow     = "low"
	AIEffortMedium  = "medium"
	AIEffortHigh    = "high"
	AIEffortXHigh   = "xhigh"
	AIEffortMax     = "max"
)

// aiEffortLevels lists the valid effort levels.
var aiEffortLevels = []string{AIEffortNone, AIEffortMinimal, AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}

// AIModels describes the models an AI connector offers in AI chat, and the effort levels people can choose for each.
// The connector's configuration is the only source: Rill doesn't know which models exist or which efforts they support.
type AIModels struct {
	// DefaultModel is the ID of the model used when people don't choose one.
	DefaultModel string
	// Models lists the models people can choose from. It always includes the default model.
	Models []*AIModel
}

// AIModel describes a model offered in AI chat.
type AIModel struct {
	// ID is the model ID sent to the provider.
	ID string
	// DisplayName is the name shown in AI chat. It defaults to the ID.
	DisplayName string
	// Efforts lists the effort levels people can choose for the model, in the order the connector lists them.
	// It is empty if the connector doesn't list any for the model.
	Efforts []string
	// DefaultEffort is the effort completions send when people don't choose one.
	// It is empty if completions send no effort, so the provider's default applies.
	DefaultEffort string
}

// Model returns the offered model with the given ID.
func (m *AIModels) Model(id string) (*AIModel, bool) {
	for _, mdl := range m.Models {
		if mdl.ID == id {
			return mdl, true
		}
	}
	return nil, false
}

// Resolve returns the model and effort a completion uses for a model and effort chosen for a conversation.
// A model that isn't offered resolves to the default model,
// and an effort the model doesn't offer resolves to the model's DefaultEffort.
func (m *AIModels) Resolve(model, effort string) (string, string) {
	mdl, ok := m.Model(model)
	if !ok {
		mdl, ok = m.Model(m.DefaultModel)
		if !ok {
			return m.DefaultModel, ""
		}
	}
	if slices.Contains(mdl.Efforts, effort) {
		return mdl.ID, effort
	}
	return mdl.ID, mdl.DefaultEffort
}

// AIModelsConfig holds the connector properties that control the models and effort levels offered in AI chat.
// AI drivers embed it in their config properties with `mapstructure:",squash"`.
type AIModelsConfig struct {
	// Effort is the default effort.
	Effort string `mapstructure:"effort"`
	// Models lists the models people can choose from.
	// Each entry is either a model ID, or a map with an `id` and optional `name` and `efforts`.
	Models []any `mapstructure:"models"`
}

// AIModelsOptions provides the inputs for NewAIModels.
type AIModelsOptions struct {
	// Model is the connector's configured default model. It may be empty.
	Model string
	// FallbackModel is the driver's default model, used when neither Model nor the models list is set.
	FallbackModel string
	// SupportsEffort is false for drivers that can't send an effort to the provider.
	SupportsEffort bool
	// Config is the connector's configuration.
	Config *AIModelsConfig
}

// NewAIModels builds the models an AI connector offers from its configuration.
// It returns an error for an invalid configuration, so drivers can call it when they open the connector.
func NewAIModels(opts *AIModelsOptions) (*AIModels, error) {
	cfg := opts.Config
	if cfg == nil {
		cfg = &AIModelsConfig{}
	}

	effort := strings.ToLower(strings.TrimSpace(cfg.Effort))
	if effort != "" && !slices.Contains(aiEffortLevels, effort) {
		return nil, fmt.Errorf("invalid effort %q: must be one of %s", cfg.Effort, strings.Join(aiEffortLevels, ", "))
	}
	if effort != "" && !opts.SupportsEffort {
		return nil, errors.New("this connector doesn't support setting an effort")
	}

	res := &AIModels{DefaultModel: opts.Model}
	for i, v := range cfg.Models {
		mdl, err := parseAIModel(v)
		if err != nil {
			return nil, fmt.Errorf("invalid models[%d]: %w", i, err)
		}
		if _, ok := res.Model(mdl.ID); ok {
			return nil, fmt.Errorf("model %q is listed twice in models", mdl.ID)
		}
		if len(mdl.Efforts) > 0 && !opts.SupportsEffort {
			return nil, fmt.Errorf("model %q: this connector doesn't support setting an effort", mdl.ID)
		}
		res.Models = append(res.Models, mdl)
	}

	// Resolve the default model.
	switch {
	case res.DefaultModel != "" && len(res.Models) > 0:
		if _, ok := res.Model(res.DefaultModel); !ok {
			return nil, fmt.Errorf("model %q must be one of models", res.DefaultModel)
		}
	case len(res.Models) > 0:
		res.DefaultModel = res.Models[0].ID
	case res.DefaultModel == "":
		res.DefaultModel = opts.FallbackModel
	}
	if res.DefaultModel == "" {
		return nil, errors.New("no model configured")
	}
	if len(res.Models) == 0 {
		res.Models = []*AIModel{{ID: res.DefaultModel, DisplayName: res.DefaultModel}}
	}

	// The default effort is the connector's effort if the model offers it, else the model's first listed effort.
	for _, mdl := range res.Models {
		switch {
		case len(mdl.Efforts) == 0:
			// The default model sends the connector's effort even without listed efforts, as connectors did before models could be listed.
			if mdl.ID == res.DefaultModel {
				mdl.DefaultEffort = effort
			}
		case slices.Contains(mdl.Efforts, effort):
			mdl.DefaultEffort = effort
		default:
			mdl.DefaultEffort = mdl.Efforts[0]
		}
	}

	return res, nil
}

// parseAIModel parses an entry of the models connector property: a model ID, or a map with an id, name and efforts.
func parseAIModel(v any) (*AIModel, error) {
	var raw struct {
		ID      string   `mapstructure:"id"`
		Name    string   `mapstructure:"name"`
		Efforts []string `mapstructure:"efforts"`
	}
	switch v := v.(type) {
	case string:
		raw.ID = v
	case map[string]any:
		dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{ErrorUnused: true, Result: &raw})
		if err != nil {
			return nil, err
		}
		if err := dec.Decode(v); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("expected a model ID or a map with an id, got %T", v)
	}

	mdl := &AIModel{ID: strings.TrimSpace(raw.ID), DisplayName: strings.TrimSpace(raw.Name)}
	if mdl.ID == "" {
		return nil, errors.New("missing model ID")
	}
	if mdl.DisplayName == "" {
		mdl.DisplayName = mdl.ID
	}
	for _, l := range raw.Efforts {
		l = strings.ToLower(strings.TrimSpace(l))
		if !slices.Contains(aiEffortLevels, l) {
			return nil, fmt.Errorf("unknown effort %q: must be one of %s", l, strings.Join(aiEffortLevels, ", "))
		}
		if slices.Contains(mdl.Efforts, l) {
			return nil, fmt.Errorf("effort %q is listed twice", l)
		}
		mdl.Efforts = append(mdl.Efforts, l)
	}
	return mdl, nil
}
