package runtime

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/iancoleman/strcase"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"golang.org/x/exp/maps"
)

// CloudEditingDisabledAnnotation is an admin-managed project annotation that
// disables the cloud editing UI regardless of the cloud_editing feature flag.
const CloudEditingDisabledAnnotation = "cloud_editing_disabled"

// FeatureFlags finds and resolves the feature flags for the given instance ID and claims.
// It's designed for use in the backend. Use runtime.ResolveFeatureFlags for resolving flags that will be exposed to the UI.
func (r *Runtime) FeatureFlags(ctx context.Context, instanceID string, claims *SecurityClaims) (map[string]bool, error) {
	inst, err := r.Instance(ctx, instanceID)
	if err != nil {
		return nil, err
	}

	featureFlags, err := ResolveFeatureFlags(inst, claims.UserAttributes, false)
	if err != nil {
		return nil, err
	}
	return featureFlags, nil
}

// defaultFeatureFlags contains the default feature flag rules.
var defaultFeatureFlags = map[string]string{
	// Controls whether the export functionality is visible
	"exports": "true",
	// Controls visibility of the source data viewer table in Rill Cloud for metrics views
	"cloud_data_viewer": "false",
	// Controls visibility of the global dimension search feature
	"dimension_search": "false",
	// TODO: more info
	"two_tiered_navigation": "false",
	// Controls visibility of the RillTime syntax range picker
	"rill_time": "true",
	// Controls whether public URLs can be created for the project's dashboards.
	// When false, the Share option is hidden and the admin service refuses new public URLs; existing ones keep working.
	"public_url": "true",
	// TODO: more info
	"export_header": "false",
	// Controls visibility of alert creation functionality
	"alerts": "{{ not .user.embed }}",
	// Controls visibility of report creation functionality
	"reports": "{{ not .user.embed }}",
	// Controls visibility of project-level chat functionality
	"chat": "true",
	// Controls visibility of dashboard-level chat functionality
	"dashboard_chat": "{{ not .user.embed }}",
	// Controls visibility of local rill developer chat functionality
	"developer_chat": "true",
	// Controls whether charts are rendered in AI chats
	"chat_charts": "true",
	// Controls whether external MCP clients (such as Claude or ChatGPT) get charts; it only applies where chat_charts is on
	"mcp_charts": "true",
	// Controls whether the AI chat learns and uses per-user memories (preferences and clarifications remembered across conversations)
	"chat_memory": "true",
	// Controls whether people can choose the model and effort in AI chat, when the project's AI connector offers a choice
	"chat_model_picker": "{{ not .user.embed }}",
	// Controls whether to show/hide deploy related actions.
	"deploy": "true",
	// Controls if the developer agent tool is available.
	"developer_agent": "true",
	// Controls if the dashboard state is persisted when navigating to a different dashboard.
	"sticky_dashboard_state": "false",
	// Controls if the dashboard state is persisted when user revisits the same dashboard.
	"disable_persistent_dashboard_state": "false",
	// Controls visibility of the cloud editing feature (Edit button and edit routes)
	"cloud_editing": "false",
	// Controls visibility of viewer controls on canvas dashboards (the control bars and the editor's options for them);
	// with the flag off, controls in the YAML still parse and their defaults apply
	"canvas_controls": "false",
	// Controls visibility of the custom chart option in canvas dashboards
	"custom_charts": "false",
	// Controls visibility of standalone custom viz components (creation, canvas references, extraction, examples gallery)
	"custom_components": "false",
	// Controls visibility of the personal canvas feature (per-user owner-only canvases stored as virtual files)
	"personal_canvases": "false",
	// Controls whether embed users (embeds with an external user ID) can create personal bookmarks
	"embedded_bookmarks": "false",
	// Controls whether canvas dashboards can be exported as Excel workbooks; the runtime's export route checks it too
	"canvas_excel_export": "false",
}

// ResolveFeatureFlags resolves feature flags for the given instance and the provided user attributes.
// Set the camelCase flag to true when the flags will be returned to the UI since it currently expects the keys in that format.
// NOTE: Currently, feature flags are mainly honored in the UI. They are only enforced on the backend in a few places.
func ResolveFeatureFlags(inst *drivers.Instance, userAttributes map[string]any, camelCase bool) (map[string]bool, error) {
	if userAttributes == nil {
		userAttributes = make(map[string]any)
	}

	templateData := parser.TemplateData{
		Environment: inst.Environment,
		User:        userAttributes,
		Variables:   inst.ResolveVariables(false),
		Dialect:     parser.ExpressionDialect,
	}

	mergedFeatureFlags := maps.Clone(defaultFeatureFlags)
	maps.Copy(mergedFeatureFlags, inst.FeatureFlags)

	featureFlags := make(map[string]bool)
	for k, v := range mergedFeatureFlags {
		var bv bool
		switch v {
		case "true": // Just an optimization
			bv = true
		case "false": // Just an optimization
			bv = false
		default:
			rv, err := parser.ResolveTemplate(v, templateData, false)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve feature flag %q with template %q: %w", k, v, err)
			}
			rv = strings.TrimSpace(rv)

			if rv != "" && rv != "<no value>" {
				bv, err = parser.EvaluateBoolExpression(rv)
				if err != nil {
					return nil, fmt.Errorf("failed to evaluate feature flag %q with template %q: %w", k, v, err)
				}
			}
		}

		if camelCase {
			k = strcase.ToLowerCamel(k)
		}
		featureFlags[k] = bv
	}

	// Admin-managed disables take precedence over project-configured feature
	// flags. This is intentionally a UI-only control; backend permissions for
	// editable deployments are enforced independently.
	cloudEditingKey := "cloud_editing"
	if camelCase {
		cloudEditingKey = "cloudEditing"
	}
	if disabled, _ := strconv.ParseBool(inst.Annotations[CloudEditingDisabledAnnotation]); disabled {
		featureFlags[cloudEditingKey] = false
	}

	// hide_public_url is the earlier, inverted form of public_url, so a project that sets it keeps public URLs off.
	hidePublicURLKey := "hide_public_url"
	publicURLKey := "public_url"
	if camelCase {
		hidePublicURLKey = "hidePublicUrl"
		publicURLKey = "publicUrl"
	}
	if featureFlags[hidePublicURLKey] {
		featureFlags[publicURLKey] = false
	}

	// Apply feature flag dependencies:
	// If chat is disabled, dashboard_chat and chat_memory should also be disabled
	chatKey := "chat"
	dashboardChatKey := "dashboard_chat"
	chatMemoryKey := "chat_memory"
	if camelCase {
		dashboardChatKey = "dashboardChat"
		chatMemoryKey = "chatMemory"
	}
	if !featureFlags[chatKey] {
		featureFlags[dashboardChatKey] = false
		featureFlags[chatMemoryKey] = false
	}

	return featureFlags, nil
}
