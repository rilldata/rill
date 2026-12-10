package runtime_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	_ "github.com/rilldata/rill/runtime/drivers/s3"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestAcquireHandle(t *testing.T) {
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			`rill.yaml`: `
display_name: Hello world
description: This project says hello to the world

connectors:
- name: my-s3
  type: s3
  defaults:
    AWS_ACCESS_KEY_ID: us-east-1
    aws_secret_access_key: xxxx

vars:
  foo: bar
  allow_host_access: false
`,
		},
		Variables: map[string]string{
			"aws_secret_access_key": "yyyy",
		},
	})
	ctx := context.Background()

	handle, _, err := rt.AcquireHandle(ctx, id, "my-s3")
	require.NoError(t, err)
	config := handle.Config()
	require.True(t, config["aws_access_key_id"].(string) == "us-east-1")
	require.True(t, config["allow_host_access"].(bool))
}

func TestConnectorConfigInstanceConnectorDriver(t *testing.T) {
	rt, id := testruntime.NewInstance(t)
	ctx := t.Context()

	// A project connector can change the driver of a connector configured on the instance (e.g. connectors/duckdb.yaml using MotherDuck).
	err := rt.UpdateInstanceConnector(ctx, id, "duckdb", &runtimev1.ConnectorSpec{Driver: "motherduck"})
	require.NoError(t, err)
	cfg, err := rt.ConnectorConfig(ctx, id, "duckdb")
	require.NoError(t, err)
	require.Equal(t, "motherduck", cfg.Driver)

	// But it can't change the driver of connectors serving the instance's roles.
	for _, name := range []string{"repo", "catalog"} {
		err = rt.UpdateInstanceConnector(ctx, id, name, &runtimev1.ConnectorSpec{
			Driver:     "local_file",
			Properties: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": "/"})),
		})
		require.NoError(t, err)
		_, err = rt.ConnectorConfig(ctx, id, name)
		require.ErrorContains(t, err, "cannot change its driver")
	}

	// A role served by an implicit connector (here the admin connector) accepts its own driver.
	err = rt.UpdateInstanceConnector(ctx, id, "noop_admin", &runtimev1.ConnectorSpec{Driver: "noop_admin"})
	require.NoError(t, err)
	_, release, err := rt.Admin(ctx, id)
	require.NoError(t, err)
	release()

	// A project connector can add properties to a connector configured on the instance.
	err = rt.UpdateInstanceConnector(ctx, id, "duckdb", &runtimev1.ConnectorSpec{
		Driver:     "duckdb",
		Properties: testruntime.Must(structpb.NewStruct(map[string]any{"log_queries": true})),
	})
	require.NoError(t, err)
	cfg, err = rt.ConnectorConfig(ctx, id, "duckdb")
	require.NoError(t, err)
	require.Equal(t, "duckdb", cfg.Driver)
	require.Equal(t, true, cfg.Resolve()["log_queries"])

	// A project connector without a driver keeps the instance connector's driver.
	err = rt.UpdateInstanceConnector(ctx, id, "catalog", &runtimev1.ConnectorSpec{})
	require.NoError(t, err)
	cfg, err = rt.ConnectorConfig(ctx, id, "catalog")
	require.NoError(t, err)
	require.Equal(t, "sqlite", cfg.Driver)
}

