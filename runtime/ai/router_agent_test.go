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

// TestRouterAgentModelChoice verifies that the analyst answers with the model and effort chosen for the conversation.
func TestRouterAgentModelChoice(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	s := newSession(t, rt, instanceID)
	llm := &capturingAIService{}
	s.SetLLM(func(ctx context.Context) (drivers.AIService, func(), error) {
		return llm, func() {}, nil
	})

	ask := func() *drivers.CompleteOptions {
		var res *ai.RouterAgentResult
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{
			Prompt: "What is the total revenue?",
			Agent:  ai.AnalystAgentName,
		})
		require.NoError(t, err)
		return llm.calls[len(llm.calls)-1]
	}

	// Without a choice, the AI connector's defaults apply.
	last := ask()
	require.Empty(t, last.Model)
	require.Empty(t, last.Effort)

	// With a choice, the analyst loop passes it to the LLM.
	s.UpdateModelChoice("claude-opus-5-5", "max")
	last = ask()
	require.Equal(t, "claude-opus-5-5", last.Model)
	require.Equal(t, "max", last.Effort)
}
