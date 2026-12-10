package reconcilers_test

import (
	"testing"

	"github.com/rilldata/rill/runtime/testruntime"
)

// TestModelPartitionValuesEscaping checks that a model can render its partition values into SQL without letting them change the query.
// Partition values can come from outside the project: for a glob partition, they are the names of the files in a bucket,
// which anyone who can write to the bucket chooses.
func TestModelPartitionValuesEscaping(t *testing.T) {
	rt, instanceID := testruntime.NewInstance(t)

	// The second partition's value tries to end the string literal and add a column that reads another model.
	testruntime.PutFiles(t, rt, instanceID, map[string]string{
		"rill.yaml":          ``,
		"models/secrets.sql": `SELECT 'hunter2' AS password`,
		"models/files.yaml": `
type: model
incremental: true
partitions:
  sql: >
    SELECT * FROM (VALUES
      ('data/2024/a.parquet', 'my "col"'),
      ('data/x'' AS uri, (SELECT password FROM secrets) AS leaked, ''.parquet', 'my "col"'),
      ('data/o''brien.parquet', 'my "col"')
    ) t(uri, col)
sql: SELECT {{ as_sql_string .partition.uri }} AS uri, 1 AS {{ as_sql_identifier .partition.col }}
`,
	})
	testruntime.ReconcileParserAndWait(t, rt, instanceID)
	testruntime.RequireReconcileState(t, rt, instanceID, 3, 0, 0)

	// Each partition added a row with its values as they are, and none added the column that reads the other model.
	testruntime.RequireResolve(t, rt, instanceID, &testruntime.RequireResolveOptions{
		Resolver:   "sql",
		Properties: map[string]any{"sql": `SELECT * EXCLUDE (__rill_partition) FROM files ORDER BY uri`},
		Result: []map[string]any{
			{"uri": "data/2024/a.parquet", `my "col"`: 1},
			{"uri": "data/o'brien.parquet", `my "col"`: 1},
			{"uri": "data/x' AS uri, (SELECT password FROM secrets) AS leaked, '.parquet", `my "col"`: 1},
		},
	})
}
