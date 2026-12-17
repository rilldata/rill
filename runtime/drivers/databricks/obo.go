package databricks

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	dbsql "github.com/databricks/databricks-sql-go"
	"github.com/go-jose/go-jose/v4"
	"github.com/golang-jwt/jwt/v4"
	"github.com/jmoiron/sqlx"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/safehttp"
)

const (
	authOBO = "obo"
	// oboAssertionTTL is the lifetime of the JWTs that assert a user's identity.
	// The Databricks token exchanged for one expires at the same time.
	oboAssertionTTL = time.Hour
	// oboTokenRefreshMargin is how long before expiry a user's token is replaced,
	// so that requests, including result fetches of long queries, never carry an expired token.
	oboTokenRefreshMargin = 5 * time.Minute
	oboExchangeTimeout    = 30 * time.Second
	// userDBIdleTTL is how long a user's connection pool stays open without queries.
	userDBIdleTTL = 30 * time.Minute
	// userDBMaxOpenConns caps the Databricks sessions per user.
	userDBMaxOpenConns = 8
)

var defaultOBOScopes = []string{"sql"}

var _ drivers.OBOStore = (*connection)(nil)

// UsesOBO implements drivers.OBOStore.
func (c *connection) UsesOBO() bool {
	return c.obo != nil
}

// getQueryDB returns the connection pool for the request's caller, used to query table data.
// Without 'auth: obo', it is the service credential's pool.
// Otherwise it is the signed-in user's own pool, and it never falls back to the service credential for a request with no user,
// except in Rill Developer, which has no users.
// Operations that return no table data (Ping, Exec, QuerySchema, the information schema) and model builds always use the service credential.
func (c *connection) getQueryDB(ctx context.Context) (*sqlx.DB, error) {
	if c.obo == nil {
		return c.getServiceDB(ctx)
	}
	caller := drivers.OBOCallerFromContext(ctx)
	switch {
	case caller != nil && caller.Email != "":
		return c.getUserDB(ctx, caller.Email)
	case caller != nil && caller.ServiceFallback:
		return c.getServiceDB(ctx)
	default:
		return nil, drivers.ErrOBOUserRequired
	}
}

// getUserDB returns the user's connection pool, opening it if needed, with a valid token for the user.
func (c *connection) getUserDB(ctx context.Context, email string) (*sqlx.DB, error) {
	c.userDBsMu.Lock()
	now := time.Now()
	var idle []*sqlx.DB
	for e, u := range c.userDBs {
		if e != email && now.Sub(time.Unix(0, u.lastUsed.Load())) > userDBIdleTTL {
			idle = append(idle, u.db)
			delete(c.userDBs, e)
		}
	}
	u, ok := c.userDBs[email]
	if !ok {
		var err error
		u, err = c.newUserDB(email)
		if err != nil {
			c.userDBsMu.Unlock()
			return nil, err
		}
		c.userDBs[email] = u
	}
	u.lastUsed.Store(now.UnixNano())
	c.userDBsMu.Unlock()

	// Closing waits for running queries, so it happens outside the lock.
	for _, db := range idle {
		_ = db.Close()
	}

	// Get the token up front, so that a user Databricks doesn't accept gets the exchange's error instead of an opaque driver error.
	if _, err := u.accessToken(ctx); err != nil {
		return nil, err
	}
	return u.db, nil
}

func (c *connection) newUserDB(email string) (*userDB, error) {
	u := &userDB{email: email, obo: c.obo}
	connector, err := dbsql.NewConnector(
		dbsql.WithServerHostname(c.config.Host),
		dbsql.WithPort(443),
		dbsql.WithHTTPPath(c.config.HTTPPath),
		dbsql.WithInitialNamespace(c.config.Catalog, c.config.Schema),
		dbsql.WithSessionParams(map[string]string{"timezone": "UTC"}),
		// The authenticator runs on every HTTP request, so the pool keeps working as the user's token is replaced.
		dbsql.WithAuthenticator(u),
	)
	if err != nil {
		return nil, err
	}
	u.db = sqlx.NewDb(sql.OpenDB(connector), "databricks")
	u.db.SetMaxOpenConns(userDBMaxOpenConns)
	u.db.SetConnMaxIdleTime(userDBIdleTTL)
	return u, nil
}

// userDB is a connection pool that authenticates as one user.
type userDB struct {
	db       *sqlx.DB
	email    string
	obo      *obo
	lastUsed atomic.Int64

	// mu serializes token exchanges, so concurrent requests wait for one exchange instead of each making their own.
	mu        sync.Mutex
	token     string
	expiresOn time.Time
}

// accessToken returns the user's Databricks token, exchanging a new one when the current one is about to expire.
func (u *userDB) accessToken(ctx context.Context) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.token != "" && time.Until(u.expiresOn) > oboTokenRefreshMargin {
		return u.token, nil
	}
	tok, expiresOn, err := u.obo.exchange(ctx, u.email)
	if err != nil {
		return "", err
	}
	u.token, u.expiresOn = tok, expiresOn
	return tok, nil
}

// Authenticate implements auth.Authenticator from databricks-sql-go.
func (u *userDB) Authenticate(r *http.Request) error {
	tok, err := u.accessToken(r.Context())
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+tok)
	return nil
}

