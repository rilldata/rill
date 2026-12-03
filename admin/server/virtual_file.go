package server

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/urlutil"
	"github.com/rilldata/rill/admin/server/auth"
	adminv1 "github.com/rilldata/rill/proto/gen/rill/admin/v1"
	"github.com/rilldata/rill/runtime"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/observability"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gopkg.in/yaml.v3"
)

func (s *Server) ListPersonalFiles(ctx context.Context, req *adminv1.ListPersonalFilesRequest) (*adminv1.ListPersonalFilesResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project")
	}

	owner, err := personalFileOwnerFromClaims(claims)
	if err != nil {
		return nil, err
	}

	var virtualFileNames []string
	virtualFiles, err := s.findPersonalFiles(ctx, proj.ID, owner)
	if err != nil {
		return nil, fmt.Errorf("failed to list personal files: %w", err)
	}
	for _, file := range virtualFiles {
		// Assumes the name is the stem of the path, we block updating name from yaml
		virtualFileNames = append(virtualFileNames, fileutil.Stem(file.Path))
	}

	return &adminv1.ListPersonalFilesResponse{
		Files: virtualFileNames,
	}, nil
}

func (s *Server) CreatePersonalFile(ctx context.Context, req *adminv1.CreatePersonalFileRequest) (*adminv1.CreatePersonalFileResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.kind", req.Kind),
	)

	// Only support creating canvas resource for now. Should be a very narrow allow list for security.
	if req.Kind != runtime.ResourceKindCanvas {
		return nil, status.Errorf(codes.InvalidArgument, "unsupported personal file kind %q", req.Kind)
	}

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project")
	}

	owner, err := personalFileOwnerFromClaims(claims)
	if err != nil {
		return nil, err
	}

	// Embed users are untrusted outside users, so we cap how many personal files they can create.
	if owner.isEmbed() {
		existing, err := s.findPersonalFiles(ctx, proj.ID, owner)
		if err != nil {
			return nil, fmt.Errorf("failed to list personal files: %w", err)
		}
		if len(existing) >= maxPersonalFilesPerEmbedUser {
			return nil, status.Errorf(codes.ResourceExhausted, "cannot create more than %d personal files", maxPersonalFilesPerEmbedUser)
		}
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	name, err := s.generateVirtualFileName(ctx, req.DisplayName, func(ctx context.Context, name string) error {
		_, err := s.admin.LookupCanvas(ctx, depl, name)
		return err
	})
	if err != nil {
		return nil, err
	}

	virtualPath := virtualFilePathForPersonalFile(name)

	yaml, err := yamlForPersonalFile(req.DisplayName, owner, req.Kind, req.Yaml)
	if err != nil {
		return nil, err
	}

	err = s.admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:    proj.ID,
		Environment:  "prod",
		Path:         virtualPath,
		OwnerID:      owner.userIDPtr(),
		EmbedOwnerID: owner.embedUserIDPtr(),
		Data:         yaml,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create personal file: %w", err)
	}

	err = s.admin.TriggerParserAndAwaitResource(ctx, depl, name, req.Kind)
	if err != nil {
		return nil, fmt.Errorf("failed to trigger parser: %w", err)
	}

	return &adminv1.CreatePersonalFileResponse{
		Name: name,
	}, nil
}

func (s *Server) GetPersonalFile(ctx context.Context, req *adminv1.GetPersonalFileRequest) (*adminv1.GetPersonalFileResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project")
	}

	owner, err := personalFileOwnerFromClaims(claims)
	if err != nil {
		return nil, err
	}

	virtualPath := virtualFilePathForPersonalFile(req.Name)

	vf, err := s.admin.DB.FindVirtualFile(ctx, proj.ID, "prod", virtualPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get personal file: %w", err)
	}

	if !owner.matches(vf.OwnerID, vf.EmbedOwnerID) {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read file")
	}

	return &adminv1.GetPersonalFileResponse{
		Path: path.Join("__virtual__", virtualPath),
		Yaml: string(vf.Data),
	}, nil
}

