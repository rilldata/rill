package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/metricsview"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/server/auth"
	"go.opentelemetry.io/otel/attribute"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Server) ListConversations(ctx context.Context, req *runtimev1.ListConversationsRequest) (*runtimev1.ListConversationsResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	if claims.UserID == "" && !claims.SkipChecks {
		// This case matches anonymous users on runtimes with auth enabled (i.e. on Rill Cloud).
		// This prevents anonymous users from seeing previous/other anonymous users' conversations.
		// (In Rill Developer, auth is disabled so SkipChecks is true for anonymous users.)
		return &runtimev1.ListConversationsResponse{}, nil
	}

	catalog, release, err := s.runtime.Catalog(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	defer release()

	sessions, err := catalog.FindAISessions(ctx, claims.UserID, req.UserAgentPattern)
	if err != nil {
		return nil, err
	}

	res := make([]*runtimev1.Conversation, len(sessions))
	for i, s := range sessions {
		res[i] = sessionToPB(s, nil)
	}
	return &runtimev1.ListConversationsResponse{
		Conversations: res,
	}, nil
}

func (s *Server) GetConversation(ctx context.Context, req *runtimev1.GetConversationRequest) (*runtimev1.GetConversationResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)

	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	session, err := s.ai.Session(ctx, &ai.SessionOptions{
		InstanceID: req.InstanceId,
		SessionID:  req.ConversationId,
		Claims:     claims,
	})
	if err != nil {
		return nil, err
	}

	messages := session.Messages()
	messagePBs := make([]*runtimev1.Message, 0, len(messages))
	for _, msg := range messages {
		pb, err := messageToPB(session, msg)
		if err != nil {
			return nil, err
		}
		messagePBs = append(messagePBs, pb)
	}

	return &runtimev1.GetConversationResponse{
		Conversation: sessionToPB(session.CatalogSession(), messagePBs),
		Messages:     messagePBs,
		IsOwner:      session.CatalogSession().OwnerID == claims.UserID,
	}, nil
}

