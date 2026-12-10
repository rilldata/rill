package semantic

import (
	"github.com/rilldata/rill/cli/cmd/semantic/exportcmd"
	"github.com/rilldata/rill/cli/cmd/semantic/importcmd"
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/spf13/cobra"
)

// SemanticCmd returns the `rill semantic` command, which moves semantic models between Rill and other tools.
func SemanticCmd(ch *cmdutil.Helper) *cobra.Command {
	semanticCmd := &cobra.Command{
		Use:   "semantic",
		Short: "Import and export semantic models in other formats (preview)",
	}
	semanticCmd.AddCommand(importcmd.ImportCmd(ch))
	semanticCmd.AddCommand(exportcmd.ExportCmd(ch))
	return semanticCmd
}
