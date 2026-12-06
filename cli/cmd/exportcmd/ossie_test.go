package exportcmd_test

import (
	"bytes"
	"testing"

	"github.com/fatih/color"
	"github.com/rilldata/rill/cli/cmd"
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/rilldata/rill/cli/pkg/version"
	"github.com/stretchr/testify/require"
)

// TestOssieErrorsGoToStderr checks that the error the root command prints stays out of stdout,
// which carries the document: otherwise `rill export ossie > doc.yaml` would append it to the document.
func TestOssieErrorsGoToStderr(t *testing.T) {
	// The printer writes messages to color.Output, which is stdout, unless a command overrides it.
	var stdout bytes.Buffer
	prev := color.Output
	color.Output = &stdout
	t.Cleanup(func() { color.Output = prev })

	ch, err := cmdutil.NewHelper(version.Version{}, t.TempDir())
	require.NoError(t, err)
	ch.Interactive = false

	var out, errOut bytes.Buffer
	root := cmd.RootCmd(ch)
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs([]string{"export", "ossie"})
	code := cmd.HandleExecuteError(ch, root.ExecuteContext(t.Context()))

	require.Equal(t, 1, code)
	require.Empty(t, stdout.String())
	require.Empty(t, out.String())
	require.Contains(t, errOut.String(), "Error: set --project to target a Rill Cloud project")
}
