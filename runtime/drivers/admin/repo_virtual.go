package admin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	virtualRetryN    = 3
	virtualRetryWait = 2 * time.Second
	virtualPageSize  = 100
	virtualMaxPages  = 500
)

// virtualRepo represents a repository of virtual files loaded from the Rill Admin service.
// It presents all virtual files as residing under the /__virtual__ path, in order to avoid conflicts with files in archiveRepo or gitRepo.
// It is unsafe for concurrent reads and writes.
type virtualRepo struct {
	h             *Handle
	tmpDir        string
	nextPageToken string
}

func (r *virtualRepo) sync(ctx context.Context) error {
	// Call syncInner with retries
	var err error
	for i := 0; i < virtualRetryN; i++ {
		err = r.syncInner(ctx)
		if err == nil {
			break
		}
		code := status.Code(err)
		if code != codes.Unavailable && code != codes.Internal {
			break
		}
		select {
		case <-time.After(virtualRetryWait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

// syncInner writes the virtual files that changed since the last sync to tmpDir/__virtual__.
// Paths derive from editor-controlled resource names, so they're untrusted: invalid ones are skipped, and files are accessed through an os.Root.
func (r *virtualRepo) syncInner(ctx context.Context) error {
	err := os.MkdirAll(r.tmpDir, os.ModePerm)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(r.tmpDir)
	if err != nil {
		return err
	}
	defer root.Close()

	i := 0
	for i = 0; i < virtualMaxPages; i++ { // Just a failsafe to avoid infinite loops
		res, err := r.h.admin.PullVirtualRepo(ctx, &adminv1.PullVirtualRepoRequest{
			ProjectId: r.h.config.ProjectID,
			PageSize:  virtualPageSize,
			PageToken: r.nextPageToken,
		})
		if err != nil {
			return fmt.Errorf("failed to sync virtual repo: %w", err)
		}

		for _, vf := range res.Files {
			// Don't let one bad path block the other virtual files.
			p, err := fileutil.NormalizeRepoPath(vf.Path)
			if err != nil || p == "/" {
				r.h.logger.Warn("skipping virtual file with invalid path", zap.String("path", vf.Path), observability.ZapCtx(ctx))
				continue
			}
			path := filepath.Join(drivers.VirtualFilesDir, rootRelPath(p))

			if vf.Deleted {
				err = root.Remove(path)
				if err != nil && !os.IsNotExist(err) {
					return fmt.Errorf("failed to remove virtual file %q: %w", vf.Path, err)
				}
				continue
			}

			err = root.MkdirAll(filepath.Dir(path), os.ModePerm)
			if err != nil {
				return fmt.Errorf("could not create directory for virtual file %q: %w", vf.Path, err)
			}

			err = root.WriteFile(path, vf.Data, os.ModePerm)
			if err != nil {
				return fmt.Errorf("failed to write virtual file %q: %w", vf.Path, err)
			}
		}

		r.nextPageToken = res.NextPageToken

		// If there are no more files, we're done for now.
		// We can't just check NextPageToken because it will still be set, enabling us to pull new changes next time this function is called.
		if len(res.Files) == 0 {
			break
		}
	}

	if i == virtualMaxPages {
		return fmt.Errorf("internal: virtualRepo: syncInner ran for over %d iterations", virtualMaxPages)
	}

	return nil
}

func (r *virtualRepo) root() string {
	return r.tmpDir
}
