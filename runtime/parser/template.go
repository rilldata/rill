package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/Masterminds/sprig/v3"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/duckdbsql"
	"golang.org/x/exp/maps"
	"gopkg.in/yaml.v3"
)

// Template parsing serves a dual purpose of:
//
// a) extracting metadata at parse time (such as {{ config ...}} and {{ ref ... }})
// b) populating values at resolve time (such as {{ .env ... }} and {{ ref ... }})
//
// The resolve time of a template varies. For models, the resolve time is when they are created in the database.
// But for metrics expressions, the resolve time is when the metrics are queried.
//
// Note that no template resolution happens at parse time. This means templating can't be used to alter the structure of YAML files.
// Instead, templating can be used to alter values in certain YAML properties at resolve time.
// This is similar to the templating behavior you would see in Github Actions, but not in Helm.
//
// The supported template functions are (if not supported at parse time or resolve time, they are no-ops resolving to empty strings):
//
//     configure `YAML`: set config from YAML blob (parse time)
//     configure `key` `value`: set config key (parse time)
//     dependency [`kind`] `name`: register a dependency (parse time)
//     ref [`kind`] `name`: register a dependency at parse-time, resolve it to a name at resolve time (parse time and resolve time)
//     lookup [`kind`] `name`: lookup another resource (resolve time)
//     env `name`: access a project "environment" variable (parse and resolve time)
//     .env.name: access a project "environment" variable (resolve time)
//     .user.attribute: access an attribute from auth claims (resolve time)
//     .args.name: access an argument of the request, such as a custom API's, which SQL can only print as is if it is a number (resolve time, see template_sql_args.go)
//     .meta: access the current resource's metadata (resolve time)
//     .spec: access the current resource's spec (resolve time)
//     .state: access the current resource's state (resolve time)
//     as_sql_list: convert an array to SQL IN clause format with proper escaping (resolve time)
//     as_sql_string: convert a value to a SQL string literal with proper escaping (resolve time)
//     as_sql_identifier: convert a name to a quoted SQL identifier with proper escaping (resolve time)
//     (All functions from Sprig except those for the OS, network and key generation. See http://masterminds.github.io/sprig/ for details.)
//
// The work and memory of evaluating a template are limited, see template_limits.go.
//

// TemplateData contains data for resolving a template.
type TemplateData struct {
	Environment string
	// User are the attributes of the user, which the template accesses as .user.
	// Some come from the user, such as their name, or from the app that embeds a dashboard,
	// so when Dialect is set, the values that the template prints from them are checked like the args (see template_sql_args.go).
	User map[string]any
	// Args are the arguments of a request, such as a call to a custom API, which the template accesses as .args.
	// They come from the request's caller, so when Dialect is set, the values that the template prints from them are checked (see template_sql_args.go).
	Args map[string]any
	// UncheckedArgs turns off the checks of the values that the template prints from the args and the user attributes, which lets them inject SQL.
	// It is only for projects that an admin allows it for while they move their templates to the as_sql_* functions.
	UncheckedArgs bool
	// TextOutput is whether the template renders text that isn't SQL, such as markdown, so the values that it prints aren't checked.
	// Its Dialect is that of the SQL that it renders with the as_sql_* functions, such as for a function that runs a query.
	TextOutput bool
	Variables  map[string]string
	State      map[string]any
	ExtraProps map[string]any
	// ExtraFuncs are functions to add to the template, such as functions that run queries.
	// The time that the template waits for them doesn't count toward its time limit (see template_limits.go): the context bounds their queries.
	// A function that resolves another template, as the text resolver's metrics_sql does through the metrics_sql resolver,
	// must resolve it with ResolveTemplateContext and a context that carries this template's budget (see WithTemplateBudget),
	// so that the nested template counts toward this template's limits.
	ExtraFuncs map[string]any
	Self       TemplateResource
	Resolve    func(ref ResourceName) (string, error)
	Lookup     func(name ResourceName) (TemplateResource, error)
	// Dialect is the dialect of the SQL that the template renders. The as_sql_* functions escape values for it.
	// If it is nil, the template doesn't render SQL, and as_sql_string and as_sql_identifier fail: quoting a value for the wrong dialect is unsafe.
	// For backwards compatibility, as_sql_list then escapes values for ExpressionDialect instead.
	// A template that renders an expression for EvaluateBoolExpression uses ExpressionDialect.
	Dialect drivers.Dialect
}

