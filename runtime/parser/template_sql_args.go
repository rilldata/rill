package parser

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
)

// Request args, such as those of a custom API, come from the API's callers.
// A template that renders SQL can print them as is, as in "WHERE email = '{{ .args.email }}'",
// and then a value can end the string literal and continue with SQL of its own.
// So when a template that renders SQL is given args (see TemplateData.Args), the actions that print a value derived from them are checked:
//
//   - A value printed as is must be a number, as in "LIMIT {{ .args.limit }}", wherever it is in the SQL.
//     Other values must be rendered with a function that puts them in quotes, such as as_sql_string, as_sql_list or as_sql_identifier.
//   - A value that such a function renders can't contain a line break or a comment marker, so that it can't end a comment that it is in.
//     It also can't follow a quote or a word, as in "'{{ as_sql_string .args.email }}'" or "E{{ as_sql_string .args.email }}",
//     which change how the quotes that the function adds are read.
//   - A negative number can't follow a minus, which would start a comment ("--").
//
// A value that breaks these rules fails the evaluation.
// The checks don't depend on where in the SQL a value is, since dialects read SQL differently,
// so they only look at the value and the character that the template printed before it.

// sqlArgFunc is the function that the actions that print a value derived from the args are rewritten to end with.
// Like the functions of the template limits, it is added after the template is parsed, so the template's source can't call it.
const sqlArgFunc = "__rill_sql_arg"

// sqlRenderFuncs are the functions that render a value as SQL.
// It leaves out ref, which quotes a name for DuckDB whatever the dialect, so an arg can't name a table through it.
var sqlRenderFuncs = map[string]bool{
	"as_sql_string":     true,
	"as_sql_list":       true,
	"as_sql_identifier": true,
}

// sqlArgsMutators are the functions that put values into a map that already exists.
// Other variables and fields may hold the same map, so once a value derived from the args is put into one, any value may hold the args.
// Sprig's other functions return new maps and lists, or parts of their arguments.
var sqlArgsMutators = map[string]bool{
	"set":                true,
	"merge":              true,
	"mustMerge":          true,
	"mergeOverwrite":     true,
	"mustMergeOverwrite": true,
}

var sqlArgNumberRegexp = regexp.MustCompile(`^-?\d+(\.\d+)?([eE][-+]?\d+)?$`)

// sqlArgError is the error of a value that breaks the rules above.
// The evaluation returns it without what text/template adds to it, which names sqlArgFunc.
type sqlArgError struct {
	msg string
}

func (e *sqlArgError) Error() string {
	return e.msg
}

// sqlArgs checks the values that an evaluation of a template prints from the args.
type sqlArgs struct {
	// limits are the limits of the evaluation, and out is its output so far.
	// They must be set before the evaluation.
	limits *templateLimits
	out    *bytes.Buffer
}

// newSQLArgs returns the sqlArgs of one evaluation of t, and adds sqlArgFunc to t.
// It rewrites every action of t that prints a value derived from the args to end with sqlArgFunc.
// The caller must set the limits and the output of the evaluation on the result.
func newSQLArgs(t *template.Template, budget *templateBudget) (*sqlArgs, error) {
	a := &sqlArgs{}

	// A template that the template defines gets its data from the template actions that invoke it, which the walk finds.
	g := &sqlArgsTaint{trees: make(map[string]*sqlArgsTree)}
	var nodes int64
	for _, tmpl := range t.Templates() {
		if tmpl.Tree == nil || tmpl.Tree.Root == nil {
			continue
		}
		tr := &sqlArgsTree{root: tmpl.Tree.Root, vars: make(map[string]bool)}
		if tmpl.Name() == t.Name() {
			tr.dollar = sqlArgsDotRoot
		}
		g.trees[tmpl.Name()] = tr
		nodes += templateNodeCount(tr.root)
	}

	// An action can print a variable before another action sets it from the args, as in a later iteration of a range loop,
	// and a template can be invoked before it is defined.
	// So the templates are walked until a walk finds nothing new, and a last walk rewrites the actions.
	// A walk may find only one more variable, as in "{{ $b = $a }}{{ $a = .args }}" in a range loop,
	// so the walks spend steps, or a large template could take a walk per variable.
	walk := func() error {
		if nodes > budget.steps {
			budget.steps = 0
			return errTemplateSteps
		}
		budget.steps -= nodes
		for _, tr := range g.trees {
			g.dollar, g.vars = tr.dollar, tr.vars
			g.walk(tr.root, tr.dollar)
		}
		return nil
	}
	for {
		g.changed = false
		if err := walk(); err != nil {
			return nil, err
		}
		if !g.changed {
			break
		}
	}
	g.rewrite = true
	if err := walk(); err != nil {
		return nil, err
	}

	t.Funcs(template.FuncMap{sqlArgFunc: a.check})
	return a, nil
}

