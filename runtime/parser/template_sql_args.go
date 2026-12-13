package parser

import (
	"bytes"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
)

// Request args, such as those of a custom API, come from the API's callers,
// and user attributes come from the user's identity provider or from the app that embeds a dashboard.
// A template that renders SQL can print them as is, as in "WHERE email = '{{ .args.email }}'",
// and then a value can end the string literal and continue with SQL of its own.
// So when a template that renders SQL is given args or user attributes (see TemplateData.Args and TemplateData.User),
// the actions that print a value derived from them are checked:
//
//   - A value printed as is must be a number, as in "LIMIT {{ .args.limit }}", wherever it is in the SQL.
//     A user attribute can also be true or false, or text inside quotes that doesn't contain that quote or a backslash,
//     as in "WHERE domain = '{{ .user.domain }}'", which templates have long used.
//     A list of user attributes joined with a constant separator, as in "IN ('{{ .user.groups | join "', '" }}')", is checked item by item.
//     Other values must be rendered with a function that puts them in quotes, such as as_sql_string, as_sql_list or as_sql_identifier.
//   - A value that such a function renders can't be inside quotes, where its own quotes would end them, as in "LIKE '%{{ as_sql_string .args.q }}%'".
//     It can't contain a line break or a comment marker, so that it can't end a comment that it is in.
//     It also can't follow a quote or a word, as in "'{{ as_sql_string .args.email }}'" or "E{{ as_sql_string .args.email }}",
//     which change how the quotes that the function adds are read.
//   - A negative number can't follow a minus, which would start a comment ("--").
//
// A value that breaks these rules fails the evaluation.
// Dialects read some SQL differently, so the SQL around a value is only followed as far as they all agree (see sqlScanner).

// The functions that the actions that print a value derived from the args or the user attributes are rewritten to call.
// Like the functions of the template limits, they are added after the template is parsed, so the template's source can't call them.
const (
	sqlArgFunc      = "__rill_sql_arg"
	sqlUserFunc     = "__rill_sql_user"
	sqlUserJoinFunc = "__rill_sql_user_join"
)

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

// sqlArgs checks the values that an evaluation of a template prints from the args and the user attributes.
type sqlArgs struct {
	// limits are the limits of the evaluation, and out is its output so far.
	// They must be set before the evaluation.
	limits *templateLimits
	out    *bytes.Buffer

	// scanner has scanned the output up to scanned.
	scanner sqlScanner
	scanned int
}

// newSQLArgs returns the sqlArgs of one evaluation of t, and adds the functions that check values to t.
// It rewrites every action of t that prints a value derived from the args, if args is set, or from the user attributes, if user is set, to check the value.
// The caller must set the limits and the output of the evaluation on the result.
func newSQLArgs(t *template.Template, budget *templateBudget, args, user bool) (*sqlArgs, error) {
	// The args are rewritten first, since their check is the stricter one for a value derived from both.
	if args {
		if err := rewriteSQLArgs(t, budget, "args"); err != nil {
			return nil, err
		}
	}
	if user {
		if err := rewriteSQLArgs(t, budget, "user"); err != nil {
			return nil, err
		}
	}

	a := &sqlArgs{}
	t.Funcs(template.FuncMap{
		sqlArgFunc:      a.checkArg,
		sqlUserFunc:     a.checkUser,
		sqlUserJoinFunc: a.checkUserJoin,
	})
	return a, nil
}

// rewriteSQLArgs rewrites every action of t that prints a value derived from the field of the template's data, which is "args" or "user", to check the value.
func rewriteSQLArgs(t *template.Template, budget *templateBudget, field string) error {
	// A template that the template defines gets its data from the template actions that invoke it, which the walk finds.
	g := &sqlArgsTaint{field: field, trees: make(map[string]*sqlArgsTree)}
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
			return err
		}
		if !g.changed {
			break
		}
	}
	g.rewrite = true
	return walk()
}

// checkArg checks a value that an action prints from the args, and returns the text that the action prints for it.
// The sql is whether one of sqlRenderFuncs rendered the value.
func (a *sqlArgs) checkArg(action string, sql bool, value any) (string, error) {
	text, ok, err := a.text(value)
	if !ok {
		return text, err
	}
	if sql {
		return a.checkSQL(action, text, "a request argument")
	}
	if !sqlArgNumberRegexp.MatchString(text) {
		return "", &sqlArgError{fmt.Sprintf("%s renders a request argument as is, where it must be a number; render it with as_sql_string, as_sql_list or as_sql_identifier instead", action)}
	}
	return text, checkSQLMinus(action, a.scanner.prev, text)
}

