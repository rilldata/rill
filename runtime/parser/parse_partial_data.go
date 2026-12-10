package parser

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rilldata/rill/runtime/drivers"
	"golang.org/x/exp/maps"
	"google.golang.org/protobuf/types/known/structpb"
	"gopkg.in/yaml.v3"
)

// DataYAML is the raw YAML structure of a sub-property for defining a data resolver and properties.
// It is used across multiple resources, usually under "data:", but inlined for APIs.
type DataYAML struct {
	Connector      string         `yaml:"connector"`
	SQL            string         `yaml:"sql"`
	MetricsSQL     string         `yaml:"metrics_sql"`
	Metrics        map[string]any `yaml:"metrics"`
	API            string         `yaml:"api"`
	Args           map[string]any `yaml:"args"`
	Glob           yaml.Node      `yaml:"glob"` // Path (string) or properties (map[string]any)
	ResourceStatus map[string]any `yaml:"resource_status"`
	AI             map[string]any `yaml:"ai"`      // AI resolver properties
	Union          []*DataYAML    `yaml:"union"`   // List of resolvers whose results are unioned
	UnusedFields   map[string]any `yaml:",inline"` // Capture any unused fields for validation
}

// parseDataYAML parses a data resolver and its properties from a DataYAML.
// The contextualConnector argument is optional; if provided and the resolver supports a connector, it becomes the default connector for the resolver.
// It returns the resolver name, its properties, and refs found in the resolver props.
func (p *Parser) parseDataYAML(paths []string, raw *DataYAML, contextualConnector string) (string, *structpb.Struct, []ResourceName, error) {
	// If there are any unused fields put it in compiler warnings
	if len(raw.UnusedFields) > 0 {
		for _, path := range paths {
			p.addParseWarning(path, fmt.Sprintf("undefined fields in resolver properties: %q, will be ignored", maps.Keys(raw.UnusedFields)))
		}
	}

	// Parse the resolver and its properties
	var count int
	var resolver string
	var refs []ResourceName
	resolverProps := make(map[string]any)

	// Handle basic SQL resolver
	if raw.SQL != "" {
		count++
		resolver = "sql"
		resolverProps["sql"] = raw.SQL
		if raw.Connector != "" {
			resolverProps["connector"] = raw.Connector
			refs = append(refs, ResourceName{Kind: ResourceKindConnector, Name: raw.Connector})
		} else if contextualConnector != "" {
			resolverProps["connector"] = contextualConnector
			refs = append(refs, ResourceName{Kind: ResourceKindConnector, Name: contextualConnector})
		}
	}

	// Handle metrics SQL resolver
	if raw.MetricsSQL != "" {
		count++
		resolver = "metrics_sql"
		resolverProps["sql"] = raw.MetricsSQL
	}

	if len(raw.Metrics) > 0 {
		count++
		resolver = "metrics"
		resolverProps = raw.Metrics
		// get metrics view to add refs
		mvName, ok := raw.Metrics["metrics_view"].(string)
		if !ok {
			return "", nil, nil, fmt.Errorf("metrics resolver requires a metrics_view to be specified")
		}
		refs = append(refs, ResourceName{Kind: ResourceKindMetricsView, Name: mvName})
	}

	// Handle API resolver
	if raw.API != "" {
		count++
		resolver = "api"
		resolverProps["api"] = raw.API
		refs = append(refs, ResourceName{Kind: ResourceKindAPI, Name: raw.API})
		if raw.Args != nil {
			resolverProps["args"] = raw.Args
		}
	}

	// Handle glob resolver
	if !raw.Glob.IsZero() {
		var props map[string]any
		switch raw.Glob.Kind {
		case yaml.ScalarNode:
			props = map[string]any{"path": raw.Glob.Value}
		default:
			props = make(map[string]any)
			err := raw.Glob.Decode(props)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to parse glob properties: %w", err)
			}
		}

		count++
		resolver = "glob"
		resolverProps = props
	}

	// Handle resource_status resolver
	if raw.ResourceStatus != nil {
		count++
		resolver = "resource_status"
		resolverProps = raw.ResourceStatus
	}

	// Handle AI resolver
	if raw.AI != nil {
		count++
		resolver = "ai"
		resolverProps = raw.AI
		// The agent can access any metrics view, so the explore is the only dependency known up front.
		// Adding it as a ref makes reports wait for it to reconcile and lets watermark: inherit resolve time ranges against its data.
		if explore, ok := raw.AI["explore"].(string); ok && explore != "" {
			refs = append(refs, ResourceName{Kind: ResourceKindExplore, Name: explore})
		}
	}

	// Handle union resolver
	if len(raw.Union) > 0 {
		count++
		resolver = "union"
		var entries []any
		for _, entry := range raw.Union {
			name, entryProps, entryRefs, err := p.parseDataYAML(paths, entry, contextualConnector)
			if err != nil {
				return "", nil, nil, fmt.Errorf("failed to parse union entry: %w", err)
			}
			refs = append(refs, entryRefs...)
			entries = append(entries, map[string]any{
				"name":       name,
				"properties": entryProps.AsMap(),
			})
		}
		resolverProps = map[string]any{"resolvers": entries}
	}

	// Validate there was exactly one resolver
	if count == 0 {
		return "", nil, nil, fmt.Errorf(`the API definition does not specify a resolver (for example, "sql:", "metrics_sql:", ...)`)
	}
	if count > 1 {
		return "", nil, nil, fmt.Errorf(`the API definition specifies more than one resolver`)
	}

	// Convert resolver properties to structpb.Struct
	resolverPropsPB, err := structpb.NewStruct(resolverProps)
	if err != nil {
		return "", nil, nil, fmt.Errorf("encountered invalid property type: %w", err)
	}

	return resolver, resolverPropsPB, refs, nil
}

// checkAdminManagedResolver checks the resolver of an alert or report stored by the admin service, which creates them from the dialogs, the API or the AI.
// The admin service presents those files under drivers.VirtualFilesDir, so the check keys on the file paths rather than on annotations,
// which project code can also set (for example, admin_owner_user_id selects who a committed report runs as).
// Their authors may not have access to the project's code or to all of its data,
// so they can only use a metrics query (the "legacy_metrics" resolver) or the "ai" resolver, which read data through metrics views and their security policies.
// Reports can also have no resolver, when they render a dashboard.
// Alerts on resource errors use the "resource_status" resolver, which reads no data; the admin service only lets project admins create them.
// The admin service checks this too; checking it here keeps a bug there, or a file it stored before it checked, from running other resolvers.
// Alerts and reports declared in the project's code can use any resolver.
func checkAdminManagedResolver(paths []string, resolver string) error {
	managed := slices.ContainsFunc(paths, func(p string) bool {
		return strings.HasPrefix(p, "/"+drivers.VirtualFilesDir+"/")
	})
	if !managed {
		return nil
	}
	switch resolver {
	case "", "legacy_metrics", "ai", "resource_status":
		return nil
	default:
		return fmt.Errorf(`alerts and reports created in Rill Cloud can only use "query" or the "ai" resolver, not %q`, resolver)
	}
}
