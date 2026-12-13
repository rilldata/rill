package duckdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rilldata/rill/runtime/drivers/duckdb/extensions"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/rduckdb"
	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"go.uber.org/zap"
)

// remotePathPrefixes are the URL prefixes of the remote file systems that DuckDB can read when access is restricted.
// Note that DuckDB matches them as strings: they do not restrict which hosts DuckDB can connect to.
var remotePathPrefixes = []string{
	"http://",
	"https://",
	"s3://",
	"s3a://",
	"s3n://",
	"r2://",
	"gcs://",
	"gs://",
	"az://",
	"azure://",
	"abfss://",
	"hf://",
}

// restrictedExtensions are extensions to load when access is restricted, in addition to the ones every handle loads.
// DuckDB refuses to load extensions once access is restricted, so this covers the extensions that Rill's connectors and documented SQL rely on DuckDB autoloading.
// Loading them takes tens of milliseconds, since DuckDB verifies each extension's signature,
// so databases that open once load all of them, and rduckdb's writes, which each open a new database, only load the ones they need (see writeExtensionLoads).
var restrictedExtensions = []string{"aws", "azure", "avro", "iceberg", "delta", "ducklake"}

// restrictedExtensionsState tracks which restrictedExtensions are installed (see installedRestrictedExtensions).
var restrictedExtensionsState struct {
	mu          sync.Mutex
	installed   map[string]bool
	attemptedAt time.Time
}

// restrictedExtensionsRetryInterval is the minimum time between attempts to install restrictedExtensions that failed to install.
var restrictedExtensionsRetryInterval = time.Minute

// networkCatalogAttachRegex matches attach clauses for DuckLakes whose catalog is stored in Postgres or MySQL.
// DuckDB refuses to attach those once access is restricted, so they are attached before (see rduckdb.GenericOptions.AttachBeforeRestriction).
var networkCatalogAttachRegex = regexp.MustCompile(`(?i)^\s*'ducklake:(postgres|mysql):`)

// restrictedAccess returns the access restriction for DuckDB in hosted environments,
// along with the queries that load the restrictedExtensions, which must run before it.
//
// In hosted environments, DuckDB runs SQL from many projects on a shared host.
// The restriction confines it to the instance's own files and to remote paths,
// so that project SQL cannot read or write the host's files or other instances' files,
// whichever function or statement it uses (see allowedLocations).
// The userInitQueries (the connector's init SQL) run after access is restricted.
func (c *connection) restrictedAccess(userInitQueries []string) ([]string, *rduckdb.RestrictedAccess, error) {
	dataDir, err := c.storage.DataDir()
	if err != nil {
		return nil, nil, err
	}
	tempDir, err := c.storage.TempDir()
	if err != nil {
		return nil, nil, err
	}
	dataDir, err = c.instanceScopedDir(dataDir)
	if err != nil {
		return nil, nil, err
	}
	tempDir, err = c.instanceScopedDir(tempDir)
	if err != nil {
		return nil, nil, err
	}

	var initQueries []string
	for _, ext := range installedRestrictedExtensions(c.logger) {
		initQueries = append(initQueries, fmt.Sprintf("LOAD '%s'", ext))
	}

	// Once access is restricted, point DuckDB at an extension directory inside the allowed directories,
	// so that INSTALL statements in project SQL (which the docs recommend for some extensions) keep working.
	// They may download an extension there, but DuckDB refuses to load it: only the extensions loaded above are available.
	extensionDir, err := c.storage.TempDir("extensions")
	if err != nil {
		return nil, nil, err
	}

	// Look for persistent secrets in a directory that DuckDB cannot write to once access is restricted (see rduckdb.RestrictedAccess.SecretDirectory).
	// Nothing creates it, so DuckDB finds no persistent secrets, and project SQL cannot create any.
	// It is outside the instance's directories, under a name that cannot be an instance ID, so no connector's DuckDB can write to it either.
	secretDir := filepath.Join(filepath.Dir(filepath.Dir(dataDir)), ".duckdb_no_persistent_secrets")

	// The allowed remote prefixes let DuckDB connect to any host, including internal services and the cloud metadata server.
	// So its HTTP requests go through a proxy that refuses private addresses (Delta's and Azure's own clients find it in ALL_PROXY, see cli/cmd/runtime/start.go),
	// and rduckdb locks the configuration so that project SQL cannot change these settings (see rduckdb.RestrictedAccess).
	proxyAddr, err := safehttp.ProxyAddress()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to start the proxy for DuckDB: %w", err)
	}
	settings := map[string]string{
		"extension_directory": extensionDir,
		"http_proxy":          proxyAddr,
		"azure_http_proxy":    "http://" + proxyAddr,
		// Otherwise S3 requests also use credentials from the host's environment, such as AWS_SESSION_TOKEN, even when a secret sets others.
		"enable_global_s3_configuration": "false",
	}

	// The httpfs extension reads the host's CA certificate bundle to verify HTTPS servers, and fails if access to it is restricted.
	// DuckDB can write to every allowed location, so instead of allowing the host's bundle, point httpfs at a copy in the instance's temporary directory.
	// Project SQL can change the copy, but that only affects the instance's own HTTPS requests.
	caCertDir, err := c.storage.TempDir("ca_certificates")
	if err != nil {
		return nil, nil, err
	}
	caCertFile, err := copySystemCACertificates(caCertDir)
	if err != nil {
		return nil, nil, err
	}
	if caCertFile != "" {
		settings["ca_cert_file"] = caCertFile
	}

	return initQueries, &rduckdb.RestrictedAccess{
		AllowedLocations: func() ([]string, []string, error) {
			return allowedLocations(dataDir, tempDir)
		},
		SecretDirectory: secretDir,
		// Rill writes connectors' certificates to the instance's temporary directory (see sqlStoreToSelfExecutor).
		CertificateDirectory: filepath.Dir(tempDir),
		Settings:             settings,
		InitQueries:          userInitQueries,
	}, nil
}

