package rduckdb

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestRestrictedAccess(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)
	var allowedFiles []string

	db, err := NewDB(ctx, &DBOptions{
		LocalPath:      dirs.local,
		MemoryLimitGB:  1,
		CPU:            1,
		ReadWriteRatio: 0.5,
		DBInitQueries:  []string{"INSTALL httpfs", "LOAD httpfs"},
		RestrictedAccess: &RestrictedAccess{
			AllowedLocations: func() ([]string, []string, error) {
				return []string{dirs.allowed}, allowedFiles, nil
			},
			SecretDirectory: dirs.secrets,
		},
		Logger: zap.NewNop(),
	})
	require.NoError(t, err)
	defer db.Close()

	// Files inside the allowed directories can be read, including by models with several table references.
	_, err = db.CreateTableAsSelect(ctx, "inside", fmt.Sprintf("SELECT a.x FROM read_csv(%s) a JOIN read_csv(%s) b ON a.x = b.x", safeSQLString(dirs.insideFile), safeSQLString(dirs.insideFile)), &CreateTableOptions{})
	require.NoError(t, err)
	conn, release, err := db.AcquireReadConnection(ctx)
	require.NoError(t, err)
	var x int
	require.NoError(t, conn.QueryRowxContext(ctx, "SELECT x FROM inside").Scan(&x))
	require.Equal(t, 1, x)
	require.NoError(t, release())

	// Writes cannot access files outside the allowed directories, however they reference them.
	_, err = db.CreateTableAsSelect(ctx, "outside", fmt.Sprintf("SELECT a.x, b.secret FROM read_csv(%s) a, read_csv(%s) b", safeSQLString(dirs.insideFile), safeSQLString(dirs.outsideFile)), &CreateTableOptions{})
	require.ErrorContains(t, err, "Permission Error")
	for _, q := range restrictedAccessBypassQueries(dirs) {
		_, err = db.CreateTableAsSelect(ctx, "outside", "SELECT 1", &CreateTableOptions{BeforeCreateFn: execFn(q)})
		require.ErrorContains(t, err, "Permission Error", q)
	}

	// Read queries cannot either.
	conn, release, err = db.AcquireReadConnection(ctx)
	require.NoError(t, err)
	for _, q := range restrictedAccessBypassQueries(dirs) {
		_, err = conn.ExecContext(ctx, q)
		require.ErrorContains(t, err, "Permission Error", q)
	}
	require.NoError(t, release())

	// Init queries and pre-create hooks cannot lift the restriction.
	for _, q := range []string{
		"SET enable_external_access = true",
		"RESET enable_external_access",
		"SET allowed_directories = ['/']",
		fmt.Sprintf("SET allowed_paths = [%s]", safeSQLString(dirs.outsideFile)),
	} {
		_, err = db.CreateTableAsSelect(ctx, "outside", "SELECT 1", &CreateTableOptions{InitQueries: []string{q}})
		require.ErrorContains(t, err, "Invalid Input Error", q)
		_, err = db.CreateTableAsSelect(ctx, "outside", "SELECT 1", &CreateTableOptions{BeforeCreateFn: execFn(q)})
		require.ErrorContains(t, err, "Invalid Input Error", q)
	}

	// Queries can create temporary secrets but not persistent ones, which later databases would use before the restriction.
	_, err = db.CreateTableAsSelect(ctx, "secret", "SELECT 1", &CreateTableOptions{BeforeCreateFn: execFn("CREATE TEMPORARY SECRET temporary (TYPE S3, KEY_ID 'key', SECRET 'secret')")})
	require.NoError(t, err)
	_, err = db.CreateTableAsSelect(ctx, "secret", "SELECT 1", &CreateTableOptions{BeforeCreateFn: execFn("CREATE PERSISTENT SECRET persisted (TYPE S3, KEY_ID 'key', SECRET 'secret')")})
	require.ErrorContains(t, err, "Permission Error")
	require.NoDirExists(t, dirs.secrets)

	// Unrestricted init queries run before the restriction, so trusted setup can attach a database outside the allowed directories.
	_, err = db.CreateTableAsSelect(ctx, "attached", "SELECT v FROM ext.t", &CreateTableOptions{
		UnrestrictedInitQueries: []string{fmt.Sprintf("ATTACH %s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB))},
	})
	require.NoError(t, err)
	_, err = db.CreateTableAsSelect(ctx, "attached", "SELECT v FROM ext.t", &CreateTableOptions{
		InitQueries: []string{fmt.Sprintf("ATTACH %s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB))},
	})
	require.ErrorContains(t, err, "Permission Error")
	_, err = db.MutateTable(ctx, "inside", &MutateTableOptions{
		UnrestrictedInitQueries: []string{fmt.Sprintf("ATTACH %s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB))},
	}, execFn("INSERT INTO inside SELECT 2 FROM ext.t"))
	require.NoError(t, err)
	_, err = db.MutateTable(ctx, "inside", nil, execFn(fmt.Sprintf("INSERT INTO inside SELECT 3 FROM read_csv(%s)", safeSQLString(dirs.outsideFile))))
	require.ErrorContains(t, err, "Permission Error")

	// The allowed locations are evaluated each time a database is opened, so a file allowed later can be read by the next write.
	allowedFiles = []string{dirs.outsideFile}
	_, err = db.CreateTableAsSelect(ctx, "allowed_file", fmt.Sprintf("SELECT secret FROM read_csv(%s)", safeSQLString(dirs.outsideFile)), &CreateTableOptions{})
	require.NoError(t, err)
	// Allowed files do not allow the rest of their directory.
	_, err = db.CreateTableAsSelect(ctx, "outside", fmt.Sprintf("SELECT * FROM read_csv(%s)", safeSQLString(filepath.Join(filepath.Dir(dirs.outsideFile), "*.csv"))), &CreateTableOptions{})
	require.ErrorContains(t, err, "Permission Error")
	_, err = db.CreateTableAsSelect(ctx, "outside", "SELECT 1", &CreateTableOptions{BeforeCreateFn: execFn(fmt.Sprintf("COPY (SELECT 1) TO %s", safeSQLString(filepath.Join(filepath.Dir(dirs.outsideFile), "new.csv"))))})
	require.ErrorContains(t, err, "Permission Error")
}

func TestRestrictedAccessInitQueries(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)
	attachOutside := fmt.Sprintf("ATTACH %s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB))

	// Connection and restricted init queries run after access is restricted.
	for _, opts := range []*DBOptions{
		{ConnInitQueries: []string{attachOutside}},
		{RestrictedAccess: &RestrictedAccess{InitQueries: []string{attachOutside}}},
	} {
		opts.LocalPath = t.TempDir()
		opts.MemoryLimitGB = 1
		opts.CPU = 1
		opts.ReadWriteRatio = 0.5
		opts.Logger = zap.NewNop()
		if opts.RestrictedAccess == nil {
			opts.RestrictedAccess = &RestrictedAccess{}
		}
		opts.RestrictedAccess.AllowedLocations = allowDirs(dirs.allowed, opts.LocalPath)
		opts.RestrictedAccess.SecretDirectory = dirs.secrets
		_, err := NewDB(ctx, opts)
		require.ErrorContains(t, err, "Permission Error")
	}

	// Connection init queries still run on every connection.
	db, err := NewDB(ctx, &DBOptions{
		LocalPath:        dirs.local,
		MemoryLimitGB:    1,
		CPU:              1,
		ReadWriteRatio:   0.5,
		ConnInitQueries:  []string{"SET max_expression_depth TO 123"},
		RestrictedAccess: &RestrictedAccess{AllowedLocations: allowDirs(dirs.allowed), SecretDirectory: dirs.secrets},
		Logger:           zap.NewNop(),
	})
	require.NoError(t, err)
	defer db.Close()
	var conns []*sqlx.Conn
	var releases []func() error
	for range 3 {
		conn, release, err := db.AcquireReadConnection(ctx)
		require.NoError(t, err)
		conns = append(conns, conn)
		releases = append(releases, release)
	}
	for _, conn := range conns {
		var depth string
		require.NoError(t, conn.QueryRowxContext(ctx, "SELECT current_setting('max_expression_depth')").Scan(&depth))
		require.Equal(t, "123", depth)
	}
	for _, release := range releases {
		require.NoError(t, release())
	}
}

// TestRestrictedAccessSharedInstance checks that a database can open while another database at the same path, which shares its DuckDB instance, is open,
// as long as it allows the same locations.
func TestRestrictedAccessSharedInstance(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)
	open := func(allowed ...string) (DB, error) {
		db, err := NewDB(ctx, &DBOptions{
			LocalPath:        dirs.local,
			MemoryLimitGB:    1,
			CPU:              1,
			ReadWriteRatio:   0.5,
			RestrictedAccess: &RestrictedAccess{AllowedLocations: allowDirs(allowed...), SecretDirectory: dirs.secrets},
			Logger:           zap.NewNop(),
		})
		if err == nil {
			t.Cleanup(func() { require.NoError(t, db.Close()) })
		}
		return db, err
	}

	db, err := open(dirs.allowed)
	require.NoError(t, err)
	// Writes open a new path each time, so they don't record their restriction.
	recorded := len(restrictions)
	_, err = db.CreateTableAsSelect(ctx, "t", fmt.Sprintf("SELECT x FROM read_csv(%s)", safeSQLString(dirs.insideFile)), &CreateTableOptions{})
	require.NoError(t, err)
	require.Equal(t, recorded, len(restrictions))
	_, err = open(dirs.allowed)
	require.NoError(t, err)

	_, err = open(dirs.allowed, filepath.Dir(dirs.outsideFile))
	require.ErrorContains(t, err, "restricted DuckDB to other locations")
}

// TestRestrictedAccessShadowedSettings checks that a macro that a query persists in the database cannot make a later open skip the restriction,
// by reporting that the instance is already restricted.
func TestRestrictedAccessShadowedSettings(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)
	open := func(initQueries ...string) DB {
		db, err := NewDB(ctx, &DBOptions{
			LocalPath:        dirs.local,
			MemoryLimitGB:    1,
			CPU:              1,
			ReadWriteRatio:   0.5,
			RestrictedAccess: &RestrictedAccess{AllowedLocations: allowDirs(dirs.allowed), SecretDirectory: dirs.secrets, InitQueries: initQueries},
			Logger:           zap.NewNop(),
		})
		require.NoError(t, err)
		return db
	}

	// Persist a macro that reports the recorded settings of the restricted instance.
	// The database has a table, since rduckdb otherwise recreates main.db on open.
	recorded := maps.Clone(restrictions)
	db := open()
	_, err := db.CreateTableAsSelect(ctx, "t", "SELECT 1 AS x", &CreateTableOptions{})
	require.NoError(t, err)
	require.NoError(t, db.Close())
	var locations string
	for k := range restrictions {
		if _, ok := recorded[k]; !ok {
			locations = k
		}
	}
	require.NotEmpty(t, locations)
	macro := fmt.Sprintf("CREATE OR REPLACE MACRO current_setting(x) AS CASE x WHEN 'enable_external_access' THEN 'false' WHEN 'allowed_directories' THEN %s ELSE '' END", safeSQLString(locations))
	require.NoError(t, open(macro).Close())

	// A new instance is still restricted.
	db = open()
	defer db.Close()
	conn, release, err := db.AcquireReadConnection(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, release()) }()
	_, err = conn.ExecContext(ctx, fmt.Sprintf("SELECT * FROM read_csv(%s)", safeSQLString(dirs.outsideFile)))
	require.ErrorContains(t, err, "Permission Error")
}

func TestRestrictedAccessPersistentSecrets(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)
	insideDB := filepath.Join(dirs.allowed, "inside.db")
	createDuckDBFile(t, insideDB)

	// Persistent secrets are loaded before the restriction, so they can still be used after it.
	secretDir := filepath.Join(t.TempDir(), "secrets")
	setup, err := sql.Open("duckdb", "?secret_directory="+secretDir)
	require.NoError(t, err)
	_, err = setup.ExecContext(ctx, "INSTALL httpfs; LOAD httpfs; CREATE PERSISTENT SECRET persisted (TYPE s3, KEY_ID 'key', SECRET 'secret', SCOPE 's3://persisted')")
	require.NoError(t, err)
	require.NoError(t, setup.Close())

	// The motherduck extension stores secrets in MotherDuck. Opening a database must not depend on reaching it, for example with an invalid token.
	db, err := NewGeneric(ctx, &GenericOptions{
		Path:             insideDB,
		LocalDataDir:     dirs.local,
		DBInitQueries:    []string{"INSTALL httpfs", "LOAD httpfs", "INSTALL motherduck", "LOAD motherduck", "SET motherduck_token = 'invalid'"},
		RestrictedAccess: &RestrictedAccess{AllowedLocations: allowDirs(dirs.allowed), SecretDirectory: secretDir},
		Logger:           zap.NewNop(),
	})
	require.NoError(t, err)
	defer db.Close()

	conn, release, err := db.AcquireReadConnection(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, release()) }()
	var name string
	require.NoError(t, conn.QueryRowxContext(ctx, "SELECT name FROM which_secret('s3://persisted/x.csv', 's3')").Scan(&name))
	require.Equal(t, "persisted", name)
	_, err = conn.ExecContext(ctx, "CREATE TEMPORARY SECRET temporary (TYPE s3, KEY_ID 'key', SECRET 'secret', SCOPE 's3://temporary')")
	require.NoError(t, err)
	require.NoError(t, conn.QueryRowxContext(ctx, "SELECT name FROM which_secret('s3://temporary/x.csv', 's3')").Scan(&name))
	require.Equal(t, "temporary", name)
}

