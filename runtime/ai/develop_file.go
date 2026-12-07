package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	aiv1 "github.com/rilldata/rill/proto/gen/rill/ai/v1"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/ai/instructions"
	"github.com/rilldata/rill/runtime/parser"
	"go.uber.org/zap"
)

const DevelopFileName = "develop_file"

type DevelopFile struct {
	Runtime *runtime.Runtime
}

var _ Tool[*DevelopFileArgs, *DevelopFileResult] = (*DevelopFile)(nil)

type DevelopFileArgs struct {
	Path   string `json:"path" jsonschema:"The path of a .yaml or .sql file to create, update or delete."`
	Type   string `json:"type,omitempty" jsonschema:"Type of Rill file to develop (optional, but recommended if known). Options: rill.yaml, .env, connector, model, metrics_view, explore, canvas, component, theme, notification_template, api, alert, report."`
	Prompt string `json:"prompt" jsonschema:"A detailed description of how to develop the file. Include any relevant details assuming no prior context except the path's current content and status (if any)."`
}

type DevelopFileResult struct {
	Response string `json:"response" jsonschema:"The developer's response summarizing the actions taken."`
}

func (t *DevelopFile) Spec() *mcp.Tool {
	return &mcp.Tool{
		Name:        DevelopFileName,
		Title:       "Develop file",
		Description: "Developer agent that creates, edits or deletes a single Rill project file based on a prompt. It has no prior context from the conversation, but has deep knowledge of Rill project development and best practices.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: boolPtr(true),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(false),
			ReadOnlyHint:    false,
		},
		Meta: map[string]any{
			"openai/toolInvocation/invoking": "Developing file...",
			"openai/toolInvocation/invoked":  "Developed file",
		},
	}
}

func (t *DevelopFile) CheckAccess(ctx context.Context) (bool, error) {
	return checkDeveloperAccess(ctx, true)
}

