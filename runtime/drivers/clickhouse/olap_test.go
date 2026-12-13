package clickhouse

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/drivers/clickhouse/clickhouseutil"
	"github.com/rilldata/rill/runtime/drivers/clickhouse/testclickhouse"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestClickhouseSingle(t *testing.T) {
	dsn := testclickhouse.Start(t)

	conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{"dsn": dsn, "mode": "readwrite"}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer conn.Close()
	prepareConn(t, conn)

	c := conn.(*Connection)
	olap, ok := conn.AsOLAP("default")
	require.True(t, ok)

	t.Run("WithConnection", func(t *testing.T) { testWithConnection(t, olap) })
	t.Run("DropTable", func(t *testing.T) { testDropTable(t, c, olap) })
	t.Run("DropStaleTempTables", func(t *testing.T) { testDropStaleTempTables(t, c, olap) })
	t.Run("RenameView", func(t *testing.T) { testRenameView(t, c, olap) })
	t.Run("RenameTable", func(t *testing.T) { testRenameTable(t, c, olap) })
	t.Run("CreateTableAsSelect", func(t *testing.T) { testCreateTableAsSelect(t, c) })
	t.Run("InsertTableAsSelect_WithAppend", func(t *testing.T) { testInsertTableAsSelect_WithAppend(t, c, olap) })
	t.Run("InsertTableAsSelect_WithMerge", func(t *testing.T) { testInsertTableAsSelect_WithMerge(t, c, olap) })
	t.Run("InsertTableAsSelect_WithPartitionOverwrite", func(t *testing.T) { testInsertTableAsSelect_WithPartitionOverwrite(t, c, olap) })
	t.Run("InsertTableAsSelect_WithPartitionOverwrite_DatePartition", func(t *testing.T) { testInsertTableAsSelect_WithPartitionOverwrite_DatePartition(t, c, olap) })
	t.Run("TestDictionary", func(t *testing.T) { testDictionary(t, c, olap) })
	t.Run("TestIntervalType", func(t *testing.T) { testIntervalType(t, olap) })
	t.Run("QueryAttributesAsSettings", func(t *testing.T) { testQueryAttributesAsSettings(t, olap) })
	t.Run("QueryAttributesReadonlyUser", func(t *testing.T) { testQueryAttributesReadonlyUser(t, olap, dsn) })
	t.Run("EscapeIdentifierAndStringValue", func(t *testing.T) { testEscapeIdentifierAndStringValue(t, olap) })
	t.Run("CreateTableAsSelect_WithPrePostExec", func(t *testing.T) { testCreateTableAsSelect_WithPrePostExec(t, c, olap) })
	t.Run("InsertTableAsSelect_WithPrePostExec", func(t *testing.T) { testInsertTableAsSelect_WithPrePostExec(t, c, olap) })
	t.Run("SelectInlineResults", func(t *testing.T) { testSelectInlineResults(t, olap) })
	t.Run("DateTruncExprOnDateColumns", func(t *testing.T) { testDateTruncExprOnDateColumns(t, olap) })
}

