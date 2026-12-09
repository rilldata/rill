// Package ossie reads, validates and models Apache Ossie (Incubating) semantic model documents.
// See README.md for an overview and for which files belong to which feature.
package ossie

const (
	// SpecVersion is the Ossie document version that Model follows and that the embedded schema validates.
	// It is a development version of the spec that may still change before 0.3.0-incubating is released.
	SpecVersion = "0.3.0.dev0"

	// SchemaCommit is the apache/ossie commit the embedded schema was copied from.
	SchemaCommit = "9ae04f7554e9f28b4d57f291db048bd29003408f"
)

// Well-known dialect tokens for DialectExpression.Dialect.
// Ossie accepts any non-empty string; see extensions/dialects.md in apache/ossie.
const (
	// DialectOssieSQL2026 is the portable expression language Ossie defines.
	// Expression.SQL is always in this dialect.
	DialectOssieSQL2026 = "OSSIE_SQL_2026"
	DialectANSISQL      = "ANSI_SQL"
	DialectBigQuery     = "BIGQUERY"
	DialectClickHouse   = "CLICKHOUSE"
	DialectDatabricks   = "DATABRICKS"
	// DialectDuckDB is not registered upstream yet; Ossie accepts unregistered tokens.
	DialectDuckDB    = "DUCKDB"
	DialectPostgres  = "POSTGRES"
	DialectRedshift  = "REDSHIFT"
	DialectSnowflake = "SNOWFLAKE"
	DialectTrino     = "TRINO"
)

// Well-known vendor tokens for NonportableExtension.VendorName.
// Ossie accepts any non-empty string; see extensions/vendors.md in apache/ossie.
const (
	// VendorRill is not registered upstream yet; Ossie accepts unregistered tokens.
	VendorRill       = "RILL"
	VendorDBT        = "DBT"
	VendorDatabricks = "DATABRICKS"
	VendorSnowflake  = "SNOWFLAKE"
)