func (s *Server) UpdateConversation(ctx context.Context, req *runtimev1.UpdateConversationRequest) (*runtimev1.UpdateConversationResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	catalog, release, err := s.runtime.Catalog(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	defer release()

	session, err := findOwnedAISession(ctx, catalog, claims, req.ConversationId)
	if err != nil {
		return nil, err
	}

	if req.Title != nil {
		session.Title = *req.Title
	}

	err = catalog.UpdateAISession(ctx, session)
	if err != nil {
		return nil, err
	}

	return &runtimev1.UpdateConversationResponse{}, nil
}

func (s *Server) DeleteConversation(ctx context.Context, req *runtimev1.DeleteConversationRequest) (*runtimev1.DeleteConversationResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	catalog, release, err := s.runtime.Catalog(ctx, req.InstanceId)
	if err != nil {
		return nil, err
	}
	defer release()

	_, err = findOwnedAISession(ctx, catalog, claims, req.ConversationId)
	if err != nil {
		return nil, err
	}

	err = catalog.DeleteAISession(ctx, req.ConversationId)
	if err != nil {
		return nil, err
	}

	return &runtimev1.DeleteConversationResponse{}, nil
}

func (s *Server) ShareConversation(ctx context.Context, req *runtimev1.ShareConversationRequest) (*runtimev1.ShareConversationResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	session, err := s.ai.Session(ctx, &ai.SessionOptions{
		InstanceID: req.InstanceId,
		SessionID:  req.ConversationId,
		Claims:     claims,
	})
	if err != nil {
		return nil, err
	}

	// This check prevents changing sharing boundaries on already shared conversations by non-owners.
	if session.CatalogSession().OwnerID != claims.UserID && !claims.SkipChecks {
		return nil, ErrForbidden
	}

	// unshare conversation
	if req.UntilMessageId == "none" {
		err = session.UpdateSharedUntilMessageID(ctx, "")
		if err != nil {
			return nil, err
		}
		err = session.Flush(ctx)
		if err != nil {
			return nil, err
		}
		return &runtimev1.ShareConversationResponse{}, nil
	}

	var preds []ai.Predicate
	if req.UntilMessageId == "" {
		preds = []ai.Predicate{ai.FilterByTool(ai.RouterAgentName), ai.FilterByType(ai.MessageTypeResult)}
	} else {
		preds = []ai.Predicate{ai.FilterByID(req.UntilMessageId)}
	}
	msg, ok := session.LatestMessage(preds...)
	if !ok {
		return nil, status.Errorf(codes.NotFound, "message with id %q not found in conversation %q", req.UntilMessageId, req.ConversationId)
	}
	if req.UntilMessageId != "" && !(msg.Tool == ai.RouterAgentName && msg.Type == ai.MessageTypeResult) {
		return nil, status.Errorf(codes.FailedPrecondition, "cannot share incomplete conversation as message with id %q is not a router agent result message", req.UntilMessageId)
	}

	// now save the session with the shared until message id and flush immediately
	err = session.UpdateSharedUntilMessageID(ctx, msg.ID)
	if err != nil {
		return nil, err
	}
	err = session.Flush(ctx)
	if err != nil {
		return nil, err
	}

	return &runtimev1.ShareConversationResponse{}, nil
}

func (s *Server) ForkConversation(ctx context.Context, req *runtimev1.ForkConversationRequest) (*runtimev1.ForkConversationResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	// The fork is a conversation in Rill's own UI, whichever client created the original.
	userAgent, err := s.completionUserAgent("")
	if err != nil {
		return nil, err
	}

	// Open the existing AI session, this will only contain messages the user has access to
	id, err := s.ai.ForkSession(ctx, &ai.SessionOptions{
		InstanceID: req.InstanceId,
		SessionID:  req.ConversationId,
		Claims:     claims,
		UserAgent:  userAgent,
	})
	if err != nil {
		return nil, err
	}

	return &runtimev1.ForkConversationResponse{
		ConversationId: id,
	}, nil
}

func (s *Server) ListTools(ctx context.Context, req *runtimev1.ListToolsRequest) (*runtimev1.ListToolsResponse, error) {
	// Access check
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	// List all registered tools
	var pbs []*aiv1.Tool
	for _, tool := range s.ai.Tools {
		pb, err := tool.AsProto()
		if err != nil {
			return nil, fmt.Errorf("failed to convert tool %q to proto: %w", tool.Name, err)
		}
		pbs = append(pbs, pb)
	}

	return &runtimev1.ListToolsResponse{
		Tools: pbs,
	}, nil
}

// ListAIModels implements RuntimeService.
func (s *Server) ListAIModels(ctx context.Context, req *runtimev1.ListAIModelsRequest) (*runtimev1.ListAIModelsResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	llm, release, err := s.runtime.AI(ctx, req.InstanceId)
	if err != nil {
		if errors.Is(err, runtime.ErrAINotConfigured) {
			return &runtimev1.ListAIModelsResponse{}, nil
		}
		return nil, err
	}
	defer release()

	// The AI connector may not offer a choice, such as Rill's managed AI.
	models := llm.Models()
	if models == nil {
		return &runtimev1.ListAIModelsResponse{}, nil
	}

	pbs := make([]*runtimev1.AIModel, 0, len(models.Models))
	for _, m := range models.Models {
		pbs = append(pbs, &runtimev1.AIModel{
			Id:            m.ID,
			DisplayName:   m.DisplayName,
			Efforts:       m.Efforts,
			DefaultEffort: m.DefaultEffort,
		})
	}
	return &runtimev1.ListAIModelsResponse{
		Models:       pbs,
		DefaultModel: models.DefaultModel,
	}, nil
}

// Complete runs a conversational AI completion with tool calling support.
func (s *Server) Complete(ctx context.Context, req *runtimev1.CompleteRequest) (resp *runtimev1.CompleteResponse, resErr error) {
	// Access check
	claims := auth.GetClaims(ctx, req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	// Apply configured timeout for AI completions
	cfg, err := s.runtime.InstanceConfig(ctx, req.InstanceId)
	if err != nil {
		return nil, fmt.Errorf("failed to load instance config: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.AICompletionTimeoutSeconds)*time.Second)
	defer cancel()

	// req.UiPagePath is deprecated and intentionally not read: the agents learn what the user is viewing from the analyst and developer contexts.
	ctx = ai.WithUIContext(ctx, s.uiContextFromPB(req.UiActions))

	// Validate request - either prompt, feedback context or ask_user answers must be provided
	if req.Prompt == "" && req.FeedbackAgentContext == nil && len(req.AskUserAnswers) == 0 {
		return nil, status.Error(codes.InvalidArgument, "prompt, feedback_agent_context or ask_user_answers must be provided")
	}

	userAgent, err := s.completionUserAgent(req.UserAgent)
	if err != nil {
		return nil, err
	}

	// Open the AI session
	session, err := s.ai.Session(ctx, &ai.SessionOptions{
		InstanceID: req.InstanceId,
		SessionID:  req.ConversationId,
		Claims:     claims,
		UserAgent:  userAgent,
	})
	if err != nil {
		return nil, err
	}
	defer func() {
		err := session.Flush(ctx)
		if err != nil {
			resErr = errors.Join(resErr, err)
		}
	}()

	// Apply the model and effort chosen for the conversation, if any
	err = s.updateModelChoice(ctx, req.InstanceId, session, req.Model, req.Effort)
	if err != nil {
		return nil, err
	}

	// Prepare agent args if provided
	analystAgentArgs := analystAgentArgsFromPB(req.AnalystAgentContext)
	// The locale is passed even without an analyst context, since the router would otherwise invoke the analyst agent without it.
	if req.Locale != "" {
		if analystAgentArgs == nil {
			analystAgentArgs = &ai.AnalystAgentArgs{}
		}
		analystAgentArgs.Locale = req.Locale
	}
	var developerAgentArgs *ai.DeveloperAgentArgs
	if req.DeveloperAgentContext != nil {
		developerAgentArgs = &ai.DeveloperAgentArgs{
			InitProject:     req.DeveloperAgentContext.InitProject,
			CurrentFilePath: req.DeveloperAgentContext.CurrentFilePath,
		}
	}
	var feedbackAgentArgs *ai.FeedbackAgentArgs
	if req.FeedbackAgentContext != nil {
		feedbackAgentArgs = &ai.FeedbackAgentArgs{
			TargetMessageID: req.FeedbackAgentContext.TargetMessageId,
			Sentiment:       req.FeedbackAgentContext.Sentiment,
			Categories:      req.FeedbackAgentContext.Categories,
			Comment:         req.FeedbackAgentContext.Comment,
		}
	}

	// Answers to the ask_user questions of the previous turn replace the prompt
	prompt := req.Prompt
	askUserAnswers := askUserAnswersFromPB(req.AskUserAnswers)
	if len(askUserAnswers) > 0 {
		prompt, err = session.ResolveAskUserAnswers(askUserAnswers)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}

	// Make the call
	var res *ai.RouterAgentResult
	msg, err := session.CallTool(ctx, ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{
		Prompt:             prompt,
		Agent:              req.Agent,
		AnalystAgentArgs:   analystAgentArgs,
		DeveloperAgentArgs: developerAgentArgs,
		FeedbackAgentArgs:  feedbackAgentArgs,
		AskUserAnswers:     askUserAnswers,
	})
	if err != nil && msg == nil {
		// We only return errors when msg == nil. When msg != nil, the error was a tool call error, which will be captured in the messages.
		return nil, err
	}

	// Lookup the result message and all its descendents
	msgs := session.MessagesWithDescendents(ai.FilterByID(msg.Call.ID))

	// Build result
	pbs := make([]*runtimev1.Message, 0, len(msgs))
	for _, msg := range msgs {
		pb, err := messageToPB(session, msg)
		if err != nil {
			return nil, err
		}
		pbs = append(pbs, pb)
	}

	return &runtimev1.CompleteResponse{
		ConversationId: session.ID(),
		Messages:       pbs,
	}, nil
}

// CompleteStreaming implements RuntimeService
func (s *Server) CompleteStreaming(req *runtimev1.CompleteStreamingRequest, stream runtimev1.RuntimeService_CompleteStreamingServer) (resErr error) {
	// Access check
	claims := auth.GetClaims(stream.Context(), req.InstanceId)
	if !claims.Can(runtime.UseAI) {
		return ErrForbidden
	}

	// Apply configured timeout for AI completions
	cfg, err := s.runtime.InstanceConfig(stream.Context(), req.InstanceId)
	if err != nil {
		return fmt.Errorf("failed to load instance config: %w", err)
	}
	ctx, cancel := context.WithTimeout(stream.Context(), time.Duration(cfg.AICompletionTimeoutSeconds)*time.Second)
	defer cancel()

	// req.UiPagePath is deprecated and intentionally not read: the agents learn what the user is viewing from the analyst and developer contexts.
	ctx = ai.WithUIContext(ctx, s.uiContextFromPB(req.UiActions))

	// Validate request - either prompt, feedback context or ask_user answers must be provided
	if req.Prompt == "" && req.FeedbackAgentContext == nil && len(req.AskUserAnswers) == 0 {
		return status.Error(codes.InvalidArgument, "prompt, feedback_agent_context or ask_user_answers must be provided")
	}

	userAgent, err := s.completionUserAgent(req.UserAgent)
	if err != nil {
		return err
	}

	// Open the AI session
	session, err := s.ai.Session(ctx, &ai.SessionOptions{
		InstanceID: req.InstanceId,
		SessionID:  req.ConversationId,
		Claims:     claims,
		UserAgent:  userAgent,
	})
	if err != nil {
		return err
	}
	defer func() {
		err := session.Flush(ctx)
		if err != nil {
			resErr = errors.Join(resErr, err)
		}
	}()

	// Apply the model and effort chosen for the conversation, if any
	err = s.updateModelChoice(ctx, req.InstanceId, session, req.Model, req.Effort)
	if err != nil {
		return err
	}

	// Open subscription for session messages and stream them to the client in the background.
	// Before returning, which ends the stream, wait for it to send the messages it received, such as the call's result.
	subCh := session.Subscribe()
	sent := make(chan struct{})
	defer func() {
		session.Unsubscribe(subCh)
		<-sent
	}()
	go func() {
		defer close(sent)

		// Handle panics (it's a separate goroutine so the middleware won't catch panics)
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("panic in CompleteStreaming subscription goroutine", zap.Any("recover", r), zap.Stack("stack"))
			}
		}()

		// Read messages until the context is done or the tool call finished.
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-subCh:
				if !ok {
					return
				}
				pb, err := messageToPB(session, msg)
				if err != nil {
					s.logger.Error("failed to convert AI message to protobuf", zap.Error(err))
					continue
				}
				err = stream.Send(&runtimev1.CompleteStreamingResponse{
					ConversationId: msg.SessionID,
					Message:        pb,
				})
				if err != nil {
					s.logger.Warn("failed to send AI message to stream", zap.Error(err))
				}
			}
		}
	}()

	// Prepare optional context args
	analystAgentArgs := analystAgentArgsFromPB(req.AnalystAgentContext)
	// The locale is passed even without an analyst context, since the router would otherwise invoke the analyst agent without it.
	if req.Locale != "" {
		if analystAgentArgs == nil {
			analystAgentArgs = &ai.AnalystAgentArgs{}
		}
		analystAgentArgs.Locale = req.Locale
	}
	var developerAgentArgs *ai.DeveloperAgentArgs
	if req.DeveloperAgentContext != nil {
		developerAgentArgs = &ai.DeveloperAgentArgs{
			InitProject:     req.DeveloperAgentContext.InitProject,
			CurrentFilePath: req.DeveloperAgentContext.CurrentFilePath,
		}
	}
	var feedbackAgentArgs *ai.FeedbackAgentArgs
	if req.FeedbackAgentContext != nil {
		feedbackAgentArgs = &ai.FeedbackAgentArgs{
			TargetMessageID: req.FeedbackAgentContext.TargetMessageId,
			Sentiment:       req.FeedbackAgentContext.Sentiment,
			Categories:      req.FeedbackAgentContext.Categories,
			Comment:         req.FeedbackAgentContext.Comment,
		}
	}

	// Answers to the ask_user questions of the previous turn replace the prompt
	prompt := req.Prompt
	askUserAnswers := askUserAnswersFromPB(req.AskUserAnswers)
	if len(askUserAnswers) > 0 {
		prompt, err = session.ResolveAskUserAnswers(askUserAnswers)
		if err != nil {
			return status.Error(codes.InvalidArgument, err.Error())
		}
	}

	// Make the call
	var res *ai.RouterAgentResult
	msg, err := session.CallTool(ctx, ai.RoleUser, ai.RouterAgentName, &res, ai.RouterAgentArgs{
		Prompt:             prompt,
		Agent:              req.Agent,
		AnalystAgentArgs:   analystAgentArgs,
		DeveloperAgentArgs: developerAgentArgs,
		FeedbackAgentArgs:  feedbackAgentArgs,
		AskUserAnswers:     askUserAnswers,
	})
	if err != nil && !errors.Is(err, context.Canceled) && msg == nil {
		// We only return errors when msg == nil. When msg != nil, the error was a tool call error, which will be captured in the messages.
		return err
	}
	return nil
}

