package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rilldata/rill/runtime"
)

const AskUserName = "ask_user"

// AskUserOtherOptionID is the reserved option ID for a free-text answer.
// The model never lists it; the UI always offers it, except on confirmations.
const AskUserOtherOptionID = "other"

const (
	askUserMaxQuestions = 4
	askUserMaxOptions   = 5
)

// AskUser lets an agent ask the user questions with clickable options in the Rill chat UI.
// The answers come back in the next turn's prompt (see Session.ResolveAskUserAnswers).
type AskUser struct{}

var _ Tool[*AskUserArgs, *AskUserResult] = (*AskUser)(nil)

type AskUserArgs struct {
	Questions []AskUserQuestion `json:"questions" jsonschema:"1 to 4 questions to ask together."`
}

type AskUserQuestion struct {
	ID          string          `json:"id" jsonschema:"Short ID of the question, unique within the call."`
	Question    string          `json:"question" jsonschema:"The question to ask. Make it self-contained and end it with a question mark."`
	Options     []AskUserOption `json:"options" jsonschema:"1 to 5 options. A single option is a confirmation, which must be the only question in the call. Do not add an 'Other' option; the UI always offers a free-text answer."`
	MultiSelect bool            `json:"multi_select,omitempty" jsonschema:"Set to true if the user may select several options."`
}

type AskUserOption struct {
	ID          string `json:"id" jsonschema:"Short ID of the option, unique within the question. Must not be 'other'."`
	Label       string `json:"label" jsonschema:"Short label shown on the option's button."`
	Description string `json:"description,omitempty" jsonschema:"Optional one-sentence explanation of the option."`
}

type AskUserResult struct {
	Status       string `json:"status"`
	Instructions string `json:"instructions"`
}

func (t *AskUser) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:  AskUserName,
		Title: "Ask user",
		Description: `Ask the user one or more questions, each with options that are shown as buttons. The user can also answer with free text.
Use it when the request is genuinely ambiguous and a wrong guess would waste significant work, or to confirm a destructive or costly action.
Do not use it for things you can find out yourself with other tools, or when a reasonable assumption would do.
After calling it, do not call any more tools; end your turn. The answers arrive in the user's next message.`,
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(false),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    true,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Asking...",
			"openai/toolInvocation/invoked":  "Asked",
		},
	}
}

func (t *AskUser) CheckAccess(ctx context.Context) (bool, error) {
	s := GetSession(ctx)
	if !s.Claims().Can(runtime.UseAI) {
		return false, nil
	}
	return isRillChatUserAgent(s), nil
}

func (t *AskUser) Handler(ctx context.Context, args *AskUserArgs) (*AskUserResult, error) {
	if len(args.Questions) == 0 || len(args.Questions) > askUserMaxQuestions {
		return nil, fmt.Errorf("expected 1 to %d questions, got %d", askUserMaxQuestions, len(args.Questions))
	}

	questionIDs := make(map[string]bool, len(args.Questions))
	for _, q := range args.Questions {
		if q.ID == "" {
			return nil, errors.New("question id is required")
		}
		if questionIDs[q.ID] {
			return nil, fmt.Errorf("duplicate question id %q", q.ID)
		}
		questionIDs[q.ID] = true
		if strings.TrimSpace(q.Question) == "" {
			return nil, fmt.Errorf("question %q: question text is required", q.ID)
		}

		if len(q.Options) == 0 || len(q.Options) > askUserMaxOptions {
			return nil, fmt.Errorf("question %q: expected 1 to %d options, got %d", q.ID, askUserMaxOptions, len(q.Options))
		}
		// A confirmation must stay one click.
		if len(q.Options) == 1 {
			if len(args.Questions) > 1 {
				return nil, fmt.Errorf("question %q: a single-option confirmation must be the only question", q.ID)
			}
			if q.MultiSelect {
				return nil, fmt.Errorf("question %q: a single-option confirmation can't be multi_select", q.ID)
			}
		}

		optionIDs := make(map[string]bool, len(q.Options))
		for _, o := range q.Options {
			if o.ID == "" {
				return nil, fmt.Errorf("question %q: option id is required", q.ID)
			}
			if strings.EqualFold(o.ID, AskUserOtherOptionID) {
				return nil, fmt.Errorf("question %q: option id %q is reserved; the UI always offers a free-text answer", q.ID, AskUserOtherOptionID)
			}
			if optionIDs[o.ID] {
				return nil, fmt.Errorf("question %q: duplicate option id %q", q.ID, o.ID)
			}
			optionIDs[o.ID] = true
			if strings.TrimSpace(o.Label) == "" {
				return nil, fmt.Errorf("question %q: option %q: label is required", q.ID, o.ID)
			}
		}
	}

	return &AskUserResult{
		Status:       "awaiting_answer",
		Instructions: "The questions are shown to the user with buttons. Do not call any more tools. End your turn with a one-sentence reply that does not repeat the questions or options.",
	}, nil
}

// AskUserAnswerArgs is the user's answer to one question of an ask_user call.
type AskUserAnswerArgs struct {
	QuestionCallID string                 `json:"question_call_id"`
	QuestionID     string                 `json:"question_id"`
	Selections     []AskUserSelectionArgs `json:"selections"`
}

type AskUserSelectionArgs struct {
	OptionID string `json:"option_id"`
	Note     string `json:"note,omitempty"`
}

