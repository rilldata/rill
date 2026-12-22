package server_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/ratelimit"
	"github.com/rilldata/rill/runtime/server"
	"github.com/rilldata/rill/runtime/testruntime"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestPushEnv(t *testing.T) {
	cases := []struct {
		name        string
		environment string
		files       map[string]string
		// cloud is the project's variables before the push, keyed by environment.
		cloud map[string]map[string]string
		// want is the project's variables after the push.
		want map[string]map[string]string
		// pushed is the environments whose variables the push updated.
		pushed         []string
		added, changed int32
	}{
		{
			name:        "dev instance pushes a new base variable to dev",
			environment: "dev",
			files:       map[string]string{".env": "SHARED=s\nNEW=n\n"},
			cloud:       map[string]map[string]string{"": {"SHARED": "s"}},
			want:        map[string]map[string]string{"": {"SHARED": "s"}, "dev": {"NEW": "n"}},
			pushed:      []string{"dev"},
			added:       1,
		},
		{
			name:        "dev instance pushes a changed base variable to dev and not to the shared variables",
			environment: "dev",
			files:       map[string]string{".env": "SHARED=changed\n"},
			cloud:       map[string]map[string]string{"": {"SHARED": "s"}, "prod": {"PROD": "p"}},
			want:        map[string]map[string]string{"": {"SHARED": "s"}, "prod": {"PROD": "p"}, "dev": {"SHARED": "changed"}},
			pushed:      []string{"dev"},
			added:       1,
		},
		{
			name:        "dev instance keeps dev overrides and dev variables that are not in its files",
			environment: "dev",
			files:       map[string]string{".env": "SHARED=s\nKEY=shared\n", ".dev.env": "KEY=override\n"},
			cloud:       map[string]map[string]string{"": {"SHARED": "s", "KEY": "shared"}, "dev": {"KEY": "override", "OTHER": "o"}},
			want:        map[string]map[string]string{"": {"SHARED": "s", "KEY": "shared"}, "dev": {"KEY": "override", "OTHER": "o"}},
		},
		{
			name:        "dev instance pushes a changed dev file variable and keeps the other dev variables",
			environment: "dev",
			files:       map[string]string{".env": "SHARED=s\n", ".dev.env": "KEY=new\nADDED=a\n"},
			cloud:       map[string]map[string]string{"": {"SHARED": "s"}, "dev": {"KEY": "old", "OTHER": "o"}},
			want:        map[string]map[string]string{"": {"SHARED": "s"}, "dev": {"KEY": "new", "ADDED": "a", "OTHER": "o"}},
			pushed:      []string{"dev"},
			added:       1,
			changed:     1,
		},
		{
			name:        "dev instance pushes a dev file variable that overrides the only shared variable",
			environment: "dev",
			files:       map[string]string{".env": "KEY=shared\n", ".dev.env": "KEY=dev\n"},
			cloud:       map[string]map[string]string{"": {"KEY": "shared"}},
			want:        map[string]map[string]string{"": {"KEY": "shared"}, "dev": {"KEY": "dev"}},
			pushed:      []string{"dev"},
			added:       1,
		},
		{
			name:        "dev instance pushes a dev file variable that overrides one of several shared variables",
			environment: "dev",
			files:       map[string]string{".env": "KEY=shared\nSHARED=s\n", ".dev.env": "KEY=dev\n"},
			cloud:       map[string]map[string]string{"": {"KEY": "shared", "SHARED": "s"}},
			want:        map[string]map[string]string{"": {"KEY": "shared", "SHARED": "s"}, "dev": {"KEY": "dev"}},
			pushed:      []string{"dev"},
			added:       1,
		},
		{
			name:        "dev instance doesn't push a base variable that its dev file sets",
			environment: "dev",
			files:       map[string]string{".env": "KEY=new\n", ".dev.env": "KEY=old\n"},
			cloud:       map[string]map[string]string{"dev": {"KEY": "old"}},
			want:        map[string]map[string]string{"dev": {"KEY": "old"}},
		},
		{
			name:        "dev instance doesn't push a base variable that the dev variables set",
			environment: "dev",
			files:       map[string]string{".env": "KEY=shared\nOTHER=new\n"},
			cloud:       map[string]map[string]string{"": {"KEY": "shared", "OTHER": "o"}, "dev": {"key": "dev", "OTHER": "o"}},
			want:        map[string]map[string]string{"": {"KEY": "shared", "OTHER": "o"}, "dev": {"key": "dev", "OTHER": "o"}},
		},
		{
			name:        "dev instance doesn't push a base variable that only differs from the shared variable in the case of its name",
			environment: "dev",
			files:       map[string]string{".env": "shared=s\n"},
			cloud:       map[string]map[string]string{"": {"SHARED": "s"}},
			want:        map[string]map[string]string{"": {"SHARED": "s"}},
		},
		{
			name:        "dev instance prefers the dev file when both files changed a variable",
			environment: "dev",
			files:       map[string]string{".env": "KEY=base\n", ".dev.env": "KEY=dev\n"},
			cloud:       map[string]map[string]string{"dev": {"KEY": "old"}},
			want:        map[string]map[string]string{"dev": {"KEY": "dev"}},
			pushed:      []string{"dev"},
			changed:     1,
		},
		{
			name:        "prod instance pushes the base file to the shared variables",
			environment: "prod",
			files:       map[string]string{".env": "KEY=new\n", ".prod.env": "PROD=new\n", ".dev.env": "DEV=ignored\n"},
			cloud:       map[string]map[string]string{"": {"KEY": "old"}, "prod": {"PROD": "old"}, "dev": {"DEV": "d"}},
			want:        map[string]map[string]string{"": {"KEY": "new"}, "prod": {"PROD": "new"}, "dev": {"DEV": "d"}},
			pushed:      []string{"", "prod"},
			changed:     2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			admin := &variablesAdmin{environment: tc.environment, variables: tc.cloud}
			rt, instanceID := testruntime.NewInstanceWithOptions(t, testruntime.InstanceOptions{
				Environment:  tc.environment,
				Files:        tc.files,
				AdminService: admin,
			})
			srv, err := server.NewServer(context.Background(), &server.Options{}, rt, zap.NewNop(), ratelimit.NewNoop(), activity.NewNoopClient())
			require.NoError(t, err)

			res, err := srv.PushEnv(testCtx(), &runtimev1.PushEnvRequest{InstanceId: instanceID})
			require.NoError(t, err)
			require.Equal(t, tc.added, res.AddedCount)
			require.Equal(t, tc.changed, res.ChangedCount)

			admin.mu.Lock()
			require.Equal(t, tc.want, admin.variables)
			slices.Sort(admin.pushed)
			require.Equal(t, tc.pushed, admin.pushed)
			admin.mu.Unlock()

			// Pushing again without changing the files must not change anything.
			res, err = srv.PushEnv(testCtx(), &runtimev1.PushEnvRequest{InstanceId: instanceID})
			require.NoError(t, err)
			require.Zero(t, res.AddedCount)
			require.Zero(t, res.ChangedCount)
			admin.mu.Lock()
			defer admin.mu.Unlock()
			require.Equal(t, tc.want, admin.variables)
		})
	}
}