// checkUser checks a value that an action prints from the user attributes, and returns the text that the action prints for it.
// The sql is whether one of sqlRenderFuncs rendered the value.
func (a *sqlArgs) checkUser(action string, sql bool, value any) (string, error) {
	text, ok, err := a.text(value)
	if !ok {
		return text, err
	}
	if sql {
		return a.checkSQL(action, text, "a user attribute")
	}
	return text, checkSQLUserText(action, a.scanner, text)
}

// checkUserJoin checks the items of a list of user attributes that an action joins with sep, and returns them as the strings that sprig's join joins.
func (a *sqlArgs) checkUserJoin(action, sep string, list any) ([]string, error) {
	if _, err := a.limits.check(list); err != nil {
		return nil, err
	}
	a.scan()
	// The items are checked in the SQL around them: the separator can end and start quotes, as in "', '".
	s := a.scanner
	items := sqlJoinItems(list)
	for i, item := range items {
		if i > 0 {
			s.scanString(sep)
		}
		if err := checkSQLUserText(action, s, item); err != nil {
			return nil, err
		}
		s.scanString(item)
	}
	return items, nil
}

// text returns the text that an action prints for a value, and false if the text needs no check.
func (a *sqlArgs) text(value any) (string, bool, error) {
	// Check the value's size before fmt prints it, as the template limits do for the values that actions print.
	if _, err := a.limits.check(value); err != nil {
		return "", false, err
	}
	// A missing value renders as fixed text, which the caller doesn't choose.
	if value == nil {
		return "<no value>", false, nil
	}
	a.scan()
	return fmt.Sprint(value), true, nil
}

// checkSQL checks the text of a value that one of sqlRenderFuncs rendered, which what describes, and returns the text.
func (a *sqlArgs) checkSQL(action, text, what string) (string, error) {
	// Dialects end comments differently: some end line comments at "\r" too, and only some nest block comments.
	if strings.ContainsAny(text, "\r\n") || strings.Contains(text, "/*") || strings.Contains(text, "*/") {
		return "", &sqlArgError{fmt.Sprintf("%s renders %s with a line break or a comment marker, which could end a comment around it: remove them from the value", action, what)}
	}
	// A word only changes a value that starts with a quote, as in E'...', while a function call such as IN(...) is fine.
	prev := a.scanner.prev
	if isSQLQuote(prev) || text != "" && isSQLQuote(text[0]) && isSQLWordByte(prev) {
		return "", &sqlArgError{fmt.Sprintf("%s renders a value right after a quote or a word, which changes how it is read: remove the quotes or the word before it", action)}
	}

	switch a.scanner.context() {
	case sqlContextQuoted, sqlContextUnsure:
		return "", &sqlArgError{fmt.Sprintf("%s renders a value inside quotes, or where it is unclear whether it is, and the quotes that it adds could end them: remove the quotes around it", action)}
	case sqlContextComment:
		// The text can't end the comment, so the scanner reads it like the rest of the comment.
		return text, nil
	case sqlContextLine:
		// The text is a whole value in code, and can't end a comment, so the line stays a comment or code.
		a.skip(text, sqlScanLine)
		return text, nil
	default:
		// The text is a whole value, which the scanner may not read right: in some dialects, a backslash in its quotes escapes the next byte.
		state := sqlScanCode
		if text != "" && isSQLQuote(text[len(text)-1]) {
			state = sqlScanQuoteEnd
		}
		a.skip(text, state)
		return text, nil
	}
}

// scan scans the output that the evaluation printed since the last check.
func (a *sqlArgs) scan() {
	out := a.out.Bytes()
	if a.scanned > len(out) {
		// The text that the last check skipped wasn't printed.
		a.scanner.state = sqlScanUnsure
		a.scanned = len(out)
	}
	for _, c := range out[a.scanned:] {
		a.scanner.scanByte(c)
	}
	a.scanned = len(out)
}

// skip skips the text that the action that the evaluation is checking prints, and continues to scan after it in the state.
func (a *sqlArgs) skip(text string, state sqlScanState) {
	if text == "" {
		return
	}
	a.scanned += len(text)
	a.scanner.state = state
	a.scanner.quote = text[len(text)-1]
	a.scanner.prev = text[len(text)-1]
}

