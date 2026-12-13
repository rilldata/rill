package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"cloud.google.com/go/storage"
	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime/pkg/httputil"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// maxAssetSizeForType gives the maximum allowed size of a user-uploaded asset for a given type.
var maxAssetSizeForType = map[string]int64{
	"deploy": 100 * (2 << 19), // 100 MB
	"image":  3 * (2 << 19),   // 3 MB
}

// supportedAssetTypes gives the allowed file extensions and MIME types for user-uploaded assets.
// NOTE: This is not relevant at present, but more specific extensions must come before less specific ones (e.g. .tar.gz must come before .gz).
var supportedAssetTypes = []struct {
	Extension   string
	MIMEType    string
	AllowUpload bool
}{
	{
		Extension:   ".tar.gz",
		MIMEType:    "application/gzip",
		AllowUpload: true,
	},
	{
		Extension:   ".zip",
		MIMEType:    "application/zip",
		AllowUpload: true,
	},
	{
		Extension:   ".png",
		MIMEType:    "image/png",
		AllowUpload: true,
	},
	{
		Extension:   ".jpg",
		MIMEType:    "image/jpeg",
		AllowUpload: true,
	},
	{
		Extension:   ".jpeg",
		MIMEType:    "image/jpeg",
		AllowUpload: true,
	},
	{
		Extension:   ".svg",
		MIMEType:    "image/svg+xml",
		AllowUpload: false, // NOTE: SVGs can contain scripts, so we disallow uploading new ones for security reasons.
	},
	{
		Extension:   ".gif",
		MIMEType:    "image/gif",
		AllowUpload: true,
	},
	{
		Extension:   ".ico",
		MIMEType:    "image/x-icon",
		AllowUpload: true,
	},
}

func (s *Server) CreateAsset(ctx context.Context, req *adminv1.CreateAssetRequest) (*adminv1.CreateAssetResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.type", req.Type),
	)

	// Find the parent org
	org, err := s.admin.DB.FindOrganizationByName(ctx, req.Org)
	if err != nil {
		return nil, err
	}

	// Check permissions (create asset and create project should be the same permission)
	claims := auth.GetClaims(ctx)
	if !claims.OrganizationPermissions(ctx, org.ID).CreateProjects {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to create assets")
	}

	if req.Type == "deploy" {
		err = s.checkProjectCreationEnabled(ctx, req.Org, req.Name)
		if err != nil {
			return nil, err
		}
	}

	// Check max size for the asset type
	maxSize, ok := maxAssetSizeForType[req.Type]
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "invalid asset type %q", req.Type)
	}
	if req.EstimatedSizeBytes > maxSize {
		return nil, status.Errorf(codes.InvalidArgument, "estimated size %d exceeds maximum size %d for type %q", req.EstimatedSizeBytes, maxSize, req.Type)
	}

	// Ensure extension has a leading dot
	if req.Extension == "" {
		return nil, status.Errorf(codes.InvalidArgument, "missing extension")
	}
	if !strings.HasPrefix(req.Extension, ".") {
		req.Extension = "." + req.Extension
	}

	// Check that its an allowed asset type
	allowed := false
	for _, t := range supportedAssetTypes {
		if t.Extension == req.Extension {
			allowed = t.AllowUpload
			break
		}
	}
	if !allowed {
		return nil, status.Errorf(codes.InvalidArgument, "file extension %q is not allowed", req.Extension)
	}

	// Generate an ID and path for the asset
	assetID := uuid.New().String()
	objectPath := path.Join(req.Type, fmt.Sprintf("%s__%s__%s%s", org.Name, req.Name, assetID, req.Extension))
	objectURL := &url.URL{
		Scheme: "gs",
		Host:   s.admin.Assets.BucketName(),
		Path:   objectPath,
	}

	// Generate a signed URL for uploading the asset
	signingHeadersMap := newGCSUploadHeaders(maxSize)
	var signingHeaders []string
	for k, v := range signingHeadersMap {
		signingHeaders = append(signingHeaders, fmt.Sprintf("%s:%s", k, v))
	}
	opts := &storage.SignedURLOptions{
		Scheme:  storage.SigningSchemeV4,
		Method:  "PUT",
		Headers: signingHeaders,
		Expires: time.Now().Add(15 * time.Minute),
	}
	signedURL, err := s.admin.Assets.SignedURL(objectPath, opts)
	if err != nil {
		return nil, err
	}

	// Track the asset in the database.
	// If the upload fails or the asset is never linked to a use case, a background job will delete it after some time.
	asset, err := s.admin.DB.InsertAsset(ctx, assetID, org.ID, objectURL.String(), claims.OwnerID(), req.Public)
	if err != nil {
		return nil, err
	}

	return &adminv1.CreateAssetResponse{
		AssetId:        asset.ID,
		SignedUrl:      signedURL,
		SigningHeaders: signingHeadersMap,
	}, nil
}