// ExpressionDialect is the dialect of the expressions that EvaluateBoolExpression evaluates, which DuckDB parses.
// A template that renders such an expression, such as a security policy's access condition, uses it as its TemplateData.Dialect.
// The parser also uses it where only the shape of the SQL matters, such as when it analyzes or validates a template.
var ExpressionDialect drivers.Dialect = func() drivers.Dialect {
	d := drivers.NewBaseDialect(drivers.DialectNameDuckDB, drivers.DoubleQuotesEscapeIdentifier, drivers.DoubleQuotesEscapeIdentifier)
	return &d
}()

// TemplateResource contains data for a resource for injection into a template.
type TemplateResource struct {
	Meta  *runtimev1.ResourceMeta
	Spec  any
	State any
}

// TemplateMetadata contains metadata extracted from a template.
type TemplateMetadata struct {
	Refs                     []ResourceName
	Config                   map[string]any
	Variables                []string
	UsesTemplating           bool
	ResolvedWithPlaceholders string
}

// AnalyzeTemplate parses a template and extracts metadata.
func AnalyzeTemplate(tmpl string) (*TemplateMetadata, error) {
	// Accumulate metadata
	config := make(map[string]any)
	refs := map[ResourceName]bool{}

	// Build func map
	funcMap := newFuncMap("", nil, ExpressionDialect)
	funcMap["configure"] = func(parts ...any) (string, error) {
		if len(parts) == 1 {
			// Configure from YAML
			yamlStr, ok := parts[0].(string)
			if !ok {
				return "", fmt.Errorf(`"configure" input must be a string`)
			}
			// Parse YAML into config
			err := yaml.Unmarshal([]byte(yamlStr), &config)
			if err != nil {
				return "", fmt.Errorf(`"configure" failed to parse YAML: %w`, err)
			}
			return "", nil
		} else if len(parts) == 2 {
			// Configure from key-value pair
			key, ok := parts[0].(string)
			if !ok {
				return "", fmt.Errorf(`"configure" key must be a string`)
			}
			config[key] = parts[1]
			return "", nil
		}
		return "", fmt.Errorf(`"configure" takes one or two arguments`)
	}
	funcMap["dependency"] = func(parts ...string) (string, error) {
		name, err := resourceNameFromArgs(parts...)
		if err != nil {
			return "", fmt.Errorf(`invalid "dependency" args: %w`, err)
		}
		refs[name] = true
		return "", nil
	}
	funcMap["ref"] = func(parts ...string) (string, error) {
		name, err := resourceNameFromArgs(parts...)
		if err != nil {
			return "", fmt.Errorf(`invalid "ref" args: %w`, err)
		}
		refs[name] = true
		return "<no value>", nil
	}
	funcMap["lookup"] = func(parts ...string) (map[string]any, error) {
		name, err := resourceNameFromArgs(parts...)
		if err != nil {
			return nil, fmt.Errorf(`invalid "lookup" args: %w`, err)
		}
		refs[name] = true
		return map[string]any{}, nil
	}
	funcMap["env"] = func(name string) (string, error) {
		if name == "" {
			return "", fmt.Errorf(`"env" requires a variable name argument`)
		}
		// At parse time, just return a placeholder
		return "", nil
	}
	funcMap["as_sql_identifier"] = func(name any) (string, error) {
		// The name usually comes from data that isn't available at parse time, so just return a placeholder
		return "<no value>", nil
	}

	// Parse template
	t, err := template.New("").Funcs(funcMap).Option("missingkey=default").Parse(tmpl)
	if err != nil {
		return nil, err
	}

	// Build template data
	dataMap := map[string]interface{}{
		"environment": "",
		"user":        map[string]any{},
		"env":         map[string]any{},
		"vars":        map[string]any{}, // Deprecated in favor of "env"
		"state":       map[string]any{},
		"self": map[string]any{
			"meta":  map[string]any{},
			"spec":  map[string]any{},
			"state": map[string]any{},
		},
	}

	// Check if there is any templating, and extract the variables.
	// This must happen before the template is limited, since that adds nodes to it.
	noTemplating := len(t.Root.Nodes) == 0 || len(t.Root.Nodes) == 1 && t.Root.Nodes[0].Type() == parse.NodeText
	variables := extractVariablesFromTemplate(t.Tree)

	// Resolve template
	limits, err := limitTemplate(t, funcMap, nil, newTemplateBudget())
	if err != nil {
		return nil, err
	}
	res := new(bytes.Buffer)
	if err := limits.execute(context.Background(), t, res, dataMap); err != nil {
		return nil, err
	}

	// Done
	return &TemplateMetadata{
		Refs:                     maps.Keys(refs),
		Config:                   config,
		Variables:                variables,
		UsesTemplating:           !noTemplating,
		ResolvedWithPlaceholders: res.String(),
	}, nil
}

