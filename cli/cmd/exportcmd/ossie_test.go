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
// otherwise `rill export ossie > doc.yaml` would append it to the document.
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
	}{
		{"no project", nil, "set --project to target a Rill Cloud project, or use --local to target a locally running Rill project"},
		{"extra arguments", []string{"sales", "returns"}, "accepts at most one project, received 2 arguments"},
		{"report replaces the document", []string{"sales", "-o", filepath.Join(dir, "doc.json"), "--report", filepath.Join(dir, "sub", "..", "doc.json")}, "--report would overwrite the document; write the report to another file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout.Reset()
			ch, err := cmdutil.NewHelper(version.Version{}, t.TempDir())
			require.NoError(t, err)
			ch.Interactive = false

			var out, errOut bytes.Buffer
			root := cmd.RootCmd(ch)
			root.SetOut(&out)
			root.SetErr(&errOut)
			root.SetArgs(append([]string{"export", "ossie"}, c.args...))
			code := cmd.HandleExecuteError(ch, root.ExecuteContext(t.Context()))

			require.Equal(t, 1, code)
			require.Empty(t, stdout.String())
			require.Empty(t, out.String())
			require.Equal(t, "Error: "+c.err+"\n", errOut.String())
		})
	}
	require.NoFileExists(t, filepath.Join(dir, "doc.json"))
}
