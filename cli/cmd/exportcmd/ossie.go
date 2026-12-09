package exportcmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rilldata/rill/cli/pkg/cmdutil"
	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/ossie"
	"github.com/spf13/cobra"
)

var ossieLong = `Export metrics views as an Apache Ossie (Incubating) semantic model document (preview).

Each metrics view becomes one dataset of the document.
Settings that Ossie cannot express are kept in a versioned RILL extension, and security policies are never exported.
Every export is validated against the Ossie schema of the requested version.

The command reports what it could not map exactly and exits with an error if anything is reported as an error.
Use --strict to treat warnings as errors, and --report to save the full report as JSON.
`

// ossieReport is the JSON written by --report.
// Its document, ossie_version, issues, summary and failed keys are shared with the report of `rill import ossie --format json`.
type ossieReport struct {
	// Document is the path of the written document, or "-" for stdout.
	Document     string        `json:"document"`
	OssieVersion string        `json:"ossie_version"`
	Issues       []ossie.Issue `json:"issues"`
	// Summary counts the issues by severity.
	Summary map[ossie.Severity]int `json:"summary"`
	// Failed is true when the command exits with an error because of the issues.
	Failed bool `json:"failed"`
}

// OssieCmd exports metrics views as an Ossie document.
func OssieCmd(ch *cmdutil.Helper) *cobra.Command {
	var project, path, branch, version, name, output, report string
	var metricsViews []string
	var local, strict bool

	ossieCmd := &cobra.Command{
		Use:   "ossie [<project>]",
		Short: "Export metrics views as an Ossie semantic model (preview)",
		Long:  ossieLong,
		Example: `  # Export every metrics view of a Rill Cloud project
  rill export ossie my-project -o sales.ossie.yaml

  # Export one metrics view of a locally running project as Ossie 0.1.1, for Snowflake
  rill export ossie --local --metrics-view orders --ossie-version 0.1.1 -o orders.ossie.yaml`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Stdout only carries the document, so that it can be piped or redirected to a file.
			// Messages go to stderr, including the error the root command prints when this returns one.
			ch.Printer.OverrideHumanOutput(cmd.ErrOrStderr())

			// Validate the inputs before exporting anything.
			// The argument count is checked here rather than with cobra.Args, which runs before the override above.
			if len(args) > 1 {
				return fmt.Errorf("accepts at most one project, received %d arguments", len(args))
			}
			if output != "" && report != "" {
				o, errO := filepath.Abs(output)
				r, errR := filepath.Abs(report)
				same := errO == nil && errR == nil && o == r
				if fo, err := os.Stat(output); err == nil {
					if fr, err := os.Stat(report); err == nil && os.SameFile(fo, fr) {
						same = true
					}
				}
				if same {
					return fmt.Errorf("--report would overwrite the document; write the report to another file")
				}
			}

			format := runtimev1.ExportMetricsViewsOssieRequest_FORMAT_YAML
			if strings.EqualFold(filepath.Ext(output), ".json") {
				format = runtimev1.ExportMetricsViewsOssieRequest_FORMAT_JSON
			}

			if len(args) > 0 {
				project = args[0]
			}
			var err error
			project, local, err = ch.ResolveRuntimeTarget(cmd.Context(), project, path, local)
			if err != nil {
				return err
			}

			rt, instanceID, err := ch.OpenRuntimeClient(cmd.Context(), ch.Org, project, branch, local)
			if err != nil {
				return fmt.Errorf("failed to connect to runtime: %w", err)
			}
			defer rt.Close()

			res, err := rt.RuntimeServiceClient.ExportMetricsViewsOssie(cmd.Context(), &runtimev1.ExportMetricsViewsOssieRequest{
				InstanceId:   instanceID,
				MetricsViews: metricsViews,
				OssieVersion: version,
				ModelName:    name,
				Format:       format,
				Strict:       strict,
			})
			if err != nil {
				return fmt.Errorf("failed to export: %w", err)
			}

			// The document goes to stdout unless -o is set; everything else goes to stderr, so stdout can be piped.
			if output == "" {
				if _, err := fmt.Fprint(cmd.OutOrStdout(), res.Document); err != nil {
					return err
				}
			} else if err := os.WriteFile(output, []byte(res.Document), 0o644); err != nil {
				return fmt.Errorf("failed to write the document: %w", err)
			}

			// The API names severities and actions as the ossie package does, upper-cased and prefixed, such as SEVERITY_ERROR for "error".
			issues := make([]ossie.Issue, len(res.Issues))
			counts := map[ossie.Severity]int{ossie.SeverityError: 0, ossie.SeverityWarning: 0, ossie.SeverityInfo: 0}
			for i, is := range res.Issues {
				issues[i] = ossie.Issue{
					Code:     ossie.Code(is.Code),
					Severity: ossie.Severity(strings.ToLower(strings.TrimPrefix(is.Severity.String(), "SEVERITY_"))),
					Path:     is.Path,
					Action:   ossie.Action(strings.ToLower(strings.TrimPrefix(is.Action.String(), "ACTION_"))),
					Message:  is.Message,
				}
				counts[issues[i].Severity]++
			}
			if report != "" {
				doc := output
				if doc == "" {
					doc = "-"
				}
				data, err := json.MarshalIndent(ossieReport{Document: doc, OssieVersion: version, Issues: issues, Summary: counts, Failed: counts[ossie.SeverityError] > 0}, "", "  ")
				if err != nil {
					return err
				}
				if err := os.WriteFile(report, append(data, '\n'), 0o644); err != nil {
					return fmt.Errorf("failed to write the report: %w", err)
				}
			}

			// Info issues only confirm what was mapped, so only warnings and errors are printed.
			errOut := cmd.ErrOrStderr()
			for _, is := range issues {
				if is.Severity != ossie.SeverityInfo {
					fmt.Fprintf(errOut, "%s %s %s: %s\n", is.Severity, is.Code, is.Path, is.Message)
				}
			}
			fmt.Fprintf(errOut, "Exported as Ossie %s with %d errors, %d warnings and %d info issues.\n", version, counts[ossie.SeverityError], counts[ossie.SeverityWarning], counts[ossie.SeverityInfo])
			if output != "" {
				fmt.Fprintf(errOut, "Wrote %s.\n", output)
			}
			if counts[ossie.SeverityError] > 0 {
				return fmt.Errorf("the export has %d errors", counts[ossie.SeverityError])
			}
			return nil
		},
	}

	// Project flags
	ossieCmd.PersistentFlags().StringVar(&ch.Org, "org", ch.Org, "Organization Name")
	ossieCmd.Flags().StringVar(&project, "project", "", "Project name")
	ossieCmd.Flags().StringVar(&path, "path", ".", "Project directory")
	ossieCmd.Flags().StringVar(&branch, "branch", "", "Target deployment by Git branch (default: primary deployment)")
	ossieCmd.Flags().BoolVar(&local, "local", false, "Target local runtime instead of Rill Cloud")

	// Export flags
	ossieCmd.Flags().StringSliceVar(&metricsViews, "metrics-view", nil, "Metrics view to export; repeat for several (default: all valid metrics views)")
	ossieCmd.Flags().StringVar(&version, "ossie-version", ossie.SpecVersion, fmt.Sprintf("Ossie version of the document: %s or %s", ossie.SpecVersion, ossie.Version011))
	ossieCmd.Flags().StringVar(&name, "name", "", "Name of the semantic model (default: the metrics view's name when --metrics-view names one, the project's name otherwise)")
	ossieCmd.Flags().StringVarP(&output, "output", "o", "", "File to write the document to, as JSON if it ends in .json (default: YAML on stdout)")
	ossieCmd.Flags().BoolVar(&strict, "strict", false, "Treat warnings as errors, including settings that only the RILL extension can carry")
	ossieCmd.Flags().StringVar(&report, "report", "", "File to write the full issue report to, as JSON")

	return ossieCmd
}
