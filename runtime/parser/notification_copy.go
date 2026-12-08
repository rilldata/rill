package parser

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"
	"time"

	"github.com/Masterminds/sprig/v3"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// NotificationKind is a kind of notification that a notification template has copy for.
type NotificationKind string

const (
	NotificationKindReport NotificationKind = "report"
	NotificationKindAlert  NotificationKind = "alert"
)

// notificationCopyVariables lists the variables available in the copy of each kind of notification.
var notificationCopyVariables = map[NotificationKind][]string{
	NotificationKindReport: {".report.name", ".report.type", ".report.format", ".report.attached"},
	NotificationKindAlert:  {".alert.name", ".alert.triggered", ".alert.recovered", ".alert.failed", ".alert.ai"},
}

// notificationCopyCommonVariables lists the variables available in the copy of every kind of notification.
var notificationCopyCommonVariables = []string{
	".dashboard.name",
	".run_date",
	".run_time",
	".message",
	".channel",
	".recipient.email",
	".recipient.name",
	".owner.name",
	".owner.email",
	".project.name",
}

// notificationCopyFuncNames are the template functions available in notification copy.
// They don't read files, the network or project variables.
var notificationCopyFuncNames = []string{"upper", "lower", "title", "trunc", "default", "trim", "replace", "contains"}

// notificationCopyFuncs returns the template functions available in notification copy.
func notificationCopyFuncs() template.FuncMap {
	sprigFuncs := sprig.TxtFuncMap()
	funcs := template.FuncMap{
		// Formats a time with a Go layout in the time's own location, which is the report's or alert's time zone for .run_time.
		// (Sprig's "date" converts to the server's local time zone.)
		"date": func(layout string, t time.Time) string {
			return t.Format(layout)
		},
	}
	for _, name := range notificationCopyFuncNames {
		funcs[name] = sprigFuncs[name]
	}
	return funcs
}

// NotificationCopyVariables returns the variables available in the copy for the given kinds of notification.
func NotificationCopyVariables(kinds ...NotificationKind) []string {
	var res []string
	for _, k := range kinds {
		res = append(res, notificationCopyVariables[k]...)
	}
	return append(res, notificationCopyCommonVariables...)
}

// ValidateNotificationCopy checks that a copy template parses and only uses the variables of the given kinds of notification.
// It rejects project variables (".env") and the full template data ("." or "$"), as for report properties.
func ValidateNotificationCopy(tmpl string, kinds ...NotificationKind) error {
	t, err := template.New("").Funcs(notificationCopyFuncs()).Parse(tmpl)
	if err != nil {
		return cleanNotificationCopyError(err)
	}

	allowed := make(map[string]bool)
	for _, v := range NotificationCopyVariables(kinds...) {
		// Allow the variable and its parents, such as ".report" for ".report.name".
		for path := v; path != ""; path = path[:max(strings.LastIndex(path, "."), 0)] {
			allowed[path] = true
		}
	}

	for _, tt := range t.Templates() {
		if tt.Tree == nil || tt.Root == nil {
			continue
		}
		if tt.Name() != "" {
			return errors.New(`copy can't define templates ("define" and "block" aren't supported)`)
		}
		err := checkNotificationCopyNode(tt.Root, true, allowed, kinds)
		if err != nil {
			return err
		}
	}
	return nil
}

