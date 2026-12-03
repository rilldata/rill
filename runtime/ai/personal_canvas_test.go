package ai_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestPersonalCanvasCheckAccess(t *testing.T) {
	enabled := map[string]string{"rill.yaml": "features:\n  personal_canvases: true\n"}
	disabled := map[string]string{"rill.yaml": "features:\n  personal_canvases: false\n"}

	user := map[string]any{"email": "user@example.com"}
	service := map[string]any{"name": "my-service"}

	tests := []struct {
		name        string
		files       map[string]string
		environment string
		userID      string
		attrs       map[string]any
		permissions []runtime.Permission
		want        bool
	}{
		{name: "user with AI in a project with personal canvases", files: enabled, userID: uuid.NewString(), attrs: user, permissions: []runtime.Permission{runtime.UseAI}, want: true},
		{name: "personal canvases disabled", files: disabled, userID: uuid.NewString(), attrs: user, permissions: []runtime.Permission{runtime.UseAI}, want: false},
		{name: "no user, as in Act runs", files: enabled, permissions: []runtime.Permission{runtime.UseAI}, want: false},
		{name: "service token", files: enabled, userID: uuid.NewString(), attrs: service, permissions: []runtime.Permission{runtime.UseAI}, want: false},
		{name: "missing AI permission", files: enabled, userID: uuid.NewString(), attrs: user, want: false},
		{name: "non-prod deployment", files: enabled, environment: "dev", userID: uuid.NewString(), attrs: user, permissions: []runtime.Permission{runtime.UseAI}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			environment := tt.environment
			if environment == "" {
				environment = "prod"
			}
			rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{Files: tt.files, Environment: environment})
			s := newPersonalCanvasSession(t, rt, instanceID, tt.userID, tt.attrs, tt.permissions...)
			ctx := ai.WithSession(t.Context(), s)

			// develop_personal_canvas follows the user's access.
			tool, ok := s.Tool(ai.DevelopPersonalCanvasName)
			require.True(t, ok)
			allowed, err := tool.CheckAccess(ctx)
			require.NoError(t, err)
			require.Equal(t, tt.want, allowed)

			// write_personal_canvas is never available outside develop_personal_canvas, so neither MCP clients nor the analyst see it.
			tool, ok = s.Tool(ai.WritePersonalCanvasName)
			require.True(t, ok)
			allowed, err = tool.CheckAccess(ctx)
			require.NoError(t, err)
			require.False(t, allowed)

			// Inside develop_personal_canvas, write_personal_canvas follows the user's access.
			_, err = s.Call(ctx, &ai.CallOptions{
				Role: ai.RoleAssistant,
				Name: ai.DevelopPersonalCanvasName,
				Args: json.RawMessage(`{}`),
				Handler: func(ctx context.Context) (any, error) {
					allowed, err := tool.CheckAccess(ctx)
					require.NoError(t, err)
					require.Equal(t, tt.want, allowed)
					return map[string]any{}, nil
				},
			})
			require.NoError(t, err)
		})
	}
}

func TestDevelopPersonalCanvasOnlyEditsOwnCanvases(t *testing.T) {
	owner := uuid.NewString()
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Environment: "prod",
		Files: map[string]string{
			"rill.yaml": "features:\n  personal_canvases: true\n",
			// A personal canvas as the admin service presents it in the runtime's repo.
			"__virtual__/personal/sales-1a2b3c4d.yaml": "type: canvas\nrows: []\nannotations:\n  admin_owner_user_id: " + owner + "\n",
		},
	})

	// Another user can't edit it, and the error doesn't reveal that it exists.
	s := newPersonalCanvasSession(t, rt, instanceID, uuid.NewString(), map[string]any{"email": "other@example.com"}, runtime.UseAI)
	_, err := s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
		Prompt: "Add a chart of revenue by country",
		Name:   "sales-1a2b3c4d",
	})
	require.ErrorContains(t, err, `personal canvas "sales-1a2b3c4d" not found`)

	// Same for a canvas that doesn't exist.
	_, err = s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
		Prompt: "Add a chart of revenue by country",
		Name:   "missing",
	})
	require.ErrorContains(t, err, `personal canvas "missing" not found`)
}

