package gcputil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rilldata/rill/runtime/pkg/safehttp"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

var ErrNoCredentials = errors.New("empty credentials: set `google_application_credentials` env variable")

// cloudPlatformScope is requested when the caller passes no scopes.
const cloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

// hostedTokenClient makes the token requests of credentials used without host access.
// Credentials name their own token endpoints, so it refuses internal addresses.
var hostedTokenClient = safehttp.NewHTTPClient(false, 30*time.Second)

// Credentials returns credentials for a project connector.
// Its jsonData comes from project files, so unless allowHostAccess is set,
// it only accepts credential types that get their token using secrets they contain,
// and their token requests refuse internal addresses.
// Without jsonData, it uses the host's default credentials if allowHostAccess is set.
func Credentials(ctx context.Context, jsonData string, allowHostAccess bool, scopes ...string) (*google.Credentials, error) {
	if len(scopes) == 0 {
		scopes = []string{cloudPlatformScope}
	}
	if jsonData != "" {
		// google_application_credentials is set, use credentials from json string provided by user.
		return credentialsFromJSON(ctx, jsonData, allowHostAccess, scopes)
	}
	// google_application_credentials is not set
	if allowHostAccess {
		// use host credentials
		creds, err := google.FindDefaultCredentials(ctx, scopes...)
		if err != nil {
			if strings.Contains(err.Error(), "google: could not find default credentials") {
				return nil, fmt.Errorf("%w: %w", ErrNoCredentials, err)
			}
			return nil, err
		}
		return creds, nil
	}
	return nil, ErrNoCredentials
}

// OperatorCredentials returns credentials from JSON configured by the runtime's operator, such as the data bucket's credentials.
// Unlike project files, the operator's configuration is trusted,
// so it accepts every credential type, including workload identity federation, which reads a token file or calls the metadata server.
// It does not enable host access for project connectors, and never falls back to the host's default credentials.
func OperatorCredentials(ctx context.Context, jsonData string, scopes ...string) (*google.Credentials, error) {
	if jsonData == "" {
		return nil, ErrNoCredentials
	}
	if len(scopes) == 0 {
		scopes = []string{cloudPlatformScope}
	}
	return credentialsFromJSON(ctx, jsonData, true, scopes)
}

// credentialsFromJSON loads credentials JSON with the oauth2 API for its type.
// Unless trusted is set, it only accepts credential types that get their token using secrets they contain,
// and makes their token requests through a client that refuses internal addresses.
func credentialsFromJSON(ctx context.Context, jsonData string, trusted bool, scopes []string) (*google.Credentials, error) {
	// Parse the credential type first so we can use the type-specific, non-deprecated API.
	var f credentialsFile
	if err := json.Unmarshal([]byte(jsonData), &f); err != nil {
		return nil, fmt.Errorf("invalid credentials JSON: %w", err)
	}
	if !trusted {
		// Some credential types get a token by reading a local file, running a command or calling the metadata server,
		// and send it to an endpoint named in the credentials, which would leak the runtime host's secrets.
		if err := f.checkSelfContained(); err != nil {
			return nil, err
		}
		ctx = context.WithValue(ctx, oauth2.HTTPClient, hostedTokenClient)
	}
	return google.CredentialsFromJSONWithTypeAndParams(ctx, []byte(jsonData), google.CredentialsType(f.Type), google.CredentialsParams{Scopes: scopes})
}

func ProjectID(credentials *google.Credentials) (string, error) {
	projectID := credentials.ProjectID
	if projectID == "" {
		if len(credentials.JSON) == 0 {
			return "", fmt.Errorf("unable to get project ID")
		}
		f := &credentialsFile{}
		if err := json.Unmarshal(credentials.JSON, f); err != nil {
			return "", err
		}

		projectID = f.getProjectID()
	}
	return projectID, nil
}

// credentialsFile is the unmarshalled representation of a credentials file.
type credentialsFile struct {
	Type string `json:"type"`

	// Service Account fields
	ProjectID string `json:"project_id"`

	// External Account fields
	QuotaProjectID string `json:"quota_project_id"`

	// Service account impersonation
	SourceCredentials *credentialsFile `json:"source_credentials"`
}

// checkSelfContained returns an error unless the credentials get their token using only secrets they contain.
func (c *credentialsFile) checkSelfContained() error {
	switch c.Type {
	case "service_account", "authorized_user", "external_account_authorized_user":
		return nil
	case "impersonated_service_account":
		if c.SourceCredentials == nil {
			return errors.New("impersonated_service_account credentials must have 'source_credentials'")
		}
		return c.SourceCredentials.checkSelfContained()
	default:
		return fmt.Errorf("credentials of type %q are not allowed in hosted deployments; use a service account key instead", c.Type)
	}
}

func (c *credentialsFile) getProjectID() string {
	if c.Type == "impersonated_service_account" {
		return c.SourceCredentials.getProjectID()
	}
	if c.ProjectID != "" {
		return c.ProjectID
	}
	return c.QuotaProjectID
}
