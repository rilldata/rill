package admin

import (
	"context"
	"encoding/json"

	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/drivers"
)

// Models implements drivers.AIService.
// Rill's managed AI doesn't let people choose the model or effort.
func (h *Handle) Models() *drivers.AIModels {
	return nil
}

// Complete implements drivers.AIService.
func (h *Handle) Complete(ctx context.Context, opts *drivers.CompleteOptions) (*drivers.CompleteResult, error) {
	var outputJSONSchema string
	if opts.OutputSchema != nil {
		schemaBytes, err := json.Marshal(opts.OutputSchema)
		if err != nil {
			return nil, err
		}
		outputJSONSchema = string(schemaBytes)
	}

	res, err := h.admin.Complete(ctx, &adminv1.CompleteRequest{
		Messages:         opts.Messages,
		Tools:            opts.Tools,
		OutputJsonSchema: outputJSONSchema,
		IncludeReasoning: true,
	})
	if err != nil {
		return nil, err
	}

	return &drivers.CompleteResult{
		Message:               res.Message,
		Provider:              res.GetProvider(),
		InputTokens:           int(res.InputTokens),
		OutputTokens:          int(res.OutputTokens),
		CachedInputTokens:     int(res.GetCachedInputTokens()),
		CacheWriteInputTokens: int(res.GetCacheWriteInputTokens()),
	}, nil
}
