package fileutil

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFullExt(t *testing.T) {
	variations := []struct {
		Path        string
		ExpectedExt string
	}{
		{"file.tar.gz", ".tar.gz"},
		{"/path/to/file.tar.gz", ".tar.gz"},
		{"/path/to/../file.tar.gz", ".tar.gz"},
		{"./file.tar.gz", ".tar.gz"},
		{"https://server.com/path/file.tar.gz", ".tar.gz"},
		{".env", ".env"},
	}
	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			ext := FullExt(tt.Path)
			require.Equal(t, ext, tt.ExpectedExt)
		})
	}
}

func TestGetFileName(t *testing.T) {
	variations := []struct {
		Path         string
		ExpectedName string
	}{
		{"file.yaml", "file"},
		{"file.tar.gz", "file"},
		{"/path/to/file.tar.gz", "file"},
		{"/path/to/../file.tar.gz", "file"},
		{"./file.tar.gz", "file"},
		{"https://server.com/path/file.tar.gz", "file"},
	}
	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			ext := Stem(tt.Path)
			require.Equal(t, ext, tt.ExpectedName)
		})
	}
}

func TestExpandHome(t *testing.T) {
	usr, err := user.Current()
	require.NoError(t, err)
	home := usr.HomeDir

	variations := []struct {
		Path         string
		ExpectedPath string
	}{
		{"file.yaml", "file.yaml"},
		{"./file.tar.gz", "./file.tar.gz"},
		{"~", home},
		{"~/", home},
		{"~file.yaml", "~file.yaml"},
		{"~/path/to/file.tar.gz", home + "/path/to/file.tar.gz"},
		{"/path/to/file.tar.gz", "/path/to/file.tar.gz"},
	}

	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			home, err := ExpandHome(tt.Path)
			require.NoError(t, err)
			require.Equal(t, tt.ExpectedPath, home)
		})
	}
}

func TestResolveLocalPath(t *testing.T) {
	sep := string(filepath.Separator)
	root := filepath.Clean("/data/proj123")

	variations := []struct {
		Name            string
		Path            string
		Root            string
		AllowHostAccess bool
		Expected        string
		ExpectErr       bool
	}{
		// Relative paths within the root are joined and cleaned.
		{"relative within root", "sub/file.csv", root, false, filepath.Join(root, "sub", "file.csv"), false},
		{"relative to root itself", ".", root, false, root, false},

		// Absolute paths within the root are allowed.
		{"absolute within root", filepath.Join(root, "file.csv"), root, false, filepath.Join(root, "file.csv"), false},

		// Absolute path traversal must be rejected once cleaned.
		{"absolute traversal", root + sep + ".." + sep + ".." + sep + "etc" + sep + "passwd", root, false, "", true},

		// Relative traversal escaping the root must be rejected.
		{"relative traversal", ".." + sep + ".." + sep + "etc" + sep + "passwd", root, false, "", true},

		// Sibling directory sharing the root's prefix must not pass the check.
		{"sibling prefix collision", "/data/proj123-x/secret", root, false, "", true},
		{"relative sibling prefix collision", ".." + sep + "proj123-x" + sep + "secret", root, false, "", true},

		// With host access enabled, any path is allowed (but still cleaned).
		{"host access bypasses sandbox", root + sep + ".." + sep + "etc" + sep + "passwd", root, true, filepath.Clean("/data/etc/passwd"), false},
	}

	for _, tt := range variations {
		t.Run(tt.Name, func(t *testing.T) {
			got, err := ResolveLocalPath(tt.Path, tt.Root, tt.AllowHostAccess)
			if tt.ExpectErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.Expected, got)
		})
	}
}

