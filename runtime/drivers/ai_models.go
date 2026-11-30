package drivers

import (
	"errors"
	"fmt"
	"regexp"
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

// aiEffortLevels lists the effort levels in order, from the least to the most reasoning.
var aiEffortLevels = []string{AIEffortNone, AIEffortMinimal, AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}

// AIModels describes the models an AI connector offers in AI chat, and the effort levels people can choose for each.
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
	// DisplayName is a human-friendly name for the model.
	DisplayName string
	// Efforts lists the effort levels people can choose for the model, from the least to the most reasoning.
	// It is empty if the model has no effort setting (or the connector doesn't let people change it).
	Efforts []string
	// DefaultEffort is the effort the model uses when people don't choose one.
	// It is empty if the model has no effort setting.
	DefaultEffort string
	// sendDefaultEffort is true if completions must send DefaultEffort to get it,
	// because the connector configured it or the driver applies a different effort when it sends none.
	sendDefaultEffort bool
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

// Validate checks that a model and effort requested for a conversation are offered.
// Empty values are valid and mean the defaults.
func (m *AIModels) Validate(model, effort string) error {
	if model == "" {
		model = m.DefaultModel
	}
	mdl, ok := m.Model(model)
	if !ok {
		return fmt.Errorf("model %q is not offered by the AI connector", model)
	}
	if effort != "" && !slices.Contains(mdl.Efforts, effort) {
		if len(mdl.Efforts) == 0 {
			return fmt.Errorf("model %q has no effort setting", model)
		}
		return fmt.Errorf("effort %q is not available for model %q (available: %s)", effort, model, strings.Join(mdl.Efforts, ", "))
	}
	return nil
}

// Resolve returns the model and effort a completion should use for a model and effort chosen for a conversation.
// Unlike Validate, it never fails: a model that is no longer offered resolves to the default model,
// and an effort the model doesn't support resolves to the model's DefaultEffort, which is the level AI chat shows.
// The returned effort is empty when the driver applies DefaultEffort without sending one,
// so requests for connectors that don't configure an effort stay as they were.
func (m *AIModels) Resolve(model, effort string) (string, string) {
	mdl, ok := m.Model(model)
	if !ok {
		mdl, ok = m.Model(m.DefaultModel)
		if !ok {
			return m.DefaultModel, ""
		}
	}
	if effort != "" && slices.Contains(mdl.Efforts, effort) {
		return mdl.ID, effort
	}
	if mdl.sendDefaultEffort {
		return mdl.ID, mdl.DefaultEffort
	}
	return mdl.ID, ""
}

// AIModelsConfig holds the connector properties that control the models and effort levels offered in AI chat.
// AI drivers embed it in their config properties with `mapstructure:",squash"`.
type AIModelsConfig struct {
	// Effort is the default effort.
	Effort string `mapstructure:"effort"`
	// Models lists the models people can choose from.
	// Each entry is either a model ID, or a map with an `id` and optional `name` and `efforts`.
	Models []any `mapstructure:"models"`
	// Efforts optionally caps the effort levels people can choose.
	Efforts []string `mapstructure:"efforts"`
}

// AIModelsOptions provides the inputs for NewAIModels.
type AIModelsOptions struct {
	// Provider selects the built-in catalog of known models ("claude", "openai", "gemini" or "bedrock").
	// Other values have no built-in catalog, so only models that declare their efforts get an effort setting.
	Provider string
	// Model is the connector's configured default model. It may be empty.
	Model string
	// FallbackModel is the driver's default model, used when neither Model nor the models list is set.
	FallbackModel string
	// FallbackEffort is the effort the driver sends when no effort is set, if any.
	// It is shown as the default effort for the models that support it.
	FallbackEffort string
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
	allowed, err := parseAIEfforts(cfg.Efforts)
	if err != nil {
		return nil, fmt.Errorf("invalid efforts: %w", err)
	}
	if !opts.SupportsEffort && (effort != "" || len(allowed) > 0) {
		return nil, errors.New("this connector doesn't support setting an effort")
	}
	if effort != "" && len(allowed) > 0 && !slices.Contains(allowed, effort) {
		return nil, fmt.Errorf("effort %q must be one of efforts", effort)
	}

	// Parse the models list.
	entries := make([]*aiModelEntry, 0, len(cfg.Models))
	for i, v := range cfg.Models {
		e, err := parseAIModelEntry(v)
		if err != nil {
			return nil, fmt.Errorf("invalid models[%d]: %w", i, err)
		}
		if slices.ContainsFunc(entries, func(other *aiModelEntry) bool { return other.ID == e.ID }) {
			return nil, fmt.Errorf("model %q is listed twice in models", e.ID)
		}
		if !opts.SupportsEffort && e.Efforts != nil {
			return nil, fmt.Errorf("model %q: this connector doesn't support setting an effort", e.ID)
		}
		entries = append(entries, e)
	}

	// Resolve the default model.
	defaultModel := opts.Model
	switch {
	case defaultModel != "" && len(entries) > 0:
		if !slices.ContainsFunc(entries, func(e *aiModelEntry) bool { return e.ID == defaultModel }) {
			return nil, fmt.Errorf("model %q must be one of models", defaultModel)
		}
	case defaultModel == "" && len(entries) > 0:
		defaultModel = entries[0].ID
	case defaultModel == "":
		defaultModel = opts.FallbackModel
	}
	if defaultModel == "" {
		return nil, errors.New("no model configured")
	}
	if len(entries) == 0 {
		entries = append(entries, &aiModelEntry{ID: defaultModel})
	}

	// Build the offered models.
	res := &AIModels{
		DefaultModel: defaultModel,
		Models:       make([]*AIModel, 0, len(entries)),
	}
	for _, e := range entries {
		known, isKnown := lookupKnownAIModel(opts.Provider, e.ID)

		mdl := &AIModel{ID: e.ID, DisplayName: e.Name}
		if mdl.DisplayName == "" {
			mdl.DisplayName = e.ID
			if isKnown {
				mdl.DisplayName = known.name
			}
		}

		var knownDefault string
		switch {
		case e.Efforts != nil:
			mdl.Efforts = e.Efforts
		case isKnown && opts.SupportsEffort:
			mdl.Efforts = known.efforts
			knownDefault = known.defaultEffort
		case e.ID == defaultModel && effort != "":
			// An unknown default model keeps the configured effort, as connectors did before models were listed.
			mdl.Efforts = []string{effort}
		}
		if len(allowed) > 0 {
			mdl.Efforts = slices.DeleteFunc(slices.Clone(mdl.Efforts), func(l string) bool { return !slices.Contains(allowed, l) })
		}
		if e.ID == defaultModel && effort != "" && !slices.Contains(mdl.Efforts, effort) {
			return nil, fmt.Errorf("effort %q is not available for model %q (to override the levels Rill knows for a model, list its efforts under models)", effort, e.ID)
		}

		// The default effort is what the model uses when people don't choose one:
		// the connector's effort, else the effort the driver sends, else the provider's default for the model.
		for _, candidate := range []string{effort, opts.FallbackEffort, knownDefault} {
			if candidate != "" && slices.Contains(mdl.Efforts, candidate) {
				mdl.DefaultEffort = candidate
				break
			}
		}
		if mdl.DefaultEffort == "" && len(mdl.Efforts) > 0 {
			mdl.DefaultEffort = nearestAIEffort(mdl.Efforts, AIEffortMedium)
		}

		// Without an effort, the driver applies its own fallback effort, else the provider applies its default for the model.
		// The default effort is sent unless it is that level, so the level AI chat shows is the one used.
		// A configured effort is always sent, since some providers (such as Claude) treat an explicit effort differently.
		implicitEffort := opts.FallbackEffort
		if implicitEffort == "" {
			implicitEffort = knownDefault
		}
		mdl.sendDefaultEffort = mdl.DefaultEffort != "" && (mdl.DefaultEffort == effort || mdl.DefaultEffort != implicitEffort)

		res.Models = append(res.Models, mdl)
	}

	return res, nil
}

// aiModelEntry is a parsed entry of the models connector property.
type aiModelEntry struct {
	ID   string `mapstructure:"id"`
	Name string `mapstructure:"name"`
	// Efforts is nil if the entry doesn't declare its efforts, and non-nil (possibly empty) if it does.
	Efforts []string `mapstructure:"-"`
}

// parseAIModelEntry parses an entry of the models connector property: a model ID, or a map with an id, name and efforts.
func parseAIModelEntry(v any) (*aiModelEntry, error) {
	switch v := v.(type) {
	case string:
		id := strings.TrimSpace(v)
		if id == "" {
			return nil, errors.New("model ID is empty")
		}
		return &aiModelEntry{ID: id}, nil
	case map[string]any:
		var raw struct {
			ID      string   `mapstructure:"id"`
			Name    string   `mapstructure:"name"`
			Efforts []string `mapstructure:"efforts"`
		}
		dec, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{ErrorUnused: true, Result: &raw})
		if err != nil {
			return nil, err
		}
		if err := dec.Decode(v); err != nil {
			return nil, err
		}
		e := &aiModelEntry{ID: strings.TrimSpace(raw.ID), Name: strings.TrimSpace(raw.Name)}
		if e.ID == "" {
			return nil, errors.New("missing id")
		}
		e.Efforts, err = parseAIEfforts(raw.Efforts)
		if err != nil {
			return nil, fmt.Errorf("invalid efforts: %w", err)
		}
		return e, nil
	default:
		return nil, fmt.Errorf("expected a model ID or a map with an id, got %T", v)
	}
}

