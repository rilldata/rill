package ai

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rilldata/rill/runtime"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const GetCanvasName = "get_canvas"

type GetCanvas struct {
	Runtime *runtime.Runtime
}

var _ Tool[*GetCanvasArgs, *GetCanvasResult] = (*GetCanvas)(nil)

type GetCanvasArgs struct {
	Canvas string `json:"canvas" jsonschema:"Name of the canvas"`
}

type GetCanvasResult struct {
	Spec         map[string]any `json:"spec"`
	Components   map[string]any `json:"components"`
	MetricsViews map[string]any `json:"metrics_views"`
}

func (t *GetCanvas) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:        GetCanvasName,
		Title:       "Get Canvas",
		Description: "Get the specification for a given canvas, including available components and metrics views",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    true,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Getting canvas definition...",
			"openai/toolInvocation/invoked":  "Found canvas definition",
		},
	}
}

func (t *GetCanvas) CheckAccess(ctx context.Context) (bool, error) {
	// Must be allowed to use AI and query objects
	s := GetSession(ctx)
	if !s.Claims().Can(runtime.UseAI) || !s.Claims().Can(runtime.ReadObjects) {
		return false, nil
	}

	// Only allow for rill user agents since it's not useful in MCP contexts.
	if !isRillUserAgent(s) {
		return false, nil
	}

	return true, nil
}

func (t *GetCanvas) Handler(ctx context.Context, args *GetCanvasArgs) (*GetCanvasResult, error) {
	session := GetSession(ctx)

	resolvedCanvas, err := t.Runtime.ResolveCanvas(ctx, session.InstanceID(), args.Canvas, session.Claims(), &runtime.ResolveCanvasOptions{})
	if err != nil {
		return nil, err
	}

	if resolvedCanvas == nil || resolvedCanvas.Canvas == nil {
		return nil, fmt.Errorf("canvas %q not found", args.Canvas)
	}
	locale := LocaleFromContext(ctx)
	canvas, err := t.Runtime.LocalizeResource(ctx, session.InstanceID(), locale, resolvedCanvas.Canvas)
	if err != nil {
		return nil, err
	}
	canvasSpec := canvas.GetCanvas().State.ValidSpec
	if canvasSpec == nil {
		return nil, fmt.Errorf("canvas %q is not valid", args.Canvas)
	}

	specMap := protoToJSON(canvasSpec)

	components := map[string]any{}
	metricsViews := map[string]any{}
	for name, res := range resolvedCanvas.ResolvedComponents {
		component := res.GetComponent()
		if component == nil || component.State.ValidSpec == nil {
			continue
		}
		components[name] = protoToJSON(component.State.ValidSpec)
	}

	for name, res := range resolvedCanvas.ReferencedMetricsViews {
		res, err := t.Runtime.LocalizeResource(ctx, session.InstanceID(), locale, res)
		if err != nil {
			return nil, err
		}
		metricsView := res.GetMetricsView()
		if metricsView == nil || metricsView.State.ValidSpec == nil {
			continue
		}
		metricsViews[name] = protoToJSON(metricsView.State.ValidSpec)
	}

	return &GetCanvasResult{
		Spec:         specMap,
		Components:   components,
		MetricsViews: metricsViews,
	}, nil
}

func protoToJSON(spec proto.Message) map[string]any {
	specJSON, err := protojson.Marshal(spec)
	if err != nil {
		return nil
	}

	var specMap map[string]any
	err = json.Unmarshal(specJSON, &specMap)
	if err != nil {
		return nil
	}

	return specMap
}