// AnalyzeTemplateRecursively analyzes strings nested in the provided value for template tags that reference variables.
// Variables are added as keys to the provided map, with empty strings as values.
// The values are empty strings instead of booleans as an optimization to enable re-using the map in upstream code.
func AnalyzeTemplateRecursively(val any, res map[string]string) error {
	switch val := val.(type) {
	case string:
		meta, err := AnalyzeTemplate(val)
		if err != nil {
			return err
		}
		for _, k := range meta.Variables {
			res[k] = ""
		}
	case map[string]any:
		for _, v := range val {
			err := AnalyzeTemplateRecursively(v, res)
			if err != nil {
				return err
			}
		}
	case []any:
		for _, v := range val {
			err := AnalyzeTemplateRecursively(v, res)
			if err != nil {
				return err
			}
		}
	default:
		// Nothing to do
	}
	return nil
}

// TemplateReferencesVariables reports whether the value contains templates that may read project variables.
// It checks strings, and recursively the values of maps and slices, matching the shapes accepted by ResolveTemplateRecursively.
// A template references variables if it accesses .env or .vars (also through $ or the root data object) or calls the env function,
// including in a nested template inside a string literal, such as the SQL passed to the metrics_sql template function.
// Templates that fail to parse are reported as not referencing variables, since the parse error surfaces when they are resolved.
func TemplateReferencesVariables(val any) bool {
	switch val := val.(type) {
	case string:
		// Parse without checking function names, since callers of ResolveTemplate may add their own template functions.
		treeSet := make(map[string]*parse.Tree)
		t := parse.New("")
		t.Mode = parse.SkipFuncCheck
		if _, err := t.Parse(val, "", "", treeSet); err != nil {
			return false
		}
		for _, tree := range treeSet {
			if nodeReferencesVariables(tree.Root, true) {
				return true
			}
		}
	case map[string]any:
		for _, v := range val {
			if TemplateReferencesVariables(v) {
				return true
			}
		}
	case []any:
		for _, v := range val {
			if TemplateReferencesVariables(v) {
				return true
			}
		}
	}
	return false
}

