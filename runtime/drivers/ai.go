package drivers

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
)

type AIService interface {
	Complete(ctx context.Context, opts *CompleteOptions) (*CompleteResult, error)
	// Models returns the models and effort levels people can choose from in AI chat.
	// It returns nil if the service doesn't let people choose, such as Rill's managed AI.
	Models() *AIModels
}

type CompleteOptions struct {
	Messages     []*aiv1.CompletionMessage
	Tools        []*aiv1.Tool
	OutputSchema *jsonschema.Schema
	// Model overrides the service's default model. It must be one of the models returned by Models.
	Model string
	// Effort sets how much the model reasons before answering (see the AIEffort constants).
	// It must be one of the model's efforts returned by Models; empty means the service's default.
	Effort string
}

type CompleteResult struct {
	Message *aiv1.CompletionMessage
	// Provider is the LLM provider that served the completion (e.g. "claude", "openai", "gemini"). For the managed admin
	// proxy this is the real underlying provider, not "admin", so it stays meaningful through the proxy.
	Provider string
	// InputTokens and CachedInputTokens are reported as the provider returns them, so their relationship is
	// provider-specific: for Claude they are disjoint (InputTokens excludes cached); for OpenAI/Gemini CachedInputTokens
	// is a subset of InputTokens.
	InputTokens       int
	CachedInputTokens int
	// CacheWriteInputTokens are input tokens written to the provider's prompt cache, which some providers (e.g. Claude) bill at a premium.
	// Like for Claude's CachedInputTokens, they are disjoint from InputTokens.
	CacheWriteInputTokens int
	OutputTokens          int
}
