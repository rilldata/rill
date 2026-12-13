package parser

import (
	"slices"
	"strings"
	"text/template/parse"

	"github.com/rilldata/rill/runtime/metricsview/metricssql"
	"golang.org/x/exp/maps"
)

// metricsSQLFuncs are the template functions that run the Metrics SQL query passed as their argument.
// They are added by the text resolver, which resolves the content of canvas Markdown components.
var metricsSQLFuncs = []string{"metrics_sql", "metrics_sql_rows"}

// MetricsSQLMetricsViews returns the names of the metrics views that a template queries through the metrics_sql and metrics_sql_rows functions,
// such as the content of a canvas Markdown component. Names are returned as written in the queries, without duplicates.
//
// It finds the queries written as string literals anywhere in the template, including in branches and loops that may not run (see MetricsSQLQueries).
// Templating inside a query, such as a user attribute in its WHERE clause, is resolved with data.User first, like the metrics_sql resolver does.
// If data is nil, the queries built when the template resolves (e.g. with printf) are not found, and templating inside a query resolves to placeholders.
// Otherwise, those queries are found by resolving the template for data (see RecordMetricsSQLQueries).
//
// complete is false if the template may query other metrics views too:
// the template doesn't parse, a query doesn't parse, or a built query can't be found.
func MetricsSQLMetricsViews(tmpl string, data *TemplateData) (names []string, complete bool) {
	// Fast path for the common case of static text.
	if !strings.Contains(tmpl, "metrics_sql") {
		return nil, true
	}

	queries, dynamic, err := MetricsSQLQueries(tmpl)
	if err != nil {
		return nil, false
	}
	complete = true
	var user map[string]any
	if data != nil {
		user = data.User
	}
	if dynamic {
		if data == nil {
			complete = false
		} else {
			recorded, err := RecordMetricsSQLQueries(tmpl, *data)
			if err != nil {
				complete = false
			}
			queries = append(queries, recorded...)
		}
	}

	// One compiler parses all the queries; it only reads their FROM, so it needs no options.
	var compiler *metricssql.Compiler
	if len(queries) > 0 {
		compiler = metricssql.New(nil)
	}
	for _, sql := range queries {
		// Resolve templating in the query, such as a user attribute in its WHERE clause, as the metrics_sql resolver does when it runs the query.
		// With nil attributes, user attributes resolve to placeholders.
		if strings.Contains(sql, "{{") {
			resolved, err := ResolveTemplate(sql, TemplateData{
				User: user,
				// Only the FROM clause matters here, so the dialect only needs to keep the query's shape.
				Dialect: ExpressionDialect,
				Resolve: func(ref ResourceName) (string, error) {
					return ref.Name, nil
				},
			}, false)
			if err != nil {
				complete = false
				continue
			}
			sql = resolved
		}

		name, err := compiler.MetricsViewName(sql)
		if err != nil {
			complete = false
			continue
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, complete
}

// MetricsSQLQueries finds the Metrics SQL queries that a template passes to the metrics_sql and metrics_sql_rows functions as string literals,
// including in branches and loops that may not run when the template resolves.
// dynamic is true if a call passes a query built when the template resolves (e.g. with printf), which only resolving the template can find.
func MetricsSQLQueries(tmpl string) (queries []string, dynamic bool, err error) {
	// Parse without checking function names, since the functions are added by the resolver.
	treeSet := make(map[string]*parse.Tree)
	t := parse.New("")
	t.Mode = parse.SkipFuncCheck
	if _, err := t.Parse(tmpl, "", "", treeSet); err != nil {
		return nil, false, err
	}

	// The set holds the template and the templates it defines; visit them in a stable order.
	treeNames := maps.Keys(treeSet)
	slices.Sort(treeNames)
	for _, name := range treeNames {
		walkMetricsSQLCalls(treeSet[name].Root, func(sql string) { queries = append(queries, sql) }, &dynamic)
	}
	return queries, dynamic, nil
}

// walkMetricsSQLCalls calls found with the query of each metrics_sql and metrics_sql_rows call in a template parse tree node that passes a string literal,
// and sets dynamic if a call passes anything else.
func walkMetricsSQLCalls(node parse.Node, found func(sql string), dynamic *bool) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, c := range n.Nodes {
			walkMetricsSQLCalls(c, found, dynamic)
		}
	case *parse.ActionNode:
		walkMetricsSQLCalls(n.Pipe, found, dynamic)
	case *parse.PipeNode:
		if n == nil {
			return
		}
		for i, cmd := range n.Cmds {
			if ident, ok := cmd.Args[0].(*parse.IdentifierNode); ok && slices.Contains(metricsSQLFuncs, ident.Ident) {
				switch {
				case len(cmd.Args) > 1:
					if s, ok := cmd.Args[1].(*parse.StringNode); ok {
						found(s.Text)
					} else {
						*dynamic = true
					}
				case i > 0:
					// In a pipeline such as {{ "SELECT ..." | metrics_sql }}, the query is the result of the previous command.
					prev := n.Cmds[i-1]
					if s, ok := prev.Args[0].(*parse.StringNode); ok && len(prev.Args) == 1 {
						found(s.Text)
					} else {
						*dynamic = true
					}
				}
			}
			walkMetricsSQLCalls(cmd, found, dynamic)
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			walkMetricsSQLCalls(arg, found, dynamic)
		}
	case *parse.ChainNode:
		walkMetricsSQLCalls(n.Node, found, dynamic)
	case *parse.IfNode:
		walkMetricsSQLBranch(&n.BranchNode, found, dynamic)
	case *parse.RangeNode:
		walkMetricsSQLBranch(&n.BranchNode, found, dynamic)
	case *parse.WithNode:
		walkMetricsSQLBranch(&n.BranchNode, found, dynamic)
	case *parse.TemplateNode:
		walkMetricsSQLCalls(n.Pipe, found, dynamic)
	}
}

