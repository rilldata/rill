package rduckdb

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"sync"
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

// Databases opened at the same path share a DuckDB instance (duckdb-go caches instances by path),
// so restrictions are serialized, and restrictions records the restriction of the latest instance at each shareable path.
// A path has at most one live instance, so each restriction of a new instance replaces the previous record.
var (
	restrictMu   sync.Mutex
	restrictions = map[string]restrictionRecord{}
)

type restrictionRecord struct {
	// requested is the locations requested: sqlStringList of the directories, then of the files.
	requested string
	// reported is the locations as DuckDB reports them, which queries cannot change and which include the instance's own files.
	reported string
}

// apply restricts the database's access and then runs the restricted init queries.
// The restriction applies to every connection of the database, not just conn.
func (r *RestrictedAccess) apply(ctx context.Context, conn *sqlx.Conn, sharedPath string) error {
	if err := r.restrict(ctx, conn, sharedPath); err != nil {
		return fmt.Errorf("failed to restrict access: %w", err)
	}
	for _, qry := range r.InitQueries {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return err
		}
	}
	return nil
}

// restrict restricts the access of conn's DuckDB instance.
// If sharedPath is set, another database opened at it may have already restricted the shared instance,
// in which case it only checks that the instance is restricted to the same locations, since DuckDB refuses to change them.
// For example, the runtime opens a new handle when a connector's config changes, while the previous one may still be open.
func (r *RestrictedAccess) restrict(ctx context.Context, conn *sqlx.Conn, sharedPath string) error {
	dirs, files, err := r.AllowedLocations()
	if err != nil {
		return err
	}
	want := sqlStringList(dirs) + sqlStringList(files)
	restrictMu.Lock()
	defer restrictMu.Unlock()
	externalAccess, reported, err := restriction(ctx, conn)
	if err != nil {
		return err
	}
	if !externalAccess {
		if sharedPath == "" || restrictions[sharedPath] != (restrictionRecord{requested: want, reported: reported}) {
			return errors.New("another database opened at the same path restricted DuckDB to other locations")
		}
		return nil
	}
	qrys := []string{
		// Load persistent secrets now (see SecretDirectory). DuckDB otherwise loads them on first use, and fails after the restriction.
		// A secret lookup loads them; listing secrets would too, but it also lists the secrets stored in MotherDuck when the motherduck extension is loaded,
		// which makes opening the database depend on MotherDuck's authentication.
		// It is qualified, since a table macro persisted in the database by an earlier query could otherwise shadow it, and run before the restriction.
		"FROM system.main.which_secret('s3://', 's3')",
		fmt.Sprintf("SET allowed_directories = %s", sqlStringList(dirs)),
		fmt.Sprintf("SET allowed_paths = %s", sqlStringList(files)),
		"SET enable_external_access = false",
	}
	for _, qry := range qrys {
		if _, err := conn.ExecContext(ctx, qry); err != nil {
			return err
		}
	}
	if sharedPath != "" {
		_, reported, err = restriction(ctx, conn)
		if err != nil {
			return err
		}
		restrictions[sharedPath] = restrictionRecord{requested: want, reported: reported}
	}
	return nil
}

// restriction returns whether conn's DuckDB instance allows external access, and the locations it allows as DuckDB reports them.
// It qualifies current_setting, since a macro persisted in the database by an earlier query could otherwise shadow it.
func restriction(ctx context.Context, conn *sqlx.Conn) (bool, string, error) {
	var externalAccess bool
	var locations string
	err := conn.QueryRowxContext(ctx, "SELECT system.main.current_setting('enable_external_access'), system.main.current_setting('allowed_directories')::VARCHAR || system.main.current_setting('allowed_paths')::VARCHAR").Scan(&externalAccess, &locations)
	return externalAccess, locations, err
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
	// sharedPath is the database's path if another database may open it while this one is open, and so share its DuckDB instance.
	// Writes and generic databases open a new path each time, so it is empty for them.
	sharedPath string
	ready      atomic.Bool
}

func newConnInitializer(ctx context.Context, queries []string, restricted *RestrictedAccess, sharedPath string) *connInitializer {
	ci := &connInitializer{
		ctx:        ctx,
		queries:    queries,
		restricted: restricted,
		sharedPath: sharedPath,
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
	err := ci.restricted.apply(ctx, conn, ci.sharedPath)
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