// check checks a value that an action prints, and returns the text that the action prints for it.
// The sql is whether one of sqlRenderFuncs rendered the value.
func (a *sqlArgs) check(action string, sql bool, value any) (string, error) {
	// Check the value's size before fmt prints it, as the template limits do for the values that actions print.
	if _, err := a.limits.check(value); err != nil {
		return "", err
	}
	// A missing value renders as fixed text, which the caller doesn't choose.
	if value == nil {
		return "<no value>", nil
	}
	text := fmt.Sprint(value)
	var prev byte
	if out := a.out.Bytes(); len(out) > 0 {
		prev = out[len(out)-1]
	}

	if sql {
		// Dialects end comments differently: some end line comments at "\r" too, and only some nest block comments.
		if strings.ContainsAny(text, "\r\n") || strings.Contains(text, "/*") || strings.Contains(text, "*/") {
			return "", &sqlArgError{fmt.Sprintf("%s renders a request argument with a line break or a comment marker, which could end a comment around it: remove them from the argument", action)}
		}
		// A word only changes a value that starts with a quote, as in E'...', while a function call such as IN(...) is fine.
		if isSQLQuote(prev) || text != "" && isSQLQuote(text[0]) && isSQLWordByte(prev) {
			return "", &sqlArgError{fmt.Sprintf("%s renders a value right after a quote or a word, which changes how it is read: remove the quotes or the word before it", action)}
		}
		return text, nil
	}

	if !sqlArgNumberRegexp.MatchString(text) {
		return "", &sqlArgError{fmt.Sprintf("%s renders a request argument as is, where it must be a number; render it with as_sql_string, as_sql_list or as_sql_identifier instead", action)}
	}
	if text[0] == '-' && prev == '-' {
		return "", &sqlArgError{fmt.Sprintf("%s renders a negative number right after a minus, which starts a comment: put a space before it", action)}
	}
	return text, nil
}

// sqlArgsDot describes what "." may hold in a template, for sqlArgsTaint.
// It is a set of flags, since a defined template can be invoked with different data.
type sqlArgsDot int

const (
	// sqlArgsDotOther is a value that is not derived from the args.
	sqlArgsDotOther sqlArgsDot = 0
	// sqlArgsDotRoot is the template's data, which holds the args in ".args".
	sqlArgsDotRoot sqlArgsDot = 1
	// sqlArgsDotArgs is a value that may be derived from the args.
	sqlArgsDotArgs sqlArgsDot = 2
)

// sqlArgsTree is a template that sqlArgsTaint walks.
type sqlArgsTree struct {
	root   *parse.ListNode
	dollar sqlArgsDot      // What "$" holds at the start, which is the template's data
	vars   map[string]bool // The variables that may hold values derived from the args
}

// sqlArgsTaint finds the actions of a template that print a value derived from the args, and rewrites them to end with sqlArgFunc.
// It errs towards finding too many: a variable that is ever set from the args is taken to always hold them,
// and once a value derived from the args may have been put into a map with one of sqlArgsMutators, every value is taken to hold them.
type sqlArgsTaint struct {
	trees map[string]*sqlArgsTree // By template name

	// The template that is walked
	dollar sqlArgsDot
	vars   map[string]bool

	mutated bool // Whether a value derived from the args may have been put into a map with one of sqlArgsMutators
	changed bool // Whether the walk found a new variable, mutation or template data
	rewrite bool // Whether the walk rewrites the actions that print a value derived from the args
}

