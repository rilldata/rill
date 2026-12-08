package admin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rilldata/rill/admin/client"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
)

func TestVirtualRepoContainsPaths(t *testing.T) {
	parent := t.TempDir()
	tmpDir := filepath.Join(parent, "instance", "virtual")
	require.NoError(t, os.MkdirAll(tmpDir, os.ModePerm))

	// A file outside the virtual directory that a delete must not remove.
	victim := filepath.Join(parent, "instance", "victim.yaml")
	require.NoError(t, os.WriteFile(victim, []byte("victim"), 0o644))

	files := []*adminv1.VirtualFile{
		{Path: "alerts/ok.yaml", Data: []byte("type: alert")},
		{Path: "/reports/../reports/ok.yaml", Data: []byte("type: report")},
		{Path: "../../escaped.yaml", Data: []byte("escaped")},
		{Path: "/../../escaped.yaml", Data: []byte("escaped")},
		{Path: "alerts/../../../escaped.yaml", Data: []byte("escaped")},
		{Path: "../victim.yaml", Deleted: true},
		{Path: "../../victim.yaml", Deleted: true},
		{Path: "", Data: []byte("root")},
	}
	h := &Handle{
		config: &configProperties{},
		logger: zap.NewNop(),
		admin:  &client.Client{AdminServiceClient: &virtualRepoStub{files: files}},
	}
	r := &virtualRepo{h: h, tmpDir: tmpDir}
	syncErr := r.syncInner(t.Context())

	for _, p := range []string{
		filepath.Join(tmpDir, "escaped.yaml"),
		filepath.Join(parent, "instance", "escaped.yaml"),
		filepath.Join(parent, "escaped.yaml"),
	} {
		require.NoFileExists(t, p)
	}
	require.FileExists(t, victim)

	// Invalid paths are skipped, so they don't block the valid files.
	require.NoError(t, syncErr)
	got, err := os.ReadFile(filepath.Join(tmpDir, drivers.VirtualFilesDir, "alerts", "ok.yaml"))
	require.NoError(t, err)
	require.Equal(t, "type: alert", string(got))
	got, err = os.ReadFile(filepath.Join(tmpDir, drivers.VirtualFilesDir, "reports", "ok.yaml"))
	require.NoError(t, err)
	require.Equal(t, "type: report", string(got))
}

// virtualRepoStub returns files on the first PullVirtualRepo call and no files after that.
type virtualRepoStub struct {
	adminv1.AdminServiceClient
	files []*adminv1.VirtualFile
	calls int
}

func (s *virtualRepoStub) PullVirtualRepo(ctx context.Context, req *adminv1.PullVirtualRepoRequest, opts ...grpc.CallOption) (*adminv1.PullVirtualRepoResponse, error) {
	s.calls++
	if s.calls > 1 {
		return &adminv1.PullVirtualRepoResponse{NextPageToken: "done"}, nil
	}
	return &adminv1.PullVirtualRepoResponse{Files: s.files, NextPageToken: "next"}, nil
}