// nodeReferencesVariables reports whether a template parse tree node reads project variables.
// dotIsRoot is true when "." refers to the root template data, which holds the variables; "range" and "with" rebind it in their bodies,
// where ".env" is a field of the rebound value rather than the project variables.
func nodeReferencesVariables(node parse.Node, dotIsRoot bool) bool {
	switch n := node.(type) {
	case *parse.FieldNode:
		return dotIsRoot && (n.Ident[0] == "env" || n.Ident[0] == "vars")
	case *parse.VariableNode:
		// "$" is the root template data, so "$" and "$.env" both expose the variables.
		return n.Ident[0] == "$" && (len(n.Ident) == 1 || n.Ident[1] == "env" || n.Ident[1] == "vars")
	case *parse.DotNode:
		return dotIsRoot
	case *parse.IdentifierNode:
		return n.Ident == "env"
	case *parse.StringNode:
		// A string literal may hold a nested template that a template function resolves later, e.g. the SQL of metrics_sql.
		return TemplateReferencesVariables(n.Text)
	case *parse.ChainNode:
		return nodeReferencesVariables(n.Node, dotIsRoot)
	case *parse.ListNode:
		for _, ln := range n.Nodes {
			if nodeReferencesVariables(ln, dotIsRoot) {
				return true
			}
		}
	case *parse.ActionNode:
		return nodeReferencesVariables(n.Pipe, dotIsRoot)
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			if nodeReferencesVariables(cmd, dotIsRoot) {
				return true
			}
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			if nodeReferencesVariables(arg, dotIsRoot) {
				return true
			}
		}
	case *parse.IfNode:
		return branchReferencesVariables(&n.BranchNode, dotIsRoot, dotIsRoot)
	case *parse.RangeNode:
		return branchReferencesVariables(&n.BranchNode, dotIsRoot, false)
	case *parse.WithNode:
		return branchReferencesVariables(&n.BranchNode, dotIsRoot, false)
	case *parse.TemplateNode:
		return n.Pipe != nil && nodeReferencesVariables(n.Pipe, dotIsRoot)
	}
	return false
}

// branchReferencesVariables reports whether an if, range or with node reads project variables.
// bodyDotIsRoot says whether "." still refers to the root template data inside the body; the else body always keeps the outer ".".
func branchReferencesVariables(n *parse.BranchNode, dotIsRoot, bodyDotIsRoot bool) bool {
	if nodeReferencesVariables(n.Pipe, dotIsRoot) {
		return true
	}
	if n.List != nil && nodeReferencesVariables(n.List, bodyDotIsRoot) {
		return true
	}
	return n.ElseList != nil && nodeReferencesVariables(n.ElseList, dotIsRoot)
}

// ResolveTemplate resolves a template to a string using the given data.
func ResolveTemplate(tmpl string, data TemplateData, errOnMissingTemplKeys bool) (string, error) {
	return ResolveTemplateContext(context.Background(), tmpl, data, errOnMissingTemplKeys)
}

