package importcmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/rilldata/rill/cli/pkg/printer"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/parser"
	"github.com/rilldata/rill/runtime/pkg/ossie"
	"github.com/rilldata/rill/runtime/semanticimport"
	"github.com/spf13/cobra"
)

const ossieLong = `Generate Rill metrics views from an Apache Ossie semantic model document (YAML or JSON).
Ossie 0.1.x, 0.2.0.dev0 and 0.3.x documents are supported.
This command is in preview until Ossie 0.3.0 is released.

Each dataset becomes one metrics view in --out, a directory relative to the project (by default metrics/ossie/ followed by the semantic model's name).
Every element of the document is reported as kept, approximated, lost or refused; --report writes the full report as JSON.
The command runs offline. Run "rill validate" afterwards to check the generated expressions against your data.

Generated files start with a "Code generated" header.
Running the command again updates them and deletes the ones the semantic model no longer generates.
Other files at the same paths are conflicts, handled by --on-conflict.
Name the document *.ossie.yaml to keep it in the project: the parser skips such files.

Exit codes:
  0  The import is clean.
  1  The document has errors, lost or refused elements whose codes are not in --allow (any warning with --strict),
     conflicts, or, with --check, generated files that differ from the project. Files are still written unless --check is set or there are conflicts.
  2  Usage errors, such as an unknown flag, a missing document or an unknown connector.`

const ossieExample = `  # Generate metrics views in metrics/ossie/<semantic model>/
  rill import ossie sales.ossie.yaml

  # Target a Snowflake connector and keep the full report
  rill import ossie sales.ossie.yaml --connector snowflake --report ossie-report.json

  # In CI: fail if the generated files are out of date
  rill import ossie sales.ossie.yaml --check`

var (
	// prefixRegex matches characters that keep a metrics view name a valid identifier.
	prefixRegex = regexp.MustCompile(`^[A-Za-z0-9_]*$`)
	// tokenRegex matches issue codes and dialect tokens.
	tokenRegex = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// ossieOptions are the flags of `rill import ossie`.
type ossieOptions struct {
	path          string
	connector     string
	model         string
	out           string
	prefix        string
	sourceDialect string
	timeseries    string
	check         bool
	report        string
	strict        bool
	allow         []string
	onConflict    string
}

// OssieCmd returns the `rill import ossie` command.
func OssieCmd(ch *cmdutil.Helper) *cobra.Command {
	opts := &ossieOptions{}
	ossieCmd := &cobra.Command{
		Use:     "ossie <file>",
		Short:   "Generate metrics views from an Apache Ossie document (preview)",
		Long:    ossieLong,
		Example: ossieExample,
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return usageError("expected one Ossie document, got %d arguments", len(args))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runOssie(cmd.Context(), ch, args[0], opts)
		},
	}
	ossieCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &cmdutil.ExitCodeError{Code: 2, Err: err}
	})

	flags := ossieCmd.Flags()
	flags.StringVar(&opts.path, "path", ".", "Project directory")
	flags.StringVar(&opts.connector, "connector", "", "Connector of the generated metrics views (default: the project's OLAP connector)")
	flags.StringVar(&opts.model, "model", "", "Semantic model to import, when the document has several")
	flags.StringVar(&opts.out, "out", "", "Output directory, relative to the project (default: metrics/ossie/<semantic model>)")
	flags.StringVar(&opts.prefix, "prefix", "", "Prefix for the names of the generated metrics views")
	flags.StringVar(&opts.sourceDialect, "source-dialect", "", "Dialect of expressions labelled ANSI_SQL, for producers that mislabel warehouse SQL (e.g. SNOWFLAKE)")
	flags.StringVar(&opts.timeseries, "timeseries", "", "Field to use as the time dimension of every metrics view that has it")
	flags.BoolVar(&opts.check, "check", false, "Write nothing; exit 1 if any generated file would change or be deleted")
	flags.StringVar(&opts.report, "report", "", `Write the full issue report as JSON to this file ("-" for stdout, with the summary on stderr)`)
	flags.BoolVar(&opts.strict, "strict", false, "Fail on any warning")
	flags.StringSliceVar(&opts.allow, "allow", nil, "Issue codes that never fail the import (comma-separated)")
	flags.StringVar(&opts.onConflict, "on-conflict", string(semanticimport.ConflictFail), "What to do with existing files that were not generated from this semantic model: fail, replace or skip")

	return ossieCmd
}

