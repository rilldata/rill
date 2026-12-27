package rduckdb

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/XSAM/otelsql"
	"github.com/duckdb/duckdb-go/v2"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// statsConnector is a DuckDB connector that unregisters the db stats metrics of its database when the database is closed.
// Otherwise the metrics would keep every closed database in memory, and one is opened for each write.
type statsConnector struct {
	*duckdb.Connector
	registration metric.Registration
}

// register registers db stats metrics for db, which must have been opened with the connector.
func (c *statsConnector) register(db *sql.DB, attrs []attribute.KeyValue) error {
	reg, err := otelsql.RegisterDBStatsMetrics(db, otelsql.WithAttributes(attrs...))
	if err != nil {
		return fmt.Errorf("registering db stats metrics: %w", err)
	}
	c.registration = reg
	return nil
}

// Close implements io.Closer. It is called by sql.DB's Close.
func (c *statsConnector) Close() error {
	var err error
	if c.registration != nil {
		err = c.registration.Unregister()
	}
	return errors.Join(err, c.Connector.Close())
}