func (s *Server) EditPersonalFile(ctx context.Context, req *adminv1.EditPersonalFileRequest) (*adminv1.EditPersonalFileResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
		attribute.String("args.kind", req.Kind),
	)

	// Only support creating canvas resource for now. Should be a very narrow allow list for security.
	if req.Kind != runtime.ResourceKindCanvas {
		return nil, status.Errorf(codes.InvalidArgument, "unsupported personal file kind %q", req.Kind)
	}

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project")
	}

	owner, err := personalFileOwnerFromClaims(claims)
	if err != nil {
		return nil, err
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	virtualPath := virtualFilePathForPersonalFile(req.Name)

	vf, err := s.admin.DB.FindVirtualFile(ctx, proj.ID, "prod", virtualPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get personal file: %w", err)
	}

	if !owner.matches(vf.OwnerID, vf.EmbedOwnerID) {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to update file")
	}

	// TODO: display name can be changed from yaml, so we dont need it here
	yaml, err := yamlForPersonalFile("", owner, req.Kind, req.Yaml)
	if err != nil {
		return nil, err
	}

	err = s.admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:    proj.ID,
		Environment:  "prod",
		Path:         virtualPath,
		OwnerID:      owner.userIDPtr(),
		EmbedOwnerID: owner.embedUserIDPtr(),
		Data:         yaml,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create personal file: %w", err)
	}

	err = s.admin.TriggerParserAndAwaitResource(ctx, depl, req.Name, req.Kind)
	if err != nil {
		return nil, fmt.Errorf("failed to trigger parser: %w", err)
	}

	return &adminv1.EditPersonalFileResponse{}, nil
}

func (s *Server) DeletePersonalFile(ctx context.Context, req *adminv1.DeletePersonalFileRequest) (*adminv1.DeletePersonalFileResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.organization", req.Org),
		attribute.String("args.project", req.Project),
		attribute.String("args.name", req.Name),
	)

	proj, err := s.admin.DB.FindProjectByName(ctx, req.Org, req.Project)
	if err != nil {
		return nil, err
	}

	claims := auth.GetClaims(ctx)
	permissions := claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID)
	if !permissions.ReadProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project")
	}

	owner, err := personalFileOwnerFromClaims(claims)
	if err != nil {
		return nil, err
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}

	virtualPath := virtualFilePathForPersonalFile(req.Name)

	vf, err := s.admin.DB.FindVirtualFile(ctx, proj.ID, "prod", virtualPath)
	if err != nil {
		return nil, fmt.Errorf("failed to get personal file: %w", err)
	}

	if !owner.matches(vf.OwnerID, vf.EmbedOwnerID) {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to delete file")
	}

	err = s.admin.DB.UpdateVirtualFileDeleted(ctx, proj.ID, "prod", virtualPath)
	if err != nil {
		return nil, fmt.Errorf("failed to delete virtual file: %w", err)
	}

	// TODO: do we need to wait for reconcile to finish?
	err = s.admin.TriggerParser(ctx, depl)
	if err != nil {
		return nil, fmt.Errorf("failed to reconcile personal virtual file: %w", err)
	}

	return &adminv1.DeletePersonalFileResponse{}, nil
}

// findPersonalFiles returns the non-deleted personal files owned by the owner in the project's prod environment.
func (s *Server) findPersonalFiles(ctx context.Context, projectID string, owner *owner) ([]*database.VirtualFile, error) {
	if owner.isEmbed() {
		return s.admin.DB.FindVirtualFilesByEmbedOwner(ctx, projectID, "prod", owner.embedUserID)
	}
	return s.admin.DB.FindVirtualFilesByOwner(ctx, projectID, "prod", owner.userID)
}

// maxPersonalFilesPerEmbedUser caps the number of live personal files an embed user can have in a project.
const maxPersonalFilesPerEmbedUser = 50

// personalFileOwnerFromClaims resolves the personal file owner for the caller.
// Only Rill users and embed users can own personal files.
func personalFileOwnerFromClaims(claims auth.Claims) (*owner, error) {
	o, err := ownerFromClaims(claims)
	if err != nil {
		return nil, status.Error(codes.PermissionDenied, "only users can manage personal files")
	}
	if o.isEmbed() {
		// Embeds with fixed resources issue runtime JWTs that only grant access to those resources,
		// so a personal canvas created from them could never be opened.
		tkn, ok := claims.AuthTokenModel().(*admin.EmbedToken)
		if !ok {
			return nil, status.Error(codes.Internal, "unexpected embed token model")
		}
		if len(tkn.Resources) > 0 {
			return nil, status.Error(codes.FailedPrecondition, "personal files are not available for embeds limited to specific resources")
		}
	}
	return o, nil
}

