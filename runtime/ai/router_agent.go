package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/metricsview"
	"go.uber.org/zap"
)

const RouterAgentName = "router_agent"

// RouterAgent accepts a human prompt and related context, determines which agent is best suited to handling it, and invokes that agent.
// It is usually the entrypoint for processing human completion requests.
type RouterAgent struct {
	Runtime *runtime.Runtime
}

var _ Tool[*RouterAgentArgs, *RouterAgentResult] = (*RouterAgent)(nil)

type RouterAgentArgs struct {
	Prompt             string              `json:"prompt" jsonschema:"The user's prompt to be routed."`
	Agent              string              `json:"agent,omitempty" jsonschema:"Optional agent to route the request to. If not specified, the system will infer the best agent."`
	AnalystAgentArgs   *AnalystAgentArgs   `json:"analyst_agent_args,omitempty" jsonschema:"Optional arguments to pass to the analyst agent if the selected agent is analyst_agent."`
	DeveloperAgentArgs *DeveloperAgentArgs `json:"developer_agent_args,omitempty" jsonschema:"Optional arguments to pass to the developer agent if the selected agent is developer_agent."`
	FeedbackAgentArgs  *FeedbackAgentArgs  `json:"feedback_agent_args,omitempty" jsonschema:"Optional arguments to pass to the feedback agent if the selected agent is feedback_agent."`
	SkipHandoff        bool                `json:"skip_handoff,omitempty" jsonschema:"If true, the agent will only do routing, but won't handover to the selected agent. Useful for testing or debugging."`
}

type RouterAgentResult struct {
	Response string `json:"response"`
	Agent    string `json:"agent"`
	// AlertOutcome is the analyst's verdict when it checked an AI alert's condition.
	AlertOutcome AlertOutcome `json:"alert_outcome,omitempty"`
	// Model, ModelName and Effort describe the model that answered, so the UI can show it under the answer.
	// They are empty for Rill's managed AI, which doesn't let people choose.
	Model     string `json:"model,omitempty"`
	ModelName string `json:"model_name,omitempty"`
	Effort    string `json:"effort,omitempty"`
	// DurationMs is how long the agent took to answer, in milliseconds.
	DurationMs int64 `json:"duration_ms,omitempty"`
}

// ToLLM keeps the answer details out of the routing prompt, which only needs the response and the agent that wrote it.
func (r *RouterAgentResult) ToLLM() *aiv1.ContentBlock {
	data, err := json.Marshal(struct {
		Response string `json:"response"`
		Agent    string `json:"agent"`
	}{r.Response, r.Agent})
	if err != nil {
		data = []byte(r.Response)
	}
	return &aiv1.ContentBlock{
		BlockType: &aiv1.ContentBlock_Text{
			Text: string(data),
		},
	}
}

// withAnswerDetails adds the model that answered and the time it took to the result.
// The details are only for display, so failing to resolve the model leaves them out instead of failing the answer.
func (r *RouterAgentResult) withAnswerDetails(ctx context.Context, s *Session, start time.Time) *RouterAgentResult {
	var err error
	r.Model, r.Effort, r.ModelName, err = s.ResolveModelChoice(ctx)
	if err != nil {
		s.logger.Warn("failed to resolve the model for the answer details", zap.Error(err))
	}
	r.DurationMs = time.Since(start).Milliseconds()
	return r
}

func (t *RouterAgent) Spec() *mcp.Tool {
	// It can't automatically infer schemas that use the metricsview.Expression type (which is used in AnalystAgentArgs), so we manually do that here.
	inputSchema, err := jsonschema.For[*RouterAgentArgs](&jsonschema.ForOptions{
		TypeSchemas: metricsview.TypeSchemas(),
	})
	if err != nil {
		panic(fmt.Errorf("failed to infer input schema: %w", err))
	}

	return &mcp.Tool{
		Name:        RouterAgentName,
		Title:       "Router Agent",
		Description: "Agent that routes messages to the appropriate handler agent.",
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Routing prompt...",
			"openai/toolInvocation/invoked":  "Routed prompt",
		},
		InputSchema: inputSchema,
	}
}