// parseAIEfforts validates a list of effort levels and returns it sorted from the least to the most reasoning.
// It returns a non-nil slice for a non-nil input.
func parseAIEfforts(levels []string) ([]string, error) {
	if levels == nil {
		return nil, nil
	}
	res := make([]string, 0, len(levels))
	for _, l := range levels {
		l = strings.ToLower(strings.TrimSpace(l))
		if !slices.Contains(aiEffortLevels, l) {
			return nil, fmt.Errorf("unknown effort %q: must be one of %s", l, strings.Join(aiEffortLevels, ", "))
		}
		if !slices.Contains(res, l) {
			res = append(res, l)
		}
	}
	slices.SortFunc(res, func(a, b string) int {
		return slices.Index(aiEffortLevels, a) - slices.Index(aiEffortLevels, b)
	})
	return res, nil
}

// nearestAIEffort returns the level in levels that is closest to target. Ties go to the lower level.
func nearestAIEffort(levels []string, target string) string {
	t := slices.Index(aiEffortLevels, target)
	best, bestDist := "", len(aiEffortLevels)
	for _, l := range levels {
		d := slices.Index(aiEffortLevels, l) - t
		if d < 0 {
			d = -d
		}
		if d < bestDist {
			best, bestDist = l, d
		}
	}
	return best
}

