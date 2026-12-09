package exportcmd

import (
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/spf13/cobra"
)

// ExportCmd returns the `rill semantic export` command, which exports metrics views as semantic models for other tools.
func ExportCmd(ch *cmdutil.Helper) *cobra.Command {
	exportCmd := &cobra.Command{
		Use:   "export",
		Short: "Export metrics views as semantic models for other tools",
	}
	exportCmd.AddCommand(OssieCmd(ch))
	return exportCmd
}
