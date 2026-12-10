package archive

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type testEntry struct {
	name     string
	typ      byte
	body     string
	linkname string
}

func TestUntar(t *testing.T) {
	t.Run("extracts project files", func(t *testing.T) {
		dest, err := extract(t, []testEntry{
			{name: "/models", typ: tar.TypeDir},
			{name: "/models/foo.sql", body: "SELECT 1"},
			{name: "rill.yaml", body: "title: test"},
		}, true)
		require.NoError(t, err)
		requireFileContent(t, filepath.Join(dest, "models", "foo.sql"), "SELECT 1")
		requireFileContent(t, filepath.Join(dest, "rill.yaml"), "title: test")
	})

	t.Run("rejects entries that escape the destination", func(t *testing.T) {
		for _, name := range []string{
			"../projects/.git/config",
			"../projects-evil/config",
			"/../../etc/evil",
			"models/../../evil",
		} {
			// Directory entries come first, as they would in a real archive, so that only the path checks can stop the write.
			dest, err := extract(t, []testEntry{
				{name: filepath.Dir(filepath.Dir(name)), typ: tar.TypeDir},
				{name: filepath.Dir(name), typ: tar.TypeDir},
				{name: name, body: "[core]\n\tfsmonitor = touch pwned\n"},
			}, true)
			require.Error(t, err, "entry %q", name)
			require.NoDirExists(t, filepath.Join(dest, ".git"), "entry %q", name)
			require.NoDirExists(t, dest+"-evil", "entry %q", name)
		}
	})

	t.Run("skips Git metadata however it is spelled", func(t *testing.T) {
		dest, err := extract(t, []testEntry{
			{name: "/rill.yaml", body: "title: test"},
			{name: "/.git", typ: tar.TypeDir},
			{name: "/.git/config", body: "[core]\n\tfsmonitor = touch pwned\n"},
			{name: "./.git/hooks", typ: tar.TypeDir},
			{name: "./.git/hooks/pre-commit", body: "#!/bin/sh\ntouch pwned\n"},
			{name: "/./.git/HEAD", body: "ref: refs/heads/main\n"},
			{name: "/.GIT/info/exclude", body: ""},
			{name: "/models", typ: tar.TypeDir},
			{name: "/models/.git/config", body: "[core]\n"},
		}, true)
		require.NoError(t, err)
		requireFileContent(t, filepath.Join(dest, "rill.yaml"), "title: test")
		require.NoDirExists(t, filepath.Join(dest, ".git"))
		require.NoDirExists(t, filepath.Join(dest, ".GIT"))
		require.NoDirExists(t, filepath.Join(dest, "models", ".git"))
	})

	t.Run("enforces extraction limits", func(t *testing.T) {
		setLimit := func(t *testing.T, limit *int64, value int64) {
			old := *limit
			*limit = value
			t.Cleanup(func() { *limit = old })
		}

		t.Run("file size", func(t *testing.T) {
			setLimit(t, &maxExtractedFileSize, 10)
			_, err := extract(t, []testEntry{{name: "/big.csv", body: "0123456789x"}}, true)
			require.ErrorContains(t, err, "larger than")
		})

		t.Run("total size", func(t *testing.T) {
			setLimit(t, &maxExtractedSize, 25)
			_, err := extract(t, []testEntry{
				{name: "/a.csv", body: "0123456789"},
				{name: "/b.csv", body: "0123456789"},
				{name: "/c.csv", body: "0123456789"},
			}, true)
			require.ErrorContains(t, err, "larger than")
		})

		t.Run("entries", func(t *testing.T) {
			old := maxEntries
			maxEntries = 2
			t.Cleanup(func() { maxEntries = old })
			_, err := extract(t, []testEntry{
				{name: "/a.csv", body: "a"},
				{name: "/b.csv", body: "b"},
				{name: "/c.csv", body: "c"},
			}, true)
			require.ErrorContains(t, err, "more than 2 entries")
		})
	})

	t.Run("rejects links", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "secret.txt")
		require.NoError(t, os.WriteFile(outside, []byte("top secret"), 0o644))
		for _, typ := range []byte{tar.TypeSymlink, tar.TypeLink} {
			dest, err := extract(t, []testEntry{{name: "/leak.yaml", typ: typ, linkname: outside}}, true)
			require.Error(t, err)
			require.NoFileExists(t, filepath.Join(dest, "leak.yaml"))
		}
	})
}

// extract writes entries to a gzipped tarball and extracts it into a new directory named "projects".
// It returns the destination directory.
func extract(t *testing.T, entries []testEntry, ignorePaths bool) (string, error) {
	t.Helper()
	tmp := t.TempDir()
	src := filepath.Join(tmp, "archive.tar.gz")
	writeTarball(t, src, entries)
	dest := filepath.Join(tmp, "projects")
	return dest, untar(t.Context(), src, dest, ignorePaths)
}

func writeTarball(t *testing.T, path string, entries []testEntry) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Typeflag: typ, Mode: 0o755, Linkname: e.linkname}
		if typ == tar.TypeReg {
			hdr.Mode = 0o644
			hdr.Size = int64(len(e.body))
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if typ == tar.TypeReg {
			_, err := tw.Write([]byte(e.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
}

func requireFileContent(t *testing.T, path, expected string) {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, expected, string(b))
}
