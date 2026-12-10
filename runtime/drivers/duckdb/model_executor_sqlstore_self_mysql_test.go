package duckdb_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/pkg/pgtestcontainer"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.uber.org/zap"

	_ "github.com/rilldata/rill/runtime/drivers/duckdb"
	_ "github.com/rilldata/rill/runtime/drivers/mysql"
)

var mysqlInitStmt = `
CREATE TABLE all_data_types_table (
    id INT AUTO_INCREMENT PRIMARY KEY,
    sample_char CHAR(1),
    sample_varchar VARCHAR(100),
    sample_tinytext TINYTEXT,
    sample_text TEXT,
    sample_mediumtext MEDIUMTEXT,
    sample_longtext LONGTEXT,
    sample_binary BINARY(1),
    sample_varbinary VARBINARY(100),
    sample_tinyblob TINYBLOB,
    sample_blob BLOB,
    sample_mediumblob MEDIUMBLOB,
    sample_longblob LONGBLOB,
    sample_enum ENUM('value1', 'value2'),
    sample_set SET('value1', 'value2'),
    sample_bit BIT(8),
    sample_tinyint TINYINT,
    sample_tinyint_unsigned TINYINT UNSIGNED NOT NULL,
    sample_smallint SMALLINT,
    sample_smallint_unsigned SMALLINT UNSIGNED NOT NULL,
    sample_mediumint MEDIUMINT,
    sample_mediumint_unsigned MEDIUMINT UNSIGNED NOT NULL,
    sample_int INT,
    sample_int_unsigned INT UNSIGNED NOT NULL,
    sample_bigint BIGINT,
    sample_bigint_unsigned BIGINT UNSIGNED NOT NULL,
    sample_float FLOAT,
    sample_double DOUBLE,
    sample_decimal DECIMAL(10,2),
    sample_date DATE,
    sample_datetime DATETIME,
    sample_timestamp TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    sample_time TIME,
    sample_year YEAR,
    sample_json JSON
);

INSERT INTO all_data_types_table (sample_char, sample_varchar, sample_tinytext, sample_text, sample_mediumtext, sample_longtext, sample_binary, sample_varbinary, sample_tinyblob, sample_blob, sample_mediumblob, sample_longblob, sample_enum, sample_set, sample_bit, sample_tinyint, sample_tinyint_unsigned, sample_smallint, sample_smallint_unsigned, sample_mediumint, sample_mediumint_unsigned, sample_int, sample_int_unsigned, sample_bigint, sample_bigint_unsigned, sample_float, sample_double, sample_decimal, sample_date, sample_datetime, sample_timestamp, sample_time, sample_year, sample_json)
VALUES ('A', 'Sample Text', 'Tiny Text', 'Some Longer Text.', 'Medium Length Text', 'This is an example of really long text for the LONGTEXT column.', BINARY '1', 'Sample Binary', 'Tiny Blob Data', 'Sample Blob Data', 'Medium Blob Data', 'Long Blob Data', 'value1', 'value1,value2', b'10101010', -128, 255, -32768, 65535, -8388608, 16777215, -2147483648, 4294967295, -9223372036854775808, 18446744073709551615, 123.45, 1234567890.123, 12345.67, '2023-01-01', '2023-01-01 12:00:00', CURRENT_TIMESTAMP, '12:00:00', 2023, JSON_OBJECT('key', 'value'));

INSERT INTO all_data_types_table (sample_char, sample_varchar, sample_tinytext, sample_text, sample_mediumtext, sample_longtext, sample_binary, sample_varbinary, sample_tinyblob, sample_blob, sample_mediumblob, sample_longblob, sample_enum, sample_set, sample_bit, sample_tinyint, sample_tinyint_unsigned, sample_smallint, sample_smallint_unsigned, sample_mediumint, sample_mediumint_unsigned, sample_int, sample_int_unsigned, sample_bigint, sample_bigint_unsigned, sample_float, sample_double, sample_decimal, sample_date, sample_datetime, sample_timestamp, sample_time, sample_year, sample_json)
VALUES (NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 0, NULL, 0, NULL, 0, NULL, 0, NULL, 0, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL);
`

