package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	goruntime "runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai/mcpapp"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ctxsync"
	"github.com/rilldata/rill/runtime/pkg/graceful"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// Tracer for instrumenting requests.
var tracer = otel.Tracer("github.com/rilldata/rill/runtime/ai")

// Runner tracks available tools and manages the lifecycle of AI sessions.
type Runner struct {
	Runtime  *runtime.Runtime
	Activity *activity.Client
	Tools    map[string]*CompiledTool
}

// NewRunner creates a new Runner.
func NewRunner(rt *runtime.Runtime, activity *activity.Client) *Runner {
	r := &Runner{
		Runtime:  rt,
		Activity: activity,
		Tools:    make(map[string]*CompiledTool),
	}

	RegisterTool(r, &RouterAgent{Runtime: rt})
	RegisterTool(r, &AnalystAgent{Runtime: rt})
	RegisterTool(r, &DeveloperAgent{Runtime: rt})
	RegisterTool(r, &FeedbackAgent{Runtime: rt})
	RegisterTool(r, &UpdateMemory{Runtime: rt})

	RegisterTool(r, &ListMetricsViews{Runtime: rt})
	RegisterTool(r, &GetMetricsView{Runtime: rt})
	RegisterTool(r, &GetCanvas{Runtime: rt})
	RegisterTool(r, &QueryMetricsViewSummary{Runtime: rt})
	RegisterTool(r, &QueryMetricsView{Runtime: rt})
	RegisterTool(r, &CreateChart{Runtime: rt})
	RegisterTool(r, &ChartData{Runtime: rt})
	RegisterTool(r, &CreateAlert{Runtime: rt})
	RegisterTool(r, &ListAlerts{Runtime: rt})
	RegisterTool(r, &DeleteAlert{Runtime: rt})
	RegisterTool(r, &CreateReport{Runtime: rt})
	RegisterTool(r, &ListReports{Runtime: rt})
	RegisterTool(r, &DeleteReport{Runtime: rt})
	RegisterTool(r, &ListSkills{Runtime: rt})
	RegisterTool(r, &LoadSkill{Runtime: rt})
	RegisterTool(r, &SearchExternalTools{Runtime: rt})

	RegisterTool(r, &DevelopFile{Runtime: rt})
	RegisterTool(r, &ListFiles{Runtime: rt})
	RegisterTool(r, &SearchFiles{Runtime: rt})
	RegisterTool(r, &ReadFile{Runtime: rt})
	RegisterTool(r, &WriteFile{Runtime: rt})
	RegisterTool(r, &ProjectStatus{Runtime: rt})
	RegisterTool(r, &QuerySQL{Runtime: rt})
	RegisterTool(r, &ListTables{Runtime: rt})
	RegisterTool(r, &ShowTable{Runtime: rt})
	RegisterTool(r, &ListBuckets{Runtime: rt})
	RegisterTool(r, &ListBucketObjects{Runtime: rt})

	RegisterTool(r, &Navigate{})
	RegisterTool(r, &ClickUI{})

	return r
}

// SessionOptions provides options for initializing a new session.
type SessionOptions struct {
	InstanceID string
	SessionID  string
	// CreateIfNotExists creates the session if it does not exist.
	// If SessionID is set, the session is created with that ID.
	CreateIfNotExists bool
	// Transient makes a new session in-memory only: it is not inserted in the catalog and Flush is a no-op.
	// It serves MCP requests that are not part of a conversation (such as resources/list or ping from a client
	// that has not sent a session ID), which would otherwise leave orphan sessions behind.
	Transient bool
	Claims    *runtime.SecurityClaims
	UserAgent string
}

// Session creates or loads an AI session.
func (r *Runner) Session(ctx context.Context, opts *SessionOptions) (res *Session, resErr error) {
	// Load instance metadata to get project instructions
	instance, err := r.Runtime.Instance(ctx, opts.InstanceID)
	if err != nil {
		return nil, fmt.Errorf("failed to get instance %q: %w", opts.InstanceID, err)
	}

	// Open catalog
	catalog, release, err := r.Runtime.Catalog(ctx, opts.InstanceID)
	if err != nil {
		return nil, err
	}
	defer release()

	// Load the session from the catalog, or create it if it does not exist.
	session, messages, err := findSession(ctx, catalog, opts)
	if err != nil {
		return nil, err
	}
	if session == nil {
		id := opts.SessionID
		if id == "" {
			id = uuid.NewString()
		}
		session = &drivers.AISession{
			ID:         id,
			InstanceID: opts.InstanceID,
			OwnerID:    opts.Claims.UserID,
			Title:      "",
			UserAgent:  opts.UserAgent,
			CreatedOn:  time.Now(),
			UpdatedOn:  time.Now(),
		}
		if !opts.Transient {
			err = catalog.InsertAISession(ctx, session)
			if err != nil {
				// Concurrent requests addressing the same new session ID race to create it,
				// e.g. parallel tool calls forwarded by the unified MCP server for a project it has not called before.
				// If another request won the race, continue with the session it created.
				var retryErr error
				session, messages, retryErr = findSession(ctx, catalog, opts)
				if retryErr != nil || session == nil {
					return nil, fmt.Errorf("failed to create session: %w", errors.Join(err, retryErr))
				}
			}
		}
	}

	// Load the owner's memories. They are only loaded for the owner's own sessions, never for shared sessions viewed by others.
	// Failures are logged and leave memory disabled for the session: memory must never break a chat.
	var memories []*drivers.AIMemory
	var memEnabled bool
	if session.OwnerID == opts.Claims.UserID {
		memories, memEnabled, err = loadUserMemories(ctx, r.Runtime, catalog, opts.InstanceID, session.UserAgent, opts.Claims)
		if err != nil {
			r.Runtime.Logger.Warn("ai: failed to load user memories", zap.String("instance_id", opts.InstanceID), zap.Error(err))
		}
	}

	// Setup logger
	logger := r.Runtime.Logger.Named("ai").With(
		zap.String("instance_id", opts.InstanceID),
		zap.String("ai_session_id", session.ID),
		zap.String("user_id", opts.Claims.UserID),
	)

	// Setup scoped activity client
	attrs := []attribute.KeyValue{
		attribute.String("instance_id", instance.ID),
		attribute.String("ai_session_id", session.ID),
		attribute.String(activity.AttrKeyUserID, opts.Claims.UserID),
	}
	for k, v := range instance.Annotations {
		attrs = append(attrs, attribute.String(k, v))
	}
	activityClient := r.Activity.With(attrs...)

	// Create the session
	base := &BaseSession{
		id:         session.ID,
		instanceID: opts.InstanceID,
		claims:     opts.Claims,

		runner:              r,
		logger:              logger,
		activity:            activityClient,
		projectInstructions: instance.AIInstructions,
		memoryEnabled:       memEnabled,
		userMemories:        memories,
		managedAI:           instance.ResolveAIConnector() == instance.AdminConnector,
		transient:           opts.Transient,
		acquireLLM: func(ctx context.Context) (drivers.AIService, func(), error) {
			return r.Runtime.AI(ctx, opts.InstanceID)
		},
		acquireCatalog: func(ctx context.Context) (drivers.CatalogStore, func(), error) {
			return r.Runtime.Catalog(ctx, opts.InstanceID)
		},
		skillsMu: ctxsync.NewRWMutex(),

		dto:         session,
		messages:    messages,
		subscribers: make(map[chan *Message]struct{}),
	}
	return &Session{
		BaseSession: base,
	}, nil
}

