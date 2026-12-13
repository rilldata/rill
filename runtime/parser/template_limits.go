package parser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"reflect"
	"regexp/syntax"
	"slices"
	"strings"
	"sync/atomic"
	"text/template"
	"text/template/parse"
	"time"
	"unicode/utf8"
)

// Templates are not only written by a project's developers:
// the SQL of a metrics_sql query and the body of a ResolveTemplatedString request are templates that any viewer can submit.
// They are evaluated inside the runtime process, which is shared between projects, and text/template does nothing to contain them.
// A short template can loop without end, build a value of any size,
// or print a value that contains itself, which overflows the stack and terminates the process.
//
// The limits in this file bound the work and the memory of evaluating one template, wherever it is evaluated:
//
//   - A budget of steps bounds the work. Every loop iteration, template invocation and function call spends steps,
//     and so do the arguments of method calls and sorting the keys of a map that is ranged over.
//   - A budget of bytes bounds the memory. The output and every value that a function returns spend bytes.
//   - Values that functions receive or that are printed may only nest lists and maps to a limited depth, which also rejects values that contain themselves.
//   - A time limit bounds the evaluation as a whole. The step budget only measures the work that the instrumentation can see,
//     so the time limit is what stops a template that finds work the steps don't measure.
//     It is checked whenever steps or bytes are spent, which is at least once per loop iteration and function call.
//     A timer sets a flag when the time is up, since reading the clock that often would slow down every template by a quarter.
//   - An evaluation also stops when its context is done (see ResolveTemplateContext).
//
// A template's functions can resolve other templates, such as the SQL of a metrics_sql call in a text template.
// Those evaluations share the budgets of steps and time with the template that calls the function (see WithTemplateBudget),
// so a template can't multiply its budgets by calling such a function in a loop.
//
// The budgets are far larger than what a reasonable template needs, so they only stop templates that would otherwise disturb other work in the runtime.
const (
	// templateMaxSteps is the work that evaluating one template may take.
	// A step stands for roughly a tenth of a microsecond, so the limit keeps an evaluation to a few seconds at worst.
	templateMaxSteps = 10_000_000
	// templateMaxDuration is the time that evaluating one template may take.
	// It doesn't count the time spent waiting for the functions that the caller adds, which wait for queries that the context bounds,
	// but it does count the templates that those functions resolve (see WithTemplateBudget).
	templateMaxDuration = 5 * time.Second
	// templateMaxBytes is the memory that evaluating one template may use for its output and for the values its functions return.
	templateMaxBytes = 64 << 20
	// templateMaxDepth is how deeply a value that is printed or passed to a function may nest lists and maps.
	templateMaxDepth = 100
	// templateCallSteps is the fixed number of steps that calling a function takes.
	templateCallSteps = 10
	// templateLoopSteps is the fixed number of steps that a loop iteration or a template invocation takes, in addition to a step for each of its nodes.
	templateLoopSteps = 4
	// templateBytesPerStep is the number of bytes that a function is assumed to process in one step.
	templateBytesPerStep = 32
	// templateZoneSteps is the number of steps that loading a time zone takes, which reads and parses a file of the time zone database.
	// It takes a few microseconds; the number is higher to cover slower file systems.
	templateZoneSteps = 1000
)

var (
	errTemplateSteps = errors.New("template is too expensive to evaluate: it exceeds the limit on loop iterations and function calls")
	errTemplateBytes = fmt.Errorf("template is too expensive to evaluate: its values and output exceed %d MiB", templateMaxBytes>>20)
	errTemplateDepth = errors.New("template is too expensive to evaluate: it uses a value that is nested too deeply or contains itself")
	errTemplateTime  = fmt.Errorf("template is too expensive to evaluate: it takes longer than %s", templateMaxDuration)
	// errTemplateCanceled stops an evaluation whose context is done. The evaluation returns the context's error instead.
	errTemplateCanceled = errors.New("template evaluation was canceled")
)

// Names that the instrumentation adds to a template. They can't collide with names in the template's source:
// the variable name isn't valid syntax, and a template that calls the functions only spends its own budget.
const (
	templateStepFunc   = "__rill_step"
	templateCheckFunc  = "__rill_check"
	templateArgFunc    = "__rill_arg"
	templateRangeFunc  = "__rill_range"
	templateMethodFunc = "__rill_method"
	templateCheckVar   = "$rill check"
)

// templateBuiltins are the built-in functions of text/template that return a new value.
// They are limited like the functions in the func map, which takes replacing them with their exported equivalents.
var templateBuiltins = template.FuncMap{
	"html":     template.HTMLEscaper,
	"js":       template.JSEscaper,
	"print":    fmt.Sprint,
	"printf":   fmt.Sprintf,
	"println":  fmt.Sprintln,
	"urlquery": template.URLQueryEscaper,
}

// templateBuiltinArgs are the built-in functions of text/template that do work in proportion to the size of their arguments,
// but that have no exported equivalent to replace them with: comparing two strings takes time in proportion to their length, as does looking up a key.
// Instead, their arguments are passed through a function that spends steps for them. The value is the position of the first argument that this applies to.
var templateBuiltinArgs = map[string]int{
	"eq":    1,
	"ne":    1,
	"lt":    1,
	"le":    1,
	"gt":    1,
	"ge":    1,
	"index": 2, // The keys, not the list or map that is indexed
}

// templateBudget tracks what is left of the steps and time that evaluations may take.
// Each evaluation has its own, unless its context carries one that it shares with other evaluations (see WithTemplateBudget).
// The evaluations that share a budget run one at a time, such as a template and the templates that its functions resolve.
type templateBudget struct {
	steps int64

	// The time limit. The clock runs while an evaluation runs, except while the evaluation waits for a function that the caller added.
	// While the clock runs, the timer sets expired when timeLeft has passed since started.
	running  int
	timeLeft time.Duration
	started  time.Time
	timer    *time.Timer
	expired  atomic.Bool
}

// templateBudgetKey is the key of the template budget in a context.
type templateBudgetKey struct{}

// WithTemplateBudget returns a context that carries a new template budget.
// The templates that are resolved with ResolveTemplateContext and the context, or a context derived from it, share the budget:
// together, they may take the steps and the time of one evaluation.
// This is how a template whose functions resolve other templates, such as the SQL of a metrics_sql call in a text template,
// is limited as a whole: the time that it waits for the function doesn't count, but the templates that the function resolves do.
// The templates that share a budget must not be evaluated at the same time.
func WithTemplateBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, templateBudgetKey{}, newTemplateBudget())
}

// templateBudgetFromContext returns the template budget that a context carries, or a new one if it carries none.
func templateBudgetFromContext(ctx context.Context) *templateBudget {
	if b, ok := ctx.Value(templateBudgetKey{}).(*templateBudget); ok {
		return b
	}
	return newTemplateBudget()
}