// stageQuery runs query in a new DuckDB database whose access is restricted like the handle's,
// and stores its result in table "data" of a new DuckDB file at path, in the instance's temporary directory, for a model to read in place of query.
// The setup queries run before access is restricted, so they must be trusted.
//
// Without host access, executors use it to read from Postgres, MySQL and MotherDuck databases.
// DuckDB refuses to attach Postgres and MySQL databases once access is restricted, and to load the MotherDuck extension
// (and the database of a DuckLake or external DuckDB is restricted when the handle opens).
// It also keeps their extensions out of the handle's databases, where project SQL runs:
// the Postgres extension's postgres_scan and postgres_attach take a libpq connection string and work after the restriction,
// and libpq can read and write local files that DuckDB does not check (see rduckdb.NormalizePostgresConnectionString).
// Only setup and query run in the database opened here.
func (c *connection) stageQuery(ctx context.Context, path string, setup []string, query string) error {
	extensionDir, err := extensions.ExtensionsDir()
	if err != nil {
		return err
	}
	loads, restricted, err := c.restrictedAccess(nil)
	if err != nil {
		return err
	}
	initQueries := c.commonInitQueries()
	initQueries = append(initQueries,
		"SET GLOBAL preserve_insertion_order TO false",
		fmt.Sprintf("SET extension_directory=%s", safeSQLString(extensionDir)),
	)
	initQueries = append(initQueries, loads...)
	initQueries = append(initQueries, setup...)

	// Use the resources of the handle's writes.
	resources := &rduckdb.DBOptions{
		CPU:            c.config.CPU,
		MemoryLimitGB:  c.config.MemoryLimitGB,
		ReadWriteRatio: c.config.ReadWriteRatio,
		WriteSettings:  c.config.writeSettings(),
	}
	if err := resources.ValidateSettings(); err != nil {
		return err
	}

	db, err := rduckdb.NewGeneric(ctx, &rduckdb.GenericOptions{
		Path:             path,
		DBName:           strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
		LocalDataDir:     filepath.Dir(path),
		Settings:         resources.WriteSettings,
		DBInitQueries:    initQueries,
		RestrictedAccess: restricted,
		Logger:           c.logger,
	})
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.CreateTableAsSelect(ctx, "data", query, &rduckdb.CreateTableOptions{})
	return err
}

// writeExtensionLoads returns the queries that load the restrictedExtensions that rduckdb's writes have needed so far, to run before access is restricted.
// Writes start with none, and a write that fails because it needs one is retried with it (see withWriteExtensions).
// Without the restriction, or for a DuckLake or external DuckDB, it returns nothing, since writes can load extensions or already have all of them.
func (c *connection) writeExtensionLoads() []string {
	if !c.config.restrictAccess() || c.config.hasExternalConfig() {
		return nil
	}
	c.writeExtensionsMu.Lock()
	defer c.writeExtensionsMu.Unlock()
	loads := make([]string, len(c.writeExtensions))
	for i, ext := range c.writeExtensions {
		loads[i] = fmt.Sprintf("LOAD %s", safeSQLString(ext))
	}
	return loads
}