func TestMySQLToDuckDBTransfer(t *testing.T) {
	testmode.Expensive(t)
	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Started: true,
		ContainerRequest: testcontainers.ContainerRequest{
			WaitingFor:   wait.ForLog("mysqld: ready for connections").WithOccurrence(2).WithStartupTimeout(time.Minute),
			Image:        "mysql:8.3.0",
			ExposedPorts: []string{"3306/tcp"},
			Env: map[string]string{
				"MYSQL_ROOT_PASSWORD": "mypassword",
				"MYSQL_DATABASE":      "mydb",
				"MYSQL_USER":          "myuser",
				"MYSQL_PASSWORD":      "mypassword",
			},
		},
	})
	testcontainers.CleanupContainer(t, container)
	require.NoError(t, err)

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "3306/tcp")
	require.NoError(t, err)

	goDSN := fmt.Sprintf("myuser:mypassword@tcp(%s:%d)/mydb?multiStatements=true", host, port.Int())

	db, err := sql.Open("mysql", goDSN)
	require.NoError(t, err)
	defer db.Close()

	_, err = db.ExecContext(ctx, mysqlInitStmt)
	require.NoError(t, err)

	dsn := fmt.Sprintf("mysql://myuser:mypassword@%s:%d/mydb", host, port.Int())
	t.Run("model_executor_mysql_to_duckDB", func(t *testing.T) {
		mysqlToDuckDB(t, dsn)
	})
}

func mysqlToDuckDB(t *testing.T, dsn string) {
	duckDB, err := drivers.Open(t.Context(), "duckdb", "duckdb", "default", map[string]any{"data_dir": t.TempDir()}, storage.MustNew(t.TempDir(), nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)

	inputHandle, err := drivers.Open(t.Context(), "mysql", "", "default", map[string]any{"dsn": dsn}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)

	opts := &drivers.ModelExecutorOptions{
		InputHandle:     inputHandle,
		InputConnector:  "mysql",
		OutputHandle:    duckDB,
		OutputConnector: "duckdb",
		Env: &drivers.ModelEnv{
			AllowHostAccess: false,
			StageChanges:    true,
		},
		PreliminaryInputProperties: map[string]any{
			"sql": "SELECT * FROM all_data_types_table;",
			"dsn": dsn,
		},
		PreliminaryOutputProperties: map[string]any{
			"table": "sink",
		},
	}

	me, err := duckDB.AsModelExecutor("default", opts)
	require.NoError(t, err)

	execOpts := &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	}
	_, err = me.Execute(context.Background(), execOpts)
	require.NoError(t, err)

	olap, ok := duckDB.AsOLAP("default")
	require.True(t, ok)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "select count(*) from sink"})
	require.NoError(t, err)
	for res.Next() {
		var count int
		err = res.Rows.Scan(&count)
		require.NoError(t, err)
		require.Equal(t, 2, count)
	}
	require.NoError(t, res.Err())
	require.NoError(t, res.Close())
	tbl, err := olap.InformationSchema().Lookup(context.Background(), "", "", "sink")
	require.NoError(t, err)
	require.False(t, tbl.View)
	require.NoError(t, duckDB.Close())
}