// newTemplateBudget returns the budget of one evaluation.
func newTemplateBudget() *templateBudget {
	return &templateBudget{steps: templateMaxSteps, timeLeft: templateMaxDuration}
}

// startClock starts the clock of the time limit, unless it already runs.
func (b *templateBudget) startClock() {
	b.running++
	if b.running > 1 {
		return
	}
	if b.timeLeft <= 0 {
		b.expired.Store(true)
		return
	}
	b.started = time.Now()
	if b.timer == nil {
		b.timer = time.AfterFunc(b.timeLeft, func() { b.expired.Store(true) })
	} else {
		b.timer.Reset(b.timeLeft)
	}
}

// stopClock undoes a call to startClock. If that stops the clock, it keeps the time that is left.
func (b *templateBudget) stopClock() {
	b.running--
	if b.running > 0 || b.timer == nil {
		return
	}
	if b.timer.Stop() {
		b.timeLeft -= time.Since(b.started)
	} else {
		b.timeLeft = 0 // The timer has fired.
	}
}

// templateLimits tracks what is left of the budgets of one template evaluation.
// The bytes are its own, since the memory of an evaluation is released when it ends, but the steps and time may be shared.
type templateLimits struct {
	budget *templateBudget
	bytes  int64
	// canceled is set when the context of the evaluation is done.
	canceled atomic.Bool
}

// limitTemplate applies the template limits to a parsed template. The template must then be executed with the returned limits' execute method.
//
// It rewrites the parse trees so that the evaluation reports to the limits, like html/template rewrites them to add escaping:
// loop bodies and templates start with a call that spends steps, and a value is checked before it is printed.
// It also replaces the functions that the template calls with versions that spend from the budgets.
//
// The funcs are all of the template's functions. The callerFuncs are those among them that the caller added, which wait for queries;
// the time spent waiting for them doesn't count toward the time limit. The budget is the steps and time that the evaluation spends from.
func limitTemplate(t *template.Template, funcs, callerFuncs template.FuncMap, budget *templateBudget) (*templateLimits, error) {
	l := &templateLimits{budget: budget, bytes: templateMaxBytes}

	// Rewrite each template: the main one and those it defines with "define" or "block".
	called := make(map[string]bool)
	for _, tmpl := range t.Templates() {
		if tmpl.Tree == nil || tmpl.Tree.Root == nil {
			continue
		}
		root := tmpl.Tree.Root
		if err := instrumentTemplateNode(root, funcs, called); err != nil {
			return nil, err
		}
		// Start the template by spending the steps of running it, which bounds recursion,
		// and by declaring the variable that holds a value while it is checked.
		step, err := templateStepNode(templateLoopSteps + templateNodeCount(root))
		if err != nil {
			return nil, err
		}
		decl := &parse.ActionNode{NodeType: parse.NodeAction, Pipe: &parse.PipeNode{
			NodeType: parse.NodePipe,
			Decl:     []*parse.VariableNode{{NodeType: parse.NodeVariable, Ident: []string{templateCheckVar}}},
			Cmds:     []*parse.CommandNode{{NodeType: parse.NodeCommand, Args: []parse.Node{&parse.BoolNode{NodeType: parse.NodeBool}}}},
		}}
		root.Nodes = append([]parse.Node{step, decl}, root.Nodes...)
	}

	// Replace the functions that the template calls. Wrapping only those keeps the overhead low for the usual small template.
	limited := template.FuncMap{
		templateStepFunc:   l.step,
		templateCheckFunc:  l.check,
		templateArgFunc:    l.arg,
		templateRangeFunc:  l.rangeValue,
		templateMethodFunc: l.methodReceiver,
	}
	for name := range called {
		fn, ok := funcs[name]
		if !ok {
			fn, ok = templateBuiltins[name]
		}
		if ok {
			_, isCallers := callerFuncs[name]
			limited[name] = l.limitFunc(name, fn, isCallers)
		}
	}
	t.Funcs(limited)

	return l, nil
}

