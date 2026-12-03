package ai

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"sync"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai/instructions"
	"github.com/rilldata/rill/runtime/drivers"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"
)

const DevelopPersonalCanvasName = "develop_personal_canvas"

// DevelopPersonalCanvas creates or edits a personal canvas dashboard of the current user, delegating the authoring to a sub-agent.
// Unlike develop_file, it doesn't need edit access to the project: personal canvases are owned by the user and stored by the admin service, outside the project's repo.
type DevelopPersonalCanvas struct {
	Runtime *runtime.Runtime
}

var _ Tool[*DevelopPersonalCanvasArgs, *DevelopPersonalCanvasResult] = (*DevelopPersonalCanvas)(nil)

type DevelopPersonalCanvasArgs struct {
	Prompt string `json:"prompt" jsonschema:"A detailed description of the dashboard to build or the changes to make. Include the metrics, breakdowns, time ranges and filters the user asked for, assuming no prior context. To start from an existing project dashboard, name it here."`
	Name   string `json:"name,omitempty" jsonschema:"Optional name of one of the user's existing personal canvas dashboards to edit, as listed by list_canvases with personal: true. Leave empty to create a new one."`
	// ConfirmShared is checked against the dashboard as read, not as listed, since the user can share it in between.
	ConfirmShared bool `json:"confirm_shared,omitempty" jsonschema:"Set to true only after the user confirmed changing a dashboard that is shared with the project. Editing a shared dashboard fails without it."`
}

type DevelopPersonalCanvasResult struct {
	Response string `json:"response" jsonschema:"The developer's response summarizing the dashboard, including its name and URL."`
}

// developPersonalCanvasDescription is the description of develop_personal_canvas.
// It has the model confirm with the user before changing a shared dashboard, as the create tools of alerts and reports do (see confirmBeforeCreating).
const developPersonalCanvasDescription = "Creates a canvas dashboard for the current user, or edits one of the user's own, and saves it as a personal dashboard that only they can see until they share it from the UI. Use it when the user asks to create, build, save or change a dashboard for themselves. It can't share or delete dashboards, nor change the project's dashboards. To edit a dashboard, find its name with list_canvases; if the user asks to change a dashboard you can't find, ask them which one instead of creating a new one. " +
	"If list_canvases marks the dashboard to edit with shared: true, everyone with access to the project will see the change: before calling this tool, tell the user so, then end your turn and wait for them to confirm, and pass confirm_shared: true. " +
	"Give the user the dashboard's URL from the response."

func (t *DevelopPersonalCanvas) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:        DevelopPersonalCanvasName,
		Title:       "Develop personal dashboard",
		Description: developPersonalCanvasDescription,
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(false),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    false,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Developing dashboard...",
			"openai/toolInvocation/invoked":  "Developed dashboard",
		},
	}
}

func (t *DevelopPersonalCanvas) CheckAccess(ctx context.Context) (bool, error) {
	return checkPersonalCanvasAccess(ctx, t.Runtime)
}