// checkSQLUserText checks the text of a user attribute that an action prints as is, where the scanner has scanned the SQL before it.
func checkSQLUserText(action string, s sqlScanner, text string) error {
	if sqlArgNumberRegexp.MatchString(text) || text == "true" || text == "false" {
		return checkSQLMinus(action, s.prev, text)
	}
	if s.context() != sqlContextQuoted {
		return &sqlArgError{fmt.Sprintf("%s renders a user attribute as is outside of quotes, where it must be a number or a boolean; render it with as_sql_string or as_sql_list instead", action)}
	}
	if strings.IndexByte(text, s.quote) >= 0 || strings.ContainsAny(text, "\\\x00") {
		return &sqlArgError{fmt.Sprintf("%s renders a user attribute with a quote or a backslash in it, which could end the quotes around it; render it with as_sql_string instead of quotes in the template", action)}
	}
	return nil
}

// checkSQLMinus checks that the text of a number doesn't start a comment with the minus before it.
func checkSQLMinus(action string, prev byte, text string) error {
	if text != "" && text[0] == '-' && prev == '-' {
		return &sqlArgError{fmt.Sprintf("%s renders a negative number right after a minus, which starts a comment: put a space before it", action)}
	}
	return nil
}

// sqlJoinItems returns the items of a list as sprig's join turns them into strings.
func sqlJoinItems(list any) []string {
	str := func(v any) string {
		switch v := v.(type) {
		case string:
			return v
		case []byte:
			return string(v)
		case error:
			return v.Error()
		case fmt.Stringer:
			return v.String()
		}
		return fmt.Sprintf("%v", v)
	}
	switch v := list.(type) {
	case []string:
		return v
	case nil:
		return []string{}
	}
	val := reflect.ValueOf(list)
	if val.Kind() != reflect.Slice && val.Kind() != reflect.Array {
		return []string{str(list)}
	}
	res := make([]string, 0, val.Len())
	for i := range val.Len() {
		if v := val.Index(i).Interface(); v != nil {
			res = append(res, str(v))
		}
	}
	return res
}

// sqlArgsDot describes what "." may hold in a template, for sqlArgsTaint.
// It is a set of flags, since a defined template can be invoked with different data.
type sqlArgsDot int

const (
	// sqlArgsDotOther is a value that is not derived from the field that sqlArgsTaint follows.
	sqlArgsDotOther sqlArgsDot = 0
	// sqlArgsDotRoot is the template's data, which holds the field, such as ".args".
	sqlArgsDotRoot sqlArgsDot = 1
	// sqlArgsDotArgs is a value that may be derived from the field.
	sqlArgsDotArgs sqlArgsDot = 2
)

// sqlArgsTree is a template that sqlArgsTaint walks.
type sqlArgsTree struct {
	root   *parse.ListNode
	dollar sqlArgsDot      // What "$" holds at the start, which is the template's data
	vars   map[string]bool // The variables that may hold values derived from the field
}

// sqlArgsTaint finds the actions of a template that print a value derived from a field of the template's data, such as the args, and rewrites them to check the value.
// It errs towards finding too many: a variable that is ever set from the field is taken to always hold values derived from it,
// and once such a value may have been put into a map with one of sqlArgsMutators, every value is taken to be derived from the field.
type sqlArgsTaint struct {
	field string                  // "args" or "user"
	trees map[string]*sqlArgsTree // By template name

	// The template that is walked
	dollar sqlArgsDot
	vars   map[string]bool

	mutated bool // Whether a value derived from the field may have been put into a map with one of sqlArgsMutators
	changed bool // Whether the walk found a new variable, mutation or template data
	rewrite bool // Whether the walk rewrites the actions that print a value derived from the args
}