func TestClickhouseCluster(t *testing.T) {
	testmode.Expensive(t)

	dsn, cluster := testclickhouse.StartCluster(t)

	conn, err := drivers.Open(t.Context(), "clickhouse", "", "default", map[string]any{"dsn": dsn, "cluster": cluster, "mode": "readwrite"}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer conn.Close()

	c := conn.(*Connection)
	olap, ok := conn.AsOLAP("default")
	require.True(t, ok)

	prepareClusterConn(t, olap, cluster)

	t.Run("WithConnection", func(t *testing.T) { testWithConnection(t, olap) })
	t.Run("DropTable", func(t *testing.T) { testDropTable(t, c, olap) })
	t.Run("DropStaleTempTables", func(t *testing.T) { testDropStaleTempTables(t, c, olap) })
	t.Run("RenameView", func(t *testing.T) { testRenameView(t, c, olap) })
	t.Run("RenameTable", func(t *testing.T) { testRenameTable(t, c, olap) })
	t.Run("CreateTableAsSelect", func(t *testing.T) { testCreateTableAsSelect(t, c) })
	t.Run("InsertTableAsSelect_WithAppend", func(t *testing.T) { testInsertTableAsSelect_WithAppend(t, c, olap) })
	t.Run("InsertTableAsSelect_WithMerge", func(t *testing.T) { testInsertTableAsSelect_WithMerge(t, c, olap) })
	t.Run("InsertTableAsSelect_WithPartitionOverwrite", func(t *testing.T) { testInsertTableAsSelect_WithPartitionOverwrite(t, c, olap) })
	t.Run("InsertTableAsSelect_WithPartitionOverwrite_DatePartition", func(t *testing.T) { testInsertTableAsSelect_WithPartitionOverwrite_DatePartition(t, c, olap) })
	t.Run("SyncReplica_NonDefaultDatabase", func(t *testing.T) { testSyncReplicaNonDefaultDatabase(t, olap, dsn, cluster) })
	t.Run("TestDictionary", func(t *testing.T) { testDictionary(t, c, olap) })
	t.Run("QueryAttributesAsSettings", func(t *testing.T) { testQueryAttributesAsSettings(t, olap) })
	t.Run("EntityTypeRestrictedUser", func(t *testing.T) { testEntityTypeRestrictedUser(t, olap, dsn, cluster) })

}

func testWithConnection(t *testing.T, olap drivers.OLAPStore) {
	err := olap.WithConnection(context.Background(), 1, func(ctx, ensuredCtx context.Context) error {
		err := olap.Exec(ctx, &drivers.Statement{
			Query: "CREATE table tbl engine=Memory AS SELECT 1 AS id, 'Earth' AS planet",
		})
		require.NoError(t, err)

		res, err := olap.Query(ctx, &drivers.Statement{
			Query: "SELECT id, planet FROM tbl",
		})
		require.NoError(t, err)
		var (
			id     int
			planet string
		)
		for res.Next() {
			err = res.Scan(&id, &planet)
			require.NoError(t, err)
			require.Equal(t, 1, id)
		}
		require.NoError(t, res.Err())
		require.NoError(t, res.Close())
		return nil
	})
	require.NoError(t, err)
}

func testDropTable(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	ctx := context.Background()

	_, err := c.createTableAsSelect(ctx, "drop_table", "SELECT 1 AS id", &ModelOutputProperties{Engine: "MergeTree"}, "", "")
	require.NoError(t, err)
	require.NoError(t, c.dropTable(ctx, "drop_table"))
	notExists(t, olap, "drop_table")
	if c.config.Cluster != "" {
		notExists(t, olap, localTableName("drop_table"))
	}

	_, err = c.createTableAsSelect(ctx, "drop_view", "SELECT 1 AS id", &ModelOutputProperties{Typ: "VIEW"}, "", "")
	require.NoError(t, err)
	require.NoError(t, c.dropTable(ctx, "drop_view"))
	notExists(t, olap, "drop_view")

	if c.config.Cluster != "" {
		// Only the `_local` table exists if the execution was cancelled before it created the Distributed table over it.
		err = olap.Exec(ctx, &drivers.Statement{Query: fmt.Sprintf("CREATE TABLE drop_local_only_local %s (id Int32) ENGINE = MergeTree ORDER BY tuple()", c.onClusterClause())})
		require.NoError(t, err)
		require.NoError(t, c.dropTable(ctx, "drop_local_only"))
		notExists(t, olap, "drop_local_only_local")
	}
}

func testDropStaleTempTables(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	ctx := context.Background()
	props := &ModelOutputProperties{Columns: "(id Int32)", Engine: "MergeTree"}

	// A partition insert's table and a column inference view, as an interrupted execution leaves them behind.
	staleTable := tempTablePrefix + "stale_tbl_" + strings.Repeat("0", 32)
	staleView := tempTablePrefix + stagingTableNameFor("stale_tbl") + "_" + strings.Repeat("1", 32)
	require.NoError(t, c.createTable(ctx, staleTable, "", props))
	_, err := c.createTableAsSelect(ctx, staleView, "SELECT 1 AS id", &ModelOutputProperties{Typ: "VIEW"}, "", "")
	require.NoError(t, err)
	// The model's own table must be left alone.
	require.NoError(t, c.createTable(ctx, "stale_tbl", "", props))
	// Only the `_local` table exists if the execution was cancelled before it created the Distributed table over it.
	localOnly := localTableName(tempTablePrefix + "stale_tbl_" + strings.Repeat("2", 32))
	if c.config.Cluster != "" {
		err = olap.Exec(ctx, &drivers.Statement{Query: fmt.Sprintf("CREATE TABLE %s %s (id Int32) ENGINE = MergeTree ORDER BY tuple()", safeSQLName(localOnly), c.onClusterClause())})
		require.NoError(t, err)
	}

	// Tables younger than the TTL may still be written to by a running execution.
	require.NoError(t, c.dropStaleTempTables(ctx, tempTableTTL))
	require.True(t, tableExists(t, olap, staleTable))
	require.True(t, tableExists(t, olap, staleView))

	// metadata_modification_time has second resolution, so let the tables age past a zero TTL.
	time.Sleep(time.Second)
	require.NoError(t, c.dropStaleTempTables(ctx, 0))
	notExists(t, olap, staleTable)
	notExists(t, olap, staleView)
	if c.config.Cluster != "" {
		notExists(t, olap, localTableName(staleTable))
		notExists(t, olap, localOnly)
	}
	require.True(t, tableExists(t, olap, "stale_tbl"))
	require.NoError(t, c.dropTable(ctx, "stale_tbl"))
}

func testRenameView(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	ctx := context.Background()
	opts := &ModelOutputProperties{Typ: "VIEW"}
	_, err := c.createTableAsSelect(ctx, "foo_view", "SELECT 1 AS id", opts, "", "")
	require.NoError(t, err)

	_, err = c.createTableAsSelect(ctx, "bar_view", "SELECT 'city' AS name", opts, "", "")
	require.NoError(t, err)

	// rename to unknown view
	err = c.renameEntity(ctx, "foo_view", "foo_view1")
	require.NoError(t, err)

	// rename to existing view
	err = c.renameEntity(ctx, "foo_view1", "bar_view")
	require.NoError(t, err)

	// check that views no longer exist
	notExists(t, olap, "foo_view")
	notExists(t, olap, "foo_view1")

	res, err := olap.Query(ctx, &drivers.Statement{Query: "SELECT id FROM bar_view"})
	require.NoError(t, err)
	require.True(t, res.Next())
	var id int
	require.NoError(t, res.Scan(&id))
	require.Equal(t, 1, id)
	require.NoError(t, res.Close())
}

func testRenameTable(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	ctx := context.Background()
	err := c.renameEntity(ctx, "foo", "foo1")
	require.NoError(t, err)

	err = c.renameEntity(ctx, "foo1", "bar")
	require.NoError(t, err)

	notExists(t, olap, "foo")
	notExists(t, olap, "foo1")
}

func notExists(t *testing.T, olap drivers.OLAPStore, tbl string) {
	require.False(t, tableExists(t, olap, tbl), "table %q should not exist", tbl)
}

func tableExists(t *testing.T, olap drivers.OLAPStore, tbl string) bool {
	result, err := olap.Query(context.Background(), &drivers.Statement{
		Query: "EXISTS " + tbl,
	})
	require.NoError(t, err)
	require.True(t, result.Next())
	var exist bool
	require.NoError(t, result.Scan(&exist))
	require.NoError(t, result.Close())
	return exist
}

func testCreateTableAsSelect(t *testing.T, c *Connection) {
	_, err := c.createTableAsSelect(context.Background(), "tbl", "SELECT 1 AS id, 'Earth' AS planet", &ModelOutputProperties{
		Engine:                 "MergeTree",
		Table:                  "tbl",
		DistributedShardingKey: "rand()",
	}, "", "")
	require.NoError(t, err)
}

func testInsertTableAsSelect_WithAppend(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	props := &ModelOutputProperties{
		Engine:                 "MergeTree",
		Table:                  "append_tbl",
		DistributedShardingKey: "rand()",
		IncrementalStrategy:    drivers.IncrementalStrategyAppend,
	}

	_, err := c.createTableAsSelect(context.Background(), "append_tbl", "SELECT 1 AS id, 'Earth' AS planet", props, "", "")
	require.NoError(t, err)

	insertOpts := &InsertTableOptions{Strategy: drivers.IncrementalStrategyAppend}
	_, err = c.insertTableAsSelect(context.Background(), "append_tbl", "SELECT 2 AS id, 'Mars' AS planet", insertOpts, props)
	require.NoError(t, err)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT id, planet FROM append_tbl ORDER BY id"})
	require.NoError(t, err)

	var result []struct {
		ID     int
		Planet string
	}

	for res.Next() {
		var r struct {
			ID     int
			Planet string
		}
		require.NoError(t, res.Scan(&r.ID, &r.Planet))
		result = append(result, r)
	}
	require.NoError(t, err)
	require.NoError(t, res.Close())

	expected := []struct {
		ID     int
		Planet string
	}{
		{1, "Earth"},
		{2, "Mars"},
	}

	// Convert the result set to a map to represent the set
	resultSet := make(map[int]string)
	for _, r := range result {
		resultSet[r.ID] = r.Planet
	}

	// Check if the expected values are present in the result set
	for _, e := range expected {
		value, exists := resultSet[e.ID]
		require.True(t, exists, "Expected ID %d to be present in the result set", e.ID)
		require.Equal(t, e.Planet, value, "Expected planet for ID %d to be %s, but got %s", e.ID, e.Planet, value)
	}
}

func testInsertTableAsSelect_WithMerge(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	props := &ModelOutputProperties{
		Typ:                    "TABLE",
		Engine:                 "ReplacingMergeTree",
		Table:                  "tbl",
		DistributedShardingKey: "id",
		IncrementalStrategy:    drivers.IncrementalStrategyMerge,
		OrderBy:                "id",
	}
	_, err := c.createTableAsSelect(context.Background(), "merge_tbl", "SELECT generate_series AS id, 'insert' AS value FROM generate_series(0, 4)", props, "", "")
	require.NoError(t, err)

	insertOpts := &InsertTableOptions{Strategy: drivers.IncrementalStrategyMerge}
	_, err = c.insertTableAsSelect(context.Background(), "merge_tbl", "SELECT generate_series AS id, 'merge' AS value FROM generate_series(2, 5)", insertOpts, props)
	require.NoError(t, err)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT id, value FROM merge_tbl FINAL ORDER BY id"})
	require.NoError(t, err)

	resultSet := make(map[int]string)
	for res.Next() {
		var id int
		var value string
		require.NoError(t, res.Scan(&id, &value))
		resultSet[id] = value
	}
	require.NoError(t, res.Err())
	require.NoError(t, res.Close())

	expected := map[int]string{
		0: "insert",
		1: "insert",
		2: "merge",
		3: "merge",
		4: "merge",
		5: "merge",
	}

	// Check if the expected values are present in the result set
	for id, expectedValue := range expected {
		actual, exists := resultSet[id]
		require.True(t, exists, "Expected ID %d to be present in the result set", id)
		require.Equal(t, expectedValue, actual, "Expected value for ID %d to be %s, but got %s", id, expectedValue, actual)
	}
}

func testInsertTableAsSelect_WithPartitionOverwrite(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	props := &ModelOutputProperties{
		Engine:                 "MergeTree",
		Table:                  "tbl",
		DistributedShardingKey: "rand()",
		IncrementalStrategy:    drivers.IncrementalStrategyPartitionOverwrite,
		OrderBy:                "id",
		PartitionBy:            "id",
		PrimaryKey:             "id",
	}
	_, err := c.createTableAsSelect(context.Background(), "replace_tbl", "SELECT generate_series AS id, 'insert' AS value FROM generate_series(0, 4)", props, "", "")
	require.NoError(t, err)

	insertOpts := &InsertTableOptions{
		Strategy: drivers.IncrementalStrategyPartitionOverwrite,
	}
	_, err = c.insertTableAsSelect(context.Background(), "replace_tbl", "SELECT generate_series AS id, 'replace' AS value FROM generate_series(2, 5)", insertOpts, props)
	require.NoError(t, err)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT id, value FROM replace_tbl ORDER BY id"})
	require.NoError(t, err)

	var result []struct {
		ID    int
		Value string
	}

	for res.Next() {
		var r struct {
			ID    int
			Value string
		}
		require.NoError(t, res.Scan(&r.ID, &r.Value))
		result = append(result, r)
	}
	require.NoError(t, err)
	require.NoError(t, res.Close())

	expected := []struct {
		ID    int
		Value string
	}{
		{0, "insert"},
		{1, "insert"},
		{2, "replace"},
		{3, "replace"},
		{4, "replace"},
	}

	// Convert the result set to a map to represent the set
	resultSet := make(map[int]string)
	for _, r := range result {
		resultSet[r.ID] = r.Value
	}

	// Check if the expected values are present in the result set
	for _, e := range expected {
		value, exists := resultSet[e.ID]
		require.True(t, exists, "Expected ID %d to be present in the result set", e.ID)
		require.Equal(t, e.Value, value, "Expected value for ID %d to be %s, but got %s", e.ID, e.Value, value)
	}
}

func testInsertTableAsSelect_WithPartitionOverwrite_DatePartition(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	props := &ModelOutputProperties{
		Engine:                 "MergeTree",
		Table:                  "tbl",
		DistributedShardingKey: "rand()",
		IncrementalStrategy:    drivers.IncrementalStrategyPartitionOverwrite,
		OrderBy:                "dt",
		PartitionBy:            "dt",
		PrimaryKey:             "dt",
	}
	_, err := c.createTableAsSelect(context.Background(), "replace_tbl", "SELECT date_add(hour, generate_series, toDate('2024-12-01')) AS dt, 'insert' AS value FROM generate_series(0, 4)", props, "", "")
	require.NoError(t, err)

	insertOpts := &InsertTableOptions{
		Strategy: drivers.IncrementalStrategyPartitionOverwrite,
	}
	_, err = c.insertTableAsSelect(context.Background(), "replace_tbl", "SELECT date_add(hour, generate_series, toDate('2024-12-01')) AS dt, 'replace' AS value FROM generate_series(2, 5)", insertOpts, props)
	require.NoError(t, err)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT dt, value FROM replace_tbl ORDER BY dt"})
	require.NoError(t, err)

	var result []struct {
		DT    string
		Value string
	}

	for res.Next() {
		var r struct {
			DT    string
			Value string
		}
		require.NoError(t, res.Scan(&r.DT, &r.Value))
		result = append(result, r)
	}
	require.NoError(t, err)
	require.NoError(t, res.Close())

	expected := []struct {
		DT    string
		Value string
	}{
		{"2024-12-01T00:00:00Z", "insert"},
		{"2024-12-01T01:00:00Z", "insert"},
		{"2024-12-01T02:00:00Z", "replace"},
		{"2024-12-01T03:00:00Z", "replace"},
		{"2024-12-01T04:00:00Z", "replace"},
	}

	// Convert the result set to a map to represent the set
	resultSet := make(map[string]string)
	for _, r := range result {
		resultSet[r.DT] = r.Value
	}

	// Check if the expected values are present in the result set
	for _, e := range expected {
		value, exists := resultSet[e.DT]
		require.True(t, exists, "Expected DateTime %s to be present in the result set", e.DT)
		require.Equal(t, e.Value, value, "Expected value for DateTime %s to be %s, but got %s", e.DT, e.Value, value)
	}
}

func testSyncReplicaNonDefaultDatabase(t *testing.T, olap drivers.OLAPStore, dsn, cluster string) {
	ctx := context.Background()

	// create a non-default database on the cluster
	err := olap.Exec(ctx, &drivers.Statement{Query: fmt.Sprintf("CREATE DATABASE IF NOT EXISTS sync_repl_db ON CLUSTER %s", cluster)})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = olap.Exec(context.Background(), &drivers.Statement{Query: fmt.Sprintf("DROP DATABASE IF EXISTS sync_repl_db ON CLUSTER %s", cluster)})
	})

	// open a connection scoped to the non-default database (the database is taken from the DSN path)
	conn, err := drivers.Open(t.Context(), "clickhouse", "", "default", map[string]any{"dsn": dsn + "/sync_repl_db", "cluster": cluster, "mode": "readwrite"}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer conn.Close()
	c := conn.(*Connection)
	dbOLAP, ok := conn.AsOLAP("default")
	require.True(t, ok)

	props := &ModelOutputProperties{
		Engine:                 "ReplicatedMergeTree",
		Table:                  "repl_tbl",
		DistributedShardingKey: "rand()",
		IncrementalStrategy:    drivers.IncrementalStrategyPartitionOverwrite,
		OrderBy:                "id",
		PartitionBy:            "id",
		PrimaryKey:             "id",
	}
	_, err = c.createTableAsSelect(ctx, "repl_tbl", "SELECT generate_series AS id, 'insert' AS value FROM generate_series(0, 4)", props, "", "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.dropTable(context.Background(), "repl_tbl") })

	insertOpts := &InsertTableOptions{Strategy: drivers.IncrementalStrategyPartitionOverwrite}
	_, err = c.insertTableAsSelect(ctx, "repl_tbl", "SELECT generate_series AS id, 'replace' AS value FROM generate_series(2, 5)", insertOpts, props)
	require.NoError(t, err)

	res, err := dbOLAP.Query(ctx, &drivers.Statement{Query: "SELECT id, value FROM repl_tbl ORDER BY id"})
	require.NoError(t, err)

	resultSet := make(map[int]string)
	for res.Next() {
		var id int
		var value string
		require.NoError(t, res.Scan(&id, &value))
		resultSet[id] = value
	}
	require.NoError(t, res.Err())
	require.NoError(t, res.Close())

	expected := map[int]string{
		0: "insert",
		1: "insert",
		2: "replace",
		3: "replace",
		4: "replace",
		5: "replace",
	}
	require.Equal(t, expected, resultSet)
}

func testDictionary(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	props := &ModelOutputProperties{
		Typ:        "DICTIONARY",
		PrimaryKey: "id",
	}
	if c.config.Cluster == "" {
		props.DictionarySourceUser = "default"
		props.DictionarySourcePassword = "default"
	}
	_, err := c.createTableAsSelect(context.Background(), "dict", "SELECT 1 AS id, 'Earth' AS planet", props, "", "")
	require.NoError(t, err)

	err = c.renameEntity(context.Background(), "dict", "dict1")
	require.NoError(t, err)

	res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT id, planet FROM dict1"})
	require.NoError(t, err)

	require.True(t, res.Next())
	var id int
	var planet string
	require.NoError(t, res.Scan(&id, &planet))
	require.Equal(t, 1, id)
	require.Equal(t, "Earth", planet)
	require.NoError(t, res.Close())

	require.NoError(t, c.dropTable(context.Background(), "dict1"))

	// A dictionary can also be pointed at a table the user manages. Dropping the dictionary must leave that table
	// alone, since only the source tables Rill creates for a dictionary are safe to garbage collect.
	_, err = c.createTableAsSelect(context.Background(), "user_src", "SELECT 1 AS id, 'Venus' AS planet", &ModelOutputProperties{Engine: "MergeTree"}, "", "")
	require.NoError(t, err)
	_, err = c.createTableAsSelect(context.Background(), "user_dict", "", &ModelOutputProperties{
		Typ:        "DICTIONARY",
		Columns:    "(id UInt64, planet String)",
		EngineFull: "PRIMARY KEY id SOURCE(CLICKHOUSE(TABLE 'user_src')) LAYOUT(HASHED()) LIFETIME(0)",
	}, "", "")
	require.NoError(t, err)

	require.NoError(t, c.dropTable(context.Background(), "user_dict"))
	requireExists(t, olap, "user_src")
}

func requireExists(t *testing.T, olap drivers.OLAPStore, tbl string) {
	result, err := olap.Query(context.Background(), &drivers.Statement{Query: "EXISTS " + tbl})
	require.NoError(t, err)
	require.True(t, result.Next())
	var exist bool
	require.NoError(t, result.Scan(&exist))
	require.True(t, exist)
	require.NoError(t, result.Close())
}

func testIntervalType(t *testing.T, olap drivers.OLAPStore) {
	cases := []struct {
		query string
		ms    int64
	}{
		{query: "SELECT INTERVAL '1' SECOND", ms: 1000},
		{query: "SELECT INTERVAL '2' MINUTES", ms: 2 * 60 * 1000},
		{query: "SELECT INTERVAL '3' HOURS", ms: 3 * 60 * 60 * 1000},
		{query: "SELECT INTERVAL '4' DAYS", ms: 4 * 24 * 60 * 60 * 1000},
		{query: "SELECT INTERVAL '5' MONTHS", ms: 5 * 30 * 24 * 60 * 60 * 1000},
		{query: "SELECT INTERVAL '6' YEAR", ms: 6 * 365 * 24 * 60 * 60 * 1000},
	}
	for _, c := range cases {
		rows, err := olap.Query(context.Background(), &drivers.Statement{Query: c.query})
		require.NoError(t, err)
		require.Equal(t, runtimev1.Type_CODE_INTERVAL, rows.Schema.Fields[0].Type.Code)

		require.True(t, rows.Next())
		var s string
		require.NoError(t, rows.Scan(&s))
		ms, ok := clickhouseutil.ParseIntervalToMillis(s)
		require.True(t, ok)
		require.Equal(t, c.ms, ms)
		require.NoError(t, rows.Close())
	}
}

func testCreateTableAsSelect_WithPrePostExec(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	ctx := context.Background()

	// beforeCreate: create a source table that the main query will read from
	beforeCreate := "CREATE TABLE pre_exec_src ENGINE=Memory AS SELECT 1 AS id, 'Earth' AS planet"
	// afterCreate: drop the source table after the main table is created
	afterCreate := "DROP TABLE IF EXISTS pre_exec_src"

	props := &ModelOutputProperties{
		Engine: "MergeTree",
		Table:  "pre_post_tbl",
	}
	_, err := c.createTableAsSelect(ctx, "pre_post_tbl", "SELECT * FROM pre_exec_src", props, beforeCreate, afterCreate)
	require.NoError(t, err)

	// Verify: main table has the data
	res, err := olap.Query(ctx, &drivers.Statement{Query: "SELECT id, planet FROM pre_post_tbl"})
	require.NoError(t, err)
	require.True(t, res.Next())
	var id int
	var planet string
	require.NoError(t, res.Scan(&id, &planet))
	require.Equal(t, 1, id)
	require.Equal(t, "Earth", planet)
	require.NoError(t, res.Close())

	// Verify: post_exec ran — source table should be gone
	notExists(t, olap, "pre_exec_src")
}

func testInsertTableAsSelect_WithPrePostExec(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	ctx := context.Background()

	// Create the base table first
	props := &ModelOutputProperties{
		Engine:              "MergeTree",
		Table:               "pre_post_append_tbl",
		IncrementalStrategy: drivers.IncrementalStrategyAppend,
	}
	_, err := c.createTableAsSelect(ctx, "pre_post_append_tbl", "SELECT 1 AS id, 'Earth' AS planet", props, "", "")
	require.NoError(t, err)

	// Now do an incremental insert using pre/post exec
	beforeInsert := "CREATE TABLE pre_exec_insert_src ENGINE=Memory AS SELECT 2 AS id, 'Mars' AS planet"
	afterInsert := "DROP TABLE IF EXISTS pre_exec_insert_src"

	insertOpts := &InsertTableOptions{
		Strategy:     drivers.IncrementalStrategyAppend,
		BeforeInsert: beforeInsert,
		AfterInsert:  afterInsert,
	}
	_, err = c.insertTableAsSelect(ctx, "pre_post_append_tbl", "SELECT * FROM pre_exec_insert_src", insertOpts, props)
	require.NoError(t, err)

	// Verify: table has both rows
	res, err := olap.Query(ctx, &drivers.Statement{Query: "SELECT id, planet FROM pre_post_append_tbl ORDER BY id"})
	require.NoError(t, err)

	resultSet := make(map[int]string)
	for res.Next() {
		var id int
		var planet string
		require.NoError(t, res.Scan(&id, &planet))
		resultSet[id] = planet
	}
	require.NoError(t, res.Close())

	require.Equal(t, "Earth", resultSet[1])
	require.Equal(t, "Mars", resultSet[2])

	// Verify: post_exec ran — source table should be gone
	notExists(t, olap, "pre_exec_insert_src")
}

func prepareClusterConn(t *testing.T, olap drivers.OLAPStore, cluster string) {
	err := olap.Exec(context.Background(), &drivers.Statement{
		Query: fmt.Sprintf("CREATE OR REPLACE TABLE foo_local ON CLUSTER %s (bar VARCHAR, baz INTEGER) engine=MergeTree ORDER BY tuple()", cluster),
	})
	require.NoError(t, err)

	err = olap.Exec(context.Background(), &drivers.Statement{
		Query: fmt.Sprintf("CREATE OR REPLACE TABLE foo ON CLUSTER %s AS foo_local engine=Distributed(%s, currentDatabase(), foo_local, rand())", cluster, cluster),
	})
	require.NoError(t, err)

	err = olap.Exec(context.Background(), &drivers.Statement{
		Query: "INSERT INTO foo VALUES ('a', 1), ('a', 2), ('b', 3), ('c', 4)",
	})
	require.NoError(t, err)

	err = olap.Exec(context.Background(), &drivers.Statement{
		Query: fmt.Sprintf("CREATE OR REPLACE TABLE bar_local ON CLUSTER %s (bar VARCHAR, baz INTEGER) engine=MergeTree ORDER BY tuple()", cluster),
	})
	require.NoError(t, err)

	err = olap.Exec(context.Background(), &drivers.Statement{
		Query: fmt.Sprintf("CREATE OR REPLACE TABLE bar ON CLUSTER %s AS foo_local engine=Distributed(%s, currentDatabase(), foo_local, rand())", cluster, cluster),
	})
	require.NoError(t, err)

	err = olap.Exec(context.Background(), &drivers.Statement{
		Query: "INSERT INTO bar VALUES ('a', 1), ('a', 2), ('b', 3), ('c', 4)",
	})
	require.NoError(t, err)
}

func TestClickhouseReadWriteMode(t *testing.T) {
	dsn := testclickhouse.Start(t)

	t.Run("ReadOnlyMode_DisablesModelExecution", func(t *testing.T) {
		// Test default mode (read-only) with BYODB
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{"dsn": dsn}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		// Should not be able to get model executor in read-only mode
		opts := &drivers.ModelExecutorOptions{
			InputHandle:     conn,
			InputConnector:  "clickhouse",
			OutputHandle:    conn,
			OutputConnector: "clickhouse",
		}
		executor, err := conn.AsModelExecutor("default", opts)
		require.ErrorContains(t, err, "model execution is disabled")
		require.Nil(t, executor)

		// Should not be able to get model manager in read-only mode
		manager, err := conn.AsModelManager("default")
		require.ErrorContains(t, err, "model execution is disabled")
		require.Nil(t, manager)
	})

	t.Run("ExplicitReadOnlyMode_DisablesModelExecution", func(t *testing.T) {
		// Test explicit read-only mode
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":  dsn,
			"mode": "read",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		// Should not be able to get model executor
		opts := &drivers.ModelExecutorOptions{
			InputHandle:     conn,
			InputConnector:  "clickhouse",
			OutputHandle:    conn,
			OutputConnector: "clickhouse",
		}
		executor, err := conn.AsModelExecutor("default", opts)
		require.ErrorContains(t, err, "model execution is disabled")
		require.Nil(t, executor)

		// Should not be able to get model manager
		manager, err := conn.AsModelManager("default")
		require.ErrorContains(t, err, "model execution is disabled")
		require.Nil(t, manager)
	})

	t.Run("ReadWriteMode_EnablesModelExecution", func(t *testing.T) {
		// Test readwrite mode for BYODB
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":  dsn,
			"mode": "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		// Should be able to get model executor in readwrite mode
		opts := &drivers.ModelExecutorOptions{
			InputHandle:     conn,
			InputConnector:  "clickhouse",
			OutputHandle:    conn,
			OutputConnector: "clickhouse",
		}
		executor, err := conn.AsModelExecutor("default", opts)
		require.NoError(t, err, "Model executor should be available in readwrite mode")
		require.NotNil(t, executor)

		// Should be able to get model manager in readwrite mode
		manager, err := conn.AsModelManager("default")
		require.NoError(t, err)
		require.NotNil(t, manager)
	})
}

func TestClickhouseDualDSN(t *testing.T) {
	dsn := testclickhouse.Start(t)

	t.Run("SeparateReadWriteDSNs", func(t *testing.T) {
		// Test with both dsn and write_dsn specified
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":       dsn,
			"write_dsn": dsn,
			"mode":      "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		c := conn.(*Connection)
		require.NotNil(t, c.readDB)
		require.NotNil(t, c.writeDB)

		// Verify that separate connections were created
		require.NotEqual(t, c.readDB, c.writeDB, "Read and write connections should be separate when using dual DSNs")

		// Test that both connections work
		olap, ok := conn.AsOLAP("default")
		require.True(t, ok)

		// Test read operation
		res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT 1 AS test"})
		require.NoError(t, err)
		require.True(t, res.Next())
		var testVal int
		require.NoError(t, res.Scan(&testVal))
		require.Equal(t, 1, testVal)
		require.NoError(t, res.Close())

		// Test write operation
		err = olap.Exec(context.Background(), &drivers.Statement{
			Query: "CREATE TABLE dual_dsn_test (id INT) ENGINE=Memory",
		})
		require.NoError(t, err)
	})

	t.Run("OnlyWriteDSN_ShouldFail", func(t *testing.T) {
		// Test that providing only write_dsn fails
		_, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"write_dsn": dsn,
			"mode":      "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.Error(t, err)
		require.Contains(t, err.Error(), "no clickhouse connection configured")
	})

	t.Run("DualDSNWithRegularDSN_UsesDualDSN", func(t *testing.T) {
		// Test that dsn and write_dsn configuration works correctly
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":       dsn,
			"write_dsn": dsn,
			"mode":      "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		c := conn.(*Connection)
		require.NotEqual(t, c.readDB, c.writeDB, "Should use separate connections when dual DSNs are provided")

		// Verify connection works (would fail if using invalid DSN)
		olap, ok := conn.AsOLAP("default")
		require.True(t, ok)

		res, err := olap.Query(context.Background(), &drivers.Statement{Query: "SELECT 1"})
		require.NoError(t, err)
		require.NoError(t, res.Close())
	})

	t.Run("InvalidDSN_ShouldFail", func(t *testing.T) {
		// Test that invalid dsn causes failure
		_, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":       "invalid-dsn",
			"write_dsn": dsn,
			"mode":      "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to parse DSN")
	})

	t.Run("InvalidWriteDSN_ShouldFail", func(t *testing.T) {
		// Test that invalid write_dsn causes failure
		_, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":       dsn,
			"write_dsn": "invalid-dsn",
			"mode":      "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to parse write DSN")
	})

	t.Run("SingleDSN_SharedConnection", func(t *testing.T) {
		// Test that single DSN still uses shared connection (backward compatibility)
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":  dsn,
			"mode": "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		c := conn.(*Connection)
		require.NotNil(t, c.readDB)
		require.NotNil(t, c.writeDB)

		// Should use the same connection for both read and write when using single DSN
		require.Equal(t, c.readDB, c.writeDB, "Read and write should share connection when using single DSN")
	})

	t.Run("NoConfiguration_ShouldFail", func(t *testing.T) {
		// Test that providing no valid configuration fails with appropriate error
		_, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"mode": "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.Error(t, err)
		require.Contains(t, err.Error(), "no clickhouse connection configured")
	})
}