// instrumentTemplateNode rewrites a node of a template and the nodes in it for limitTemplate.
// It adds the names of the functions that they call to called. The funcs are the template's functions.
func instrumentTemplateNode(node parse.Node, funcs template.FuncMap, called map[string]bool) error {
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		res := make([]parse.Node, 0, len(n.Nodes))
		for _, child := range n.Nodes {
			if err := instrumentTemplateNode(child, funcs, called); err != nil {
				return err
			}
			res = append(res, child)

			// An action without a variable declaration prints its value. Printing isn't a function call, so it can't be limited directly,
			// and fmt prints a value that contains itself until the stack overflows.
			// So "{{ pipeline }}" is rewritten to assign the value to a variable, check the variable, and then print it.
			// Going through a variable keeps the value exactly as the pipeline returned it, which passing it through a function would not.
			action, ok := child.(*parse.ActionNode)
			if !ok || len(action.Pipe.Decl) > 0 {
				continue
			}
			v := &parse.VariableNode{NodeType: parse.NodeVariable, Pos: action.Pos, Ident: []string{templateCheckVar}}
			action.Pipe.IsAssign = true
			action.Pipe.Decl = []*parse.VariableNode{v}
			res = append(res,
				&parse.ActionNode{NodeType: parse.NodeAction, Pos: action.Pos, Line: action.Line, Pipe: &parse.PipeNode{
					NodeType: parse.NodePipe,
					Pos:      action.Pos,
					Line:     action.Line,
					Cmds: []*parse.CommandNode{{NodeType: parse.NodeCommand, Pos: action.Pos, Args: []parse.Node{
						parse.NewIdentifier(templateCheckFunc).SetPos(action.Pos),
						v,
					}}},
				}},
				&parse.ActionNode{NodeType: parse.NodeAction, Pos: action.Pos, Line: action.Line, Pipe: &parse.PipeNode{
					NodeType: parse.NodePipe,
					Pos:      action.Pos,
					Line:     action.Line,
					Cmds:     []*parse.CommandNode{{NodeType: parse.NodeCommand, Pos: action.Pos, Args: []parse.Node{v}}},
				}},
			)
		}
		n.Nodes = res
	case *parse.ActionNode:
		return instrumentTemplateNode(n.Pipe, funcs, called)
	case *parse.IfNode:
		return instrumentTemplateBranch(&n.BranchNode, funcs, called)
	case *parse.WithNode:
		return instrumentTemplateBranch(&n.BranchNode, funcs, called)
	case *parse.RangeNode:
		if err := instrumentTemplateBranch(&n.BranchNode, funcs, called); err != nil {
			return err
		}
		// Start the loop body with a call that spends the steps of one iteration, which bounds loops however they are nested.
		step, err := templateStepNode(templateLoopSteps + templateNodeCount(n.List))
		if err != nil {
			return err
		}
		n.List.Nodes = append([]parse.Node{step}, n.List.Nodes...)

		// Before the first iteration over a map, text/template sorts its keys, which the body can't spend steps for: it may not run, or break out at once.
		// So pass the value through a function that spends them: "range x" becomes "range x | __rill_range".
		// This doesn't change the variables that the range declares, which are set from the keys and elements in each iteration.
		n.Pipe.Cmds = append(n.Pipe.Cmds, &parse.CommandNode{NodeType: parse.NodeCommand, Pos: n.Pipe.Position(), Args: []parse.Node{
			parse.NewIdentifier(templateRangeFunc).SetPos(n.Pipe.Position()),
		}})
	case *parse.TemplateNode:
		if n.Pipe != nil {
			return instrumentTemplateNode(n.Pipe, funcs, called)
		}
	case *parse.PipeNode:
		cmds := make([]*parse.CommandNode, 0, len(n.Cmds))
		for i, cmd := range n.Cmds {
			// Every command after the first is given the value of the one before it as its last argument,
			// so a field there is a method call with an argument even if it is written without one.
			// The value is passed through the function that spends steps for it first, like the method's other arguments (see below).
			if method := templateMethod(cmd); i > 0 && method != "" {
				checkTemplateReceiver(cmd)
				cmds = append(cmds, templateArgCommand(cmd.Position()))
			}
			if err := instrumentTemplateNode(cmd, funcs, called); err != nil {
				return err
			}
			cmds = append(cmds, cmd)
		}
		n.Cmds = cmds
	case *parse.CommandNode:
		method := templateMethod(n)
		if method != "" && len(n.Args) > 1 {
			checkTemplateReceiver(n)
		}
		for _, arg := range n.Args {
			if err := instrumentTemplateNode(arg, funcs, called); err != nil {
				return err
			}
		}

		// Pass the arguments of a method call through the function that spends steps for them: the argument "x" becomes the pipeline "(x | __rill_arg)".
		// Constants are left as they are: a number must stay a constant to be converted to the type of the method's parameter, such as time.Duration,
		// and the size of a string constant is spent with the loop or template that it is in (see templateNodeCount).
		if method != "" {
			for i := 1; i < len(n.Args); i++ {
				switch n.Args[i].Type() {
				case parse.NodeNumber, parse.NodeString, parse.NodeBool, parse.NodeNil:
				default:
					n.Args[i] = templateArgPipe(n.Args[i])
				}
			}
			break
		}

		// Do the same for the arguments of the built-in functions that can't be replaced.
		ident, ok := n.Args[0].(*parse.IdentifierNode)
		if !ok {
			break
		}
		first, ok := templateBuiltinArgs[ident.Ident]
		if _, replaced := funcs[ident.Ident]; !ok || replaced {
			break
		}
		for i := first; i < len(n.Args); i++ {
			if n.Args[i].Type() == parse.NodeNil {
				continue // Not valid as a pipeline. The function rejects it anyway.
			}
			n.Args[i] = templateArgPipe(n.Args[i])
		}
	case *parse.ChainNode:
		return instrumentTemplateNode(n.Node, funcs, called)
	case *parse.IdentifierNode:
		called[n.Ident] = true
	}
	return nil
}

// templateMethod returns the name of the method that a command calls if it is given arguments, or "" if the command can't call a method.
// A command that starts with a field, such as ".x.Method" or "$v.Method", calls the method if it is given arguments.
func templateMethod(cmd *parse.CommandNode) string {
	switch recv := cmd.Args[0].(type) {
	case *parse.FieldNode:
		return recv.Ident[len(recv.Ident)-1]
	case *parse.ChainNode:
		return recv.Field[len(recv.Field)-1]
	case *parse.VariableNode:
		if len(recv.Ident) > 1 {
			return recv.Ident[len(recv.Ident)-1]
		}
	}
	return ""
}

// checkTemplateReceiver rewrites a command that calls a method with arguments,
// so that the value the method is called on is passed through the function that checks it (see templateLimits.methodReceiver):
// ".x.Method a" becomes "(.x | __rill_method).Method a". It does nothing if the command has been rewritten before.
func checkTemplateReceiver(cmd *parse.CommandNode) {
	var recv parse.Node
	var method string
	switch n := cmd.Args[0].(type) {
	case *parse.FieldNode:
		method = n.Ident[len(n.Ident)-1]
		if len(n.Ident) == 1 {
			recv = &parse.DotNode{NodeType: parse.NodeDot, Pos: n.Pos}
		} else {
			recv = &parse.FieldNode{NodeType: parse.NodeField, Pos: n.Pos, Ident: n.Ident[:len(n.Ident)-1]}
		}
	case *parse.VariableNode:
		method = n.Ident[len(n.Ident)-1]
		recv = &parse.VariableNode{NodeType: parse.NodeVariable, Pos: n.Pos, Ident: n.Ident[:len(n.Ident)-1]}
	case *parse.ChainNode:
		if pipe, ok := n.Node.(*parse.PipeNode); ok && len(n.Field) == 1 && len(pipe.Cmds) == 2 {
			if ident, ok := pipe.Cmds[1].Args[0].(*parse.IdentifierNode); ok && ident.Ident == templateMethodFunc {
				return
			}
		}
		method = n.Field[len(n.Field)-1]
		if len(n.Field) == 1 {
			recv = n.Node
		} else {
			recv = &parse.ChainNode{NodeType: parse.NodeChain, Pos: n.Pos, Node: n.Node, Field: n.Field[:len(n.Field)-1]}
		}
	default:
		return
	}

	pos := cmd.Args[0].Position()
	cmd.Args[0] = &parse.ChainNode{
		NodeType: parse.NodeChain,
		Pos:      pos,
		Node: &parse.PipeNode{NodeType: parse.NodePipe, Pos: pos, Cmds: []*parse.CommandNode{
			{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{recv}},
			{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{parse.NewIdentifier(templateMethodFunc).SetPos(pos)}},
		}},
		Field: []string{method},
	}
}

// templateArgPipe returns the pipeline "(arg | __rill_arg)", which spends steps for the size of the argument's value.
func templateArgPipe(arg parse.Node) *parse.PipeNode {
	return &parse.PipeNode{NodeType: parse.NodePipe, Pos: arg.Position(), Cmds: []*parse.CommandNode{
		{NodeType: parse.NodeCommand, Pos: arg.Position(), Args: []parse.Node{arg}},
		templateArgCommand(arg.Position()),
	}}
}

// templateArgCommand returns the command "__rill_arg", which spends steps for the size of the value that is piped into it and returns the value.
func templateArgCommand(pos parse.Pos) *parse.CommandNode {
	return &parse.CommandNode{NodeType: parse.NodeCommand, Pos: pos, Args: []parse.Node{parse.NewIdentifier(templateArgFunc).SetPos(pos)}}
}