func (t *RouterAgent) CheckAccess(ctx context.Context) (bool, error) {
	// Must be allowed to use AI features
	s := GetSession(ctx)
	if !s.Claims().Can(runtime.UseAI) {
		return false, nil
	}

	// Only allow for rill user agents since it's not useful in MCP contexts.
	if !isRillUserAgent(s) {
		return false, nil
	}
	return true, nil
}

func (t *RouterAgent) Handler(ctx context.Context, args *RouterAgentArgs) (*RouterAgentResult, error) {
	s := GetSession(ctx)
	start := time.Now()

	// Handle title
	if s.Title() == "" && args.Prompt != "" {
		err := s.UpdateTitle(ctx, promptToTitle(args.Prompt))
		if err != nil {
			return nil, err
		}
	}

	// Create a list of candidate agents that the user has access to.
	candidates := []*CompiledTool{
		must(s.Tool(AnalystAgentName)),
		must(s.Tool(DeveloperAgentName)),
	}
	candidates = slices.DeleteFunc(candidates, func(agent *CompiledTool) bool {
		ok, _ := agent.CheckAccess(ctx)
		return !ok
	})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Find agent/tool to invoke
	switch {
	// Specific agent requested
	case args.Agent != "":
		// Validate the agent exists (but don't require it to be in the LLM routing candidates)
		if _, ok := s.Tool(args.Agent); !ok {
			return nil, fmt.Errorf("agent %q not found", args.Agent)
		}
	// No candidates available
	case len(candidates) == 0:
		return nil, fmt.Errorf("no agents available")
	// Only one candidate available
	case len(candidates) == 1:
		args.Agent = candidates[0].Name
	// Multiple candidates available; choose an agent using the LLM
	default:
		// Build completion messages for agent choice
		messages := []*aiv1.CompletionMessage{NewTextCompletionMessage(RoleSystem, t.systemPrompt(candidates))}
		messages = append(messages, s.NewCompletionMessages(s.MessagesWithResults(FilterByRoot()))...)
		messages = append(messages, NewTextCompletionMessage(RoleUser, args.Prompt))

		// Run agent choice
		var agentChoice struct {
			Agent string `json:"agent"`
		}
		err := s.Complete(ctx, "Agent choice", &agentChoice, &CompleteOptions{
			Messages: messages,
		})
		if err != nil {
			return nil, err
		}

		// Validate the selected agent.
		// NOTE: If we start seeing hallucinations, we may need to add a retry loop with feedback here.
		found := slices.ContainsFunc(candidates, func(agent *CompiledTool) bool {
			return agent.Name == agentChoice.Agent
		})
		if !found {
			return nil, fmt.Errorf("agent %q not found", agentChoice.Agent)
		}
		args.Agent = agentChoice.Agent
	}

	// If skip_handoff is true, return the selected agent without invoking it.
	if args.SkipHandoff {
		return &RouterAgentResult{
			Response: fmt.Sprintf("Routed to agent %q. Response omitted.", args.Agent),
			Agent:    args.Agent,
		}, nil
	}

	// Call the selected agent.
	switch args.Agent {
	case AnalystAgentName:
		analystAgentArgs := args.AnalystAgentArgs
		if analystAgentArgs == nil {
			analystAgentArgs = &AnalystAgentArgs{}
		}
		analystAgentArgs.Prompt = args.Prompt

		var res *AnalystAgentResult
		_, err := s.CallToolWithOptions(ctx, &CallToolOptions{
			Role: RoleUser, // TODO: Handle better (can't be assistant since it would be serialized as a tool call)
			Tool: args.Agent,
			Out:  &res,
			Args: analystAgentArgs,
		})
		if err != nil {
			return nil, mapAgentErr(err)
		}
		return (&RouterAgentResult{Response: res.Response, Agent: args.Agent, AlertOutcome: res.AlertOutcome}).withAnswerDetails(ctx, s, start), nil

	case DeveloperAgentName:
		developerAgentArgs := args.DeveloperAgentArgs
		if developerAgentArgs == nil {
			developerAgentArgs = &DeveloperAgentArgs{}
		}
		developerAgentArgs.Prompt = args.Prompt

		var res *DeveloperAgentResult
		_, err := s.CallToolWithOptions(ctx, &CallToolOptions{
			Role: RoleUser, // TODO: Handle better (can't be assistant since it would be serialized as a tool call)
			Tool: args.Agent,
			Out:  &res,
			Args: developerAgentArgs,
		})
		if err != nil {
			return nil, mapAgentErr(err)
		}
		return (&RouterAgentResult{Response: res.Response, Agent: args.Agent}).withAnswerDetails(ctx, s, start), nil

	case FeedbackAgentName:
		var res *FeedbackAgentResult
		_, err := s.CallToolWithOptions(ctx, &CallToolOptions{
			Role: RoleUser,
			Tool: FeedbackAgentName,
			Out:  &res,
			Args: args.FeedbackAgentArgs,
		})
		if err != nil {
			return nil, mapAgentErr(err)
		}
		return &RouterAgentResult{Response: res.Response, Agent: FeedbackAgentName}, nil
	}

	return nil, fmt.Errorf("agent %q not implemented", args.Agent)
}