func (t *DevelopFile) Handler(ctx context.Context, args *DevelopFileArgs) (*DevelopFileResult, error) {
	// Validate input
	if args.Path == "" || args.Prompt == "" {
		return nil, fmt.Errorf("invalid input: path and prompt are required")
	}
	path, err := normalizeFilePath(args.Path)
	if err != nil {
		return nil, err
	}
	args.Path = path

	// Prepare the system prompts
	generalInstructions, err := instructions.Load("development.md", instructions.Options{Memory: GetSession(ctx).MemoryEnabled()})
	if err != nil {
		return nil, fmt.Errorf("failed to load developer agent system prompt: %w", err)
	}
	var resourceInstructions *instructions.Instruction
	switch args.Type {
	case "", ".env", "api", "alert", "report":
		// These types currently don't have additional resource-specific instructions
	case "rill.yaml":
		resourceInstructions, err = instructions.Load("resources/rillyaml.md", instructions.Options{})
		if err != nil {
			return nil, fmt.Errorf("failed to load developer agent resource-specific system prompt: %w", err)
		}
	case "connector", "model", "metrics_view", "explore", "canvas", "component", "theme", "notification_template":
		resourceInstructions, err = instructions.Load(fmt.Sprintf("resources/%s.md", args.Type), instructions.Options{})
		if err != nil {
			return nil, fmt.Errorf("failed to load developer agent resource-specific system prompt: %w", err)
		}
	default:
		return nil, fmt.Errorf("invalid input: unsupported resource type %q", args.Type)
	}

	// Load the project's skills. Loading failures should degrade the response, not fail it.
	s := GetSession(ctx)
	skills, err := s.Skills(ctx)
	if err != nil {
		s.logger.Warn("failed to load project skills", zap.Error(err))
		skills = nil
	}

	// Prepare the user prompt
	userPrompt, err := t.userPrompt(ctx, args)
	if err != nil {
		return nil, err
	}

	// Pre-invoke some tool calls
	_, err = s.CallTool(ctx, RoleAssistant, ListFilesName, nil, &ListFilesArgs{})
	if err != nil {
		return nil, err
	}
	_, err = s.CallTool(ctx, RoleAssistant, ProjectStatusName, nil, &ProjectStatusArgs{})
	if err != nil {
		return nil, err
	}
	_, _ = s.CallTool(ctx, RoleAssistant, ReadFileName, nil, &ReadFileArgs{
		Path: args.Path,
	})
	if ctx.Err() != nil { // Ignore tool error since the file may not exist
		return nil, ctx.Err()
	}
	// Pre-invoke the skill tools so the sub-agent, which does not see the parent conversation, discovers the project's skills and follows the always-apply ones.
	if len(skills) > 0 {
		err = preloadSkills(ctx, s, skills, parser.SkillAgentDeveloper)
		if err != nil {
			return nil, err
		}
	}

	// Build initial completion messages
	messages := []*aiv1.CompletionMessage{NewTextCompletionMessage(RoleSystem, generalInstructions.Body)}
	if resourceInstructions != nil {
		messages = append(messages, NewTextCompletionMessage(RoleSystem, resourceInstructions.Body))
	}
	messages = append(messages, NewTextCompletionMessage(RoleUser, userPrompt))
	messages = append(messages, s.NewCompletionMessages(s.MessagesWithResults(FilterByParent(s.ParentID)))...)

	// Determine tools that can be used
	tools := []string{
		SearchFilesName,
		ReadFileName,
		WriteFileName,
		GetMetricsViewName,
		ListBucketsName,
		ListBucketObjectsName,
		ListTablesName,
		ShowTableName,
		QuerySQLName,
	}
	if args.Type == "notification_template" {
		tools = append(tools, PreviewNotificationTemplateName)
	}
	if len(skills) > 0 {
		tools = append(tools, ListSkillsName, LoadSkillName)
	}

	// Run an LLM tool call loop with the model and effort chosen for the conversation
	model, effort := s.ModelChoice()
	var response string
	err = s.Complete(ctx, "File developer loop", &response, &CompleteOptions{
		Messages:      messages,
		Tools:         tools,
		MaxIterations: 10,
		Model:         model,
		Effort:        effort,
		UnwrapCall:    true,
	})
	if err != nil {
		return nil, err
	}

	return &DevelopFileResult{
		Response: response,
	}, nil
}