// instrumentTemplateBranch rewrites the nodes of an if, with or range node. See instrumentTemplateNode.
func instrumentTemplateBranch(n *parse.BranchNode, funcs template.FuncMap, called map[string]bool) error {
	for _, child := range []parse.Node{n.Pipe, n.List, n.ElseList} {
		if err := instrumentTemplateNode(child, funcs, called); err != nil {
			return err
		}
	}
	return nil
}

// templateNodeCount returns the number of nodes in a node of a template, which measures the work of evaluating it once.
func templateNodeCount(node parse.Node) int64 {
	count := int64(1)
	switch n := node.(type) {
	case *parse.ListNode:
		if n == nil {
			return 0
		}
		for _, child := range n.Nodes {
			count += templateNodeCount(child)
		}
	case *parse.ActionNode:
		count += templateNodeCount(n.Pipe)
	case *parse.IfNode:
		count += templateNodeCount(n.Pipe) + templateNodeCount(n.List) + templateNodeCount(n.ElseList)
	case *parse.WithNode:
		count += templateNodeCount(n.Pipe) + templateNodeCount(n.List) + templateNodeCount(n.ElseList)
	case *parse.RangeNode:
		count += templateNodeCount(n.Pipe) + templateNodeCount(n.List) + templateNodeCount(n.ElseList)
	case *parse.TemplateNode:
		if n.Pipe != nil {
			count += templateNodeCount(n.Pipe)
		}
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			count += templateNodeCount(cmd)
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			count += templateNodeCount(arg)
		}
	case *parse.ChainNode:
		count += templateNodeCount(n.Node)
	case *parse.StringNode:
		// Using a string constant can take work in proportion to its length, such as when it is the layout of a time's Format method.
		count += int64(len(n.Text)) / templateBytesPerStep
	}
	return count
}

// templateStepNode returns an action that spends the given number of steps when it is evaluated.
func templateStepNode(steps int64) (parse.Node, error) {
	trees, err := parse.Parse("", fmt.Sprintf("{{%s %d}}", templateStepFunc, steps), "", "", map[string]any{templateStepFunc: true})
	if err != nil {
		return nil, err
	}
	return trees[""].Root.Nodes[0], nil
}

// execute executes a template that limitTemplate has applied the limits to, and writes its output to w.
// If the execution exceeds a limit, it returns that limit's error, and if ctx is done before it ends, it returns ctx's error.
func (l *templateLimits) execute(ctx context.Context, t *template.Template, w io.Writer, data any) error {
	if ctx.Done() != nil {
		stop := context.AfterFunc(ctx, func() { l.canceled.Store(true) })
		defer stop()
	}
	l.budget.startClock()
	defer l.budget.stopClock()
	err := t.Execute(&templateLimitWriter{limits: l, w: w}, data)
	if err != nil && l.canceled.Load() && ctx.Err() != nil {
		return ctx.Err()
	}
	return templateLimitError(err)
}

// spend takes steps and bytes from the budgets. It returns an error if that exceeds one of them,
// if the evaluation has run out of time, or if its context is done.
func (l *templateLimits) spend(steps, bytes int64) error {
	if l.canceled.Load() {
		return errTemplateCanceled
	}
	if l.budget.expired.Load() {
		return errTemplateTime
	}
	if steps > l.budget.steps {
		l.budget.steps = 0
		return errTemplateSteps
	}
	if bytes > l.bytes {
		l.bytes = 0
		return errTemplateBytes
	}
	l.budget.steps -= steps
	l.bytes -= bytes
	return nil
}

// step is the template function that the instrumentation calls at the start of loop bodies and templates.
func (l *templateLimits) step(steps int64) (string, error) {
	return "", l.spend(steps, 0)
}

// check is the template function that the instrumentation calls with a value before it is printed.
// Printing takes work and memory in proportion to the value's size. The bytes are spent when the output is written.
func (l *templateLimits) check(val any) (string, error) {
	var size int64
	if err := addTemplateValueSize(reflect.ValueOf(val), 0, &size, l.bytes); err != nil {
		return "", err
	}
	return "", l.spend(size/templateBytesPerStep, 0)
}

// methodReceiver returns the value that a template calls a method with arguments on, if it may call the methods of the value with arguments.
// Only times and durations qualify, whose methods with arguments are useful in a template and do little work.
// Other values can have methods that do unbounded work for small arguments, such as big integers, which can be shifted or raised to a power.
// Methods without arguments, which is also how a template reads a field, are always available.
// The arguments of a method call spend steps for their size, since a method like Format does work in proportion to them.
func (l *templateLimits) methodReceiver(val any) (any, error) {
	switch val.(type) {
	case time.Time, time.Duration:
		return val, nil
	}
	return nil, fmt.Errorf("template calls a method of %T with arguments, which is not supported", val)
}

// arg is the template function that the instrumentation passes the arguments of some built-in functions through. See templateBuiltinArgs.
func (l *templateLimits) arg(val any) (any, error) {
	var size int64
	if err := addTemplateValueSize(reflect.ValueOf(val), 0, &size, l.bytes); err != nil {
		return nil, err
	}
	return val, l.spend(size/templateBytesPerStep, 0)
}

// rangeValue is the template function that the instrumentation passes the value of a range through.
// For a map, it spends a step for each comparison of keys that sorting them takes, which is at most the number of keys times its logarithm.
// A comparison of short keys, which are what a template can build in large numbers, takes a fraction of a step.
func (l *templateLimits) rangeValue(val any) (any, error) {
	v := reflect.ValueOf(val)
	if v.Kind() != reflect.Map {
		return val, nil
	}
	n := int64(v.Len())
	return val, l.spend(n*int64(bits.Len64(uint64(n))), 0)
}