// ResolveTemplateContext is like ResolveTemplate, but the evaluation stops with ctx's error when ctx is done,
// and it spends from the template budget that ctx carries, if any (see WithTemplateBudget).
func ResolveTemplateContext(ctx context.Context, tmpl string, data TemplateData, errOnMissingTemplKeys bool) (string, error) {
	// Base func map
	funcMap := newFuncMap(data.Environment, data.State, data.Dialect)

	// Add no-ops
	funcMap["configure"] = func(parts ...string) error { return nil }
	funcMap["dependency"] = func(parts ...string) error { return nil }

	// Add extra funcs
	for k, v := range data.ExtraFuncs {
		funcMap[k] = v
	}

	// Add func to resolve a "ref"
	funcMap["ref"] = func(parts ...string) (string, error) {
		// Parse the resource name
		name, err := resourceNameFromArgs(parts...)
		if err != nil {
			return "", fmt.Errorf(`invalid "ref" input: %w`, err)
		}

		// Resolve the ref
		ref, err := data.Resolve(name)
		if err != nil {
			return "", fmt.Errorf(`function "ref" failed: %w`, err)
		}

		// Return formatted as a map
		return ref, nil
	}

	// Add func to lookup another resource
	funcMap["lookup"] = func(parts ...string) (map[string]any, error) {
		// Support is optional
		if data.Lookup == nil {
			return nil, fmt.Errorf(`function "lookup" is not supported in this context`)
		}

		// Parse the resource name
		name, err := resourceNameFromArgs(parts...)
		if err != nil {
			return nil, fmt.Errorf(`invalid "lookup" input: %w`, err)
		}

		// Lookup the resource
		resource, err := data.Lookup(name)
		if err != nil {
			return nil, fmt.Errorf(`function "lookup" failed: %w`, err)
		}

		// Return formatted as a map
		return map[string]any{
			"meta":  resource.Meta,
			"spec":  resource.Spec,
			"state": resource.State,
		}, nil
	}

	// Add func to access environment variables (case-insensitive)
	funcMap["env"] = func(name string) (string, error) {
		if name == "" {
			return "", fmt.Errorf(`"env" requires a variable name argument`)
		}
		// Try exact match first
		if value, ok := data.Variables[name]; ok {
			return value, nil
		}
		// Try case-insensitive match
		for key, value := range data.Variables {
			if strings.EqualFold(key, name) {
				return value, nil
			}
		}
		return "", fmt.Errorf(`environment variable %q not found (check that it's defined in your .env file)`, name)
	}

	// Parse template (error on missing keys)
	// TODO: missingkey=error may be problematic for claims.
	var opt string
	if errOnMissingTemplKeys {
		opt = "missingkey=error"
	} else {
		opt = "missingkey=default"
	}
	t, err := template.New("").Funcs(funcMap).Option(opt).Parse(tmpl)
	if err != nil {
		return "", err
	}

	// Check the values that the template prints from the args and the user attributes.
	// This must happen before the template is limited, which rewrites the actions that print values.
	budget := templateBudgetFromContext(ctx)
	var args *sqlArgs
	checkArgs := data.Args != nil
	checkUser := len(data.User) > 0
	if (checkArgs || checkUser) && data.Dialect != nil && !data.UncheckedArgs && !data.TextOutput {
		args, err = newSQLArgs(t, budget, checkArgs, checkUser)
		if err != nil {
			return "", err
		}
	}

	// Split variables that contain dots into nested maps.
	var vars map[string]any
	if len(data.Variables) > 0 {
		vars = map[string]any{}
	}
	for k, v := range data.Variables {
		// Note: We always add the full variable name (including dots) at the top level.
		vars[k] = v

		// Split variable into parts
		parts := strings.Split(k, ".")
		if len(parts) <= 1 {
			continue
		}

		// Build nested maps
		curr := vars
		for i, part := range parts {
			// We reached the leaf, set the value
			if i == len(parts)-1 {
				curr[part] = v
				break
			}

			// Add or find nested map
			v, ok := curr[part]
			if !ok {
				v = map[string]any{}
				curr[part] = v
			}
			curr, ok = v.(map[string]any)
			if !ok {
				// Edge case where a variable name collides with a part name.
				// We skip adding the nested map, and instead the keep the full variable.
				break
			}
		}
	}

	// Build template data
	var self map[string]any
	if data.Self.Meta != nil {
		self = map[string]any{
			"kind":  data.Self.Meta.Name.Kind,
			"name":  data.Self.Meta.Name.Name,
			"spec":  data.Self.Spec,
			"state": data.Self.State,
		}
	}
	// The user attributes and args are copied because Sprig functions such as set, unset and merge modify maps in place.
	// The caller's attributes are usually the security claims that later security checks evaluate,
	// and a resolver may read its args again after the template, such as the metrics_sql resolver's priority.
	dataMap := map[string]interface{}{
		"environment": data.Environment,
		"user":        copyTemplateValue(data.User),
		"env":         vars,
		"vars":        vars, // Deprecated in favor of "env"
		"state":       data.State,
		"self":        self,
	}
	if data.Args != nil {
		dataMap["args"] = copyTemplateValue(data.Args)
	}

	// Add extra props
	for k, v := range data.ExtraProps {
		dataMap[k] = v
	}

	// Resolve template
	limits, err := limitTemplate(t, funcMap, data.ExtraFuncs, budget)
	if err != nil {
		return "", err
	}
	res := new(bytes.Buffer)
	if args != nil {
		args.limits, args.out = limits, res
	}
	if err := limits.execute(ctx, t, res, dataMap); err != nil {
		var argErr *sqlArgError
		if errors.As(err, &argErr) {
			return "", argErr
		}
		return "", err
	}
	return res.String(), nil
}

// ResolveTemplateRecursively recursively traverses the provided value and applies ResolveTemplate to any string it encounters.
// It may overwrite the provided value in-place.
func ResolveTemplateRecursively(val any, data TemplateData, errOnMissingTemplKeys bool) (any, error) {
	switch val := val.(type) {
	case string:
		return ResolveTemplate(val, data, errOnMissingTemplKeys)
	case map[string]any:
		for k, v := range val {
			v, err := ResolveTemplateRecursively(v, data, errOnMissingTemplKeys)
			if err != nil {
				return nil, err
			}
			val[k] = v
		}
		return val, nil
	case []any:
		for i, v := range val {
			v, err := ResolveTemplateRecursively(v, data, errOnMissingTemplKeys)
			if err != nil {
				return nil, err
			}
			val[i] = v
		}
		return val, nil
	default:
		return val, nil
	}
}