// requiredExtensionRegex matches DuckDB's error for a query that needs an extension that is not loaded and that it cannot load.
var requiredExtensionRegex = regexp.MustCompile(`required extension '(\w+)'`)

// withWriteExtensions runs write with the queries from writeExtensionLoads.
// If it fails because it needs a restricted extension that writes did not load yet, it adds the extension to the ones they load, and runs write again.
func (c *connection) withWriteExtensions(write func(extensionLoads []string) error) error {
	err := write(c.writeExtensionLoads())
	if err == nil || !c.config.restrictAccess() || c.config.hasExternalConfig() {
		return err
	}
	needed := restrictedExtensions
	if m := requiredExtensionRegex.FindStringSubmatch(err.Error()); m != nil {
		needed = []string{m[1]}
	} else if !strings.Contains(err.Error(), "Loading external extensions is disabled") {
		// Errors that need an extension usually name it, but some don't, like attaching a DuckLake.
		return err
	}
	installed := installedRestrictedExtensions(c.logger)
	c.writeExtensionsMu.Lock()
	added := false
	for _, ext := range needed {
		if slices.Contains(installed, ext) && !slices.Contains(c.writeExtensions, ext) {
			c.writeExtensions = append(c.writeExtensions, ext)
			added = true
		}
	}
	c.writeExtensionsMu.Unlock()
	if !added {
		return err
	}
	return write(c.writeExtensionLoads())
}

// checkPreRestrictionConnectionString checks the connection string of a Postgres or MySQL database (driver is "postgres" or "mysql"),
// which executors attach before DuckDB's access is restricted, and returns the connection string to attach instead.
// If access is not restricted, it returns dsn unchanged.
// Otherwise, it only accepts options that affect the network connection, and certificate files in the instance's temporary directory
// (see rduckdb.NormalizePostgresConnectionString and rduckdb.CheckMySQLConnectionString).
func (c *connection) checkPreRestrictionConnectionString(driver, dsn string) (string, error) {
	if !c.config.restrictAccess() {
		return dsn, nil
	}
	tempDir, err := c.storage.TempDir()
	if err != nil {
		return "", err
	}
	tempDir, err = c.instanceScopedDir(tempDir)
	if err != nil {
		return "", err
	}
	certDir := filepath.Dir(tempDir)
	switch driver {
	case "postgres":
		return rduckdb.NormalizePostgresConnectionString(dsn, certDir)
	case "mysql":
		return dsn, rduckdb.CheckMySQLConnectionString(dsn, certDir)
	default:
		return "", fmt.Errorf("internal error: unsupported external database: %s", driver)
	}
}

// instanceScopedDir returns the absolute path of dir, a directory of the handle's storage client,
// after checking that it is scoped to the handle's instance and connector (see runtime/connection_cache.go).
// The restriction is derived from the layout, so it fails closed instead of allowing the wrong directories
// if the connector name or the storage client's prefix is not what it expects.
func (c *connection) instanceScopedDir(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if !fileutil.IsPathSegment(c.instanceID) || !fileutil.IsPathSegment(c.connectorName) ||
		filepath.Base(dir) != c.connectorName || filepath.Base(filepath.Dir(dir)) != c.instanceID {
		return "", fmt.Errorf("cannot restrict DuckDB's access: storage directory %q is not scoped to instance %q and connector %q", dir, c.instanceID, c.connectorName)
	}
	return dir, nil
}