func (t *RouterAgent) systemPrompt(candidates []*CompiledTool) string {
	return mustExecuteTemplate(`
You are a routing agent that determines which specialized agent should handle a user's request.
You operate in the context of a business intelligence tool that supports data modeling and data exploration, and more.
Your input includes the user's previous messages and responses, as well as the user's latest message, which you are responsible for routing.
Routing guidelines:
- If the user's question relates to developing or permanently changing the data model, metrics, or dashboards, you should route to the developer.
- If the user's question relates to exploring dashboards or retrieving specific business metrics, you should route to the analyst.
- If the user asks a general question, you should route to the analyst.
- If the user asks to create, list or delete their own alerts or scheduled reports (for example "alert me if revenue drops below 30k" or "send me the sales by country every Monday"), you should route to the analyst, which creates them for the user. Only route to the developer if the user explicitly asks to put them in the project's code or files.
- If the user specifically requests an agent by name, you must route to that agent if it's available.
You must answer with a single agent choice and no further explanation. Pick only from this list of available agents (description in parentheses):
{{- range .candidates }}
- {{ .Name }} ({{ .Spec.Description }})
{{- end }}
`, map[string]any{
		"candidates": candidates,
	})
}

// whitespaceRegexp matches one or more whitespace characters (including newlines).
var whitespaceRegexp = regexp.MustCompile(`\s+`)

// promptToTitle generates a truncated conversation title from a prompt.
// Chat references are kept as-is so that the UI can render them with up-to-date labels.
func promptToTitle(message string) string {
	// Collapse whitespace to single spaces.
	title := whitespaceRegexp.ReplaceAllString(message, " ")
	title = strings.TrimSpace(title)

	// Truncate to 50 runes.
	// A chat reference counts as 10 runes since the UI renders it as a short label.
	// It is never split, so the UI can still parse it; if it doesn't fit, the cut is placed before it.
	refs := chatReferenceRegexp.FindAllStringIndex(title, -1)
	length, cut := 0, -1
	for i := 0; i < len(title); {
		end, size := 0, 0
		if len(refs) > 0 && refs[0][0] == i {
			end, size = refs[0][1], 10
			refs = refs[1:]
		} else {
			_, n := utf8.DecodeRuneInString(title[i:])
			end, size = i+n, 1
		}
		if cut < 0 && length+size > 47 {
			cut = i
		}
		length += size
		i = end
	}
	if length > 50 {
		title = strings.TrimRight(title[:cut], " ") + "..."
	}

	// Fallback title if empty.
	if title == "" {
		return "New Conversation"
	}
	return title
}

// mapAgentErr maps common agent errors to more user-friendly messages.
//
// NOTE: For context errors, it does not include the underlying error to keep messages clean.
// The actual error is still available in the message containing the sub-agent's result.
func mapAgentErr(err error) error {
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("agent canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("agent timed out")
	}
	return fmt.Errorf("agent error: %w", err)
}

func must[T any](t T, ok bool) T {
	if !ok {
		panic("expected value to be present")
	}
	return t
}