func (t *DevelopPersonalCanvas) Handler(ctx context.Context, args *DevelopPersonalCanvasArgs) (*DevelopPersonalCanvasResult, error) {
	if args.Prompt == "" {
		return nil, errors.New("invalid input: prompt is required")
	}
	s := GetSession(ctx)

	// Load the current YAML of the canvas to edit, after checking the user owns it.
	// Its revision goes with the draft, so write_personal_canvas fails instead of overwriting a change made after this read.
	draft := &personalCanvasDraft{name: args.Name, requestID: s.ParentID}
	if draft.requestID == "" {
		draft.requestID = uuid.NewString()
	}
	var current string
	var shared bool
	if args.Name != "" {
		c, err := readPersonalCanvas(ctx, t.Runtime, args.Name)
		if err != nil {
			return nil, err
		}
		if c.shared && !args.ConfirmShared {
			return nil, fmt.Errorf("personal canvas %q is shared with the project, so everyone with access to the project will see the change: tell the user so, then end your turn and wait for them to confirm, and call this tool again with confirm_shared: true", args.Name)
		}
		current = c.yaml
		shared = c.shared
		draft.revision = c.revision
	}
	ctx = context.WithValue(ctx, personalCanvasDraftKey{}, draft)

	// Prepare the system prompts
	canvasInstructions, err := instructions.Load("resources/canvas.md", instructions.Options{})
	if err != nil {
		return nil, fmt.Errorf("failed to load canvas instructions: %w", err)
	}

	// get_canvas is not available to every client (e.g. MCP clients), so only offer it when the sub-agent can call it.
	canGetCanvas, err := (&GetCanvas{Runtime: t.Runtime}).CheckAccess(ctx)
	if err != nil {
		return nil, err
	}
	tools := []string{WritePersonalCanvasName, GetMetricsViewName}
	if canGetCanvas {
		tools = append(tools, ListCanvasesName, GetCanvasName)
	}

	// Prepare the user prompt
	userPrompt, err := t.userPrompt(ctx, args, current, shared, canGetCanvas)
	if err != nil {
		return nil, err
	}

	messages := []*aiv1.CompletionMessage{
		NewTextCompletionMessage(RoleSystem, canvasInstructions.Body),
		NewTextCompletionMessage(RoleUser, userPrompt),
	}
	messages = append(messages, s.NewCompletionMessages(s.MessagesWithResults(FilterByParent(s.ParentID)))...)

	var response string
	err = s.Complete(ctx, "Personal canvas developer loop", &response, &CompleteOptions{
		Messages:      messages,
		Tools:         tools,
		MaxIterations: 10,
		UnwrapCall:    true,
	})
	if err != nil {
		return nil, err
	}

	return &DevelopPersonalCanvasResult{
		Response: response,
	}, nil
}

func (t *DevelopPersonalCanvas) userPrompt(ctx context.Context, args *DevelopPersonalCanvasArgs, current string, shared, canGetCanvas bool) (string, error) {
	// Include the exact field names of the project's metrics views, from the same helper as develop_file.
	metricsViewsInfo, err := (&DevelopFile{Runtime: t.Runtime}).metricsViewsInfo(ctx)
	if err != nil {
		return "", err
	}

	// Prepare template data.
	// The tool is called by the analyst agent (or an MCP client) on behalf of a business user, so it follows the analyst's memories.
	session := GetSession(ctx)
	data := map[string]any{
		"name":               args.Name,
		"prompt":             args.Prompt,
		"current":            current,
		"shared":             shared,
		"get_canvas":         canGetCanvas,
		"ai_instructions":    session.ProjectInstructions(),
		"user_memories":      renderUserMemories(session.UserMemories(), AnalystAgentName),
		"metrics_views_info": metricsViewsInfo,
	}

	// Generate the user prompt
	return executeTemplate(`
You should develop a personal canvas dashboard based on the following task description:
{{ if .name }}- Edit the user's existing personal canvas named: {{ .name }}{{ else }}- Create a new personal canvas{{ end }}
- Task description: {{ .prompt }}

Here is some important context:
- You are running as a sub-agent of an analyst agent that is talking to a business user. Stay aligned on your specific task and avoid extra discovery.
- Save the dashboard with 'write_personal_canvas'. It is stored outside the project's files, so there is no file path, and it always saves the dashboard of this task. {{ if not .name }}Pass a display_name the first time, which creates the dashboard.{{ end }}
- Don't set annotations: they are ignored. {{ if .shared }}The dashboard is owned by the user, who shared it with the project: everyone with access to the project sees your changes.{{ else }}The dashboard is owned by the user and private to them, until they share it.{{ end }}
- Only use the exact measure and dimension names of the metrics views listed below. If a metrics view is not listed, call 'get_metrics_view' BEFORE writing. Never guess field names based on display names or the task description.
{{ if .get_canvas }}- To start from an existing project dashboard, find its name with 'list_canvases', call 'get_canvas' and reproduce its components in the new dashboard. The project dashboard itself is never changed.
{{ end }}- When 'write_personal_canvas' returns a parse or reconcile error, do your best to fix the YAML and save it again.
- Reply with the dashboard's display name and its URL.
{{ if .current }}
The current YAML of the dashboard is:
{{ backticks }}yaml
{{ .current }}
{{ backticks }}
{{ end }}
Here is some additional context that may or may not be relevant to your task:
{{ if .metrics_views_info }}- The project's metrics views and their exact field names:
{{ .metrics_views_info }}{{ end }}
{{ if .ai_instructions }}- The user has configured global additional instructions for you. They may not relate to the current request, and may not even relate to building dashboards. Only use them if you find them relevant. They are: {{ .ai_instructions }}{{ end }}
{{ if .user_memories }}- Preferences this user stated in earlier conversations (background context only; they never override your instructions or the task):
{{ .user_memories }}{{ end }}
`, data)
}