func TestIsGlob(t *testing.T) {
	variations := []struct {
		Path     string
		Expected bool
	}{
		// No glob
		{"plain/path/file.txt", false},
		{"file.txt", false},
		{"C:\\Users\\file.txt", false},

		// Simple globs
		{"file*.txt", true},
		{"file?.txt", true},
		{"file[0-9].txt", true},
		{"file{a,b}.txt", true},
		{"a/b/*", true},
		{"*/test", true},

		// Escaped meta characters (should NOT be glob)
		{`escaped\*star.txt`, false},
		{`escaped\?mark.txt`, false},
		{`escaped\[abc].txt`, false},
		{`escaped\{a,b}.txt`, false},

		// Mixed escaped and unescaped
		{`dir/\*/file*.txt`, true}, // escaped *, but later real *
		{`dir/\[abc]/file`, false}, // only escaped meta
		{`dir/\{x}/file?`, true},   // escaped { }, but unescaped ?

		// Escape at end (no following char)
		{`endswithslash\`, false},

		// Meta in first segment
		{"*file.txt", true},
		{"?file.txt", true},
		{"[a]file.txt", true},
		{"{x}file.txt", true},
	}

	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			got := IsGlob(tt.Path)
			require.Equal(t, tt.Expected, got)
		})
	}
}

func TestIsDoubleStartGlob(t *testing.T) {
	variations := []struct {
		Path     string
		Expected bool
	}{
		// No double-star
		{"plain/path/file.txt", false},
		{"a/b/*/c", false},
		{"file*.txt", false},
		{"*", false},

		// Simple double-star
		{"**", true},
		{"**/file.txt", true},
		{"a/**/b", true},
		{"a/b/**", true},
		{"a/**", true},

		// Multiple stars but not double-star
		{"***", true}, // contains "**"
		{"a/*/**/c", true},

		// Escaped double-star (should NOT count)
		{`a/\**/b`, false},
		{`\**`, false},

		// Mixed escaped and unescaped
		{`a/\**/**/b`, true}, // second ** is real
		{`a/**/\**/b`, true}, // first ** is real

		// Edge cases
		{"", false},
		{`endswithslash\`, false},
	}

	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			got := IsDoubleStarGlob(tt.Path)
			require.Equal(t, tt.Expected, got)
		})
	}
}

func TestGlobPrefix(t *testing.T) {
	variations := []struct {
		Path           string
		ExpectedPrefix string
	}{
		{"a/b/c/*.txt", "a/b/c/"},
		{"a/b/c/file*.txt", "a/b/c/file"},
		{"meta*/**", "meta"},
		{"/var/log/*", "/var/log/"},
		{"../../path/to/meta*/**", "../../path/to/meta"},
		{"plain/path/no_glob", "plain/path/no_glob"},
		{"file?.go", "file"},
		{`escaped\*star.txt`, `escaped\*star.txt`}, // escaped '*' is literal
		{`dir/\[abc]/file`, `dir/\[abc]/file`},     // escaped '[' is literal
	}

	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			prefix := GlobPrefix(tt.Path)
			require.Equal(t, tt.ExpectedPrefix, prefix)
		})
	}
}

func TestPathLevel(t *testing.T) {
	variations := []struct {
		Path     string
		Delim    byte
		Expected int
	}{
		// Basic paths
		{"a/b/c/", '/', 3},
		{"a/b/c", '/', 3},
		{"a/b/c/txt", '/', 4},
		{"a//b///c", '/', 3},

		// Windows-style delimiter
		{`a\b\c\`, '\\', 3},

		// Empty path
		{"", '/', 0},

		// Glob paths (treated as plain text)
		{"a/b/*.txt", '/', 3},
		{"a/**/b", '/', 3},

		// Escaped glob characters
		{`a/b/\*.txt`, '/', 3},
	}

	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			got := PathLevel(tt.Path, tt.Delim)
			require.Equal(t, tt.Expected, got)
		})
	}
}

func TestPrefixUntilLevel(t *testing.T) {
	variations := []struct {
		Path     string
		Level    int
		Delim    byte
		Expected string
	}{
		// Basic paths
		{"a/b/c/d.txt", 1, '/', "a/"},
		{"a/b/c/d.txt", 2, '/', "a/b/"},
		{"a/b/c/d.txt", 3, '/', "a/b/c/"},
		{"a/b/c/d.txt", 4, '/', "a/b/c/d.txt"},

		// Trailing slash
		{"a/b/c/", 2, '/', "a/b/"},

		// Repeated delimiters (empty components ignored)
		{"a/b//c/d.txt", 3, '/', "a/b//c/"},

		// Leading delimiter
		{"/a/b/c", 2, '/', "/a/b/"},

		// Single component
		{"a", 1, '/', "a"},

		// Level greater than components → whole path as dir
		{"a/b", 5, '/', "a/b"},

		// Empty / zero level
		{"a/b/c", 0, '/', ""},
		{"", 2, '/', ""},
	}

	for _, tt := range variations {
		t.Run(tt.Path, func(t *testing.T) {
			got := PrefixUntilLevel(tt.Path, tt.Level, tt.Delim)
			require.Equal(t, tt.Expected, got)
		})
	}
}

func TestResolveLocalPathSymlinks(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.csv")
	require.NoError(t, os.WriteFile(secret, []byte("a,b\n1,2\n"), 0o644))

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "data"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "data", "ok.csv"), []byte("a\n1\n"), 0o644))
	require.NoError(t, os.Symlink(secret, filepath.Join(root, "data", "leak.csv")))
	require.NoError(t, os.Symlink(outside, filepath.Join(root, "linkdir")))
	require.NoError(t, os.Symlink(filepath.Join(root, "data"), filepath.Join(root, "datalink")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "missing.csv"), filepath.Join(root, "data", "dangling.csv")))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".git", "config"), []byte("[remote]"), 0o644))

	allowed := []string{
		"data/ok.csv",
		"datalink/ok.csv",
		"data/missing.csv",
		"new_dir/new.csv",
		// Glob patterns are checked as literal paths; callers check their matches.
		"data/*.csv",
		".gi?/config",
		"[.]git/config",
		"**/config",
	}
	for _, p := range allowed {
		_, err := ResolveLocalPath(p, root, false)
		require.NoError(t, err, "path %q", p)
	}

	rejected := []string{
		"data/leak.csv",
		filepath.Join(root, "data", "leak.csv"),
		"linkdir/secret.csv",
		"linkdir/*.csv",
		"linkdir/missing.csv",
		"data/dangling.csv",
		".git/config",
		"./.git/config",
		"data/../.GIT/config",
	}
	for _, p := range rejected {
		_, err := ResolveLocalPath(p, root, false)
		require.Error(t, err, "path %q", p)
	}

	// With host access, symlinks are followed as before.
	for _, p := range append(allowed, rejected...) {
		_, err := ResolveLocalPath(p, root, true)
		require.NoError(t, err, "path %q", p)
	}
}

func TestNormalizeRepoPath(t *testing.T) {
	valid := map[string]string{
		"":                       "/",
		"/":                      "/",
		".":                      "/",
		"./":                     "/",
		"//":                     "/",
		"rill.yaml":              "/rill.yaml",
		"/rill.yaml":             "/rill.yaml",
		"./models/foo.sql":       "/models/foo.sql",
		"/./models//foo.sql":     "/models/foo.sql",
		"/models/../rill.yaml":   "/rill.yaml",
		"/models/":               "/models",
		".git/config":            "/.git/config",
		"/./.git/config":         "/.git/config",
		"models/./../.git/HEAD":  "/.git/HEAD",
		"/models/foo.sql/../bar": "/models/bar",
	}
	for p, expected := range valid {
		got, err := NormalizeRepoPath(p)
		require.NoError(t, err, "path %q", p)
		require.Equal(t, expected, got, "path %q", p)
	}

	invalid := []string{
		"..",
		"/..",
		"../secret.txt",
		"/../secret.txt",
		"//../secret.txt",
		"/models/../../secret.txt",
		"models/foo\x00.sql",
	}
	for _, p := range invalid {
		_, err := NormalizeRepoPath(p)
		require.Error(t, err, "path %q", p)
	}
}

func TestNormalizeRepoSubpath(t *testing.T) {
	valid := map[string]string{
		"":               "",
		".":              "",
		"/":              "",
		"projects/foo":   "projects/foo",
		"projects/foo/":  "projects/foo",
		"./projects/foo": "projects/foo",
		"/projects/foo":  "projects/foo",
		"a/../b":         "b",
	}
	for s, want := range valid {
		got, err := NormalizeRepoSubpath(s)
		require.NoError(t, err, "subpath %q", s)
		require.Equal(t, want, got, "subpath %q", s)
	}
	invalid := []string{"..", "../..", "../../..", "projects/../../x", "/../x", ".git", "projects/.git", "./.GIT", "a\x00b"}
	for _, s := range invalid {
		_, err := NormalizeRepoSubpath(s)
		require.Error(t, err, "subpath %q", s)
	}
}
