package exportcmd

import (
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/spf13/cobra"
)

// ExportCmd groups the commands that export a project's resources in other formats.
func ExportCmd(ch *cmdutil.Helper) *cobra.Command {
	exportCmd := &cobra.Command{
		Use:   "export",
		Short: "Export project resources in other formats",
	}
	exportCmd.AddCommand(OssieCmd(ch))
	return exportCmd
}