func (s *Server) SavePersonalFileForUser(ctx context.Context, req *adminv1.SavePersonalFileForUserRequest) (*adminv1.SavePersonalFileForUserResponse, error) {
	observability.AddRequestAttributes(ctx,
		attribute.String("args.project_id", req.ProjectId),
		attribute.String("args.user_id", req.UserId),
		attribute.String("args.kind", req.Kind),
		attribute.String("args.name", req.Name),
	)

	// Only support canvas resources for now. Should be a very narrow allow list for security.
	if req.Kind != runtime.ResourceKindCanvas {
		return nil, status.Errorf(codes.InvalidArgument, "unsupported personal file kind %q", req.Kind)
	}
	if req.Yaml == "" {
		return nil, status.Error(codes.InvalidArgument, "yaml is required")
	}
	if req.Name == "" && req.DisplayName == "" {
		return nil, status.Error(codes.InvalidArgument, "display_name is required when creating a personal file")
	}
	// The name comes from an AI tool call, so only accept the alphabet generateVirtualFileName produces.
	if req.Name != "" && !personalFileNameRegexp.MatchString(req.Name) {
		return nil, status.Errorf(codes.InvalidArgument, "invalid personal file name %q", req.Name)
	}
	if req.Name != "" && req.Revision == "" {
		return nil, status.Error(codes.InvalidArgument, "revision is required when editing a personal file")
	}

	proj, err := s.admin.DB.FindProject(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}

	// Only the project's primary deployment may act on behalf of a user.
	// It is trusted to pass the user of its session, as for GetReportMeta and GetAlertMeta.
	// Other deployments are rejected because personal files live in the prod environment, which only the primary deployment reads.
	claims := auth.GetClaims(ctx)
	if claims.OwnerType() != auth.OwnerTypeDeployment {
		return nil, status.Error(codes.PermissionDenied, "only a deployment can save personal files for a user")
	}
	if !claims.ProjectPermissions(ctx, proj.OrganizationID, proj.ID).ReadProject {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to read project")
	}
	if proj.PrimaryDeploymentID == nil || *proj.PrimaryDeploymentID != claims.OwnerID() {
		return nil, status.Error(codes.PermissionDenied, "only the project's primary deployment can save personal files for a user")
	}

	// The owner must be a user (not a service, magic token or external embed user) with access to the project.
	if _, err := uuid.Parse(req.UserId); err != nil {
		return nil, status.Error(codes.PermissionDenied, "personal files can only be owned by a user")
	}
	user, err := s.admin.DB.FindUser(ctx, req.UserId)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, status.Error(codes.PermissionDenied, "personal files can only be owned by a user")
		}
		return nil, err
	}
	orgPerms, err := s.admin.OrganizationPermissionsForUser(ctx, proj.OrganizationID, user.ID)
	if err != nil {
		return nil, err
	}
	projPerms, err := s.admin.ProjectPermissionsForUser(ctx, proj.ID, user.ID, orgPerms)
	if err != nil {
		return nil, err
	}
	if !projPerms.ReadProject {
		return nil, status.Error(codes.PermissionDenied, "user does not have permission to read project")
	}

	depl, err := s.admin.DB.FindDeployment(ctx, *proj.PrimaryDeploymentID)
	if err != nil {
		return nil, err
	}
	org, err := s.admin.DB.FindOrganization(ctx, proj.OrganizationID)
	if err != nil {
		return nil, err
	}

	// Nothing that can fail runs after the file is stored, so the caller always learns the name and revision of what it stored.
	// In particular, the parser is not triggered: the caller is the deployment's runtime, which reconciles its project parser right after,
	// and that pulls the file and surfaces parse errors in the YAML.
	name := req.Name
	var data []byte
	if name == "" {
		name, data, err = s.createPersonalFileForUser(ctx, proj, depl, user.ID, req)
	} else {
		data, err = s.editPersonalFileForUser(ctx, proj, user.ID, req.Kind, req.Name, req.Revision, "", req.Yaml)
	}
	if err != nil {
		return nil, err
	}

	return &adminv1.SavePersonalFileForUserResponse{
		Name:     name,
		Url:      urlutil.MustJoinURL(s.admin.URLs.WithCustomDomain(org.CustomDomain).Project(org.Name, proj.Name), "canvas", name),
		Revision: personalFileAnnotations(data)["admin_nonce"],
	}, nil
}