// walk finds the actions in node that print a value derived from the field. The dot is what "." holds at node.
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
		if !g.reads(n.Pipe, dot) || len(n.Pipe.Decl) > 0 || !g.rewrite || endsWithCall(n.Pipe, sqlArgFunc) {
			return
		}
		pos := n.Pipe.Position()
		action := n.String()
		if g.field == "user" && rewriteSQLUserJoin(n.Pipe, action) {
			return
		}
		// "{{ pipeline }}" becomes "{{ pipeline | __rill_sql_arg "{{ pipeline }}" sql }}", where sql is whether the pipeline renders SQL.
		fn := sqlArgFunc
		if g.field == "user" {
			fn = sqlUserFunc
		}
		sql := endsWithSQLRenderFunc(n.Pipe)
		n.Pipe.Cmds = append(n.Pipe.Cmds, &parse.CommandNode{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{
			parse.NewIdentifier(fn).SetPos(pos),
			sqlArgsString(pos, action),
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

// reads returns true if node reads a value that may be derived from the field.
// It also records the variables that the pipelines in node set from such a value,
// and whether they put such a value into a map with one of sqlArgsMutators.
func (g *sqlArgsTaint) reads(node parse.Node, dot sqlArgsDot) bool {
	switch n := node.(type) {
	case *parse.FieldNode:
		return g.mutated || dot&sqlArgsDotArgs != 0 || dot&sqlArgsDotRoot != 0 && n.Ident[0] == g.field
	case *parse.DotNode:
		return g.mutated || dot != sqlArgsDotOther
	case *parse.VariableNode:
		if g.mutated {
			return true
		}
		if n.Ident[0] == "$" {
			// A template can set "$" too, as in {{ $ = .args }}.
			return g.vars["$"] || g.dollar&sqlArgsDotArgs != 0 || g.dollar&sqlArgsDotRoot != 0 && (len(n.Ident) == 1 || n.Ident[1] == g.field)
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

// rewriteSQLUserJoin rewrites an action that joins a list with a constant separator, as in {{ .user.groups | join "', '" }},
// to check the items that it joins instead of the text that it prints, which has the quotes of the separator.
// It returns false if the action doesn't end with such a join.
func rewriteSQLUserJoin(pipe *parse.PipeNode, action string) bool {
	last := pipe.Cmds[len(pipe.Cmds)-1]
	if ident, ok := last.Args[0].(*parse.IdentifierNode); !ok || ident.Ident != "join" || len(last.Args) < 2 {
		return false
	}
	sep, ok := last.Args[1].(*parse.StringNode)
	if !ok {
		return false
	}
	pos := last.Position()
	check := &parse.CommandNode{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{
		parse.NewIdentifier(sqlUserJoinFunc).SetPos(pos),
		sqlArgsString(pos, action),
		sqlArgsString(pos, sep.Text),
	}}
	switch {
	case len(last.Args) == 3:
		// "{{ join sep list }}" becomes "{{ join sep (list | __rill_sql_user_join "{{ join sep list }}" sep) }}".
		last.Args[2] = &parse.PipeNode{NodeType: parse.NodePipe, Pos: pos, Cmds: []*parse.CommandNode{
			{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{last.Args[2]}},
			check,
		}}
	case len(last.Args) == 2 && len(pipe.Cmds) > 1:
		// "{{ list | join sep }}" becomes "{{ list | __rill_sql_user_join "{{ list | join sep }}" sep | join sep }}".
		pipe.Cmds = slices.Insert(pipe.Cmds, len(pipe.Cmds)-1, check)
	default:
		return false
	}
	return true
}

// sqlArgsString returns a node for a string constant.
func sqlArgsString(pos parse.Pos, s string) *parse.StringNode {
	return &parse.StringNode{NodeType: parse.NodeString, Pos: pos, Quoted: strconv.Quote(s), Text: s}
}

// endsWithCall returns true if the last command of a pipeline calls the function.
func endsWithCall(pipe *parse.PipeNode, fn string) bool {
	ident, ok := pipe.Cmds[len(pipe.Cmds)-1].Args[0].(*parse.IdentifierNode)
	return ok && ident.Ident == fn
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

// sqlScanner follows SQL byte by byte, to tell whether a value printed after it is in code, in quotes or in a comment.
// Dialects read some SQL differently: whether a backslash escapes a quote, whether block comments nest,
// and whether "#", "//" or "--" without a space after it start a comment.
// Where they may differ, the scanner follows the SQL as far as they all agree, such as up to the end of a line,
// and is otherwise unsure of the rest.
type sqlScanner struct {
	state sqlScanState
	quote byte // The quote that the quoted text starts with
	prev  byte // The byte scanned last
}

// sqlScanState is the state of an sqlScanner.
type sqlScanState int

const (
	sqlScanCode            sqlScanState = iota
	sqlScanMinus                        // A minus in code, which may start a line comment
	sqlScanDashes                       // "--" in code
	sqlScanSlash                        // A slash in code, which may start a comment
	sqlScanQuoted                       // Text inside quotes
	sqlScanQuotedBackslash              // A backslash inside quotes, which escapes the next byte in some dialects
	sqlScanQuoteEnd                     // The quote that ends quoted text, which the same quote right after continues, as in 'it''s'
	sqlScanLineComment                  // A comment that ends at the end of the line
	sqlScanLine                         // Text that some dialects read as a comment and others as code, up to the end of the line
	sqlScanBlockStart                   // "/*", which MySQL reads as code if "!" follows
	sqlScanBlockComment                 // A comment that ends with "*/"
	sqlScanBlockStar                    // A star in a block comment, which may end it
	sqlScanBlockSlash                   // A slash in a block comment, which may start a nested comment
	sqlScanUnsure                       // The dialects may disagree on what the SQL is from here on
)

// sqlContext is where a value printed after the SQL that an sqlScanner scanned would be.
type sqlContext int

const (
	sqlContextCode sqlContext = iota
	sqlContextQuoted
	sqlContextComment
	sqlContextLine // A comment or code, up to the end of the line
	sqlContextUnsure
)

func (s *sqlScanner) context() sqlContext {
	switch s.state {
	case sqlScanCode, sqlScanMinus, sqlScanSlash, sqlScanQuoteEnd:
		return sqlContextCode
	case sqlScanQuoted:
		return sqlContextQuoted
	case sqlScanLineComment, sqlScanBlockStart, sqlScanBlockComment, sqlScanBlockStar, sqlScanBlockSlash:
		return sqlContextComment
	case sqlScanDashes, sqlScanLine:
		return sqlContextLine
	}
	return sqlContextUnsure
}

func (s *sqlScanner) scanString(text string) {
	for i := 0; i < len(text); i++ {
		s.scanByte(text[i])
	}
}

func (s *sqlScanner) scanByte(c byte) {
	switch s.state {
	case sqlScanCode:
		switch {
		case isSQLQuote(c):
			s.state, s.quote = sqlScanQuoted, c
		case c == '-':
			s.state = sqlScanMinus
		case c == '/':
			s.state = sqlScanSlash
		case c == '#':
			// MySQL and BigQuery read the rest of the line as a comment.
			s.state = sqlScanLine
		case c == '$' || c == '\\':
			// "$" can start a dollar-quoted string.
			s.state = sqlScanUnsure
		}
	case sqlScanMinus:
		s.state = sqlScanCode
		if c == '-' {
			s.state = sqlScanDashes
		} else {
			s.scanByte(c)
		}
	case sqlScanDashes:
		switch c {
		case ' ', '\t':
			s.state = sqlScanLineComment
		case '\n':
			s.state = sqlScanCode
		default:
			// MySQL only reads "--" as a comment if a space or a control character follows.
			s.state = sqlScanLine
			s.scanByte(c)
		}
	case sqlScanSlash:
		switch c {
		case '*':
			s.state = sqlScanBlockStart
		case '/':
			// Snowflake and Druid read the rest of the line as a comment.
			s.state = sqlScanLine
		default:
			s.state = sqlScanCode
			s.scanByte(c)
		}
	case sqlScanQuoted:
		switch c {
		case s.quote:
			s.state = sqlScanQuoteEnd
		case '\\':
			s.state = sqlScanQuotedBackslash
		}
	case sqlScanQuotedBackslash:
		// Whether or not a backslash escapes, "\\" is two bytes of text and so is a backslash and a byte that isn't the quote.
		s.state = sqlScanQuoted
		if c == s.quote {
			s.state = sqlScanUnsure
		}
	case sqlScanQuoteEnd:
		if c == s.quote {
			s.state = sqlScanQuoted
		} else {
			s.state = sqlScanCode
			s.scanByte(c)
		}
	case sqlScanLineComment:
		switch c {
		case '\n':
			s.state = sqlScanCode
		case '\r':
			// Some dialects end a line comment at a carriage return too.
			s.state = sqlScanLine
		}
	case sqlScanLine:
		// Read as code, the line can start quotes or a block comment that continue past it.
		switch {
		case c == '\n':
			s.state = sqlScanCode
		case isSQLQuote(c) || c == '$' || c == '\\' || c == '*' && s.prev == '/':
			s.state = sqlScanUnsure
		}
	case sqlScanBlockStart:
		switch c {
		case '!':
			s.state = sqlScanUnsure
		case '*':
			s.state = sqlScanBlockStar
		case '/':
			s.state = sqlScanBlockSlash
		default:
			s.state = sqlScanBlockComment
		}
	case sqlScanBlockComment, sqlScanBlockStar, sqlScanBlockSlash:
		switch {
		case c == '/' && s.state == sqlScanBlockStar:
			s.state = sqlScanCode
		case c == '*' && s.state == sqlScanBlockSlash:
			s.state = sqlScanUnsure
		case c == '*':
			s.state = sqlScanBlockStar
		case c == '/':
			s.state = sqlScanBlockSlash
		default:
			s.state = sqlScanBlockComment
		}
	}
	s.prev = c
}
