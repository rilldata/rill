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
// Its keys mean the same as in the report of `rill import ossie`, so one reader works for both.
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

			format := ossie.FormatYAML
			if strings.EqualFold(filepath.Ext(output), ".json") {
				format = ossie.FormatJSON
			}

			// Determine the project like `rill query` does.
			if len(args) > 0 {
				project = args[0]
			}
			if !local && project == "" {
				if !ch.Interactive {
					return fmt.Errorf("set --project to target a Rill Cloud project, or use --local to target a locally running Rill project")
				}
				if cmdutil.IsLocalRillRunning(cmd.Context()) {
					local = true
				} else {
					var err error
					project, err = ch.InferProjectName(cmd.Context(), path, "set --project to target a Rill Cloud project, or use --local to target a locally running Rill project")
					if err != nil {
						return err
					}
				}
			}
			if local && !cmdutil.IsLocalRillRunning(cmd.Context()) {
				return fmt.Errorf("could not connect to a local Rill project on http://localhost:9009 (run `rill start` to start the project, then retry the export)")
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

			issues := make([]ossie.Issue, len(res.Issues))
			counts := map[ossie.Severity]int{ossie.SeverityError: 0, ossie.SeverityWarning: 0, ossie.SeverityInfo: 0}
			for i, is := range res.Issues {
				issues[i] = ossie.Issue{Code: ossie.Code(is.Code), Severity: ossie.Severity(is.Severity), Path: is.Path, Action: ossie.Action(is.Action), Message: is.Message}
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