// findSession loads the session identified by opts.SessionID from the catalog, along with the messages the caller may see.
// It returns a nil session if opts.SessionID is empty, or if the session does not exist and opts.CreateIfNotExists is set.
func findSession(ctx context.Context, catalog drivers.CatalogStore, opts *SessionOptions) (*drivers.AISession, []*Message, error) {
	if opts.SessionID == "" {
		return nil, nil, nil
	}
	session, err := catalog.FindAISession(ctx, opts.SessionID)
	if err != nil {
		// If CreateIfNotExists is set, an unknown session ID is created by the caller instead of erroring.
		// This lets a caller that doesn't know Rill's session IDs address a stable session,
		// which the unified MCP server in the admin service relies on to keep one session per project.
		if errors.Is(err, drivers.ErrNotFound) && opts.CreateIfNotExists {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("failed to find session %q: %w", opts.SessionID, err)
	}

	// Check access: you can access anonymous sessions, your own sessions, and shared sessions.
	// For shared sessions, if you are not the owner, you can only see messages up to the SharedUntilMessageID (inclusive).
	// For sessions without an owner (unauthenticated users using a public project), we don't check access and rely on security by obscurity (generally a decent trade-off, but specifically introduced to get citation links over MCP working for unauthenticated demos).
	// It's important to respect SkipChecks to ensure access in Rill Developer (where auth is disabled, but SkipChecks is true).
	var retrieveUntilMessageID string
	if session.OwnerID != "" && session.OwnerID != opts.Claims.UserID && !opts.Claims.SkipChecks {
		if session.SharedUntilMessageID == "" {
			return nil, nil, fmt.Errorf("%w: access denied to session %q", runtime.ErrForbidden, session.ID)
		}
		retrieveUntilMessageID = session.SharedUntilMessageID
	}

	ms, err := catalog.FindAIMessages(ctx, opts.SessionID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to find messages for session %q: %w", opts.SessionID, err)
	}
	var messages []*Message
	for _, m := range ms {
		messages = append(messages, &Message{
			ID:          m.ID,
			ParentID:    m.ParentID,
			SessionID:   m.SessionID,
			Time:        m.CreatedOn,
			Index:       m.Index,
			Role:        Role(m.Role),
			Type:        MessageType(m.Type),
			Tool:        m.Tool,
			ContentType: MessageContentType(m.ContentType),
			Content:     m.Content,
		})
		// only load messages up to and including that retrieveUntilMessageID; messages are ordered by "Index" ascending.
		if m.ID == retrieveUntilMessageID {
			break
		}
	}
	return session, messages, nil
}

// ForkSession creates a new session cloned from an existing session.
func (r *Runner) ForkSession(ctx context.Context, opts *SessionOptions) (string, error) {
	if opts.SessionID == "" {
		return "", errors.New("cannot fork session: SessionID is empty")
	}

	session, err := r.Session(ctx, opts)
	if err != nil {
		return "", fmt.Errorf("failed to load session to fork: %w", err)
	}

	forked := &drivers.AISession{
		ID:                  uuid.NewString(),
		InstanceID:          opts.InstanceID,
		OwnerID:             opts.Claims.UserID,
		Title:               session.CatalogSession().Title + " (forked)",
		UserAgent:           opts.UserAgent,
		ForkedFromSessionID: session.ID(),
		Model:               session.CatalogSession().Model,
		Effort:              session.CatalogSession().Effort,
		CreatedOn:           time.Now(),
		UpdatedOn:           time.Now(),
	}

	catalog, release, err := r.Runtime.Catalog(ctx, opts.InstanceID)
	if err != nil {
		return "", fmt.Errorf("failed to open catalog: %w", err)
	}
	defer release()

	err = catalog.InsertAISession(ctx, forked)
	if err != nil {
		return "", fmt.Errorf("failed to fork session: %w", err)
	}
	// Map of old message IDs to new message IDs
	oldToNewMessageID := make(map[string]string)
	oldToNewMessageID[""] = ""
	// Clone messages
	for _, m := range session.Messages() {
		id := uuid.NewString()
		oldToNewMessageID[m.ID] = id
		pid, ok := oldToNewMessageID[m.ParentID]
		if !ok {
			return "", fmt.Errorf("failed to clone message %q: parent message %q not found", m.ID, m.ParentID)
		}
		newMsg := &drivers.AIMessage{
			ID:          id,
			ParentID:    pid,
			SessionID:   forked.ID,
			CreatedOn:   time.Now(),
			UpdatedOn:   time.Now(),
			Index:       m.Index,
			Role:        string(m.Role),
			Type:        string(m.Type),
			Tool:        m.Tool,
			ContentType: string(m.ContentType),
			Content:     m.Content,
		}
		err = catalog.InsertAIMessage(ctx, newMsg)
		if err != nil {
			return "", fmt.Errorf("failed to clone message %q: %w", m.ID, err)
		}
	}

	return forked.ID, nil
}

// Tool is an interface for an AI tool.
type Tool[In, Out any] interface {
	Spec() *mcp.Tool
	CheckAccess(context.Context) (bool, error)
	Handler(ctx context.Context, args In) (Out, error)
}

// MCPResultDecorator is an optional interface for tools that customize the MCP representation of their result.
// The MCP SDK fills structuredContent from the result as usual; the decorator can set the content blocks
// (for example a markdown rendering for clients that cannot show the structured result) and the result's _meta.
// It only affects the MCP server: the result persisted in the session and sent to the in-app LLM is unchanged.
type MCPResultDecorator[Out any] interface {
	DecorateMCPResult(ctx context.Context, out Out, res *mcp.CallToolResult)
}

// MCPSpecProvider is an optional interface for tools whose definition on the MCP server differs from their in-app definition.
// The MCP server (and the admin service's unified MCP server, see MCPToolSpecs) advertises and validates against the spec it returns,
// while Spec stays what the in-app LLM sees (see AsProto). The returned spec inherits the in-app input and output schemas where it sets none.
type MCPSpecProvider interface {
	MCPSpec() *mcp.Tool
}

// MCPAppTool is an optional interface for tools that take part in the MCP Apps widget (see package mcpapp).
// The returned UI drives the _meta.ui the tool is registered with on the MCP server.
// App-only tools (see mcpapp.ToolUI.AppOnly) are called by the widget rather than the model, so their calls are plumbing:
// they are not added to the session's messages. They still count in the tool_call metric, since they run real queries (see CallToolWithOptions).
type MCPAppTool interface {
	MCPAppUI() *mcpapp.ToolUI
}

// CompiledTool is the internal representation of a registered tool.
type CompiledTool struct {
	Name            string
	Spec            *mcp.Tool
	CheckAccess     func(context.Context) (bool, error)
	UnmarshalArgs   func(content string) (any, error)
	UnmarshalResult func(content string) (any, error)
	JSONHandler     func(ctx context.Context, input json.RawMessage) (json.RawMessage, error)
	// RegisterWithMCPServer registers the tool on an MCP server.
	// A non-nil meta is merged into the _meta of a shallow copy of the spec, so Spec itself (and AsProto) never carries it.
	RegisterWithMCPServer func(srv *mcp.Server, meta map[string]any)
	// MCPSpec is set for tools that implement MCPSpecProvider; see mcpSpec.
	MCPSpec *mcp.Tool
	// AppUI is set for tools that implement MCPAppTool.
	AppUI *mcpapp.ToolUI
}

// mcpSpec returns the definition the tool is registered with on MCP servers: its MCP spec when it has one, else its in-app spec.
func (t *CompiledTool) mcpSpec() *mcp.Tool {
	if t.MCPSpec != nil {
		return t.MCPSpec
	}
	return t.Spec
}

// AsProto converts the CompiledTool to a protocol buffer representation.
func (t *CompiledTool) AsProto() (*aiv1.Tool, error) {
	var meta *structpb.Struct
	if t.Spec.Meta != nil {
		var err error
		meta, err = structpb.NewStruct(t.Spec.Meta)
		if err != nil {
			return nil, fmt.Errorf("failed to convert meta for tool %q: %w", t.Name, err)
		}
	}

	var inputSchema string
	if t.Spec.InputSchema != nil {
		inputSchemaBytes, err := json.Marshal(t.Spec.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal input schema for tool %q: %w", t.Name, err)
		}
		inputSchema = string(inputSchemaBytes)

		// OpenAI currently does not accept object schemas without explicit properties.
		// So for now, we skip such schemas.
		if s, ok := t.Spec.InputSchema.(*jsonschema.Schema); ok && s != nil && s.Properties == nil {
			inputSchema = ""
		}
	}

	var outputSchema string
	if t.Spec.OutputSchema != nil {
		outputSchemaBytes, err := json.Marshal(t.Spec.OutputSchema)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal output schema for tool %q: %w", t.Name, err)
		}
		outputSchema = string(outputSchemaBytes)

		// For consistency with input schema, skip object schemas without explicit properties.
		if s, ok := t.Spec.OutputSchema.(*jsonschema.Schema); ok && s != nil && s.Properties == nil {
			outputSchema = ""
		}
	}

	return &aiv1.Tool{
		Name:         t.Spec.Name,
		DisplayName:  t.Spec.Title,
		Description:  t.Spec.Description,
		Meta:         meta,
		InputSchema:  inputSchema,
		OutputSchema: outputSchema,
	}, nil
}

