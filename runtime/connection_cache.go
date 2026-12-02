package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/pkg/conncache"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"github.com/rilldata/rill/runtime/storage"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
	"golang.org/x/exp/maps"
)

var (
	connCacheOpens          = observability.Must(meter.Int64Counter("connnection_cache.opens"))
	connCacheCloses         = observability.Must(meter.Int64Counter("connnection_cache.closes"))
	connCacheSizeTotal      = observability.Must(meter.Int64UpDownCounter("connnection_cache.size_total"))
	connCacheSizeLRU        = observability.Must(meter.Int64UpDownCounter("connnection_cache.size_lru"))
	connCacheOpenLatencyMS  = observability.Must(meter.Int64Histogram("connnection_cache.open_latency", metric.WithUnit("ms")))
	connCacheCloseLatencyMS = observability.Must(meter.Int64Histogram("connnection_cache.close_latency", metric.WithUnit("ms")))
)

type cachedConnectionConfig struct {
	instanceID    string // Empty if connection is shared
	name          string
	driver        string
	config        map[string]any
	provision     bool
	provisionArgs map[string]any
	key           string // Set by getConnection, which is the only caller of Acquire
}

// newConnectionCache returns a concurrency-safe cache for open connections.
// Connections should preferably be opened only via the connection cache.
// It's implementation handles issues such as concurrent open/close/eviction of a connection.
// It also monitors for hanging connections.
func (r *Runtime) newConnectionCache() conncache.Cache {
	return conncache.New(conncache.Options{
		MaxIdleConnections:   r.opts.ConnectionCacheSize,
		OpenTimeout:          10 * time.Minute,
		CloseTimeout:         10 * time.Minute,
		ErrTTL:               10 * time.Second,
		CheckHangingInterval: time.Minute,
		OpenFunc: func(ctx context.Context, cfg any) (conncache.Connection, error) {
			x := cfg.(cachedConnectionConfig)
			return r.openAndMigrate(ctx, x)
		},
		KeyFunc: func(cfg any) string {
			x := cfg.(cachedConnectionConfig)
			if x.key == "" {
				panic("connection cache: cfg.key not set; use getConnection instead of Acquire")
			}
			return x.key
		},
		HangingFunc: func(cfg any, open bool) {
			x := cfg.(cachedConnectionConfig)
			r.Logger.Error("connection cache: connection has been working for too long", zap.String("instance_id", x.instanceID), zap.String("driver", x.driver), zap.Bool("open", open))
		},
		Metrics: conncache.Metrics{
			Opens:          connCacheOpens,
			Closes:         connCacheCloses,
			SizeTotal:      connCacheSizeTotal,
			SizeLRU:        connCacheSizeLRU,
			OpenLatencyMS:  connCacheOpenLatencyMS,
			CloseLatencyMS: connCacheCloseLatencyMS,
		},
	})
}

// getConnection returns a cached connection for the given driver configuration.
// If instanceID is empty, the connection is considered shared (see drivers.Open for details).
func (r *Runtime) getConnection(ctx context.Context, cfg cachedConnectionConfig) (drivers.Handle, func(), error) {
	key, err := generateKey(cfg)
	if err != nil {
		return nil, nil, err
	}
	cfg.key = key

	handle, release, err := r.connCache.Acquire(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}

	return handle.(drivers.Handle), release, nil
}

// evictInstanceConnections evicts all connections for the given instance.
func (r *Runtime) evictInstanceConnections(instanceID string) {
	r.connCache.EvictWhere(func(cfg any) bool {
		x := cfg.(cachedConnectionConfig)
		return x.instanceID == instanceID
	})
}