func TestMySQLToDuckLakeTransfer(t *testing.T) {
	testmode.Expensive(t)
	ctx := t.Context()
	pg := pgtestcontainer.New(t)
	defer pg.Terminate(t)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		Started: true,
		ContainerRequest: testcontainers.ContainerRequest{
			WaitingFor:   wait.ForLog("mysqld: ready for connections").WithOccurrence(2).WithStartupTimeout(time.Minute),
			Image:        "mysql:8.3.0",
			ExposedPorts: []string{"3306/tcp"},
			Env: map[string]string{
				"MYSQL_ROOT_PASSWORD": "mypassword",
				"MYSQL_DATABASE":      "mydb",
				"MYSQL_USER":          "myuser",
				"MYSQL_PASSWORD":      "mypassword",
			},
		},
	})
	testcontainers.CleanupContainer(t, container)
	require.NoError(t, err)

	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "3306/tcp")
	require.NoError(t, err)
	goDSN := fmt.Sprintf("myuser:mypassword@tcp(%s:%d)/mydb?multiStatements=true", host, port.Int())
	db, err := sql.Open("mysql", goDSN)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, mysqlInitStmt)
	require.NoError(t, err)

	dsn := fmt.Sprintf("mysql://myuser:mypassword@%s:%d/mydb", host, port.Int())
	dataPath := t.TempDir()
	outputConfig := map[string]any{
		"attach":        fmt.Sprintf("'ducklake:postgres:%s' AS ducklake (DATA_PATH '%s', DATA_INLINING_ROW_LIMIT 0)", pg.DatabaseURL, dataPath),
		"database_name": "ducklake",
		"mode":          "readwrite",
		// With host access, so that DATA_PATH can be a test directory. TestHostedSQLStoreIngestion covers DuckLakes without host access.
		"allow_host_access": true,
	}

	t.Run("retry_after_missing_column", func(t *testing.T) {
		duckLake, err := drivers.Open(t.Context(), "duckdb", "duckdb", "retry", outputConfig, storage.MustNew(t.TempDir(), nil).WithPrefix("retry", "duckdb"), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		inputHandle, err := drivers.Open(t.Context(), "mysql", "", "retry", map[string]any{"dsn": dsn}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)

		requireDuckLakeRetryAfterFailure(t, duckLake, inputHandle, "mysql", map[string]any{
			"sql": "SELECT missing_column FROM all_data_types_table;",
			"dsn": dsn,
		}, "SELECT * FROM all_data_types_table;", 2)
		require.NoError(t, inputHandle.Close())
		require.NoError(t, duckLake.Close())
	})

	t.Run("ingestion", func(t *testing.T) {
		mysqlToDuckLake(t, dsn, outputConfig)
	})
}

func mysqlToDuckLake(t *testing.T, dsn string, outputConfig map[string]any) {
	duckLake, err := drivers.Open(t.Context(), "duckdb", "duckdb", "default", outputConfig, storage.MustNew(t.TempDir(), nil).WithPrefix("default", "duckdb"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	inputHandle, err := drivers.Open(t.Context(), "mysql", "", "default", map[string]any{"dsn": dsn}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)

	opts := &drivers.ModelExecutorOptions{
		InputHandle:     inputHandle,
		InputConnector:  "mysql",
		OutputHandle:    duckLake,
		OutputConnector: "duckdb",
		Env: &drivers.ModelEnv{
			AllowHostAccess: false,
			StageChanges:    true,
		},
		PreliminaryInputProperties: map[string]any{
			"sql": "SELECT * FROM all_data_types_table;",
			"dsn": dsn,
		},
		PreliminaryOutputProperties: map[string]any{
			"table": "sink",
		},
	}
	me, err := duckLake.AsModelExecutor("default", opts)
	require.NoError(t, err)
	execOpts := &drivers.ModelExecuteOptions{
		ModelExecutorOptions: opts,
		InputProperties:      opts.PreliminaryInputProperties,
		OutputProperties:     opts.PreliminaryOutputProperties,
	}
	_, err = me.Execute(t.Context(), execOpts)
	require.NoError(t, err)
	requireDuckLakeRowCount(t, duckLake, 2)
	olap, ok := duckLake.AsOLAP("default")
	require.True(t, ok)
	tbl, err := olap.InformationSchema().Lookup(t.Context(), "", "", "sink")
	require.NoError(t, err)
	require.False(t, tbl.View)
	require.NoError(t, inputHandle.Close())
	require.NoError(t, duckLake.Close())
}