// updateModelChoice stores a model and effort requested for a conversation on the session.
// An empty model keeps the conversation's model, and an empty effort means the model's default effort.
// A model or effort the AI connector doesn't offer falls back to its defaults (see drivers.AIModels.Resolve),
// so a choice remembered by the client never fails the request.
func (s *Server) updateModelChoice(ctx context.Context, instanceID string, session *ai.Session, model, effort string) error {
	if model == "" && effort == "" {
		return nil
	}

	llm, release, err := s.runtime.AI(ctx, instanceID)
	if err != nil {
		return err
	}
	defer release()
	models := llm.Models()
	if models == nil {
		// The AI connector doesn't offer a choice, such as Rill's managed AI.
		return nil
	}

	if model == "" {
		model, _ = session.ModelChoice()
	}
	session.UpdateModelChoice(models.Resolve(model, effort))
	return nil
}

// Limits for browser-supplied UI actions.
// They keep the display metadata that is included in an LLM system message small and predictable.
// The label limit counts characters (runes), not bytes, matching the label truncation in ui-actions.ts on the browser side.
const (
	maxUIActions          = 100
	maxUIActionIDBytes    = 128
	maxUIActionLabelRunes = 256
)

// uiContextFromPB converts the browser-supplied UI actions of a chat request to the transient context the agents read.
// The UI context is optional, best-effort metadata, so it must never cause the chat request to fail:
// oversized labels are truncated, malformed actions are dropped and the list is capped after validation.
// Dropping an action only removes it from the set the agent may click, which click_ui validates against this same context.
// Any dropped action is logged so a page that outgrows the cap is noticed instead of silently losing actions.
func (s *Server) uiContextFromPB(pbActions []*runtimev1.UIAction) *ai.UIContext {
	if len(pbActions) == 0 {
		return nil
	}

	actions := make([]ai.UIAction, 0, len(pbActions))
	for _, action := range pbActions {
		if action == nil || action.Id == "" || len(action.Id) > maxUIActionIDBytes {
			continue
		}
		label := action.Label
		if r := []rune(label); len(r) > maxUIActionLabelRunes {
			label = string(r[:maxUIActionLabelRunes])
		}
		actions = append(actions, ai.UIAction{ID: action.Id, Label: label})
	}
	if len(actions) > maxUIActions {
		actions = actions[:maxUIActions]
	}
	if len(actions) != len(pbActions) {
		s.logger.Warn("chat: some ui_actions were dropped from the UI context", zap.Int("received", len(pbActions)), zap.Int("kept", len(actions)), zap.Int("limit", maxUIActions))
	}

	return &ai.UIContext{Actions: actions}
}

