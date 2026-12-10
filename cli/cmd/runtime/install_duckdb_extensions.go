package runtime

import (
	"fmt"
	"os"

	"github.com/rilldata/rill/cli/pkg/cmdutil"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/duckdb"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// InstallDuckDBExtensionsCmd adds a CLI command that forces DuckDB to install all required extensions.
// It's used to pre-hydrate the extensions cache in Docker images.
func InstallDuckDBExtensionsCmd(ch *cmdutil.Helper) *cobra.Command {
	installCmd := &cobra.Command{
		Use: "install-duckdb-extensions",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Open DuckDB the way the runtime opens it in hosted environments, so that it installs the same extensions.
			// That requires a storage client scoped to an instance and connector.
			dir, err := os.MkdirTemp("", "rill-install-duckdb-extensions")
			if err != nil {
				return err
			}
			defer os.RemoveAll(dir)
			st := storage.MustNew(dir, nil).WithPrefix("default", "duckdb")
			cfg := map[string]any{"dsn": ":memory:"} // In-memory
			// Log warnings, so that the reason for an extension that fails to install is in the build's output.
			logger, err := zap.NewDevelopment(zap.IncreaseLevel(zap.WarnLevel))
			if err != nil {
				return err
			}
			h, err := drivers.Open(cmd.Context(), "duckdb", "duckdb", "default", cfg, st, activity.NewNoopClient(), logger)
			if err != nil {
				return fmt.Errorf("failed to open ephemeral duckdb: %w", err)
			}
			// The handle skips the extensions it loads for restricted access when they fail to install, so check that all of them did.
			err = duckdb.InstallRestrictedExtensions(logger)
			if err != nil {
				return err
			}
			err = h.Migrate(cmd.Context())
			if err != nil {
				return fmt.Errorf("failed to migrate ephemeral duckdb: %w", err)
			}
			err = h.Close()
			if err != nil {
				return fmt.Errorf("failed to close ephemeral duckdb: %w", err)
			}
			return nil
		},
	}

	return installCmd
}
