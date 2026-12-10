package rduckdb

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/jmoiron/sqlx"
)

// RestrictedAccess confines a DuckDB database to a set of local directories, local files and remote URL prefixes.
//
// DuckDB enforces it: rduckdb sets DuckDB's allowed_directories and allowed_paths and then disables enable_external_access,
// so DuckDB checks every file, glob, COPY, ATTACH and remote read, wherever it appears in a query.
// Once external access is disabled, DuckDB refuses to re-enable it or to change the allowed directories and paths,
// so queries that run later cannot undo the restriction.
//
// DuckDB also refuses to load extensions once access is restricted.
// The queries that run before the restriction (DBInitQueries and UnrestrictedInitQueries) must load every extension later queries need.
//
// Some extensions do their own file access instead of going through DuckDB, and are not confined by it.
// For example, the sqlite extension can open SQLite files anywhere, so it must not be loaded.
type RestrictedAccess struct {
	// AllowedLocations returns the local directories and remote URL prefixes (such as "s3://") that queries can read and write,
	// and individual local files outside those directories that queries can read and write.
	// It is called each time a database is opened (for example, for each write), so that the lists can follow changes on disk.
	AllowedLocations func() (dirs, files []string, err error)
	// SecretDirectory is where DuckDB looks for persistent secrets. It is required, and must be outside the allowed directories.
	// rduckdb loads persistent secrets before it restricts access, and queries cannot create persistent secrets afterwards.
	// Otherwise, a query could persist a secret that DuckDB applies to the next database's trusted queries, which run before the restriction:
	// for example, a default Postgres secret that sets libpq's sslkeylogfile, which makes libpq write to any file.
	SecretDirectory string
	// CertificateDirectory is the only directory from which connection strings attached before the restriction may read certificate files,
	// such as libpq's sslcert (see NormalizePostgresConnectionString). If empty, they cannot reference certificate files.
	CertificateDirectory string
	// InitQueries are run each time a database is opened, after access has been restricted.
	// Unlike DBInitQueries, they may contain untrusted SQL, such as SQL provided by a project.
	InitQueries []string
}

// apply restricts the database's access and then runs the restricted init queries.
// The restriction applies to every connection of the database, not just conn.
func (r *RestrictedAccess) apply(ctx context.Context, conn *sqlx.Conn) error {
	dirs, files, err := r.AllowedLocations()
	if err != nil {
		return fmt.Errorf("failed to restrict access: %w", err)
	}
	qrys := []string{
		// Load persistent secrets now (see SecretDirectory). DuckDB otherwise loads them on first use, and fails after the restriction.
		// A secret lookup loads them; listing secrets would too, but it also lists the secrets stored in MotherDuck when the motherduck extension is loaded,
		// which makes opening the database depend on MotherDuck's authentication.
		"FROM which_secret('s3://', 's3')",
		fmt.Sprintf("SET allowed_directories = %s", sqlStringList(dirs)),
		fmt.Sprintf("SET allowed_paths = %s", sqlStringList(files)),
		"SET enable_external_access = false",
	}
	for _, qry := range qrys {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return fmt.Errorf("failed to restrict access: %w", err)
		}
	}
	for _, qry := range r.InitQueries {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return err
		}
	}
	return nil
}

func (r *RestrictedAccess) validate() error {
	if r.AllowedLocations == nil {
		return errors.New("restricted access requires allowed locations")
	}
	if r.SecretDirectory == "" {
		return errors.New("restricted access requires a secret directory")
	}
	return nil
}

// dsnSettings returns settings to pass in the DSN of a restricted database.
// They must be applied before the secret manager is first used, which may happen in the init queries.
func (r *RestrictedAccess) dsnSettings(settings map[string]string) map[string]string {
	res := make(map[string]string, len(settings)+1)
	for k, v := range settings {
		res[k] = v
	}
	res["secret_directory"] = r.SecretDirectory
	return res
}

// connInitializer runs the ConnInitQueries on each new connection of a database.
// When access is restricted, it skips them until the restriction has been applied:
// the connection that initializes the database is opened before then,
// and must run them itself by calling initRestricted once it has restricted access.
type connInitializer struct {
	ctx        context.Context
	queries    []string
	restricted *RestrictedAccess
	ready      atomic.Bool
}

func newConnInitializer(ctx context.Context, queries []string, restricted *RestrictedAccess) *connInitializer {
	ci := &connInitializer{
		ctx:        ctx,
		queries:    queries,
		restricted: restricted,
	}
	ci.ready.Store(restricted == nil)
	return ci
}

// init is the connection init function to pass to duckdb.NewConnector.
func (ci *connInitializer) init(execer driver.ExecerContext) error {
	if !ci.ready.Load() {
		return nil
	}
	return ci.run(func(qry string) error {
		_, err := execer.ExecContext(ci.ctx, qry, nil)
		return err
	})
}

// initRestricted restricts the database's access using conn, which must be the connection used to initialize the database,
// and then runs the conn init queries on conn. Connections opened afterwards run the conn init queries themselves.
// It is a no-op if access is not restricted.
func (ci *connInitializer) initRestricted(ctx context.Context, conn *sqlx.Conn) error {
	if ci.restricted == nil {
		return nil
	}
	err := ci.restricted.apply(ctx, conn)
	if err != nil {
		return err
	}
	ci.ready.Store(true)
	return ci.run(func(qry string) error {
		_, err := conn.ExecContext(ctx, qry)
		return err
	})
}

func (ci *connInitializer) run(exec func(qry string) error) error {
	for _, qry := range ci.queries {
		err := exec(qry)
		if err != nil && strings.Contains(err.Error(), "Failed to download extension") {
			// Retry using another mirror. Based on: https://github.com/duckdb/duckdb/issues/9378
			err = exec(qry + " FROM 'http://nightly-extensions.duckdb.org'")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// sqlStringList formats values as a DuckDB list of string literals.
func sqlStringList(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = safeSQLString(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}