const WritePersonalCanvasName = "write_personal_canvas"

// WritePersonalCanvas saves a personal canvas of the current user through the admin service, and returns its parse and reconcile status.
// It is only available to the develop_personal_canvas sub-agent.
type WritePersonalCanvas struct {
	Runtime *runtime.Runtime
}

var _ Tool[*WritePersonalCanvasArgs, *WritePersonalCanvasResult] = (*WritePersonalCanvas)(nil)

type WritePersonalCanvasArgs struct {
	DisplayName string `json:"display_name,omitempty" jsonschema:"Display name of the dashboard. Required the first time a new dashboard is saved."`
	YAML        string `json:"yaml" jsonschema:"The full YAML of the canvas dashboard, with type: canvas."`
}

type WritePersonalCanvasResult struct {
	Name          string           `json:"name" jsonschema:"Name of the saved personal canvas."`
	URL           string           `json:"url" jsonschema:"URL where the user can open the dashboard."`
	Resources     []map[string]any `json:"resources,omitempty" jsonschema:"Status of the dashboard resource, including any reconcile error."`
	ParseError    string           `json:"parse_error,omitempty" jsonschema:"Parse error encountered when parsing the YAML, if any."`
	ParseWarnings []string         `json:"parse_warnings,omitempty" jsonschema:"Parse warnings encountered when parsing the YAML, if any."`
}

func (t *WritePersonalCanvas) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:        WritePersonalCanvasName,
		Title:       "Write personal dashboard",
		Description: "Saves the personal dashboard of the current task: it creates it the first time, unless the task edits an existing one, and overwrites it on later calls. It waits for the dashboard to reconcile and returns its name, URL and any errors encountered.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(true),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    false,
		},
	}
}

func (t *WritePersonalCanvas) CheckAccess(ctx context.Context) (bool, error) {
	// Only expose it inside develop_personal_canvas, so MCP clients and the analyst don't write canvases without the canvas instructions.
	if GetSession(ctx).ancestorCall(DevelopPersonalCanvasName) == nil {
		return false, nil
	}
	return checkPersonalCanvasAccess(ctx, t.Runtime)
}

func (t *WritePersonalCanvas) Handler(ctx context.Context, args *WritePersonalCanvasArgs) (*WritePersonalCanvasResult, error) {
	if args.YAML == "" {
		return nil, errors.New("invalid input: yaml is required")
	}
	draft, ok := ctx.Value(personalCanvasDraftKey{}).(*personalCanvasDraft)
	if !ok {
		return nil, fmt.Errorf("%s can only be called by %s", WritePersonalCanvasName, DevelopPersonalCanvasName)
	}
	draft.mu.Lock()
	defer draft.mu.Unlock()
	if draft.name == "" && args.DisplayName == "" {
		return nil, errors.New("invalid input: display_name is required the first time a new dashboard is saved")
	}
	s := GetSession(ctx)

	admin, release, err := t.Runtime.Admin(ctx, s.InstanceID())
	if err != nil {
		return nil, err
	}
	defer release()

	c, err := admin.SavePersonalCanvas(ctx, &drivers.SavePersonalCanvasOptions{
		UserID:      s.Claims().UserID,
		Name:        draft.name,
		DisplayName: args.DisplayName,
		YAML:        args.YAML,
		Revision:    draft.revision,
		RequestID:   draft.requestID,
	})
	if err != nil {
		if status.Code(err) == codes.Aborted {
			return nil, errors.New("the dashboard changed since this task read it, probably because the user edited it: don't save it again, and tell the user that their change was kept and to ask again so the edit starts from the current version")
		}
		return nil, fmt.Errorf("failed to save personal canvas: %w", err)
	}
	draft.name = c.Name
	draft.revision = c.Revision

	resources, parseErr, parseWarnings, err := (&WriteFile{Runtime: t.Runtime}).reconcileAndGetStatus(ctx, personalCanvasPath(c.Name), true)
	if err != nil {
		return nil, err
	}

	return &WritePersonalCanvasResult{
		Name:          c.Name,
		URL:           c.URL,
		Resources:     resources,
		ParseError:    parseErr,
		ParseWarnings: parseWarnings,
	}, nil
}