// RegisterTool registers a new tool with the Runner.
func RegisterTool[In, Out any](s *Runner, t Tool[In, Out]) {
	spec := t.Spec()
	if spec.InputSchema == nil {
		var err error
		spec.InputSchema, err = schemaFor[In](false)
		if err != nil {
			panic(fmt.Sprintf("failed to infer input schema for tool %q: %v", spec.Name, err))
		}
	}
	if spec.OutputSchema == nil {
		var err error
		spec.OutputSchema, err = schemaFor[Out](true)
		if err != nil {
			panic(fmt.Sprintf("failed to infer output schema for tool %q: %v", spec.Name, err))
		}
	}

	var appUI *mcpapp.ToolUI
	if at, ok := any(t).(MCPAppTool); ok {
		appUI = at.MCPAppUI()
	}
	decorator, _ := any(t).(MCPResultDecorator[Out])

	// The definition advertised on MCP servers; the same as the in-app one unless the tool provides its own.
	var mcpSpec *mcp.Tool
	if p, ok := any(t).(MCPSpecProvider); ok {
		mcpSpec = p.MCPSpec()
		if mcpSpec.InputSchema == nil {
			mcpSpec.InputSchema = spec.InputSchema
		}
		if mcpSpec.OutputSchema == nil {
			mcpSpec.OutputSchema = spec.OutputSchema
		}
	}
	registered := spec
	if mcpSpec != nil {
		registered = mcpSpec
	}

	s.Tools[spec.Name] = &CompiledTool{
		Name:        spec.Name,
		Spec:        spec,
		MCPSpec:     mcpSpec,
		CheckAccess: t.CheckAccess,
		AppUI:       appUI,
		UnmarshalArgs: func(content string) (any, error) {
			var args In
			if err := json.Unmarshal([]byte(content), &args); err != nil {
				return nil, err
			}
			return args, nil
		},
		UnmarshalResult: func(content string) (any, error) {
			var result Out
			if err := json.Unmarshal([]byte(content), &result); err != nil {
				return nil, err
			}
			return result, nil
		},
		JSONHandler: func(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
			var args In
			if err := json.Unmarshal(input, &args); err != nil {
				return nil, err
			}
			result, err := t.Handler(ctx, args)
			if err != nil {
				return nil, err
			}
			data, err := json.Marshal(result)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal result for tool %q: %w", spec.Name, err)
			}
			return data, nil
		},
		RegisterWithMCPServer: func(srv *mcp.Server, meta map[string]any) {
			mcp.AddTool(srv, mcpapp.ToolWithMeta(registered, meta), func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, Out, error) {
				s := GetSession(ctx)
				var out Out
				_, err := s.CallToolWithOptions(ctx, &CallToolOptions{
					Role:   RoleAssistant,
					Tool:   spec.Name,
					Unwrap: appUI.AppOnly(), // Widget plumbing is not part of the conversation (see MCPAppTool)
					Out:    &out,
					Args:   args,
				})
				if err != nil || decorator == nil {
					return nil, out, err
				}
				// The SDK keeps the content set here and still fills structuredContent from out.
				res := &mcp.CallToolResult{}
				decorator.DecorateMCPResult(ctx, out, res)
				return res, out, nil
			})
		},
	}
}

// schemaFor generates a JSON schema for a given type.
// If ignoreIfAny is true, it will return a nil schema if T has type any (use for MCP output schema, where no schema means unstructured result).
// It is loosely derived from similar logic in github.com/modelcontextprotocol/go-sdk.
func schemaFor[T any](ignoreIfAny bool) (*jsonschema.Schema, error) {
	if reflect.TypeFor[T]() == reflect.TypeFor[any]() {
		if ignoreIfAny {
			return nil, nil
		}
		return &jsonschema.Schema{Type: "object"}, nil
	}

	tt := reflect.TypeFor[T]()
	if tt.Kind() == reflect.Pointer {
		tt = tt.Elem()
	}

	schema, err := jsonschema.ForType(tt, &jsonschema.ForOptions{})
	if err != nil {
		return nil, err
	}

	return schema, nil
}

// Role is the role of the actor that created a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// MessageType is the type of message being sent.
type MessageType string

const (
	MessageTypeCall     MessageType = "call"
	MessageTypeProgress MessageType = "progress"
	MessageTypeResult   MessageType = "result"
)

// MessageContentType is the type of content contained in a message.
type MessageContentType string

const (
	MessageContentTypeText  MessageContentType = "text"
	MessageContentTypeJSON  MessageContentType = "json"
	MessageContentTypeError MessageContentType = "error"
)

// Message represents a message in an AI session.
// Unlike lower-level LLM messages, the messages here include a call hierarchy, enabling tracking of calls and results inside tool calls.
//
// Mental model:
// - Messages represent user input, tool calls/results, LLM thinking, LLM responses.
// - Messages can be called by users, deterministic code, or LLMs.
// - LLM invocations retrieve messages from current scope for context.
type Message struct {
	// ID is unique for each message.
	ID string `json:"id" yaml:"id"`
	// ParentID is the ID of the parent message, usually the current tool call.
	ParentID string `json:"parent_id" yaml:"parent_id"`
	// SessionID is the ID of the session this message belongs to.
	SessionID string `json:"session_id" yaml:"session_id"`
	// Time the message was created.
	Time time.Time `json:"time" yaml:"time"`
	// Index of the message in the session. Used to order messages returned at the same time.
	Index int `json:"index" yaml:"index"`
	// Role is the actor that created the message.
	Role Role `json:"role" yaml:"role"`
	// Type is the type of the message.
	// For any given call, there will be only one "result" or "error" message.
	Type MessageType `json:"type" yaml:"type"`
	// Tool is the name of the tool that emitted the message, if any.
	Tool string `json:"tool"`
	// ContentType is the type of the Content string.
	ContentType MessageContentType `json:"content_type" yaml:"content_type"`
	// Content is the content of the message.
	Content string `json:"content" yaml:"content"`
	// dirty is true if the Message has not yet been persisted.
	dirty bool
}

// sessionCtxKey is used for saving a session in a context.
type sessionCtxKey struct{}

// GetSession retrieves a session from a context.
func GetSession(ctx context.Context) *Session {
	return ctx.Value(sessionCtxKey{}).(*Session)
}

// WithSession adds a session to a context.
func WithSession(ctx context.Context, s *Session) context.Context {
	return context.WithValue(ctx, sessionCtxKey{}, s)
}

// BaseSession contains the session implementation that is not specific to the current call.
type BaseSession struct {
	id         string
	instanceID string
	claims     *runtime.SecurityClaims

	runner              *Runner
	logger              *zap.Logger
	activity            *activity.Client
	projectInstructions string
	memoryEnabled       bool                // true if memory applies to this session: it is available to the owner (see memoryEnabled) and the owner has it turned on
	userMemories        []*drivers.AIMemory // the owner's memories, loaded at session creation and refreshed on writes
	managedAI           bool                // true if completions use the Rill-managed AI connector (billable tokens); false for bring-your-own-model
	transient           bool                // true if the session is never persisted (see SessionOptions.Transient)
	acquireLLM          func(ctx context.Context) (drivers.AIService, func(), error)
	acquireCatalog      func(ctx context.Context) (drivers.CatalogStore, func(), error)

	// external holds the tools contributed by external MCP servers, discovered lazily for the session's user (see external_tools.go).
	external externalToolsState

	mu            sync.RWMutex
	dto           *drivers.AISession
	dtoDirty      bool
	messages      []*Message
	messagesDirty bool
	subscribers   map[chan *Message]struct{}

	skillsMu     ctxsync.RWMutex
	skillsLoaded bool
	skills       []*Skill

	featureFlagsMu sync.Mutex
	featureFlags   map[string]bool
}