// ResolveAskUserAnswers validates answers to the ask_user calls of the conversation's latest turn and builds the prompt that carries them to the agent.
// The prompt repeats the questions, since agents only replay their earlier calls and results, not the ask_user calls inside them.
// It must be called before the turn carrying the answers is added to the session.
func (s *Session) ResolveAskUserAnswers(answers []*AskUserAnswerArgs) (string, error) {
	if len(answers) == 0 {
		return "", errors.New("at least one answer is required")
	}

	// Only the latest turn's questions can be answered; any later turn makes them stale.
	// Since an answer is itself a new turn, this also rejects questions that were already answered.
	pending := s.pendingAskUserCalls()

	type answerKey struct{ callID, questionID string }
	byKey := make(map[answerKey]*AskUserAnswerArgs, len(answers))
	var owner string
	for _, a := range answers {
		call, ok := pending[a.QuestionCallID]
		if !ok {
			return "", fmt.Errorf("question call %q is not a pending ask_user call of the latest turn", a.QuestionCallID)
		}
		if owner == "" {
			owner = call.owner
		} else if owner != call.owner {
			return "", errors.New("answers must be to questions of the same agent")
		}
		q, ok := call.question(a.QuestionID)
		if !ok {
			return "", fmt.Errorf("question %q not found in call %q", a.QuestionID, a.QuestionCallID)
		}
		key := answerKey{a.QuestionCallID, a.QuestionID}
		if byKey[key] != nil {
			return "", fmt.Errorf("duplicate answer to question %q", a.QuestionID)
		}
		byKey[key] = a

		if len(a.Selections) == 0 {
			return "", fmt.Errorf("question %q: at least one selection is required", a.QuestionID)
		}
		if len(a.Selections) > 1 && !q.MultiSelect {
			return "", fmt.Errorf("question %q: only one selection is allowed", a.QuestionID)
		}
		seen := make(map[string]bool, len(a.Selections))
		for _, sel := range a.Selections {
			if seen[sel.OptionID] {
				return "", fmt.Errorf("question %q: duplicate selection %q", a.QuestionID, sel.OptionID)
			}
			seen[sel.OptionID] = true
			if sel.OptionID == AskUserOtherOptionID {
				if strings.TrimSpace(sel.Note) == "" {
					return "", fmt.Errorf("question %q: a note is required for %q", a.QuestionID, AskUserOtherOptionID)
				}
				continue
			}
			if _, ok := q.option(sel.OptionID); !ok {
				return "", fmt.Errorf("question %q: unknown option %q", a.QuestionID, sel.OptionID)
			}
		}
	}

	// List every pending question in order, so the agent knows which ones the user skipped.
	var b strings.Builder
	b.WriteString("Answers to your questions:")
	n := 0
	for _, call := range s.Messages(FilterByTool(AskUserName), FilterByType(MessageTypeCall)) {
		pc, ok := pending[call.ID]
		if !ok {
			continue
		}
		for _, q := range pc.args.Questions {
			n++
			fmt.Fprintf(&b, "\n%d. %q", n, q.Question)
			a := byKey[answerKey{call.ID, q.ID}]
			if a == nil {
				b.WriteString("\n   Skipped")
				continue
			}
			for _, sel := range a.Selections {
				if sel.OptionID == AskUserOtherOptionID {
					fmt.Fprintf(&b, "\n   - Other: %s", strings.TrimSpace(sel.Note))
					continue
				}
				o, _ := q.option(sel.OptionID)
				fmt.Fprintf(&b, "\n   - %s", o.Label)
				if note := strings.TrimSpace(sel.Note); note != "" {
					fmt.Fprintf(&b, " (note: %s)", note)
				}
			}
		}
	}
	return b.String(), nil
}

// askUserOwner returns the agent that asked the question the answers refer to.
func (s *Session) askUserOwner(answers []*AskUserAnswerArgs) (string, error) {
	if len(answers) == 0 {
		return "", errors.New("at least one answer is required")
	}
	call, ok := s.Message(FilterByID(answers[0].QuestionCallID), FilterByTool(AskUserName), FilterByType(MessageTypeCall))
	if !ok {
		return "", fmt.Errorf("question call %q not found", answers[0].QuestionCallID)
	}
	parent, ok := s.Message(FilterByID(call.ParentID))
	if !ok || parent.Type != MessageTypeCall {
		return "", fmt.Errorf("question call %q has no owning agent", call.ID)
	}
	return parent.Tool, nil
}

// pendingAskUserCall is a successful ask_user call of the latest turn.
type pendingAskUserCall struct {
	args  *AskUserArgs
	owner string
}

// pendingAskUserCalls returns the successful ask_user calls of the latest turn, keyed by call message ID.
func (s *Session) pendingAskUserCalls() map[string]*pendingAskUserCall {
	root := s.LatestRootCall()
	if root == nil {
		return nil
	}

	res := make(map[string]*pendingAskUserCall)
	for _, m := range s.MessagesWithDescendents(FilterByID(root.ID)) {
		if m.Tool != AskUserName || m.Type != MessageTypeCall {
			continue
		}
		// Skip calls that failed validation; the model never showed those to the user.
		result, ok := s.Message(FilterByParent(m.ID), FilterByType(MessageTypeResult))
		if !ok || result.ContentType == MessageContentTypeError {
			continue
		}
		parent, ok := s.Message(FilterByID(m.ParentID))
		if !ok {
			continue
		}
		args, err := s.UnmarshalMessageContent(m)
		if err != nil {
			continue
		}
		askArgs, ok := args.(*AskUserArgs)
		if !ok {
			continue
		}
		res[m.ID] = &pendingAskUserCall{args: askArgs, owner: parent.Tool}
	}
	return res
}

func (c *pendingAskUserCall) question(id string) (*AskUserQuestion, bool) {
	for i := range c.args.Questions {
		if c.args.Questions[i].ID == id {
			return &c.args.Questions[i], true
		}
	}
	return nil, false
}

func (q *AskUserQuestion) option(id string) (*AskUserOption, bool) {
	for i := range q.Options {
		if q.Options[i].ID == id {
			return &q.Options[i], true
		}
	}
	return nil, false
}