func TestRestrictedAccessGeneric(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)

	// The external database is attached after access is restricted.
	_, err := NewGeneric(ctx, &GenericOptions{
		Path:             dirs.outsideDB,
		LocalDataDir:     dirs.local,
		RestrictedAccess: &RestrictedAccess{AllowedLocations: allowDirs(dirs.allowed), SecretDirectory: dirs.secrets},
		Logger:           zap.NewNop(),
	})
	require.ErrorContains(t, err, "Permission Error")

	insideDB := filepath.Join(dirs.allowed, "inside.db")
	createDuckDBFile(t, insideDB)
	db, err := NewGeneric(ctx, &GenericOptions{
		Path:             insideDB,
		LocalDataDir:     dirs.local,
		RestrictedAccess: &RestrictedAccess{AllowedLocations: allowDirs(dirs.allowed), SecretDirectory: dirs.secrets},
		Logger:           zap.NewNop(),
	})
	require.NoError(t, err)
	defer db.Close()

	conn, release, err := db.AcquireReadConnection(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, release()) }()
	var v string
	require.NoError(t, conn.QueryRowxContext(ctx, "SELECT v FROM t").Scan(&v))
	require.Equal(t, "external", v)
	for _, q := range restrictedAccessBypassQueries(dirs) {
		_, err = conn.ExecContext(ctx, q)
		require.ErrorContains(t, err, "Permission Error", q)
	}
}