func (s *BaseSession) Flush(ctx context.Context) error {
	// Flushes may happen after a context cancellation. Make sure we have at least a bit of time to save.
	ctx, cancel := graceful.WithMinimumDuration(ctx, 5*time.Second)
	defer cancel()

	// Exit early if nothing to flush. Transient sessions are never persisted.
	if s.transient || (!s.dtoDirty && !s.messagesDirty) {
		return nil
	}

	// Open the catalog
	catalog, release, err := s.acquireCatalog(ctx)
	if err != nil {
		return err
	}
	defer release()

	// Update session metadata
	if s.dtoDirty {
		err = catalog.UpdateAISession(ctx, s.dto)
		if err != nil {
			if errors.Is(err, drivers.ErrNotFound) {
				s.discardDeleted()
				return nil
			}
			return err
		}
		s.dtoDirty = false
	}

	// Flush messages
	if s.messagesDirty {
		for _, msg := range s.messages {
			if !msg.dirty {
				continue
			}
			err = catalog.InsertAIMessage(ctx, &drivers.AIMessage{
				ID:          msg.ID,
				ParentID:    msg.ParentID,
				SessionID:   msg.SessionID,
				CreatedOn:   msg.Time,
				UpdatedOn:   msg.Time,
				Index:       msg.Index,
				Role:        string(msg.Role),
				Type:        string(msg.Type),
				Tool:        msg.Tool,
				ContentType: string(msg.ContentType),
				Content:     msg.Content,
			})
			if err != nil {
				if errors.Is(err, drivers.ErrNotFound) {
					s.discardDeleted()
					return nil
				}
				return err
			}
			msg.dirty = false
			content := "<redacted>"
			if msg.ContentType == MessageContentTypeError {
				content = msg.Content
			}
			s.activity.Record(ctx, activity.EventTypeLog, "ai_message",
				attribute.String("message_id", msg.ID),
				attribute.String("parent_message_id", msg.ParentID),
				attribute.String("user_agent", s.dto.UserAgent),
				attribute.String("role", string(msg.Role)),
				attribute.String("message_type", string(msg.Type)),
				attribute.String("tool", msg.Tool),
				attribute.String("content_type", string(msg.ContentType)),
				attribute.String("content", content),
			)
		}
		s.messagesDirty = false
	}

	return nil
}

// discardDeleted drops pending changes for a session that was deleted from the catalog while in use.
// This can happen if the owner deletes a conversation during an ongoing completion.
func (s *BaseSession) discardDeleted() {
	s.logger.Info("ai: discarding changes for deleted session")
	for _, msg := range s.messages {
		msg.dirty = false
	}
	s.dtoDirty = false
	s.messagesDirty = false
}

func (s *BaseSession) ID() string {
	return s.id
}

func (s *BaseSession) InstanceID() string {
	return s.instanceID
}

func (s *BaseSession) CatalogSession() *drivers.AISession {
	return s.dto
}

func (s *BaseSession) Claims() *runtime.SecurityClaims {
	return s.claims
}

// FeatureFlags returns the feature flags resolved for the session's instance and claims.
// They are resolved on the first call and cached for the lifetime of the session (an MCP session lives for one request),
// since the MCP server and the access checks of several tools consult them. The returned map must not be modified.
func (s *BaseSession) FeatureFlags(ctx context.Context) (map[string]bool, error) {
	s.featureFlagsMu.Lock()
	defer s.featureFlagsMu.Unlock()
	if s.featureFlags == nil {
		ff, err := s.runner.Runtime.FeatureFlags(ctx, s.instanceID, s.claims)
		if err != nil {
			return nil, err
		}
		s.featureFlags = ff
	}
	return s.featureFlags, nil
}

func (s *BaseSession) Title() string {
	return s.dto.Title
}

func (s *BaseSession) Shared() bool {
	return s.dto.SharedUntilMessageID != ""
}

func (s *BaseSession) Forked() bool {
	return s.dto.ForkedFromSessionID != ""
}

func (s *BaseSession) UpdateTitle(ctx context.Context, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dto.Title = title
	s.dtoDirty = true
	return nil
}

// ModelChoice returns the model and effort chosen for the conversation.
// Empty values mean the AI connector's defaults.
func (s *BaseSession) ModelChoice() (model, effort string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dto.Model, s.dto.Effort
}

// UpdateModelChoice sets the model and effort chosen for the conversation.
// Callers should validate them against the AI connector's models first (see drivers.AIModels.Validate).
func (s *BaseSession) UpdateModelChoice(model, effort string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dto.Model == model && s.dto.Effort == effort {
		return
	}
	s.dto.Model = model
	s.dto.Effort = effort
	s.dtoDirty = true
}

// ResolveModelChoice returns the model and effort that completions with the conversation's choice use (see drivers.AIModels.Resolve),
// along with the model's display name.
// All values are empty if the AI connector doesn't let people choose, such as Rill's managed AI.
func (s *BaseSession) ResolveModelChoice(ctx context.Context) (model, effort, displayName string, err error) {
	llm, release, err := s.acquireLLM(ctx)
	if err != nil {
		return "", "", "", err
	}
	defer release()
	models := llm.Models()
	if models == nil {
		return "", "", "", nil
	}
	model, effort = models.Resolve(s.ModelChoice())
	displayName = model
	if m, ok := models.Model(model); ok {
		displayName = m.DisplayName
	}
	return model, effort, displayName, nil
}

func (s *BaseSession) UpdateUserAgent(ctx context.Context, userAgent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dto.UserAgent = userAgent
	s.dtoDirty = true
	return nil
}

func (s *BaseSession) UpdateSharedUntilMessageID(ctx context.Context, messageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dto.SharedUntilMessageID = messageID
	s.dtoDirty = true
	return nil
}

func (s *BaseSession) Subscribe() chan *Message {
	ch := make(chan *Message)
	s.mu.Lock()
	s.subscribers[ch] = struct{}{}
	s.mu.Unlock()
	return ch
}

func (s *BaseSession) Unsubscribe(ch chan *Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.subscribers, ch)
	close(ch)
}

func (s *BaseSession) WithParent(messageID string) *Session {
	return &Session{
		BaseSession: s,
		ParentID:    messageID,
	}
}

func (s *BaseSession) ProjectInstructions() string {
	return s.projectInstructions
}

// MemoryEnabled reports whether memory applies to this session: its memories are injected into prompts and new ones may be written.
// It is false when memory is not available to the owner and when the owner has turned memory off (see loadUserMemories).
func (s *BaseSession) MemoryEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.memoryEnabled
}

// UserMemories returns the owner's memories. It is empty when memory is not enabled.
func (s *BaseSession) UserMemories() []*drivers.AIMemory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.userMemories
}

func (s *BaseSession) setUserMemories(memories []*drivers.AIMemory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.userMemories = memories
}

func (s *BaseSession) SetLLM(acquireLLM func(ctx context.Context) (drivers.AIService, func(), error)) {
	s.acquireLLM = acquireLLM
}

func (s *BaseSession) NextIndex() int {
	return len(s.messages)
}

func (s *BaseSession) Message(predicates ...Predicate) (*Message, bool) {
	for _, msg := range s.messages {
		match := true
		for _, p := range predicates {
			if !p(msg) {
				match = false
				break
			}
		}
		if match {
			return msg, true
		}
	}
	return nil, false
}

func (s *BaseSession) LatestMessage(predicates ...Predicate) (*Message, bool) {
	for i := len(s.messages) - 1; i >= 0; i-- {
		msg := s.messages[i]
		match := true
		for _, p := range predicates {
			if !p(msg) {
				match = false
				break
			}
		}
		if match {
			return msg, true
		}
	}
	return nil, false
}

func (s *BaseSession) Messages(predicates ...Predicate) []*Message {
	if len(predicates) == 0 {
		return slices.Clone(s.messages)
	}

	var res []*Message
	for _, msg := range s.messages {
		match := true
		for _, p := range predicates {
			if !p(msg) {
				match = false
				break
			}
		}
		if match {
			res = append(res, msg)
		}
	}
	return res
}

func (s *BaseSession) MessagesWithResults(predicates ...Predicate) []*Message {
	msgs := s.Messages(predicates...)
	return s.ExpandMessages(msgs, func(m *Message) []*Message {
		if m.Type != MessageTypeCall {
			return []*Message{m}
		}

		resMsg, ok := s.Message(FilterByParent(m.ID), FilterByType(MessageTypeResult))
		if !ok {
			// Skip the call if there isn't a corresponding result.
			return nil
		}

		return []*Message{m, resMsg}
	})
}

func (s *BaseSession) MessagesWithChildren(predicates ...Predicate) []*Message {
	msgs := s.Messages(predicates...)
	msgs = s.ExpandMessages(msgs, func(m *Message) []*Message {
		// If it's not a call, just return the message itself
		res := []*Message{m}
		if m.Type != MessageTypeCall {
			return res
		}

		// Find its children and return them too; for each child that's a call, add its result too
		for _, sm := range s.Messages(FilterByParent(m.ID)) {
			if sm.Type != MessageTypeCall {
				res = append(res, sm)
				continue
			}
			subResMsg, ok := s.Message(FilterByParent(sm.ID), FilterByType(MessageTypeResult))
			if !ok {
				// Skip the call if there isn't a corresponding result (e.g. it was cancelled).
				continue
			}
			res = append(res, sm, subResMsg)
		}

		return res
	})

	// Sort by index to maintain order
	slices.SortFunc(msgs, func(a, b *Message) int {
		return a.Index - b.Index
	})
	return msgs
}