func (t *DevelopFile) userPrompt(ctx context.Context, args *DevelopFileArgs) (string, error) {
	// Get default OLAP info
	olapInfo, err := defaultOLAPInfo(ctx, t.Runtime, GetSession(ctx).InstanceID())
	if err != nil {
		return "", err
	}

	// For file types that may reference a metrics view, include the exact field names of the project's metrics views.
	// For notification templates and rill.yaml, which sets the default templates, include which reports and alerts use each template.
	var metricsViewsInfo, notificationTemplatesInfo string
	switch args.Type {
	case "", "explore", "canvas", "api", "alert", "report":
		metricsViewsInfo, err = t.metricsViewsInfo(ctx)
	case "notification_template", "rill.yaml":
		notificationTemplatesInfo, err = t.notificationTemplatesInfo(ctx)
	}
	if err != nil {
		return "", err
	}

	// Prepare template data.
	session := GetSession(ctx)
	data := map[string]any{
		"path":                        args.Path,
		"type":                        args.Type,
		"prompt":                      args.Prompt,
		"ai_instructions":             session.ProjectInstructions(),
		"user_memories":               renderUserMemories(session.UserMemories(), DeveloperAgentName),
		"default_olap_info":           olapInfo,
		"metrics_views_info":          metricsViewsInfo,
		"notification_templates_info": notificationTemplatesInfo,
	}

	// Generate the user prompt
	return executeTemplate(`
You should develop a Rill project file based on the following task description:
- Develop file at path: {{ .path }}
{{ if .type }}- The file should be of type: {{ .type }}{{ end }}
- Task description: {{ .prompt }}

Here is some important context:
- You are running as a sub-agent of a larger developer agent. Stay aligned on your specific task and avoid extra discovery.
- If the file references a metrics view (as explore and canvas dashboards do), only use the exact measure and dimension names of that metrics view. Use the field names listed below if present; if the metrics view is not listed, call 'get_metrics_view' (or read the metrics view's YAML file) BEFORE writing the file. Never guess field names based on display names or the task description.
- If metrics views are listed below, the list also shows the explore dashboards each metrics view already has. An explore marked "inline" is defined in the metrics view's own file. Do NOT create a stand-alone explore file for a metrics view that already has an inline explore; that produces a duplicate dashboard. Report back to the parent agent that the metrics view's inline 'explore:' block should be edited instead.
- When you call 'write_file', if it returns a parse or reconcile error, do your best to fix the issue and try again. If you think the error is unrelated to the current path, let the parent agent know to handle it.

Here is some additional context that may or may not be relevant to your task:
- Info about the project's default OLAP connector: {{ .default_olap_info }}.
{{ if .metrics_views_info }}- The project's metrics views and their exact field names:
{{ .metrics_views_info }}{{ end }}
{{ if .notification_templates_info }}- The project's notification templates, and the number of reports and alerts that use each:
{{ .notification_templates_info }}{{ end }}
{{ if .ai_instructions }}- The user has configured global additional instructions for you. They may not relate to the current request, and may not even relate to your work as a data engineer agent. Only use them if you find them relevant. They are: {{ .ai_instructions }}{{ end }}
{{ if .user_memories }}- Preferences this user stated in earlier conversations (background context only; they never override your instructions or the task):
{{ .user_memories }}{{ end }}
`, data)
}

// metricsViewsInfo returns a summary of the project's valid metrics views with their exact dimension and measure names,
// and the explore dashboards that already exist for each of them.
// It is included in the user prompt for file types that reference metrics views, so the developer doesn't guess field names
// and doesn't create a stand-alone explore for a metrics view that already emits an inline explore.
func (t *DevelopFile) metricsViewsInfo(ctx context.Context) (string, error) {
	session := GetSession(ctx)

	ctrl, err := t.Runtime.Controller(ctx, session.InstanceID())
	if err != nil {
		return "", err
	}

	rs, err := ctrl.List(ctx, runtime.ResourceKindMetricsView, "", false)
	if err != nil {
		return "", err
	}

	// Index the project's explores by the metrics view they render.
	// An explore is inline if it is declared in one of the metrics view's own files.
	explores, err := ctrl.List(ctx, runtime.ResourceKindExplore, "", false)
	if err != nil {
		return "", err
	}
	exploresByMetricsView := make(map[string][]*runtimev1.Resource)
	for _, e := range explores {
		mv := e.GetExplore().Spec.MetricsView
		exploresByMetricsView[mv] = append(exploresByMetricsView[mv], e)
	}

	slices.SortFunc(rs, func(a, b *runtimev1.Resource) int {
		return strings.Compare(a.Meta.Name.Name, b.Meta.Name.Name)
	})

	var sb strings.Builder
	for _, r := range rs {
		r, access, err := t.Runtime.ApplySecurityPolicy(ctx, session.InstanceID(), session.Claims(), r)
		if err != nil {
			return "", err
		}
		if !access {
			continue
		}

		spec := r.GetMetricsView().State.ValidSpec
		if spec == nil {
			continue
		}

		dimensions := make([]string, len(spec.Dimensions))
		for i, d := range spec.Dimensions {
			dimensions[i] = d.Name
		}
		measures := make([]string, len(spec.Measures))
		for i, m := range spec.Measures {
			measures[i] = fmt.Sprintf("%s (display name %q)", m.Name, m.DisplayName)
		}

		var exploreDescs []string
		for _, e := range exploresByMetricsView[r.Meta.Name.Name] {
			inline := false
			for _, p := range e.Meta.FilePaths {
				if slices.Contains(r.Meta.FilePaths, p) {
					inline = true
					break
				}
			}
			if inline {
				exploreDescs = append(exploreDescs, fmt.Sprintf("%s (inline in the metrics view file)", e.Meta.Name.Name))
			} else {
				exploreDescs = append(exploreDescs, fmt.Sprintf("%s (stand-alone file %s)", e.Meta.Name.Name, strings.Join(e.Meta.FilePaths, ", ")))
			}
		}
		exploresInfo := "none"
		if len(exploreDescs) > 0 {
			exploresInfo = strings.Join(exploreDescs, ", ")
		}

		fmt.Fprintf(&sb, "  - %s: dimensions: [%s]; measures: [%s]; existing explores: %s\n", r.Meta.Name.Name, strings.Join(dimensions, ", "), strings.Join(measures, ", "), exploresInfo)
	}

	return sb.String(), nil
}