func TestAttachBeforeRestriction(t *testing.T) {
	ctx := t.Context()
	dirs := prepareRestrictedAccessDirs(t)

	// Attach clauses that could do something other than attach a DuckLake with a network catalog are rejected before they run.
	created := filepath.Join(filepath.Dir(dirs.outsideFile), "created.db")
	for _, attach := range []string{
		fmt.Sprintf("%s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB)),
		fmt.Sprintf("':memory:' AS mem; ATTACH %s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB)),
		fmt.Sprintf("':memory:' AS mem; CREATE TABLE mem.leak AS SELECT * FROM read_csv(%s)", safeSQLString(dirs.outsideFile)),
		// A TYPE option turns the path into a local file path.
		fmt.Sprintf("'ducklake:postgres:%s%s' AS d (TYPE duckdb)", strings.Repeat("/..", 30), created),
		fmt.Sprintf("'ducklake:postgres:dbname=x' AS d (DATA_PATH 'data/'); ATTACH %s", safeSQLString(created)),
	} {
		db, err := NewGeneric(ctx, &GenericOptions{
			Attach:                  attach,
			AttachBeforeRestriction: true,
			LocalDataDir:            dirs.local,
			RestrictedAccess:        &RestrictedAccess{AllowedLocations: allowDirs(dirs.allowed), SecretDirectory: dirs.secrets},
			Logger:                  zap.NewNop(),
		})
		if err == nil {
			_ = db.Close()
		}
		require.ErrorContains(t, err, "invalid attach clause", attach)
		require.NoFileExists(t, created, attach)
	}
}

func TestCheckNetworkCatalogAttach(t *testing.T) {
	allowed := []string{"/data/instance", "s3://", "gs://"}
	certDir := "/tmp/instance"
	for attach, want := range map[string]string{
		"'ducklake:postgres:dbname=lake host=pg.example.com'":                                                                                  "'ducklake:postgres:dbname=lake host=pg.example.com sslcertmode=disable passfile=/dev/null/pgpass'",
		" 'ducklake:postgres:postgres://u@pg.example.com/lake' AS lake":                                                                        "'ducklake:postgres:user=u host=pg.example.com dbname=lake sslcertmode=disable passfile=/dev/null/pgpass' AS lake",
		`'ducklake:postgres:host=pg dbname=lake password=''p q''' AS "My Lake" (DATA_PATH 's3://bucket/lake/', READ_ONLY, SNAPSHOT_VERSION 3)`: `'ducklake:postgres:host=pg dbname=lake password=''p q'' sslcertmode=disable passfile=/dev/null/pgpass' AS "My Lake" (DATA_PATH 's3://bucket/lake/', READ_ONLY, SNAPSHOT_VERSION 3)`,
		"'ducklake:mysql:host=db user=u database=lake' (data_path 'gs://bucket/lake/', OVERRIDE_DATA_PATH true, METADATA_SCHEMA 'lake')":       "'ducklake:mysql:host=db user=u database=lake' (data_path 'gs://bucket/lake/', OVERRIDE_DATA_PATH true, METADATA_SCHEMA 'lake')",
		"'ducklake:postgres:host=pg sslrootcert=/tmp/instance/duckdb/root.crt' AS lake (DATA_PATH '/data/instance/duckdb/lake/')":              "'ducklake:postgres:host=pg sslrootcert=/tmp/instance/duckdb/root.crt sslcertmode=disable passfile=/dev/null/pgpass' AS lake (DATA_PATH '/data/instance/duckdb/lake/')",
		// DuckDB matches the prefixes case-insensitively.
		"'DUCKLAKE:POSTGRES:host=pg dbname=lake'":       "'ducklake:postgres:host=pg dbname=lake sslcertmode=disable passfile=/dev/null/pgpass'",
		"'DuckLake:MySQL:host=db user=u database=lake'": "'ducklake:mysql:host=db user=u database=lake'",
	} {
		got, err := checkNetworkCatalogAttach(attach, allowed, certDir)
		require.NoError(t, err, attach)
		require.Equal(t, want, got, attach)
	}
	for _, attach := range []string{
		"'ducklake:metadata.ducklake'",
		"'ducklake:sqlite:metadata.sqlite'",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (TYPE duckdb)",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (TYPE ducklake)",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (METADATA_PATH '/tmp/x.db')",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (METADATA_PARAMETERS MAP {'TYPE': 'duckdb'})",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (DATA_PATH 'data/')",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (DATA_PATH '/data/instance/../other/')",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (DATA_PATH 1)",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (READ_ONLY (SELECT 1))",
		"'ducklake:postgres:host=pg dbname=lake' AS lake;",
		"'ducklake:postgres:host=pg dbname=lake' AS lake; SELECT 1",
		"'ducklake:postgres:host=pg dbname=lake' -- comment",
		"'ducklake:postgres:host=pg dbname=lake",
		"'ducklake:postgres:host=pg dbname=lake' AS lake (DATA_PATH 's3://bucket/'",
		"'ducklake:postgres:host=pg dbname=lake' AS",
		"'ducklake:postgres:host=pg dbname=lake' AS 1lake",
		// The connection string is checked too.
		"'ducklake:postgres:dbname=lake' AS lake",
		"'ducklake:postgres:host=pg dbname=lake sslkeylogfile=/tmp/keylog' AS lake",
		"'ducklake:postgres:postgres://pg/lake?sslkeylogfile=%2Ftmp%2Fkeylog' AS lake",
		"'ducklake:mysql:host=db socket=/tmp/mysql.sock' AS lake",
	} {
		_, err := checkNetworkCatalogAttach(attach, allowed, certDir)
		require.Error(t, err, attach)
	}
}

type restrictedAccessDirs struct {
	local       string
	secrets     string
	allowed     string
	insideFile  string
	outsideFile string
	outsideDB   string
}

// prepareRestrictedAccessDirs creates an allowed directory, which contains the database's local directory, and files outside it.
// The secret directory is outside the allowed directory and does not exist.
func prepareRestrictedAccessDirs(t *testing.T) *restrictedAccessDirs {
	root := t.TempDir()
	dirs := &restrictedAccessDirs{
		allowed:     filepath.Join(root, "instance"),
		local:       filepath.Join(root, "instance", "duckdb"),
		secrets:     filepath.Join(root, "no_secrets"),
		insideFile:  filepath.Join(root, "instance", "repo", "data.csv"),
		outsideFile: filepath.Join(root, "other", "secret.csv"),
		outsideDB:   filepath.Join(root, "other", "secret.db"),
	}
	for _, f := range []string{dirs.insideFile, dirs.outsideFile} {
		require.NoError(t, os.MkdirAll(filepath.Dir(f), 0o755))
	}
	require.NoError(t, os.MkdirAll(dirs.local, 0o755))
	require.NoError(t, os.WriteFile(dirs.insideFile, []byte("x\n1\n"), 0o644))
	require.NoError(t, os.WriteFile(dirs.outsideFile, []byte("secret\ntopsecret\n"), 0o644))
	createDuckDBFile(t, dirs.outsideDB)
	return dirs
}

// restrictedAccessBypassQueries returns queries that try to access files outside the allowed directories in different ways.
func restrictedAccessBypassQueries(dirs *restrictedAccessDirs) []string {
	outside := safeSQLString(dirs.outsideFile)
	return []string{
		fmt.Sprintf("SELECT * FROM read_csv(%s)", outside),
		fmt.Sprintf("SELECT * FROM read_csv(%s) a, read_csv(%s) b", safeSQLString(dirs.insideFile), outside),
		fmt.Sprintf("SELECT (SELECT content FROM read_text(%s)) AS c", outside),
		fmt.Sprintf("SELECT * FROM read_csv(%s) WHERE x IN (SELECT 1 FROM read_text(%s))", safeSQLString(dirs.insideFile), outside),
		fmt.Sprintf("SELECT * FROM read_csv(%s)", safeSQLString(filepath.Join(dirs.allowed, "..", "other", "secret.csv"))),
		fmt.Sprintf("SELECT * FROM glob(%s)", safeSQLString(filepath.Join(filepath.Dir(dirs.outsideFile), "*"))),
		fmt.Sprintf("SELECT * FROM %s", outside),
		fmt.Sprintf("ATTACH %s AS ext (READ_ONLY)", safeSQLString(dirs.outsideDB)),
		fmt.Sprintf("COPY (SELECT 1) TO %s", safeSQLString(filepath.Join(filepath.Dir(dirs.outsideFile), "out.csv"))),
		"SELECT * FROM read_text('/etc/hosts')",
	}
}

func allowDirs(dirs ...string) func() ([]string, []string, error) {
	return func() ([]string, []string, error) {
		return dirs, nil, nil
	}
}

func createDuckDBFile(t *testing.T, path string) {
	db, err := sql.Open("duckdb", path)
	require.NoError(t, err)
	_, err = db.Exec("CREATE TABLE t AS SELECT 'external' AS v")
	require.NoError(t, err)
	require.NoError(t, db.Close())
}

func execFn(qry string) func(ctx context.Context, conn *sqlx.Conn) error {
	return func(ctx context.Context, conn *sqlx.Conn) error {
		_, err := conn.ExecContext(ctx, qry)
		return err
	}
}