// allowedLocations returns the directories and files that DuckDB can access in hosted environments.
// The dataDir and tempDir are the connector's storage directories, scoped to the instance and connector.
//
// They are:
//   - the connector's own data directory, which holds its database files;
//   - the instance's temporary directory, which holds files that other connectors download for DuckDB to read, as well as exports;
//   - the contents of the instance's Git checkouts, except for Git's own files, so that models can read the project's data files;
//   - remote paths.
//
// DuckDB can write to every allowed location, so it must not include files that the runtime trusts.
// Notably, Git runs in the project checkout, and runs commands set in its config, so .git must not be writable.
// Project files are not trusted in that sense, since project SQL is itself a project file:
// that goes for the checkout's files, and for the admin connector's archive and virtual files in the temporary directory.
// The rest of the instance's data directory (such as other connectors' database files) is not allowed.
func allowedLocations(dataDir, tempDir string) ([]string, []string, error) {
	dirs := []string{dataDir, filepath.Dir(tempDir)}
	var files []string

	// Look for Git checkouts in the storage directories of the instance's other connectors.
	// For example, the admin connector clones the project's repository to <data>/<instance>/<connector>/git.
	instanceDataDir := filepath.Dir(dataDir)
	connectorDirs, err := os.ReadDir(instanceDataDir)
	if err != nil {
		return nil, nil, err
	}
	for _, connectorDir := range connectorDirs {
		connectorPath := filepath.Join(instanceDataDir, connectorDir.Name())
		if !connectorDir.IsDir() || connectorPath == dataDir {
			continue
		}
		entries, err := os.ReadDir(connectorPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}
		for _, entry := range entries {
			checkoutPath := filepath.Join(connectorPath, entry.Name())
			if !entry.IsDir() {
				continue
			}
			if _, err := os.Lstat(filepath.Join(checkoutPath, ".git")); err != nil {
				continue
			}
			checkoutDirs, checkoutFiles, err := checkoutLocations(checkoutPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					// The checkout itself is gone, for example removed to be cloned again.
					continue
				}
				return nil, nil, err
			}
			dirs = append(dirs, checkoutDirs...)
			files = append(files, checkoutFiles...)
		}
	}

	dirs = append(dirs, remotePathPrefixes...)
	return dirs, files, nil
}

// checkoutsVersion returns a string that changes when Git updates one of the Git checkouts that allowedLocations looks for,
// which it does whenever it changes their files, for example when it pulls a commit that adds a symlink.
// It only stats each checkout's index, so it is cheap enough to check before every read (see checkAllowedLocations).
func checkoutsVersion(dataDir string) string {
	var b strings.Builder
	instanceDataDir := filepath.Dir(dataDir)
	connectorDirs, _ := os.ReadDir(instanceDataDir)
	for _, connectorDir := range connectorDirs {
		connectorPath := filepath.Join(instanceDataDir, connectorDir.Name())
		if !connectorDir.IsDir() || connectorPath == dataDir {
			continue
		}
		entries, _ := os.ReadDir(connectorPath)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			info, err := os.Stat(filepath.Join(connectorPath, entry.Name(), ".git", "index"))
			if err != nil {
				continue
			}
			fmt.Fprintf(&b, "%s/%s %d %d\n", connectorDir.Name(), entry.Name(), info.ModTime().UnixNano(), info.Size())
		}
	}
	return b.String()
}

// checkoutLocations returns the directories and files at the root of the Git checkout at path,
// except for Git's files (.git, .gitmodules, .gitattributes and so on), and without symlinks anywhere in the checkout (see locationsWithoutSymlinks).
// Since DuckDB's allowed directories are a list of prefixes, allowing the root's entries instead of the root is the only way to leave out .git.
// Entries created after a database is opened are not allowed in it; the driver reopens long-lived databases when the list changes (see checkAllowedLocations).
func checkoutLocations(path string) ([]string, []string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, nil, err
	}
	var dirs, files []string
	for _, entry := range entries {
		if strings.HasPrefix(strings.ToLower(entry.Name()), ".git") {
			continue
		}
		entryPath := filepath.Join(path, entry.Name())
		switch {
		case entry.IsDir():
			entryDirs, entryFiles, err := locationsWithoutSymlinks(entryPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					// Removed since the checkout was listed, for example by a sync.
					continue
				}
				return nil, nil, err
			}
			dirs = append(dirs, entryDirs...)
			files = append(files, entryFiles...)
		case entry.Type().IsRegular():
			files = appendAllowedFile(files, entryPath)
		}
	}
	return dirs, files, nil
}

// locationsWithoutSymlinks returns dir if nothing under it is a symlink (or another special file, such as a socket).
// Otherwise, it returns the directories and regular files under it that it can allow without allowing a symlink.
// A symlink that Git checks out could otherwise point anywhere: DuckDB checks the real path of a file that exists,
// but when a symlink's target does not exist yet, a write through it (such as COPY ... TO) creates the target wherever it is.
func locationsWithoutSymlinks(dir string) ([]string, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var dirs, files []string
	clean := true
	for _, entry := range entries {
		entryPath := filepath.Join(dir, entry.Name())
		switch {
		case entry.IsDir():
			entryDirs, entryFiles, err := locationsWithoutSymlinks(entryPath)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					// Removed since dir was listed, for example by a sync.
					continue
				}
				return nil, nil, err
			}
			clean = clean && len(entryFiles) == 0 && len(entryDirs) == 1 && entryDirs[0] == entryPath
			dirs = append(dirs, entryDirs...)
			files = append(files, entryFiles...)
		case entry.Type().IsRegular():
			files = appendAllowedFile(files, entryPath)
		default:
			clean = false
		}
	}
	if clean {
		return []string{dir}, nil, nil
	}
	return dirs, files, nil
}