// completionUserAgentRegexp matches the user agents that clients may set on completion requests.
// They must be Rill clients ("rill/..."), since only those get the in-app agents and are listed in Rill's UI.
var completionUserAgentRegexp = regexp.MustCompile(`^rill/[a-z0-9._/-]{1,59}$`)

// completionUserAgent returns the user agent to record on a conversation created by a completion request.
// A client can name itself (e.g. "rill/slack"); otherwise the conversation is recorded as one in Rill's own UI.
func (s *Server) completionUserAgent(userAgent string) (string, error) {
	if userAgent != "" {
		if !completionUserAgentRegexp.MatchString(userAgent) {
			return "", status.Errorf(codes.InvalidArgument, "invalid user_agent %q: it must match %s", userAgent, completionUserAgentRegexp.String())
		}
		return userAgent, nil
	}
	version := s.runtime.Version().Number
	if version == "" {
		version = "unknown"
	}
	return fmt.Sprintf("rill/%s", version), nil
}

func askUserAnswersFromPB(pbs []*runtimev1.AskUserAnswer) []*ai.AskUserAnswerArgs {
	if len(pbs) == 0 {
		return nil
	}
	res := make([]*ai.AskUserAnswerArgs, len(pbs))
	for i, pb := range pbs {
		sels := make([]ai.AskUserSelectionArgs, len(pb.Selections))
		for j, sel := range pb.Selections {
			sels[j] = ai.AskUserSelectionArgs{OptionID: sel.OptionId, Note: sel.Note}
		}
		res[i] = &ai.AskUserAnswerArgs{
			QuestionCallID: pb.QuestionCallId,
			QuestionID:     pb.QuestionId,
			Selections:     sels,
		}
	}
	return res
}