// checkNotificationCopyNode checks the variables that a template node reads.
// dotIsRoot is true when "." refers to the root template data; "range" and "with" rebind it in their bodies.
func checkNotificationCopyNode(node parse.Node, dotIsRoot bool, allowed map[string]bool, kinds []NotificationKind) error {
	switch n := node.(type) {
	case *parse.FieldNode:
		if dotIsRoot {
			return checkNotificationCopyVariable("."+strings.Join(n.Ident, "."), allowed, kinds)
		}
	case *parse.VariableNode:
		if n.Ident[0] == "$" {
			if len(n.Ident) == 1 {
				return errors.New(`copy can't use the full template data ("$"); use a variable such as {{ .report.name }}`)
			}
			return checkNotificationCopyVariable("."+strings.Join(n.Ident[1:], "."), allowed, kinds)
		}
	case *parse.DotNode:
		if dotIsRoot {
			return errors.New(`copy can't use the full template data ("."); use a variable such as {{ .report.name }}`)
		}
	case *parse.ChainNode:
		return checkNotificationCopyNode(n.Node, dotIsRoot, allowed, kinds)
	case *parse.ListNode:
		for _, ln := range n.Nodes {
			if err := checkNotificationCopyNode(ln, dotIsRoot, allowed, kinds); err != nil {
				return err
			}
		}
	case *parse.ActionNode:
		return checkNotificationCopyNode(n.Pipe, dotIsRoot, allowed, kinds)
	case *parse.PipeNode:
		for _, cmd := range n.Cmds {
			if err := checkNotificationCopyNode(cmd, dotIsRoot, allowed, kinds); err != nil {
				return err
			}
		}
	case *parse.CommandNode:
		for _, arg := range n.Args {
			if err := checkNotificationCopyNode(arg, dotIsRoot, allowed, kinds); err != nil {
				return err
			}
		}
	case *parse.IfNode:
		return checkNotificationCopyBranch(&n.BranchNode, dotIsRoot, dotIsRoot, allowed, kinds)
	case *parse.RangeNode:
		return checkNotificationCopyBranch(&n.BranchNode, dotIsRoot, false, allowed, kinds)
	case *parse.WithNode:
		return checkNotificationCopyBranch(&n.BranchNode, dotIsRoot, false, allowed, kinds)
	case *parse.TemplateNode:
		return errors.New(`copy can't call templates ("template" isn't supported)`)
	}
	return nil
}

// checkNotificationCopyBranch checks an if, range or with node.
// bodyDotIsRoot says whether "." still refers to the root template data inside the body; the else body always keeps the outer ".".
func checkNotificationCopyBranch(n *parse.BranchNode, dotIsRoot, bodyDotIsRoot bool, allowed map[string]bool, kinds []NotificationKind) error {
	if err := checkNotificationCopyNode(n.Pipe, dotIsRoot, allowed, kinds); err != nil {
		return err
	}
	if n.List != nil {
		if err := checkNotificationCopyNode(n.List, bodyDotIsRoot, allowed, kinds); err != nil {
			return err
		}
	}
	if n.ElseList != nil {
		return checkNotificationCopyNode(n.ElseList, dotIsRoot, allowed, kinds)
	}
	return nil
}

// checkNotificationCopyVariable checks a variable path such as ".report.name".
func checkNotificationCopyVariable(path string, allowed map[string]bool, kinds []NotificationKind) error {
	if allowed[path] {
		return nil
	}
	if path == ".env" || strings.HasPrefix(path, ".env.") || path == ".vars" || strings.HasPrefix(path, ".vars.") {
		return fmt.Errorf("copy can't use project variables (%q)", path)
	}
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}
	return fmt.Errorf("unknown variable %q in %s copy; available variables: %s", path, strings.Join(names, " and "), strings.Join(NotificationCopyVariables(kinds...), ", "))
}

// cleanNotificationCopyError removes the template name prefix from a template error.
func cleanNotificationCopyError(err error) error {
	msg := strings.TrimPrefix(err.Error(), "template: ")
	msg = strings.TrimPrefix(msg, ":")
	return errors.New(msg)
}

// NotificationCopyData holds the values of the variables available in notification copy.
type NotificationCopyData struct {
	Kind   NotificationKind
	Report NotificationCopyReport // For reports
	Alert  NotificationCopyAlert  // For alerts
	// DashboardName is the display name of the dashboard the notification opens.
	DashboardName string
	// RunTime is the report's or alert's execution time, in its time zone.
	RunTime time.Time
	// Message is a note from the person who scheduled the report or alert.
	Message        string
	Channel        string // "email" or "slack"
	RecipientEmail string
	RecipientName  string
	OwnerName      string
	OwnerEmail     string
	ProjectName    string
}

// NotificationCopyReport holds the report variables of notification copy.
type NotificationCopyReport struct {
	Name     string
	Type     string // "export", "pdf" or "ai"
	Format   string // "CSV", "Excel", "Parquet" or "PDF"
	Attached bool
}

// NotificationCopyAlert holds the alert variables of notification copy.
type NotificationCopyAlert struct {
	Name      string
	Triggered bool
	Recovered bool
	Failed    bool // The alert's check errored.
	AI        bool
}

