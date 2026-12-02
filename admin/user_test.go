package admin

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPhotoURLForUpdate(t *testing.T) {
	saved := "https://example.com/saved.png"
	claim := "https://example.com/claim.png"
	empty := ""

	// A provider that omits the claim (e.g. Dex) must not wipe the photo of a returning user.
	require.Equal(t, saved, photoURLForUpdate(saved, nil))
	require.Equal(t, claim, photoURLForUpdate(saved, &claim))
	require.Equal(t, empty, photoURLForUpdate(saved, &empty))
	require.Equal(t, empty, photoURLForUpdate("", nil))
}
