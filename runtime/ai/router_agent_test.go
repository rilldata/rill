package ai_test

import (
	"context"
	"testing"

	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestRouterAgent(t *testing.T) {
	// Setup empty project
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AIConnector: "openai",
	})

	// NOTE: We use a single eval session, so each subsequent prompt will have the context of the previous ones.
	s := newEval(t, rt, instanceID)
	cases := []struct {
		prompt string
		agent  string
	}{
		{
			prompt: "What country has the highest revenue?",
			agent:  ai.AnalystAgentName,
		},
		{
			prompt: "Repeat the answer you gave to my last question",
			agent:  ai.AnalystAgentName,
		},
		{
			prompt: "Create a model called 'sales_data' that selects all columns from the 'orders' table.",
			agent:  ai.DeveloperAgentName,
		},
		{
			prompt: "Do another one for the 'customers' table.",
			agent:  ai.DeveloperAgentName,
		},
		{
			prompt: "What is 2 + 2?",
			agent:  ai.AnalystAgentName,
		},
		{
			prompt: "developer: Add the metric code_churn",
			agent:  ai.DeveloperAgentName,
		},
		{
			prompt: "developer_agent: Add a new metric code_churn",
			agent:  ai.DeveloperAgentName,
		},
		{
			prompt: "Add a new metric code_churn. Use the developer agent.",
			agent:  ai.DeveloperAgentName,
		},
		{
			// Users who can edit the project get an alert they own, not a file in the project.
			prompt: "Alert me by email if total revenue drops below 30k.",
			agent:  ai.AnalystAgentName,
		},
		{
			prompt: "Add an alert file to the project that emails the team when revenue drops below 30k.",
			agent:  ai.DeveloperAgentName,
		},
	}
	for _, c := range cases {
		var res *ai.RouterAgentResult
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{
			Prompt:      c.prompt,
			SkipHandoff: true,
		})
		require.NoError(t, err)
		require.Equal(t, c.agent, res.Agent, "prompt: %q", c.prompt)
	}
}

// TestRouterAgentModelChoice verifies that the analyst answers with the model and effort chosen for the conversation,
// and that the answer reports them without exposing them to the routing prompt.
func TestRouterAgentModelChoice(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	s := newSession(t, rt, instanceID)
	models, err := drivers.NewAIModels(&drivers.AIModelsOptions{
		Provider:       "claude",
		Model:          "claude-sonnet-5-5",
		SupportsEffort: true,
		Config:         &drivers.AIModelsConfig{Effort: "medium", Models: []any{"claude-opus-5-5", "claude-sonnet-5-5"}},
	})
	require.NoError(t, err)
	llm := &capturingAIService{models: models}
	s.SetLLM(func(ctx context.Context) (drivers.AIService, func(), error) {
		return llm, func() {}, nil
	})

	ask := func() (*ai.RouterAgentResult, *ai.CallResult) {
		var res *ai.RouterAgentResult
		call, err := s.CallTool(t.Context(), ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{
			Prompt: "What is the total revenue?",
			Agent:  ai.AnalystAgentName,
		})
		require.NoError(t, err)
		return res, call
	}

	// Without a choice, the connector's defaults apply.
	res, _ := ask()
	last := llm.calls[len(llm.calls)-1]
	require.Empty(t, last.Model)
	require.Empty(t, last.Effort)
	require.Equal(t, "claude-sonnet-5-5", res.Model)
	require.Equal(t, "Claude Sonnet 5.5", res.ModelName)
	require.Equal(t, "medium", res.Effort)

	// With a choice, the analyst loop passes it to the LLM and the answer reports it.
	s.UpdateModelChoice("claude-opus-5-5", "max")
	res, call := ask()
	last = llm.calls[len(llm.calls)-1]
	require.Equal(t, "claude-opus-5-5", last.Model)
	require.Equal(t, "max", last.Effort)
	require.Equal(t, "claude-opus-5-5", res.Model)
	require.Equal(t, "Claude Opus 5.5", res.ModelName)
	require.Equal(t, "max", res.Effort)
	require.Equal(t, "Done.", res.Response)

	// The routing prompt only sees the response and the agent.
	msg, err := s.NewCompletionMessage(call.Result)
	require.NoError(t, err)
	require.JSONEq(t, `{"response": "Done.", "agent": "analyst_agent"}`, msg.Content[0].GetText())
}