// limitFunc returns a template function that calls fn and spends its cost from the budgets:
// steps for the call and for the size of the arguments and result, since most functions do work in proportion to them, and bytes for the result.
// Functions whose cost isn't proportional to these sizes have an entry in templateFuncCosts, which is checked before the function is called,
// or in templateAccessFuncs.
// If isCallers is set, the function is one that the caller added, and the clock of the time limit stops while it runs,
// except while it resolves a template that shares the budget.
func (l *templateLimits) limitFunc(name string, fn any, isCallers bool) any {
	fv := reflect.ValueOf(fn)
	ft := fv.Type()
	cost := reflect.ValueOf(templateFuncCosts[name])
	unmeasured, isAccess := templateAccessFuncs[name]

	// The new function has the same signature, but always returns an error.
	in := make([]reflect.Type, ft.NumIn())
	for i := range in {
		in[i] = ft.In(i)
	}
	errType := reflect.TypeFor[error]()
	limited := reflect.FuncOf(in, []reflect.Type{ft.Out(0), errType}, ft.IsVariadic())

	call := func(fn reflect.Value, args []reflect.Value) []reflect.Value {
		if ft.IsVariadic() {
			return fn.CallSlice(args)
		}
		return fn.Call(args)
	}

	return reflect.MakeFunc(limited, func(args []reflect.Value) []reflect.Value {
		fail := func(err error) []reflect.Value {
			return []reflect.Value{reflect.Zero(ft.Out(0)), reflect.ValueOf(&err).Elem()}
		}

		// Spend the steps for the call and its arguments.
		var argSize int64
		for i, arg := range args {
			if slices.Contains(unmeasured, i) {
				continue
			}
			if err := addTemplateValueSize(arg, 0, &argSize, l.bytes); err != nil {
				return fail(err)
			}
		}
		if err := l.spend(templateCallSteps+argSize/templateBytesPerStep, 0); err != nil {
			return fail(err)
		}

		// Check the cost of functions that can cost far more than the size of their arguments, before they do the work.
		// The bytes are the largest size the result can have: they are not spent here, since the actual result is spent below.
		if cost.IsValid() {
			res := call(cost, args)
			if res[0].Int() > l.bytes {
				return fail(errTemplateBytes)
			}
			if err := l.spend(res[1].Int(), 0); err != nil {
				return fail(err)
			}
		}

		// Call the function. If it panics, text/template recovers and reports the panic as an error.
		if isCallers {
			l.budget.stopClock()
			defer l.budget.startClock()
		}
		res := call(fv, args)
		if len(res) == 2 && !res[1].IsNil() {
			return res
		}

		// Spend the result, unless the function returned one of its arguments, or part of one, which has been counted and takes no new memory.
		// This matters for functions like "set", which a template may call in a loop to build up a map.
		returnsArg := isAccess
		for _, arg := range args {
			if isSameTemplateValue(res[0], arg) {
				returnsArg = true
				break
			}
		}
		if !returnsArg {
			var size int64
			if err := addTemplateValueSize(res[0], 0, &size, l.bytes); err != nil {
				return fail(err)
			}
			if err := l.spend(size/templateBytesPerStep, size); err != nil {
				return fail(err)
			}
		}

		return []reflect.Value{res[0], reflect.Zero(errType)}
	}).Interface()
}

// templateLimitWriter is the writer that templateLimits.execute writes the output through. It spends the bytes written.
type templateLimitWriter struct {
	limits *templateLimits
	w      io.Writer
}

func (w *templateLimitWriter) Write(p []byte) (int, error) {
	if err := w.limits.spend(0, int64(len(p))); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}

// templateLimitError returns the limit that a failed template execution exceeded, or err itself if it failed for another reason.
// It removes the position and the names of the instrumentation that text/template adds to the error, which would only confuse.
func templateLimitError(err error) error {
	for _, limitErr := range []error{errTemplateSteps, errTemplateBytes, errTemplateDepth, errTemplateTime} {
		if errors.Is(err, limitErr) {
			return limitErr
		}
	}
	return err
}

// addTemplateValueSize adds an estimate of the memory that a template value takes up to size.
// It counts everything that is reachable through the value's lists and maps, and counts what is reachable several times each time,
// since that is how a function that prints, copies or serializes the value sees it.
// It does not look into structs: they come from the template's data or from functions, and a template can't build on them other than through lists and maps.
//
// It returns an error when size exceeds limit, which bounds the work of measuring a value that repeats a large value many times,
// and when lists and maps are nested deeper than templateMaxDepth, which is also how a value that contains itself is found.
func addTemplateValueSize(v reflect.Value, depth int, size *int64, limit int64) error {
	if !v.IsValid() {
		return nil
	}
	if depth > templateMaxDepth {
		return errTemplateDepth
	}

	*size += int64(v.Type().Size())
	switch v.Kind() {
	case reflect.String:
		*size += int64(v.Len())
	case reflect.Interface:
		if !v.IsNil() {
			return addTemplateValueSize(v.Elem(), depth, size, limit)
		}
	case reflect.Pointer:
		if !v.IsNil() {
			return addTemplateValueSize(v.Elem(), depth+1, size, limit)
		}
	case reflect.Slice, reflect.Array:
		if !hasTemplateValueContents(v.Type().Elem()) {
			// The elements have a fixed size, so there is no need to visit them. An array's elements are part of its own size.
			if v.Kind() == reflect.Slice {
				*size += int64(v.Len()) * int64(v.Type().Elem().Size())
			}
			break
		}
		for i := range v.Len() {
			if err := addTemplateValueSize(v.Index(i), depth+1, size, limit); err != nil {
				return err
			}
		}
	case reflect.Map:
		// Each entry takes some memory in addition to its key and value.
		const entrySize = 16
		if !hasTemplateValueContents(v.Type().Key()) && !hasTemplateValueContents(v.Type().Elem()) {
			*size += int64(v.Len()) * (entrySize + int64(v.Type().Key().Size()) + int64(v.Type().Elem().Size()))
			break
		}
		iter := v.MapRange()
		for iter.Next() {
			*size += entrySize
			if err := addTemplateValueSize(iter.Key(), depth+1, size, limit); err != nil {
				return err
			}
			if err := addTemplateValueSize(iter.Value(), depth+1, size, limit); err != nil {
				return err
			}
		}
	}

	if *size > limit {
		return errTemplateBytes
	}
	return nil
}

// hasTemplateValueContents reports whether addTemplateValueSize must visit values of the type, because their size is not fixed by the type.
func hasTemplateValueContents(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Map:
		return true
	case reflect.Array:
		return hasTemplateValueContents(t.Elem())
	default:
		return false
	}
}

// isSameTemplateValue reports whether a and b are the same map, list or pointer, as opposed to equal copies.
func isSameTemplateValue(a, b reflect.Value) bool {
	for a.Kind() == reflect.Interface && !a.IsNil() {
		a = a.Elem()
	}
	for b.Kind() == reflect.Interface && !b.IsNil() {
		b = b.Elem()
	}
	if a.Kind() != b.Kind() {
		return false
	}
	switch a.Kind() {
	case reflect.Map, reflect.Pointer:
		return a.Pointer() == b.Pointer()
	case reflect.Slice:
		return a.Len() == b.Len() && a.Pointer() == b.Pointer()
	default:
		return false
	}
}

