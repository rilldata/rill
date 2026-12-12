package rduckdb

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizePostgresConnectionString(t *testing.T) {
	certDir := "/tmp/instance"
	for dsn, want := range map[string]string{
		// Keyword/value form, with libpq's quoting and escaping.
		"host=pg.example.com port=5432 dbname=db user=u password=secret sslmode=require": "host=pg.example.com port=5432 dbname=db user=u password=secret sslmode=require sslcertmode=disable passfile=/dev/null/pgpass",
		"host = pg  dbname='my db' password='it\\'s' options='-c search_path=s'":         `host=pg dbname='my db' password='it\'s' options='-c search_path=s' sslcertmode=disable passfile=/dev/null/pgpass`,
		`host=pg password=a\ b`:       `host=pg password='a b' sslcertmode=disable passfile=/dev/null/pgpass`,
		"hostaddr=10.0.0.1 dbname=db": "hostaddr=10.0.0.1 dbname=db sslcertmode=disable passfile=/dev/null/pgpass",
		"host=pg dbname=postgres":     "host=pg dbname=postgres sslcertmode=disable passfile=/dev/null/pgpass",
		"postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable": "user=postgres password=postgres host=localhost port=5432 dbname=postgres sslmode=disable sslcertmode=disable passfile=/dev/null/pgpass",
		"host=h1,h2 hostaddr=10.0.0.1,10.0.0.2":                                "host=h1,h2 hostaddr=10.0.0.1,10.0.0.2 sslcertmode=disable passfile=/dev/null/pgpass",
		// Certificates written by the connector, and the system root store.
		"host=pg sslmode=verify-full sslrootcert=/tmp/instance/duckdb/sqlstore-1/root.crt sslcert=/tmp/instance/duckdb/sqlstore-1/client.crt sslkey=/tmp/instance/duckdb/sqlstore-1/client.key": "host=pg sslmode=verify-full sslrootcert=/tmp/instance/duckdb/sqlstore-1/root.crt sslcert=/tmp/instance/duckdb/sqlstore-1/client.crt sslkey=/tmp/instance/duckdb/sqlstore-1/client.key passfile=/dev/null/pgpass",
		"host=pg sslrootcert=system sslcertmode=disable": "host=pg sslrootcert=system sslcertmode=disable passfile=/dev/null/pgpass",
		// Without a client certificate and its key, libpq must not send one from the runtime user's home directory, whatever sslcertmode says.
		"host=pg sslcertmode=require":                                                       "host=pg sslcertmode=disable passfile=/dev/null/pgpass",
		"host=pg sslcertmode=allow sslkey=/tmp/instance/client.key":                         "host=pg sslkey=/tmp/instance/client.key sslcertmode=disable passfile=/dev/null/pgpass",
		"host=pg sslcert=/tmp/instance/client.crt sslkey=/tmp/instance/client.key sslcert=": "host=pg sslcert=/tmp/instance/client.crt sslkey=/tmp/instance/client.key sslcert='' sslcertmode=disable passfile=/dev/null/pgpass",
		// URI form.
		"postgres://u:p%40ss@pg.example.com:5433/db?sslmode=require&application_name=rill": "user=u password=p@ss host=pg.example.com port=5433 dbname=db sslmode=require application_name=rill sslcertmode=disable passfile=/dev/null/pgpass",
		"postgresql://pg1:5432,pg2/db?target_session_attrs=read-write":                     "host=pg1,pg2 port=5432, dbname=db target_session_attrs=read-write sslcertmode=disable passfile=/dev/null/pgpass",
		"postgresql://[::1]:5432/db?ssl=true":                                              "host=::1 port=5432 dbname=db sslmode=require sslcertmode=disable passfile=/dev/null/pgpass",
		"postgresql:///db?hostaddr=10.0.0.1":                                               "dbname=db hostaddr=10.0.0.1 sslcertmode=disable passfile=/dev/null/pgpass",
	} {
		got, err := NormalizePostgresConnectionString(dsn, certDir)
		require.NoError(t, err, dsn)
		require.Equal(t, want, got, dsn)
	}

	for _, dsn := range []string{
		// Options that make libpq access local files.
		"host=pg sslkeylogfile=/tmp/keylog",
		"host=pg passfile=/etc/passwd",
		"host=pg service=x",
		"host=pg sslcrl=/etc/crl.pem",
		"host=pg sslcrldir=/etc",
		"host=pg sslcert=/etc/ssl/cert.pem",
		"host=pg sslkey=/tmp/instance/../other/client.key",
		"host=pg sslrootcert=relative.crt",
		"host=pg sslkey=/tmp/instance",
		// A client certificate without its key, which libpq would read from the runtime user's home directory.
		"host=pg sslcert=/tmp/instance/client.crt",
		"host=pg sslcert=/tmp/instance/client.crt sslkey=",
		"postgresql://pg/db?sslkeylogfile=%2Ftmp%2Fkeylog",
		"postgresql://pg/db?passfile=/etc/passwd",
		// Other options that are not allowed.
		"host=pg requirepeer=postgres",
		"host=pg krbsrvname=x",
		"host=pg replication=database",
		"host=pg oauth_issuer=https://example.com",
		"host=pg dbname='host=other sslkeylogfile=/tmp/keylog'",
		"host=pg dbname=postgresql://other/db",
		// Unix sockets, which libpq also uses without a host.
		"dbname=db",
		"host=/var/run/postgresql dbname=db",
		"host=@abstract dbname=db",
		"host=pg,/var/run/postgresql",
		"host=pg, dbname=db",
		"postgresql:///db",
		"postgresql://%2Fvar%2Frun%2Fpostgresql/db",
		"postgresql://pg/db?host=/var/run/postgresql",
		// Syntax errors.
		"host=pg dbname",
		"host='pg",
		"postgresql://pg/db?sslmode",
		"postgresql://[::1/db",
		"postgresql://pg/db?x=%zz",
		"postgresql://pg/db?password=%00",
	} {
		_, err := NormalizePostgresConnectionString(dsn, certDir)
		require.Error(t, err, dsn)
	}

	// Errors must not echo the password.
	for _, dsn := range []string{
		"postgresql://u:hunter2%zz@pg/db",
		"host=pg hunter2",
		"postgresql://pg/db?hunter2",
		"postgresql://u:hunter2@[::1/db",
		"host=pg password=first hunter2=part",
	} {
		_, err := NormalizePostgresConnectionString(dsn, certDir)
		require.Error(t, err, dsn)
		require.NotContains(t, err.Error(), "hunter2", dsn)
	}

	// Certificate files are rejected when there is no certificate directory.
	_, err := NormalizePostgresConnectionString("host=pg sslcert=/tmp/instance/client.crt", "")
	require.Error(t, err)
}