// copyTemplateValue returns a deep copy of the maps and slices in a value that is exposed to a template.
// It covers the types that template functions can modify in place:
// maps with string keys (set, unset, merge) and string slices (sortAlpha).
// Nil maps and slices are returned as is, since templates treat a nil interface differently from a typed nil.
func copyTemplateValue(val any) any {
	switch v := val.(type) {
	case map[string]any:
		if v != nil {
			res := make(map[string]any, len(v))
			for k, x := range v {
				res[k] = copyTemplateValue(x)
			}
			return res
		}
	case []any:
		if v != nil {
			res := make([]any, len(v))
			for i, x := range v {
				res[i] = copyTemplateValue(x)
			}
			return res
		}
	case []string:
		return slices.Clone(v)
	}
	return val
}

// asSQLList converts a slice or array to a SQL IN clause format with proper escaping.
func asSQLList(dialect drivers.Dialect, input interface{}) (string, error) {
	if input == nil {
		return "()", nil
	}

	var values []string

	switch v := input.(type) {
	case []interface{}, []string, []int, []float64, []bool:
		rv := reflect.ValueOf(v)
		for i := 0; i < rv.Len(); i++ {
			escaped := escapeSQLValue(dialect, rv.Index(i).Interface())
			values = append(values, escaped)
		}
	default:
		escaped := escapeSQLValue(dialect, input)
		values = append(values, escaped)
	}

	if len(values) == 0 {
		return "()", nil
	}

	return "(" + strings.Join(values, ", ") + ")", nil
}

// escapeSQLValue escapes a single value for safe inclusion in SQL.
func escapeSQLValue(dialect drivers.Dialect, value interface{}) string {
	if value == nil {
		return "NULL"
	}

	switch v := value.(type) {
	case string:
		return dialect.EscapeStringValue(v)
	case int, int8, int16, int32, int64:
		return fmt.Sprintf("%d", v)
	case uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%d", v)
	case float32, float64:
		return fmt.Sprintf("%g", v)
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return dialect.EscapeStringValue(fmt.Sprintf("%v", v))
	}
}

// newFuncMap creates a base func map for templates.
// The dialect is the SQL dialect that the as_sql_* functions escape values for, see TemplateData.Dialect.
func newFuncMap(environment string, state map[string]any, dialect drivers.Dialect) template.FuncMap {
	// Add Sprig template functions (removing functions that leak host info)
	// Derived from Helm: https://github.com/helm/helm/blob/main/pkg/engine/funcs.go
	funcMap := sprig.TxtFuncMap()
	delete(funcMap, "env")
	delete(funcMap, "expandenv")

	// Remove the functions that the template limits can't account for (see template_limits.go):
	// those that make a network request, and those that generate keys or derive password hashes,
	// which take up to seconds of CPU time per call whatever their arguments are.
	for _, name := range []string{
		"getHostByName",
		"bcrypt", "htpasswd", "derivePassword",
		"genPrivateKey", "buildCustomCert",
		"genCA", "genCAWithKey",
		"genSelfSignedCert", "genSelfSignedCertWithKey",
		"genSignedCert", "genSignedCertWithKey",
	} {
		delete(funcMap, name)
	}

	// Add helpers for checking for common environments
	funcMap["dev"] = func() bool { return environment == "dev" }
	funcMap["prod"] = func() bool { return environment == "prod" }

	// Add helper for checking .state.incremental
	funcMap["incremental"] = func() bool { return state != nil && state["incremental"] == true }

	// Add helpers for rendering values that the template doesn't control into SQL
	sqlFunc := func(name string, fn func(drivers.Dialect, any) (string, error)) func(any) (string, error) {
		return func(input any) (string, error) {
			if dialect == nil {
				return "", fmt.Errorf("%s can only be used in SQL whose dialect is known, such as the SQL of a model, an API or a row filter", name)
			}
			return fn(dialect, input)
		}
	}
	// as_sql_list predates TemplateData.Dialect, and existing templates use it where no dialect is set, such as in a canvas component.
	// It keeps escaping values as it did there.
	funcMap["as_sql_list"] = func(input any) (string, error) {
		if dialect == nil {
			return asSQLList(ExpressionDialect, input)
		}
		return asSQLList(dialect, input)
	}
	funcMap["as_sql_string"] = sqlFunc("as_sql_string", asSQLString)
	funcMap["as_sql_identifier"] = sqlFunc("as_sql_identifier", asSQLIdentifier)

	return funcMap
}