// assetHandler serves a previously uploaded file asset.
// If the asset is marked as public, it sets caching headers that allows CDNs and browsers to cache the asset.
// If the asset is not marked as public, access depends on what the asset is used for:
// private branding assets of the organization (e.g. logos uploaded before assets could be marked public) are readable by anyone who can see the organization,
// while all other private assets (e.g. project archives) are only readable by users who can manage the organization's projects.
func (s *Server) assetHandler(w http.ResponseWriter, r *http.Request) error {
	// Params
	assetID := r.PathValue("asset_id")

	// Find the asset
	asset, err := s.admin.DB.FindAsset(r.Context(), assetID)
	if err != nil {
		return httputil.Error(http.StatusNotFound, err)
	}
	if asset.OrganizationID == nil {
		return httputil.Errorf(http.StatusNotFound, "the requested asset has been soft deleted")
	}

	// Check permissions
	if !asset.Public {
		org, err := s.admin.DB.FindOrganization(r.Context(), *asset.OrganizationID)
		if err != nil {
			return err
		}

		isBranding := false
		for _, id := range []*string{org.LogoAssetID, org.LogoDarkAssetID, org.FaviconAssetID, org.ThumbnailAssetID} {
			if id != nil && *id == asset.ID {
				isBranding = true
				break
			}
		}

		// Note: users are granted ReadOrg (but not ManageProjects) on organizations with public projects,
		// so ReadOrg alone must not be used to authorize access to non-branding assets.
		perms := auth.GetClaims(r.Context()).OrganizationPermissions(r.Context(), org.ID)
		if isBranding {
			if !perms.ReadOrg {
				ok, err := s.admin.DB.CheckOrganizationHasPublicProjects(r.Context(), org.ID)
				if err != nil {
					return err
				}
				if !ok {
					return httputil.Errorf(http.StatusForbidden, "does not have permission to access the asset")
				}
			}
		} else if !perms.ManageProjects {
			return httputil.Errorf(http.StatusForbidden, "does not have permission to access the asset")
		}
	}

	// Parse the asset's path, which has the form "gs://<bucket>/<path>"
	u, err := url.Parse(asset.Path)
	if err != nil {
		return err
	}

	// Set caching headers if the asset is public
	if asset.Public {
		w.Header().Set("Cache-Control", "public, max-age=31536000")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}

	// Set the content type header
	found := false
	for _, t := range supportedAssetTypes {
		if strings.HasSuffix(u.Path, t.Extension) { // Using HasSuffix to correctly check multi-part extensions like .tar.gz
			w.Header().Set("Content-Type", t.MIMEType)
			found = true
			break
		}
	}
	if !found { // Fallback content type
		w.Header().Set("Content-Type", "application/octet-stream")
	}

	// Set the content disposition header
	// Using "attachment" as a security measure to prevent browsers from rendering the asset, which is a security vulnerability for e.g. SVGs containing scripts.
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", path.Base(u.Path)))

	// Set the status code
	w.WriteHeader(http.StatusOK)

	// Download the asset and stream it to the client
	data, err := s.admin.Assets.Object(strings.TrimPrefix(u.Path, "/")).NewReader(r.Context())
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			return httputil.Error(http.StatusRequestTimeout, err)
		}
		return httputil.Error(http.StatusInternalServerError, err)
	}
	defer data.Close()

	// Copy the data reader to the response writer
	_, err = io.Copy(w, data)
	if err != nil {
		if errors.Is(err, r.Context().Err()) {
			return httputil.Error(http.StatusRequestTimeout, err)
		}
		return httputil.Error(http.StatusInternalServerError, err)
	}

	return nil
}

// generateSignedDownloadURL generates a signed URL for downloading the asset.
func (s *Server) generateSignedDownloadURL(asset *database.Asset) (string, error) {
	// asset.Path is of the form "gs://<bucket>/<path>"
	u, err := url.Parse(asset.Path)
	if err != nil {
		return "", err
	}

	opts := &storage.SignedURLOptions{
		Scheme:  storage.SigningSchemeV4,
		Method:  "GET",
		Expires: time.Now().Add(15 * time.Minute),
	}

	signedURL, err := s.admin.Assets.SignedURL(strings.TrimPrefix(u.Path, "/"), opts)
	if err != nil {
		return "", err
	}
	return signedURL, nil
}

// newGCSUploadHeaders returns a map of headers to be used when generating a signed URL for uploading an asset to GCS.
// They are used to enforce a maximum asset size for uploads.
func newGCSUploadHeaders(maxSize int64) map[string]string {
	return map[string]string{
		"Content-Type":                "application/octet-stream",
		"x-goog-content-length-range": fmt.Sprintf("1,%d", maxSize),
	}
}