// createPersonalFileForUser creates a personal file owned by userID with a new name, and returns the name and the file's YAML.
// If the user has a personal file created by a request with the same ID, it overwrites that file instead, so a retried create doesn't create another one.
func (s *Server) createPersonalFileForUser(ctx context.Context, proj *database.Project, depl *database.Deployment, userID string, req *adminv1.SavePersonalFileForUserRequest) (string, []byte, error) {
	if req.RequestId == "" {
		return s.insertPersonalFileForUser(ctx, proj, depl, userID, req, nil)
	}

	// Look for the file of an earlier attempt and create it while holding a lock on the request,
	// so attempts that reach the admin concurrently converge on a single file.
	ctx, tx, err := s.admin.DB.NewTx(ctx, false)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = tx.Rollback() }()
	err = s.admin.DB.AcquirePersonalFileRequestLock(ctx, proj.ID, userID, req.RequestId)
	if err != nil {
		return "", nil, err
	}

	files, err := s.admin.DB.FindVirtualFilesByOwner(ctx, proj.ID, "prod", userID)
	if err != nil {
		return "", nil, fmt.Errorf("failed to list personal files: %w", err)
	}
	var name string
	var data []byte
	for _, vf := range files {
		if !strings.HasPrefix(vf.Path, "personal/") {
			continue
		}
		annotations := personalFileAnnotations(vf.Data)
		if annotations["admin_request_id"] != req.RequestId {
			continue
		}
		name = strings.TrimSuffix(path.Base(vf.Path), ".yaml")
		data, err = s.editPersonalFileForUser(ctx, proj, userID, req.Kind, name, annotations["admin_nonce"], req.DisplayName, req.Yaml)
		break
	}
	if name == "" {
		name, data, err = s.insertPersonalFileForUser(ctx, proj, depl, userID, req, map[string]string{"admin_request_id": req.RequestId})
	}
	if err != nil {
		return "", nil, err
	}
	return name, data, tx.Commit()
}

// insertPersonalFileForUser stores a new personal file owned by userID with a new name, and returns the name and the file's YAML.
func (s *Server) insertPersonalFileForUser(ctx context.Context, proj *database.Project, depl *database.Deployment, userID string, req *adminv1.SavePersonalFileForUserRequest, serverAnnotations map[string]string) (string, []byte, error) {
	name, err := s.generateVirtualFileName(ctx, req.DisplayName, func(ctx context.Context, name string) error {
		_, err := s.admin.LookupCanvas(ctx, depl, name)
		return err
	})
	if err != nil {
		return "", nil, err
	}

	yaml, err := yamlForPersonalFileOnBehalf(req.DisplayName, userID, req.Kind, req.Yaml, serverAnnotations)
	if err != nil {
		return "", nil, err
	}

	err = s.admin.DB.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:   proj.ID,
		Environment: "prod",
		Path:        virtualFilePathForPersonalFile(name),
		OwnerID:     &userID,
		Data:        yaml,
	})
	if err != nil {
		return "", nil, fmt.Errorf("failed to save personal file: %w", err)
	}
	return name, yaml, nil
}