// analystAgentArgsFromPB converts the analyst agent context of a completion request to the analyst agent's arguments.
func analystAgentArgsFromPB(pb *runtimev1.AnalystAgentContext) *ai.AnalystAgentArgs {
	if pb == nil {
		return nil
	}

	wherePerMetricsView := map[string]*metricsview.Expression{}
	for m, e := range pb.WherePerMetricsView {
		wherePerMetricsView[m] = metricsview.NewExpressionFromProto(e)
	}

	args := &ai.AnalystAgentArgs{
		Explore:             pb.Explore,
		Canvas:              pb.Canvas,
		CanvasComponent:     pb.CanvasComponent,
		WherePerMetricsView: wherePerMetricsView,
		Dimensions:          pb.Dimensions,
		Measures:            pb.Measures,
		Where:               metricsview.NewExpressionFromProto(pb.Where),
		DisableCharts:       pb.DisableCharts,
	}
	// An unset timestamp converts to the Unix epoch, not to the zero time that means "no time range".
	if pb.TimeStart != nil {
		args.TimeStart = pb.TimeStart.AsTime()
	}
	if pb.TimeEnd != nil {
		args.TimeEnd = pb.TimeEnd.AsTime()
	}
	return args
}

// CompleteStreamingHandler is a HTTP handler that wraps CompleteStreaming and maps it to SSE.
// This is required as vanguard doesn't currently map streaming RPCs to SSE, so we register this handler manually override the behavior
func (s *Server) CompleteStreamingHandler(w http.ResponseWriter, req *http.Request) {
	// Observability
	ctx := req.Context()
	instanceID := req.PathValue("instance_id")
	observability.AddRequestAttributes(ctx,
		attribute.String("args.instance_id", instanceID),
	)

	// Access check
	if !auth.GetClaims(ctx, instanceID).Can(runtime.UseAI) {
		http.Error(w, "action not allowed", http.StatusUnauthorized)
		return
	}

	// Apply configured timeout for AI chat
	cfg, err := s.runtime.InstanceConfig(ctx, instanceID)
	if err != nil {
		http.Error(w, fmt.Sprintf("failed to load instance config: %v", err), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(cfg.AICompletionTimeoutSeconds)*time.Second)
	defer cancel()
	req = req.WithContext(ctx)

	// Build request. Note we try to support both GET and POST.
	completeReq := &runtimev1.CompleteStreamingRequest{}
	if req.Method == http.MethodGet {
		// Parse from query parameters
		completeReq.ConversationId = req.URL.Query().Get("conversationId")
		completeReq.Prompt = req.URL.Query().Get("prompt")
	} else {
		// Parse from JSON body
		body, err := io.ReadAll(req.Body)
		if err != nil {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		if err := protojson.Unmarshal(body, completeReq); err != nil {
			http.Error(w, "failed to parse request body", http.StatusBadRequest)
			return
		}
	}
	completeReq.InstanceId = instanceID // Set instance ID from path

	// Start goroutine that calls CompleteStreaming and publishes responses to a channel.
	// It stops sending once serveSSEUntilClose returns, which happens early if the client disconnects.
	events := make(chan *sseEvent)
	served := make(chan struct{})
	sendEvent := func(ev *sseEvent) error {
		select {
		case events <- ev:
			return nil
		case <-served:
			return errors.New("the client stopped receiving events")
		}
	}
	go func() {
		// Handle panics (it's a separate goroutine so the middleware won't catch panics)
		defer func() {
			if r := recover(); r != nil {
				s.logger.Error("panic in CompleteStreamingHandler subscription goroutine", zap.Any("recover", r), zap.Stack("stack"))
			}
		}()

		// We must close the events channel when done to make sure the SSE handler returns
		defer close(events)

		// Create the shim that implements RuntimeService_CompleteStreamingServer
		shim := &grpcStreamingShim[*runtimev1.CompleteStreamingResponse]{
			ctx: ctx,
			fn: func(data []byte) error {
				return sendEvent(&sseEvent{Data: data})
			},
		}

		// Call the existing CompleteStreaming implementation with our shim
		err := s.CompleteStreaming(completeReq, shim)
		if err != nil {
			code := codes.Unknown
			msg := err.Error()
			if s, ok := status.FromError(err); ok {
				code = s.Code()
				msg = s.Message()
			}

			errJSON, err := json.Marshal(map[string]string{"code": code.String(), "error": msg})
			if err != nil {
				s.logger.Error("failed to marshal error as json", zap.Error(err))
			}

			_ = sendEvent(&sseEvent{
				Event: "error",
				Data:  errJSON,
			})
		}
	}()

	// Serve the SSE stream.
	// This returns when the background goroutine calls close(events), or when writing to the client fails.
	serveSSEUntilClose(w, events)
	close(served)
}

func (s *Server) GetAIMessage(ctx context.Context, req *runtimev1.GetAIMessageRequest) (*runtimev1.GetAIMessageResponse, error) {
	claims := auth.GetClaims(ctx, req.InstanceId)

	if !claims.Can(runtime.UseAI) {
		return nil, ErrForbidden
	}

	session, err := s.ai.Session(ctx, &ai.SessionOptions{
		InstanceID: req.InstanceId,
		SessionID:  req.ConversationId,
		Claims:     claims,
	})
	if err != nil {
		return nil, err
	}

	msg, ok := session.Message(ai.FilterByID(req.MessageId))
	if !ok {
		return nil, status.Errorf(codes.NotFound, "message %q not found in conversation %q", req.MessageId, req.ConversationId)
	}

	pbMsg, err := messageToPB(session, msg)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to convert message to protobuf: %v", err)
	}

	var resPbMsg *runtimev1.Message
	resMsg, ok := session.Message(ai.FilterByParent(req.MessageId), ai.FilterByType(ai.MessageTypeResult))
	// Don't throw if there is no result message.
	if ok {
		resPbMsg, err = messageToPB(session, resMsg)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "failed to convert message to protobuf: %v", err)
		}
	}

	return &runtimev1.GetAIMessageResponse{
		Message: pbMsg,
		Result:  resPbMsg,
	}, nil
}

