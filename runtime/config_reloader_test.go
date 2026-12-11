package runtime_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/joho/godotenv"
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

// TestReloadConfigDuckDBUnrestrictedAccess checks the annotation that exempts an instance's DuckDB from its access restriction:
// a project that the restriction breaks recovers when the admin service sets the annotation, the restriction returns when it is removed,
// and a project cannot exempt itself.
func TestReloadConfigDuckDBUnrestrictedAccess(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.csv")
	require.NoError(t, os.WriteFile(secret, []byte("secret\ntopsecret\n"), 0o644))

	admin := &holdingConfigAdmin{}
	rt, id := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
		DisableHostAccess: true,
		AdminService:      admin,
		Files: map[string]string{
			// The connector's init SQL and the model both need access that the restriction takes away.
			// The project also tries to exempt itself, with a connector property and with a variable.
			"connectors/duckdb.yaml": fmt.Sprintf("type: connector\ndriver: duckdb\nunrestricted_access: true\ninit_sql: \"CREATE OR REPLACE TEMPORARY TABLE probe AS SELECT * FROM read_csv('%s')\"\n", secret),
			"models/m.sql":           fmt.Sprintf("SELECT a.secret FROM read_csv('%[1]s') a JOIN read_csv('%[1]s') b USING (secret)", secret),
		},
		Variables: map[string]string{"connector.duckdb.unrestricted_access": "true"},
	})
	ctx := t.Context()

	// queryModel returns the model's only value.
	queryModel := func() (string, error) {
		olap, release, err := rt.OLAP(ctx, id, "")
		if err != nil {
			return "", err
		}
		defer release()
		rows, err := olap.Query(ctx, &drivers.Statement{Query: "SELECT secret FROM m"})
		if err != nil {
			return "", err
		}
		defer rows.Close()
		var res string
		if rows.Next() {
			if err := rows.Scan(&res); err != nil {
				return "", err
			}
		}
		return res, rows.Err()
	}

	// The project's own settings don't exempt it: its DuckDB fails to open.
	_, err := queryModel()
	require.ErrorContains(t, err, "Permission Error")

	// Reloading the config restarts the controller to reopen the instance's handles and reconcile its resources again, which happens in the background.
	for _, exempt := range []bool{true, false} {
		admin.mu.Lock()
		admin.config = drivers.Config{Annotations: map[string]string{"duckdb_unrestricted_access": fmt.Sprint(exempt)}}
		admin.mu.Unlock()
		_, err := rt.ReloadConfig(ctx, id)
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			res, err := queryModel()
			if exempt {
				return err == nil && res == "topsecret"
			}
			return err != nil && strings.Contains(err.Error(), "Permission Error")
		}, 30*time.Second, 100*time.Millisecond, "exempt: %t", exempt)
	}
}

// TestReloadConfigClearsEnvFiles checks that the env files of an editable deployment don't keep variables that were deleted from the project.
// PushEnv pushes a variable that is only in the base file as a variable of the instance's environment, so a stale value would come back as an override.
func TestReloadConfigClearsEnvFiles(t *testing.T) {
	rt, id, admin := newReloadingInstance(t)
	ctx := t.Context()
	repo, release, err := rt.Repo(ctx, id)
	require.NoError(t, err)
	defer release()

	reload := func(variables map[string]map[string]string) {
		admin.mu.Lock()
		admin.config = drivers.Config{Editable: true, Variables: variables}
		admin.mu.Unlock()
		_, err := rt.ReloadConfig(ctx, id)
		require.NoError(t, err)
	}
	requireEnvFile := func(path string, want map[string]string) {
		t.Helper()
		contents, err := repo.Get(ctx, path)
		require.NoError(t, err)
		got, err := godotenv.Unmarshal(contents)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}

	reload(map[string]map[string]string{"": {"SHARED": "s"}, "test": {"KEY": "k"}})
	requireEnvFile(".env", map[string]string{"SHARED": "s"})
	requireEnvFile(".test.env", map[string]string{"KEY": "k"})

	// The last shared variable is deleted, so the config no longer has shared variables.
	reload(map[string]map[string]string{"test": {"KEY": "k"}})
	requireEnvFile(".env", map[string]string{})
	requireEnvFile(".test.env", map[string]string{"KEY": "k"})

	// The last variable is deleted, which leaves the variables the instance was created with.
	reload(nil)
	requireEnvFile(".test.env", map[string]string{})
}

