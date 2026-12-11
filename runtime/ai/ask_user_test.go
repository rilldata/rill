package ai_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

func TestAskUserCheckAccess(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)

	tests := []struct {
		userAgent string
		noAI      bool
		want      bool
	}{
		{userAgent: "rill/v0.60.0", want: true},
		{userAgent: "rill/unknown", want: true},
		{userAgent: "rill/v0.60.0", noAI: true, want: false},
		{userAgent: "rill/slack", want: false},
		{userAgent: "rill/cli", want: false},
		{userAgent: "rill/report", want: false},
		{userAgent: "mcp-client", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.userAgent, func(t *testing.T) {
			claims := &runtime.SecurityClaims{UserID: uuid.NewString(), Permissions: []runtime.Permission{runtime.UseAI}}
			if tt.noAI {
				claims.Permissions = nil
			}
			s, err := ai.NewRunner(rt, activity.NewNoopClient()).Session(t.Context(), &ai.SessionOptions{
				InstanceID: instanceID,
				Claims:     claims,
				UserAgent:  tt.userAgent,
			})
			require.NoError(t, err)
			tool, ok := s.Tool(ai.AskUserName)
			require.True(t, ok)
			allowed, err := tool.CheckAccess(ai.WithSession(t.Context(), s))
			require.NoError(t, err)
			require.Equal(t, tt.want, allowed)
		})
	}
}

func TestAskUserValidation(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	s := newSession(t, rt, instanceID)

	opts := func(ids ...string) []ai.AskUserOption {
		res := make([]ai.AskUserOption, len(ids))
		for i, id := range ids {
			res[i] = ai.AskUserOption{ID: id, Label: id}
		}
		return res
	}
	q := func(id string, options ...string) ai.AskUserQuestion {
		return ai.AskUserQuestion{ID: id, Question: id + "?", Options: opts(options...)}
	}

	tests := []struct {
		name      string
		questions []ai.AskUserQuestion
		wantErr   string
	}{
		{name: "single choice", questions: []ai.AskUserQuestion{q("a", "x", "y")}},
		{name: "several questions", questions: []ai.AskUserQuestion{q("a", "x", "y"), q("b", "x", "y")}},
		{name: "confirmation", questions: []ai.AskUserQuestion{q("a", "x")}},
		{name: "no questions", wantErr: "expected 1 to 4 questions"},
		{name: "too many questions", questions: []ai.AskUserQuestion{q("a", "x", "y"), q("b", "x", "y"), q("c", "x", "y"), q("d", "x", "y"), q("e", "x", "y")}, wantErr: "expected 1 to 4 questions"},
		{name: "duplicate question id", questions: []ai.AskUserQuestion{q("a", "x", "y"), q("a", "x", "y")}, wantErr: "duplicate question id"},
		{name: "no options", questions: []ai.AskUserQuestion{q("a")}, wantErr: "expected 1 to 5 options"},
		{name: "too many options", questions: []ai.AskUserQuestion{q("a", "1", "2", "3", "4", "5", "6")}, wantErr: "expected 1 to 5 options"},
		{name: "duplicate option id", questions: []ai.AskUserQuestion{q("a", "x", "x")}, wantErr: "duplicate option id"},
		{name: "reserved option id", questions: []ai.AskUserQuestion{q("a", "x", "other")}, wantErr: "is reserved"},
		{name: "empty label", questions: []ai.AskUserQuestion{{ID: "a", Question: "a?", Options: []ai.AskUserOption{{ID: "x"}, {ID: "y", Label: "y"}}}}, wantErr: "label is required"},
		{name: "confirmation with another question", questions: []ai.AskUserQuestion{q("a", "x"), q("b", "x", "y")}, wantErr: "must be the only question"},
		{name: "multi-select confirmation", questions: []ai.AskUserQuestion{{ID: "a", Question: "a?", Options: opts("x"), MultiSelect: true}}, wantErr: "can't be multi_select"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var res *ai.AskUserResult
			_, err := s.CallTool(t.Context(), ai.RoleAssistant, ai.AskUserName, &res, &ai.AskUserArgs{Questions: tt.questions})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "awaiting_answer", res.Status)
		})
	}
}

