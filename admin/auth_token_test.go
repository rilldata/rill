package admin

import (
	"strings"
	"testing"
	"time"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/server/auth"
	"github.com/stretchr/testify/require"
)

func TestMagicAuthTokenPasswordValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password string
		valid    bool
	}{
		{"empty", "", false},
		{"short", "1234567", false},
		{"minimum", "12345678", true},
		{"maximum ASCII", strings.Repeat("a", 72), true},
		{"too many bytes", strings.Repeat("a", 73), false},
		{"maximum accented", strings.Repeat("é", 36), true},
		{"accented byte overflow", strings.Repeat("é", 37), false},
		{"emoji character minimum", strings.Repeat("😀", 4), false},
		{"maximum emoji", strings.Repeat("😀", 18), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := HashMagicAuthTokenPassword(tc.password)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrMagicAuthTokenPasswordInvalid)
			}
		})
	}
}

func TestEmbedToken(t *testing.T) {
	issuer, err := auth.NewEphemeralIssuer("http://admin.example.com")
	require.NoError(t, err)
	s := &Service{issuer: issuer}

	resources := []database.ResourceName{{Type: runtime.ResourceKindExplore, Name: "e1"}}
	embedUser := &database.EmbedUser{ID: "ext_abc", CreatedOn: time.Now()}
	token, err := s.IssueEmbedToken("p1", embedUser, resources, time.Now().Add(time.Hour))
	require.NoError(t, err)

	res, err := s.ValidateEmbedToken(token)
	require.NoError(t, err)
	require.Equal(t, "p1", res.ProjectID)
	require.Equal(t, "ext_abc", res.EmbedUserID)
	require.Equal(t, "ext_abc", res.Subject)
	require.Equal(t, embedUser.CreatedOn.UnixMicro(), res.EmbedUserCreatedOn)
	require.Equal(t, resources, res.Resources)

	// Expired tokens are rejected
	token, err = s.IssueEmbedToken("p1", embedUser, nil, time.Now().Add(-time.Minute))
	require.NoError(t, err)
	_, err = s.ValidateEmbedToken(token)
	require.Error(t, err)

	// Runtime tokens signed by the same issuer are rejected
	token, err = issuer.NewToken(auth.TokenOptions{
		AudienceURL: "http://runtime.example.com",
		Subject:     "ext_abc",
		ExpiresOn:   time.Now().Add(time.Hour),
	})
	require.NoError(t, err)
	_, err = s.ValidateEmbedToken(token)
	require.Error(t, err)
}
