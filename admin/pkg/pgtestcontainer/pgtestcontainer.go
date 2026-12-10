package pgtestcontainer

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Container wraps a testcontainer running Postgres.
type Container struct {
	testcontainers.Container
	DatabaseURL string
}

// New creates and starts a new Postgres testcontainer.
// The container is terminated when the test ends, also when it fails to start;
// call Terminate to remove it sooner.
func New(t *testing.T) Container {
	ctx := t.Context()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Started: true,
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:14",
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor:   wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(15 * time.Second),
			Env: map[string]string{
				"POSTGRES_USER":     "postgres",
				"POSTGRES_PASSWORD": "postgres",
				"POSTGRES_DB":       "postgres",
			},
		},
	})
	// Register the cleanup before checking err: GenericContainer also returns the container when it fails to become ready.
	testcontainers.CleanupContainer(t, container)
	require.NoError(t, err)

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	databaseURL := fmt.Sprintf("postgres://postgres:postgres@%s:%d/postgres", host, port.Int())

	return Container{
		Container:   container,
		DatabaseURL: databaseURL,
	}
}

// Terminate stops and removes the container.
// It does not use t.Context() since that is already cancelled when Terminate runs from t.Cleanup.
// Calling it again, or before the cleanup registered by New, is safe.
func (c Container) Terminate(t *testing.T) {
	err := testcontainers.TerminateContainer(c.Container)
	require.NoError(t, err)
}