func TestPersonalCanvasStatus(t *testing.T) {
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Environment: "prod",
		Files:       map[string]string{"rill.yaml": "features:\n  personal_canvases: true\n"},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, -1, 0, 0)
	s := newPersonalCanvasSession(t, rt, instanceID, uuid.NewString(), map[string]any{"email": "user@example.com"}, runtime.UseAI)
	ctx := ai.WithSession(t.Context(), s)

	repo, release, err := rt.Repo(ctx, instanceID)
	require.NoError(t, err)
	t.Cleanup(release)
	path := ai.PersonalCanvasPath("sales-1a2b3c4d")

	// The parser hasn't seen the file when the status is requested, as when the admin service saved it.
	// The parse error must still be reported, not an empty status that reads as success.
	require.NoError(t, repo.Put(ctx, path, strings.NewReader("type: canvas\nrows: [\n")))
	resources, parseErr, err := ai.PersonalCanvasStatus(ctx, rt, path)
	require.NoError(t, err)
	require.NotEmpty(t, parseErr)
	require.Empty(t, resources)

	// Once fixed, the error is gone and the canvas is reported.
	require.NoError(t, repo.Put(ctx, path, strings.NewReader("type: canvas\nrows: []\n")))
	resources, parseErr, err = ai.PersonalCanvasStatus(ctx, rt, path)
	require.NoError(t, err)
	require.Empty(t, parseErr)
	require.Len(t, resources, 1)
	require.Equal(t, runtime.ResourceKindCanvas, resources[0]["kind"])
	require.Empty(t, resources[0]["reconcile_error"])
}

func TestListCanvases(t *testing.T) {
	owner := uuid.NewString()
	other := uuid.NewString()
	personal := func(userID string, shared bool) string {
		return fmt.Sprintf("type: canvas\ndisplay_name: Sales\nrows: []\nannotations:\n  admin_managed: \"true\"\n  admin_owner_user_id: %s\n  admin_shared: \"%t\"\n", userID, shared)
	}
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Environment: "prod",
		Files: map[string]string{
			"rill.yaml":                               "features:\n  personal_canvases: true\n",
			"canvases/overview.yaml":                  "type: canvas\ndisplay_name: Overview\nrows: []\n",
			"__virtual__/personal/mine.yaml":          personal(owner, false),
			"__virtual__/personal/mine-shared.yaml":   personal(owner, true),
			"__virtual__/personal/theirs.yaml":        personal(other, false),
			"__virtual__/personal/theirs-shared.yaml": personal(other, true),
		},
	})
	testruntime.RequireReconcileState(t, rt, instanceID, 6, 0, 0)

	shared := map[string]any{}
	list := func(userID string, admin bool) map[string]bool {
		attrs := map[string]any{"id": userID, "email": "user@example.com", "admin": admin}
		s := newPersonalCanvasSession(t, rt, instanceID, userID, attrs, runtime.ReadObjects, runtime.UseAI)
		var res *ai.ListCanvasesResult
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.ListCanvasesName, &res, &ai.ListCanvasesArgs{})
		require.NoError(t, err)
		canvases := map[string]bool{}
		for _, c := range res.Canvases {
			canvases[c["name"].(string)] = c["personal"].(bool)
			shared[c["name"].(string)] = c["shared"]
		}
		return canvases
	}

	// The owner sees the project's canvases and their own personal canvases, shared or not, marked as personal.
	require.Equal(t, map[string]bool{"overview": false, "mine": true, "mine-shared": true}, list(owner, false))

	// Their personal canvases tell whether they are shared, since changing a shared one is not private.
	require.Equal(t, map[string]any{"overview": nil, "mine": false, "mine-shared": true}, shared)

	// Other users' personal canvases are never listed, even for project admins who can open them.
	require.Equal(t, map[string]bool{"overview": false}, list(uuid.NewString(), false))
	require.Equal(t, map[string]bool{"overview": false}, list(uuid.NewString(), true))
}