// templateAccessFuncs are the template functions that get, set or remove one element of a list or map.
// They take the same time whatever the size of the list or map, and return the list or map itself or one of its elements.
// So limitFunc doesn't measure the list or map, nor the value that "set" stores, which would take time in proportion to their size on every call
// and fail templates that look up or build a large map in a loop; and it doesn't spend their result, which takes no new memory.
// The value is the positions of the arguments that are not measured. The keys are measured, since hashing a key takes time in proportion to its length.
var templateAccessFuncs = map[string][]int{
	"get":       {0},
	"hasKey":    {0},
	"set":       {0, 2},
	"unset":     {0},
	"first":     {0},
	"mustFirst": {0},
	"last":      {0},
	"mustLast":  {0},
}

// templateFuncCosts gives the cost of the template functions whose cost isn't proportional to the size of their arguments and result:
// functions that can return far more than they are given (such as "repeat"), and functions that do more than linear work (such as "uniq").
// An entry takes the same arguments as its function. It returns the largest size in bytes that the result can have,
// and the steps that the call takes in addition to those for its arguments and result.
//
// A function that is added to the func map needs an entry here if it has such a cost.
var templateFuncCosts = map[string]any{
	// Strings
	"repeat": func(count int, str string) (int64, int64) {
		return mulTemplateCost(int64(count), int64(len(str))), 0
	},
	"indent":  indentTemplateCost,
	"nindent": indentTemplateCost,
	"replace": func(old, repl, src string) (int64, int64) {
		if len(repl) <= len(old) {
			return 0, 0
		}
		// An empty old string matches before and after every character.
		matches := int64(len(src)) + 1
		if old != "" {
			matches = int64(len(src) / len(old))
		}
		return mulTemplateCost(matches, int64(len(repl))) + int64(len(src)), 0
	},
	"wrapWith": func(length int, sep, str string) (int64, int64) {
		return mulTemplateCost(int64(len(str))+1, int64(len(sep))) + int64(len(str)), 0
	},
	"join": func(sep string, list any) (int64, int64) {
		return mulTemplateCost(templateListLen(list), int64(len(sep))), 0
	},
	"printf": printfTemplateCost,
	"split": func(sep, str string) (int64, int64) {
		return splitTemplateCost(sep, str), 0
	},
	"splitList": func(sep, str string) (int64, int64) {
		return splitTemplateCost(sep, str), 0
	},
	"splitn": func(sep string, n int, str string) (int64, int64) {
		return splitTemplateCost(sep, str), 0
	},
	"fromJson":         fromJSONTemplateCost,
	"mustFromJson":     fromJSONTemplateCost,
	"toPrettyJson":     prettyJSONTemplateCost,
	"mustToPrettyJson": prettyJSONTemplateCost,

	// Dates in a time zone: these load the zone's rules from the system's time zone database on every call.
	"dateInZone": func(format string, date any, zone string) (int64, int64) {
		return 0, templateZoneSteps
	},
	"date_in_zone": func(format string, date any, zone string) (int64, int64) {
		return 0, templateZoneSteps
	},
	"htmlDateInZone": func(date any, zone string) (int64, int64) {
		return 0, templateZoneSteps
	},

	// Random strings
	"randAlphaNum": randTemplateCost,
	"randAlpha":    randTemplateCost,
	"randAscii":    randTemplateCost,
	"randNumeric":  randTemplateCost,
	"randBytes":    randTemplateCost,

	// Sequences of numbers
	"until": func(count int) (int64, int64) {
		return sequenceTemplateCost(0, int64(count), 1), 0
	},
	"untilStep": func(start, stop, step int) (int64, int64) {
		return sequenceTemplateCost(int64(start), int64(stop), int64(step)), 0
	},
	"seq": func(params ...int) (int64, int64) {
		switch len(params) {
		case 1:
			return sequenceTemplateCost(1, int64(params[0]), 1), 0
		case 2:
			return sequenceTemplateCost(int64(params[0]), int64(params[1]), 1), 0
		case 3:
			return sequenceTemplateCost(int64(params[0]), int64(params[2]), int64(params[1])), 0
		default:
			return 0, 0
		}
	},

	// Lists: these compare every element of one list with every element of another.
	"uniq": func(list any) (int64, int64) {
		return 0, compareTemplateSteps(list, list)
	},
	"mustUniq": func(list any) (int64, int64) {
		return 0, compareTemplateSteps(list, list)
	},
	"without": func(list any, omit ...any) (int64, int64) {
		return 0, compareTemplateSteps(list, omit)
	},
	"mustWithout": func(list any, omit ...any) (int64, int64) {
		return 0, compareTemplateSteps(list, omit)
	},

	// Regular expressions
	"regexMatch": func(regex, s string) (int64, int64) {
		return 0, regexTemplateSteps(regex, s)
	},
	"mustRegexMatch": func(regex, s string) (int64, int64) {
		return 0, regexTemplateSteps(regex, s)
	},
	"regexFind": func(regex, s string) (int64, int64) {
		return 0, regexTemplateSteps(regex, s)
	},
	"mustRegexFind": func(regex, s string) (int64, int64) {
		return 0, regexTemplateSteps(regex, s)
	},
	"regexFindAll": func(regex, s string, n int) (int64, int64) {
		return splitTemplateCost("", s), regexTemplateSteps(regex, s)
	},
	"mustRegexFindAll": func(regex, s string, n int) (int64, int64) {
		return splitTemplateCost("", s), regexTemplateSteps(regex, s)
	},
	"regexSplit": func(regex, s string, n int) (int64, int64) {
		return splitTemplateCost("", s), regexTemplateSteps(regex, s)
	},
	"mustRegexSplit": func(regex, s string, n int) (int64, int64) {
		return splitTemplateCost("", s), regexTemplateSteps(regex, s)
	},
	"regexReplaceAll":            regexReplaceTemplateCost,
	"mustRegexReplaceAll":        regexReplaceTemplateCost,
	"regexReplaceAllLiteral":     regexReplaceTemplateCost,
	"mustRegexReplaceAllLiteral": regexReplaceTemplateCost,
}

// indentTemplateCost is the cost of "indent" and "nindent", which add the indentation to every line.
func indentTemplateCost(spaces int, str string) (int64, int64) {
	lines := int64(strings.Count(str, "\n")) + 1
	return mulTemplateCost(lines, int64(spaces)) + int64(len(str)), 0
}

