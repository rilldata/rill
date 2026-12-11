package sqlite

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gocloud.dev/blob"
	"gocloud.dev/blob/fileblob"
)

func TestBackupAndRestore(t *testing.T) {
	// File paths for the test
	tmpdir := t.TempDir()
	dbPath := filepath.Join(tmpdir, "data.sqlite")
	storageDir := filepath.Join(tmpdir, "storage")
	bucketDir := filepath.Join(storageDir, "bucket")

	// Create local bucket
	bucket, err := fileblob.OpenBucket(bucketDir, &fileblob.Options{CreateDir: true})
	require.NoError(t, err)
	// Production scopes the bucket to the backup directory; see connection_cache.go and startBackups().
	bucket = blob.PrefixedBucket(bucket, "shared/metastore/test-restore/")

	cfg := map[string]any{
		"dsn":                dbPath,
		"id":                 "test-restore",
		"backups_enable":     true,
		"encryption_keyring": testKeyring("k1"),
	}

	// Create an encrypted metastore with secrets in every encrypted column, then back it up.
	h, err := driver{}.Open(t.Context(), "", "", cfg, storage.MustNew(storageDir, nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, h.Migrate(t.Context()))
	inst, resourceData := createInstanceWithSecrets(t, h, "a")
	now := time.Now()
	catalog, ok := h.AsCatalogStore("a")
	require.True(t, ok)
	require.NoError(t, catalog.InsertAISession(t.Context(), &drivers.AISession{ID: "s", InstanceID: "a", CreatedOn: now, UpdatedOn: now}))
	require.NoError(t, catalog.InsertAIMessage(t.Context(), &drivers.AIMessage{ID: "m", SessionID: "s", ContentType: "text", Content: "hello", CreatedOn: now, UpdatedOn: now}))

	// The secrets must not appear anywhere in the local database file.
	requireNoSecret(t, dbPath)

	require.NoError(t, h.(*connection).backup(t.Context(), bucket))
	require.NoError(t, h.Close())

	// Nor in the uploaded snapshot.
	snapshot, err := bucket.ReadAll(t.Context(), backupSnapshotName)
	require.NoError(t, err)
	require.False(t, bytes.Contains(snapshot, []byte(testSecret)), "snapshot contains a plaintext secret")

	// Nor in the catalog's Parquet export, which is written from a decrypted copy.
	duckdb, err := sqlx.Open("duckdb", "")
	require.NoError(t, err)
	defer duckdb.Close()
	var leaks int
	require.NoError(t, duckdb.QueryRowContext(t.Context(), fmt.Sprintf(`SELECT count(*) FROM read_parquet('%s') WHERE data::VARCHAR LIKE '%%%s%%'`, filepath.Join(bucketDir, "shared/metastore/test-restore/catalog.parquet"), testSecret)).Scan(&leaks))
	require.Zero(t, leaks)

	// Simulate the loss of the local database file.
	require.NoError(t, os.Remove(dbPath))

	// The restore fails without the key the snapshot was encrypted with, and leaves no database behind.
	for keyring, msg := range map[string]string{
		"":                    "not in the metastore encryption keyring",
		testKeyring("k2"):     "not in the metastore encryption keyring",
		testKeyringZero("k1"): "not the one",
	} {
		var keys []metastoreKey
		if keyring != "" {
			keys = must(parseKeyring(keyring, "test-restore"))
		}
		require.ErrorContains(t, restoreBackup(t.Context(), bucket, dbPath, keys, zap.NewNop()), msg)
		require.NoFileExists(t, dbPath)
	}
	// A snapshot only decrypts for the metastore ID it was taken for.
	require.ErrorContains(t, restoreBackup(t.Context(), bucket, dbPath, must(parseKeyring(testKeyring("k1"), "other-backup")), zap.NewNop()), "not the one")
	require.NoFileExists(t, dbPath)

	// Restore with the right key, and check that the instance, its secrets and the catalog are back.
	require.NoError(t, restoreBackup(t.Context(), bucket, dbPath, must(parseKeyring(testKeyring("k1"), "test-restore")), zap.NewNop()))
	h, err = driver{}.Open(t.Context(), "", "", cfg, storage.MustNew(storageDir, nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer h.Close()
	require.NoError(t, h.Migrate(t.Context()))
	requireInstanceWithSecrets(t, h, inst, resourceData)
	catalog, ok = h.AsCatalogStore("a")
	require.True(t, ok)
	msgs, err := catalog.FindAIMessages(t.Context(), "s")
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	require.Equal(t, "hello", msgs[0].Content)
}

func TestRestoreUnencryptedSnapshot(t *testing.T) {
	tmpdir := t.TempDir()
	bucket, err := fileblob.OpenBucket(filepath.Join(tmpdir, "bucket"), &fileblob.Options{CreateDir: true})
	require.NoError(t, err)

	// Snapshots taken before the metastore was encrypted hold their secrets in plaintext.
	srcPath := filepath.Join(tmpdir, "src.sqlite")
	h, err := driver{}.Open(t.Context(), "", "", map[string]any{"dsn": srcPath}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, h.Migrate(t.Context()))
	inst, resourceData := createInstanceWithSecrets(t, h, "a")
	snapshotPath := filepath.Join(tmpdir, backupSnapshotName)
	_, err = h.(*connection).db.ExecContext(t.Context(), fmt.Sprintf("VACUUM INTO '%s'", snapshotPath))
	require.NoError(t, err)
	require.NoError(t, h.Close())
	require.NoError(t, bucket.WriteAll(t.Context(), backupSnapshotName, must(os.ReadFile(snapshotPath)), nil))

	// They restore with or without a keyring; with a keyring, Migrate encrypts them.
	for i, keyring := range []string{"", testKeyring("k1")} {
		var keys []metastoreKey
		if keyring != "" {
			keys = must(parseKeyring(keyring, ""))
		}
		dbPath := filepath.Join(tmpdir, fmt.Sprintf("data%d.sqlite", i))
		require.NoError(t, restoreBackup(t.Context(), bucket, dbPath, keys, zap.NewNop()))
		h, err := driver{}.Open(t.Context(), "", "", map[string]any{"dsn": dbPath, "encryption_keyring": keyring}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err)
		require.NoError(t, h.Migrate(t.Context()))
		requireInstanceWithSecrets(t, h, inst, resourceData)
		require.NoError(t, h.Close())
		if keyring != "" {
			requireNoSecret(t, dbPath)
		}
	}
}

func TestRestoreCorruptSnapshot(t *testing.T) {
	tmpdir := t.TempDir()
	dbPath := filepath.Join(tmpdir, "data.sqlite")

	bucket, err := fileblob.OpenBucket(filepath.Join(tmpdir, "bucket"), &fileblob.Options{CreateDir: true})
	require.NoError(t, err)
	bucket = blob.PrefixedBucket(bucket, "shared/metastore/test-corrupt/")
	require.NoError(t, bucket.WriteAll(t.Context(), backupSnapshotName, []byte("not a database"), nil))

	// The restore must fail rather than leave a broken database behind for the next backup to overwrite.
	require.Error(t, restoreBackup(t.Context(), bucket, dbPath, nil, zap.NewNop()))
	require.NoFileExists(t, dbPath)
	require.NoFileExists(t, dbPath+".restore")
}

func TestRestoreMissingSnapshot(t *testing.T) {
	tmpdir := t.TempDir()
	bucket, err := fileblob.OpenBucket(filepath.Join(tmpdir, "bucket"), &fileblob.Options{CreateDir: true})
	require.NoError(t, err)
	bucket = blob.PrefixedBucket(bucket, "shared/metastore/test-missing/")

	// An empty backup directory is the normal case for a new deployment, so it must not be an error.
	dbPath := filepath.Join(tmpdir, "data.sqlite")
	require.NoError(t, restoreBackup(t.Context(), bucket, dbPath, nil, zap.NewNop()))
	require.NoFileExists(t, dbPath)

	// A key that merely shares a prefix with the snapshot is not a snapshot.
	require.NoError(t, bucket.WriteAll(t.Context(), backupSnapshotName+".old", []byte("decoy"), nil))
	require.NoError(t, restoreBackup(t.Context(), bucket, dbPath, nil, zap.NewNop()))
	require.NoFileExists(t, dbPath)
}

func TestShouldRestoreBackup(t *testing.T) {
	// EvalSymlinks because SQLite reports the resolved path, which differs from t.TempDir() on macOS.
	tmpdir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	// In-memory databases can't be restored into.
	for _, dsn := range []string{":memory:", "file:rill?mode=memory&cache=shared", "file::memory:?cache=shared"} {
		dbPath, ok, err := shouldRestoreBackup(t.Context(), dsn)
		require.NoError(t, err)
		require.False(t, ok, "dsn %q", dsn)
		require.Empty(t, dbPath)
	}

	// A database file that doesn't exist yet has no migrations applied.
	dsn := filepath.Join(tmpdir, "data.sqlite")
	dbPath, ok, err := shouldRestoreBackup(t.Context(), dsn)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, dsn, dbPath)

	// Nor does one that exists but was never migrated (the call above created it).
	require.FileExists(t, dsn)
	dbPath, ok, err = shouldRestoreBackup(t.Context(), dsn)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, dsn, dbPath)

	// Nor does one where Migrate() created the version table and then crashed before inserting the version row.
	db, err := sqlx.Open("sqlite", dsn)
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), fmt.Sprintf("CREATE TABLE %s(version integer not null)", migrationVersionTable))
	require.NoError(t, err)
	require.NoError(t, db.Close())

	dbPath, ok, err = shouldRestoreBackup(t.Context(), dsn)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, dsn, dbPath)

	// Once migrated, the database has data and must not be overwritten by a restore.
	h, err := driver{}.Open(t.Context(), "", "", map[string]any{"dsn": dsn}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	require.NoError(t, h.Migrate(t.Context()))
	require.NoError(t, h.Close())

	dbPath, ok, err = shouldRestoreBackup(t.Context(), dsn)
	require.NoError(t, err)
	require.False(t, ok)
	require.Empty(t, dbPath)
}