// appendAllowedFile appends a regular file outside the allowed directories to files,
// along with the write-ahead log of a DuckDB database file, which DuckDB opens when it attaches it.
// It leaves out write-ahead logs themselves, which are allowed with their database file;
// this also keeps the list from changing (and the DB from reopening, see checkAllowedLocations) when DuckDB creates or removes one.
func appendAllowedFile(files []string, path string) []string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".wal":
		return files
	case ".db", ".duckdb", ".ddb":
		return append(files, path, path+".wal")
	default:
		return append(files, path)
	}
}

// systemCACertificateFiles are the CA certificate bundles that the httpfs extension looks for, in its order.
var systemCACertificateFiles = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/ssl/cert.pem",
}

// copySystemCACertificates copies the first of the systemCACertificateFiles that exists to dir, and returns the copy's path.
// It returns an empty path if none exists.
// It copies again each time, which also undoes changes that project SQL made to the previous copy.
// The copy is renamed into place, so databases that are reading the previous copy never see a partial file.
func copySystemCACertificates(dir string) (string, error) {
	for _, src := range systemCACertificateFiles {
		data, err := os.ReadFile(src)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return "", fmt.Errorf("failed to read CA certificates: %w", err)
		}
		tmp, err := os.CreateTemp(dir, "ca_certificates_*.tmp")
		if err != nil {
			return "", err
		}
		_, err = tmp.Write(data)
		err = errors.Join(err, tmp.Close())
		dst := filepath.Join(dir, "ca_certificates.pem")
		if err == nil {
			err = os.Rename(tmp.Name(), dst)
		}
		if err != nil {
			_ = os.Remove(tmp.Name())
			return "", fmt.Errorf("failed to copy CA certificates: %w", err)
		}
		return dst, nil
	}
	return "", nil
}

// InstallRestrictedExtensions installs the restrictedExtensions, and returns an error if any of them is unavailable.
// It is for pre-installing them in Docker images, where a failed download must fail the build:
// handles skip an unavailable extension (see installedRestrictedExtensions), so the image would otherwise ship without it.
func InstallRestrictedExtensions(logger *zap.Logger) error {
	installed := installedRestrictedExtensions(logger)
	var missing []string
	for _, ext := range restrictedExtensions {
		if !slices.Contains(installed, ext) {
			missing = append(missing, ext)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("failed to install DuckDB extensions: %s", strings.Join(missing, ", "))
	}
	return nil
}

// installedRestrictedExtensions installs the restrictedExtensions and returns the ones that can be loaded.
// They are not embedded in the binary, so installing them may require a download.
// An unavailable extension is skipped instead of failing every handle: only the models that use it fail.
// Extensions that failed to install are tried again on later calls, at most once per restrictedExtensionsRetryInterval,
// so that a failed download does not disable an extension until the runtime restarts.
func installedRestrictedExtensions(logger *zap.Logger) []string {
	s := &restrictedExtensionsState
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.installed) < len(restrictedExtensions) && time.Since(s.attemptedAt) >= restrictedExtensionsRetryInterval {
		s.attemptedAt = time.Now()
		if s.installed == nil {
			s.installed = make(map[string]bool)
		}
		db, err := sql.Open("duckdb", "")
		if err != nil {
			logger.Warn("duckdb: failed to open database to install extensions", zap.Error(err))
		} else {
			defer db.Close()
			for _, ext := range restrictedExtensions {
				if s.installed[ext] {
					continue
				}
				_, err := db.Exec(fmt.Sprintf("INSTALL '%s'; LOAD '%s';", ext, ext))
				if err != nil {
					logger.Warn("duckdb: extension is unavailable", zap.String("extension", ext), zap.Error(err))
					continue
				}
				s.installed[ext] = true
			}
		}
	}
	var res []string
	for _, ext := range restrictedExtensions {
		if s.installed[ext] {
			res = append(res, ext)
		}
	}
	return res
}