func TestDevelopPersonalCanvasPrompt(t *testing.T) {
	owner := uuid.NewString()
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Environment: "prod",
		Files: map[string]string{
			"rill.yaml": "features:\n  personal_canvases: true\n",
			"__virtual__/personal/sales-1a2b3c4d.yaml": "type: canvas\ndisplay_name: Sales\nrows: []\nannotations:\n  admin_owner_user_id: " + owner + "\n",
		},
	})

	// A web chat session, which has memories.
	r := ai.NewRunner(rt, activity.NewNoopClient())
	s, err := r.Session(t.Context(), &ai.SessionOptions{
		InstanceID: instanceID,
		Claims: &runtime.SecurityClaims{
			UserID:         owner,
			UserAttributes: map[string]any{"email": "user@example.com"},
			Permissions:    []runtime.Permission{runtime.UseAI, runtime.ReadObjects},
		},
		UserAgent: "rill/test",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, s.Flush(t.Context()))
	})

	// The user stated a preference to the analyst, and another one to the developer agent.
	for agent, content := range map[string]string{
		ai.AnalystAgentName:   "Prefers amounts in euros.",
		ai.DeveloperAgentName: "Names models in snake_case.",
	} {
		call := s.AddMessage(&ai.AddMessageOptions{
			Role:        ai.RoleAssistant,
			Type:        ai.MessageTypeCall,
			Tool:        agent,
			ContentType: ai.MessageContentTypeJSON,
			Content:     "{}",
		})
		_, err := s.WithParent(call.ID).CallTool(t.Context(), ai.RoleAssistant, ai.UpdateMemoryName, nil, &ai.UpdateMemoryArgs{
			Action:  ai.MemoryOpAdd,
			Content: content,
		})
		require.NoError(t, err)
	}

	llm := &capturingAIService{}
	s.SetLLM(func(ctx context.Context) (drivers.AIService, func(), error) {
		return llm, func() {}, nil
	})
	_, err = s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
		Prompt: "Add a chart of revenue by country",
		Name:   "sales-1a2b3c4d",
	})
	require.NoError(t, err)

	// The sub-agent gets the dashboard to edit and the preferences the user stated to the analyst, which builds dashboards for business users.
	prompt := llm.promptText()
	require.Contains(t, prompt, "```yaml\ntype: canvas\ndisplay_name: Sales\n")
	require.Contains(t, prompt, "Prefers amounts in euros.")
	require.NotContains(t, prompt, "Names models in snake_case.")
}

func newPersonalCanvasSession(t *testing.T, rt *runtime.Runtime, instanceID, userID string, attrs map[string]any, permissions ...runtime.Permission) *ai.Session {
	t.Helper()
	r := ai.NewRunner(rt, activity.NewNoopClient())
	s, err := r.Session(t.Context(), &ai.SessionOptions{
		InstanceID: instanceID,
		Claims: &runtime.SecurityClaims{
			UserID:         userID,
			UserAttributes: attrs,
			Permissions:    permissions,
		},
		UserAgent: "mcp-client",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, s.Flush(t.Context()))
	})
	return s
}

func TestWritePersonalCanvasSavesTheTaskCanvas(t *testing.T) {
	owner := uuid.NewString()
	newSession := func(t *testing.T, admin *personalCanvasAdmin, turns ...turnFunc) *ai.Session {
		rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
			Environment:  "prod",
			AdminService: admin,
			Files: map[string]string{
				"rill.yaml": "features:\n  personal_canvases: true\n",
				"__virtual__/personal/sales-1a2b3c4d.yaml": "type: canvas\nrows: []\nannotations:\n  admin_owner_user_id: " + owner + "\n  admin_nonce: rev-read\n",
			},
		})
		s := newPersonalCanvasSession(t, rt, instanceID, owner, map[string]any{"email": "user@example.com"}, runtime.UseAI)
		llm := &scriptedAIService{turns: turns}
		s.SetLLM(func(ctx context.Context) (drivers.AIService, func(), error) {
			return llm, func() {}, nil
		})
		return s
	}
	write := func(displayName string) turnFunc {
		args := map[string]any{"yaml": "type: canvas\nrows: []\n"}
		if displayName != "" {
			args["display_name"] = displayName
		}
		return toolCallTurn(ai.WritePersonalCanvasName, args)
	}
	writeResults := func(s *ai.Session) []string {
		var res []string
		for _, m := range s.Messages(ai.FilterByType(ai.MessageTypeResult)) {
			if m.Tool == ai.WritePersonalCanvasName {
				res = append(res, m.Content)
			}
		}
		return res
	}

	t.Run("an edit is derived from the revision read, then from the one of each save", func(t *testing.T) {
		admin := &personalCanvasAdmin{}
		s := newSession(t, admin, write(""), write(""), textTurn("Done."))
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
			Prompt: "Add a chart of revenue by country",
			Name:   "sales-1a2b3c4d",
		})
		require.NoError(t, err)
		require.Len(t, admin.saves, 2)
		require.Equal(t, owner, admin.saves[0].UserID)
		require.Equal(t, "sales-1a2b3c4d", admin.saves[0].Name)
		require.Equal(t, "rev-read", admin.saves[0].Revision)
		require.Equal(t, "sales-1a2b3c4d", admin.saves[1].Name)
		require.Equal(t, "rev-1", admin.saves[1].Revision)
	})

	t.Run("a new canvas is created once, then edited", func(t *testing.T) {
		admin := &personalCanvasAdmin{}
		s := newSession(t, admin, write(""), write("Sales"), write(""), textTurn("Done."))
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
			Prompt: "Build a dashboard of revenue by country",
		})
		require.NoError(t, err)
		require.Contains(t, writeResults(s)[0], "display_name is required")
		require.Len(t, admin.saves, 2)
		require.Empty(t, admin.saves[0].Name)
		require.Equal(t, "Sales", admin.saves[0].DisplayName)
		require.Equal(t, "new-canvas-1a2b3c4d", admin.saves[1].Name)
		require.Equal(t, "rev-1", admin.saves[1].Revision)

		// The create is identified by the develop_personal_canvas call, so a retry within it can't create another canvas.
		call, ok := s.Message(ai.FilterByType(ai.MessageTypeCall), func(m *ai.Message) bool { return m.Tool == ai.DevelopPersonalCanvasName })
		require.True(t, ok)
		require.Equal(t, call.ID, admin.saves[0].RequestID)
	})

	t.Run("a canvas changed since it was read is not saved again", func(t *testing.T) {
		admin := &personalCanvasAdmin{err: status.Error(codes.Aborted, "personal file changed")}
		s := newSession(t, admin, write(""), textTurn("Done."))
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
			Prompt: "Add a chart of revenue by country",
			Name:   "sales-1a2b3c4d",
		})
		require.NoError(t, err)
		require.Contains(t, writeResults(s)[0], "changed since this task read it")
	})
}