// editPersonalFileForUser overwrites a personal file owned by userID.
// It keeps the file's sharing state, since sharing is the user's decision and not the caller's,
// and it fails instead of overwriting if the user shared, unshared or deleted the file concurrently.
// It also fails if the file changed since revision, which the caller derived the YAML from,
// so a change made meanwhile, for example in the browser, is not overwritten.
// The display name comes from the YAML, as in EditPersonalFile, unless displayName is set. It returns the file's new YAML.
func (s *Server) editPersonalFileForUser(ctx context.Context, proj *database.Project, userID, kind, name, revision, displayName, data string) ([]byte, error) {
	path := virtualFilePathForPersonalFile(name)
	vf, err := s.admin.DB.FindVirtualFile(ctx, proj.ID, "prod", path)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, status.Errorf(codes.NotFound, "personal file %q not found", name)
		}
		return nil, fmt.Errorf("failed to get personal file: %w", err)
	}
	if vf.Deleted {
		return nil, status.Errorf(codes.NotFound, "personal file %q not found", name)
	}
	if vf.OwnerID == nil || *vf.OwnerID != userID {
		return nil, status.Error(codes.PermissionDenied, "does not have permission to update file")
	}
	// The revision of a personal file is its admin_nonce annotation: yamlForPersonalFile sets a new one on every save, from the browser or on behalf of the user.
	annotations := personalFileAnnotations(vf.Data)
	if annotations["admin_nonce"] != revision {
		return nil, status.Errorf(codes.Aborted, "personal file %q changed since revision %q", name, revision)
	}

	yaml, err := yamlForPersonalFileOnBehalf(displayName, userID, kind, data, personalFileKeptAnnotations(annotations))
	if err != nil {
		return nil, err
	}

	err = s.admin.DB.UpdateVirtualFileDataIfUnchanged(ctx, &database.UpdateVirtualFileDataOptions{
		ProjectID:   proj.ID,
		Environment: "prod",
		Path:        path,
		Data:        yaml,
		UpdatedOn:   vf.UpdatedOn,
	})
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, status.Errorf(codes.Aborted, "personal file %q changed while it was being saved", name)
		}
		return nil, fmt.Errorf("failed to save personal file: %w", err)
	}
	return yaml, nil
}

// personalFileOnBehalfDroppedKeys are the keys dropped from a personal file written on behalf of a user.
// Besides the annotations, they include the environment overrides, which the parser applies over the annotations,
// and the name and namespace, which would register the canvas under another name than its file's.
var personalFileOnBehalfDroppedKeys = []string{"annotations", "environment_overrides", "env", "dev", "prod", "name", "namespace"}

// yamlForPersonalFileOnBehalf builds the YAML stored for a personal file written on behalf of a user, as yamlForPersonalFile does.
// It first drops the keys in personalFileOnBehalfDroppedKeys, so the caller can neither set the owner nor share the file, nor rename it.
// Instead, the server sets serverAnnotations, such as admin_shared with the file's current sharing state.
func yamlForPersonalFileOnBehalf(displayName, userID, kind, data string, serverAnnotations map[string]string) ([]byte, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid YAML: %s", err.Error())
	}
	if doc == nil {
		return nil, status.Error(codes.InvalidArgument, "yaml is empty")
	}

	for _, k := range personalFileOnBehalfDroppedKeys {
		delete(doc, k)
	}

	return yamlForPersonalFileDoc(displayName, &owner{userID: userID}, kind, doc, serverAnnotations)
}

// personalFileKeptAnnotations returns the server-controlled annotations of a personal file that a save on behalf of its owner keeps:
// its sharing state, since sharing is the user's decision and not the caller's, and the ID of the request that created it, so a retry finds it.
func personalFileKeptAnnotations(annotations map[string]string) map[string]string {
	res := map[string]string{}
	if annotations["admin_shared"] == "true" {
		res["admin_shared"] = "true"
	}
	if id := annotations["admin_request_id"]; id != "" {
		res["admin_request_id"] = id
	}
	return res
}

// personalFileAnnotations returns the string annotations of a personal file's YAML.
func personalFileAnnotations(data []byte) map[string]string {
	var doc struct {
		Annotations map[string]any `yaml:"annotations"`
	}
	res := map[string]string{}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return res
	}
	for k, v := range doc.Annotations {
		if s, ok := v.(string); ok {
			res[k] = s
		}
	}
	return res
}

// personalFileBlockedKeys are top-level properties that personal files may not set.
// They either change the resource's identity (name, kind) or are irrelevant for canvases.
// The environment override keys are blocked because the runtime parser applies them on top of the stored YAML,
// which would bypass the type and annotation enforcement in yamlForPersonalFile.
var personalFileBlockedKeys = map[string]bool{
	"env":                   true,
	"environment_overrides": true,
	"dev":                   true,
	"prod":                  true,
	"name":                  true,
	"namespace":             true,
	"kind":                  true,
	"refs":                  true,
	"connector":             true,
	"sql":                   true,
}

