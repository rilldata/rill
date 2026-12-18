package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v4"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/authtoken"
	"golang.org/x/crypto/bcrypt"
)

// Cache settings for s.authCache.
const (
	_authCacheSize = 500              // Number of tokens to cache
	_authCacheTTL  = 10 * time.Second // How long to cache a token before revalidating
)

// UserNonceTokenTTL is the lifetime of a login nonce token issued by IssueUserNonceToken.
const UserNonceTokenTTL = 2 * time.Minute

// AuthToken is the interface package admin uses to provide a consolidated view of a token string and its DB model.
type AuthToken interface {
	Token() *authtoken.Token
	TokenModel() any
	OwnerID() string
	// ExpiresOn returns when the token expires, or nil if it doesn't expire.
	ExpiresOn() *time.Time
}

// userAuthToken implements AuthToken for tokens belonging to a user.
type userAuthToken struct {
	model *database.UserAuthToken
	token *authtoken.Token
}

func (t *userAuthToken) Token() *authtoken.Token {
	return t.token
}

func (t *userAuthToken) TokenModel() any {
	return t.model
}

func (t *userAuthToken) OwnerID() string {
	if t.model.RepresentingUserID != nil {
		return *t.model.RepresentingUserID
	}

	return t.model.UserID
}

func (t *userAuthToken) ExpiresOn() *time.Time {
	return t.model.ExpiresOn
}

// IssueUserAuthToken generates and persists a new auth token for a user.
func (s *Service) IssueUserAuthToken(ctx context.Context, userID, clientID, displayName string, representingUserID *string, ttl *time.Duration, refresh bool) (AuthToken, error) {
	tkn := authtoken.NewRandom(authtoken.TypeUser)

	var expiresOn *time.Time
	if ttl != nil {
		t := time.Now().Add(*ttl)
		expiresOn = &t
	}

	uat, err := s.DB.InsertUserAuthToken(ctx, &database.InsertUserAuthTokenOptions{
		ID:                 tkn.ID.String(),
		SecretHash:         tkn.SecretHash(),
		UserID:             userID,
		AuthClientID:       &clientID,
		DisplayName:        displayName,
		RepresentingUserID: representingUserID,
		Refresh:            refresh,
		Nonce:              false,
		ExpiresOn:          expiresOn,
	})
	if err != nil {
		return nil, err
	}

	return &userAuthToken{model: uat, token: tkn}, nil
}

// IssueUserNonceToken generates and persists a short-lived login nonce token for a user.
// It is handed to a custom domain at the end of a login, which exchanges it once for a browser session on that domain.
// It is marked as a nonce, so the exchange can reject every other kind of user token.
func (s *Service) IssueUserNonceToken(ctx context.Context, userID string) (AuthToken, error) {
	tkn := authtoken.NewRandom(authtoken.TypeUser)
	clientID := database.AuthClientIDRillWeb
	expiresOn := time.Now().Add(UserNonceTokenTTL)
	uat, err := s.DB.InsertUserAuthToken(ctx, &database.InsertUserAuthTokenOptions{
		ID:                 tkn.ID.String(),
		SecretHash:         tkn.SecretHash(),
		UserID:             userID,
		DisplayName:        "Nonce Token",
		AuthClientID:       &clientID,
		RepresentingUserID: nil,
		Refresh:            false,
		Nonce:              true,
		ExpiresOn:          &expiresOn,
	})
	if err != nil {
		return nil, err
	}

	return &userAuthToken{model: uat, token: tkn}, nil
}

// serviceAuthToken implements AuthToken for tokens belonging to a service.
type serviceAuthToken struct {
	model *database.ServiceAuthToken
	token *authtoken.Token
}

func (t *serviceAuthToken) Token() *authtoken.Token {
	return t.token
}

func (t *serviceAuthToken) TokenModel() any {
	return t.model
}

func (t *serviceAuthToken) OwnerID() string {
	return t.model.ServiceID
}

func (t *serviceAuthToken) ExpiresOn() *time.Time {
	return t.model.ExpiresOn
}