func (s *BaseSession) MessagesWithDescendents(predicates ...Predicate) []*Message {
	ids := make(map[string]struct{})
	for _, initial := range s.Messages(predicates...) {
		ids[initial.ID] = struct{}{}
	}

	var res []*Message
	for _, m := range s.messages {
		if _, ok := ids[m.ID]; ok {
			res = append(res, m)
		} else if _, ok := ids[m.ParentID]; ok {
			ids[m.ID] = struct{}{}
			res = append(res, m)
		}
	}

	return res
}

func (s *BaseSession) ExpandMessages(msgs []*Message, fn func(m *Message) []*Message) []*Message {
	var res []*Message
	for _, msg := range msgs {
		newMsgs := fn(msg)
		res = append(res, newMsgs...)
	}
	return res
}

func (s *BaseSession) LatestRootCall() *Message {
	calls := s.Messages(FilterByRoot())
	if len(calls) == 0 {
		return nil
	}
	return calls[len(calls)-1]
}

type Predicate func(*Message) bool

func FilterByID(id string) Predicate {
	return func(m *Message) bool {
		return m.ID == id
	}
}

func FilterByParent(parentID string) Predicate {
	return func(m *Message) bool {
		return m.ParentID == parentID
	}
}

func FilterByRoot() Predicate {
	return func(m *Message) bool {
		return m.ParentID == ""
	}
}

func FilterByType(typ MessageType) Predicate {
	return func(m *Message) bool {
		return m.Type == typ
	}
}

func FilterByTool(tool string) Predicate {
	return func(m *Message) bool {
		return m.Tool == tool
	}
}

// Session wraps a BaseSession with a reference to the current call's parent message.
type Session struct {
	*BaseSession
	ParentID string
}

// AddMessageOptions provides options for Session.AddMessage.
type AddMessageOptions struct {
	Role        Role
	Type        MessageType
	Tool        string
	ContentType MessageContentType
	Content     string
}

// AddMessage adds a message linked to the current session's parent call.
func (s *Session) AddMessage(opts *AddMessageOptions) *Message {
	msg := &Message{
		ID:          uuid.NewString(),
		ParentID:    s.ParentID,
		SessionID:   s.id,
		Time:        time.Now(),
		Index:       s.NextIndex(),
		Role:        opts.Role,
		Type:        opts.Type,
		Tool:        opts.Tool,
		ContentType: opts.ContentType,
		Content:     opts.Content,
		dirty:       true,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.messages = append(s.messages, msg)
	s.messagesDirty = true
	for sub := range s.subscribers {
		sub <- msg
	}

	return msg
}

func (s *Session) RootID() string {
	root := s.ParentID
	if root == "" {
		panic("no parent ID set")
	}
	for range 100 { // Fail-safe, not expected to reach the limit
		msg, ok := s.Message(FilterByID(root))
		if !ok {
			panic(fmt.Errorf("failed to find referenced message with ID %q", root))
		}
		if msg.ParentID == "" {
			break
		}
		root = msg.ParentID
	}
	return root
}

// Tool returns a tool by name. Built-in tools take precedence over tools contributed by external MCP servers,
// which are only found after they have been discovered with ExternalServers.
func (s *Session) Tool(toolName string) (*CompiledTool, bool) {
	t, ok := s.runner.Tools[toolName]
	if ok {
		return t, true
	}
	return s.externalTool(toolName)
}

// CallResult contains the messages created during a tool call.
type CallResult struct {
	Call   *Message
	Result *Message
}

// CallOptions provides options for Session.Call.
type CallOptions struct {
	Role    Role
	Name    string
	Unwrap  bool
	Out     any
	Args    any
	Handler func(context.Context) (any, error)
}

// Call is the primary implementation for execution of tool calls.
// NOTE: This will be the primary implementation site for durable execution.
func (s *Session) Call(ctx context.Context, opts *CallOptions) (*CallResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	// Resolve the configured maximum message size.
	cfg, err := s.runner.Runtime.InstanceConfig(ctx, s.instanceID)
	if err != nil {
		return nil, fmt.Errorf("failed to get instance config: %w", err)
	}
	maxMessageSizeBytes := cfg.AIMaxMessageSizeBytes

	var argsJSON json.RawMessage
	argsJSON, err = json.Marshal(opts.Args)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal args: %w", err)
	}
	if len(argsJSON) > int(maxMessageSizeBytes) {
		return nil, fmt.Errorf("call args size %d exceeds maximum of %d bytes", len(argsJSON), maxMessageSizeBytes)
	}

	var callMsg *Message
	callSession := s
	callCtx := ctx
	if !opts.Unwrap {
		callMsg = s.AddMessage(&AddMessageOptions{
			Role:        opts.Role,
			Type:        MessageTypeCall,
			Tool:        opts.Name,
			ContentType: MessageContentTypeJSON,
			Content:     string(argsJSON),
		})
		callSession = s.WithParent(callMsg.ID)
		callCtx = WithSession(ctx, callSession)
	}

	handlerOut, handlerErr := func() (handlerOut any, handlerErr error) {
		// Instrumentation and logging
		callCtx, span := tracer.Start(callCtx, "ai.Session.Call", trace.WithAttributes(
			attribute.String("ai_session_id", s.id),
			attribute.String("tool", opts.Name),
			attribute.String("args", string(argsJSON)),
			semconv.EnduserID(s.claims.UserID),
		))
		s.logger.Info("tool call started", zap.String("tool", opts.Name))
		start := time.Now()

		// Gracefully handle panics in the tool handler
		defer func() {
			// Recover panics and handle as internal errors
			if err := recover(); err != nil {
				// Get stacktrace
				stack := make([]byte, 64<<10)
				stack = stack[:goruntime.Stack(stack, false)]

				// Return an internal error
				handlerErr = NewInternalError(fmt.Errorf("panic caught: %v\n\n%s", err, string(stack)))
			}

			// Finish instrumentation
			if handlerErr != nil {
				span.SetAttributes(attribute.String("err", handlerErr.Error()))
			}
			span.End()
			s.logger.Info("tool call finished", zap.String("tool", opts.Name), zap.Duration("duration", time.Since(start)), zap.Error(handlerErr))
		}()

		return opts.Handler(callCtx)
	}()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	var outJSON []byte
	if handlerErr == nil {
		outJSON, err = json.Marshal(handlerOut)
		if err != nil {
			handlerErr = fmt.Errorf("failed to marshal result: %w (out: %v)", err, handlerOut)
		} else if len(outJSON) > int(maxMessageSizeBytes) {
			handlerErr = fmt.Errorf("marshaled result size %d exceeds maximum of %d bytes", len(outJSON), maxMessageSizeBytes)
			outJSON = nil
		}
	}

	var resultMsg *Message
	if !opts.Unwrap {
		var resultContentType MessageContentType
		var resultContent string
		if handlerErr == nil {
			resultContentType = MessageContentTypeJSON
			resultContent = string(outJSON)
		} else {
			resultContentType = MessageContentTypeError
			resultContent = handlerErr.Error()
		}

		resultMsg = callSession.AddMessage(&AddMessageOptions{
			Role:        opts.Role,
			Type:        MessageTypeResult,
			Tool:        opts.Name,
			ContentType: resultContentType,
			Content:     resultContent,
		})
	}

	if handlerErr == nil && opts.Out != nil {
		err := json.Unmarshal(outJSON, opts.Out)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal result: %w", err)
		}
	}

	res := &CallResult{
		Call:   callMsg,
		Result: resultMsg,
	}

	return res, handlerErr
}

// CallToolOptions provides options for Session.CallTool.
type CallToolOptions struct {
	Role   Role
	Tool   string
	Unwrap bool
	Out    any
	Args   any
}

// nonBillableToolCalls are high-level orchestration tools (the agents) that don't do real work themselves; all other tool calls count as billable api_calls.
var nonBillableToolCalls = map[string]bool{
	RouterAgentName:    true,
	AnalystAgentName:   true,
	DeveloperAgentName: true,
	FeedbackAgentName:  true,
	UpdateMemoryName:   true, // bookkeeping about the user, not work on their data
}

