package cmd

import (
	"fmt"
	"io"
	"os/exec"
	"testing"

	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/rilldata/rill/cli/pkg/dotrill"
	"github.com/rilldata/rill/cli/pkg/version"
	"github.com/stretchr/testify/require"
)

// TestHandleExecuteErrorSubprocess checks that a failed subprocess fails the CLI with exit code 1, not with the subprocess's exit code.
func TestHandleExecuteErrorSubprocess(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, dotrill.New(home).Set(dotrill.ConfigFilename, dotrill.AnalyticsEnabledConfigKey, "false"))
	ch, err := cmdutil.NewHelper(version.Version{}, home)
	require.NoError(t, err)
	defer ch.Close()
	ch.Printer.OverrideHumanOutput(io.Discard)

	err = exec.Command("sh", "-c", "exit 3").Run()
	require.Equal(t, 1, HandleExecuteError(ch, fmt.Errorf("failed to run: %w", err)))
}