func TestAskUserAnswers(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)

	askArgs := &ai.AskUserArgs{Questions: []ai.AskUserQuestion{
		{
			ID:       "tables",
			Question: "Which tables should the model join?",
			Options: []ai.AskUserOption{
				{ID: "orders", Label: "orders"},
				{ID: "customers", Label: "customers"},
			},
			MultiSelect: true,
		},
		{
			ID:       "incremental",
			Question: "Should it be incremental?",
			Options: []ai.AskUserOption{
				{ID: "yes", Label: "Yes"},
				{ID: "no", Label: "No"},
			},
		},
	}}

	tests := []struct {
		name    string
		answers func(callID string) []*ai.AskUserAnswerArgs
		want    string
		wantErr string
	}{
		{
			name: "multi-select with notes and a skipped question",
			answers: func(callID string) []*ai.AskUserAnswerArgs {
				return []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "tables", Selections: []ai.AskUserSelectionArgs{
					{OptionID: "orders"},
					{OptionID: "customers", Note: "only active ones"},
					{OptionID: "other", Note: "also add the refunds table"},
				}}}
			},
			want: `Answers to your questions:
1. "Which tables should the model join?"
   - orders
   - customers (note: only active ones)
   - Other: also add the refunds table
2. "Should it be incremental?"
   Skipped`,
		},
		{
			name: "single answer",
			answers: func(callID string) []*ai.AskUserAnswerArgs {
				return []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "incremental", Selections: []ai.AskUserSelectionArgs{{OptionID: "no"}}}}
			},
			want: `Answers to your questions:
1. "Which tables should the model join?"
   Skipped
2. "Should it be incremental?"
   - No`,
		},
		{
			name:    "no answers",
			answers: func(string) []*ai.AskUserAnswerArgs { return nil },
			wantErr: "at least one answer",
		},
		{
			name: "unknown option",
			answers: func(callID string) []*ai.AskUserAnswerArgs {
				return []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "incremental", Selections: []ai.AskUserSelectionArgs{{OptionID: "maybe"}}}}
			},
			wantErr: "unknown option",
		},
		{
			name: "two selections on single choice",
			answers: func(callID string) []*ai.AskUserAnswerArgs {
				return []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "incremental", Selections: []ai.AskUserSelectionArgs{{OptionID: "yes"}, {OptionID: "no"}}}}
			},
			wantErr: "only one selection",
		},
		{
			name: "other without a note",
			answers: func(callID string) []*ai.AskUserAnswerArgs {
				return []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "incremental", Selections: []ai.AskUserSelectionArgs{{OptionID: "other", Note: " "}}}}
			},
			wantErr: "a note is required",
		},
		{
			name: "unknown question",
			answers: func(callID string) []*ai.AskUserAnswerArgs {
				return []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "nope", Selections: []ai.AskUserSelectionArgs{{OptionID: "yes"}}}}
			},
			wantErr: "not found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newSession(t, rt, instanceID)
			callID := seedAskUser(t, s, askArgs)
			prompt, err := s.ResolveAskUserAnswers(tt.answers(callID))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, prompt)
		})
	}

	t.Run("routes to the agent that asked", func(t *testing.T) {
		s := newSession(t, rt, instanceID)
		callID := seedAskUser(t, s, askArgs)
		answers := []*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "incremental", Selections: []ai.AskUserSelectionArgs{{OptionID: "yes"}}}}
		prompt, err := s.ResolveAskUserAnswers(answers)
		require.NoError(t, err)

		var res *ai.RouterAgentResult
		_, err = s.CallTool(t.Context(), ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{
			Prompt:         prompt,
			Agent:          ai.AnalystAgentName,
			AskUserAnswers: answers,
			SkipHandoff:    true,
		})
		require.NoError(t, err)
		require.Equal(t, ai.DeveloperAgentName, res.Agent)

		// The answer turn makes the question stale, so it can't be answered again.
		_, err = s.ResolveAskUserAnswers(answers)
		require.ErrorContains(t, err, "not a pending ask_user call")
	})

	t.Run("question from an earlier turn", func(t *testing.T) {
		s := newSession(t, rt, instanceID)
		callID := seedAskUser(t, s, askArgs)
		seedAskUser(t, s, askArgs)
		_, err := s.ResolveAskUserAnswers([]*ai.AskUserAnswerArgs{{QuestionCallID: callID, QuestionID: "incremental", Selections: []ai.AskUserSelectionArgs{{OptionID: "yes"}}}})
		require.ErrorContains(t, err, "not a pending ask_user call")
	})
}

// seedAskUser adds a turn in which the developer agent calls ask_user, and returns the ask_user call's message ID.
func seedAskUser(t *testing.T, s *ai.Session, args *ai.AskUserArgs) string {
	var callID string
	_, err := s.Call(t.Context(), &ai.CallOptions{
		Role: ai.RoleUser,
		Name: ai.RouterAgentName,
		Args: &ai.RouterAgentArgs{Prompt: "Add a model"},
		Handler: func(ctx context.Context) (any, error) {
			_, err := ai.GetSession(ctx).Call(ctx, &ai.CallOptions{
				Role: ai.RoleUser,
				Name: ai.DeveloperAgentName,
				Args: &ai.DeveloperAgentArgs{Prompt: "Add a model"},
				Handler: func(ctx context.Context) (any, error) {
					res, err := ai.GetSession(ctx).CallTool(ctx, ai.RoleAssistant, ai.AskUserName, nil, args)
					if err != nil {
						return nil, err
					}
					callID = res.Call.ID
					return &ai.DeveloperAgentResult{Response: "Please answer the questions above."}, nil
				},
			})
			return &ai.RouterAgentResult{Agent: ai.DeveloperAgentName}, err
		},
	})
	require.NoError(t, err)
	return callID
}