// CallToolWithOptions runs a tool call in the current session and adds it, its result, and all messages from nested calls to the session.
func (s *Session) CallToolWithOptions(ctx context.Context, opts *CallToolOptions) (*CallResult, error) {
	// Emit a billable tool_call metric. This is the shared point for all agent tool calls (chat, AI reports,
	// and the MCP server), so counting here covers them uniformly. Tool calls are tracked separately from api_calls
	// since they are agent actions rather than external API requests. High-level orchestration tools (the agents)
	// are excluded since they don't do real work themselves. App-only tools (see MCPAppTool) count like any other tool:
	// they run real queries on behalf of the widget, even though their calls are not persisted in the session.
	if !nonBillableToolCalls[opts.Tool] {
		s.activity.RecordMetric(ctx, "tool_call", 1, attribute.String("tool", opts.Tool))
	}

	var err error
	argsJSON, err := json.Marshal(opts.Args)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal args: %w", err)
	}

	return s.Call(ctx, &CallOptions{
		Role:   opts.Role,
		Name:   opts.Tool,
		Unwrap: opts.Unwrap,
		Out:    opts.Out,
		Args:   json.RawMessage(argsJSON), // Prevents double serialization
		Handler: func(ctx context.Context) (any, error) {
			t, ok := s.Tool(opts.Tool)
			if !ok {
				return nil, fmt.Errorf("unknown tool %q", opts.Tool)
			}
			ok, err := t.CheckAccess(ctx)
			if err != nil {
				return nil, fmt.Errorf("failed to check access for tool %q: %w", opts.Tool, err)
			}
			if !ok {
				return nil, fmt.Errorf("access denied to tool %q", opts.Tool)
			}
			return t.JSONHandler(ctx, argsJSON)
		},
	})
}

// CallTool is a convenience wrapper around CallToolWithOptions that makes a normal assistant tool call.
func (s *Session) CallTool(ctx context.Context, role Role, toolName string, out, args any) (*CallResult, error) {
	return s.CallToolWithOptions(ctx, &CallToolOptions{
		Role: role,
		Tool: toolName,
		Out:  out,
		Args: args,
	})
}

// CompleteOptions provides options for Session.Complete.
type CompleteOptions struct {
	Messages      []*aiv1.CompletionMessage
	Tools         []string
	MaxIterations int
	// CheckResponse optionally checks the final text response before Complete returns it.
	// It gets the response and the messages the LLM saw when writing it, and returns feedback if the response fails the check.
	// The loop then shows the LLM its response and the feedback, and continues so the LLM can revise it;
	// the rejected response is not added to the session, so the user never sees it.
	// This happens at most once per completion and not on the last iteration, so a revision is returned even if it also fails.
	CheckResponse func(response string, messages []*aiv1.CompletionMessage) string
	// Model and Effort override the AI connector's default model and effort, usually with the conversation's choice (see ModelChoice).
	// The AI connector resolves a model it doesn't offer, or an effort the model doesn't support, to its defaults.
	Model  string
	Effort string
	// The complete loop will add intermediate messages for LLM thinking and tool calls to session under the current call.
	// In some cases, it's desirable to capture these intermediate messages in the parent call's context, in other cases it's better to isolate them and only expose the final result to the parent context.
	// When UnwrapCall is true, we run the completion loop within the current call, otherwise we wrap the complete loop in a new call to isolate internal messages.
	UnwrapCall bool
}