func TestFileConnectorsRootedInRepo(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o644))

	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		DisableHostAccess: true,
		Files: map[string]string{
			"connectors/my_files.yaml":    fmt.Sprintf("type: connector\ndriver: local_file\ndsn: %q\n", outside),
			"connectors/other_files.yaml": fmt.Sprintf("type: connector\ndriver: file\ndsn: %q\n", outside),
			"connectors/local_file.yaml":  fmt.Sprintf("type: connector\ndriver: file\ndsn: %q\n", outside),
			"data/ok.csv":                 "a\n1\n",
		},
	})
	ctx := t.Context()

	repo, release, err := rt.Repo(ctx, id)
	require.NoError(t, err)
	root, err := repo.Root(ctx)
	require.NoError(t, err)
	release()

	for _, name := range []string{"my_files", "other_files", "local_file"} {
		t.Run(name, func(t *testing.T) {
			h, release, err := rt.AcquireHandle(ctx, id, name)
			require.NoError(t, err)
			defer release()
			require.Equal(t, root, h.Config()["dsn"])

			fs, ok := h.AsFileStore()
			require.True(t, ok)
			_, _, err = fs.FilePaths(ctx, map[string]any{"path": secret})
			require.ErrorContains(t, err, "outside repo root")
			paths, _, err := fs.FilePaths(ctx, map[string]any{"path": "data/ok.csv"})
			require.NoError(t, err)
			require.Equal(t, []string{filepath.Join(root, "data", "ok.csv")}, paths)
		})
	}

	// Instance connectors keep their DSN.
	inst, err := rt.Instance(ctx, id)
	require.NoError(t, err)
	inst.Connectors = append(inst.Connectors, &runtimev1.Connector{
		Name:   "trusted_files",
		Type:   "file",
		Config: testruntime.Must(structpb.NewStruct(map[string]any{"DSN": outside})),
	})
	require.NoError(t, rt.EditInstance(ctx, inst, false))
	cfg, err := rt.ConnectorConfig(ctx, id, "trusted_files")
	require.NoError(t, err)
	require.Equal(t, outside, cfg.Resolve()["dsn"])

	// With host access, named connectors keep their own root, but the implicit "local_file" connector stays rooted in the repo.
	rt, id = testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		Files: map[string]string{
			"connectors/my_files.yaml":   fmt.Sprintf("type: connector\ndriver: local_file\ndsn: %q\n", outside),
			"connectors/local_file.yaml": fmt.Sprintf("type: connector\ndriver: file\ndsn: %q\n", outside),
		},
	})
	cfg, err = rt.ConnectorConfig(ctx, id, "my_files")
	require.NoError(t, err)
	require.Equal(t, outside, cfg.Resolve()["dsn"])
	cfg, err = rt.ConnectorConfig(ctx, id, "local_file")
	require.NoError(t, err)
	require.NotEqual(t, outside, cfg.Resolve()["dsn"])
}

func TestConnectorNameStaysInInstanceStorage(t *testing.T) {
	rt, id := testruntime.NewInstance(t)
	ctx := t.Context()

	// Create a directory for another instance next to this instance's data directory.
	instanceDir, err := rt.DataDir(id)
	require.NoError(t, err)
	victim := filepath.Join(filepath.Dir(instanceDir), "other-instance", "duckdb", "keep.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(victim), 0o755))
	require.NoError(t, os.WriteFile(victim, []byte("keep"), 0o644))

	// The parser rejects such names, so add the connector to the instance directly.
	for _, name := range []string{"..", "../other-instance"} {
		err = rt.UpdateInstanceConnector(ctx, id, name, &runtimev1.ConnectorSpec{Driver: "duckdb"})
		require.NoError(t, err)
		_, _, err = rt.AcquireHandle(ctx, id, name)
		require.ErrorContains(t, err, "invalid path segment")
		require.FileExists(t, victim)
	}
}

func TestSQLiteConnectorRequiresHostAccess(t *testing.T) {
	for _, allowHostAccess := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow_host_access=%t", allowHostAccess), func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "planted.db")
			rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
				DisableHostAccess: !allowHostAccess,
				Files: map[string]string{
					"connectors/lite.yaml": fmt.Sprintf("type: connector\ndriver: sqlite\ndsn: %q\n", dbPath),
				},
			})
			ctx := t.Context()

			_, release, err := rt.AcquireHandle(ctx, id, "lite")
			if allowHostAccess {
				require.NoError(t, err)
				release()
				require.FileExists(t, dbPath)
				return
			}
			require.ErrorContains(t, err, "host access")
			require.NoFileExists(t, dbPath)

			// Overriding the driver of an instance connector doesn't make it trusted.
			err = rt.UpdateInstanceConnector(ctx, id, "duckdb", &runtimev1.ConnectorSpec{
				Driver:     "sqlite",
				Properties: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": dbPath})),
			})
			require.NoError(t, err)
			_, err = rt.ConnectorConfig(ctx, id, "duckdb")
			require.ErrorContains(t, err, "host access")

			// An instance SQLite connector stays trusted whatever the case of its DSN key.
			inst, err := rt.Instance(ctx, id)
			require.NoError(t, err)
			inst.Connectors = append(inst.Connectors, &runtimev1.Connector{
				Name:   "trusted_lite",
				Type:   "sqlite",
				Config: testruntime.Must(structpb.NewStruct(map[string]any{"DSN": "file:trusted_lite?mode=memory&cache=shared"})),
			})
			require.NoError(t, rt.EditInstance(ctx, inst, false))
			cfg, err := rt.ConnectorConfig(ctx, id, "trusted_lite")
			require.NoError(t, err)
			require.Equal(t, "file:trusted_lite?mode=memory&cache=shared", cfg.Resolve()["dsn"])

			// The instance's own SQLite catalog keeps working.
			_, release, err = rt.Catalog(ctx, id)
			require.NoError(t, err)
			release()
		})
	}
}