// openAndMigrate opens a connection and migrates it.
func (r *Runtime) openAndMigrate(ctx context.Context, cfg cachedConnectionConfig) (drivers.Handle, error) {
	logger := r.Logger
	activityClient := r.activity
	if cfg.instanceID != "" { // Not shared across multiple instances
		inst, err := r.Instance(ctx, cfg.instanceID)
		if err != nil {
			return nil, err
		}

		logger, err = r.InstanceLogger(ctx, cfg.instanceID)
		if err != nil {
			return nil, err
		}

		activityDims := instanceAnnotationsToAttribs(inst)
		if cfg.provision {
			activityDims = append(activityDims, attribute.Bool("managed", true))
		}
		if activityClient != nil {
			activityClient = activityClient.With(activityDims...)
		}

		if cfg.provision {
			if cfg.name == inst.AdminConnector {
				return nil, fmt.Errorf("cannot provision the admin connector (catch-22)")
			}

			// Give the driver a hint that it's a managed connector.
			cfg.config = maps.Clone(cfg.config)
			cfg.config["managed"] = true

			// As a special carve-out, we never try to provision DuckDB through the admin service.
			// (Since the driver just starts an embedded DuckDB when `managed: true`.)
			selfProvision := cfg.driver == "duckdb"
			if !selfProvision {
				// Provision the connector using the admin connector.
				admin, release, err := r.Admin(ctx, cfg.instanceID)
				if err != nil {
					return nil, fmt.Errorf("failed to get admin client: %w", err)
				}
				defer release()

				newConfig, err := admin.ProvisionConnector(ctx, cfg.name, cfg.driver, cfg.provisionArgs)
				if err != nil {
					if !errors.Is(err, drivers.ErrNotImplemented) {
						return nil, fmt.Errorf("failed to provision %q: %w", cfg.name, err)
					}
					// As a fallback, we pass the provision arguments to the driver, giving it a chance to provision itself if it supports it.
					selfProvision = true
				}
				if !selfProvision {
					// Success
					// Merge the new provisioned config with the existing one.
					for key, value := range newConfig {
						cfg.config[key] = value
					}
				}
			}
			if selfProvision {
				cfg.config["provision"] = true
				cfg.config["provision_args"] = cfg.provisionArgs
			}
		}
	}

	// Create storage client with a path prefix scoped to the instance and connector.
	// For shared connections, we use "shared" as the path prefix.
	var storage *storage.Client
	if cfg.instanceID != "" {
		storage = r.storage.WithPrefix(cfg.instanceID, cfg.name)
	} else {
		storage = r.storage.WithPrefix("shared", cfg.name)
	}

	r.Logger.Debug("opening connection", zap.String("instance_id", cfg.instanceID), zap.String("driver", cfg.driver), zap.String("name", cfg.name), zap.Bool("provision", cfg.provision))
	handle, err := drivers.Open(ctx, cfg.driver, cfg.name, cfg.instanceID, cfg.config, storage, activityClient, logger)
	if ctx.Err() != nil {
		if err == nil {
			// The driver didn't observe the cancellation and opened anyway. Discard the handle since we're returning an error.
			handle.Close()
			err = fmt.Errorf("timed out while opening driver %q", cfg.driver)
		} else {
			err = fmt.Errorf("timed out while opening driver %q: %w", cfg.driver, err)
		}
	}
	r.activity.Record(ctx, activity.EventTypeLog, "connection_open",
		attribute.String("instance_id", cfg.instanceID),
		attribute.String("driver", cfg.driver),
		attribute.String("name", cfg.name),
		attribute.Bool("provision", cfg.provision),
		attribute.Bool("success", err == nil),
	)
	if err != nil {
		return nil, err
	}

	err = handle.Migrate(ctx)
	if err != nil {
		handle.Close()
		if errors.Is(err, ctx.Err()) {
			err = fmt.Errorf("timed out while migrating driver %q: %w", cfg.driver, err)
		}
		return nil, err
	}
	return handle, nil
}

func generateKey(cfg cachedConnectionConfig) (string, error) {
	sb := strings.Builder{}
	sb.WriteString(cfg.instanceID) // Empty if cfg.shared
	sb.WriteString(":")
	sb.WriteString(cfg.name)
	sb.WriteString(":")
	sb.WriteString(cfg.driver)
	sb.WriteString(":")
	if err := writeConfigHash(&sb, cfg.config); err != nil {
		return "", fmt.Errorf("connector %q: invalid config: %w", cfg.name, err)
	}
	if cfg.provision {
		sb.WriteString(":provision=true:")
		if err := writeConfigHash(&sb, cfg.provisionArgs); err != nil {
			return "", fmt.Errorf("connector %q: invalid provision args: %w", cfg.name, err)
		}
	}
	return sb.String(), nil
}

// writeConfigHash adds a deterministic, type-preserving identity for a connector configuration without embedding
// credentials in the cache key. JSON is canonical for the JSON-shaped connector maps produced by the parser (map
// keys are sorted by encoding/json, and strings/maps/slices remain distinct).
func writeConfigHash(sb *strings.Builder, config map[string]any) error {
	canonical, err := json.Marshal(config)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(canonical)
	fmt.Fprintf(sb, "%x", sum)
	return nil
}