// knownAIModel describes a model whose display name and effort levels Rill knows.
type knownAIModel struct {
	name    string
	efforts []string
	// defaultEffort is the provider's default effort for the model, if documented.
	defaultEffort string
}

var (
	claudeEffortsFull    = []string{AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}
	claudeEfforts46      = []string{AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortMax}
	gpt5Efforts          = []string{AIEffortMinimal, AIEffortLow, AIEffortMedium, AIEffortHigh}
	geminiEfforts        = []string{AIEffortMinimal, AIEffortLow, AIEffortMedium, AIEffortHigh}
	lowMediumHighEfforts = []string{AIEffortLow, AIEffortMedium, AIEffortHigh}
)

// knownAIModels holds the models whose names and effort levels Rill knows, by provider and normalized model ID (see normalizeAIModelID).
// The effort levels follow the providers' documentation; models that aren't listed only get an effort setting if the connector declares their efforts.
var knownAIModels = map[string]map[string]knownAIModel{
	"claude": {
		"claude-fable-5-2":  {"Claude Fable 5.2", claudeEffortsFull, AIEffortHigh},
		"claude-fable-5-1":  {"Claude Fable 5.1", claudeEffortsFull, AIEffortHigh},
		"claude-fable-5":    {"Claude Fable 5", claudeEffortsFull, AIEffortHigh},
		"claude-mythos-5-2": {"Claude Mythos 5.2", claudeEffortsFull, AIEffortHigh},
		"claude-mythos-5-1": {"Claude Mythos 5.1", claudeEffortsFull, AIEffortHigh},
		"claude-opus-5-5":   {"Claude Opus 5.5", claudeEffortsFull, AIEffortMedium},
		"claude-opus-5":     {"Claude Opus 5", claudeEffortsFull, AIEffortHigh},
		"claude-opus-4-8":   {"Claude Opus 4.8", claudeEffortsFull, AIEffortHigh},
		"claude-opus-4-7":   {"Claude Opus 4.7", claudeEffortsFull, AIEffortHigh},
		"claude-opus-4-6":   {"Claude Opus 4.6", claudeEfforts46, AIEffortHigh},
		"claude-opus-4-5":   {"Claude Opus 4.5", []string{AIEffortLow, AIEffortMedium, AIEffortHigh}, AIEffortHigh},
		"claude-sonnet-5-5": {"Claude Sonnet 5.5", claudeEffortsFull, AIEffortHigh},
		"claude-sonnet-5":   {"Claude Sonnet 5", claudeEffortsFull, AIEffortHigh},
		"claude-sonnet-4-6": {"Claude Sonnet 4.6", claudeEfforts46, AIEffortHigh},
		"claude-sonnet-4-5": {"Claude Sonnet 4.5", nil, ""},
		"claude-haiku-5-5":  {"Claude Haiku 5.5", claudeEffortsFull, AIEffortMedium},
		"claude-haiku-4-5":  {"Claude Haiku 4.5", nil, ""},
	},
	"openai": {
		"gpt-6.2-astra": {"GPT-6.2 Astra", []string{AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}, ""},
		"gpt-6.2-sol":   {"GPT-6.2 Sol", []string{AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}, ""},
		"gpt-6.1-terra": {"GPT-6.1 Terra", []string{AIEffortNone, AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}, ""},
		"gpt-6-luna":    {"GPT-6 Luna", []string{AIEffortNone, AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh, AIEffortMax}, AIEffortMedium},
		"gpt-5.2":       {"GPT-5.2", []string{AIEffortNone, AIEffortLow, AIEffortMedium, AIEffortHigh, AIEffortXHigh}, AIEffortNone},
		"gpt-5.1":       {"GPT-5.1", []string{AIEffortNone, AIEffortLow, AIEffortMedium, AIEffortHigh}, AIEffortNone},
		"gpt-5":         {"GPT-5", gpt5Efforts, AIEffortMedium},
		"gpt-5-mini":    {"GPT-5 mini", gpt5Efforts, AIEffortMedium},
		"gpt-5-nano":    {"GPT-5 nano", gpt5Efforts, AIEffortMedium},
		"o3":            {"o3", lowMediumHighEfforts, AIEffortMedium},
		"o4-mini":       {"o4-mini", lowMediumHighEfforts, AIEffortMedium},
		"gpt-4.1":       {"GPT-4.1", nil, ""},
		"gpt-4o":        {"GPT-4o", nil, ""},
	},
	"gemini": {
		"gemini-4-neon":         {"Gemini 4 Neon", lowMediumHighEfforts, AIEffortHigh},
		"gemini-4-hydrogen":     {"Gemini 4 Hydrogen", lowMediumHighEfforts, AIEffortHigh},
		"gemini-4-carbon":       {"Gemini 4 Carbon", lowMediumHighEfforts, AIEffortMedium},
		"gemini-4-argon":        {"Gemini 4 Argon", lowMediumHighEfforts, AIEffortMedium},
		"gemini-3.8-flash":      {"Gemini 3.8 Flash", lowMediumHighEfforts, AIEffortMedium},
		"gemini-3.6-flash":      {"Gemini 3.6 Flash", geminiEfforts, AIEffortMedium},
		"gemini-3.5-flash-lite": {"Gemini 3.5 Flash-Lite", geminiEfforts, AIEffortMinimal},
		"gemini-3.1-pro":        {"Gemini 3.1 Pro", lowMediumHighEfforts, AIEffortHigh},
		"gemini-3.1-flash-lite": {"Gemini 3.1 Flash-Lite", geminiEfforts, AIEffortMinimal},
		"gemini-3-flash":        {"Gemini 3 Flash", geminiEfforts, AIEffortHigh},
	},
}