// printfTemplateCost is the cost of "printf". It goes through the verbs of the format as fmt does, and adds up the largest text that each one can print.
// A verb's text can be much larger than its argument:
// an explicit argument index, such as in "%[1]s%[1]s", lets any number of verbs print the same argument,
// the width and precision pad every element of a list or map to up to ten million characters,
// and some verbs print a value at several times its size, such as "% #x" for a string or "%f" for a large float.
func printfTemplateCost(format string, args ...any) (int64, int64) {
	sizes := make([]printfArgSize, len(args))
	for i, arg := range args {
		sizes[i].add(reflect.ValueOf(arg), 0)
	}

	// The parsing follows fmt's doPrintf, so that each verb is matched with the argument that fmt prints for it.
	size := int64(len(format))
	argNum := 0
	reordered, goodArgNum := false, true
	// argIndex parses an explicit argument index at format[i:], such as "[2]", and reports whether there was one.
	argIndex := func(i int) (int, bool) {
		if i >= len(format) || format[i] != '[' {
			return i, false
		}
		reordered = true
		end := strings.IndexByte(format[i:], ']')
		if len(format)-i < 3 || end < 0 {
			goodArgNum = false
			return i + 1, false
		}
		n, isNum, numEnd := printfNumber(format, i+1, i+end)
		if !isNum || numEnd != i+end {
			goodArgNum = false
			return i + end + 1, false
		}
		if n < 1 || n > len(args) {
			goodArgNum = false
		} else {
			argNum = n - 1
		}
		return i + end + 1, true
	}
	// argWidth takes a width or precision from the next argument, for "*".
	argWidth := func() int64 {
		if argNum >= len(args) {
			return 0
		}
		var n int64
		switch v := reflect.ValueOf(args[argNum]); {
		case v.CanInt():
			n = v.Int()
		case v.CanUint():
			n = int64(min(v.Uint(), printfMaxArgWidth))
		}
		argNum++
		if n < -printfMaxArgWidth || n > printfMaxArgWidth {
			return 0
		}
		return max(n, -n)
	}

	for i := 0; i < len(format); {
		if format[i] != '%' {
			i++
			continue
		}
		i++
		goodArgNum = true
		sharp := false
		for i < len(format) && strings.IndexByte("#0+- ", format[i]) >= 0 {
			sharp = sharp || format[i] == '#'
			i++
		}

		var pad int64
		var afterIndex bool
		i, afterIndex = argIndex(i)
		if i < len(format) && format[i] == '*' {
			i++
			pad += argWidth()
			afterIndex = false
		} else {
			width, isNum, next := printfNumber(format, i, len(format))
			i = next
			pad += int64(width)
			if afterIndex && isNum {
				goodArgNum = false
			}
		}
		if i+1 < len(format) && format[i] == '.' {
			i++
			if afterIndex {
				goodArgNum = false
			}
			i, afterIndex = argIndex(i)
			if i < len(format) && format[i] == '*' {
				i++
				pad += argWidth()
				afterIndex = false
			} else {
				prec, _, next := printfNumber(format, i, len(format))
				i = next
				pad += int64(prec)
			}
		}
		if !afterIndex {
			i, _ = argIndex(i)
		}
		if i >= len(format) {
			break
		}
		verb, n := utf8.DecodeRuneInString(format[i:])
		i += n
		if verb == 'w' {
			verb = 'v' // Sprintf prints "%w" like "%v".
		}

		switch {
		case verb == '%':
		case !goodArgNum || argNum >= len(args):
			size += 32 // An error such as "%!d(MISSING)".
		default:
			size = min(size+sizes[argNum].printed(verb, sharp, pad), templateCostMax)
			argNum++
		}
	}

	// Unless the format uses explicit argument indexes, fmt prints the arguments that are left after the text, such as "%!(EXTRA int=1)".
	if !reordered {
		for i := argNum; i < len(args); i++ {
			size = min(size+sizes[i].printed('v', false, 0), templateCostMax)
		}
	}
	return size, 0
}

// printfMaxArgWidth is the largest width or precision that fmt takes from an argument, for "*".
const printfMaxArgWidth = 1_000_000

// printfNumber parses a width, precision or argument index at s[start:end] as fmt does.
// fmt stops at a number of more than a million and skips the rest of the format, but only after adding a digit,
// so a number in the format can be up to about ten million.
func printfNumber(s string, start, end int) (num int, isNum bool, next int) {
	for next = start; next < end && '0' <= s[next] && s[next] <= '9'; next++ {
		if num > 1_000_000 {
			return 0, false, end
		}
		num = num*10 + int(s[next]-'0')
		isNum = true
	}
	return num, isNum, next
}

// printfArgSize sums up the parts of a printf argument that determine how large the text that a verb prints for it can be.
type printfArgSize struct {
	// Strings, and their total length.
	strings, stringBytes int64
	// Byte slices, and their total length. Some verbs print them like strings, others print every byte as a number.
	byteSlices, byteSliceBytes int64
	// Numbers, booleans and nil values.
	scalars int64
	// Floats that a verb can print with hundreds of digits: with "%f", or always if they have their own formatting.
	floats, wideFloats int64
	// Structs and pointers to them, which print their fields or what their String method returns, such as a time.
	// Each counts as a fixed size, and as one element per field.
	others, otherBytes, otherElems int64
	// Lists and maps, which add brackets, separators and, for "%#v", the names of their types.
	containers int64
}

// add adds a value to the sums. The value has been measured by addTemplateValueSize before, which bounds its depth.
func (s *printfArgSize) add(v reflect.Value, depth int) {
	if !v.IsValid() || depth > templateMaxDepth {
		s.scalars++
		return
	}
	if v.Kind() != reflect.Interface && v.Kind() != reflect.Pointer && hasPrintMethods(v.Type()) {
		if v.Kind() == reflect.Float32 || v.Kind() == reflect.Float64 {
			s.wideFloats++
		} else {
			s.addOther(v)
		}
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			s.scalars++
			return
		}
		s.add(v.Elem(), depth)
	case reflect.Pointer:
		switch {
		case v.IsNil():
			s.scalars++
		case hasPrintMethods(v.Type()):
			s.addOther(v)
		case depth == 0:
			// fmt prints what a pointer argument points to, such as "&{...}" or "&[...]", and other pointers as addresses.
			s.add(v.Elem(), depth+1)
		default:
			s.scalars++
		}
	case reflect.String:
		s.strings++
		s.stringBytes += int64(v.Len())
	case reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		s.floats++
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			s.byteSlices++
			s.byteSliceBytes += int64(v.Len())
			return
		}
		s.containers++
		for i := range v.Len() {
			s.add(v.Index(i), depth+1)
		}
	case reflect.Map:
		s.containers++
		iter := v.MapRange()
		for iter.Next() {
			s.add(iter.Key(), depth+1)
			s.add(iter.Value(), depth+1)
		}
	case reflect.Struct:
		s.addOther(v)
	default:
		s.scalars++
	}
}

func (s *printfArgSize) addOther(v reflect.Value) {
	s.others++
	s.otherBytes += 2*int64(v.Type().Size()) + 128
	s.otherElems++
	if v.Kind() == reflect.Struct {
		s.otherElems += int64(v.NumField())
	}
}

// hasPrintMethods reports whether fmt gets the text of values of the type from their own methods, such as a time's String method.
func hasPrintMethods(t reflect.Type) bool {
	if t.NumMethod() == 0 {
		return false
	}
	return slices.ContainsFunc(printMethodsTypes, t.Implements)
}