// obo gets Databricks tokens for users through account-wide token federation:
// it signs a JWT that names the user, and Databricks exchanges it for a token of that user
// if a federation policy trusts the JWT's issuer, audience and signing key.
type obo struct {
	key      crypto.Signer
	method   jwt.SigningMethod
	keyID    string
	issuer   string
	audience string
	scope    string
	tokenURL string
	client   *http.Client
}

func newOBO(conf *configProperties) (*obo, error) {
	key, method, err := parseOBOPrivateKey(conf.OBOPrivateKey)
	if err != nil {
		return nil, err
	}

	// The key ID is the RFC 7638 thumbprint of the public key, so it needs no configuration, and the JWKS in the federation policy can list the next key during a rotation.
	thumb, err := (&jose.JSONWebKey{Key: key.Public()}).Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, fmt.Errorf("databricks: invalid 'obo_private_key': %w", err)
	}

	scopes := conf.OBOScopes
	if len(scopes) == 0 {
		scopes = defaultOBOScopes
	}

	return &obo{
		key:      key,
		method:   method,
		keyID:    base64.RawURLEncoding.EncodeToString(thumb),
		issuer:   conf.OBOIssuer,
		audience: conf.OBOAudience,
		scope:    strings.Join(scopes, " "),
		tokenURL: (&url.URL{Scheme: "https", Host: conf.Host, Path: "/oidc/v1/token"}).String(),
		client:   safehttp.NewHTTPClient(conf.AllowHostAccess, oboExchangeTimeout),
	}, nil
}

// exchange gets a Databricks token for the user with the given email.
func (o *obo) exchange(ctx context.Context, email string) (string, time.Time, error) {
	assertion, err := o.assertion(email, time.Now())
	if err != nil {
		return "", time.Time{}, err
	}

	form := url.Values{
		"grant_type":         {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":      {assertion},
		"subject_token_type": {"urn:ietf:params:oauth:token-type:jwt"},
		"scope":              {o.scope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	res, err := o.client.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("databricks: failed to get a token for the signed-in user: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("databricks: failed to get a token for the signed-in user: %w", err)
	}

	if res.StatusCode != http.StatusOK {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &e)
		msg := e.Description
		if msg == "" {
			msg = e.Error
		}
		if msg == "" {
			msg = http.StatusText(res.StatusCode)
		}
		// Databricks rejects users it can't map as well as misconfigured federation policies.
		return "", time.Time{}, fmt.Errorf("databricks: failed to get a token for the signed-in user (check that they are a Databricks user and that a federation policy trusts 'obo_issuer', 'obo_audience' and the public key of 'obo_private_key'): %s", msg)
	}

	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", time.Time{}, fmt.Errorf("databricks: invalid token exchange response: %w", err)
	}
	if tok.AccessToken == "" {
		return "", time.Time{}, errors.New("databricks: the token exchange returned no access token")
	}
	expiresIn := oboAssertionTTL
	if tok.ExpiresIn > 0 {
		expiresIn = time.Duration(tok.ExpiresIn) * time.Second
	}
	return tok.AccessToken, time.Now().Add(expiresIn), nil
}

// assertion returns a JWT that names the user by email, which a federation policy maps to the Databricks user with that username.
func (o *obo) assertion(email string, now time.Time) (string, error) {
	tok := jwt.NewWithClaims(o.method, jwt.MapClaims{
		"iss": o.issuer,
		"aud": o.audience,
		"sub": email,
		"iat": now.Unix(),
		"exp": now.Add(oboAssertionTTL).Unix(),
	})
	tok.Header["kid"] = o.keyID
	return tok.SignedString(o.key)
}

// parseOBOPrivateKey parses a PEM-encoded RSA or P-256 private key, the key types that Databricks federation accepts (RS256 and ES256).
func parseOBOPrivateKey(s string) (crypto.Signer, jwt.SigningMethod, error) {
	// Keys set through .env files often have their line breaks escaped.
	if !strings.Contains(s, "\n") {
		s = strings.ReplaceAll(s, `\n`, "\n")
	}

	rest := []byte(s)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, nil, errors.New("databricks: 'obo_private_key' is not a PEM-encoded private key")
		}

		var key any
		var err error
		switch block.Type {
		case "EC PARAMETERS":
			// Written by 'openssl ecparam -genkey' ahead of the key.
			continue
		case "RSA PRIVATE KEY":
			key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
		case "EC PRIVATE KEY":
			key, err = x509.ParseECPrivateKey(block.Bytes)
		default:
			key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("databricks: invalid 'obo_private_key': %w", err)
		}

		switch k := key.(type) {
		case *rsa.PrivateKey:
			if k.N.BitLen() < 2048 {
				return nil, nil, errors.New("databricks: 'obo_private_key' must be an RSA key of at least 2048 bits")
			}
			return k, jwt.SigningMethodRS256, nil
		case *ecdsa.PrivateKey:
			if k.Curve != elliptic.P256() {
				return nil, nil, errors.New("databricks: 'obo_private_key' must be an RSA key or an EC key on the P-256 curve")
			}
			return k, jwt.SigningMethodES256, nil
		default:
			return nil, nil, errors.New("databricks: 'obo_private_key' must be an RSA key or an EC key on the P-256 curve")
		}
	}
}