func TestClickhouseDualDSNFunctionality(t *testing.T) {
	dsn := testclickhouse.Start(t)

	t.Run("ReadWriteOperationsWithDualDSN", func(t *testing.T) {
		// Test that both read and write operations work with dual DSN setup
		conn, err := driver{}.Open(t.Context(), "", "default", map[string]any{
			"dsn":       dsn,
			"write_dsn": dsn,
			"mode":      "readwrite",
		}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		defer conn.Close()

		c := conn.(*Connection)
		olap, ok := conn.AsOLAP("default")
		require.True(t, ok)

		// Create a test table using write connection
		err = olap.Exec(context.Background(), &drivers.Statement{
			Query: "CREATE TABLE dual_test (id INT, name VARCHAR) ENGINE=Memory",
		})
		require.NoError(t, err)

		// Insert data using write connection
		err = olap.Exec(context.Background(), &drivers.Statement{
			Query: "INSERT INTO dual_test VALUES (1, 'test1'), (2, 'test2')",
		})
		require.NoError(t, err)

		// Read data using read connection
		res, err := olap.Query(context.Background(), &drivers.Statement{
			Query: "SELECT id, name FROM dual_test ORDER BY id",
		})
		require.NoError(t, err)

		var results []struct {
			ID   int
			Name string
		}
		for res.Next() {
			var r struct {
				ID   int
				Name string
			}
			require.NoError(t, res.Scan(&r.ID, &r.Name))
			results = append(results, r)
		}
		require.NoError(t, res.Close())

		require.Len(t, results, 2)
		require.Equal(t, 1, results[0].ID)
		require.Equal(t, "test1", results[0].Name)
		require.Equal(t, 2, results[1].ID)
		require.Equal(t, "test2", results[1].Name)

		// Test model operations with dual DSN
		testDualDSNModelOperations(t, c, olap)
	})
}

func testDualDSNModelOperations(t *testing.T, c *Connection, olap drivers.OLAPStore) {
	// Test that model operations work correctly with dual DSN setup
	props := &ModelOutputProperties{
		Engine:              "Memory",
		Table:               "dual_dsn_model_test",
		IncrementalStrategy: drivers.IncrementalStrategyAppend,
	}

	// Create table using model operations (should use write connection)
	_, err := c.createTableAsSelect(context.Background(), "dual_dsn_model_test", "SELECT 1 AS id, 'initial' AS status", props, "", "")
	require.NoError(t, err)

	// Insert more data using model operations (should use write connection)
	insertOpts := &InsertTableOptions{Strategy: drivers.IncrementalStrategyAppend}
	_, err = c.insertTableAsSelect(context.Background(), "dual_dsn_model_test", "SELECT 2 AS id, 'added' AS status", insertOpts, props)
	require.NoError(t, err)

	// Query the results (should use read connection)
	res, err := olap.Query(context.Background(), &drivers.Statement{
		Query: "SELECT id, status FROM dual_dsn_model_test ORDER BY id",
	})
	require.NoError(t, err)

	var results []struct {
		ID     int
		Status string
	}
	for res.Next() {
		var r struct {
			ID     int
			Status string
		}
		require.NoError(t, res.Scan(&r.ID, &r.Status))
		results = append(results, r)
	}
	require.NoError(t, res.Close())

	require.Len(t, results, 2)
	require.Equal(t, 1, results[0].ID)
	require.Equal(t, "initial", results[0].Status)
	require.Equal(t, 2, results[1].ID)
	require.Equal(t, "added", results[1].Status)
}

func testQueryAttributesAsSettings(t *testing.T, olap drivers.OLAPStore) {
	ctx := context.Background()

	t.Run("SingleQueryAttribute", func(t *testing.T) {
		res, err := olap.Query(ctx, &drivers.Statement{
			Query: "SELECT getSetting('max_threads') as max_threads",
			QueryAttributes: map[string]string{
				"max_threads": "1",
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.True(t, res.Next())
		var maxThreads int
		require.NoError(t, res.Scan(&maxThreads))
		require.Equal(t, 1, maxThreads)
		err = res.Close()
		require.NoError(t, err)
	})

	t.Run("MultipleQueryAttributes", func(t *testing.T) {
		res, err := olap.Query(ctx, &drivers.Statement{
			Query: "SELECT getSetting('max_threads') as max_threads, getSetting('max_memory_usage') as max_memory, getSetting('max_execution_time') as max_exec_time",
			QueryAttributes: map[string]string{
				"max_threads":        "1",
				"max_memory_usage":   "1000000",
				"max_execution_time": "10",
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.True(t, res.Next())
		var maxThreads int
		var maxMemory int64
		var maxExecTime int
		require.NoError(t, res.Scan(&maxThreads, &maxMemory, &maxExecTime))
		require.Equal(t, 1, maxThreads)
		require.Equal(t, int64(1000000), maxMemory)
		require.Equal(t, 10, maxExecTime)
		err = res.Close()
		require.NoError(t, err)
	})

	t.Run("EmptyQueryAttributes", func(t *testing.T) {
		res, err := olap.Query(ctx, &drivers.Statement{
			Query:           "SELECT 1",
			QueryAttributes: map[string]string{},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		err = res.Close()
		require.NoError(t, err)
	})

	t.Run("NilQueryAttributes", func(t *testing.T) {
		res, err := olap.Query(ctx, &drivers.Statement{
			Query:           "SELECT 1",
			QueryAttributes: nil,
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		err = res.Close()
		require.NoError(t, err)
	})

	t.Run("QueryAttributeWithExistingPrefix", func(t *testing.T) {
		res, err := olap.Query(ctx, &drivers.Statement{
			Query: "SELECT getSetting('max_threads') as max_threads, getSetting('max_memory_usage') as max_memory",
			QueryAttributes: map[string]string{
				"max_threads":      "1",
				"max_memory_usage": "1000000",
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.True(t, res.Next())
		var maxThreads int
		var maxMemory int64
		require.NoError(t, res.Scan(&maxThreads, &maxMemory))
		require.Equal(t, 1, maxThreads)
		require.Equal(t, int64(1000000), maxMemory)
		err = res.Close()
		require.NoError(t, err)
	})

	t.Run("CustomWithPrefix", func(t *testing.T) {
		res, err := olap.Query(ctx, &drivers.Statement{
			Query: "SELECT getSetting('custom_test')",
			QueryAttributes: map[string]string{
				"custom_test": "value", // The testclickhouse has `custom_` configured as a valid custom setting prefix
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		require.True(t, res.Next())
		var customSetting string
		require.NoError(t, res.Scan(&customSetting))
		require.Equal(t, "value", customSetting)
		err = res.Close()
		require.NoError(t, err)
	})

	t.Run("CustomWithoutPrefix", func(t *testing.T) {
		_, err := olap.Query(ctx, &drivers.Statement{
			Query: "SELECT getSetting('foo')",
			QueryAttributes: map[string]string{
				"foo": "value",
			},
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "neither a builtin setting nor")
	})
}

// testEscapeIdentifierAndStringValue checks that escaped identifiers and string literals round-trip through ClickHouse,
// including through clickhouse-go's argument binding and through query attributes, which are appended to the query as settings.
func testEscapeIdentifierAndStringValue(t *testing.T, olap drivers.OLAPStore) {
	values := []string{
		`x\", 1 AS injected --`,
		`x\', 1 AS injected --`,
		`x\", 1 AS injected /*`,
		`trailing\`,
		`a\"b`,
		`a\\"b`,
		`\x41\n`,
		"tab\tand\nnewline",
		`'single' "double" ` + "`back`",
		"a?b",
		`\?`,
		"$1 $$ @name",
	}
	for _, v := range values {
		t.Run(v, func(t *testing.T) {
			// Without arguments, the query is sent as is.
			res, err := olap.Query(t.Context(), &drivers.Statement{
				Query: fmt.Sprintf("SELECT %s AS %s", DialectClickhouse.EscapeStringValue(v), DialectClickhouse.EscapeIdentifier(v)),
			})
			require.NoError(t, err)
			require.Len(t, res.Schema.Fields, 1)
			require.Equal(t, v, res.Schema.Fields[0].Name)
			require.True(t, res.Next())
			var got string
			require.NoError(t, res.Scan(&got))
			require.Equal(t, v, got)
			require.NoError(t, res.Close())

			// With arguments, clickhouse-go substitutes them into the query text before sending it.
			res, err = olap.Query(t.Context(), &drivers.Statement{
				Query: fmt.Sprintf("SELECT %s AS %s, ? AS arg", DialectClickhouse.EscapeStringValue(v), DialectClickhouse.EscapeIdentifier(v)),
				Args:  []any{"value"},
			})
			require.NoError(t, err)
			require.Len(t, res.Schema.Fields, 2)
			require.Equal(t, v, res.Schema.Fields[0].Name)
			require.Equal(t, "arg", res.Schema.Fields[1].Name)
			require.True(t, res.Next())
			var arg string
			require.NoError(t, res.Scan(&got, &arg))
			require.Equal(t, v, got)
			require.Equal(t, "value", arg)
			require.NoError(t, res.Close())

			// Query attributes are appended to the query as settings.
			res, err = olap.Query(t.Context(), &drivers.Statement{
				Query:           "SELECT getSetting('custom_test') AS custom_test, ? AS arg",
				Args:            []any{"value"},
				QueryAttributes: map[string]string{"custom_test": v},
			})
			require.NoError(t, err)
			require.Len(t, res.Schema.Fields, 2)
			require.True(t, res.Next())
			require.NoError(t, res.Scan(&got, &arg))
			require.Equal(t, v, got)
			require.Equal(t, "value", arg)
			require.NoError(t, res.Close())
		})
	}

	// clickhouse-go renders a map's keys and a struct's fields into the query text without escaping them.
	key := `a','b')['a'] = 'b' UNION ALL SELECT 'injected' --`
	unsafe := []any{
		map[string]any{key: "b"},
		[]any{"a", map[string]any{key: "b"}},
		struct{ V string }{key},
	}
	for _, arg := range unsafe {
		_, err := olap.Query(t.Context(), &drivers.Statement{Query: "SELECT ? AS arg", Args: []any{arg}})
		require.ErrorContains(t, err, "unsupported argument")
	}

	// Lists, times and Stringers are safe.
	res, err := olap.Query(t.Context(), &drivers.Statement{
		Query: "SELECT has(?, 'b') AS has, toString(?) AS ts, ? AS dur",
		Args:  []any{[]any{"a", "b"}, time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), time.Second},
	})
	require.NoError(t, err)
	require.True(t, res.Next())
	var has bool
	var ts, dur string
	require.NoError(t, res.Scan(&has, &ts, &dur))
	require.True(t, has)
	require.Equal(t, "2024-01-02 03:04:05", ts)
	require.Equal(t, "1s", dur)
	require.NoError(t, res.Close())
}

func testQueryAttributesReadonlyUser(t *testing.T, olap drivers.OLAPStore, dsn string) {
	ctx := context.Background()
	const (
		username = "rill_readonly"
		password = "test_password"
	)

	require.NoError(t, olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf("CREATE USER %s IDENTIFIED WITH sha256_password BY %s SETTINGS readonly = 1", safeSQLName(username), safeSQLString(password)),
	}))
	t.Cleanup(func() {
		_ = olap.Exec(context.Background(), &drivers.Statement{Query: fmt.Sprintf("DROP USER IF EXISTS %s", safeSQLName(username))})
	})
	require.NoError(t, olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf("GRANT SELECT ON *.* TO %s", safeSQLName(username)),
	}))

	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.User = url.UserPassword(username, password)
	handle, err := drivers.Open(t.Context(), "clickhouse", "", "readonly", map[string]any{"dsn": u.String()}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer handle.Close()
	require.False(t, handle.(*Connection).supportSettings)

	readonlyOLAP, ok := handle.AsOLAP("default")
	require.True(t, ok)

	// Queries without attributes still work
	res, err := readonlyOLAP.Query(ctx, &drivers.Statement{Query: "SELECT 1"})
	require.NoError(t, err)
	require.NoError(t, res.Close())

	// Attributes are not silently dropped
	_, err = readonlyOLAP.Query(ctx, &drivers.Statement{
		Query:           "SELECT getSetting('custom_test')",
		QueryAttributes: map[string]string{"custom_test": "value"},
	})
	require.ErrorContains(t, err, "readonly")

	// Connector query settings are not silently dropped
	handle, err = drivers.Open(t.Context(), "clickhouse", "", "readonly", map[string]any{"dsn": u.String(), "query_settings": "max_execution_time = 123"}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer handle.Close()
	readonlyOLAP, ok = handle.AsOLAP("default")
	require.True(t, ok)
	_, err = readonlyOLAP.Query(ctx, &drivers.Statement{Query: "SELECT 1"})
	require.ErrorContains(t, err, "readonly")
}

func testEntityTypeRestrictedUser(t *testing.T, olap drivers.OLAPStore, dsn, cluster string) {
	ctx := context.Background()
	const (
		username = "rill_restricted"
		password = "test_password"
	)

	require.NoError(t, olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf("CREATE USER %s ON CLUSTER %s IDENTIFIED WITH sha256_password BY %s", safeSQLName(username), safeSQLName(cluster), safeSQLString(password)),
	}))
	t.Cleanup(func() {
		_ = olap.Exec(context.Background(), &drivers.Statement{Query: fmt.Sprintf("DROP USER IF EXISTS %s ON CLUSTER %s", safeSQLName(username), safeSQLName(cluster))})
	})
	require.NoError(t, olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf("GRANT ON CLUSTER %s SELECT ON default.* TO %s", safeSQLName(cluster), safeSQLName(username)),
	}))
	require.NoError(t, olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf("GRANT ON CLUSTER %s CLUSTER, REMOTE ON *.* TO %s", safeSQLName(cluster), safeSQLName(username)),
	}))

	// create a dedicated table: other subtests rename or drop the shared tables created by prepareClusterConn
	require.NoError(t, olap.Exec(ctx, &drivers.Statement{
		Query: fmt.Sprintf("CREATE OR REPLACE TABLE entity_type_restricted ON CLUSTER %s (x Int32) engine=MergeTree ORDER BY x", safeSQLName(cluster)),
	}))
	t.Cleanup(func() {
		_ = olap.Exec(context.Background(), &drivers.Statement{Query: fmt.Sprintf("DROP TABLE IF EXISTS entity_type_restricted ON CLUSTER %s", safeSQLName(cluster))})
	})

	restrictedDSN := strings.Replace(dsn, "clickhouse://default@", fmt.Sprintf("clickhouse://%s:%s@", username, password), 1)
	handle, err := drivers.Open(t.Context(), "clickhouse", "", "restricted", map[string]any{"dsn": restrictedDSN, "cluster": cluster}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer handle.Close()

	restrictedConnection := handle.(*Connection)
	typ, err := restrictedConnection.entityType(ctx, "default", "entity_type_restricted")
	require.NoError(t, err)
	require.Equal(t, "TABLE", typ)

	exists, err := restrictedConnection.checkBillingTableExists(ctx, cluster)
	require.NoError(t, err)
	require.False(t, exists)
}

// testSelectInlineResults checks that query results can be inlined in a VALUES clause that preserves their types.
// UUID and Decimal values are bound as strings, so they must be cast back to their ClickHouse type to stay joinable with the original columns.
func testSelectInlineResults(t *testing.T, olap drivers.OLAPStore) {
	ctx := context.Background()
	res, err := olap.Query(ctx, &drivers.Statement{
		Query: `SELECT * FROM (
				SELECT toUUID('6ba7b810-9dad-11d1-80b4-00c04fd430c8') AS id, toNullable(toUUID('6ba7b811-9dad-11d1-80b4-00c04fd430c8')) AS nid, toDecimal64(1.25, 2) AS price, toNullable(toDecimal128(-3.5, 4)) AS nprice, 'a' AS name, toDate('2024-01-02') AS day
				UNION ALL
				SELECT toUUID('6ba7b812-9dad-11d1-80b4-00c04fd430c8'), NULL, toDecimal64(0, 2), NULL, 'b', toDate('2024-01-03')
			) ORDER BY name`,
	})
	require.NoError(t, err)
	defer res.Close()

	sql, args, dimVals, err := olap.Dialect().SelectInlineResults(res)
	require.NoError(t, err)
	require.Len(t, dimVals, 2)
	require.Contains(t, sql, "CAST(? AS UUID)")
	require.Contains(t, sql, "CAST(? AS Nullable(UUID))")
	require.Contains(t, sql, "CAST(? AS Decimal(18, 2))")
	require.Contains(t, sql, "CAST(? AS Nullable(Decimal(38, 4)))")
	require.Contains(t, sql, "toDate(?)")

	// Round-trip the inlined results through ClickHouse and check the values and the types they come back with.
	rows, err := olap.Query(ctx, &drivers.Statement{
		Query: fmt.Sprintf(`SELECT toTypeName(id) AS id_type, toString(id) AS id_text, toTypeName(nid) AS nid_type, ifNull(toString(nid), '<null>') AS nid_text, toTypeName(price) AS price_type, toString(price) AS price_text, toTypeName(nprice) AS nprice_type, ifNull(toString(nprice), '<null>') AS nprice_text, name, toTypeName(day) AS day_type, toString(day) AS day_text FROM (%s) ORDER BY name`, sql),
		Args:  args,
	})
	require.NoError(t, err)
	defer rows.Close()

	var got []map[string]any
	for rows.Next() {
		row := make(map[string]any)
		require.NoError(t, rows.MapScan(row))
		got = append(got, row)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []map[string]any{
		{
			"id_type": "UUID", "id_text": "6ba7b810-9dad-11d1-80b4-00c04fd430c8",
			"nid_type": "Nullable(UUID)", "nid_text": "6ba7b811-9dad-11d1-80b4-00c04fd430c8",
			"price_type": "Decimal(18, 2)", "price_text": "1.25",
			"nprice_type": "Nullable(Decimal(38, 4))", "nprice_text": "-3.5",
			"name":     "a",
			"day_type": "Date", "day_text": "2024-01-02",
		},
		{
			"id_type": "UUID", "id_text": "6ba7b812-9dad-11d1-80b4-00c04fd430c8",
			"nid_type": "Nullable(UUID)", "nid_text": "<null>",
			"price_type": "Decimal(18, 2)", "price_text": "0",
			"nprice_type": "Nullable(Decimal(38, 4))", "nprice_text": "<null>",
			"name":     "b",
			"day_type": "Date", "day_text": "2024-01-03",
		},
	}, got)
}

// testDateTruncExprOnDateColumns checks that the time floor expression for Date and Date32 columns runs at every grain,
// including the sub-day grains that ClickHouse's date_trunc rejects for plain Date values.
// It also covers Date values of unknown type, such as the expression built for comparison time offsets.
func testDateTruncExprOnDateColumns(t *testing.T, olap drivers.OLAPStore) {
	ctx := context.Background()
	err := olap.Exec(ctx, &drivers.Statement{Query: "CREATE TABLE date_trunc_dates (d Date, d32 Date32, v UInt8) ENGINE = MergeTree ORDER BY d"})
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = olap.Exec(context.Background(), &drivers.Statement{Query: "DROP TABLE IF EXISTS date_trunc_dates"})
	})
	err = olap.Exec(ctx, &drivers.Statement{Query: "INSERT INTO date_trunc_dates VALUES ('2024-01-02', '2024-01-02', 1), ('2024-01-02', '2024-01-02', 2), ('2024-01-03', '2024-01-03', 3)"})
	require.NoError(t, err)

	// Every value in a Date column is midnight, so the sub-day grains bucket like the day grain.
	daily := map[string]uint64{"2024-01-02 00:00:00": 3, "2024-01-03 00:00:00": 3}
	cases := []struct {
		grain runtimev1.TimeGrain
		want  map[string]uint64
	}{
		{grain: runtimev1.TimeGrain_TIME_GRAIN_HOUR, want: daily},
		{grain: runtimev1.TimeGrain_TIME_GRAIN_MINUTE, want: daily},
		{grain: runtimev1.TimeGrain_TIME_GRAIN_10_MINUTE, want: daily},
		{grain: runtimev1.TimeGrain_TIME_GRAIN_6_HOUR, want: daily},
		{grain: runtimev1.TimeGrain_TIME_GRAIN_DAY, want: daily},
		{grain: runtimev1.TimeGrain_TIME_GRAIN_MONTH, want: map[string]uint64{"2024-01-01 00:00:00": 6}},
	}
	// The comparison time offset path shifts the time column by whole days, which keeps it a Date, and passes the result without a type.
	shifted, err := olap.Dialect().IntervalSubtract(`"d"`, "0", runtimev1.TimeGrain_TIME_GRAIN_DAY)
	require.NoError(t, err)
	dims := []*runtimev1.MetricsViewSpec_Dimension{
		{Name: "d", Column: "d", DataType: &runtimev1.Type{Code: runtimev1.Type_CODE_DATE}},
		{Name: "d32", Column: "d32", DataType: &runtimev1.Type{Code: runtimev1.Type_CODE_DATE}},
		{Name: "d_untyped", Column: "d"},
		{Name: "d_shifted", Expression: shifted},
	}
	for _, dim := range dims {
		for _, c := range cases {
			expr, err := olap.Dialect().DateTruncExpr(dim, c.grain, "UTC", 1, 1)
			require.NoError(t, err)

			rows, err := olap.Query(ctx, &drivers.Statement{Query: fmt.Sprintf("SELECT %s AS t, sum(v) AS v FROM date_trunc_dates GROUP BY 1 ORDER BY 1", expr)})
			require.NoError(t, err, "dimension %s at grain %s", dim.Name, c.grain)
			require.Equal(t, runtimev1.Type_CODE_TIMESTAMP, rows.Schema.Fields[0].Type.Code)

			got := map[string]uint64{}
			for rows.Next() {
				var ts time.Time
				var v uint64
				require.NoError(t, rows.Scan(&ts, &v))
				got[ts.UTC().Format(time.DateTime)] = v
			}
			require.NoError(t, rows.Close())
			require.Equal(t, c.want, got, "dimension %s at grain %s", dim.Name, c.grain)
		}
	}
}