func TestCheckMySQLConnectionString(t *testing.T) {
	certDir := "/tmp/instance"
	for _, dsn := range []string{
		"host=db user=u passwd=secret db=mydb port=3306",
		"host=db user=u password=p@ss database=mydb ssl_mode=required ssl_ca=/tmp/instance/duckdb/ca.pem",
		"mysql://u:p%40ss@db.example.com:3306/mydb",
		"mysql://u:p@db/mydb?ssl-mode=REQUIRED",
	} {
		require.NoError(t, CheckMySQLConnectionString(dsn, certDir), dsn)
	}
	for _, dsn := range []string{
		"host=db socket=/tmp/mysql.sock",
		"host=/tmp/mysql.sock",
		"host=db ssl_key=/etc/ssl/key.pem",
		"host=db ssl_crlpath=/etc",
		"host=db plugin_dir=/tmp",
		"host=db host=other",
		"host=db password='a b'",
		`host=db password=a\b`,
		"host=db password=a;socket=/tmp/mysql.sock",
		"host=db password=a=b",
		"host = db",
		"mysql://u@%2Ftmp%2Fmysql.sock/db",
		"mysql://u@db/mydb?socket=/tmp/mysql.sock",
		"mysql://u@db/mydb?ssl-ca=/etc/ca.pem",
		"mysql://u@db/my db",
	} {
		require.Error(t, CheckMySQLConnectionString(dsn, certDir), dsn)
	}

	// Errors must not echo the password.
	for _, dsn := range []string{
		"host=db password=first hunter2=part",
		"mysql://u:p@db/mydb?ssl-mode=REQUIRED&hunter2",
	} {
		err := CheckMySQLConnectionString(dsn, certDir)
		require.Error(t, err, dsn)
		require.NotContains(t, err.Error(), "hunter2", dsn)
	}
}