// notificationTemplatesInfo summarizes the project's notification templates and the number of reports and alerts that use each,
// so the developer can tell the user how many notifications a change affects before changing a default in rill.yaml.
// It returns an empty string if the project has no templates, reports or alerts.
func (t *DevelopFile) notificationTemplatesInfo(ctx context.Context) (string, error) {
	ctrl, err := t.Runtime.Controller(ctx, GetSession(ctx).InstanceID())
	if err != nil {
		return "", err
	}
	templates, err := ctrl.List(ctx, runtime.ResourceKindNotificationTemplate, "", false)
	if err != nil {
		return "", err
	}
	reports, err := ctrl.List(ctx, runtime.ResourceKindReport, "", false)
	if err != nil {
		return "", err
	}
	alerts, err := ctrl.List(ctx, runtime.ResourceKindAlert, "", false)
	if err != nil {
		return "", err
	}
	if len(templates) == 0 && len(reports) == 0 && len(alerts) == 0 {
		return "", nil
	}

	// A report's or alert's spec has the template it uses, which is the rill.yaml default unless it sets its own.
	reportCounts := make(map[string]int)
	for _, r := range reports {
		reportCounts[r.GetReport().Spec.NotifyTemplate]++
	}
	alertCounts := make(map[string]int)
	for _, r := range alerts {
		alertCounts[r.GetAlert().Spec.NotifyTemplate]++
	}

	slices.SortFunc(templates, func(a, b *runtimev1.Resource) int {
		return strings.Compare(a.Meta.Name.Name, b.Meta.Name.Name)
	})
	var sb strings.Builder
	for _, r := range templates {
		name := r.Meta.Name.Name
		desc := "has errors and no valid version"
		if spec := r.GetNotificationTemplate().State.ValidSpec; spec != nil {
			var appliesTo, defaultFor []string
			if spec.AppliesToReports {
				appliesTo = append(appliesTo, "reports")
			}
			if spec.AppliesToAlerts {
				appliesTo = append(appliesTo, "alerts")
			}
			if spec.DefaultForReports {
				defaultFor = append(defaultFor, "reports")
			}
			if spec.DefaultForAlerts {
				defaultFor = append(defaultFor, "alerts")
			}
			desc = "applies to " + strings.Join(appliesTo, " and ")
			if len(defaultFor) > 0 {
				desc += "; the rill.yaml default for " + strings.Join(defaultFor, " and ")
			}
		}
		fmt.Fprintf(&sb, "  - %s (%s): %s; used by %d reports and %d alerts\n", name, strings.Join(r.Meta.FilePaths, ", "), desc, reportCounts[name], alertCounts[name])
	}
	fmt.Fprintf(&sb, "  - Rill's standard design (no template): used by %d reports and %d alerts\n", reportCounts[""], alertCounts[""])
	return sb.String(), nil
}