// IssueServiceAuthToken generates and persists a new auth token for a service.
func (s *Service) IssueServiceAuthToken(ctx context.Context, serviceID string, ttl *time.Duration) (AuthToken, error) {
	tkn := authtoken.NewRandom(authtoken.TypeService)

	var expiresOn *time.Time
	if ttl != nil {
		t := time.Now().Add(*ttl)
		expiresOn = &t
	}

	sat, err := s.DB.InsertServiceAuthToken(ctx, &database.InsertServiceAuthTokenOptions{
		ID:         tkn.ID.String(),
		SecretHash: tkn.SecretHash(),
		ServiceID:  serviceID,
		ExpiresOn:  expiresOn,
	})
	if err != nil {
		return nil, err
	}

	return &serviceAuthToken{model: sat, token: tkn}, nil
}

// deploymentAuthToken implements AuthToken for tokens belonging to a deployment.
type deploymentAuthToken struct {
	model *database.DeploymentAuthToken
	token *authtoken.Token
}

func (t *deploymentAuthToken) Token() *authtoken.Token {
	return t.token
}

func (t *deploymentAuthToken) TokenModel() any {
	return t.model
}

func (t *deploymentAuthToken) OwnerID() string {
	return t.model.DeploymentID
}

func (t *deploymentAuthToken) ExpiresOn() *time.Time {
	return t.model.ExpiresOn
}

// IssueDeploymentAuthToken generates and persists a new auth token for a deployment.
func (s *Service) IssueDeploymentAuthToken(ctx context.Context, deploymentID string, ttl *time.Duration) (AuthToken, error) {
	tkn := authtoken.NewRandom(authtoken.TypeDeployment)

	var expiresOn *time.Time
	if ttl != nil {
		t := time.Now().Add(*ttl)
		expiresOn = &t
	}

	dat, err := s.DB.InsertDeploymentAuthToken(ctx, &database.InsertDeploymentAuthTokenOptions{
		ID:           tkn.ID.String(),
		SecretHash:   tkn.SecretHash(),
		DeploymentID: deploymentID,
		ExpiresOn:    expiresOn,
	})
	if err != nil {
		return nil, err
	}

	return &deploymentAuthToken{model: dat, token: tkn}, nil
}

// magicAuthToken implements AuthToken for magic tokens belonging to a project.
// It also represents session tokens of password-protected magic tokens (see UnlockMagicAuthToken):
// in that case, token is the session token and model is the magic token it belongs to.
type magicAuthToken struct {
	model *database.MagicAuthToken
	token *authtoken.Token
}

func (t *magicAuthToken) Token() *authtoken.Token {
	return t.token
}

func (t *magicAuthToken) TokenModel() any {
	return t.model
}

func (t *magicAuthToken) OwnerID() string {
	return t.model.ID
}

func (t *magicAuthToken) ExpiresOn() *time.Time {
	return t.model.ExpiresOn
}

// IssueMagicAuthTokenOptions provides options for IssueMagicAuthToken.
type IssueMagicAuthTokenOptions struct {
	ProjectID              string
	TTL                    *time.Duration
	CreatedByUserID        *string
	Attributes             map[string]any
	MetricsViewFilterJSONs map[string]string
	Fields                 []string
	State                  string
	DisplayName            string
	// Password optionally requires recipients to enter a password before the token grants access.
	// A password-protected token must be unlocked with UnlockMagicAuthToken before it can be used.
	Password  string
	Internal  bool
	Resources []database.ResourceName
}

