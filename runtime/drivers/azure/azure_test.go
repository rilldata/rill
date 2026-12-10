package azure_test

import (
	"testing"

	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/activity"
	"github.com/rilldata/rill/runtime/storage"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestOpenValidatesAccount(t *testing.T) {
	for _, account := range []string{"rill", "devstoreaccount1", "MyAccount", "abcdefghijklmnopqrstuvwx"} {
		h, err := drivers.Open(t.Context(), "azure", "azure", "default", map[string]any{"azure_storage_account": account}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.NoError(t, err, account)
		require.NoError(t, h.Close())
	}

	// Each of these would send requests, and the credentials attached to them, to another host
	for _, account := range []string{
		"evil.com/x?",
		"evil.com#",
		"acct.evil.com",
		"user@evil.com",
		"acct;BlobEndpoint=https://evil.com",
		"acct:443",
		"ab",
		"abcdefghijklmnopqrstuvwxy",
	} {
		_, err := drivers.Open(t.Context(), "azure", "azure", "default", map[string]any{"azure_storage_account": account}, storage.MustNew(t.TempDir(), nil), activity.NewNoopClient(), zap.NewNop())
		require.ErrorContains(t, err, "invalid azure_storage_account", account)
	}
}
