package server_test

import (
	"context"
	"testing"
	"time"
	"unicode/utf8"

	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestConversations(t *testing.T) {
	// Skip in CI since we make real LLM calls.
	testmode.Expensive(t)

	// Setup test runtime and server with an LLM configured.
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AIConnector: "openai",
		Files: map[string]string{
			"models/orders.yaml": `
type: model
materialize: true
sql: |
  SELECT '2025-01-01T00:00:00Z'::TIMESTAMP AS event_time, 'United States' AS country, 100 AS revenue
  UNION ALL
  SELECT '2025-01-01T00:00:00Z'::TIMESTAMP AS event_time, 'Denmark' AS country, 10 AS revenue
  UNION ALL
  SELECT '2025-01-02T00:00:00Z'::TIMESTAMP AS event_time, 'United States' AS country, 100 AS revenue
  UNION ALL
  SELECT '2025-01-02T00:00:00Z'::TIMESTAMP AS event_time, 'Denmark' AS country, 10 AS revenue
`,
			"metrics/orders.yaml": `
type: metrics_view
model: orders
timeseries: event_time
dimensions:
- column: country
measures:
- name: count
  expression: COUNT(*)
- name: revenue
  expression: SUM(revenue)
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 4, 0, 0)

	// Create test server
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// Create test context with claims (to test conversation listings, which filter by user ID)
	fooCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "foo",
		Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI}, // Sufficient for analyst_agent, excludes developer agents
	})

	// Ask a question
	res1, err := srv.Complete(fooCtx, &runtimev1.CompleteRequest{
		InstanceId: instanceID,
		Prompt:     "What are the names of the available metrics views?",
	})
	require.NoError(t, err)
	require.NotEmpty(t, res1.ConversationId)
	require.NotEmpty(t, res1.Messages)
	require.Len(t, res1.Messages, 6)

	// Ask another question in the same conversation
	res2, err := srv.Complete(fooCtx, &runtimev1.CompleteRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
		Prompt:         "Can you simply repeat your previous answer? Don't make any tool calls.",
	})
	require.NoError(t, err)
	require.Equal(t, res2.ConversationId, res1.ConversationId)
	require.NotEmpty(t, res2.Messages)
	require.Len(t, res2.Messages, 4)

	// Ask a question in a new conversation
	res3, err := srv.Complete(fooCtx, &runtimev1.CompleteRequest{
		InstanceId: instanceID,
		Prompt:     "What are the names of the available metrics views?",
	})
	require.NoError(t, err)
	require.NotEmpty(t, res3.ConversationId)
	require.NotEqual(t, res3.ConversationId, res1.ConversationId)
	require.NotEmpty(t, res3.Messages)

	// Check it persisted the messages in the first conversation
	get1, err := srv.GetConversation(fooCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
	})
	require.NoError(t, err)
	require.Len(t, get1.Messages, len(res1.Messages)+len(res2.Messages))

	// Check it persisted the messages in the second conversation
	get2, err := srv.GetConversation(fooCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res3.ConversationId,
	})
	require.NoError(t, err)
	require.Len(t, get2.Messages, len(res3.Messages))

	// Check it lists the conversations
	list1, err := srv.ListConversations(fooCtx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list1.Conversations, 2)

	// Check user agent pattern filtering works correctly.
	// Filter for "rill" conversations only (prefix match).
	list4, err := srv.ListConversations(fooCtx, &runtimev1.ListConversationsRequest{
		InstanceId:       instanceID,
		UserAgentPattern: "rill/%",
	})
	require.NoError(t, err)
	require.Len(t, list4.Conversations, 2)

	// Filter for "mcp" conversations (should be none since all conversations are rill).
	list5, err := srv.ListConversations(fooCtx, &runtimev1.ListConversationsRequest{
		InstanceId:       instanceID,
		UserAgentPattern: "mcp%",
	})
	require.NoError(t, err)
	require.Len(t, list5.Conversations, 0)

	// Check that getting a message on a non-existent conversation returns an error.
	_, err = srv.GetAIMessage(fooCtx, &runtimev1.GetAIMessageRequest{
		InstanceId:     instanceID,
		ConversationId: "doesntexist",
		MessageId:      "doesntexist",
	})
	require.ErrorContains(t, err, "failed to find session")
	// Check that getting a non-existent message on a existing conversation returns an error.
	_, err = srv.GetAIMessage(fooCtx, &runtimev1.GetAIMessageRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
		MessageId:      "doesntexist",
	})
	require.ErrorContains(t, err, "not found in conversation")
	// Happy path for getting a message.
	msgRes, err := srv.GetAIMessage(fooCtx, &runtimev1.GetAIMessageRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
		MessageId:      res1.Messages[0].Id,
	})
	require.NoError(t, err)
	require.Equal(t, res1.Messages[0], msgRes.Message)
	require.Equal(t, res1.Messages[5], msgRes.Result)

	// Check it errors if completing a conversation that doesn't exist
	_, err = srv.Complete(fooCtx, &runtimev1.CompleteRequest{
		InstanceId:     instanceID,
		ConversationId: "doesntexist",
		Prompt:         "What is 2 + 2?",
	})
	require.ErrorContains(t, err, "failed to find")

	// Share the first conversation and then continue it.
	_, err = srv.ShareConversation(fooCtx, &runtimev1.ShareConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
	})
	require.NoError(t, err)
	sharedLen := len(res1.Messages) + len(res2.Messages)
	res5, err := srv.Complete(fooCtx, &runtimev1.CompleteRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
		Prompt:         "Summarize the answer in one short sentence.",
	})
	require.NoError(t, err)
	get4, err := srv.GetConversation(fooCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
	})
	require.NoError(t, err)
	require.Len(t, get4.Messages, sharedLen+len(res5.Messages))

	// Check that another user can read a shared conversation until the shared message id but can't list it.
	barCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "bar",
		Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI}, // Sufficient for analyst_agent, excludes developer agents
	})
	get5, err := srv.GetConversation(barCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
	})
	require.NoError(t, err)
	require.False(t, get5.IsOwner)
	require.Len(t, get5.Messages, sharedLen) // Only the shared messages are visible res5.Messages are not visible
	list2, err := srv.ListConversations(barCtx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list2.Conversations, 0)

	// Check that a user can fork a shared conversation and see it in their list.
	fork, err := srv.ForkConversation(barCtx, &runtimev1.ForkConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res1.ConversationId,
	})
	require.NoError(t, err)
	require.NotEmpty(t, fork.ConversationId)
	require.NotEqual(t, fork.ConversationId, res1.ConversationId)
	get6, err := srv.GetConversation(barCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
	})
	require.NoError(t, err)
	require.True(t, get6.IsOwner)
	require.Len(t, get6.Messages, sharedLen)
	list7, err := srv.ListConversations(barCtx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list7.Conversations, 1)
	// The forked conversation can be continued by the new user.
	res6, err := srv.Complete(barCtx, &runtimev1.CompleteRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
		Prompt:         "Now, summarize the answer in one short sentence.",
	})
	require.NoError(t, err)
	get7, err := srv.GetConversation(barCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
	})
	require.NoError(t, err)
	require.Len(t, get7.Messages, sharedLen+len(res6.Messages))

	// check that the original owner still cannot see the forked conversation
	list8, err := srv.ListConversations(fooCtx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list8.Conversations, 2) // still only the two original conversations

	// fork conversation can be shared by the new user
	_, err = srv.ShareConversation(barCtx, &runtimev1.ShareConversationRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
	})
	require.NoError(t, err)

	// original owner can now see the shared forked conversation
	get8, err := srv.GetConversation(fooCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
	})
	require.NoError(t, err)
	require.Len(t, get8.Messages, sharedLen+len(res6.Messages)) // all messages are visible now

	// conversation can be unshared using ShareConversation API with "none" as until_message_id
	_, err = srv.ShareConversation(barCtx, &runtimev1.ShareConversationRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
		UntilMessageId: "none",
	})
	require.NoError(t, err)

	// original owner can no longer see the unshared forked conversation
	_, err = srv.GetConversation(fooCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: fork.ConversationId,
	})
	require.Error(t, err)

	// Check that an anonymous user can create a conversation
	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "",
		Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI}, // Sufficient for analyst_agent, excludes developer agents
	})
	res4, err := srv.Complete(ctx, &runtimev1.CompleteRequest{
		InstanceId: instanceID,
		Prompt:     "What are the names of the available metrics views?",
	})
	require.NoError(t, err)
	require.NotEmpty(t, res1.ConversationId)
	require.NotEmpty(t, res1.Messages)
	require.Len(t, res1.Messages, 6)

	// Check that an anonymous user cannot list conversations, even their own (since we don't know if it's the same or a different anonymous user).
	list3, err := srv.ListConversations(ctx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list3.Conversations, 0)

	// Check that an anonymous user with SkipChecks can list and get conversations.
	// (This matches Rill Developer behavior where auth is disabled.)
	ctx = auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "",
		Permissions: runtime.AllPermissions,
		SkipChecks:  true,
	})
	list6, err := srv.ListConversations(ctx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list6.Conversations, 1)
	require.Equal(t, res4.ConversationId, list6.Conversations[0].Id)
	get3, err := srv.GetConversation(ctx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: res4.ConversationId,
	})
	require.NoError(t, err)
	require.Len(t, get3.Messages, len(res4.Messages))
}

func TestAnonymousSessionAccess(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// Claims for an anonymous and authenticated user.
	anonClaims := &runtime.SecurityClaims{
		UserID:      "",
		Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI},
	}
	authedClaims := &runtime.SecurityClaims{
		UserID:      "foo",
		Permissions: []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI},
	}

	// Create an anonymous session with a message directly to avoid LLM calls and keep the test cheap.
	runner := ai.NewRunner(rt, activity.NewNoopClient())
	sess, err := runner.Session(t.Context(), &ai.SessionOptions{
		InstanceID:        instanceID,
		CreateIfNotExists: true,
		Claims:            anonClaims,
		UserAgent:         "test",
	})
	require.NoError(t, err)
	msg, err := sess.CallTool(t.Context(), ai.RoleUser, ai.ListMetricsViewsName, nil, &ai.ListMetricsViewsArgs{})
	require.NoError(t, err)
	err = sess.Flush(t.Context())
	require.NoError(t, err)

	// Anonymous user can access the anonymous session
	anonCtx := auth.WithClaims(t.Context(), anonClaims)
	convRes, err := srv.GetConversation(anonCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: msg.Call.SessionID,
	})
	require.NoError(t, err)
	require.NotNil(t, convRes.Conversation)
	require.Equal(t, msg.Call.SessionID, convRes.Conversation.Id)

	// Anonymous user can access the message in the anonymous session
	msgRes, err := srv.GetAIMessage(anonCtx, &runtimev1.GetAIMessageRequest{
		InstanceId:     instanceID,
		ConversationId: msg.Call.SessionID,
		MessageId:      msg.Call.ID,
	})
	require.NoError(t, err)
	require.Equal(t, msg.Call.ID, msgRes.Message.Id)

	// Authenticated user can also access the anonymous session
	authedCtx := auth.WithClaims(t.Context(), authedClaims)
	convRes, err = srv.GetConversation(authedCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: msg.Call.SessionID,
	})
	require.NoError(t, err)
	require.NotNil(t, convRes.Conversation)
	require.Equal(t, msg.Call.SessionID, convRes.Conversation.Id)

	// Authenticated user can access the message in the anonymous session
	msgRes, err = srv.GetAIMessage(authedCtx, &runtimev1.GetAIMessageRequest{
		InstanceId:     instanceID,
		ConversationId: msg.Call.SessionID,
		MessageId:      msg.Call.ID,
	})
	require.NoError(t, err)
	require.Equal(t, msg.Call.ID, msgRes.Message.Id)
}

func TestUpdateAndDeleteConversation(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	perms := []runtime.Permission{runtime.ReadObjects, runtime.ReadMetrics, runtime.UseAI}
	ownerClaims := &runtime.SecurityClaims{UserID: "foo", Permissions: perms}
	ownerCtx := auth.WithClaims(t.Context(), ownerClaims)
	otherCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{UserID: "bar", Permissions: perms})
	anonCtx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{UserID: "", Permissions: perms})

	// Create a session directly to avoid LLM calls.
	runner := ai.NewRunner(rt, activity.NewNoopClient())
	sess, err := runner.Session(t.Context(), &ai.SessionOptions{
		InstanceID: instanceID,
		Claims:     ownerClaims,
		UserAgent:  "test",
	})
	require.NoError(t, err)
	sessionID := sess.ID()

	// Share the session to check that being able to view a conversation does not allow renaming or deleting it.
	// It flushes twice to check that already persisted messages are not inserted again.
	_, err = sess.CallTool(t.Context(), ai.RoleUser, ai.ListMetricsViewsName, nil, &ai.ListMetricsViewsArgs{})
	require.NoError(t, err)
	require.NoError(t, sess.Flush(t.Context()))
	msg, err := sess.CallTool(t.Context(), ai.RoleUser, ai.ListMetricsViewsName, nil, &ai.ListMetricsViewsArgs{})
	require.NoError(t, err)
	require.NoError(t, sess.UpdateSharedUntilMessageID(t.Context(), msg.Result.ID))
	require.NoError(t, sess.Flush(t.Context()))
	_, err = srv.GetConversation(otherCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: sessionID,
	})
	require.NoError(t, err)

	// Non-owners cannot rename or delete the conversation.
	title := "Renamed"
	for _, ctx := range []context.Context{otherCtx, anonCtx} {
		_, err = srv.UpdateConversation(ctx, &runtimev1.UpdateConversationRequest{
			InstanceId:     instanceID,
			ConversationId: sessionID,
			Title:          &title,
		})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
		_, err = srv.DeleteConversation(ctx, &runtimev1.DeleteConversationRequest{
			InstanceId:     instanceID,
			ConversationId: sessionID,
		})
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	}

	// The owner can rename the conversation.
	_, err = srv.UpdateConversation(ownerCtx, &runtimev1.UpdateConversationRequest{
		InstanceId:     instanceID,
		ConversationId: sessionID,
		Title:          &title,
	})
	require.NoError(t, err)
	getRes, err := srv.GetConversation(ownerCtx, &runtimev1.GetConversationRequest{
		InstanceId:     instanceID,
		ConversationId: sessionID,
	})
	require.NoError(t, err)
	require.Equal(t, "Renamed", getRes.Conversation.Title)

	// The owner can delete the conversation.
	_, err = srv.DeleteConversation(ownerCtx, &runtimev1.DeleteConversationRequest{
		InstanceId:     instanceID,
		ConversationId: sessionID,
	})
	require.NoError(t, err)
	listRes, err := srv.ListConversations(ownerCtx, &runtimev1.ListConversationsRequest{InstanceId: instanceID})
	require.NoError(t, err)
	require.Empty(t, listRes.Conversations)

	// A session that is still in use when deleted, e.g. during a streaming completion, does not recreate messages when flushed.
	_, err = sess.CallTool(t.Context(), ai.RoleUser, ai.ListMetricsViewsName, nil, &ai.ListMetricsViewsArgs{})
	require.NoError(t, err)
	require.NoError(t, sess.Flush(t.Context()))
	catalog, release, err := rt.Catalog(t.Context(), instanceID)
	require.NoError(t, err)
	defer release()
	msgs, err := catalog.FindAIMessages(t.Context(), sessionID)
	require.NoError(t, err)
	require.Empty(t, msgs)
}

func TestAgentChoiceAndContext(t *testing.T) {
	// Skip in CI since we make real LLM calls.
	testmode.Expensive(t)

	// Setup test runtime and server with an LLM configured.
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		AIConnector: "openai",
	})
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// Ask a question for the analyst agent
	res1, err := srv.Complete(testCtx(), &runtimev1.CompleteRequest{
		InstanceId: instanceID,
		Prompt:     "What are the names of the available metrics views?",
		Agent:      ai.AnalystAgentName,
		AnalystAgentContext: &runtimev1.AnalystAgentContext{ // NOTE: This is incoherent, but for this test, we just want to verify that its passed through correctly.
			Explore:    "foo",
			Dimensions: []string{"bar"},
			Measures:   []string{"baz"},
			Where:      &runtimev1.Expression{Expression: &runtimev1.Expression_Ident{Ident: "is_true"}},
			TimeStart:  timestamppb.New(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)),
			TimeEnd:    timestamppb.New(time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)),
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, res1.ConversationId)
	require.NotEmpty(t, res1.Messages)
	var found bool
	for _, msg := range res1.Messages {
		if msg.Tool == ai.AnalystAgentName {
			found = true
			break
		}
	}
	require.True(t, found)

	// Ask a question for the developer agent
	res2, err := srv.Complete(testCtx(), &runtimev1.CompleteRequest{
		InstanceId: instanceID,
		Prompt:     "Generate a single model that just does `SELECT 1 AS one`.",
		Agent:      ai.DeveloperAgentName,
		DeveloperAgentContext: &runtimev1.DeveloperAgentContext{
			InitProject: true,
		},
	})
	require.NoError(t, err)
	require.NotEmpty(t, res2.ConversationId)
	require.NotEmpty(t, res2.Messages)
	found = false
	for _, msg := range res2.Messages {
		if msg.Tool == ai.DeveloperAgentName {
			found = true
			break
		}
	}
	require.True(t, found)
}

func TestListTools(t *testing.T) {
	// Create test server
	srv, instanceID := getTestServer(t)

	// List tools
	res, err := srv.ListTools(testCtx(), &runtimev1.ListToolsRequest{InstanceId: instanceID})
	require.NoError(t, err)
	require.Greater(t, len(res.Tools), 0)

	// Check tool info is populated
	tools := make(map[string]*aiv1.Tool)
	for _, tool := range res.Tools {
		require.NotEmpty(t, tool.Name)
		require.NotEmpty(t, tool.Description)
		tools[tool.Name] = tool
	}

	// Extra checks for some specific expected tools
	names := []string{
		ai.RouterAgentName,
		ai.AnalystAgentName,
		ai.QueryMetricsViewName,
	}
	for _, name := range names {
		tool, ok := tools[name]
		require.Truef(t, ok, "expected tool %q to be present", name)
		require.NotEmpty(t, tool.Meta.AsMap())
		require.NotEmpty(t, tool.InputSchema)
		require.NotEmpty(t, tool.OutputSchema)
	}
}

func TestListConversationsInvalidUTF8Title(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// Bytes stored by the old promptToTitle byte-wise cut of
	// "今年乘用车增长快于大盘的区域都有哪些" (splits 有, then appends "...").
	invalidTitle := string([]byte{
		0xe4, 0xbb, 0x8a, 0xe5, 0xb9, 0xb4, 0xe4, 0xb9, 0x98, 0xe7, 0x94, 0xa8,
		0xe8, 0xbd, 0xa6, 0xe5, 0xa2, 0x9e, 0xe9, 0x95, 0xbf, 0xe5, 0xbf, 0xab,
		0xe4, 0xba, 0x8e, 0xe5, 0xa4, 0xa7, 0xe7, 0x9b, 0x98, 0xe7, 0x9a, 0x84,
		0xe5, 0x8c, 0xba, 0xe5, 0x9f, 0x9f, 0xe9, 0x83, 0xbd, 0xe6, 0x9c, 0x2e,
		0x2e, 0x2e,
	})

	catalog, release, err := rt.Catalog(t.Context(), instanceID)
	require.NoError(t, err)
	defer release()

	now := time.Now()
	err = catalog.InsertAISession(t.Context(), &drivers.AISession{
		ID:         "invalid-utf8-title",
		InstanceID: instanceID,
		OwnerID:    "foo",
		Title:      invalidTitle,
		UserAgent:  "rill/test",
		CreatedOn:  now,
		UpdatedOn:  now,
	})
	require.NoError(t, err)

	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "foo",
		Permissions: []runtime.Permission{runtime.UseAI},
	})
	list, err := srv.ListConversations(ctx, &runtimev1.ListConversationsRequest{
		InstanceId: instanceID,
	})
	require.NoError(t, err)
	require.Len(t, list.Conversations, 1)
	require.Equal(t, "invalid-utf8-title", list.Conversations[0].Id)
	require.True(t, utf8.ValidString(list.Conversations[0].Title))

	_, err = proto.Marshal(list)
	require.NoError(t, err)
	_, err = protojson.Marshal(list)
	require.NoError(t, err)
}

func TestCompleteStreamingSendsResult(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": `ai_connector: mock`,
			"connectors/mock.yaml": `
type: connector
driver: mock_ai
`,
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 2, 0, 0)
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)

	// The stream ends when CompleteStreaming returns, so a client that is slow to receive must still get the call's result last.
	stream := &slowCompleteStream{ctx: testCtx()}
	err = srv.CompleteStreaming(&runtimev1.CompleteStreamingRequest{InstanceId: instanceID, Prompt: "hi", Agent: ai.AnalystAgentName}, stream)
	require.NoError(t, err)
	require.NotEmpty(t, stream.msgs)
	last := stream.msgs[len(stream.msgs)-1]
	require.Equal(t, ai.RouterAgentName, last.Tool)
	require.Equal(t, string(ai.MessageTypeResult), last.Type)
}

// slowCompleteStream is a CompleteStreaming stream that takes a while to send each message.
type slowCompleteStream struct {
	grpc.ServerStream
	ctx  context.Context
	msgs []*runtimev1.Message
}

func (s *slowCompleteStream) Context() context.Context {
	return s.ctx
}

func (s *slowCompleteStream) Send(res *runtimev1.CompleteStreamingResponse) error {
	time.Sleep(10 * time.Millisecond)
	s.msgs = append(s.msgs, res.Message)
	return nil
}

func TestCompleteUserAgent(t *testing.T) {
	srv, instanceID := getTestServer(t)
	ctx := auth.WithClaims(t.Context(), &runtime.SecurityClaims{
		UserID:      "alice",
		Permissions: []runtime.Permission{runtime.UseAI, runtime.ReadMetrics},
	})

	// Only Rill clients may name themselves.
	for _, ua := range []string{"mcp/claude", "rill", "rill/", "rill/Slack", "rill/slack bot"} {
		_, err := srv.Complete(ctx, &runtimev1.CompleteRequest{InstanceId: instanceID, Prompt: "hi", UserAgent: ua})
		require.Equal(t, codes.InvalidArgument, status.Code(err), ua)
	}

	// The client's user agent is recorded on the conversation it creates, even if the completion fails (the test instance has no AI connector).
	_, _ = srv.Complete(ctx, &runtimev1.CompleteRequest{InstanceId: instanceID, Prompt: "hi", UserAgent: "rill/slack", Agent: ai.AnalystAgentName})
	res, err := srv.ListConversations(ctx, &runtimev1.ListConversationsRequest{InstanceId: instanceID, UserAgentPattern: "rill/slack"})
	require.NoError(t, err)
	require.Len(t, res.Conversations, 1)
	require.Equal(t, "rill/slack", res.Conversations[0].UserAgent)
	require.Equal(t, "alice", res.Conversations[0].OwnerId)
}

func TestAIModelChoice(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml": "ai_connector: llm",
			"connectors/llm.yaml": `
type: connector
driver: mock_ai
model: fast
effort: low
models:
  - fast
  - id: deep
    name: Deep
    efforts: [low, high]
`,
		},
	})
	srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	ctx := testCtx()

	// The models and effort levels come from the AI connector.
	// The default model has no effort setting, but sends the connector's effort.
	models, err := srv.ListAIModels(ctx, &runtimev1.ListAIModelsRequest{InstanceId: instanceID})
	require.NoError(t, err)
	require.Equal(t, "fast", models.DefaultModel)
	require.Len(t, models.Models, 2)
	require.True(t, proto.Equal(&runtimev1.AIModel{Id: "fast", DisplayName: "fast", DefaultEffort: "low"}, models.Models[0]))
	require.True(t, proto.Equal(&runtimev1.AIModel{Id: "deep", DisplayName: "Deep", Efforts: []string{"low", "high"}, DefaultEffort: "low"}, models.Models[1]))

	complete := func(conversationID, model, effort string) string {
		res, err := srv.Complete(ctx, &runtimev1.CompleteRequest{
			InstanceId:     instanceID,
			ConversationId: conversationID,
			Prompt:         "Hello",
			Agent:          ai.AnalystAgentName,
			Model:          model,
			Effort:         effort,
		})
		require.NoError(t, err)
		return res.ConversationId
	}
	requireChoice := func(id, model, effort string) {
		res, err := srv.GetConversation(ctx, &runtimev1.GetConversationRequest{InstanceId: instanceID, ConversationId: id})
		require.NoError(t, err)
		require.Equal(t, model, res.Conversation.Model)
		require.Equal(t, effort, res.Conversation.Effort)
	}

	// A chosen model and effort are stored on the conversation, and later messages without a choice keep it.
	id := complete("", "deep", "high")
	requireChoice(id, "deep", "high")
	complete(id, "", "")
	requireChoice(id, "deep", "high")

	// Choosing a model without an effort resets the effort to the model's default; choosing only an effort keeps the model.
	complete(id, "deep", "")
	requireChoice(id, "deep", "low")
	complete(id, "", "high")
	requireChoice(id, "deep", "high")

	// A model or effort the connector doesn't offer falls back to its defaults, so a stale choice never fails the request.
	complete(id, "deep", "extreme")
	requireChoice(id, "deep", "low")
	complete(id, "other", "high")
	requireChoice(id, "fast", "low")

	// An AI connector that doesn't offer a choice lists no models and ignores a choice.
	rt2, instanceID2 := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"rill.yaml":           "ai_connector: llm",
			"connectors/llm.yaml": "type: connector\ndriver: mock_ai\n",
		},
	})
	srv2, err := server.NewServer(context.Background(), &server.Options{}, rt2, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
	require.NoError(t, err)
	models, err = srv2.ListAIModels(ctx, &runtimev1.ListAIModelsRequest{InstanceId: instanceID2})
	require.NoError(t, err)
	require.Empty(t, models.Models)
	res, err := srv2.Complete(ctx, &runtimev1.CompleteRequest{InstanceId: instanceID2, Prompt: "Hello", Agent: ai.AnalystAgentName, Model: "fast"})
	require.NoError(t, err)
	conv, err := srv2.GetConversation(ctx, &runtimev1.GetConversationRequest{InstanceId: instanceID2, ConversationId: res.ConversationId})
	require.NoError(t, err)
	require.Empty(t, conv.Conversation.Model)
}