// variablesAdmin is an admin service that keeps the project's variables in memory.
// Like the admin service, its config only has the variables that the instance's environment resolves:
// the environment's own variables, and the shared variables whose names the environment doesn't set (ignoring case).
type variablesAdmin struct {
	drivers.AdminService // Not implemented; calls to methods that are not overridden panic

	environment string

	mu        sync.Mutex
	variables map[string]map[string]string // Environment -> name -> value
	pushed    []string                     // Environments updated through UpdateProjectVariables
}

func (a *variablesAdmin) GetConfig(ctx context.Context) (*drivers.Config, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	shared := make(map[string]string)
	for k, v := range a.variables[""] {
		overridden := false
		for name := range a.variables[a.environment] {
			overridden = overridden || (a.environment != "" && strings.EqualFold(name, k))
		}
		if !overridden {
			shared[k] = v
		}
	}
	vars := map[string]map[string]string{"": shared}
	if a.environment != "" {
		vars[a.environment] = maps.Clone(a.variables[a.environment])
	}
	return &drivers.Config{Variables: vars}, nil
}

func (a *variablesAdmin) UpdateProjectVariables(ctx context.Context, environment string, variables map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.variables == nil {
		a.variables = make(map[string]map[string]string)
	}
	a.variables[environment] = maps.Clone(variables)
	a.pushed = append(a.pushed, environment)
	return nil
}
