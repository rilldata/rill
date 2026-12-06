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

// exitError is an error with the exit code the CLI returns for it.
// cmd.HandleExecuteError reads the code through the ExitCode method.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func (e *exitError) Unwrap() error { return e.err }

func (e *exitError) ExitCode() int { return e.code }