// yamlForPersonalFile builds the YAML stored for a personal file.
// If data is empty, it creates a blank file.
// It strips any client-supplied admin_* annotations and sets the server-controlled ones for the owner.
func yamlForPersonalFile(displayName string, owner *owner, kind, data string) ([]byte, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(data), &doc); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid YAML: %s", err.Error())
	}
	if doc == nil {
		doc = map[string]any{"rows": []any{}}
	}
	return yamlForPersonalFileDoc(displayName, owner, kind, doc, nil)
}

// yamlForPersonalFileDoc is yamlForPersonalFile for an already decoded document, which it modifies.
// It also sets the given server-controlled annotations, which yamlForPersonalFileOnBehalf uses to keep a file's sharing state and request ID.
func yamlForPersonalFileDoc(displayName string, owner *owner, kind string, doc map[string]any, serverAnnotations map[string]string) ([]byte, error) {
	if kind != runtime.ResourceKindCanvas {
		return nil, status.Errorf(codes.InvalidArgument, "unsupported personal file kind: %s", kind)
	}

	for k := range doc {
		if personalFileBlockedKeys[k] {
			return nil, status.Errorf(codes.InvalidArgument, "property %q is not allowed in personal files", k)
		}
	}

	if displayName != "" {
		doc["display_name"] = displayName
	}

	// Hardcode the kind to prevent client from changing it
	doc["type"] = "canvas"

	annotations, _ := doc["annotations"].(map[string]any)
	sanitized := map[string]any{}
	for k, v := range annotations {
		if !strings.HasPrefix(k, "admin_") {
			sanitized[k] = v
		}
	}
	if owner.isEmbed() {
		// Sharing is not supported for embed-owned files.
		sanitized["admin_embed_owner_id"] = owner.embedUserID
	} else {
		if shared, ok := annotations["admin_shared"]; ok {
			sanitized["admin_shared"] = shared
		}
		sanitized["admin_owner_user_id"] = owner.userID
	}
	for k, v := range serverAnnotations {
		sanitized[k] = v
	}
	sanitized["admin_managed"] = "true"
	sanitized["admin_nonce"] = time.Now().Format(time.RFC3339Nano)
	doc["annotations"] = sanitized

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to marshal YAML: %s", err.Error())
	}
	return out, nil
}

// generateVirtualFileName generates a random virtual file name with the display name as a seed.
// Example: "My report!" -> "my-report-5b3f7e1a".
// It verifies that the name is not taken (the random component makes any collision unlikely, but we check to be sure).
func (s *Server) generateVirtualFileName(ctx context.Context, displayName string, lookup func(ctx context.Context, name string) error) (string, error) {
	for i := 0; i < 5; i++ {
		name := randomVirtualFileName(displayName)

		err := lookup(ctx, name)
		if err != nil {
			if s, ok := status.FromError(err); ok && s.Code() == codes.NotFound {
				// Success! Name isn't taken
				return name, nil
			}
			return "", fmt.Errorf("failed to check virtual file name: %w", err)
		}
	}

	// Fail-safe in case all names we tried were taken
	return uuid.New().String(), nil
}

var virtualFileNameToDashCharsRegexp = regexp.MustCompile(`[ _]+`)

var virtualFileNameExcludeCharsRegexp = regexp.MustCompile(`[^a-zA-Z0-9-]+`)

func randomVirtualFileName(displayName string) string {
	name := virtualFileNameToDashCharsRegexp.ReplaceAllString(displayName, "-")
	name = virtualFileNameExcludeCharsRegexp.ReplaceAllString(name, "")
	name = strings.ToLower(name)
	name = strings.Trim(name, "-")
	if name == "" {
		name = uuid.New().String()
	} else {
		name = name + "-" + uuid.New().String()[0:8]
	}
	return name
}

// personalFileNameRegexp matches the names generateVirtualFileName produces.
var personalFileNameRegexp = regexp.MustCompile(`^[a-z0-9-]+$`)

func virtualFilePathForPersonalFile(name string) string {
	return path.Join("personal", name+".yaml")
}