// sessionToPB converts a drivers.AISession to a runtimev1.Conversation.
// findOwnedAISession loads an AI session and verifies the caller owns it.
// Anonymous callers never own a session, except in Rill Developer where SkipChecks is true.
func findOwnedAISession(ctx context.Context, catalog drivers.CatalogStore, claims *runtime.SecurityClaims, sessionID string) (*drivers.AISession, error) {
	session, err := catalog.FindAISession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !claims.SkipChecks && (claims.UserID == "" || session.OwnerID != claims.UserID) {
		return nil, ErrForbidden
	}
	return session, nil
}

func sessionToPB(s *drivers.AISession, messages []*runtimev1.Message) *runtimev1.Conversation {
	return &runtimev1.Conversation{
		Id:        s.ID,
		OwnerId:   s.OwnerID,
		Title:     strings.ToValidUTF8(s.Title, "\uFFFD"),
		UserAgent: s.UserAgent,
		Model:     s.Model,
		Effort:    s.Effort,
		CreatedOn: timestamppb.New(s.CreatedOn),
		UpdatedOn: timestamppb.New(s.UpdatedOn),
		Messages:  messages,
	}
}

// messageToPB converts an ai.Message to a runtimev1.Message.
func messageToPB(s *ai.Session, msg *ai.Message) (*runtimev1.Message, error) {
	// If it's the top-level router_agent tool call, parse its content and return a plain text block with the prompt/response.
	// In other cases, handle it as a normal block.
	var block *aiv1.ContentBlock
	if msg.Tool == ai.RouterAgentName {
		var text string
		switch msg.Type {
		case ai.MessageTypeCall:
			args, err := s.UnmarshalMessageContent(msg)
			if err != nil {
				return nil, err
			}
			text = args.(*ai.RouterAgentArgs).Prompt
		case ai.MessageTypeResult:
			switch msg.ContentType {
			case ai.MessageContentTypeJSON:
				res, err := s.UnmarshalMessageContent(msg)
				if err != nil {
					return nil, err
				}
				text = res.(*ai.RouterAgentResult).Response
			case ai.MessageContentTypeError:
				text = fmt.Sprintf("Error: %s", msg.Content)
			default:
				text = msg.Content
			}
		default:
			text = msg.Content
		}

		block = &aiv1.ContentBlock{
			BlockType: &aiv1.ContentBlock_Text{
				Text: text,
			},
		}
	} else {
		var err error
		block, err = messageContentToPB(msg)
		if err != nil {
			return nil, err
		}
	}

	// The roles used by the `ai` package do not map to conventional LLM roles, so we change them here.
	// TODO: Refactor such that this is not needed.
	var role string
	switch msg.Type {
	case ai.MessageTypeCall:
		if msg.Tool == ai.RouterAgentName {
			role = "user"
		} else {
			role = "assistant"
		}
	case ai.MessageTypeResult:
		if msg.Tool == ai.RouterAgentName {
			role = "assistant"
		} else {
			role = "tool"
		}
	default:
		if msg.Role == ai.RoleSystem {
			role = "system"
		} else {
			role = "assistant"
		}
	}

	return &runtimev1.Message{
		Id:          msg.ID,
		ParentId:    msg.ParentID,
		CreatedOn:   timestamppb.New(msg.Time),
		UpdatedOn:   timestamppb.New(msg.Time),
		Index:       uint32(msg.Index),
		Role:        role,
		Type:        string(msg.Type),
		Tool:        msg.Tool,
		ContentType: string(msg.ContentType),
		ContentData: msg.Content,
		Content:     []*aiv1.ContentBlock{block},
	}, nil
}

