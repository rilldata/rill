package duckdb

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rilldata/rill/runtime/drivers"
	activity "github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	_ "github.com/rilldata/rill/runtime/drivers/postgres"
)

// TestHostedPreRestrictionConnectionStrings checks that Postgres connection strings, which are attached before DuckDB's access is restricted,
// cannot make libpq write files. libpq appends TLS secrets to the file named by sslkeylogfile during the TLS handshake,
// so the test uses a fake Postgres server that completes one.
func TestHostedPreRestrictionConnectionStrings(t *testing.T) {
	ctx := t.Context()
	port, connections := startFakeTLSPostgres(t)
	outside := t.TempDir()

	// Control: libpq writes the key log when DuckDB attaches such a connection string.
	control := filepath.Join(outside, "control.log")
	db, err := sql.Open("duckdb", "")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, "INSTALL postgres; LOAD postgres")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, fmt.Sprintf("ATTACH %s AS d (TYPE postgres)", safeSQLString(fmt.Sprintf("host=127.0.0.1 port=%d dbname=x user=x sslmode=require connect_timeout=5 sslkeylogfile=%s", port, control))))
	require.Error(t, err)
	require.FileExists(t, control)

	h := newHostedTestHandle(t, nil)
	keylog := filepath.Join(filepath.Dir(h.outsideFile), "keylog.txt")
	pgHandle, err := drivers.Open(ctx, "postgres", "postgres", "instance", map[string]any{"database_url": "postgres://x@127.0.0.1:1/x"}, h.storage.WithPrefix("instance", "postgres"), activity.NewNoopClient(), zap.NewNop())
	require.NoError(t, err)
	defer pgHandle.Close()
	executePostgresModel := func(dsn string) error {
		opts := &drivers.ModelExecutorOptions{
			ModelName:       "model",
			InputHandle:     pgHandle,
			InputConnector:  "postgres",
			OutputHandle:    h.handle,
			OutputConnector: "duckdb",
			Env:             &drivers.ModelEnv{AllowHostAccess: false, RepoRoot: h.repoRoot, StageChanges: true, DefaultMaterialize: true},
		}
		e := &sqlStoreToSelfExecutor{c: h.handle.(*connection)}
		_, err := e.Execute(ctx, &drivers.ModelExecuteOptions{
			ModelExecutorOptions: opts,
			InputProperties:      map[string]any{"sql": "SELECT 1", "dsn": dsn},
			OutputProperties:     map[string]any{},
		})
		return err
	}

	// Postgres to DuckDB models reject options that access local files, in both connection string forms, before connecting.
	before := connections.Load()
	for _, dsn := range []string{
		fmt.Sprintf("host=127.0.0.1 port=%d dbname=x user=x sslmode=require sslkeylogfile=%s", port, keylog),
		fmt.Sprintf("postgres://x@127.0.0.1:%d/x?sslmode=require&sslkeylogfile=%s", port, url.QueryEscape(keylog)),
		fmt.Sprintf("host=127.0.0.1 port=%d dbname=x user=x passfile=%s", port, h.outsideFile),
	} {
		err := executePostgresModel(dsn)
		require.ErrorContains(t, err, "unknown or disallowed option", dsn)
	}

	// DuckLake connectors with a Postgres catalog reject them too.
	ducklake, err := drivers.Open(ctx, "duckdb", "ducklake", "instance", map[string]any{
		"attach": fmt.Sprintf("'ducklake:postgres:host=127.0.0.1 port=%d dbname=x user=x sslmode=require sslkeylogfile=%s' AS lake", port, keylog),
	}, h.storage.WithPrefix("instance", "ducklake"), activity.NewNoopClient(), zap.NewNop())
	if err == nil {
		_ = ducklake.Close()
	}
	require.ErrorContains(t, err, "invalid attach clause")
	require.Equal(t, before, connections.Load(), "no connection should be attempted")
	require.NoFileExists(t, keylog)

	// Project SQL cannot persist secrets, which DuckDB would apply to the next attaches before the restriction
	// (for example, a default Postgres secret that sets SSLKEYLOGFILE; see TestPostgresToDuckLakeTransfer for that one).
	_, err = h.execute(ctx, "SELECT 1 AS x", map[string]any{"pre_exec": "CREATE PERSISTENT SECRET (TYPE s3, KEY_ID 'key', SECRET 'secret')"})
	require.ErrorContains(t, err, "Permission Error")
	olap, ok := h.handle.AsOLAP("")
	require.True(t, ok)
	_, err = olap.Query(ctx, &drivers.Statement{Query: "CREATE PERSISTENT SECRET (TYPE s3, KEY_ID 'key', SECRET 'secret')"})
	require.ErrorContains(t, err, "Permission Error")
	err = executePostgresModel(fmt.Sprintf("host=127.0.0.1 port=%d dbname=x user=x sslmode=require connect_timeout=5", port))
	require.Error(t, err)
	require.Greater(t, connections.Load(), before, "the model should have connected to the server")
	require.NoFileExists(t, keylog)
}

// startFakeTLSPostgres starts a server that accepts Postgres' SSLRequest, completes a TLS handshake and closes the connection.
// It returns its port and a counter of connections.
func startFakeTLSPostgres(t *testing.T) (int, *atomic.Int32) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cfg := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	connections := &atomic.Int32{}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				for {
					var header [8]byte
					if _, err := io.ReadFull(conn, header[:]); err != nil {
						return
					}
					switch binary.BigEndian.Uint32(header[4:]) {
					case 80877104: // GSSENCRequest
						_, _ = conn.Write([]byte{'N'})
					case 80877103: // SSLRequest
						_, _ = conn.Write([]byte{'S'})
						_ = tls.Server(conn, cfg).Handshake()
						return
					default:
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, connections
}
