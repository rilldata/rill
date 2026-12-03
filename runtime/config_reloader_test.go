package runtime_test

import (
	"context"
	"sync"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
)

// TestReloadConfigKeepsConcurrentProjectChanges checks that a config reload doesn't revert the project config applied while it was in flight.
// On Rill Cloud, instance creation reloads the config while the project parser applies the project's connectors,
// and a reload that saved the instance as it read it before calling the admin service dropped them.
func TestReloadConfigKeepsConcurrentProjectChanges(t *testing.T) {
	admin := &holdingConfigAdmin{}
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		// Disabling host access enables the config reloader, like on Rill Cloud.
		DisableHostAccess: true,
		AdminService:      admin,
	})
	ctx := t.Context()

	// Hold the next reload in its call to the admin service, after it has read the instance.
	entered, release := admin.hold()
	reloaded := make(chan error, 1)
	go func() {
		_, err := rt.ReloadConfig(ctx, id)
		reloaded <- err
	}()
	<-entered

	// Meanwhile, the project gets a connector, which the connector reconciler applies to the instance.
	// The file keeps it in the project config that any later parse applies.
	testruntime.PutFiles(t, rt, id, map[string]string{"connectors/extra.yaml": "type: connector\ndriver: s3\n"})
	err := rt.UpdateInstanceConnector(ctx, id, "extra", &runtimev1.ConnectorSpec{Driver: "s3"})
	require.NoError(t, err)

	close(release)
	require.NoError(t, <-reloaded)

	cfg, err := rt.ConnectorConfig(ctx, id, "extra")
	require.NoError(t, err)
	require.Equal(t, "s3", cfg.Driver)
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
