package admin_test

import (
	"testing"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/testadmin"
	"github.com/stretchr/testify/require"
)

// TestValidateAuthTokenExpiry tests that cached token validations don't outlive the token.
func TestValidateAuthTokenExpiry(t *testing.T) {
	fix := testadmin.New(t)
	ctx := t.Context()
	user, _ := fix.NewUser(t)

	// expiringToken issues a token that expires shortly and caches its validation.
	expiringToken := func(t *testing.T) (string, time.Time) {
		ttl := 2 * time.Second
		tok, err := fix.Admin.IssueUserAuthToken(ctx, user.ID, database.AuthClientIDRillWeb, "Short session", nil, &ttl, false)
		require.NoError(t, err)
		_, err = fix.Admin.ValidateAuthToken(ctx, tok.Token().String())
		require.NoError(t, err)
		return tok.Token().String(), *tok.ExpiresOn()
	}

	t.Run("token that expired after it was cached is rejected", func(t *testing.T) {
		tok, expiresOn := expiringToken(t)
		time.Sleep(time.Until(expiresOn) + 10*time.Millisecond)
		_, err := fix.Admin.ValidateAuthToken(ctx, tok)
		require.ErrorContains(t, err, "expired")
	})

	t.Run("token extended after it was cached stays valid", func(t *testing.T) {
		// Browser session tokens are extended in the database while their validation may be cached (see ExtendBrowserSessionAuthToken).
		tok, expiresOn := expiringToken(t)
		validated, err := fix.Admin.ValidateAuthToken(ctx, tok)
		require.NoError(t, err)
		extendedOn := time.Now().Add(time.Hour)
		require.NoError(t, fix.Admin.DB.UpdateUserAuthTokenExpiresOn(ctx, validated.TokenModel().(*database.UserAuthToken).ID, extendedOn))

		time.Sleep(time.Until(expiresOn) + 10*time.Millisecond)
		validated, err = fix.Admin.ValidateAuthToken(ctx, tok)
		require.NoError(t, err)
		require.WithinDuration(t, extendedOn, *validated.ExpiresOn(), time.Second)
	})
}
