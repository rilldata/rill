package duckdb

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	"go.uber.org/zap"
)

// TestDBStatsMetricsUnregistered checks that closing a database unregisters its db stats metrics.
// A database is opened for each write and stage, and a registered one stays in memory and is observed on every metrics collection.
func TestDBStatsMetricsUnregistered(t *testing.T) {
	ctx := t.Context()
	prev := otel.GetMeterProvider()
	provider := &callbackCountingProvider{MeterProvider: noop.NewMeterProvider()}
	otel.SetMeterProvider(provider)
	t.Cleanup(func() { otel.SetMeterProvider(prev) })
	// Setting the provider also registers the callbacks of databases that other tests left open.
	initial := provider.registered.Load()

	handle, err := Driver{}.Open(ctx, "duckdb", "default", map[string]any{}, storage.MustNew(t.TempDir(), nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	olap, ok := handle.AsOLAP("default")
	require.True(t, ok)
	require.NoError(t, olap.Exec(ctx, &drivers.Statement{Query: "SELECT 1"}))

	require.Greater(t, provider.registered.Load(), initial)

	c := handle.(*connection)
	t.Run("write", func(t *testing.T) {
		before := provider.registered.Load()
		_, err := c.createTableAsSelect(ctx, "tbl", "SELECT 1 AS id", &createTableOptions{})
		require.NoError(t, err)
		require.Equal(t, before, provider.registered.Load())
	})
	t.Run("stage", func(t *testing.T) {
		dir, err := c.storage.TempDir()
		require.NoError(t, err)
		before := provider.registered.Load()
		require.NoError(t, c.stageQuery(ctx, filepath.Join(dir, "stage.db"), nil, "SELECT 1 AS id"))
		require.Equal(t, before, provider.registered.Load())
	})

	require.NoError(t, handle.Close())
	require.Equal(t, initial, provider.registered.Load())
}

// callbackCountingProvider counts the callbacks that are registered on its meters.
type callbackCountingProvider struct {
	metric.MeterProvider
	registered atomic.Int64
}

func (p *callbackCountingProvider) Meter(name string, opts ...metric.MeterOption) metric.Meter {
	return &callbackCountingMeter{Meter: p.MeterProvider.Meter(name, opts...), provider: p}
}

type callbackCountingMeter struct {
	metric.Meter
	provider *callbackCountingProvider
}

func (m *callbackCountingMeter) RegisterCallback(f metric.Callback, instruments ...metric.Observable) (metric.Registration, error) {
	reg, err := m.Meter.RegisterCallback(f, instruments...)
	if err != nil {
		return nil, err
	}
	m.provider.registered.Add(1)
	return &countedRegistration{Registration: reg, provider: m.provider}, nil
}

type countedRegistration struct {
	metric.Registration
	provider *callbackCountingProvider
}

func (r *countedRegistration) Unregister() error {
	r.provider.registered.Add(-1)
	return r.Registration.Unregister()
}