var printMethodsTypes = []reflect.Type{
	reflect.TypeFor[fmt.Formatter](),
	reflect.TypeFor[fmt.Stringer](),
	reflect.TypeFor[fmt.GoStringer](),
	reflect.TypeFor[error](),
}

// printed returns the largest text that a verb with the given flag and padding can print for the argument.
func (s *printfArgSize) printed(verb rune, sharp bool, pad int64) int64 {
	// Most verbs print a string as it is or with a short error around it, such as "%!d(string=...)".
	// "% #x" prints five characters for every byte, and quoting prints up to four, such as "\x00".
	stringFactor := int64(1)
	switch {
	case verb == 'x' || verb == 'X':
		stringFactor = 5
	case verb == 'q' || verb == 'v' && sharp:
		stringFactor = 4
	}
	// A number or boolean prints at most 80 characters, such as a 64-bit integer in binary with "%b", or an error around a complex number.
	// A float prints up to 700 with "%f", such as 1e308 and its decimals, twice for a complex number.
	const scalarSize, wideFloatSize = 80, 700
	floatSize := int64(scalarSize)
	if verb == 'f' || verb == 'F' {
		floatSize = wideFloatSize
	}

	size := stringFactor*s.stringBytes + 32*s.strings +
		scalarSize*s.scalars + floatSize*s.floats + wideFloatSize*s.wideFloats +
		s.otherBytes + 64*s.containers
	elems := s.strings + s.scalars + s.floats + s.wideFloats + s.otherElems
	if verb == 's' || verb == 'q' || verb == 'x' || verb == 'X' {
		size += stringFactor*s.byteSliceBytes + 32*s.byteSlices
		elems += s.byteSlices
	} else {
		size += scalarSize*s.byteSliceBytes + 64*s.byteSlices
		elems += s.byteSliceBytes
	}
	return min(size+mulTemplateCost(pad, elems+1), templateCostMax)
}

// splitTemplateCost is the cost of functions that split a string. Every part takes memory in addition to its characters,
// so the result is much larger than the string if the parts are short.
func splitTemplateCost(sep, str string) int64 {
	const partSize = 64
	parts := int64(len(str)) + 1
	if sep != "" {
		parts = int64(len(str)/len(sep)) + 1
	}
	return mulTemplateCost(parts, partSize)
}

// fromJSONTemplateCost is the cost of parsing JSON. The parsed value is much larger than a JSON string of short values, such as "[{},{},{}]".
func fromJSONTemplateCost(str string) (int64, int64) {
	const sizePerChar = 24
	return mulTemplateCost(int64(len(str)), sizePerChar), 0
}

// randTemplateCost is the cost of the functions that return a random string of the given length.
func randTemplateCost(count int) (int64, int64) {
	const sizePerChar = 8
	return mulTemplateCost(int64(count), sizePerChar), 0
}

// sequenceTemplateCost is the size of the result of "until", "untilStep" and "seq", which return the numbers from start to stop.
func sequenceTemplateCost(start, stop, step int64) int64 {
	// The functions loop without end if their arithmetic overflows, so numbers anywhere near that are not accepted.
	const maxNumber = 1 << 53
	for _, n := range []int64{start, stop, step} {
		if n > maxNumber || n < -maxNumber {
			return templateCostMax
		}
	}
	if step == 0 {
		return 0
	}
	count := (stop-start)/step + 1
	if count < 0 {
		count = -count
	}
	// "seq" returns the numbers as a string after collecting them in a list.
	const sizePerNumber = 32
	return mulTemplateCost(count+1, sizePerNumber)
}

// prettyJSONTemplateCost is the cost of serializing a value as indented JSON, which repeats the indentation for every element.
func prettyJSONTemplateCost(val any) (int64, int64) {
	// A value's elements are nested up to templateMaxDepth deep and indented by two spaces per level, and an element's own size is at least 8.
	const sizePerSize = 2 * templateMaxDepth / 8
	return mulTemplateCost(templateValueSize(val), sizePerSize), 0
}

// compareTemplateSteps returns the steps that it takes to compare every element of one list with every element of another.
// Comparing two elements takes time in proportion to the size of the smaller one.
func compareTemplateSteps(a, b any) int64 {
	steps := mulTemplateCost(templateListLen(a), templateValueSize(b)) + mulTemplateCost(templateListLen(b), templateValueSize(a))
	return steps / templateBytesPerStep
}

// templateValueSize returns the size of a value that addTemplateValueSize has accepted before.
func templateValueSize(val any) int64 {
	var size int64
	_ = addTemplateValueSize(reflect.ValueOf(val), 0, &size, math.MaxInt64)
	return size
}

// regexReplaceTemplateCost is the cost of the functions that replace the matches of a regular expression.
// A match can be empty, so there can be one before and after every character, and the replacement can repeat the match.
func regexReplaceTemplateCost(regex, s, repl string) (int64, int64) {
	size := mulTemplateCost(int64(len(s))+1, 2*int64(len(repl))+1)
	return size, regexTemplateSteps(regex, s)
}

// regexTemplateSteps returns the steps that it takes to compile a regular expression and match it against a string.
// Matching takes time in proportion to the size of the string times the size of the compiled expression,
// and a short expression compiles to a large one if it repeats a part a number of times, such as "(a{1000}b{1000}){2}".
func regexTemplateSteps(regex, s string) int64 {
	re, err := syntax.Parse(regex, syntax.Perl)
	if err != nil {
		// The function fails or returns nothing.
		return 0
	}
	size := regexTemplateSize(re)
	return size + mulTemplateCost(size, int64(len(s)))/templateBytesPerStep
}

// regexTemplateSize returns an estimate of the size of a compiled regular expression.
func regexTemplateSize(re *syntax.Regexp) int64 {
	size := int64(1 + len(re.Rune))
	for _, sub := range re.Sub {
		size += regexTemplateSize(sub)
	}
	if re.Op == syntax.OpRepeat {
		// The parser limits the repeat counts, so this can't overflow.
		size *= int64(max(re.Min, re.Max, 1))
	}
	return size
}

// templateListLen returns the number of elements in a value that a template function takes as a list.
func templateListLen(list any) int64 {
	v := reflect.ValueOf(list)
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		return int64(v.Len())
	default:
		return 1
	}
}

// templateCostMax is the largest cost that mulTemplateCost returns. It exceeds every budget, and leaves room to add costs without overflowing.
const templateCostMax = math.MaxInt64 / 8

// mulTemplateCost multiplies two factors of a cost. A negative factor counts as zero, and the result is at most templateCostMax.
func mulTemplateCost(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > templateCostMax/b {
		return templateCostMax
	}
	return a * b
}