// walkMetricsSQLBranch walks the condition and bodies of an if, range or with node (see walkMetricsSQLCalls).
func walkMetricsSQLBranch(n *parse.BranchNode, found func(sql string), dynamic *bool) {
	walkMetricsSQLCalls(n.Pipe, found, dynamic)
	walkMetricsSQLCalls(n.List, found, dynamic)
	walkMetricsSQLCalls(n.ElseList, found, dynamic)
}

// RecordMetricsSQLQueries resolves a template for the given data with metrics_sql and metrics_sql_rows functions
// that record their query instead of running it, and returns the recorded queries.
// It finds the queries built when the template resolves (e.g. with printf), which MetricsSQLQueries can't,
// but only in the parts of the template that run for the data: the recorded calls return no value and no rows,
// so loops over their results don't run, and a template that fails on those results stops there.
// The queries recorded before an error are returned with it.
func RecordMetricsSQLQueries(tmpl string, data TemplateData) ([]string, error) {
	var queries []string
	funcs := make(map[string]any, len(data.ExtraFuncs)+len(metricsSQLFuncs))
	for k, v := range data.ExtraFuncs {
		funcs[k] = v
	}
	funcs["metrics_sql"] = func(sql string) (string, error) {
		queries = append(queries, sql)
		return "", nil
	}
	funcs["metrics_sql_rows"] = func(sql string) (any, error) {
		queries = append(queries, sql)
		return []map[string]any{}, nil
	}
	data.ExtraFuncs = funcs
	// The queries are only read for their FROM clauses, so a template that builds them with the as_sql_* functions needs a dialect that keeps their shape.
	if data.Dialect == nil {
		data.Dialect = ExpressionDialect
	}
	// The template renders text, like the text resolver's.
	data.TextOutput = true
	if data.Resolve == nil {
		data.Resolve = func(ref ResourceName) (string, error) {
			return ref.Name, nil
		}
	}

	_, err := ResolveTemplate(tmpl, data, false)
	return queries, err
}