// ossieReport is the JSON report of `rill import ossie`.
// Its first three keys are shared with the report of `rill export ossie`.
type ossieReport struct {
	// Document is the document's path relative to the project, with forward slashes.
	Document string `json:"document"`
	// OssieVersion is the version the document declares.
	OssieVersion string        `json:"ossie_version"`
	Issues       []ossie.Issue `json:"issues"`
	SHA256       string        `json:"sha256"`
	Producer     string        `json:"producer"`
	Model        string        `json:"model"`
	// Files lists the planned change to every file, sorted by path.
	Files   []semanticimport.Change `json:"files"`
	Summary ossieSummary            `json:"summary"`
	// Failed is true when the command exits with code 1.
	Failed bool `json:"failed"`
}

// ossieSummary counts issues by severity.
type ossieSummary struct {
	Error   int `json:"error"`
	Warning int `json:"warning"`
	Info    int `json:"info"`
}

func runOssie(ctx context.Context, ch *cmdutil.Helper, file string, opts *ossieOptions) error {
	// Check the flags before reading anything.
	policy := semanticimport.ConflictPolicy(opts.onConflict)
	switch policy {
	case semanticimport.ConflictFail, semanticimport.ConflictReplace, semanticimport.ConflictSkip:
	default:
		return usageError("--on-conflict must be fail, replace or skip, not %q", opts.onConflict)
	}
	if !prefixRegex.MatchString(opts.prefix) {
		return usageError("--prefix may only contain letters, digits and underscores")
	}
	sourceDialect := strings.ToUpper(opts.sourceDialect)
	if sourceDialect != "" && !tokenRegex.MatchString(sourceDialect) {
		return usageError("--source-dialect must be a dialect token such as SNOWFLAKE, not %q", opts.sourceDialect)
	}
	allow := make(map[ossie.Code]bool)
	for _, code := range opts.allow {
		code = strings.ToUpper(strings.TrimSpace(code))
		if code == "" {
			continue
		}
		if !tokenRegex.MatchString(code) {
			return usageError("--allow takes issue codes such as RELATIONSHIP_NOT_APPLIED, not %q", code)
		}
		allow[ossie.Code(code)] = true
	}
	if ch.Printer.Format != printer.FormatHuman && ch.Printer.Format != printer.FormatJSON {
		return usageError("--format %s is not supported; use human or json", ch.Printer.Format)
	}
	// "--report -" prints the report on stdout as --format json does, so the summary for people goes to stderr.
	if opts.report == "-" {
		ch.Printer.Format = printer.FormatJSON
		ch.Printer.OverrideHumanOutput(os.Stderr)
	}

	projectDir, err := filepath.Abs(opts.path)
	if err != nil {
		return usageError("invalid --path: %w", err)
	}
	if !cmdutil.HasRillProject(projectDir) {
		return usageError("%s is not a Rill project (it has no rill.yaml); pass the project directory with --path", opts.path)
	}

	// Read the document. Its path relative to the project is recorded in every generated file.
	absFile, err := filepath.Abs(file)
	if err != nil {
		return usageError("invalid document path: %w", err)
	}
	data, err := readDocument(absFile)
	if err != nil {
		return usageError("%w", err)
	}
	source, err := filepath.Rel(projectDir, absFile)
	if err != nil {
		return usageError("invalid document path: %w", err)
	}
	source = filepath.ToSlash(source)
	if strings.ContainsAny(source, "\r\n") || strings.Contains(source, "{{") {
		return usageError("the document's path may not contain line breaks or {{")
	}

	// The report is written last, also under --check, so it must not overwrite the document or a file the import plans.
	var reportFile string
	if opts.report != "" && opts.report != "-" {
		reportFile, err = filepath.Abs(opts.report)
		if err != nil {
			return usageError("invalid --report: %w", err)
		}
	}
	overwrittenByReport := func(file string) bool {
		if reportFile == "" {
			return false
		}
		if file == reportFile {
			return true
		}
		a, errA := os.Stat(file)
		b, errB := os.Stat(reportFile)
		return errA == nil && errB == nil && os.SameFile(a, b)
	}
	if overwrittenByReport(absFile) {
		return usageError("--report would overwrite the document; write the report to another file")
	}

	// Parse the project offline: its connectors decide the target dialect, and its metrics views hold names the import may not reuse.
	repo, instanceID, err := cmdutil.RepoForProjectPath(projectDir)
	if err != nil {
		return err
	}
	proj, err := parser.Parse(ctx, repo, instanceID, "dev", "duckdb", false)
	if err != nil {
		return fmt.Errorf("failed to parse the project: %w", err)
	}

	// Resolve the target engine's dialect from the connector's driver.
	resolveDriver, olapConnector := connectorDrivers(proj)
	target := opts.connector
	if target == "" {
		target = olapConnector
	}
	driver, ok := resolveDriver(target)
	if !ok && opts.connector != "" {
		return usageError("unknown connector %q: define it in the project or pass a driver name such as duckdb or snowflake", opts.connector)
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	doc := ossie.Parse(data, &ossie.ParseOptions{Model: opts.model, SourceDialect: sourceDialect})
	generatorVersion := ch.Version.Number
	if generatorVersion == "" {
		generatorVersion = "dev"
	}
	m, issues := semanticimport.FromOssie(doc, &semanticimport.OssieOptions{
		Source:    source,
		SHA256:    hash,
		Connector: opts.connector,
		Dialect:   semanticimport.DialectForDriver(driver),
		ConnectorDialect: func(connector string) string {
			driver, _ := resolveDriver(connector)
			return semanticimport.DialectForDriver(driver)
		},
		Timeseries:       opts.timeseries,
		Prefix:           opts.prefix,
		GeneratorVersion: generatorVersion,
	})

	rep := &ossieReport{
		Document:     source,
		OssieVersion: doc.DeclaredVersion,
		Issues:       issues,
		SHA256:       hash,
		Producer:     string(doc.Producer),
		Files:        []semanticimport.Change{},
	}
	if rep.Issues == nil {
		rep.Issues = []ossie.Issue{}
	}
	if doc.Model != nil {
		rep.Model = doc.Model.Name
	}

	// Plan the files, and write them unless checking or there are conflicts.
	// Nothing is planned for an unreadable document, so its earlier output is left alone.
	var out string
	var conflicts, drift int
	var taken []string
	if m != nil {
		out, err = outputDir(projectDir, opts.out, m.Name)
		if err != nil {
			return err
		}
		p := semanticimport.Provenance{Command: semanticimport.OssieCommand, Source: source, SHA256: hash, Model: m.Name}
		files, err := semanticimport.Files(m, out, p)
		if err != nil {
			return err
		}
		changes, err := semanticimport.Plan(projectDir, out, p, files, policy)
		if err != nil {
			return err
		}
		if changes != nil {
			rep.Files = changes
		}
		for _, c := range rep.Files {
			if overwrittenByReport(filepath.Join(projectDir, filepath.FromSlash(c.Path))) {
				return usageError("--report would overwrite %s, which the import writes; write the report to another file", c.Path)
			}
		}
		// Metrics view and explore names are unique across the project,
		// so a generated view, or the explore that the RILL extension defines inline, may not take the name of one defined in a file that the import does not write.
		planned := make(map[string]bool, len(rep.Files))
		for _, c := range rep.Files {
			planned["/"+c.Path] = true
		}
		for _, mv := range m.MetricsViews {
			names := []parser.ResourceName{{Kind: parser.ResourceKindMetricsView, Name: mv.Name}}
			if e, ok := mv.Extra["explore"].(map[string]any); ok && e["skip"] != true {
				name, _ := e["name"].(string)
				if name == "" {
					name = mv.Name
				}
				names = append(names, parser.ResourceName{Kind: parser.ResourceKindExplore, Name: name})
			}
			for _, n := range names {
				r, ok := proj.Resources[n.Normalized()]
				if ok && !slices.ContainsFunc(r.Paths, func(p string) bool { return planned[p] }) {
					kind := "metrics view"
					if n.Kind == parser.ResourceKindExplore {
						kind = "explore"
					}
					taken = append(taken, fmt.Sprintf("%s %q in %s", kind, n.Name, strings.TrimPrefix(r.Paths[0], "/")))
				}
			}
		}
		for _, c := range rep.Files {
			if c.Action == semanticimport.ChangeConflict {
				conflicts++
			}
			if c.Drift() {
				drift++
			}
		}
		if !opts.check && conflicts == 0 && len(taken) == 0 {
			if err := semanticimport.Apply(projectDir, files, rep.Files); err != nil {
				return err
			}
		}
	}

	// Apply the exit policy.
	var failing int
	for i := range rep.Issues {
		switch rep.Issues[i].Severity {
		case ossie.SeverityError:
			rep.Summary.Error++
		case ossie.SeverityWarning:
			rep.Summary.Warning++
		default:
			rep.Summary.Info++
		}
		if fails(&rep.Issues[i], opts.strict, allow) {
			failing++
		}
	}
	var reasons []string
	if failing > 0 {
		reasons = append(reasons, plural(failing, "issue fails", "issues fail")+" the import")
	}
	if m == nil {
		reasons = append(reasons, "the document could not be imported")
	}
	if conflicts > 0 {
		reasons = append(reasons, plural(conflicts, "file was", "files were")+" not generated from this semantic model; nothing was written (see --on-conflict)")
	}
	if len(taken) > 0 {
		reasons = append(reasons, fmt.Sprintf("%s already used by another file (%s); nothing was written (choose other names with --prefix)", plural(len(taken), "name is", "names are"), strings.Join(taken, ", ")))
	}
	if opts.check && drift > 0 {
		reasons = append(reasons, plural(drift, "generated file differs", "generated files differ")+" from the project; run without --check to update")
	}
	rep.Failed = len(reasons) > 0

	if err := writeReport(ch, opts.report, rep); err != nil {
		return err
	}
	if ch.Printer.Format == printer.FormatJSON {
		ch.Printer.PrintData(rep)
	}
	if ch.Printer.Format == printer.FormatHuman || opts.report == "-" {
		printOssieReport(ch, rep, out, opts, allow)
	}
	if rep.Failed {
		return &cmdutil.ExitCodeError{Code: 1, Err: errors.New(strings.Join(reasons, "; "))}
	}
	return nil
}

// readDocument reads a document, refusing anything larger than ossie.MaxDocumentSize.
func readDocument(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, ossie.MaxDocumentSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > ossie.MaxDocumentSize {
		return nil, fmt.Errorf("%s is larger than %d MB", file, ossie.MaxDocumentSize>>20)
	}
	return data, nil
}

// connectorDrivers returns a function that resolves a connector name to its driver in a parsed project, and the project's OLAP connector.
// A name that the project does not define resolves to itself when it is a driver name, as in Rill projects.
func connectorDrivers(p *parser.Parser) (func(string) (string, bool), string) {
	// Connectors are declared in rill.yaml or in connector files; files take precedence, as in the runtime.
	defined := make(map[string]string)
	if p.RillYAML != nil {
		for _, c := range p.RillYAML.Connectors {
			defined[c.Name] = c.Type
		}
	}
	for n, r := range p.Resources {
		if n.Kind == parser.ResourceKindConnector && r.ConnectorSpec != nil {
			defined[n.Name] = r.ConnectorSpec.Driver
		}
	}
	olap := "duckdb"
	if p.RillYAML != nil && p.RillYAML.OLAPConnector != "" {
		olap = p.RillYAML.OLAPConnector
	}
	resolve := func(name string) (string, bool) {
		if driver, ok := defined[name]; ok {
			return driver, true
		}
		if _, ok := drivers.Connectors[name]; ok || semanticimport.DialectForDriver(name) != "" {
			return name, true
		}
		return "", false
	}
	return resolve, olap
}

// outputDir returns the output directory relative to the project, with forward slashes.
func outputDir(projectDir, out, model string) (string, error) {
	if out == "" {
		return path.Join("metrics", "ossie", model), nil
	}
	abs := out
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(projectDir, abs)
	}
	rel, err := filepath.Rel(projectDir, filepath.Clean(abs))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", usageError("--out must be a directory inside the project")
	}
	return filepath.ToSlash(rel), nil
}