// walk finds the actions in node that print a value derived from the args. The dot is what "." holds at node.
func (g *sqlArgsTaint) walk(node parse.Node, dot sqlArgsDot) {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, child := range n.Nodes {
			g.walk(child, dot)
		}
	case *parse.ActionNode:
		if !g.reads(n.Pipe, dot) || len(n.Pipe.Decl) > 0 || !g.rewrite {
			return
		}
		// "{{ pipeline }}" becomes "{{ pipeline | __rill_sql_arg "{{ pipeline }}" sql }}", where sql is whether the pipeline renders SQL.
		pos := n.Pipe.Position()
		action := n.String()
		sql := endsWithSQLRenderFunc(n.Pipe)
		n.Pipe.Cmds = append(n.Pipe.Cmds, &parse.CommandNode{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{
			parse.NewIdentifier(sqlArgFunc).SetPos(pos),
			&parse.StringNode{NodeType: parse.NodeString, Pos: pos, Quoted: strconv.Quote(action), Text: action},
			&parse.BoolNode{NodeType: parse.NodeBool, Pos: pos, True: sql},
		}})
	case *parse.IfNode:
		g.branch(&n.BranchNode, dot, false)
	case *parse.WithNode:
		g.branch(&n.BranchNode, dot, true)
	case *parse.RangeNode:
		g.branch(&n.BranchNode, dot, true)
	case *parse.TemplateNode:
		// The invoked template's data is the value of the pipeline, which is what "." holds here in {{ template "name" . }}.
		data := sqlArgsDotOther
		if g.reads(n.Pipe, dot) {
			data = sqlArgsDotArgs
		}
		if n.Pipe != nil && len(n.Pipe.Decl) == 0 && len(n.Pipe.Cmds) == 1 && len(n.Pipe.Cmds[0].Args) == 1 && n.Pipe.Cmds[0].Args[0].Type() == parse.NodeDot {
			data = dot
		}
		if tr := g.trees[n.Name]; tr != nil && tr.dollar|data != tr.dollar {
			tr.dollar |= data
			g.changed = true
		}
	}
}

// branch walks an if, with or range node. If setsDot, "." in its body is the value of its pipeline.
func (g *sqlArgsTaint) branch(n *parse.BranchNode, dot sqlArgsDot, setsDot bool) {
	tainted := g.reads(n.Pipe, dot)
	bodyDot := dot
	if setsDot {
		bodyDot = sqlArgsDotOther
		if tainted {
			bodyDot = sqlArgsDotArgs
		}
	}
	g.walk(n.List, bodyDot)
	g.walk(n.ElseList, dot)
}

// reads returns true if node reads a value that may be derived from the args.
// It also records the variables that the pipelines in node set from such a value,
// and whether they put such a value into a map with one of sqlArgsMutators.
func (g *sqlArgsTaint) reads(node parse.Node, dot sqlArgsDot) bool {
	switch n := node.(type) {
	case *parse.FieldNode:
		return g.mutated || dot&sqlArgsDotArgs != 0 || dot&sqlArgsDotRoot != 0 && n.Ident[0] == "args"
	case *parse.DotNode:
		return g.mutated || dot != sqlArgsDotOther
	case *parse.VariableNode:
		if g.mutated {
			return true
		}
		if n.Ident[0] == "$" {
			// A template can set "$" too, as in {{ $ = .args }}.
			return g.vars["$"] || g.dollar&sqlArgsDotArgs != 0 || g.dollar&sqlArgsDotRoot != 0 && (len(n.Ident) == 1 || n.Ident[1] == "args")
		}
		return g.vars[n.Ident[0]]
	case *parse.ChainNode:
		return g.reads(n.Node, dot)
	case *parse.PipeNode:
		if n == nil {
			return false
		}
		tainted := false
		for _, cmd := range n.Cmds {
			// A command after the first is given the value of the one before it as its last argument.
			// A mutator puts its arguments after the first, and that value, into the map that is its first argument.
			values := tainted
			for i, arg := range cmd.Args {
				if g.reads(arg, dot) {
					tainted = true
					values = values || i >= 2
				}
			}
			if ident, ok := cmd.Args[0].(*parse.IdentifierNode); ok && sqlArgsMutators[ident.Ident] && values && !g.mutated {
				g.mutated, g.changed = true, true
			}
		}
		if tainted {
			for _, v := range n.Decl {
				if !g.vars[v.Ident[0]] {
					g.vars[v.Ident[0]], g.changed = true, true
				}
			}
		}
		return tainted
	}
	return false
}

// endsWithSQLRenderFunc returns true if the value of a pipeline is returned by one of sqlRenderFuncs.
func endsWithSQLRenderFunc(pipe *parse.PipeNode) bool {
	cmd := pipe.Cmds[len(pipe.Cmds)-1]
	switch n := cmd.Args[0].(type) {
	case *parse.IdentifierNode:
		return sqlRenderFuncs[n.Ident]
	case *parse.PipeNode:
		return len(cmd.Args) == 1 && len(n.Decl) == 0 && endsWithSQLRenderFunc(n)
	}
	return false
}

// isSQLQuote returns true if c starts quoted text in some dialect.
func isSQLQuote(c byte) bool {
	return c == '\'' || c == '"' || c == '`'
}

// isSQLWordByte returns true if c can be part of a word in SQL, such as a prefix that changes how a quote after it is read (E'...', r'...').
func isSQLWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}