// Complete runs LLM completions.
// If tools are provided, it runs a completion loop involving multiple LLM invocations.
// If the output pointer is not a string and not nil, it infers the output schema using reflection and instructs the LLM to produce structured output.
func (s *Session) Complete(ctx context.Context, name string, out any, opts *CompleteOptions) error {
	// Validate max iterations and apply defaults.
	if opts.MaxIterations == 0 {
		if len(opts.Tools) > 0 {
			opts.MaxIterations = 10
		} else {
			opts.MaxIterations = 1
		}
	}
	if opts.MaxIterations == 1 && len(opts.Tools) > 0 {
		return errors.New("max iterations must be greater than 1 when using tools")
	}

	// Resolve the configured LLM request timeout.
	cfg, err := s.runner.Runtime.InstanceConfig(ctx, s.instanceID)
	if err != nil {
		return fmt.Errorf("failed to get instance config: %w", err)
	}
	llmRequestTimeout := time.Duration(cfg.AILLMTimeoutSeconds) * time.Second

	// Prepare tool definitions.
	// offered tracks the tools actually presented to the LLM, so it cannot run tools it was not given
	// (such as an external server's tools that are scoped to another agent).
	tools := make([]*aiv1.Tool, 0, len(opts.Tools))
	offered := make(map[string]bool, len(opts.Tools))
	offer := func(ctx context.Context, toolName string) error {
		tool, ok := s.Tool(toolName)
		if !ok {
			return fmt.Errorf("unknown tool %q", toolName)
		}
		ok, err := tool.CheckAccess(ctx)
		if err != nil {
			return fmt.Errorf("failed to check access for tool %q: %w", toolName, err)
		}
		if !ok {
			return nil
		}
		toolPB, err := tool.AsProto()
		if err != nil {
			return fmt.Errorf("failed to convert tool to proto: %w", err)
		}
		tools = append(tools, toolPB)
		offered[toolName] = true
		return nil
	}
	for _, toolName := range opts.Tools {
		if err := offer(ctx, toolName); err != nil {
			return err
		}
	}
	if len(tools) > maxTools {
		return fmt.Errorf("too many tools: the connected external MCP servers bring the total to %d, but at most %d are supported; disconnect a server, or limit a server's tools with 'security.include' in its connector file", len(tools), maxTools)
	}

	// Prepare output schema.
	var outputText bool
	var outputSchema *jsonschema.Schema
	if out != nil {
		_, isStr := out.(*string)
		if isStr {
			outputText = true
		} else {
			outType := reflect.TypeOf(out)
			if outType.Kind() != reflect.Pointer {
				return fmt.Errorf("completion output must be a pointer, got %T", out)
			}
			if outType.Elem().Kind() != reflect.Struct && outType.Elem().Kind() != reflect.Map {
				return fmt.Errorf("completion output must be a string, struct or map, got %T", out)
			}
			var err error
			outputSchema, err = jsonschema.ForType(outType.Elem(), &jsonschema.ForOptions{})
			if err != nil {
				return fmt.Errorf("failed to infer schema for output type: %w", err)
			}
		}
	}

	// Create a lambda that runs the complete loop.
	completeLoop := func(ctx context.Context) (outVal any, outErr error) {
		// Reload session from the new context (may be a sub-call when !opts.UnwrapCall)
		s := GetSession(ctx)

		// Get LLM handle
		llm, release, err := s.acquireLLM(ctx)
		if err != nil {
			return nil, err
		}
		defer release()

		// Setup input messages.
		messages := slices.Clone(opts.Messages)

		// TODO: For durable execution, add messages from current scope.

		// Telemetry
		var iterations, truncations, inputTokens, outputTokens, cachedInputTokens, cacheWriteInputTokens int
		var provider string
		var model, effort string
		if models := llm.Models(); models != nil {
			model, effort = models.Resolve(opts.Model, opts.Effort)
		}
		var responseChecked, responseRejected bool
		s.logger.Debug("completion started",
			zap.Int("initial_messages", len(messages)),
			zap.Int("tools_count", len(tools)),
			zap.Int("max_iterations", opts.MaxIterations),
			observability.ZapCtx(ctx),
		)
		defer func() {
			s.logger.Debug("completion finished",
				zap.Int("iterations", iterations),
				zap.Int("iterations_with_truncation", truncations),
				zap.Int("added_messages", len(messages)-len(opts.Messages)),
				zap.Int("total_messages", len(messages)),
				zap.Error(outErr),
				observability.ZapCtx(ctx),
			)

			var outErrStr string
			if outErr != nil {
				outErrStr = outErr.Error()
			}
			s.activity.Record(ctx, activity.EventTypeLog, "ai_completion",
				attribute.String("parent_message_id", s.ParentID),
				attribute.String("parent_tool", name),
				attribute.String("error", outErrStr),
				attribute.Int("iterations", iterations),
				attribute.Int("iterations_with_truncation", truncations),
				attribute.Int("max_iterations", opts.MaxIterations),
				attribute.Int("tools_count", len(tools)),
				attribute.Int("initial_messages", len(opts.Messages)),
				attribute.Int("added_messages", len(messages)-len(opts.Messages)),
				attribute.Int("input_tokens", inputTokens),
				attribute.Int("output_tokens", outputTokens),
				attribute.Int("cached_input_tokens", cachedInputTokens),
				attribute.Int("cache_write_input_tokens", cacheWriteInputTokens),
				attribute.String("provider", provider),
				attribute.String("model", model),
				attribute.String("effort", effort),
				attribute.Bool("response_rejected", responseRejected),
			)

			// Emit billable token metrics. Tagged with the request source, the LLM provider, and whether the completion used
			// the Rill-managed AI connector, so the billable scope is decided downstream in SQL (emitted for every completion,
			// unlike tool_call). Values are reported as the provider returns them; cached_input_tokens is emitted separately
			// so billing can price cached input at the cheaper rate (its relationship to input_tokens is provider-specific),
			// and cache_write_input_tokens so billing can price cache writes at their premium rate.
			source := attribute.String("source", string(runtime.RequestSourceFromContext(ctx)))
			managedAI := attribute.Bool("managed_ai", s.managedAI)
			providerAttr := attribute.String("provider", provider)
			if inputTokens > 0 {
				s.activity.RecordMetric(ctx, "input_tokens", float64(inputTokens), source, managedAI, providerAttr)
			}
			if outputTokens > 0 {
				s.activity.RecordMetric(ctx, "output_tokens", float64(outputTokens), source, managedAI, providerAttr)
			}
			if cachedInputTokens > 0 {
				s.activity.RecordMetric(ctx, "cached_input_tokens", float64(cachedInputTokens), source, managedAI, providerAttr)
			}
			if cacheWriteInputTokens > 0 {
				s.activity.RecordMetric(ctx, "cache_write_input_tokens", float64(cacheWriteInputTokens), source, managedAI, providerAttr)
			}
		}()

		// Complete and execute tool calls in a loop.
		var result *aiv1.CompletionMessage
		for i := range opts.MaxIterations {
			// Disable tool calls in the last iteration
			final := i+1 == opts.MaxIterations
			if final {
				tools = nil
				if i != 0 {
					messages = append(messages, NewTextCompletionMessage(RoleUser, "Tool call limit reached. Provide a final response without additional tool calls."))
				}
			}

			// Truncate messages to fit within LLM context window.
			truncMessages := maybeTruncateMessages(messages)

			// Telemetry
			iterations++
			if len(truncMessages) < len(messages) {
				truncations++
			}

			// Log iteration
			s.logger.Debug("completion iteration started", zap.Int("iteration", i), zap.Bool("iteration_is_final", final), zap.Int("messages_count", len(messages)), zap.Int("truncated_messages_count", len(truncMessages)), observability.ZapCtx(ctx))

			// Call the LLM to complete the messages.
			llmCtx, llmCancel := context.WithTimeout(ctx, llmRequestTimeout)
			res, err := llm.Complete(llmCtx, &drivers.CompleteOptions{
				Messages:     truncMessages,
				Tools:        tools,
				OutputSchema: outputSchema,
				Model:        opts.Model,
				Effort:       opts.Effort,
			})
			llmCancel()

			// Handle telemetry before checking the error
			var resMsgsCount int
			if res != nil {
				resMsgsCount = len(res.Message.Content)
				inputTokens += res.InputTokens
				outputTokens += res.OutputTokens
				cachedInputTokens += res.CachedInputTokens
				cacheWriteInputTokens += res.CacheWriteInputTokens
				if res.Provider != "" {
					provider = res.Provider
				}
			}
			s.logger.Debug("completion iteration got response", zap.Int("iteration", i), zap.Int("response_messages_count", resMsgsCount), zap.Error(err), observability.ZapCtx(ctx))

			// Handle LLM completion error
			if err != nil {
				if errors.Is(err, llmCtx.Err()) && errors.Is(err, context.DeadlineExceeded) { // Timeout from local ctx.
					return nil, fmt.Errorf("LLM request timed out after %s: %w", llmRequestTimeout, err)
				}
				if status.Code(err) == codes.DeadlineExceeded { // Timeout from admin service.
					return nil, fmt.Errorf("LLM request timed out: %w", err)
				}
				if errors.Is(err, ctx.Err()) {
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("completion failed: %w (stack: %s)", err, string(debug.Stack()))
			}

			// Break the tool call loop if no tool calls were requested.
			var hasCall bool
			for _, block := range res.Message.Content {
				if call := block.GetToolCall(); call != nil {
					hasCall = true
					break
				}
			}
			if !hasCall {
				// Let the LLM revise a response that fails the check, while it can still call tools to do so.
				if opts.CheckResponse != nil && !responseChecked && !final {
					responseChecked = true
					var response strings.Builder
					for _, block := range res.Message.Content {
						response.WriteString(block.GetText())
					}
					if feedback := opts.CheckResponse(response.String(), messages); feedback != "" {
						responseRejected = true
						s.logger.Debug("completion response failed check", zap.Int("iteration", i), observability.ZapCtx(ctx))
						messages = append(messages, NewTextCompletionMessage(RoleAssistant, response.String()), NewTextCompletionMessage(RoleUser, feedback))
						continue
					}
				}
				result = res.Message
				break
			}

			// Add returned blocks as messages.
			// Run the requested tool calls.
			// TODO: How to do durable execution here?
			// Tools loaded with search_external_tools are offered after the response is processed:
			// later calls in the same response were made without their schemas.
			var loaded []string
			for _, block := range res.Message.Content {
				switch block := block.BlockType.(type) {
				case *aiv1.ContentBlock_Reasoning:
					// Some providers require the reasoning to be passed back within the tool call loop, so keep it for the next iterations.
					// It isn't added to the session, since it's only needed until the loop completes.
					messages = append(messages, &aiv1.CompletionMessage{
						Role:    string(RoleAssistant),
						Content: []*aiv1.ContentBlock{{BlockType: block}},
					})
				case *aiv1.ContentBlock_Text:
					msg := s.AddMessage(&AddMessageOptions{
						Role:        RoleAssistant,
						Type:        MessageTypeProgress,
						ContentType: MessageContentTypeText,
						Content:     block.Text,
					})
					msgPB, err := s.NewCompletionMessage(msg)
					if err != nil {
						return nil, err
					}
					messages = append(messages, msgPB)
				case *aiv1.ContentBlock_ToolCall:
					var toolResult *CallResult
					var err error
					if offered[block.ToolCall.Name] {
						toolResult, err = s.CallToolWithOptions(ctx, &CallToolOptions{
							Role: RoleAssistant,
							Tool: block.ToolCall.Name,
							Out:  nil,
							Args: block.ToolCall.Input.AsMap(),
						})
					} else {
						// The LLM named a tool it was not offered. Record the refusal as a structured error instead of running it.
						toolName := block.ToolCall.Name
						toolResult, err = s.Call(ctx, &CallOptions{
							Role: RoleAssistant,
							Name: toolName,
							Args: block.ToolCall.Input.AsMap(),
							Handler: func(ctx context.Context) (any, error) {
								return nil, fmt.Errorf("tool %q is not available in this context", toolName)
							},
						})
					}
					if err != nil {
						if ctx.Err() != nil {
							return nil, ctx.Err()
						}
						if toolResult == nil || toolResult.Result == nil {
							return nil, fmt.Errorf("tool execution failed without producing a structured error: %w", err)
						}
						// Fall through since it's a structured error that we can capture in the messages.
					} else if block.ToolCall.Name == SearchExternalToolsName {
						var found SearchExternalToolsResult
						if err := json.Unmarshal([]byte(toolResult.Result.Content), &found); err != nil {
							return nil, fmt.Errorf("failed to parse loaded external tools: %w", err)
						}
						for _, info := range found.Tools {
							loaded = append(loaded, info.Name)
						}
					}
					callMessage, err := s.NewCompletionMessage(toolResult.Call)
					if err != nil {
						return nil, err
					}
					resultMsg, err := s.NewCompletionMessage(toolResult.Result)
					if err != nil {
						return nil, err
					}
					messages = append(messages, callMessage, resultMsg)
				default:
					return nil, fmt.Errorf("unexpected progress block type: %T", block)
				}
			}
			for _, name := range loaded {
				if offered[name] {
					continue
				}
				if err := offer(ctx, name); err != nil {
					return nil, err
				}
			}
		}

		// Handle the final complete result
		if result == nil {
			return nil, fmt.Errorf("completion loop did not produce a final result")
		}
		for _, block := range result.Content {
			switch block := block.BlockType.(type) {
			case *aiv1.ContentBlock_Text:
				// Capture the output value as a type that we can deserialize into `out`.
				if outputText {
					outVal = block.Text
				} else if outputSchema != nil {
					outVal = json.RawMessage(block.Text)
				}
			case *aiv1.ContentBlock_Reasoning:
				// Not needed after the loop completes.
			default:
				return nil, fmt.Errorf("unexpected result block type: %T", block)
			}
		}

		return outVal, nil
	}

	_, err = s.Call(ctx, &CallOptions{
		Role:    RoleAssistant,
		Name:    name,
		Unwrap:  opts.UnwrapCall,
		Out:     out,
		Args:    nil,
		Handler: completeLoop,
	})
	return err
}

// LLMMarshaler is an interface for tool args and results types that want to customize their serialization to LLM content blocks.
// It is not used for tool calls/results invoked by the assistant, only for user-invoked calls/results.
type LLMMarshaler interface {
	ToLLM() *aiv1.ContentBlock
}

// UnmarshalMessageContent unmarshals the content of a message based on its content type and tool.
func (s *Session) UnmarshalMessageContent(m *Message) (any, error) {
	if m.ContentType != MessageContentTypeJSON {
		return m.Content, nil
	}

	if m.Tool == "" {
		var data any
		err := json.Unmarshal([]byte(m.Content), &data)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal JSON content %q for message %q: %w", m.Content, m.ID, err)
		}
		return data, nil
	}

	t, ok := s.Tool(m.Tool)
	if !ok {
		return nil, fmt.Errorf("unknown tool %q", m.Tool)
	}

	switch m.Type {
	case MessageTypeCall:
		args, err := t.UnmarshalArgs(m.Content)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal args %q for tool %q: %w", m.Content, m.Tool, err)
		}
		return args, nil

	case MessageTypeResult:
		result, err := t.UnmarshalResult(m.Content)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal result %q for tool %q: %w", m.Content, m.Tool, err)
		}
		return result, nil

	default:
		return m.Content, nil
	}
}

