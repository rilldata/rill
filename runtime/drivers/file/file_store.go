package file

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
)

// FilePaths implements drivers.FileStore
func (c *connection) FilePaths(ctx context.Context, src map[string]any) ([]string, func(), error) {
	conf, err := parseSourceProperties(src)
	if err != nil {
		return nil, nil, err
	}

	path, err := c.resolveLocalPath(conf.Path)
	if err != nil {
		return nil, nil, err
	}

	// get all files in case glob passed
	localPaths, err := doublestar.FilepathGlob(path)
	if err != nil {
		return nil, nil, err
	}
	if len(localPaths) == 0 {
		return nil, nil, fmt.Errorf("file does not exist at %q", conf.Path)
	}

	// Matches may be symlinks or .git. DuckDB re-expands glob characters even in a file list (e.g. "[.]git" as ".git"), so refuse those too.
	if !c.driverConfig.AllowHostAccess {
		for _, p := range localPaths {
			if strings.ContainsAny(p, "*?[") {
				return nil, nil, fmt.Errorf("invalid path %q: it matches %q, which contains glob characters", conf.Path, filepath.Base(p))
			}
			err := fileutil.EnsureWithinRoot(p, c.root)
			if err != nil {
				return nil, nil, fmt.Errorf("invalid path %q: it matches %q: %w", conf.Path, filepath.Base(p), err)
			}
		}
	}

	return localPaths, func() {}, nil
}

func (c *connection) resolveLocalPath(path string) (string, error) {
	return fileutil.ResolveLocalPath(path, c.root, c.driverConfig.AllowHostAccess)
}