// resourceNameFromArgs builds a ResourceName from a list of args to a template function (currently "lookup" and "ref").
// It supports two forms: `fn "name"` or `fn "kind" "name"`
// In the first case, the Kind will be empty and upstream logic is expected to disambiguate.
func resourceNameFromArgs(parts ...string) (ResourceName, error) {
	if len(parts) == 1 {
		return ResourceName{Name: parts[0]}, nil
	}

	if len(parts) != 2 {
		return ResourceName{}, fmt.Errorf("expected one or two args, but got %d", len(parts))
	}

	kind, err := ParseResourceKind(parts[0])
	if err != nil {
		return ResourceName{}, err
	}

	// Backwards compatibility: sources are now emitted as models
	if kind == ResourceKindSource {
		kind = ResourceKindModel
	}

	return ResourceName{
		Kind: kind,
		Name: parts[1],
	}, nil
}

func EvaluateBoolExpression(expr string) (bool, error) {
	if strings.TrimSpace(expr) == "" {
		return false, fmt.Errorf("cannot evaluate empty expression")
	}
	result, err := duckdbsql.EvaluateBool(expr)
	if err != nil {
		return false, fmt.Errorf("failed to evaluate expression: %w", err)
	}
	return result, nil
}

// EvaluateNullBoolExpression is like EvaluateBoolExpression, but returns nil for an expression that evaluates to NULL.
// A condition can evaluate to NULL when as_sql_string renders a user attribute that the user doesn't have.
func EvaluateNullBoolExpression(expr string) (*bool, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, fmt.Errorf("cannot evaluate empty expression")
	}
	result, err := duckdbsql.EvaluateNullBool(expr)
	if err != nil {
		return nil, fmt.Errorf("failed to evaluate expression: %w", err)
	}
	if !result.Valid {
		return nil, nil
	}
	return &result.Bool, nil
}

// validateBoolExpression checks at parse time that expr, rendered with validationTemplateData, is a boolean expression.
// Unlike EvaluateBoolExpression, it accepts NULL, which as_sql_string renders for a user attribute that validationTemplateData doesn't have.
func validateBoolExpression(expr string) error {
	if strings.TrimSpace(expr) == "" {
		return fmt.Errorf("cannot evaluate empty expression")
	}
	if err := duckdbsql.ValidateBool(expr); err != nil {
		return fmt.Errorf("failed to evaluate expression: %w", err)
	}
	return nil
}

func extractVariablesFromTemplate(tree *parse.Tree) []string {
	variablesMap := make(map[string]bool)
	walkNodes(tree.Root, func(n parse.Node) {
		if vn, ok := n.(*parse.FieldNode); ok {
			v := joinIdentifiers(vn.Ident)
			variablesMap[v] = true
		}
	})

	return maps.Keys(variablesMap)
}

func walkNodes(node parse.Node, fn func(n parse.Node)) {
	fn(node)
	switch n := node.(type) {
	case *parse.ListNode:
		for _, ln := range n.Nodes {
			walkNodes(ln, fn)
		}
	case *parse.ActionNode:
		walkNodes(n.Pipe, fn)
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			walkNodes(cmd, fn)
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			walkNodes(arg, fn)
		}
	default:
		return
	}
}

func joinIdentifiers(ident []string) string {
	var result string
	for _, id := range ident {
		if result != "" {
			result += "."
		}
		result += id
	}
	return result
}