// MustUnmarshalMessageContent is like UnmarshalMessageContent but panics on error.
// This should only be used in tests.
func (s *Session) MustUnmarshalMessageContent(m *Message) any {
	res, err := s.UnmarshalMessageContent(m)
	if err != nil {
		panic(err)
	}
	return res
}

// NewCompletionMessage converts the message to an aiv1.CompletionMessage
func (s *Session) NewCompletionMessage(m *Message) (*aiv1.CompletionMessage, error) {
	role := RoleAssistant
	block := &aiv1.ContentBlock{
		BlockType: &aiv1.ContentBlock_Text{
			Text: m.Content,
		},
	}

	switch m.Type {
	case MessageTypeCall:
		// Calls made by the assistant are serialized as tool calls.
		// Any other calls are serialized as user messages.
		if m.Role != RoleAssistant {
			role = RoleUser

			// If the tool args have a custom marshaler, use it.
			args, err := s.UnmarshalMessageContent(m)
			if err != nil {
				return nil, err
			}
			if args, ok := args.(LLMMarshaler); ok && args != nil {
				block = args.ToLLM()
			}
		} else {
			var args map[string]any
			err := json.Unmarshal([]byte(m.Content), &args)
			if err != nil {
				return nil, fmt.Errorf("failed to unmarshal JSON args: %w", err)
			}
			argsPB, err := structpb.NewStruct(args)
			if err != nil {
				return nil, fmt.Errorf("failed to convert args to structpb: %w", err)
			}

			block = &aiv1.ContentBlock{
				BlockType: &aiv1.ContentBlock_ToolCall{
					ToolCall: &aiv1.ToolCall{
						Id:    completionMessageID(m.ID),
						Name:  m.Tool,
						Input: argsPB,
					},
				},
			}
		}

	case MessageTypeResult:
		// Results returned from calls made by the assistant are serialized as tool results.
		// Any other results are serialized as assistant messages.
		if m.Role != RoleAssistant {
			role = RoleAssistant

			switch m.ContentType {
			case MessageContentTypeJSON:
				// If the tool result has a custom marshaler, use it.
				result, err := s.UnmarshalMessageContent(m)
				if err != nil {
					return nil, err
				}
				if result, ok := result.(LLMMarshaler); ok && result != nil {
					block = result.ToLLM()
				}
			case MessageContentTypeError:
				block = &aiv1.ContentBlock{
					BlockType: &aiv1.ContentBlock_Text{
						Text: fmt.Sprintf("Execution error: %s", m.Content),
					},
				}
			}
		} else {
			role = RoleTool
			block = &aiv1.ContentBlock{
				BlockType: &aiv1.ContentBlock_ToolResult{
					ToolResult: &aiv1.ToolResult{
						Id:      completionMessageID(m.ParentID),
						Content: m.Content,
						IsError: m.ContentType == MessageContentTypeError,
					},
				},
			}
		}
	}

	return &aiv1.CompletionMessage{
		Role:    string(role),
		Content: []*aiv1.ContentBlock{block},
	}, nil
}

// NewCompletionMessages is a utility function for creating a list of completion messages from a list of session messages.
// NOTE: To support chaining, it panics on serialization errors. TODO: Move to a better chaining setup that enables error propagation.
func (s *Session) NewCompletionMessages(msgs []*Message) []*aiv1.CompletionMessage {
	var res []*aiv1.CompletionMessage
	for _, msg := range msgs {
		pm, err := s.NewCompletionMessage(msg)
		if err != nil {
			panic(err)
		}
		res = append(res, pm)
	}
	return res
}

// NewTextCompletionMessage is a utility function for creating a text completion message.
func NewTextCompletionMessage(role Role, content string) *aiv1.CompletionMessage {
	return &aiv1.CompletionMessage{
		Role: string(role),
		Content: []*aiv1.ContentBlock{
			{
				BlockType: &aiv1.ContentBlock_Text{
					Text: content,
				},
			},
		},
	}
}

// maybeTruncateMessages keeps recent messages and a few early ones for context.
// It's a simple placeholder strategy. In the future, we'll enhance this with AI summarization.
func maybeTruncateMessages(messages []*aiv1.CompletionMessage) []*aiv1.CompletionMessage {
	const (
		maxMessages = 100 // Keep up to 100 messages total
		keepFirst   = 4   // Always keep first 4 messages for context
		keepLast    = 16  // Keep last 16 messages
	)

	if len(messages) <= maxMessages {
		return messages
	}

	var result []*aiv1.CompletionMessage

	// Keep first messages
	result = append(result, messages[:keepFirst]...)

	// Add truncation indicator
	skipped := len(messages) - keepFirst - keepLast
	result = append(result, &aiv1.CompletionMessage{
		Role: "system",
		Content: []*aiv1.ContentBlock{
			{
				BlockType: &aiv1.ContentBlock_Text{
					Text: fmt.Sprintf("... [%d messages omitted for brevity] ...", skipped),
				},
			},
		},
	})

	// Keep last messages
	start := len(messages) - keepLast
	result = append(result, messages[start:]...)

	// Make sure there are no partial tool calls/results
	unbalancedIDs := make(map[string]bool)
	for _, msg := range result {
		for _, block := range msg.Content {
			if call := block.GetToolCall(); call != nil {
				unbalancedIDs[call.Id] = true
			} else if res := block.GetToolResult(); res != nil {
				unbalancedIDs[res.Id] = !unbalancedIDs[res.Id]
			}
		}
	}
	result = slices.DeleteFunc(result, func(msg *aiv1.CompletionMessage) bool {
		for _, block := range msg.Content {
			if call := block.GetToolCall(); call != nil {
				return unbalancedIDs[call.Id]
			} else if res := block.GetToolResult(); res != nil {
				return unbalancedIDs[res.Id]
			}
		}
		return false
	})

	// Remove reasoning blocks, since providers that require them (e.g. Claude) reject them after the history they were produced from has changed.
	// Removing all of them is allowed; removing only some of them is not.
	result = slices.DeleteFunc(result, func(msg *aiv1.CompletionMessage) bool {
		return slices.ContainsFunc(msg.Content, func(block *aiv1.ContentBlock) bool {
			return block.GetReasoning() != nil
		})
	})

	return result
}

// completionMessageID turns a UUID into a truncated ID suitable for use in completion messages (which don't require IDs to be globally unique).
func completionMessageID(id string) string {
	return strings.ReplaceAll(id, "-", "")[0:16]
}

// agentName returns the name of the agent whose call the current call is nested in, or an empty string if there is none.
func (s *Session) agentName() string {
	id := s.ParentID
	for range 100 { // Fail-safe, not expected to reach the limit
		if id == "" {
			return ""
		}
		msg, ok := s.Message(FilterByID(id))
		if !ok {
			return ""
		}
		if msg.Type == MessageTypeCall && (msg.Tool == AnalystAgentName || msg.Tool == DeveloperAgentName) {
			return msg.Tool
		}
		id = msg.ParentID
	}
	return ""
}