// fails reports whether an issue fails the import:
// every error, and warnings that lose or refuse an element (every warning with strict).
// Codes in allow never fail it.
func fails(i *ossie.Issue, strict bool, allow map[ossie.Code]bool) bool {
	if allow[i.Code] {
		return false
	}
	switch i.Severity {
	case ossie.SeverityError:
		return true
	case ossie.SeverityWarning:
		return strict || i.Action == ossie.ActionLost || i.Action == ossie.ActionRefused
	}
	return false
}

// writeReport writes the JSON report to file. The report for "-" is printed on stdout with the command's data instead.
func writeReport(ch *cmdutil.Helper, file string, rep *ossieReport) error {
	if file == "" || file == "-" {
		return nil
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return fmt.Errorf("failed to write the report: %w", err)
	}
	ch.Printf("Wrote the report to %s\n", file)
	return nil
}

// printOssieReport prints errors, warnings and file changes for people.
// Info issues are only counted; the JSON report has all of them.
func printOssieReport(ch *cmdutil.Helper, rep *ossieReport, out string, opts *ossieOptions, allow map[ossie.Code]bool) {
	model := ""
	if rep.Model != "" {
		model = fmt.Sprintf(", model %q", rep.Model)
	}
	version := ""
	if rep.OssieVersion != "" {
		version = " " + rep.OssieVersion
	}
	ch.PrintfBold("Ossie%s document %s%s\n\n", version, rep.Document, model)

	shown := 0
	modelHint := false
	for i := range rep.Issues {
		is := &rep.Issues[i]
		if is.Severity == ossie.SeverityInfo {
			continue
		}
		shown++
		modelHint = modelHint || is.Code == ossie.CodeModelNotSelected
		p := is.Path
		if p == "" {
			p = "(document)"
		}
		line := fmt.Sprintf("  %-7s %-12s %s %s: %s", is.Severity, is.Action, is.Code, p, is.Message)
		switch {
		case allow[is.Code]:
			ch.Printf("%s (allowed)\n", line)
		case fails(is, opts.strict, allow):
			ch.PrintfError("%s\n", line)
		default:
			ch.PrintfWarn("%s\n", line)
		}
	}
	if modelHint {
		ch.Println("  Select a model with --model.")
	}
	if shown > 0 {
		ch.Println()
	}

	if out != "" {
		if opts.check {
			ch.Printf("Files in %s (--check: nothing written):\n", out)
		} else {
			ch.Printf("Files in %s:\n", out)
		}
		for _, c := range rep.Files {
			ch.Printf("  %-9s %s\n", c.Action, c.Path)
		}
		if len(rep.Files) == 0 {
			ch.Printf("  (none)\n")
		}
		ch.Println()
	}

	ch.Printf("%s, %s and %s.\n", plural(rep.Summary.Error, "error", "errors"), plural(rep.Summary.Warning, "warning", "warnings"), plural(rep.Summary.Info, "info issue", "info issues"))
	if !rep.Failed {
		ch.PrintfSuccess("Import is clean.\n")
	}
}

func usageError(format string, args ...any) error {
	return &cmdutil.ExitCodeError{Code: 2, Err: fmt.Errorf(format, args...)}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
