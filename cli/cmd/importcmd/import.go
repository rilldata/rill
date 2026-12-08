package importcmd

import (
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/spf13/cobra"
)

// ImportCmd returns the `rill import` command, which generates Rill files from semantic models defined in other tools.
func ImportCmd(ch *cmdutil.Helper) *cobra.Command {
	importCmd := &cobra.Command{
		Use:   "import",
		Short: "Generate metrics views from semantic models defined in other tools (preview)",
	}
	importCmd.AddCommand(OssieCmd(ch))
	return importCmd
}