// IssueMagicAuthToken generates and persists a new magic auth token for a project.
func (s *Service) IssueMagicAuthToken(ctx context.Context, opts *IssueMagicAuthTokenOptions) (AuthToken, error) {
	for mv := range opts.MetricsViewFilterJSONs {
		if mv == "" {
			return nil, fmt.Errorf("metrics view name cannot be empty in MetricsViewFilterJSONs")
		}
	}

	tkn := authtoken.NewRandom(authtoken.TypeMagic)

	var expiresOn *time.Time
	if opts.TTL != nil {
		t := time.Now().Add(*opts.TTL)
		expiresOn = &t
	}

	var passwordHash []byte
	if opts.Password != "" {
		var err error
		passwordHash, err = HashMagicAuthTokenPassword(opts.Password)
		if err != nil {
			return nil, err
		}
	}

	dat, err := s.DB.InsertMagicAuthToken(ctx, &database.InsertMagicAuthTokenOptions{
		ID:                     tkn.ID.String(),
		SecretHash:             tkn.SecretHash(),
		Secret:                 tkn.Secret[:],
		PasswordHash:           passwordHash,
		ProjectID:              opts.ProjectID,
		ExpiresOn:              expiresOn,
		CreatedByUserID:        opts.CreatedByUserID,
		Attributes:             opts.Attributes,
		MetricsViewFilterJSONs: opts.MetricsViewFilterJSONs,
		Fields:                 opts.Fields,
		State:                  opts.State,
		DisplayName:            opts.DisplayName,
		Internal:               opts.Internal,
		Resources:              opts.Resources,
	})
	if err != nil {
		return nil, err
	}

	return &magicAuthToken{model: dat, token: tkn}, nil
}

// Length constraints for passwords on magic auth tokens. The upper bound is bcrypt's input limit in bytes.
const (
	MagicAuthTokenPasswordMinLength = 8
	MagicAuthTokenPasswordMaxLength = 72
)

// ErrMagicAuthTokenPasswordInvalid is returned for a password that doesn't meet the length constraints.
var ErrMagicAuthTokenPasswordInvalid = fmt.Errorf("password must contain at least %d characters and at most %d UTF-8 bytes", MagicAuthTokenPasswordMinLength, MagicAuthTokenPasswordMaxLength)