// TestReloadConfigRestoredInstance checks that a restored instance without variables waits for them from the admin service
// before its controller starts and its connections open.
func TestReloadConfigRestoredInstance(t *testing.T) {
	t.Run("waits for variables", func(t *testing.T) {
		rt, id, entered, release := restartWithoutVariables(t, nil)
		ctx := t.Context()
		waitClosed(t, entered, "the first config load didn't call the admin service")

		loaded, err := rt.InstanceLoaded(id)
		require.NoError(t, err)
		require.False(t, loaded)
		requireBlocked(t, acquireRepo(rt, id))

		olap := make(chan error, 1)
		go func() {
			_, release, err := rt.OLAP(ctx, id, "")
			if err == nil {
				release()
			}
			olap <- err
		}()
		close(release)
		requireStartedWithVariables(t, rt, id)
		require.NoError(t, waitResult(t, olap))
	})

	t.Run("project connector named like the admin connector", func(t *testing.T) {
		// Resolving the project's connector fails until its variable is loaded, so the first load must not resolve it.
		rt, id, entered, release := restartWithoutVariables(t, map[string]string{
			"connectors/noop_admin.yaml": "type: connector\ndriver: noop_admin\nfoo: \"{{ .env.foo }}\"\n",
		})
		waitClosed(t, entered, "the first config load didn't call the admin service")
		close(release)
		requireStartedWithVariables(t, rt, id)
	})

	t.Run("deleted while waiting", func(t *testing.T) {
		rt, id, entered, release := restartWithoutVariables(t, nil)
		defer close(release)
		waitClosed(t, entered, "the first config load didn't call the admin service")

		acquired := acquireRepo(rt, id)
		requireBlocked(t, acquired)
		require.NoError(t, rt.DeleteInstance(t.Context(), id))
		require.ErrorIs(t, waitResult(t, acquired), drivers.ErrNotFound)
	})
}

// restartWithoutVariables creates an instance with testruntime.NewRestoredInstance.
// The admin service's first GetConfig on the restarted runtime closes entered and waits until release is closed.
func restartWithoutVariables(t *testing.T, files map[string]string) (rt *runtime.Runtime, id string, entered, release chan struct{}) {
	admin := &holdingConfigAdmin{}
	rt, id = testruntime.NewRestoredInstance(t, testruntime.InstanceOptions{AdminService: admin, Files: files}, func() {
		admin.mu.Lock()
		admin.config = drivers.Config{Variables: map[string]map[string]string{"": {"foo": "bar"}}}
		admin.mu.Unlock()
		entered, release = admin.hold()
	})
	return rt, id, entered, release
}

// acquireRepo acquires the instance's repo in the background.
// Its file connector opens instantly, so a pending result shows that the acquisition waits.
func acquireRepo(rt *runtime.Runtime, id string) chan error {
	res := make(chan error, 1)
	go func() {
		_, release, err := rt.Repo(context.Background(), id)
		if err == nil {
			release()
		}
		res <- err
	}()
	return res
}

func requireBlocked(t *testing.T, res chan error) {
	select {
	case err := <-res:
		t.Fatalf("returned while the instance waits for its variables: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

func waitResult(t *testing.T, res chan error) error {
	select {
	case err := <-res:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("didn't return")
		return nil
	}
}

// requireStartedWithVariables checks that the instance's controller starts and that the instance has the admin service's variables.
func requireStartedWithVariables(t *testing.T, rt *runtime.Runtime, id string) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	_, err := rt.Controller(ctx, id)
	require.NoError(t, err)
	inst, err := rt.Instance(ctx, id)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"foo": "bar"}, inst.Variables)
}

func waitClosed(t *testing.T, ch chan struct{}, msg string) {
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal(msg)
	}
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
	config           drivers.Config // Returned by GetConfig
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
	cfg := a.config
	a.mu.Unlock()

	if entered != nil {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &cfg, nil
}