// DefaultNotificationCopy returns Rill's standard copy for a kind of notification.
// Templated emails use it for the copy keys a template leaves out.
func DefaultNotificationCopy(kind NotificationKind) *runtimev1.NotificationTemplateCopy {
	if kind == NotificationKindAlert {
		const when = `{{ date "January 2, 2006 at 15:04 MST" .run_time }}`
		return &runtimev1.NotificationTemplateCopy{
			Subject:    `{{ if .alert.recovered }}Recovered: {{ else if .alert.failed }}Error: {{ end }}{{ .alert.name }}`,
			Title:      `{{ .alert.name }}`,
			Body:       `{{ if .alert.recovered }}The alert recovered on **` + when + `**.{{ else if .alert.failed }}The alert failed to evaluate on **` + when + `**.{{ else }}Your alert triggered on **` + when + `**.{{ end }}`,
			OpenButton: `{{ if .alert.ai }}View full analysis{{ else }}Open in browser{{ end }}`,
		}
	}
	return &runtimev1.NotificationTemplateCopy{
		Subject:        `{{ .report.name }} · {{ .run_date }}`,
		Title:          `{{ .report.name }}`,
		Body:           `Your report for **{{ .run_date }}** is ready.{{ if .report.attached }} The {{ .report.format }} file is attached.{{ end }}`,
		OpenButton:     `{{ if eq .report.type "ai" }}View full analysis{{ else }}Open in browser{{ end }}`,
		DownloadButton: `Download {{ .report.format }} file`,
	}
}

// NotificationRunDateLayout is the layout of the ".run_date" variable.
const NotificationRunDateLayout = "January 2, 2006"

// ResolveNotificationCopy resolves a copy template with the given data.
// If markdown is true, text values are escaped so they can't add Markdown formatting or links to the result.
func ResolveNotificationCopy(tmpl string, data *NotificationCopyData, markdown bool) (string, error) {
	if !strings.Contains(tmpl, "{{") {
		return tmpl, nil
	}

	t, err := template.New("").Funcs(notificationCopyFuncs()).Option("missingkey=error").Parse(tmpl)
	if err != nil {
		return "", cleanNotificationCopyError(err)
	}

	str := func(s string) string { return s }
	if markdown {
		str = EscapeNotificationMarkdown
	}

	vars := map[string]any{
		"dashboard": map[string]any{"name": str(data.DashboardName)},
		"run_date":  data.RunTime.Format(NotificationRunDateLayout),
		"run_time":  data.RunTime,
		"message":   str(data.Message),
		"channel":   data.Channel,
		"recipient": map[string]any{"email": str(data.RecipientEmail), "name": str(data.RecipientName)},
		"owner":     map[string]any{"email": str(data.OwnerEmail), "name": str(data.OwnerName)},
		"project":   map[string]any{"name": str(data.ProjectName)},
	}
	switch data.Kind {
	case NotificationKindReport:
		vars["report"] = map[string]any{
			"name":     str(data.Report.Name),
			"type":     data.Report.Type,
			"format":   data.Report.Format,
			"attached": data.Report.Attached,
		}
	case NotificationKindAlert:
		vars["alert"] = map[string]any{
			"name":      str(data.Alert.Name),
			"triggered": data.Alert.Triggered,
			"recovered": data.Alert.Recovered,
			"failed":    data.Alert.Failed,
			"ai":        data.Alert.AI,
		}
	}

	buf := &bytes.Buffer{}
	if err := t.Execute(buf, vars); err != nil {
		return "", cleanNotificationCopyError(err)
	}
	return buf.String(), nil
}

// notificationMarkdownSpecialChars are the characters that EscapeNotificationMarkdown escapes.
var notificationMarkdownSpecialChars = []rune{'\\', '*', '_', '[', ']', '`', '-'}

// EscapeNotificationMarkdown escapes the characters that format text, start links or start list items in the Markdown subset of notification templates.
// Line breaks become spaces, so a value can't start a paragraph or list item.
func EscapeNotificationMarkdown(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\r' {
			b.WriteRune(' ')
			continue
		}
		if slices.Contains(notificationMarkdownSpecialChars, r) {
			b.WriteRune('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
