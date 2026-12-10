package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/runtime/pkg/httputil"
)

// ValidateRedirectURL returns an error unless redirect is safe to send a browser to at the end of a flow:
// a value that URLs.IsSafeRedirectURL accepts, or an absolute http(s) URL on an organization's custom domain.
func (s *Service) ValidateRedirectURL(ctx context.Context, redirect string) error {
	if s.URLs.IsSafeRedirectURL(redirect) {
		return nil
	}

	parsed, ok := httputil.ParseRedirect(redirect)
	if !ok || parsed.Host == "" {
		return fmt.Errorf("redirect to %q is not allowed", redirect)
	}

	_, err := s.DB.FindOrganizationByCustomDomain(ctx, parsed.Host)
	if errors.Is(err, database.ErrNotFound) {
		return fmt.Errorf("redirect to %q is not allowed", redirect)
	}
	return err
}