// HashMagicAuthTokenPassword validates and hashes a password for storage in a magic auth token.
// It returns ErrMagicAuthTokenPasswordInvalid if the password is shorter than the character minimum or longer than bcrypt's byte limit.
func HashMagicAuthTokenPassword(password string) ([]byte, error) {
	if utf8.RuneCountInString(password) < MagicAuthTokenPasswordMinLength || len(password) > MagicAuthTokenPasswordMaxLength {
		return nil, ErrMagicAuthTokenPasswordInvalid
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
}

// Errors returned by UnlockMagicAuthToken.
var (
	ErrMagicAuthTokenNotPasswordProtected = errors.New("magic auth token is not password protected")
	ErrMagicAuthTokenPasswordIncorrect    = errors.New("incorrect magic auth token password")
)

// UnlockMagicAuthToken verifies the password of a password-protected magic auth token and issues a session token for it.
// The session grants the same access as the magic auth token (see magicAuthToken);
// it expires after ttl, or when the magic auth token expires, whichever comes first.
//
// The password is checked against the hash currently in the database, never against a token model from the auth cache.
// The check itself runs without a lock, since bcrypt is slow by design;
// the session is then inserted in a transaction that locks the magic auth token's row and confirms the hash is still the one that was checked.
// A concurrent password change, which also deletes the token's sessions, therefore either commits before the lock is taken,
// so that the unlock fails, or waits until the session has been inserted, so that it deletes the session too.
// Either way, a session can't be obtained with an old password and outlive it.
func (s *Service) UnlockMagicAuthToken(ctx context.Context, id, password string, ttl time.Duration) (*database.MagicAuthTokenSession, *authtoken.Token, error) {
	mat, err := s.DB.FindMagicAuthToken(ctx, id, false)
	if err != nil {
		return nil, nil, err
	}
	if len(mat.PasswordHash) == 0 {
		return nil, nil, ErrMagicAuthTokenNotPasswordProtected
	}
	if bcrypt.CompareHashAndPassword(mat.PasswordHash, []byte(password)) != nil {
		return nil, nil, ErrMagicAuthTokenPasswordIncorrect
	}

	ctx, tx, err := s.DB.NewTx(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// The password was changed or removed after it was checked.
	locked, err := s.DB.FindMagicAuthTokenForUpdate(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if len(locked.PasswordHash) == 0 {
		return nil, nil, ErrMagicAuthTokenNotPasswordProtected
	}
	if !bytes.Equal(locked.PasswordHash, mat.PasswordHash) {
		return nil, nil, ErrMagicAuthTokenPasswordIncorrect
	}

	tkn := authtoken.NewRandom(authtoken.TypeMagicSession)

	expiresOn := time.Now().Add(ttl)
	if locked.ExpiresOn != nil && locked.ExpiresOn.Before(expiresOn) {
		expiresOn = *locked.ExpiresOn
	}

	sess, err := s.DB.InsertMagicAuthTokenSession(ctx, &database.InsertMagicAuthTokenSessionOptions{
		ID:               tkn.ID.String(),
		SecretHash:       tkn.SecretHash(),
		MagicAuthTokenID: locked.ID,
		ExpiresOn:        expiresOn,
	})
	if err != nil {
		return nil, nil, err
	}

	err = tx.Commit()
	if err != nil {
		return nil, nil, err
	}

	return sess, tkn, nil
}

// embedTokenAudience is the audience of embed tokens.
// It is not a URL, so embed tokens can't be confused with runtime JWTs, which use the runtime's URL as the audience.
const embedTokenAudience = "rill:admin:embed" // nolint:gosec // It's not a credential

// EmbedToken contains the claims of a JWT that identifies an embed user.
// It is issued along with an embed's runtime JWT, and lets the embed user manage their own reports in the project.
// Since it is signed and short-lived, it is not stored in the database.
// It doesn't carry the embed user's email or attributes; resources owned by the embed user read them from the database.EmbedUser instead.
type EmbedToken struct {
	jwt.RegisteredClaims
	ProjectID   string `json:"project_id"`
	EmbedUserID string `json:"embed_user_id"` // ID of the database.EmbedUser; also the token's subject
	// CreatedOn of the database.EmbedUser in Unix microseconds.
	// The embed user's ID is derived from the external user ID, so this ties the token to one creation of the user,
	// and stops it from working for the same user after they are deleted and created again.
	EmbedUserCreatedOn int64                   `json:"embed_user_created_on,omitempty"`
	Resources          []database.ResourceName `json:"resources,omitempty"` // If non-empty, limits reports and alerts created with the token to these resources
}

// IssueEmbedToken issues an embed token for an embed user in a project that expires at expiresOn.
// It is issued along with an embed's runtime JWT, so callers should pass the runtime JWT's expiry.
// If resources is non-empty, reports created with the token are limited to those resources.
func (s *Service) IssueEmbedToken(projectID string, embedUser *database.EmbedUser, resources []database.ResourceName, expiresOn time.Time) (string, error) {
	now := time.Now()
	return s.issuer.SignClaims(&EmbedToken{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   embedUser.ID,
			Audience:  jwt.ClaimStrings{embedTokenAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresOn),
		},
		ProjectID:          projectID,
		EmbedUserID:        embedUser.ID,
		EmbedUserCreatedOn: embedUser.CreatedOn.UnixMicro(),
		Resources:          resources,
	})
}

// ValidateEmbedToken parses and validates an embed token issued by IssueEmbedToken.
func (s *Service) ValidateEmbedToken(token string) (*EmbedToken, error) {
	res := &EmbedToken{}
	if err := s.issuer.ParseClaims(token, res); err != nil {
		return nil, fmt.Errorf("invalid embed token: %w", err)
	}
	if !res.VerifyAudience(embedTokenAudience, true) {
		return nil, fmt.Errorf("invalid embed token audience %q", res.Audience)
	}
	if res.ExpiresAt == nil || res.ProjectID == "" || res.EmbedUserID == "" {
		return nil, errors.New("invalid embed token: missing expiry, project or embed user")
	}
	return res, nil
}

// ExtendBrowserSessionAuthToken extends a Rill web browser session token when its
// remaining lifetime is at or below refreshThreshold.
func (s *Service) ExtendBrowserSessionAuthToken(ctx context.Context, authTok AuthToken, fullTTL, refreshThreshold time.Duration) error {
	uat, ok := authTok.TokenModel().(*database.UserAuthToken)
	if !ok {
		return nil
	}
	if uat.AuthClientID == nil || *uat.AuthClientID != database.AuthClientIDRillWeb {
		return nil
	}
	if uat.RepresentingUserID != nil || uat.Refresh {
		return nil
	}
	if uat.ExpiresOn != nil && time.Until(*uat.ExpiresOn) > refreshThreshold {
		return nil
	}
	newExpiresOn := time.Now().Add(fullTTL)
	return s.DB.UpdateUserAuthTokenExpiresOn(ctx, uat.ID, newExpiresOn)
}

// RevokeAuthToken removes an auth token from persistent storage.
// It returns an error that wraps database.ErrNotFound if the token was already removed,
// which callers that consume single-use tokens rely on to reject a second use.
func (s *Service) RevokeAuthToken(ctx context.Context, token string) error {
	parsed, err := authtoken.FromString(token)
	if err != nil {
		return err
	}

	// Stop this process from accepting the token from its validation cache.
	s.authCache.Remove(authCacheKey(token))
	switch parsed.Type {
	case authtoken.TypeUser:
		return s.DB.DeleteUserAuthToken(ctx, parsed.ID.String())
	case authtoken.TypeService:
		return s.DB.DeleteServiceAuthToken(ctx, parsed.ID.String())
	case authtoken.TypeDeployment:
		return fmt.Errorf("deployment auth tokens cannot be revoked")
	case authtoken.TypeMagic:
		return s.DB.DeleteMagicAuthToken(ctx, parsed.ID.String())
	case authtoken.TypeMagicSession:
		return s.DB.DeleteMagicAuthTokenSession(ctx, parsed.ID.String())
	default:
		return fmt.Errorf("unknown auth token type %q", parsed.Type)
	}
}

// PurgeAuthTokenCache purges the short-term in-memory auth token cache.
func (s *Service) PurgeAuthTokenCache() {
	s.authCache.Purge()
}

// ValidateAuthToken validates an auth token against persistent storage.
// It includes a short-term in-memory cache to prevent
// repeated database lookups, so it may accept a token for a few seconds after it was revoked or expired.
// Use ValidateAuthTokenUncached for single-use tokens.
func (s *Service) ValidateAuthToken(ctx context.Context, token string) (AuthToken, error) {
	// Wrapper type for cache entries
	type authCacheEntry struct {
		token AuthToken
		err   error
		time  time.Time
	}

	cacheKey := authCacheKey(token)

	// Try cache
	val, ok := s.authCache.Get(cacheKey)
	if ok {
		entry, ok := val.(authCacheEntry)
		if ok && time.Since(entry.time) < _authCacheTTL {
			// A token that has expired since it was cached is revalidated,
			// which rejects it unless its expiry has been extended (see ExtendBrowserSessionAuthToken).
			expired := entry.token != nil && entry.token.ExpiresOn() != nil && entry.token.ExpiresOn().Before(time.Now())
			if !expired {
				return entry.token, entry.err
			}
		}
		// Even if its expired, we don't remove it from the cache as it'll be replaced below.
	}

	// Not cached or expired, validate
	authTok, err := s.ValidateAuthTokenUncached(ctx, token)
	if err != nil && errors.Is(err, ctx.Err()) { // Only exit early for context errors
		return nil, err
	}

	// Cache the validation result (both token and error)
	s.authCache.Add(cacheKey, authCacheEntry{
		token: authTok,
		err:   err,
		time:  time.Now(),
	})

	return authTok, err
}

// ValidateAuthTokenUncached validates an auth token against persistent storage without using the validation cache.
// Single-use exchanges, such as refresh and nonce tokens, must use it together with RevokeAuthToken,
// since the cache may still hold a token that was exchanged moments ago.
func (s *Service) ValidateAuthTokenUncached(ctx context.Context, token string) (AuthToken, error) {
	parsed, err := authtoken.FromString(token)
	if err != nil {
		return nil, err
	}

	switch parsed.Type {
	case authtoken.TypeUser:
		uat, err := s.DB.FindUserAuthToken(ctx, parsed.ID.String())
		if err != nil {
			return nil, err
		}

		if uat.ExpiresOn != nil && uat.ExpiresOn.Before(time.Now()) {
			return nil, fmt.Errorf("auth token is expired")
		}

		if !bytes.Equal(uat.SecretHash, parsed.SecretHash()) {
			return nil, fmt.Errorf("invalid auth token")
		}

		s.Used.UserToken(uat.ID)
		s.Used.User(uat.UserID)
		if uat.AuthClientID != nil {
			s.Used.Client(*uat.AuthClientID)
		}

		return &userAuthToken{model: uat, token: parsed}, nil
	case authtoken.TypeService:
		sat, err := s.DB.FindServiceAuthToken(ctx, parsed.ID.String())
		if err != nil {
			return nil, err
		}

		if sat.ExpiresOn != nil && sat.ExpiresOn.Before(time.Now()) {
			return nil, fmt.Errorf("auth token is expired")
		}

		if !bytes.Equal(sat.SecretHash, parsed.SecretHash()) {
			return nil, fmt.Errorf("invalid auth token")
		}

		s.Used.ServiceToken(sat.ID)
		s.Used.Service(sat.ServiceID)

		return &serviceAuthToken{model: sat, token: parsed}, nil
	case authtoken.TypeDeployment:
		dat, err := s.DB.FindDeploymentAuthToken(ctx, parsed.ID.String())
		if err != nil {
			return nil, err
		}

		if dat.ExpiresOn != nil && dat.ExpiresOn.Before(time.Now()) {
			return nil, fmt.Errorf("auth token is expired")
		}

		if !bytes.Equal(dat.SecretHash, parsed.SecretHash()) {
			return nil, fmt.Errorf("invalid auth token")
		}

		s.Used.DeploymentToken(dat.ID)

		return &deploymentAuthToken{model: dat, token: parsed}, nil
	case authtoken.TypeMagic:
		mat, err := s.DB.FindMagicAuthToken(ctx, parsed.ID.String(), false)
		if err != nil {
			return nil, err
		}

		if mat.ExpiresOn != nil && mat.ExpiresOn.Before(time.Now()) {
			return nil, fmt.Errorf("auth token is expired")
		}

		if !bytes.Equal(mat.SecretHash, parsed.SecretHash()) {
			return nil, fmt.Errorf("invalid auth token")
		}

		s.Used.MagicAuthToken(mat.ID)

		return &magicAuthToken{model: mat, token: parsed}, nil
	case authtoken.TypeMagicSession:
		sess, err := s.DB.FindMagicAuthTokenSession(ctx, parsed.ID.String())
		if err != nil {
			return nil, err
		}

		if sess.ExpiresOn.Before(time.Now()) {
			return nil, fmt.Errorf("auth token is expired")
		}

		if !bytes.Equal(sess.SecretHash, parsed.SecretHash()) {
			return nil, fmt.Errorf("invalid auth token")
		}

		// The session acts as the magic token it belongs to.
		mat, err := s.DB.FindMagicAuthToken(ctx, sess.MagicAuthTokenID, false)
		if err != nil {
			return nil, err
		}

		if mat.ExpiresOn != nil && mat.ExpiresOn.Before(time.Now()) {
			return nil, fmt.Errorf("auth token is expired")
		}

		s.Used.MagicAuthToken(mat.ID)

		// Credentials derived from the session must not outlive it.
		if mat.ExpiresOn == nil || sess.ExpiresOn.Before(*mat.ExpiresOn) {
			cp := *mat
			cp.ExpiresOn = &sess.ExpiresOn
			mat = &cp
		}

		return &magicAuthToken{model: mat, token: parsed}, nil
	default:
		return nil, fmt.Errorf("unknown auth token type %q", parsed.Type)
	}
}

// authCacheKey returns the key for a token in s.authCache.
// It uses a secure hash of the token string to avoid storing raw tokens in memory.
func authCacheKey(token string) string {
	tokenHash := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", tokenHash[:])
}