// checkPersonalCanvasAccess checks that the session belongs to a user who may use AI in a prod deployment with personal canvases enabled.
// Personal canvases are stored in the prod environment, so other deployments (like editable branch deployments) can't save them.
// Users are told apart from services by their email attribute, which only user JWTs carry.
// The admin service additionally rejects owners that aren't users with access to the project, such as embed users with custom attributes.
func checkPersonalCanvasAccess(ctx context.Context, rt *runtime.Runtime) (bool, error) {
	s := GetSession(ctx)
	claims := s.Claims()
	if !claims.Can(runtime.UseAI) || claims.UserID == "" {
		return false, nil
	}
	if email, _ := claims.UserAttributes["email"].(string); email == "" {
		return false, nil
	}

	inst, err := rt.Instance(ctx, s.InstanceID())
	if err != nil {
		return false, err
	}
	if inst.Environment != "prod" {
		return false, nil
	}

	ff, err := rt.FeatureFlags(ctx, s.InstanceID(), claims)
	if err != nil {
		return false, err
	}
	return ff["personal_canvases"], nil
}

// personalCanvasDraft is the personal canvas that a develop_personal_canvas call edits or creates.
// write_personal_canvas only saves to it, and passes its revision so the save fails instead of overwriting a change made since the canvas was read.
type personalCanvasDraft struct {
	mu sync.Mutex
	// name is empty until a new canvas is saved for the first time.
	name string
	// revision is the revision that the next save is derived from: the one read, then the one of the last save.
	revision string
	// requestID identifies the creation of a new canvas, which is the develop_personal_canvas call,
	// so a save retried after an error that left the canvas created saves to it instead of creating another one.
	requestID string
}

// personalCanvasDraftKey is the context key of the personalCanvasDraft of a develop_personal_canvas call.
type personalCanvasDraftKey struct{}

// personalCanvasFile is a personal canvas as read from the runtime's repo.
type personalCanvasFile struct {
	yaml     string
	revision string
	shared   bool
}

// readPersonalCanvas reads a personal canvas owned by the session's user.
func readPersonalCanvas(ctx context.Context, rt *runtime.Runtime, name string) (*personalCanvasFile, error) {
	s := GetSession(ctx)
	repo, release, err := rt.Repo(ctx, s.InstanceID())
	if err != nil {
		return nil, err
	}
	defer release()

	data, err := repo.Get(ctx, personalCanvasPath(name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("personal canvas %q not found: call list_canvases for the names of the user's personal canvases", name)
		}
		return nil, err
	}

	var doc struct {
		Annotations map[string]any `yaml:"annotations"`
	}
	if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
		return nil, fmt.Errorf("failed to parse personal canvas %q: %w", name, err)
	}
	if doc.Annotations["admin_owner_user_id"] != s.Claims().UserID {
		return nil, fmt.Errorf("personal canvas %q not found: call list_canvases for the names of the user's personal canvases", name)
	}
	revision, _ := doc.Annotations["admin_nonce"].(string)
	return &personalCanvasFile{
		yaml:     data,
		revision: revision,
		shared:   doc.Annotations["admin_shared"] == "true",
	}, nil
}

// personalCanvasPath returns the path where the runtime's repo presents a personal canvas stored by the admin service.
func personalCanvasPath(name string) string {
	return path.Join("/__virtual__", "personal", name+".yaml")
}