// Patterns stripped from model IDs before looking them up in knownAIModels.
var (
	// Date-stamped snapshots, e.g. claude-opus-4-5-20251101, claude-opus-4-5@20251101 (Vertex) or gpt-5.2-2025-12-11.
	aiModelDateSuffix = regexp.MustCompile(`[-@](\d{8}|\d{4}-\d{2}-\d{2})$`)
	// Bedrock version suffixes, e.g. -v1:0.
	aiModelBedrockVersionSuffix = regexp.MustCompile(`-v\d+(:\d+)?$`)
	// Bedrock cross-region inference profile prefixes, e.g. us. or global.
	aiModelBedrockRegionPrefix = regexp.MustCompile(`^(us|eu|apac|jp|au|ca|us-gov|global)\.`)
)

// lookupKnownAIModel looks up a model in the built-in catalog of a provider.
func lookupKnownAIModel(provider, id string) (knownAIModel, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	if provider == "bedrock" {
		// Bedrock serves Claude models as e.g. us.anthropic.claude-sonnet-4-5-20250929-v1:0.
		id = aiModelBedrockRegionPrefix.ReplaceAllString(id, "")
		vendor, rest, ok := strings.Cut(id, ".")
		if !ok || vendor != "anthropic" {
			return knownAIModel{}, false
		}
		id = aiModelBedrockVersionSuffix.ReplaceAllString(rest, "")
		provider = "claude"
	}
	id = aiModelDateSuffix.ReplaceAllString(id, "")
	id = strings.TrimSuffix(id, "-preview")
	m, ok := knownAIModels[provider][id]
	return m, ok
}
