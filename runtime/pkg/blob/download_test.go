package blob

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gocloud.dev/blob"
	_ "gocloud.dev/blob/memblob"
)

func TestDownload(t *testing.T) {
	bucket := newTestBucket(t, map[string]string{
		"2020/01/01/aata.txt": "hello",
		"2020/01/02/bata.txt": "world",
		"2020/02/03/cata.txt": "writing",
		"2020/02/04/data.txt": "test",
	})

	tests := []struct {
		name        string
		glob        string
		wantContent []string
		wantErr     bool
	}{
		{
			name:        "single file found",
			glob:        "2020/01/01/aata.txt",
			wantContent: []string{"hello"},
			wantErr:     false,
		},
		{
			name:        "recursive glob",
			glob:        "2020/**/*.txt",
			wantContent: []string{"hello", "world", "writing", "test"},
			wantErr:     false,
		},
		{
			name:        "non recursive glob",
			glob:        "2020/0?/0[1-3]/{a,b}ata.txt",
			wantContent: []string{"hello", "world"},
			wantErr:     false,
		},
		{
			name:        "glob absent",
			glob:        "2020/**/*.csv",
			wantContent: []string{},
			wantErr:     false,
		},
		{
			name:        "single file",
			glob:        "2020/01/01/aata.txt",
			wantContent: []string{"hello"},
			wantErr:     false,
		},
		{
			name:        "single file not found",
			glob:        "2020/01/01/aata.csv",
			wantContent: []string{},
			wantErr:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it, err := bucket.Download(context.Background(), &DownloadOptions{
				Glob:    tt.glob,
				TempDir: t.TempDir(),
			})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			defer it.Close()

			var contents []string
			for {
				next, err := it.Next(context.Background())
				if errors.Is(err, io.EOF) {
					break
				}
				if tt.wantErr {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)

				for _, path := range next {
					data, err := os.ReadFile(path)
					require.NoError(t, err)
					contents = append(contents, string(data))
				}
			}
		})
	}
}

func newTestBucket(t *testing.T, files map[string]string) *Bucket {
	ctx := context.Background()
	underlying, err := blob.OpenBucket(ctx, "mem://")
	require.NoError(t, err)
	for key, value := range files {
		require.NoError(t, underlying.WriteAll(ctx, key, []byte(value), nil))
	}
	bucket, err := NewBucket(underlying, zap.NewNop())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, bucket.Close())
	})
	return bucket
}

func TestDownloadKeysStayInTempDir(t *testing.T) {
	// Object stores may list keys that resolve to parent directories.
	// For example, GCS keys are unescaped when listed, so "x/..__0x2f__..__0x2f__escape.txt" is listed as "x/../../escape.txt".
	bucket := newTestBucket(t, map[string]string{
		"x/../../escape.txt":      "planted",
		"x/../../../escape.txt":   "planted",
		"x/ok/../../escape.txt":   "planted",
		"y/../stays_in_temp.txt":  "ok",
		"y/nested/../in_temp.txt": "ok",
	})

	for _, glob := range []string{"x/**", "x/../../escape.txt"} {
		t.Run(glob, func(t *testing.T) {
			tempDir := t.TempDir()
			it, err := bucket.Download(t.Context(), &DownloadOptions{
				Glob:    glob,
				TempDir: tempDir,
			})
			require.NoError(t, err)
			for {
				_, err = it.Next(t.Context())
				if err != nil {
					break
				}
			}
			require.ErrorContains(t, err, "outside the download directory")
			require.NoError(t, it.Close())

			// Nothing was written outside the iterator's own temporary directory (which Close removes).
			entries, err := os.ReadDir(tempDir)
			require.NoError(t, err)
			require.Empty(t, entries)
			_, err = os.Stat(filepath.Join(filepath.Dir(tempDir), "escape.txt"))
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}

	// Keys with ".." segments that stay inside the download directory keep working.
	tempDir := t.TempDir()
	it, err := bucket.Download(t.Context(), &DownloadOptions{
		Glob:    "y/**",
		TempDir: tempDir,
	})
	require.NoError(t, err)
	var contents []string
	for {
		next, err := it.Next(t.Context())
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		for _, path := range next {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			contents = append(contents, string(data))
		}
	}
	require.Equal(t, []string{"ok", "ok"}, contents)

	// Close removed the download directory it created.
	require.NoError(t, it.Close())
	entries, err := os.ReadDir(tempDir)
	require.NoError(t, err)
	require.Empty(t, entries)
}