// messageContentToPB converts an ai.Message Content to a aiv1.ContentBlock.
func messageContentToPB(msg *ai.Message) (*aiv1.ContentBlock, error) {
	switch msg.Type {
	case ai.MessageTypeProgress:
		return &aiv1.ContentBlock{
			BlockType: &aiv1.ContentBlock_Text{
				Text: msg.Content,
			},
		}, nil
	case ai.MessageTypeCall:
		if msg.ContentType != ai.MessageContentTypeJSON {
			return nil, fmt.Errorf("unexpected content type %q for tool call message %q", msg.ContentType, msg.ID)
		}
		var input map[string]any
		err := json.Unmarshal([]byte(msg.Content), &input)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal JSON content: %w", err)
		}
		inputPB, err := structpb.NewStruct(input)
		if err != nil {
			return nil, fmt.Errorf("failed to convert tool call input to StructPB: %w", err)
		}

		return &aiv1.ContentBlock{
			BlockType: &aiv1.ContentBlock_ToolCall{
				ToolCall: &aiv1.ToolCall{
					Id:    msg.ID,
					Name:  msg.Tool,
					Input: inputPB,
				},
			},
		}, nil
	case ai.MessageTypeResult:
		return &aiv1.ContentBlock{
			BlockType: &aiv1.ContentBlock_ToolResult{
				ToolResult: &aiv1.ToolResult{
					Id:      msg.ParentID,
					Content: msg.Content,
					IsError: msg.ContentType == ai.MessageContentTypeError,
				},
			},
		}, nil
	default:
		return nil, fmt.Errorf("unexpected message type %q for message %q", msg.Type, msg.ID)
	}
}