// personalCanvasAdmin is an admin service that records the personal canvases saved through it.
type personalCanvasAdmin struct {
	drivers.AdminService // Not implemented; calls to methods that are not overridden panic
	mu                   sync.Mutex
	saves                []drivers.SavePersonalCanvasOptions
	err                  error // Returned by every save if set
}

func (a *personalCanvasAdmin) SavePersonalCanvas(ctx context.Context, opts *drivers.SavePersonalCanvasOptions) (*drivers.PersonalCanvas, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.saves = append(a.saves, *opts)
	if a.err != nil {
		return nil, a.err
	}
	name := opts.Name
	if name == "" {
		name = "new-canvas-1a2b3c4d"
	}
	return &drivers.PersonalCanvas{
		Name:     name,
		URL:      "https://ui.rilldata.com/org/proj/canvas/" + name,
		Revision: fmt.Sprintf("rev-%d", len(a.saves)),
	}, nil
}

func TestDevelopPersonalCanvasPromptSharing(t *testing.T) {
	owner := uuid.NewString()
	canvas := func(shared bool) string {
		return fmt.Sprintf("type: canvas\nrows: []\nannotations:\n  admin_owner_user_id: %s\n  admin_shared: \"%t\"\n", owner, shared)
	}
	rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Environment: "prod",
		Files: map[string]string{
			"rill.yaml": "features:\n  personal_canvases: true\n",
			"__virtual__/personal/private-1a2b3c4d.yaml": canvas(false),
			"__virtual__/personal/shared-1a2b3c4d.yaml":  canvas(true),
		},
	})
	develop := func(name string, confirmShared bool) (string, error) {
		s := newPersonalCanvasSession(t, rt, instanceID, owner, map[string]any{"email": "user@example.com"}, runtime.UseAI)
		llm := &capturingAIService{}
		s.SetLLM(func(ctx context.Context) (drivers.AIService, func(), error) {
			return llm, func() {}, nil
		})
		_, err := s.CallTool(t.Context(), ai.RoleUser, ai.DevelopPersonalCanvasName, nil, &ai.DevelopPersonalCanvasArgs{
			Prompt:        "Add a chart of revenue by country",
			Name:          name,
			ConfirmShared: confirmShared,
		})
		return llm.promptText(), err
	}

	// The sub-agent is told who sees its changes: only the user, unless they shared the dashboard.
	for _, name := range []string{"", "private-1a2b3c4d"} {
		p, err := develop(name, false)
		require.NoError(t, err)
		require.Contains(t, p, "private to them")
		require.NotContains(t, p, "everyone with access to the project")
	}

	// A shared dashboard is only edited once the user confirmed, whatever list_canvases said when the analyst listed it.
	p, err := develop("shared-1a2b3c4d", false)
	require.ErrorContains(t, err, "confirm_shared: true")
	require.Empty(t, p, "the sub-agent started")
	p, err = develop("shared-1a2b3c4d", true)
	require.NoError(t, err)
	require.Contains(t, p, "everyone with access to the project sees your changes")
	require.NotContains(t, p, "private to them")
}
