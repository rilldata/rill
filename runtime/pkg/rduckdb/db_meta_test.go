package rduckdb

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestTamperedTableMeta checks that metadata files, which queries can write to when access is restricted,
// cannot make the DB delete or copy files outside its local path.
func TestTamperedTableMeta(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	localPath := filepath.Join(root, "instance", "duckdb")
	victim := filepath.Join(root, "victim")
	require.NoError(t, os.MkdirAll(victim, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(victim, "data.txt"), []byte("victim"), 0o644))

	newDB := func() DB {
		db, err := NewDB(ctx, &DBOptions{
			LocalPath:      localPath,
			MemoryLimitGB:  1,
			CPU:            1,
			ReadWriteRatio: 0.5,
			Logger:         zap.NewNop(),
		})
		require.NoError(t, err)
		return db
	}

	db := newDB()
	_, err := db.CreateTableAsSelect(ctx, "t", "SELECT 1 AS x", &CreateTableOptions{})
	require.NoError(t, err)
	require.NoError(t, db.Close())

	for _, meta := range []string{
		`{"name":"t","version":"../../../victim","created_version":"1","type":"VIEW","sql":"SELECT 1 AS x"}`,
		`{"name":"t","version":"../../../victim","created_version":"1","type":"TABLE"}`,
		`{"name":"../../victim","version":"1","created_version":"1","type":"VIEW","sql":"SELECT 1 AS x"}`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(localPath, "t", "meta.json"), []byte(meta), 0o644))

		// Reopen the DB (as after a restart) and replace, mutate and drop the table.
		db = newDB()
		_, err = db.CreateTableAsSelect(ctx, "t", "SELECT 2 AS x", &CreateTableOptions{})
		require.NoError(t, err, meta)
		_, err = db.MutateTable(ctx, "t", nil, execFn("INSERT INTO t VALUES (3)"))
		require.NoError(t, err, meta)
		require.NoError(t, db.DropTable(ctx, "t"), meta)
		_, err = db.CreateTableAsSelect(ctx, "t", "SELECT 1 AS x", &CreateTableOptions{})
		require.NoError(t, err, meta)
		require.NoError(t, db.Close())

		require.FileExists(t, filepath.Join(victim, "data.txt"), meta)
	}
}

// TestTamperedLegacyVersion checks that the migration from the legacy layout does not use an invalid version.txt to construct paths.
func TestTamperedLegacyVersion(t *testing.T) {
	root := t.TempDir()
	localPath := filepath.Join(root, "instance", "duckdb")
	victim := filepath.Join(root, "victim.db")
	require.NoError(t, os.WriteFile(victim, []byte("victim"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(localPath, "t"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(localPath, "t", "version.txt"), []byte("../../../victim"), 0o644))

	db, err := NewDB(t.Context(), &DBOptions{
		LocalPath:      localPath,
		MemoryLimitGB:  1,
		CPU:            1,
		ReadWriteRatio: 0.5,
		Logger:         zap.NewNop(),
	})
	if err == nil {
		require.NoError(t, db.Close())
	}
	require.FileExists(t, victim)
	require.NoDirExists(t, filepath.Join(root, "victim"))
}

func TestTableMetaValidate(t *testing.T) {
	valid := tableMeta{Name: "t", Version: "1731600000000", CreatedVersion: "1731600000000", Type: "TABLE"}
	require.NoError(t, valid.validate("t"))
	for _, m := range []tableMeta{
		{Name: "u", Version: "1", CreatedVersion: "1", Type: "TABLE"},
		{Name: "t", Version: "", CreatedVersion: "1", Type: "TABLE"},
		{Name: "t", Version: "..", CreatedVersion: "1", Type: "TABLE"},
		{Name: "t", Version: "1/../2", CreatedVersion: "1", Type: "VIEW"},
		{Name: "t", Version: "1", CreatedVersion: "../1", Type: "VIEW"},
		{Name: "t", Version: "1", CreatedVersion: "1", Type: "OTHER"},
	} {
		require.Error(t, m.validate("t"), m)
	}
}
