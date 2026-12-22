package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenBucketOperatorCredentials(t *testing.T) {
	// The data bucket's credentials come from the operator, not from project files,
	// so workload identity federation, which reads a token file on the host, must keep working.
	creds, err := json.Marshal(map[string]any{
		"type":               "external_account",
		"audience":           "//iam.googleapis.com/projects/123/locations/global/workloadIdentityPools/pool/providers/provider",
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          "https://sts.googleapis.com/v1/token",
		"credential_source":  map[string]any{"file": "/var/run/secrets/oidc/token"},
	})
	require.NoError(t, err)

	c, err := New(t.TempDir(), map[string]any{
		"bucket":                              "rill-data",
		"google_application_credentials_json": string(creds),
	})
	require.NoError(t, err)

	bucket, ok, err := c.OpenBucket(t.Context())
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, bucket.Close())
}

func TestClient_DataDir(t *testing.T) {
	tempDir := t.TempDir()
	client := &Client{
		dataDirPath: tempDir,
	}

	client = client.WithPrefix("testprefix")

	tests := []struct {
		name string
		elem []string
	}{
		{
			name: "create single directory",
			elem: []string{"testdir"},
		},
		{
			name: "create nested directories",
			elem: []string{"testdir", "nested"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := client.DataDir(tt.elem...)
			require.NoError(t, err)
			if _, err := os.Stat(got); os.IsNotExist(err) {
				t.Errorf("Client.DataDir() path = %v, directory does not exist", got)
			}
			require.Equal(t, filepath.Join(append([]string{tempDir, "testprefix"}, tt.elem...)...), got)
		})
	}
}

func TestClient_TempDir(t *testing.T) {
	tempDir := os.TempDir()
	client := &Client{
		dataDirPath: tempDir,
	}
	client = client.WithPrefix("testprefix", "testtempdir")

	tests := []struct {
		name string
		elem []string
	}{
		{
			name: "create single temp directory",
			elem: []string{"testtempdir"},
		},
		{
			name: "create nested temp directories",
			elem: []string{"testtempdir", "nested"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := client.TempDir(tt.elem...)
			require.NoError(t, err)
			if _, err := os.Stat(got); os.IsNotExist(err) {
				t.Errorf("Client.TempDir() path = %v, directory does not exist", got)
			}
			require.Equal(t, filepath.Join(append([]string{client.tempDirPath, "testprefix", "testtempdir"}, tt.elem...)...), got)
		})
	}
}

func TestClient_RandomTempDir(t *testing.T) {
	tempDir := t.TempDir()
	client := &Client{
		dataDirPath: tempDir,
	}

	tests := []struct {
		name    string
		pattern string
		elem    []string
	}{
		{
			name:    "create single random temp directory",
			pattern: "testtempdir-*",
			elem:    []string{"random"},
		},
		{
			name:    "create nested random temp directories",
			pattern: "testtempdir-*",
			elem:    []string{"random", "nested"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := client.RandomTempDir(tt.pattern, tt.elem...)
			require.NoError(t, err)
			if _, err := os.Stat(got); os.IsNotExist(err) {
				t.Errorf("Client.RandomTempDir() path = %v, directory does not exist", got)
			}
			require.Equal(t, filepath.Join(append([]string{client.tempDirPath}, tt.elem...)...), filepath.Dir(got))
		})
	}
}

func TestClient_RejectsUnsafePathSegments(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	tempDir := filepath.Join(root, "temp")
	client := &Client{
		dataDirPath: dataDir,
		tempDirPath: tempDir,
	}

	unsafe := []string{"", ".", "..", "../other", "a/b", `a\b`, "a\x00b"}
	for _, seg := range unsafe {
		t.Run("prefix "+seg, func(t *testing.T) {
			c := client.WithPrefix("instance", seg)
			_, err := c.DataDir()
			require.Error(t, err)
			_, err = c.TempDir()
			require.Error(t, err)
			_, err = c.RandomTempDir("x-*")
			require.Error(t, err)
			_, _, err = c.OpenBucket(t.Context())
			require.Error(t, err)
		})
		t.Run("elem "+seg, func(t *testing.T) {
			c := client.WithPrefix("instance")
			_, err := c.DataDir(seg)
			require.Error(t, err)
			_, err = c.TempDir(seg)
			require.Error(t, err)
			_, _, err = c.OpenBucket(t.Context(), seg)
			require.Error(t, err)
			require.Error(t, client.RemovePrefix(t.Context(), seg))
		})
	}

	// Nothing may have been created or removed outside the prefixed directories.
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries)

	// Names that are valid connector or instance names today keep working.
	for _, seg := range []string{"duckdb", "my-s3", "my_conn.v2", "my conn", "ns:conn", "..hidden", "a..b"} {
		got, err := client.WithPrefix("instance", seg).DataDir()
		require.NoError(t, err)
		require.Equal(t, filepath.Join(dataDir, "instance", seg), got)
	}
}
