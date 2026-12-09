package exportcmd_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/fatih/color"
	"github.com/rilldata/rill/cli/cmd"
	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/rilldata/rill/cli/pkg/version"
	"github.com/stretchr/testify/require"
)

// TestOssieErrorsGoToStderr checks that usage errors are reported before anything is exported,
// and that the error the root command prints stays out of stdout, which carries the document:
// otherwise `rill semantic export ossie > doc.yaml` would append it to the document.
func TestOssieErrorsGoToStderr(t *testing.T) {
	// The printer writes messages to color.Output, which is stdout, unless a command overrides it.
	var stdout bytes.Buffer
	prev := color.Output
	color.Output = &stdout
	t.Cleanup(func() { color.Output = prev })

	dir := t.TempDir()
	cases := []struct {
		name string
		args []string
		err  string
		// noLocal is set when the case expects no local project: the command targets one when it runs.
		noLocal bool
	}{
		{"no project", nil, "set --project to target a Rill Cloud project, or use --local to target a locally running Rill project", true},
		{"extra arguments", []string{"sales", "returns"}, "accepts at most one project, received 2 arguments", false},
		{"report and document on stdout", []string{"sales", "--format", "json"}, "--format json requires -o, because it prints the report on stdout", false},
		{"unsupported format", []string{"sales", "-o", filepath.Join(dir, "doc.json"), "--format", "csv"}, "--format csv is not supported; use human or json", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.noLocal && cmdutil.IsLocalRillRunning(t.Context()) {
				t.Skip("a local Rill project is running on port 9009")
			}
			stdout.Reset()
			ch, err := cmdutil.NewHelper(version.Version{}, t.TempDir())
			require.NoError(t, err)
			ch.Interactive = false

			var out, errOut bytes.Buffer
			root := cmd.RootCmd(ch)
			root.SetOut(&out)
			root.SetErr(&errOut)
			root.SetArgs(append([]string{"semantic", "export", "ossie"}, c.args...))
			code := cmd.HandleExecuteError(ch, root.ExecuteContext(t.Context()))

			require.Equal(t, 1, code)
			require.Empty(t, stdout.String())
			require.Empty(t, out.String())
			require.Equal(t, "Error: "+c.err+"\n", errOut.String())
		})
	}
	require.NoFileExists(t, filepath.Join(dir, "doc.json"))
}
