package runtime_test

import (
	"context"
	"sync"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestReloadConfigKeepsConcurrentChanges checks that a config reload doesn't revert changes made to the instance while it was in flight.
// On Rill Cloud, instance creation reloads the config while the project parser applies the project's connectors,
// and a reload that saved the instance as it read it before calling the admin service dropped them.
func TestReloadConfigKeepsConcurrentChanges(t *testing.T) {
	t.Run("project connector", func(t *testing.T) {
		rt, id, admin := newReloadingInstance(t)
		ctx := t.Context()

		reloaded := holdReload(t, rt, id, admin)

		// The connector reconciler applies a new project connector.
		// The file keeps it in the project config that any later parse applies.
		testruntime.PutFiles(t, rt, id, map[string]string{"connectors/extra.yaml": "type: connector\ndriver: s3\n"})
		err := rt.UpdateInstanceConnector(ctx, id, "extra", &runtimev1.ConnectorSpec{Driver: "s3"})
		require.NoError(t, err)

		require.NoError(t, reloaded())
		cfg, err := rt.ConnectorConfig(ctx, id, "extra")
		require.NoError(t, err)
		require.Equal(t, "s3", cfg.Driver)
	})

	t.Run("instance connectors", func(t *testing.T) {
		rt, id, admin := newReloadingInstance(t)
		ctx := t.Context()

		reloaded := holdReload(t, rt, id, admin)

		// The instance's repo connector is renamed, and a DuckDB connector is added.
		inst, err := rt.Instance(ctx, id)
		require.NoError(t, err)
		edited := *inst
		edited.Connectors = nil
		for _, c := range inst.Connectors {
			if c.Name == inst.RepoConnector {
				c = &runtimev1.Connector{Type: c.Type, Name: "renamed_repo", Config: c.Config}
			}
			edited.Connectors = append(edited.Connectors, c)
		}
		edited.RepoConnector = "renamed_repo"
		edited.Connectors = append(edited.Connectors, &runtimev1.Connector{
			Type:   "duckdb",
			Name:   "extra_duckdb",
			Config: testruntime.Must(structpb.NewStruct(map[string]any{"dsn": ":memory:"})),
		})
		require.NoError(t, rt.EditInstance(ctx, &edited, false))

		require.NoError(t, reloaded())
		inst, err = rt.Instance(ctx, id)
		require.NoError(t, err)
		require.Equal(t, "renamed_repo", inst.RepoConnector)
		connectors := make(map[string]*runtimev1.Connector)
		for _, c := range inst.Connectors {
			connectors[c.Name] = c
		}
		require.Contains(t, connectors, "renamed_repo")
		// The reload applies the admin service's DuckDB settings, which are empty here, to the added DuckDB connector.
		require.Contains(t, connectors, "extra_duckdb")
		require.Empty(t, connectors["extra_duckdb"].Config.AsMap())
	})
}

// newReloadingInstance creates an instance on a runtime that reloads instance configs from the admin service, like on Rill Cloud.
func newReloadingInstance(t *testing.T) (*runtime.Runtime, string, *holdingConfigAdmin) {
	admin := &holdingConfigAdmin{}
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		// Disabling host access enables the config reloader.
		DisableHostAccess: true,
		AdminService:      admin,
	})
	return rt, id, admin
}

// holdReload starts a config reload and holds it in its call to the admin service, after it has read the instance.
// It returns a function that releases the reload and returns its result.
func holdReload(t *testing.T, rt *runtime.Runtime, id string, admin *holdingConfigAdmin) func() error {
	ctx := t.Context()
	entered, release := admin.hold()
	reloaded := make(chan error, 1)
	go func() {
		_, err := rt.ReloadConfig(ctx, id)
		reloaded <- err
	}()

	select {
	case <-entered:
	case err := <-reloaded:
		t.Fatalf("the config reload returned before calling the admin service: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the config reload didn't call the admin service")
	}

	return func() error {
		close(release)
		select {
		case err := <-reloaded:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("the config reload didn't finish")
			return nil
		}
	}
}

// holdingConfigAdmin is an admin service whose GetConfig can be held until the test releases it.
type holdingConfigAdmin struct {
	drivers.AdminService // Not implemented; calls to methods that are not overridden panic

	mu               sync.Mutex
	entered, release chan struct{}
}

// hold makes the next GetConfig call close entered and wait until release is closed.
func (a *holdingConfigAdmin) hold() (entered, release chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entered, a.release = make(chan struct{}), make(chan struct{})
	return a.entered, a.release
}

func (a *holdingConfigAdmin) GetConfig(ctx context.Context) (*drivers.Config, error) {
	a.mu.Lock()
	entered, release := a.entered, a.release
	a.entered, a.release = nil, nil
	a.mu.Unlock()

	if entered != nil {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &drivers.Config{}, nil
}
