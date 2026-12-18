package database

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Drivers is a registry of drivers
var Drivers = make(map[string]Driver)

// Register registers a new driver.
func Register(name string, driver Driver) {
	if Drivers[name] != nil {
		panic(fmt.Errorf("already registered database driver with name '%s'", name))
	}
	Drivers[name] = driver
}

// Open opens a new database connection.
// See ParseEncryptionKeyring for the expected format for encKeyringConfig.
func Open(driver, dsn, encKeyringConfig string) (DB, error) {
	d, ok := Drivers[driver]
	if !ok {
		return nil, fmt.Errorf("unknown database driver: %s", driver)
	}

	encKeyring, err := ParseEncryptionKeyring(encKeyringConfig)
	if err != nil {
		return nil, fmt.Errorf("error parsing encryption keyring: %w", err)
	}

	db, err := d.Open(dsn, encKeyring)
	if err != nil {
		return nil, err
	}

	return db, nil
}

// Driver is the interface for DB drivers.
type Driver interface {
	Open(dsn string, encKeyring []*EncryptionKey) (DB, error)
}

// DB is the interface for a database connection.
type DB interface {
	Close() error
	NewTx(ctx context.Context, allowNested bool) (context.Context, Tx, error)

	Migrate(ctx context.Context) error
	FindMigrationVersion(ctx context.Context) (int, error)

	FindOrganizations(ctx context.Context, afterName string, limit int) ([]*Organization, error)
	FindOrganizationsForUser(ctx context.Context, userID string, afterName string, limit int) ([]*Organization, error)
	FindOrganization(ctx context.Context, id string) (*Organization, error)
	FindOrganizationByName(ctx context.Context, name string) (*Organization, error)
	FindOrganizationByCustomDomain(ctx context.Context, domain string) (*Organization, error)
	CheckOrganizationHasPublicProjects(ctx context.Context, orgID string) (bool, error)
	InsertOrganization(ctx context.Context, opts *InsertOrganizationOptions) (*Organization, error)
	DeleteOrganization(ctx context.Context, name string) error
	UpdateOrganization(ctx context.Context, id string, opts *UpdateOrganizationOptions) (*Organization, error)

	FindOrganizationWhitelistedDomain(ctx context.Context, orgID string, domain string) (*OrganizationWhitelistedDomain, error)
	FindOrganizationWhitelistedDomainForOrganizationWithJoinedRoleNames(ctx context.Context, orgID string) ([]*OrganizationWhitelistedDomainWithJoinedRoleNames, error)
	FindOrganizationWhitelistedDomainsForDomain(ctx context.Context, domain string) ([]*OrganizationWhitelistedDomain, error)
	InsertOrganizationWhitelistedDomain(ctx context.Context, opts *InsertOrganizationWhitelistedDomainOptions) (*OrganizationWhitelistedDomain, error)
	DeleteOrganizationWhitelistedDomain(ctx context.Context, id string) error
	FindInactiveOrganizations(ctx context.Context) ([]*Organization, error)

	FindProjects(ctx context.Context, afterName string, limit int) ([]*Project, error)
	FindProjectsByVersion(ctx context.Context, version, afterName string, limit int) ([]*Project, error)
	FindProjectPathsByPattern(ctx context.Context, namePattern, afterName string, limit int) ([]string, error)
	FindProjectPathsByPatternAndAnnotations(ctx context.Context, namePattern, afterName string, annotationKeys []string, annotationPairs map[string]string, limit int) ([]string, error)
	FindProjectsForUser(ctx context.Context, userID string) ([]*Project, error)
	FindProjectsForUserAndFingerprint(ctx context.Context, userID, directoryName, gitRemote, subpath, rillMgdRemote string) ([]*Project, error)
	// FindProjectsForOrganization lists the projects in the org.
	// If tags is not empty, it only lists projects that have at least one of the tags.
	FindProjectsForOrganization(ctx context.Context, orgID string, tags []string, afterProjectName string, limit int) ([]*Project, error)
	// FindProjectsForOrgAndUser lists the public projects in the org and the projects where user is added as an external user.
	// When includeGroups is true, projects accessible through usergroup membership are also included.
	// If tags is not empty, it only lists projects that have at least one of the tags.
	FindProjectsForOrgAndUser(ctx context.Context, orgID, userID string, includePublic, includeGroups bool, tags []string, afterProjectName string, limit int) ([]*Project, error)
	// FindPublicProjectsInOrganization lists the public projects in the org.
	// If tags is not empty, it only lists projects that have at least one of the tags.
	FindPublicProjectsInOrganization(ctx context.Context, orgID string, tags []string, afterProjectName string, limit int) ([]*Project, error)
	FindProjectsByGitRemote(ctx context.Context, remote string) ([]*Project, error)
	FindProjectsByGithubInstallationID(ctx context.Context, id int64) ([]*Project, error)
	FindProject(ctx context.Context, id string) (*Project, error)
	FindProjectByName(ctx context.Context, orgName string, name string) (*Project, error)
	FindProjectsByNameAndUser(ctx context.Context, name, userID string) ([]*Project, error)
	InsertProject(ctx context.Context, opts *InsertProjectOptions) (*Project, error)
	DeleteProject(ctx context.Context, id string) error
	UpdateProject(ctx context.Context, id string, opts *UpdateProjectOptions) (*Project, error)
	// UpdateProjectTags adds and removes tags on a project; see ApplyProjectTagChanges.
	// It applies the changes to the tags it reads under a row lock, so concurrent updates don't overwrite each other's changes.
	// Tags are not part of UpdateProjectOptions, so updates that write the other project fields from a stale copy never revert them.
	UpdateProjectTags(ctx context.Context, id string, add, remove []string) (*Project, error)
	CountProjectsForOrganization(ctx context.Context, orgID string) (int, error)
	CountProjectsQuotaUsage(ctx context.Context, orgID string) (*ProjectsQuotaUsage, error)
	FindProjectWhitelistedDomain(ctx context.Context, projectID, domain string) (*ProjectWhitelistedDomain, error)
	FindProjectWhitelistedDomainForProjectWithJoinedRoleNames(ctx context.Context, projectID string) ([]*ProjectWhitelistedDomainWithJoinedRoleNames, error)
	FindProjectWhitelistedDomainsForDomain(ctx context.Context, domain string) ([]*ProjectWhitelistedDomain, error)
	InsertProjectWhitelistedDomain(ctx context.Context, opts *InsertProjectWhitelistedDomainOptions) (*ProjectWhitelistedDomain, error)
	DeleteProjectWhitelistedDomain(ctx context.Context, id string) error

	FindDeployments(ctx context.Context, afterID string, limit int) ([]*Deployment, error)
	// FindDeploymentsToStop finds running deployments that should be stopped due to not having been accessed for longer than the project's deployment TTL.
	FindDeploymentsToStop(ctx context.Context) ([]*Deployment, error)
	// FindDeploymentsToDelete finds stopped deployments that should be deleted (i.e. fully removed, including persistent state) due to having been stopped for longer than the provided retention.
	FindDeploymentsToDelete(ctx context.Context, retention time.Duration) ([]*Deployment, error)
	FindDeploymentsForProject(ctx context.Context, projectID, environment, branch string) ([]*Deployment, error)
	FindDeployment(ctx context.Context, id string) (*Deployment, error)
	FindDeploymentByInstanceID(ctx context.Context, instanceID string) (*Deployment, error)
	InsertDeployment(ctx context.Context, opts *InsertDeploymentOptions) (*Deployment, error)
	DeleteDeployment(ctx context.Context, id string) error
	UpdateDeploymentStatus(ctx context.Context, id string, status DeploymentStatus, msg string) (*Deployment, error)
	UpdateDeploymentDesiredStatus(ctx context.Context, id string, desiredStatus DeploymentStatus) (*Deployment, error)
	// UpdateDeploymentUnsafe updates deployment fields that must only be called from the `reconcile_deployment` background job.
	UpdateDeploymentUnsafe(ctx context.Context, id string, opts *UpdateDeploymentUnsafeOptions) (*Deployment, error)
	// UpdateDeploymentSafe updates deployment fields that are safe to be called from anywhere. Any call to this should subsequently trigger a reconcile_deployment job.
	UpdateDeploymentSafe(ctx context.Context, id string, opts *UpdateDeploymentSafeOptions) (*Deployment, error)
	UpdateDeploymentUsedOn(ctx context.Context, ids []string) error

	// UpsertStaticRuntimeAssignment tracks the host and slots registered for a provisioner resource.
	// It is used by the "static" runtime provisioner to track slot usage on each host.
	UpsertStaticRuntimeAssignment(ctx context.Context, id string, host string, slots int) error
	// DeleteStaticRuntimeAssignment removes the host and slots assignment for a provisioner resource.
	// The implementation should be idempotent.
	DeleteStaticRuntimeAssignment(ctx context.Context, id string) error
	// ResolveStaticRuntimeSlotsUsed returns the current slot usage for each runtime host as tracked by UpsertStaticRuntimeAssignment.
	ResolveStaticRuntimeSlotsUsed(ctx context.Context) ([]*StaticRuntimeSlotsUsed, error)

	FindUsers(ctx context.Context) ([]*User, error)
	FindUsersByEmailPattern(ctx context.Context, emailPattern, afterEmail string, limit int) ([]*User, error)
	FindUser(ctx context.Context, id string) (*User, error)
	FindUserByEmail(ctx context.Context, email string) (*User, error)
	FindUserWithAttributes(ctx context.Context, userID, orgID string) (*User, map[string]any, error)
	InsertUser(ctx context.Context, opts *InsertUserOptions) (*User, error)
	DeleteUser(ctx context.Context, id string) error
	UpdateUser(ctx context.Context, id string, opts *UpdateUserOptions) (*User, error)
	UpdateUserActiveOn(ctx context.Context, ids []string) error
	CheckUsersEmpty(ctx context.Context) (bool, error)
	FindSuperusers(ctx context.Context) ([]*User, error)
	UpdateSuperuser(ctx context.Context, userID string, superuser bool) error
	CheckUserIsAnOrganizationMember(ctx context.Context, userID, orgID string) (bool, error)
	CheckUserIsAProjectMember(ctx context.Context, userID, projectID string) (bool, error)
	GetCurrentTrialOrgCount(ctx context.Context, userID string) (int, error)
	IncrementCurrentTrialOrgCount(ctx context.Context, userID string) error

	FindUsergroupsForOrganizationAndUser(ctx context.Context, orgID, userID, afterName string, limit int) ([]*Usergroup, error)
	FindUsergroupByName(ctx context.Context, orgName, name string) (*Usergroup, error)
	CheckUsergroupExists(ctx context.Context, groupID string) (bool, error)
	InsertManagedUsergroups(ctx context.Context, orgID string) error
	InsertUsergroup(ctx context.Context, opts *InsertUsergroupOptions) (*Usergroup, error)
	UpdateUsergroupName(ctx context.Context, name, groupID string) (*Usergroup, error)
	UpdateUsergroupDescription(ctx context.Context, description, groupID string) (*Usergroup, error)
	// DeleteUsergroup deletes the usergroup.
	// If checkedAdminRoles is not nil, it only deletes the group while its admin roles are still checkedAdminRoles and otherwise returns ErrNotFound,
	// so a group that was given an admin role after the caller authorized against its roles is not deleted.
	DeleteUsergroup(ctx context.Context, groupID string, checkedAdminRoles *UsergroupAdminRoles) error

	FindUsergroupsForUser(ctx context.Context, userID, orgID string) ([]*Usergroup, error)
	FindUsergroupMemberUsers(ctx context.Context, groupID, afterEmail string, limit int) ([]*UsergroupMemberUser, error)
	InsertUsergroupMemberUser(ctx context.Context, groupID, userID string) error
	InsertUsergroupsMemberUser(ctx context.Context, userID string, groupIDs []string) error
	DeleteUsergroupMemberUser(ctx context.Context, groupID, userID string) error
	DeleteUsergroupsMemberUser(ctx context.Context, orgID, userID string) error
	InsertManagedUsergroupsMemberUser(ctx context.Context, orgID, userID, roleID string) error
	DeleteManagedUsergroupsMemberUser(ctx context.Context, orgID, userID string) error

	FindUserAuthTokens(ctx context.Context, userID, afterID string, limit int, refresh *bool) ([]*UserAuthToken, error)
	FindUserAuthToken(ctx context.Context, id string) (*UserAuthToken, error)
	InsertUserAuthToken(ctx context.Context, opts *InsertUserAuthTokenOptions) (*UserAuthToken, error)
	UpdateUserAuthTokenUsedOn(ctx context.Context, ids []string) error
	UpdateUserAuthTokenExpiresOn(ctx context.Context, id string, expiresOn time.Time) error
	DeleteUserAuthToken(ctx context.Context, id string) error
	DeleteAllUserAuthTokens(ctx context.Context, userID string) (int, error)
	DeleteUserAuthTokensByUserAndRepresentingUser(ctx context.Context, userID, representingUserID string) error
	DeleteExpiredUserAuthTokens(ctx context.Context, retention time.Duration) error
	DeleteInactiveUserAuthTokens(ctx context.Context, retention time.Duration) error

	FindOrganizationMemberServices(ctx context.Context, orgID string) ([]*OrganizationMemberService, error)
	FindProjectMemberServices(ctx context.Context, projectID string) ([]*ProjectMemberService, error)
	FindService(ctx context.Context, id string) (*Service, error)
	FindServiceByName(ctx context.Context, orgID, name string) (*Service, error)
	FindOrganizationMemberServiceForService(ctx context.Context, id string) (*OrganizationMemberService, error)
	FindProjectMemberServicesForService(ctx context.Context, id string) ([]*ProjectMemberServiceWithProject, error)
	InsertService(ctx context.Context, opts *InsertServiceOptions) (*Service, error)
	DeleteService(ctx context.Context, id string) error
	UpdateService(ctx context.Context, id string, opts *UpdateServiceOptions) (*Service, error)
	UpdateServiceActiveOn(ctx context.Context, ids []string) error

	FindServiceAuthTokens(ctx context.Context, serviceID string) ([]*ServiceAuthToken, error)
	FindServiceAuthToken(ctx context.Context, id string) (*ServiceAuthToken, error)
	InsertServiceAuthToken(ctx context.Context, opts *InsertServiceAuthTokenOptions) (*ServiceAuthToken, error)
	UpdateServiceAuthTokenUsedOn(ctx context.Context, ids []string) error
	DeleteServiceAuthToken(ctx context.Context, id string) error
	DeleteExpiredServiceAuthTokens(ctx context.Context, retention time.Duration) error
	DeleteInactiveServiceAuthTokens(ctx context.Context, retention time.Duration) error

	FindDeploymentAuthToken(ctx context.Context, id string) (*DeploymentAuthToken, error)
	CountDeploymentAuthTokensForDeployment(ctx context.Context, deploymentID string) (int, error)
	InsertDeploymentAuthToken(ctx context.Context, opts *InsertDeploymentAuthTokenOptions) (*DeploymentAuthToken, error)
	UpdateDeploymentAuthTokenUsedOn(ctx context.Context, ids []string) error
	DeleteDeploymentAuthTokensForDeployment(ctx context.Context, deploymentID, exceptID string) error
	DeleteExpiredDeploymentAuthTokens(ctx context.Context, retention time.Duration) error

	FindMagicAuthTokensWithUser(ctx context.Context, projectID string, createdByUserID *string, afterID string, limit int) ([]*MagicAuthTokenWithUser, error)
	FindMagicAuthToken(ctx context.Context, id string, withSecret bool) (*MagicAuthToken, error)
	FindMagicAuthTokenForUpdate(ctx context.Context, id string) (*MagicAuthToken, error)
	FindMagicAuthTokenWithUser(ctx context.Context, id string) (*MagicAuthTokenWithUser, error)
	InsertMagicAuthToken(ctx context.Context, opts *InsertMagicAuthTokenOptions) (*MagicAuthToken, error)
	UpdateMagicAuthToken(ctx context.Context, id string, opts *UpdateMagicAuthTokenOptions) (*MagicAuthToken, error)
	UpdateMagicAuthTokenUsedOn(ctx context.Context, ids []string) error
	DeleteMagicAuthToken(ctx context.Context, id string) error
	DeleteMagicAuthTokens(ctx context.Context, ids []string) error
	DeleteExpiredMagicAuthTokens(ctx context.Context, retention time.Duration) error

	FindMagicAuthTokenSession(ctx context.Context, id string) (*MagicAuthTokenSession, error)
	InsertMagicAuthTokenSession(ctx context.Context, opts *InsertMagicAuthTokenSessionOptions) (*MagicAuthTokenSession, error)
	DeleteMagicAuthTokenSession(ctx context.Context, id string) error
	DeleteMagicAuthTokenSessionsForToken(ctx context.Context, magicAuthTokenID string) error
	DeleteExpiredMagicAuthTokenSessions(ctx context.Context, retention time.Duration) error

	FindNotificationTokens(ctx context.Context, resourceKind, resourceName string) ([]*NotificationToken, error)
	FindNotificationTokensWithSecret(ctx context.Context, resourceKind, resourceName string) ([]*NotificationTokenWithSecret, error)
	FindNotificationTokenForMagicAuthToken(ctx context.Context, magicAuthTokenID string) (*NotificationToken, error)
	InsertNotificationToken(ctx context.Context, opts *InsertNotificationTokenOptions) (*NotificationToken, error)

	FindDeviceAuthCodeByDeviceCode(ctx context.Context, deviceCode string) (*DeviceAuthCode, error)
	FindPendingDeviceAuthCodeByUserCode(ctx context.Context, userCode string) (*DeviceAuthCode, error)
	InsertDeviceAuthCode(ctx context.Context, deviceCode, userCode, clientID string, expiresOn time.Time) (*DeviceAuthCode, error)
	DeleteDeviceAuthCode(ctx context.Context, deviceCode string) error
	UpdateDeviceAuthCode(ctx context.Context, id, userID string, state DeviceAuthCodeState) error
	DeleteExpiredDeviceAuthCodes(ctx context.Context, retention time.Duration) error

	FindAuthorizationCode(ctx context.Context, code string) (*AuthorizationCode, error)
	InsertAuthorizationCode(ctx context.Context, code, userID, clientID, redirectURI, codeChallenge, codeChallengeMethod string, expiration time.Time) (*AuthorizationCode, error)
	DeleteAuthorizationCode(ctx context.Context, code string) error
	DeleteExpiredAuthorizationCodes(ctx context.Context, retention time.Duration) error

	FindAuthorizationRequest(ctx context.Context, id string) (*AuthorizationRequest, error)
	InsertAuthorizationRequest(ctx context.Context, opts *InsertAuthorizationRequestOptions) (*AuthorizationRequest, error)
	DeleteAuthorizationRequest(ctx context.Context, id string) error
	DeleteExpiredAuthorizationRequests(ctx context.Context, retention time.Duration) error

	InsertAuthClient(ctx context.Context, displayName, scope string, grantTypes, redirectURIs []string) (*AuthClient, error)
	FindAuthClient(ctx context.Context, id string) (*AuthClient, error)
	UpdateAuthClientUsedOn(ctx context.Context, ids []string) error

	FindOrganizationRoles(ctx context.Context) ([]*OrganizationRole, error)
	FindOrganizationRole(ctx context.Context, name string) (*OrganizationRole, error)
	FindOrganizationRoleByID(ctx context.Context, id string) (*OrganizationRole, error)
	FindProjectRoles(ctx context.Context) ([]*ProjectRole, error)
	FindProjectRole(ctx context.Context, name string) (*ProjectRole, error)
	FindProjectRoleByID(ctx context.Context, id string) (*ProjectRole, error)
	ResolveOrganizationRolesForUser(ctx context.Context, userID, orgID string) ([]*OrganizationRole, error)
	ResolveProjectRolesForUser(ctx context.Context, userID, projectID string) ([]*ProjectRole, error)
	ResolveOrganizationRoleForService(ctx context.Context, serviceID, orgID string) (*OrganizationRole, error)
	ResolveProjectRolesForService(ctx context.Context, serviceID, projectID string) ([]*ProjectRole, error)

	FindOrganizationMemberUsers(ctx context.Context, orgID, filterRoleID string, withCounts bool, afterEmail string, limit int, searchPattern string) ([]*OrganizationMemberUser, error)
	FindOrganizationMemberUser(ctx context.Context, orgID, userID string) (*OrganizationMemberUser, error)
	CountOrganizationMemberUsers(ctx context.Context, orgID, filterRoleID, searchPattern string, negateSearch bool) (int, error)
	FindOrganizationMemberUsersByRole(ctx context.Context, orgID, roleID string) ([]*User, error)
	// FindOrganizationMemberUserRole returns the role assigned directly to the user in the org (not roles they have through usergroups).
	FindOrganizationMemberUserRole(ctx context.Context, orgID, userID string) (*OrganizationRole, error)
	// FindOrganizationMemberUserAdminStatus returns whether the user has an admin role in the org, either directly or through a usergroup.
	// It also returns whether the user is the last member with a directly assigned admin role, which should block removing or changing their role.
	FindOrganizationMemberUserAdminStatus(ctx context.Context, orgID, userID string) (isAdmin, isLastAdmin bool, err error)
	// FindProjectIDsForAdminOrganizationMemberUser returns the IDs of the org's projects where the user has an admin role, either directly or through a usergroup.
	// Removing the user from the org revokes those roles.
	FindProjectIDsForAdminOrganizationMemberUser(ctx context.Context, orgID, userID string) ([]string, error)
	InsertOrganizationMemberUser(ctx context.Context, orgID, userID, roleID string, attributes map[string]any, ifNotExists bool) (bool, error)
	// DeleteOrganizationMemberUser removes the user from the org.
	// If currentRoleID is not empty, it only removes the user while their role is currentRoleID and otherwise returns ErrNotFound,
	// like the role updates, so a role that was changed after the caller authorized against it is not removed. The other deletes of role assignments below take currentRoleID the same way.
	DeleteOrganizationMemberUser(ctx context.Context, orgID, userID, currentRoleID string) error
	// UpdateOrganizationMemberUserRole changes the user's role in the org from currentRoleID to roleID.
	// Like the other role updates that take a current role, it returns ErrNotFound if the role is no longer currentRoleID,
	// so a role that was changed after the caller read and authorized against it is not overwritten.
	UpdateOrganizationMemberUserRole(ctx context.Context, orgID, userID, currentRoleID, roleID string) error
	UpdateOrganizationMemberUserAttributes(ctx context.Context, orgID, userID string, attributes map[string]any) (bool, error)
	CountSingleuserOrganizationsForMemberUser(ctx context.Context, userID string) (int, error)
	FindOrganizationMembersWithManageUsersRole(ctx context.Context, orgID string) ([]*OrganizationMemberUser, error)
	InsertOrganizationMemberService(ctx context.Context, serviceID, orgID, roleID string) error
	UpdateOrganizationMemberServiceRole(ctx context.Context, serviceID, orgID, roleID string) error

	FindProjectMemberUsers(ctx context.Context, orgID, projectID, filterRoleID, afterEmail string, limit int) ([]*ProjectMemberUser, error)
	FindProjectMemberUserRole(ctx context.Context, projectID, userID string) (*ProjectRole, error)
	FindProjectMemberUser(ctx context.Context, projectID, userID string) (*ProjectMemberUser, error)
	// FindProjectMemberUsersForUserAndProjects returns a map of project ID to direct project membership for a user.
	FindProjectMemberUsersForUserAndProjects(ctx context.Context, userID string, projectIDs []string) (map[string]*ProjectMemberUser, error)
	InsertProjectMemberUser(ctx context.Context, projectID, userID, roleID string, restrictResources bool, resources []ResourceName) error
	DeleteProjectMemberUser(ctx context.Context, projectID, userID, currentRoleID string) error
	DeleteAllProjectMemberUserForOrganization(ctx context.Context, orgID, userID string) error
	// UpdateProjectMemberUserRole changes the user's role in the project from currentRoleID to roleID. It returns ErrNotFound if the role is no longer currentRoleID.
	UpdateProjectMemberUserRole(ctx context.Context, projectID, userID, currentRoleID, roleID string, restrictResources bool, resources []ResourceName) error
	UpsertProjectMemberServiceRole(ctx context.Context, serviceID, projectID, roleID string) error
	DeleteOrganizationMemberService(ctx context.Context, serviceID, orgID string) error
	DeleteProjectMemberService(ctx context.Context, serviceID, projectID string) error

	FindOrganizationMemberUsergroups(ctx context.Context, orgID, filterRoleID string, withCounts bool, afterName string, limit int) ([]*MemberUsergroup, error)
	FindOrganizationMemberUsergroupRole(ctx context.Context, groupID, orgID string) (*OrganizationRole, error)
	InsertOrganizationMemberUsergroup(ctx context.Context, groupID, orgID, roleID string) error
	// UpdateOrganizationMemberUsergroup changes the usergroup's role in the org from currentRoleID to roleID. It returns ErrNotFound if the role is no longer currentRoleID.
	UpdateOrganizationMemberUsergroup(ctx context.Context, groupID, orgID, currentRoleID, roleID string) error
	DeleteOrganizationMemberUsergroup(ctx context.Context, groupID, orgID, currentRoleID string) error

	FindProjectMemberUsergroups(ctx context.Context, projectID, filterRoleID string, withCounts bool, afterName string, limit int) ([]*MemberUsergroup, error)
	FindProjectMemberUsergroupRole(ctx context.Context, groupID, projectID string) (*ProjectRole, error)
	// FindProjectIDsForAdminUsergroup returns the IDs of the projects where the usergroup has an admin role.
	FindProjectIDsForAdminUsergroup(ctx context.Context, groupID string) ([]string, error)
	FindProjectMemberUsergroup(ctx context.Context, groupID, projectID string) (*MemberUsergroup, error)
	FindProjectMemberUsergroupsForUser(ctx context.Context, projectID, userID string) ([]*MemberUsergroup, error)
	InsertProjectMemberUsergroup(ctx context.Context, groupID, projectID, roleID string, restrictResources bool, resources []ResourceName) error
	// UpdateProjectMemberUsergroup changes the usergroup's role in the project from currentRoleID to roleID. It returns ErrNotFound if the role is no longer currentRoleID.
	UpdateProjectMemberUsergroup(ctx context.Context, groupID, projectID, currentRoleID, roleID string, restrictResources bool, resources []ResourceName) error
	DeleteProjectMemberUsergroup(ctx context.Context, groupID, projectID, currentRoleID string) error

	FindOrganizationInvites(ctx context.Context, orgID, afterEmail string, limit int) ([]*OrganizationInviteWithRole, error)
	CountOrganizationInvites(ctx context.Context, orgID string) (int, error)
	FindOrganizationInvitesByEmail(ctx context.Context, userEmail string) ([]*OrganizationInvite, error)
	FindOrganizationInvite(ctx context.Context, orgID, userEmail string) (*OrganizationInvite, error)
	// FindOrganizationInviteAdminStatus returns whether accepting the invite gives the user an admin role in the org, either directly or through one of the invite's usergroups.
	FindOrganizationInviteAdminStatus(ctx context.Context, id string) (bool, error)
	// FindProjectIDsForAdminOrganizationInvite returns the IDs of the projects where accepting the invite gives the user an admin role:
	// through one of its project invites, one of its usergroups, or one of the managed usergroups for its role.
	// Deleting the invite revokes those roles.
	FindProjectIDsForAdminOrganizationInvite(ctx context.Context, id string) ([]string, error)
	InsertOrganizationInvite(ctx context.Context, opts *InsertOrganizationInviteOptions) error
	UpdateOrganizationInviteUsergroups(ctx context.Context, id string, groupIDs []string) error
	// DeleteOrganizationInvite deletes the invite.
	// If currentRoleID is not empty, it only deletes the invite while its role is currentRoleID and its usergroups are currentUsergroupIDs,
	// since both decide whether the invite makes the user an admin.
	DeleteOrganizationInvite(ctx context.Context, id, currentRoleID string, currentUsergroupIDs []string) error
	CountInvitesForOrganization(ctx context.Context, orgID string) (int, error)
	// UpdateOrganizationInviteRole changes the invite's role from currentRoleID to roleID. It returns ErrNotFound if the role is no longer currentRoleID.
	UpdateOrganizationInviteRole(ctx context.Context, id, currentRoleID, roleID string) error
	UpdateOrganizationInviteAttributes(ctx context.Context, id string, attributes map[string]any) error

	FindProjectInvites(ctx context.Context, projectID, afterEmail string, limit int) ([]*ProjectInviteWithRole, error)
	FindProjectInvitesByEmail(ctx context.Context, userEmail string) ([]*ProjectInvite, error)
	FindProjectInvite(ctx context.Context, projectID, userEmail string) (*ProjectInvite, error)
	InsertProjectInvite(ctx context.Context, opts *InsertProjectInviteOptions) error
	DeleteProjectInvite(ctx context.Context, id, currentRoleID string) error
	// UpdateProjectInviteRole changes the invite's role from currentRoleID to roleID. It returns ErrNotFound if the role is no longer currentRoleID.
	UpdateProjectInviteRole(ctx context.Context, id, currentRoleID, roleID string, restrictResources bool, resources []ResourceName) error

	FindProjectAccessRequests(ctx context.Context, projectID, afterID string, limit int) ([]*ProjectAccessRequest, error)
	FindProjectAccessRequest(ctx context.Context, projectID, userID string) (*ProjectAccessRequest, error)
	FindProjectAccessRequestByID(ctx context.Context, id string) (*ProjectAccessRequest, error)
	InsertProjectAccessRequest(ctx context.Context, opts *InsertProjectAccessRequestOptions) (*ProjectAccessRequest, error)
	DeleteProjectAccessRequest(ctx context.Context, id string) error

	// FindBookmarks returns the bookmarks in a project that are visible to the user: their own plus shared and default ones.
	// resourceKind and resourceName are optional filters; when both are empty, all bookmarks in the project are returned.
	FindBookmarks(ctx context.Context, projectID, resourceKind, resourceName, userID string) ([]*Bookmark, error)
	// FindBookmarksByEmbedOwner returns the bookmarks in a project owned by the embed user.
	// Unlike FindBookmarks, it never returns shared or default bookmarks.
	// resourceKind and resourceName are optional filters; when both are empty, all of the embed user's bookmarks in the project are returned.
	FindBookmarksByEmbedOwner(ctx context.Context, projectID, resourceKind, resourceName, embedOwnerID string) ([]*Bookmark, error)
	// CountBookmarksByEmbedOwner returns the number of bookmarks in a project owned by the embed user.
	CountBookmarksByEmbedOwner(ctx context.Context, projectID, embedOwnerID string) (int, error)
	FindBookmark(ctx context.Context, bookmarkID string) (*Bookmark, error)
	FindDefaultBookmark(ctx context.Context, projectID, resourceKind, resourceName string) (*Bookmark, error)
	InsertBookmark(ctx context.Context, opts *InsertBookmarkOptions) (*Bookmark, error)
	UpdateBookmark(ctx context.Context, opts *UpdateBookmarkOptions) error
	DeleteBookmark(ctx context.Context, bookmarkID string) error

	SearchProjectUsers(ctx context.Context, projectID, emailQuery string, afterEmail string, limit int) ([]*User, error)

	// FindEmbedUsers returns a page of a project's embed users, ordered by external user ID, with counts of the resources they created.
	// searchPattern is an optional ILIKE pattern matched against the external user ID and email.
	// Unlike FindEmbedUser, it includes embed users that are being deleted.
	FindEmbedUsers(ctx context.Context, projectID, searchPattern, afterExternalUserID string, limit int) ([]*EmbedUserWithCounts, error)
	// FindEmbedUser returns ErrNotFound for embed users that are being deleted, so they are treated as gone.
	FindEmbedUser(ctx context.Context, id string) (*EmbedUser, error)
	// FindEmbedUserIncludingDeleted returns an embed user, including one that is being deleted.
	FindEmbedUserIncludingDeleted(ctx context.Context, id string) (*EmbedUser, error)
	// LockEmbedUser locks the embed user's row until the current transaction ends.
	// It must be called within a transaction started with NewTx.
	// It serializes quota checks for an embed user across all admin processes, such as counting their bookmarks before inserting one.
	LockEmbedUser(ctx context.Context, id string) error
	// UpsertEmbedUser inserts an embed user, or updates it if its email or attributes changed, or if it was last seen more than a day ago.
	// It doesn't write anything otherwise, since it's called on every embed load.
	// It doesn't update embed users that are being deleted; it returns them unchanged, with DeletedOn set.
	UpsertEmbedUser(ctx context.Context, opts *UpsertEmbedUserOptions) (*EmbedUser, error)
	// UpdateEmbedUserDeleted marks an embed user as being deleted, and returns the time of the deletion.
	// It keeps the original time if the embed user is already being deleted.
	UpdateEmbedUserDeleted(ctx context.Context, id string) (time.Time, error)
	// DeleteEmbedUser deletes an embed user that was marked with UpdateEmbedUserDeleted.
	// It fails if the embed user still owns virtual files.
	DeleteEmbedUser(ctx context.Context, id string) error

	FindVirtualFiles(ctx context.Context, projectID, environment string, afterUpdatedOn time.Time, afterPath string, limit int) ([]*VirtualFile, error)
	FindVirtualFile(ctx context.Context, projectID, environment, path string) (*VirtualFile, error)
	// FindVirtualFilesByOwner TODO: pagination
	FindVirtualFilesByOwner(ctx context.Context, projectID, environment, ownerID string) ([]*VirtualFile, error)
	// FindVirtualFilesByEmbedOwner returns the embed user's live virtual files.
	// TODO: pagination
	FindVirtualFilesByEmbedOwner(ctx context.Context, projectID, environment, embedOwnerID string) ([]*VirtualFile, error)
	UpsertVirtualFile(ctx context.Context, opts *InsertVirtualFileOptions) error
	UpdateVirtualFileDeleted(ctx context.Context, projectID, environment, path string) error
	// UpdateVirtualFilesDeletedByEmbedOwner soft-deletes the embed user's virtual files in all environments, and returns the environments that had any.
	UpdateVirtualFilesDeletedByEmbedOwner(ctx context.Context, projectID, embedOwnerID string) (environments []string, err error)
	DeleteExpiredVirtualFiles(ctx context.Context, retention time.Duration) error

	FindAsset(ctx context.Context, id string) (*Asset, error)
	FindUnusedAssets(ctx context.Context, limit int) ([]*Asset, error)
	InsertAsset(ctx context.Context, id string, organizationID, path, ownerID string, public bool) (*Asset, error)
	DeleteAssets(ctx context.Context, ids []string) error

	FindOrganizationIDsWithBilling(ctx context.Context) ([]string, error)
	FindOrganizationIDsWithoutBilling(ctx context.Context) ([]string, error)

	// CountBillingProjectsForOrganization counts the projects which are not hibernated and created before the given time
	CountBillingProjectsForOrganization(ctx context.Context, orgID string, createdBefore time.Time) (int, error)
	FindBillingUsageReportedOn(ctx context.Context) (time.Time, error)
	UpdateBillingUsageReportedOn(ctx context.Context, usageReportedOn time.Time) error

	FindOrganizationForPaymentCustomerID(ctx context.Context, customerID string) (*Organization, error)
	FindOrganizationForBillingCustomerID(ctx context.Context, customerID string) (*Organization, error)

	FindBillingIssuesForOrg(ctx context.Context, orgID string) ([]*BillingIssue, error)
	FindBillingIssueByTypeForOrg(ctx context.Context, orgID string, errorType BillingIssueType) (*BillingIssue, error)
	FindBillingIssueByType(ctx context.Context, errorType BillingIssueType) ([]*BillingIssue, error)
	FindBillingIssueByTypeAndOverdueProcessed(ctx context.Context, errorType BillingIssueType, overdueProcessed bool) ([]*BillingIssue, error)
	UpsertBillingIssue(ctx context.Context, opts *UpsertBillingIssueOptions) (*BillingIssue, error)
	UpdateBillingIssueOverdueAsProcessed(ctx context.Context, id string) error
	DeleteBillingIssue(ctx context.Context, id string) error
	DeleteBillingIssueByTypeForOrg(ctx context.Context, orgID string, errorType BillingIssueType) error

	// FindConnectorOAuthClient returns the client for a connector's OAuth configuration, identified by its hash.
	FindConnectorOAuthClient(ctx context.Context, projectID, connector, configHash string) (*ConnectorOAuthClient, error)
	FindConnectorOAuthClientByID(ctx context.Context, id string) (*ConnectorOAuthClient, error)
	// FindConnectorOAuthClients returns the clients for all OAuth configurations a connector has had, such as before a scope change or on other branches.
	FindConnectorOAuthClients(ctx context.Context, projectID, connector string) ([]*ConnectorOAuthClient, error)
	// FindOrInsertConnectorOAuthClient inserts a client, unless a client for the same connector and configuration hash already exists
	// (for example, because another request inserted one concurrently), in which case it returns the existing client instead.
	FindOrInsertConnectorOAuthClient(ctx context.Context, opts *InsertConnectorOAuthClientOptions) (*ConnectorOAuthClient, error)
	// DeleteConnectorOAuthClient deletes a client and the tokens obtained through it.
	DeleteConnectorOAuthClient(ctx context.Context, id string) error
	// DeleteConnectorOAuthClientsWithoutTokens deletes a connector's clients that hold no tokens, except the client for keepConfigHash.
	DeleteConnectorOAuthClientsWithoutTokens(ctx context.Context, projectID, connector, keepConfigHash string) error
	// AcquireConnectorOAuthTokenLock takes an exclusive lock on a user's token for a client until the current transaction ends.
	// It must be called within a transaction started with NewTx. Reads and writes of the token (refresh, disconnect, a completed authorization)
	// take it first, so they are serialized across all admin processes.
	AcquireConnectorOAuthTokenLock(ctx context.Context, oauthClientID, userID string) error
	FindConnectorOAuthToken(ctx context.Context, oauthClientID, userID string) (*ConnectorOAuthToken, error)
	UpsertConnectorOAuthToken(ctx context.Context, opts *UpsertConnectorOAuthTokenOptions) (*ConnectorOAuthToken, error)
	DeleteConnectorOAuthToken(ctx context.Context, oauthClientID, userID string) error

	FindSlackInstallation(ctx context.Context, id string) (*SlackInstallation, error)
	FindSlackInstallationForOrg(ctx context.Context, orgID string) (*SlackInstallation, error)
	FindSlackInstallationForTeam(ctx context.Context, teamID string) (*SlackInstallation, error)
	// UpsertSlackInstallation creates an organization's installation, or replaces it when the app is installed again.
	// It returns ErrNotUnique if the workspace is connected to another organization.
	// Installing into a different workspace than before deletes the users' connections and threads of the previous workspace.
	UpsertSlackInstallation(ctx context.Context, opts *UpsertSlackInstallationOptions) (*SlackInstallation, error)
	UpdateSlackInstallationEnabled(ctx context.Context, id string, enabled bool) (*SlackInstallation, error)
	// DeleteSlackInstallation deletes an installation with the users' connections and threads.
	DeleteSlackInstallation(ctx context.Context, id string) error

	FindSlackUserLink(ctx context.Context, installationID, slackUserID string) (*SlackUserLink, error)
	CountSlackUserLinks(ctx context.Context, installationID string) (int, error)
	// UpsertSlackUserLink connects a Slack user to a Rill user. Connecting to another Rill user clears the default project.
	UpsertSlackUserLink(ctx context.Context, opts *UpsertSlackUserLinkOptions) (*SlackUserLink, error)
	UpdateSlackUserLinkDefaultProject(ctx context.Context, installationID, slackUserID string, projectID *string) (*SlackUserLink, error)
	DeleteSlackUserLink(ctx context.Context, installationID, slackUserID string) error

	FindSlackChannel(ctx context.Context, installationID, channelID string) (*SlackChannel, error)
	// UpsertSlackChannel connects a channel to a project, or changes the project it's connected to.
	UpsertSlackChannel(ctx context.Context, opts *UpsertSlackChannelOptions) (*SlackChannel, error)
	DeleteSlackChannel(ctx context.Context, installationID, channelID string) error

	FindSlackThread(ctx context.Context, installationID, channelID, threadTS, userID string) (*SlackThread, error)
	// AcquireSlackThread creates a thread for a user, or takes an existing one, and marks it busy until opts.BusyUntil.
	// It returns ok=false without changes if another answer in the thread is still in progress.
	// The project of an existing thread is kept.
	AcquireSlackThread(ctx context.Context, opts *AcquireSlackThreadOptions) (thread *SlackThread, ok bool, err error)
	// ReleaseSlackThread marks a thread as no longer busy and records its conversation ID if it's not empty.
	ReleaseSlackThread(ctx context.Context, id, conversationID string) error

	FindProjectVariables(ctx context.Context, projectID string, environment *string) ([]*ProjectVariable, error)
	UpsertProjectVariable(ctx context.Context, projectID, environment string, vars map[string]string, userID string) ([]*ProjectVariable, error)
	DeleteProjectVariables(ctx context.Context, projectID, environment string, vars []string) error

	FindProvisionerResourcesForDeployment(ctx context.Context, deploymentID string) ([]*ProvisionerResource, error)
	FindProvisionerResourceByTypeAndName(ctx context.Context, deploymentID, typ, name string) (*ProvisionerResource, error)
	InsertProvisionerResource(ctx context.Context, opts *InsertProvisionerResourceOptions) (*ProvisionerResource, error)
	UpdateProvisionerResource(ctx context.Context, id string, opts *UpdateProvisionerResourceOptions) (*ProvisionerResource, error)
	DeleteProvisionerResource(ctx context.Context, id string) error

	FindManagedGitRepos(ctx context.Context, afterRemote string, limit int) ([]*ManagedGitRepo, error)
	FindManagedGitRepo(ctx context.Context, remote string) (*ManagedGitRepo, error)
	FindUnusedManagedGitRepos(ctx context.Context, limit int) ([]*ManagedGitRepo, error)
	CountManagedGitRepos(ctx context.Context, orgID string) (int, error)
	InsertManagedGitRepo(ctx context.Context, opts *InsertManagedGitRepoOptions) (*ManagedGitRepo, error)
	DeleteManagedGitRepos(ctx context.Context, ids []string) error

	FindGitRepoTransfer(ctx context.Context, remote string) (*GitRepoTransfer, error)
	InsertGitRepoTransfer(ctx context.Context, fromRemote, toRemote string) (*GitRepoTransfer, error)
}

// Tx represents a database transaction. It can only be used to commit and rollback transactions.
// Actual database calls should be made by passing the ctx returned from DB.NewTx to functions on the DB.
//
// If the Tx was acquired with allowNested=true, it may be a no-op that defers commit/rollback to the parent transaction.
type Tx interface {
	// Commit commits the transaction
	Commit() error
	// Rollback discards the transaction *unless* it has already been committed.
	// It does nothing if Commit has already been called.
	// This means that a call to Rollback should almost always be defer'ed right after a call to NewTx.
	Rollback() error
}

// Organization represents a tenant.
type Organization struct {
	ID                                  string
	Name                                string
	DisplayName                         string `db:"display_name"`
	Description                         string
	LogoAssetID                         *string   `db:"logo_asset_id"`
	LogoDarkAssetID                     *string   `db:"logo_dark_asset_id"`
	FaviconAssetID                      *string   `db:"favicon_asset_id"`
	ThumbnailAssetID                    *string   `db:"thumbnail_asset_id"`
	CustomDomain                        string    `db:"custom_domain"`
	DefaultProjectRoleID                *string   `db:"default_project_role_id"`
	DisableProjectDomainAccess          bool      `db:"disable_project_domain_access"`
	DefaultProvisioner                  string    `db:"default_provisioner"`
	CreatedOn                           time.Time `db:"created_on"`
	UpdatedOn                           time.Time `db:"updated_on"`
	QuotaProjects                       int       `db:"quota_projects"`
	QuotaDeployments                    int       `db:"quota_deployments"`
	QuotaSlotsTotal                     int       `db:"quota_slots_total"`
	QuotaSlotsPerDeployment             int       `db:"quota_slots_per_deployment"`
	QuotaOutstandingInvites             int       `db:"quota_outstanding_invites"`
	QuotaStorageLimitBytesPerDeployment int64     `db:"quota_storage_limit_bytes_per_deployment"`
	QuotaSeats                          int       `db:"quota_seats"`
	BillingCustomerID                   string    `db:"billing_customer_id"`
	PaymentCustomerID                   string    `db:"payment_customer_id"`
	BillingEmail                        string    `db:"billing_email"`
	BillingPlanName                     *string   `db:"billing_plan_name"`
	BillingPlanDisplayName              *string   `db:"billing_plan_display_name"`
	CreatedByUserID                     *string   `db:"created_by_user_id"`
}

// InsertOrganizationOptions defines options for inserting a new org
type InsertOrganizationOptions struct {
	Name                                string `validate:"min=2,max=40,slug"`
	DisplayName                         string
	Description                         string
	LogoAssetID                         *string
	LogoDarkAssetID                     *string
	FaviconAssetID                      *string
	ThumbnailAssetID                    *string
	CustomDomain                        string `validate:"omitempty,fqdn"`
	DefaultProjectRoleID                *string
	DefaultProvisioner                  string
	QuotaProjects                       int
	QuotaDeployments                    int
	QuotaSlotsTotal                     int
	QuotaSlotsPerDeployment             int
	QuotaOutstandingInvites             int
	QuotaStorageLimitBytesPerDeployment int64
	QuotaSeats                          int
	BillingCustomerID                   string
	PaymentCustomerID                   string
	BillingEmail                        string
	CreatedByUserID                     *string
}

// UpdateOrganizationOptions defines options for updating an existing org.
// Unlike the other fields, DisableProjectDomainAccess is left unchanged when nil,
// so a caller working from an earlier read of the org can't undo a concurrent change to it.
type UpdateOrganizationOptions struct {
	Name                                string `validate:"min=2,max=40,slug"`
	DisplayName                         string
	Description                         string
	LogoAssetID                         *string
	LogoDarkAssetID                     *string
	FaviconAssetID                      *string
	ThumbnailAssetID                    *string
	CustomDomain                        string `validate:"omitempty,fqdn"`
	DefaultProjectRoleID                *string
	DisableProjectDomainAccess          *bool
	DefaultProvisioner                  string
	QuotaProjects                       int
	QuotaDeployments                    int
	QuotaSlotsTotal                     int
	QuotaSlotsPerDeployment             int
	QuotaOutstandingInvites             int
	QuotaStorageLimitBytesPerDeployment int64
	QuotaSeats                          int
	BillingCustomerID                   string
	PaymentCustomerID                   string
	BillingEmail                        string
	BillingPlanName                     *string
	BillingPlanDisplayName              *string
	CreatedByUserID                     *string
}

// Project represents one Git connection.
// Projects belong to an organization.
type Project struct {
	ID string
	// OrganizationID is the ID of the organization that owns this project.
	OrganizationID string `db:"org_id"`
	// Name is a slug for the project that is unique within the organization.
	Name string
	// Description is a human-readable description of the project.
	Description string
	// Tags are user-defined labels for organizing projects, such as "prod" or "sandbox".
	// They are normalized (see NormalizeProjectTags) and, unlike Annotations, do not propagate to deployments.
	Tags []string `db:"tags"`
	// Public indicates if the project is publicly accessible to anyone with the link.
	Public bool
	// CreatedByUserID is the ID of the user that created this project (if any).
	CreatedByUserID *string `db:"created_by_user_id"`
	// DirectoryName is the most recently observed local directory name for the project's files.
	// It is NOT user-facing configuration and does not relate to how files are found in the archive or Git repository.
	// It is tracked only as internal metadata and used for fuzzy matching local files to cloud projects.
	DirectoryName string `db:"directory_name"`
	// Provisioner is the provisioner to use for deploying the project's runtimes.
	Provisioner string
	// ArchiveAssetID references a tarball archive of project files to serve.
	// It is used for non-Git connected projects. It is a foreign key to the assets table.
	// If it is set, all the Git(hub)-related fields should be empty.
	ArchiveAssetID *string `db:"archive_asset_id"`
	// GitRemote is the URL of the GitHub repository for this project.
	// It should be a regular `https://github.com/account/repo` URL, not a remote ending in `.git`.
	// It is set for Github-connected projects.
	// If it is set, ArchiveAssetID should be empty.
	GitRemote *string `db:"git_remote"`
	// GithubInstallationID is the Github installation ID for the repository in GithubURL.
	GithubInstallationID *int64 `db:"github_installation_id"`
	// GithubRepoID is the Github ID for the repository in Github.
	GithubRepoID *int64 `db:"github_repo_id"`
	// ManagedGitRepoID refers to the ID of the managed git repository.
	// It is set when the project is connected to a managed git repository.
	ManagedGitRepoID *string `db:"managed_git_repo_id"`
	// Subpath is an optional subpath for the project files within the Git repository.
	// It enables Rill files to be stored in a monorepo.
	Subpath string `db:"subpath"`
	// ProdVersion is the runtime version to use for the production deployment.
	ProdVersion string `db:"prod_version"`
	// PrimaryBranch is the Git branch to use for the primary production deployment for Git-connected projects.
	PrimaryBranch string `db:"primary_branch"`
	// Deprecated: See the ProjectVariable type instead.
	ProdVariables map[string]string `db:"prod_variables"`
	// Deprecated: See the ProjectVariable type instead.
	ProdVariablesEncryptionKeyID string `db:"prod_variables_encryption_key_id"`
	// ProdSlots is the number of slots to use for the production deployment.
	// Slots are a virtual unit of compute, memory and disk resources.
	ProdSlots int `db:"prod_slots"`
	// ProdTTLSeconds is the time-to-live for the production deployment.
	// If the project has not been accessed in this time, its deployment(s) will be hibernated.
	ProdTTLSeconds *int64 `db:"prod_ttl_seconds"`
	// PrimaryDeploymentID is the ID of the current primary deployment.
	PrimaryDeploymentID *string `db:"primary_deployment_id"`
	// DevSlots is the number of slots to use for dev deployments.
	DevSlots int `db:"dev_slots"`
	// DevTTLSeconds is the time-to-live for dev deployments.
	DevTTLSeconds int64 `db:"dev_ttl_seconds"`
	// OverrideDiskGB, if set, overrides the disk size in GB that would otherwise be derived from the slot count.
	// It applies to both production and dev deployments.
	OverrideDiskGB *int64 `db:"override_disk_gb"`
	// Annotations are internally configured key-value metadata about the project.
	// They propagate to the project's deployments and telemetry.
	Annotations map[string]string `db:"annotations"`
	// CreatedOn is the time the project was created.
	CreatedOn time.Time `db:"created_on"`
	// UpdatedOn is the time the project was last updated.
	UpdatedOn time.Time `db:"updated_on"`
}

// InsertProjectOptions defines options for inserting a new Project.
type InsertProjectOptions struct {
	OrganizationID       string `validate:"required"`
	Name                 string `validate:"min=1,max=40,slug"`
	Description          string
	Tags                 []string
	Public               bool
	CreatedByUserID      *string
	DirectoryName        string
	Provisioner          string
	ArchiveAssetID       *string
	GitRemote            *string `validate:"omitempty,http_url,endswith=.git"`
	GithubInstallationID *int64  `validate:"omitempty,ne=0"`
	GithubRepoID         *int64
	ManagedGitRepoID     *string
	Subpath              string
	ProdVersion          string
	PrimaryBranch        string
	ProdSlots            int
	ProdTTLSeconds       *int64
	DevSlots             int
	DevTTLSeconds        int64
	OverrideDiskGB       *int64
}

// UpdateProjectOptions defines options for updating a Project.
type UpdateProjectOptions struct {
	Name                 string `validate:"min=1,max=40,slug"`
	Description          string
	Public               bool
	DirectoryName        string
	Provisioner          string
	ArchiveAssetID       *string
	GitRemote            *string `validate:"omitempty,http_url,endswith=.git"`
	GithubInstallationID *int64  `validate:"omitempty,ne=0"`
	GithubRepoID         *int64
	ManagedGitRepoID     *string
	Subpath              string
	ProdVersion          string
	PrimaryBranch        string
	PrimaryDeploymentID  *string
	ProdSlots            int
	ProdTTLSeconds       *int64
	DevSlots             int
	DevTTLSeconds        int64
	OverrideDiskGB       *int64
	Annotations          map[string]string
}

// DeploymentStatus is an enum representing the state of a deployment
type DeploymentStatus int

const (
	DeploymentStatusUnspecified DeploymentStatus = 0
	DeploymentStatusPending     DeploymentStatus = 1
	DeploymentStatusRunning     DeploymentStatus = 2
	DeploymentStatusErrored     DeploymentStatus = 4
	DeploymentStatusStopped     DeploymentStatus = 5
	DeploymentStatusUpdating    DeploymentStatus = 6
	DeploymentStatusStopping    DeploymentStatus = 7
	DeploymentStatusDeleting    DeploymentStatus = 8
	DeploymentStatusDeleted     DeploymentStatus = 9
)

func (d DeploymentStatus) String() string {
	switch d {
	case DeploymentStatusPending:
		return "Pending"
	case DeploymentStatusRunning:
		return "Running"
	case DeploymentStatusErrored:
		return "Errored"
	case DeploymentStatusStopped:
		return "Stopped"
	case DeploymentStatusUpdating:
		return "Updating"
	case DeploymentStatusStopping:
		return "Stopping"
	case DeploymentStatusDeleting:
		return "Deleting"
	case DeploymentStatusDeleted:
		return "Deleted"
	default:
		return "Unspecified"
	}
}

// Deployment is a single deployment of a git branch.
// Deployments belong to a project.
type Deployment struct {
	ID                     string           `db:"id"`
	ProjectID              string           `db:"project_id"`
	OwnerUserID            *string          `db:"owner_user_id"`
	Environment            string           `db:"environment"`
	Branch                 string           `db:"branch"`
	Editable               bool             `db:"editable"`
	RuntimeHost            string           `db:"runtime_host"`
	RuntimeInstanceID      string           `db:"runtime_instance_id"`
	RuntimeAudience        string           `db:"runtime_audience"`
	Status                 DeploymentStatus `db:"status"`
	DesiredStatus          DeploymentStatus `db:"desired_status"`
	StatusMessage          string           `db:"status_message"`
	CreatedOn              time.Time        `db:"created_on"`
	UpdatedOn              time.Time        `db:"updated_on"`
	UsedOn                 time.Time        `db:"used_on"`
	DesiredStatusUpdatedOn time.Time        `db:"desired_status_updated_on"`
}

// InsertDeploymentOptions defines options for inserting a new Deployment.
type InsertDeploymentOptions struct {
	ProjectID         string
	OwnerUserID       *string
	Environment       string
	Branch            string
	Editable          bool
	RuntimeHost       string
	RuntimeInstanceID string
	RuntimeAudience   string
	Status            DeploymentStatus
	StatusMessage     string
	DesiredStatus     DeploymentStatus
}

type UpdateDeploymentUnsafeOptions struct {
	RuntimeHost       string
	RuntimeInstanceID string
	RuntimeAudience   string
	Status            DeploymentStatus
	StatusMessage     string
}

type UpdateDeploymentSafeOptions struct {
	DesiredStatus DeploymentStatus
	Branch        string
}

// StaticRuntimeSlotsUsed is the number of slots currently assigned to a runtime host.
type StaticRuntimeSlotsUsed struct {
	Host  string `db:"host"`
	Slots int    `db:"slots"`
}

// User is a person registered in Rill.
// Users may belong to multiple organizations and projects.
type User struct {
	ID                    string
	Email                 string
	DisplayName           string     `db:"display_name"`
	PhotoURL              string     `db:"photo_url"`
	GithubUsername        string     `db:"github_username"`
	GithubToken           string     `db:"github_token"`
	GithubTokenExpiresOn  *time.Time `db:"github_token_expires_on"`
	GithubRefreshToken    string     `db:"github_refresh_token"`
	CreatedOn             time.Time  `db:"created_on"`
	UpdatedOn             time.Time  `db:"updated_on"`
	ActiveOn              time.Time  `db:"active_on"`
	QuotaSingleuserOrgs   int        `db:"quota_singleuser_orgs"`
	QuotaTrialOrgs        int        `db:"quota_trial_orgs"`
	CurrentTrialOrgsCount int        `db:"current_trial_orgs_count"`
	PreferenceTimeZone    string     `db:"preference_time_zone"`
	Superuser             bool       `db:"superuser"`
}

// InsertUserOptions defines options for inserting a new user
type InsertUserOptions struct {
	Email               string `validate:"email"`
	DisplayName         string
	PhotoURL            string
	QuotaSingleuserOrgs int
	QuotaTrialOrgs      int
	Superuser           bool
}

// UpdateUserOptions defines options for updating an existing user
type UpdateUserOptions struct {
	DisplayName          string
	PhotoURL             string
	GithubUsername       string
	GithubToken          string
	GithubTokenExpiresOn *time.Time
	GithubRefreshToken   string
	QuotaSingleuserOrgs  int
	QuotaTrialOrgs       int
	PreferenceTimeZone   string
}

// Service represents a service account.
// Service accounts may belong to single organization
type Service struct {
	ID         string
	OrgID      string `db:"org_id"`
	Name       string
	Attributes map[string]any `db:"attributes"`
	CreatedOn  time.Time      `db:"created_on"`
	UpdatedOn  time.Time      `db:"updated_on"`
	ActiveOn   time.Time      `db:"active_on"`
}

// InsertServiceOptions defines options for inserting a new service
type InsertServiceOptions struct {
	OrgID      string
	Name       string `validate:"min=1,max=40,slug"`
	Attributes map[string]any
}

// UpdateServiceOptions defines options for updating an existing service
type UpdateServiceOptions struct {
	Name       string `validate:"min=1,max=40,slug"`
	Attributes map[string]any
}

// Usergroup represents a group of org members
type Usergroup struct {
	ID          string    `db:"id"`
	OrgID       string    `db:"org_id"`
	Name        string    `db:"name"`
	Managed     bool      `db:"managed"`
	Description string    `db:"description"`
	CreatedOn   time.Time `db:"created_on"`
	UpdatedOn   time.Time `db:"updated_on"`
}

// UsergroupAdminRoles are the admin roles that a usergroup gives its members.
type UsergroupAdminRoles struct {
	// OrgAdmin is true if the group has an admin role on its org.
	OrgAdmin bool
	// ProjectIDs are the IDs of the projects where the group has an admin role.
	ProjectIDs []string
}

// InsertUsergroupOptions defines options for inserting a new usergroup
type InsertUsergroupOptions struct {
	OrgID   string
	Name    string `validate:"min=1,max=40,slug"`
	Managed bool
}

// Hard-coded managed usergroup names.
// These are created and managed automatically by the system.
// They will have managed==true and should not be editable by users.
const (
	UsergroupNameAutogroupUsers   = "autogroup:users"   // Everyone in the org
	UsergroupNameAutogroupMembers = "autogroup:members" // Everyone in the org who is not a guest
	UsergroupNameAutogroupGuests  = "autogroup:guests"  // Everyone in the org who is a guest
)

// UserAuthToken is a persistent API token for a user.
type UserAuthToken struct {
	ID                    string
	SecretHash            []byte     `db:"secret_hash"`
	UserID                string     `db:"user_id"`
	DisplayName           string     `db:"display_name"`
	AuthClientID          *string    `db:"auth_client_id"`
	AuthClientDisplayName *string    `db:"auth_client_display_name"`
	RepresentingUserID    *string    `db:"representing_user_id"`
	Refresh               bool       `db:"refresh"`
	Nonce                 bool       `db:"nonce"`
	CreatedOn             time.Time  `db:"created_on"`
	ExpiresOn             *time.Time `db:"expires_on"`
	UsedOn                time.Time  `db:"used_on"`
}

// InsertUserAuthTokenOptions defines options for creating a UserAuthToken.
type InsertUserAuthTokenOptions struct {
	ID                 string
	SecretHash         []byte
	UserID             string
	DisplayName        string
	AuthClientID       *string
	RepresentingUserID *string
	Refresh            bool // indicates if its refresh token
	Nonce              bool // indicates if its a login nonce token, which can only be exchanged for a browser session
	ExpiresOn          *time.Time
}

// ServiceAuthToken is a persistent API token for an external (tenant managed) service.
type ServiceAuthToken struct {
	ID         string
	SecretHash []byte     `db:"secret_hash"`
	ServiceID  string     `db:"service_id"`
	CreatedOn  time.Time  `db:"created_on"`
	ExpiresOn  *time.Time `db:"expires_on"`
	UsedOn     time.Time  `db:"used_on"`
}

// InsertServiceAuthTokenOptions defines options for creating a ServiceAuthToken.
type InsertServiceAuthTokenOptions struct {
	ID         string
	SecretHash []byte
	ServiceID  string
	ExpiresOn  *time.Time
}

// DeploymentAuthToken is a persistent API token for a deployment.
type DeploymentAuthToken struct {
	ID           string
	SecretHash   []byte     `db:"secret_hash"`
	DeploymentID string     `db:"deployment_id"`
	CreatedOn    time.Time  `db:"created_on"`
	ExpiresOn    *time.Time `db:"expires_on"`
	UsedOn       time.Time  `db:"used_on"`
}

// InsertDeploymentAuthTokenOptions defines options for creating a DeploymentAuthToken.
type InsertDeploymentAuthTokenOptions struct {
	ID           string
	SecretHash   []byte
	DeploymentID string
	ExpiresOn    *time.Time
}

// MagicAuthToken is a persistent API token for accessing a specific (filtered) resource in a project.
type MagicAuthToken struct {
	ID                     string
	SecretHash             []byte            `db:"secret_hash"`
	Secret                 []byte            `db:"secret"`
	SecretEncryptionKeyID  string            `db:"secret_encryption_key_id"`
	PasswordHash           []byte            `db:"password_hash"` // nil if the token is not password-protected
	ProjectID              string            `db:"project_id"`
	CreatedOn              time.Time         `db:"created_on"`
	ExpiresOn              *time.Time        `db:"expires_on"`
	UsedOn                 time.Time         `db:"used_on"`
	CreatedByUserID        *string           `db:"created_by_user_id"`
	Attributes             map[string]any    `db:"attributes"`
	MetricsViewFilterJSONs map[string]string `db:"metrics_view_filter_jsons"`
	Fields                 []string          `db:"fields"`
	State                  string            `db:"state"`
	DisplayName            string            `db:"display_name"`
	Internal               bool              `db:"internal"`
	Resources              []ResourceName    `db:"resources"`
}

type ResourceName struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

// MagicAuthTokenWithUser is a MagicAuthToken with additional information about the user who created it.
type MagicAuthTokenWithUser struct {
	*MagicAuthToken
	CreatedByUserEmail string `db:"created_by_user_email"`
}

// InsertMagicAuthTokenOptions defines options for creating a MagicAuthToken.
type InsertMagicAuthTokenOptions struct {
	ID                     string
	SecretHash             []byte
	Secret                 []byte
	PasswordHash           []byte
	ProjectID              string `validate:"required"`
	ExpiresOn              *time.Time
	CreatedByUserID        *string
	Attributes             map[string]any
	Resources              []ResourceName
	MetricsViewFilterJSONs map[string]string
	Fields                 []string
	State                  string
	DisplayName            string
	Internal               bool
}

// UpdateMagicAuthTokenOptions defines options for updating a MagicAuthToken.
// It replaces all the fields it contains, so callers should populate unchanged fields from the current token.
type UpdateMagicAuthTokenOptions struct {
	DisplayName  string
	PasswordHash []byte
}

// MagicAuthTokenSession is a short-lived token issued after a password-protected MagicAuthToken has been unlocked with its password.
// It grants the same access as the MagicAuthToken it belongs to.
type MagicAuthTokenSession struct {
	ID               string
	SecretHash       []byte    `db:"secret_hash"`
	MagicAuthTokenID string    `db:"magic_auth_token_id"`
	CreatedOn        time.Time `db:"created_on"`
	ExpiresOn        time.Time `db:"expires_on"`
}

// InsertMagicAuthTokenSessionOptions defines options for creating a MagicAuthTokenSession.
type InsertMagicAuthTokenSessionOptions struct {
	ID               string
	SecretHash       []byte
	MagicAuthTokenID string `validate:"required"`
	ExpiresOn        time.Time
}

type NotificationToken struct {
	ID               string
	ResourceKind     string `db:"resource_kind"`
	ResourceName     string `db:"resource_name"`
	RecipientEmail   string `db:"recipient_email"`
	MagicAuthTokenID string `db:"magic_auth_token_id"`
}

type NotificationTokenWithSecret struct {
	ID                   string
	ResourceKind         string `db:"resource_kind"`
	ResourceName         string `db:"resource_name"`
	RecipientEmail       string `db:"recipient_email"`
	MagicAuthTokenID     string `db:"magic_auth_token_id"`
	MagicAuthTokenSecret []byte `db:"magic_auth_token_secret"`
}

type InsertNotificationTokenOptions struct {
	ResourceKind     string
	ResourceName     string
	RecipientEmail   string
	MagicAuthTokenID string
}

// AuthClient is a client that requests and consumes auth tokens.
type AuthClient struct {
	ID           string
	DisplayName  string    `db:"display_name"`
	Scope        string    `db:"scope"`
	GrantTypes   []string  `db:"grant_types"`
	RedirectURIs []string  `db:"redirect_uris"`
	UsedOn       time.Time `db:"used_on"`
	CreatedOn    time.Time `db:"created_on"`
	UpdatedOn    time.Time `db:"updated_on"`
}

// Hard-coded auth client IDs (created in the migrations).
const (
	AuthClientIDRillWeb      = "12345678-0000-0000-0000-000000000001"
	AuthClientIDRillCLI      = "12345678-0000-0000-0000-000000000002"
	AuthClientIDRillSupport  = "12345678-0000-0000-0000-000000000003"
	AuthClientIDRillWebLocal = "12345678-0000-0000-0000-000000000004"
	AuthClientIDRillManual   = "12345678-0000-0000-0000-000000000005"
)

// DeviceAuthCodeState is an enum representing the approval state of a DeviceAuthCode
type DeviceAuthCodeState int

const (
	DeviceAuthCodeStatePending  DeviceAuthCodeState = 0
	DeviceAuthCodeStateApproved DeviceAuthCodeState = 1
	DeviceAuthCodeStateRejected DeviceAuthCodeState = 2
)

// DeviceAuthCode represents a user authentication code as part of the OAuth2 Device Authorization flow.
// They're currently used for authenticating users in the CLI.
type DeviceAuthCode struct {
	ID            string              `db:"id"`
	DeviceCode    string              `db:"device_code"`
	UserCode      string              `db:"user_code"`
	Expiry        time.Time           `db:"expires_on"`
	ApprovalState DeviceAuthCodeState `db:"approval_state"`
	ClientID      string              `db:"client_id"`
	UserID        *string             `db:"user_id"`
	CreatedOn     time.Time           `db:"created_on"`
	UpdatedOn     time.Time           `db:"updated_on"`
}

// AuthorizationCode represents an authorization code used for OAuth2 PKCE auth flow.
type AuthorizationCode struct {
	ID                  string    `db:"id"`
	Code                string    `db:"code"`
	UserID              string    `db:"user_id"`
	ClientID            string    `db:"client_id"`
	RedirectURI         string    `db:"redirect_uri"`
	CodeChallenge       string    `db:"code_challenge"`
	CodeChallengeMethod string    `db:"code_challenge_method"`
	Expiration          time.Time `db:"expires_on"`
	CreatedOn           time.Time `db:"created_on"`
	UpdatedOn           time.Time `db:"updated_on"`
}

// AuthorizationRequest is an OAuth2 authorization request that waits for the user to approve the client before an AuthorizationCode is issued.
type AuthorizationRequest struct {
	ID                  string    `db:"id"`
	UserID              string    `db:"user_id"`
	ClientID            string    `db:"client_id"`
	RedirectURI         string    `db:"redirect_uri"`
	CodeChallenge       string    `db:"code_challenge"`
	CodeChallengeMethod string    `db:"code_challenge_method"`
	State               string    `db:"state"`
	ExpiresOn           time.Time `db:"expires_on"`
	CreatedOn           time.Time `db:"created_on"`
}

// InsertAuthorizationRequestOptions defines options for inserting a new AuthorizationRequest.
type InsertAuthorizationRequestOptions struct {
	UserID              string
	ClientID            string
	RedirectURI         string
	CodeChallenge       string
	CodeChallengeMethod string
	State               string
	ExpiresOn           time.Time
}

// Constants for known role names (created in migrations).
const (
	OrganizationRoleNameAdmin  = "admin"
	OrganizationRoleNameEditor = "editor"
	OrganizationRoleNameViewer = "viewer"
	OrganizationRoleNameGuest  = "guest"
	ProjectRoleNameAdmin       = "admin"
	ProjectRoleNameEditor      = "editor"
	ProjectRoleNameViewer      = "viewer"
)

// OrganizationRole represents roles for orgs.
type OrganizationRole struct {
	ID               string
	Name             string
	Admin            bool `db:"admin"`
	Guest            bool `db:"guest"`
	ReadOrg          bool `db:"read_org"`
	ManageOrg        bool `db:"manage_org"`
	ReadProjects     bool `db:"read_projects"`
	CreateProjects   bool `db:"create_projects"`
	ManageProjects   bool `db:"manage_projects"`
	ReadOrgMembers   bool `db:"read_org_members"`
	ManageOrgMembers bool `db:"manage_org_members"`
	ManageOrgAdmins  bool `db:"manage_org_admins"`
}

// ProjectRole represents roles for projects.
type ProjectRole struct {
	ID                         string
	Name                       string
	Admin                      bool `db:"admin"`
	ReadProject                bool `db:"read_project"`
	ManageProject              bool `db:"manage_project"`
	ReadProd                   bool `db:"read_prod"`
	ReadProdStatus             bool `db:"read_prod_status"`
	ManageProd                 bool `db:"manage_prod"`
	ReadDev                    bool `db:"read_dev"`
	ReadDevStatus              bool `db:"read_dev_status"`
	ManageDev                  bool `db:"manage_dev"`
	ReadProvisionerResources   bool `db:"read_provisioner_resources"`
	ManageProvisionerResources bool `db:"manage_provisioner_resources"`
	ReadProjectMembers         bool `db:"read_project_members"`
	ManageProjectMembers       bool `db:"manage_project_members"`
	ManageProjectAdmins        bool `db:"manage_project_admins"`
	CreateMagicAuthTokens      bool `db:"create_magic_auth_tokens"`
	ManageMagicAuthTokens      bool `db:"manage_magic_auth_tokens"`
	CreateReports              bool `db:"create_reports"`
	ManageReports              bool `db:"manage_reports"`
	CreateAlerts               bool `db:"create_alerts"`
	ManageAlerts               bool `db:"manage_alerts"`
	CreateBookmarks            bool `db:"create_bookmarks"`
	ManageBookmarks            bool `db:"manage_bookmarks"`
}

// UserProjectRole represents a user's project role plus resource scoping metadata.
type UserProjectRole struct {
	Role              *ProjectRole
	Resources         []ResourceName
	RestrictResources bool
}

// OrganizationMemberUser is a convenience type used for display-friendly representation of an org member
type OrganizationMemberUser struct {
	ID              string
	Email           string
	DisplayName     string         `db:"display_name"`
	PhotoURL        string         `db:"photo_url"`
	RoleName        string         `db:"role_name"`
	Attributes      map[string]any `db:"attributes"`
	ProjectsCount   int            `db:"projects_count"`
	UsergroupsCount int            `db:"usergroups_count"`
	CreatedOn       time.Time      `db:"created_on"`
	UpdatedOn       time.Time      `db:"updated_on"`
}

// ProjectMemberUser is a convenience type used for display-friendly representation of a project member
type ProjectMemberUser struct {
	ID                string
	Email             string
	DisplayName       string `db:"display_name"`
	PhotoURL          string `db:"photo_url"`
	RoleName          string `db:"role_name"`
	OrgRoleName       string `db:"org_role_name"`
	RestrictResources bool   `db:"restrict_resources"` // determines if the Resources field limits access; when false resources are ignored.
	Resources         []ResourceName
	CreatedOn         time.Time `db:"created_on"`
	UpdatedOn         time.Time `db:"updated_on"`
}

// UsergroupMemberUser is a convenience type used for display-friendly representation of a usergroup member
type UsergroupMemberUser struct {
	ID          string
	Email       string
	DisplayName string `db:"display_name"`
	PhotoURL    string `db:"photo_url"`
	// PendingAcceptance is true for users who have been invited to the group but have not signed up yet.
	// For pending members, ID, DisplayName and PhotoURL are empty.
	PendingAcceptance bool      `db:"pending_acceptance"`
	RoleName          string    `db:"name"`
	CreatedOn         time.Time `db:"created_on"`
	UpdatedOn         time.Time `db:"updated_on"`
}

// MemberUsergroup is a convenience type used for display-friendly representation of an org or project member that is a usergroup.
type MemberUsergroup struct {
	ID                string `db:"id"`
	Name              string `db:"name"`
	Managed           bool   `db:"managed"`
	RoleName          string `db:"role_name"`
	UsersCount        int    `db:"users_count"`
	RestrictResources bool   `db:"restrict_resources"` // determines if the Resources field limits access; when false resources are ignored.
	Resources         []ResourceName
	CreatedOn         time.Time `db:"created_on"`
	UpdatedOn         time.Time `db:"updated_on"`
}

// OrganizationInvite represents an outstanding invitation to join an org.
type OrganizationInvite struct {
	ID              string
	Email           string
	OrgID           string         `db:"org_id"`
	OrgRoleID       string         `db:"org_role_id"`
	UsergroupIDs    []string       `db:"usergroup_ids"`
	Attributes      map[string]any `db:"attributes"`
	InvitedByUserID *string        `db:"invited_by_user_id"`
	CreatedOn       time.Time      `db:"created_on"`
}

// OrganizationInviteWithRole is a convenience type used for display-friendly representation of an OrganizationInvite.
type OrganizationInviteWithRole struct {
	ID         string
	Email      string
	RoleName   string         `db:"role_name"`
	Usergroups []string       `db:"usergroups"` // Names of the user groups the user will be added to on acceptance
	Attributes map[string]any `db:"attributes"`
	InvitedBy  *string        `db:"invited_by"`
}

// ProjectInvite represents an outstanding invitation to join a project.
// A ProjectInvite must have a corresponding OrganizationInvite.
type ProjectInvite struct {
	ID                string
	Email             string
	OrgInviteID       string  `db:"org_invite_id"`
	ProjectID         string  `db:"project_id"`
	ProjectRoleID     string  `db:"project_role_id"`
	InvitedByUserID   *string `db:"invited_by_user_id"`
	RestrictResources bool    `db:"restrict_resources"`
	Resources         []ResourceName
	CreatedOn         time.Time `db:"created_on"`
}

// ProjectInviteWithRole is a convenience type used for display-friendly representation of a ProjectInvite.
type ProjectInviteWithRole struct {
	ID                string
	Email             string
	RoleName          string  `db:"role_name"`
	OrgRoleName       string  `db:"org_role_name"`
	InvitedBy         *string `db:"invited_by"`
	RestrictResources bool    `db:"restrict_resources"`
	Resources         []ResourceName
}

type ProjectsQuotaUsage struct {
	Projects    int `db:"projects"`
	Deployments int `db:"deployments"`
	Slots       int `db:"slots"`
}

type OrganizationWhitelistedDomain struct {
	ID        string
	OrgID     string `db:"org_id"`
	OrgRoleID string `db:"org_role_id"`
	Domain    string
	CreatedOn time.Time `db:"created_on"`
	UpdatedOn time.Time `db:"updated_on"`
}

type InsertOrganizationWhitelistedDomainOptions struct {
	OrgID     string `validate:"required"`
	OrgRoleID string `validate:"required"`
	Domain    string `validate:"fqdn"`
}

// OrganizationWhitelistedDomainWithJoinedRoleNames convenience type used for display-friendly representation of an OrganizationWhitelistedDomain.
type OrganizationWhitelistedDomainWithJoinedRoleNames struct {
	Domain   string
	RoleName string `db:"name"`
}

type ProjectWhitelistedDomain struct {
	ID            string
	ProjectID     string `db:"project_id"`
	ProjectRoleID string `db:"project_role_id"`
	Domain        string
	CreatedOn     time.Time `db:"created_on"`
	UpdatedOn     time.Time `db:"updated_on"`
}

type InsertProjectWhitelistedDomainOptions struct {
	ProjectID     string `validate:"required"`
	ProjectRoleID string `validate:"required"`
	Domain        string `validate:"fqdn"`
}

type ProjectWhitelistedDomainWithJoinedRoleNames struct {
	Domain   string
	RoleName string `db:"name"`
}

type InsertOrganizationInviteOptions struct {
	Email        string `validate:"email"`
	InviterID    string
	OrgID        string `validate:"required"`
	RoleID       string `validate:"required"`
	UsergroupIDs []string
	Attributes   map[string]any
}

type InsertProjectInviteOptions struct {
	Email             string `validate:"email"`
	OrgInviteID       string `validate:"required"`
	ProjectID         string `validate:"required"`
	RoleID            string `validate:"required"`
	InviterID         string
	RestrictResources bool
	Resources         []ResourceName
}

type ProjectAccessRequest struct {
	ID        string
	UserID    string    `db:"user_id"`
	ProjectID string    `db:"project_id"`
	CreatedOn time.Time `db:"created_on"`
}

type InsertProjectAccessRequestOptions struct {
	UserID    string `validate:"required"`
	ProjectID string `validate:"required"`
}

// Bookmark is a saved dashboard state.
// Exactly one of UserID and EmbedOwnerID is set.
type Bookmark struct {
	ID           string
	DisplayName  string    `db:"display_name"`
	Description  string    `db:"description"`
	Data         []byte    `db:"data"`
	URLSearch    string    `db:"url_search"`
	ResourceKind string    `db:"resource_kind"`
	ResourceName string    `db:"resource_name"`
	ProjectID    string    `db:"project_id"`
	UserID       *string   `db:"user_id"`
	EmbedOwnerID *string   `db:"embed_owner_id"`
	Default      bool      `db:"default"`
	Shared       bool      `db:"shared"`
	CreatedOn    time.Time `db:"created_on"`
	UpdatedOn    time.Time `db:"updated_on"`
}

// InsertBookmarkOptions defines options for inserting a new bookmark
type InsertBookmarkOptions struct {
	DisplayName  string  `json:"display_name"`
	URLSearch    string  `json:"url_search"`
	ResourceKind string  `json:"resource_kind"`
	ResourceName string  `json:"resource_name"`
	Description  string  `json:"description"`
	ProjectID    string  `json:"project_id"`
	UserID       *string `json:"user_id"`
	EmbedOwnerID *string `json:"embed_owner_id"`
	Default      bool    `json:"default"`
	Shared       bool    `json:"shared"`
}

// UpdateBookmarkOptions defines options for updating an existing bookmark
type UpdateBookmarkOptions struct {
	BookmarkID  string `json:"bookmark_id"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	URLSearch   string `json:"url_search"`
	Shared      bool   `json:"shared"`
}

// EmbedUser is a user of embedded dashboards, identified by the external user ID passed to GetIFrame.
// Its ID is the hash of the external user ID and project ID (see subjectForExternalUser in admin/server),
// which is also the subject of the embed's runtime JWT.
// The hash is unsalted, so anyone who knows the project ID can recover guessable external user IDs from it.
// It stores the identity the user had in their latest iframe, which resources owned by the user (such as reports) run as.
type EmbedUser struct {
	ID             string         `db:"id"`
	ProjectID      string         `db:"project_id"`
	ExternalUserID string         `db:"external_user_id"`
	Email          *string        `db:"email"`      // Nil if the iframe didn't set an email
	Attributes     map[string]any `db:"attributes"` // Nil if the iframe didn't set attributes
	LastSeenOn     time.Time      `db:"last_seen_on"`
	DeletedOn      *time.Time     `db:"deleted_on"` // Set while the user's resources are deleted in the background
	CreatedOn      time.Time      `db:"created_on"`
	UpdatedOn      time.Time      `db:"updated_on"`
}

// EmbedUserWithCounts is an EmbedUser with counts of the resources they created.
type EmbedUserWithCounts struct {
	*EmbedUser
	ReportsCount   int `db:"reports_count"`
	AlertsCount    int `db:"alerts_count"`
	CanvasesCount  int `db:"canvases_count"`
	BookmarksCount int `db:"bookmarks_count"`
}

// UpsertEmbedUserOptions defines options for upserting an EmbedUser.
type UpsertEmbedUserOptions struct {
	ID             string `validate:"required"`
	ProjectID      string `validate:"required"`
	ExternalUserID string `validate:"required"`
	Email          *string
	Attributes     map[string]any // An empty map is stored as NULL
}

// VirtualFile represents an ad-hoc file for a project (not managed in Git)
type VirtualFile struct {
	Path         string    `db:"path"`
	Data         []byte    `db:"data"`
	OwnerID      *string   `db:"owner_id"`
	EmbedOwnerID *string   `db:"embed_owner_id"`
	Deleted      bool      `db:"deleted"`
	UpdatedOn    time.Time `db:"updated_on"`
}

// InsertVirtualFileOptions defines options for inserting a VirtualFile
type InsertVirtualFileOptions struct {
	ProjectID    string
	Environment  string
	Path         string  `validate:"required"`
	OwnerID      *string `db:"owner_id"`
	EmbedOwnerID *string `db:"embed_owner_id"`
	Data         []byte  `validate:"max=131072"` // 128kb
}

// Asset represents a user-uploaded file asset.
// For example, this can be an upload deploy of a project or a custom logo for an org.
type Asset struct {
	ID             string
	OrganizationID *string   `db:"org_id"`
	Path           string    `db:"path"`
	OwnerID        string    `db:"owner_id"`
	Public         bool      `db:"public"`
	CreatedOn      time.Time `db:"created_on"`
}

// ConnectorOAuthClient is an OAuth client Rill uses with a connector's authorization server, shared by the users of a project's connector.
// ConfigHash identifies the connector's OAuth configuration it was created for; a configuration change leads to a new client.
// Clients are never modified, because tokens and pending authorizations are bound to them.
// Client is the JSON encoding of runtime/pkg/oauthclient.Client; it is decrypted when read.
type ConnectorOAuthClient struct {
	ID                    string    `db:"id"`
	ProjectID             string    `db:"project_id"`
	Connector             string    `db:"connector"`
	ConfigHash            string    `db:"config_hash"`
	Client                []byte    `db:"client"`
	ClientEncryptionKeyID string    `db:"client_encryption_key_id"`
	CreatedOn             time.Time `db:"created_on"`
}

// InsertConnectorOAuthClientOptions defines options for creating a ConnectorOAuthClient.
type InsertConnectorOAuthClientOptions struct {
	ProjectID  string `validate:"required"`
	Connector  string `validate:"required"`
	ConfigHash string `validate:"required"`
	Client     []byte `validate:"required"`
}

// ConnectorOAuthToken is a user's OAuth token obtained through a ConnectorOAuthClient. Tokens are never shared between users.
// The token is only used and refreshed through the client that obtained it.
// Token is the JSON encoding of golang.org/x/oauth2.Token; it is decrypted when read.
type ConnectorOAuthToken struct {
	ID                   string    `db:"id"`
	OAuthClientID        string    `db:"oauth_client_id"`
	UserID               string    `db:"user_id"`
	Token                []byte    `db:"token"`
	TokenEncryptionKeyID string    `db:"token_encryption_key_id"`
	CreatedOn            time.Time `db:"created_on"`
	UpdatedOn            time.Time `db:"updated_on"`
}

// UpsertConnectorOAuthTokenOptions defines options for creating or replacing a ConnectorOAuthToken.
type UpsertConnectorOAuthTokenOptions struct {
	OAuthClientID string `validate:"required"`
	UserID        string `validate:"required"`
	Token         []byte `validate:"required"`
}

// SlackInstallation is the Rill app for Slack installed in a Slack workspace (a Slack "team") for an organization.
// BotToken is decrypted when read.
type SlackInstallation struct {
	ID                      string    `db:"id"`
	OrgID                   string    `db:"org_id"`
	TeamID                  string    `db:"team_id"`
	TeamName                string    `db:"team_name"`
	TeamURL                 string    `db:"team_url"`
	AppID                   string    `db:"app_id"`
	BotUserID               string    `db:"bot_user_id"`
	BotToken                string    `db:"bot_token"`
	BotTokenEncryptionKeyID string    `db:"bot_token_encryption_key_id"`
	Scopes                  []string  `db:"scopes"`
	InstalledByUserID       *string   `db:"installed_by_user_id"`
	Enabled                 bool      `db:"enabled"`
	CreatedOn               time.Time `db:"created_on"`
	UpdatedOn               time.Time `db:"updated_on"`
}

// UpsertSlackInstallationOptions defines options for creating or replacing a SlackInstallation.
type UpsertSlackInstallationOptions struct {
	OrgID             string `validate:"required"`
	TeamID            string `validate:"required"`
	TeamName          string
	TeamURL           string
	AppID             string `validate:"required"`
	BotUserID         string `validate:"required"`
	BotToken          string `validate:"required"`
	Scopes            []string
	InstalledByUserID *string
}

// SlackUserLink connects a Slack user in a workspace to the Rill user that answers to them run as.
type SlackUserLink struct {
	InstallationID   string    `db:"installation_id"`
	SlackUserID      string    `db:"slack_user_id"`
	UserID           string    `db:"user_id"`
	DefaultProjectID *string   `db:"default_project_id"`
	CreatedOn        time.Time `db:"created_on"`
	UpdatedOn        time.Time `db:"updated_on"`
}

// UpsertSlackUserLinkOptions defines options for connecting a Slack user to a Rill user.
type UpsertSlackUserLinkOptions struct {
	InstallationID string `validate:"required"`
	SlackUserID    string `validate:"required"`
	UserID         string `validate:"required"`
}

// SlackChannel is a Slack channel connected to a project: the app answers mentions in the channel from the project.
type SlackChannel struct {
	InstallationID string `db:"installation_id"`
	ChannelID      string `db:"channel_id"`
	ProjectID      string `db:"project_id"`
	// Explore is an optional explore dashboard that answers in the channel are limited to.
	Explore           string    `db:"explore"`
	ConnectedByUserID *string   `db:"connected_by_user_id"`
	CreatedOn         time.Time `db:"created_on"`
	UpdatedOn         time.Time `db:"updated_on"`
}

// UpsertSlackChannelOptions defines options for connecting a Slack channel to a project.
type UpsertSlackChannelOptions struct {
	InstallationID    string `validate:"required"`
	ChannelID         string `validate:"required"`
	ProjectID         string `validate:"required"`
	Explore           string
	ConnectedByUserID *string
}

// SlackThread is a Slack thread answered for a Rill user, and the Rill conversation that continues in it.
type SlackThread struct {
	ID             string     `db:"id"`
	InstallationID string     `db:"installation_id"`
	ChannelID      string     `db:"channel_id"`
	ThreadTS       string     `db:"thread_ts"`
	UserID         string     `db:"user_id"`
	ProjectID      string     `db:"project_id"`
	ConversationID string     `db:"conversation_id"`
	BusyUntil      *time.Time `db:"busy_until"`
	CreatedOn      time.Time  `db:"created_on"`
	UpdatedOn      time.Time  `db:"updated_on"`
}

// AcquireSlackThreadOptions defines options for AcquireSlackThread.
type AcquireSlackThreadOptions struct {
	InstallationID string `validate:"required"`
	ChannelID      string `validate:"required"`
	ThreadTS       string `validate:"required"`
	UserID         string `validate:"required"`
	// ProjectID is the project to answer from if the thread is new.
	ProjectID string    `validate:"required"`
	BusyUntil time.Time `validate:"required"`
}

// ProjectVariable represents a key-value variable for a project, possible for a specific environment (e.g. production or development).
type ProjectVariable struct {
	ID                   string    `db:"id"`
	ProjectID            string    `db:"project_id"`
	Environment          string    `db:"environment"`
	Name                 string    `db:"name"`
	Value                string    `db:"value"`
	ValueEncryptionKeyID string    `db:"value_encryption_key_id"`
	UpdatedByUserID      *string   `db:"updated_by_user_id"`
	CreatedOn            time.Time `db:"created_on"`
	UpdatedOn            time.Time `db:"updated_on"`
}

// EncryptionKey represents an encryption key for column-level encryption/decryption.
// Column-level encryption provides an extra layer of security for highly sensitive columns in the database.
// It is implemented on the application side before writes to and after reads from the database.
type EncryptionKey struct {
	ID     string `json:"key_id"`
	Secret []byte `json:"key"`
}

// ParseEncryptionKeyring parses a JSON string containing an array of EncryptionKey objects.
// If the provided string is empty, an empty keyring is returned.
// When using an empty keyring, columns will be read and written without applying encryption/decryption.
func ParseEncryptionKeyring(keyring string) ([]*EncryptionKey, error) {
	if keyring == "" {
		return nil, nil
	}

	var encKeyring []*EncryptionKey
	err := json.Unmarshal([]byte(keyring), &encKeyring)
	if err != nil {
		return nil, err
	}

	return encKeyring, nil
}

func NewRandomKeyring() ([]*EncryptionKey, error) {
	secret := make([]byte, 32) // 32 bytes for AES-256
	_, err := rand.Read(secret)
	if err != nil {
		return nil, err
	}

	encKeyRing := []*EncryptionKey{
		{ID: uuid.New().String(), Secret: secret},
	}

	return encKeyRing, nil
}

const BillingGracePeriodDays = 9

type BillingIssueType int

const (
	BillingIssueTypeUnspecified           BillingIssueType = iota
	BillingIssueTypeOnTrial                                = 1
	BillingIssueTypeTrialEnded                             = 2
	BillingIssueTypeNoPaymentMethod                        = 3
	BillingIssueTypeNoBillableAddress                      = 4
	BillingIssueTypePaymentFailed                          = 5
	BillingIssueTypeSubscriptionCancelled                  = 6
	BillingIssueTypeNeverSubscribed                        = 7
	BillingIssueTypeOnCreditTrial                          = 8
	BillingIssueTypeTrialCreditsDepleted                   = 9
	BillingIssueTypeMessage                                = 10
)

type BillingIssueLevel int

const (
	BillingIssueLevelUnspecified BillingIssueLevel = iota
	BillingIssueLevelWarning                       = 1
	BillingIssueLevelError                         = 2
)

type BillingIssue struct {
	ID        string
	OrgID     string
	Type      BillingIssueType
	Level     BillingIssueLevel
	Metadata  BillingIssueMetadata
	EventTime time.Time
	CreatedOn time.Time
}

type BillingIssueMetadata interface{}

type BillingIssueMetadataOnTrial struct {
	SubID              string    `json:"subscription_id"`
	PlanID             string    `json:"plan_id"`
	EndDate            time.Time `json:"end_date"`
	GracePeriodEndDate time.Time `json:"grace_period_end_date"`
}

type BillingIssueMetadataTrialEnded struct {
	SubID              string    `json:"subscription_id"`
	PlanID             string    `json:"plan_id"`
	EndDate            time.Time `json:"end_date"`
	GracePeriodEndDate time.Time `json:"grace_period_end_date"`
}

type BillingIssueMetadataNoPaymentMethod struct{}

type BillingIssueMetadataNoBillableAddress struct{}

type BillingIssueMetadataPaymentFailed struct {
	Invoices map[string]*BillingIssueMetadataPaymentFailedMeta `json:"invoices"`
}

type BillingIssueMetadataPaymentFailedMeta struct {
	ID                 string    `json:"id"`
	Number             string    `json:"invoice_number"`
	URL                string    `json:"invoice_url"`
	Amount             string    `json:"amount"`
	Currency           string    `json:"currency"`
	DueDate            time.Time `json:"due_date"`
	FailedOn           time.Time `json:"failed_on"`
	GracePeriodEndDate time.Time `json:"grace_period_end_date"`
}

type BillingIssueMetadataSubscriptionCancelled struct {
	EndDate time.Time `json:"end_date"`
}

type BillingIssueMetadataNeverSubscribed struct{}

type BillingIssueMetadataOnCreditTrial struct {
	SubID            string  `json:"subscription_id"`
	PlanID           string  `json:"plan_id"`
	CreditAllocation float64 `json:"credit_allocation"`
	LowCredit        bool    `json:"low_credit"` // set once the customer's credit balance has dropped below the low-credit threshold.
}

type BillingIssueMetadataTrialCreditsDepleted struct {
	SubID      string    `json:"subscription_id"`
	PlanID     string    `json:"plan_id"`
	DepletedOn time.Time `json:"depleted_on"`
}

type BillingIssueMetadataMessage struct {
	Message string `json:"message"`
}

type UpsertBillingIssueOptions struct {
	OrgID string           `validate:"required"`
	Type  BillingIssueType `validate:"required"`
	// Level is optional; if unspecified, it is derived from Type. It is used for types whose
	// severity is not implied by the type itself (e.g. BillingIssueTypeMessage).
	Level     BillingIssueLevel `exhaustruct:"optional"`
	Metadata  BillingIssueMetadata
	EventTime time.Time `validate:"required"`
}

// ProvisionerResourceStatus is an enum representing the state of a provisioner resource
type ProvisionerResourceStatus int

const (
	ProvisionerResourceStatusUnspecified ProvisionerResourceStatus = 0
	ProvisionerResourceStatusPending     ProvisionerResourceStatus = 1
	ProvisionerResourceStatusOK          ProvisionerResourceStatus = 2
	ProvisionerResourceStatusError       ProvisionerResourceStatus = 4
)

func (d ProvisionerResourceStatus) String() string {
	switch d {
	case ProvisionerResourceStatusPending:
		return "Pending"
	case ProvisionerResourceStatusOK:
		return "OK"
	case ProvisionerResourceStatusError:
		return "Error"
	default:
		return "Unspecified"
	}
}

// ProvisionerResource represents a resource created by a provisioner (see admin/provisioner/README.md for details about provisioners).
type ProvisionerResource struct {
	ID            string                    `db:"id"`
	DeploymentID  string                    `db:"deployment_id"`
	Type          string                    `db:"type"`
	Name          string                    `db:"name"`
	Status        ProvisionerResourceStatus `db:"status"`
	StatusMessage string                    `db:"status_message"`
	Provisioner   string                    `db:"provisioner"`
	Args          map[string]any            `db:"args_json"`
	State         map[string]any            `db:"state_json"`
	Config        map[string]any            `db:"config_json"`
	CreatedOn     time.Time                 `db:"created_on"`
	UpdatedOn     time.Time                 `db:"updated_on"`
}

// InsertProvisionerResourceOptions defines options for inserting a new ProvisionerResource.
type InsertProvisionerResourceOptions struct {
	ID            string
	DeploymentID  string
	Type          string
	Name          string
	Status        ProvisionerResourceStatus
	StatusMessage string
	Provisioner   string
	Args          map[string]any
	State         map[string]any
	Config        map[string]any
	// MaxResources, if set, skips the insert and returns ErrNotFound when the deployment already has this many resources other than runtimes.
	// The count isn't locked, so concurrent inserts may exceed it.
	MaxResources int
}

// UpdateProvisionerResourceOptions defines options for updating a ProvisionerResource.
type UpdateProvisionerResourceOptions struct {
	Status        ProvisionerResourceStatus
	StatusMessage string
	Provisioner   string
	Args          map[string]any
	State         map[string]any
	Config        map[string]any
}

// ManagedGitRepo represents metadata about a Rill managed Git repository for projects deployed on Rill Cloud.
type ManagedGitRepo struct {
	ID        string    `db:"id"`
	OrgID     *string   `db:"org_id"`
	Remote    string    `db:"remote"`
	OwnerID   string    `db:"owner_id"`
	CreatedOn time.Time `db:"created_on"`
	UpdatedOn time.Time `db:"updated_on"`
}

type InsertManagedGitRepoOptions struct {
	OrgID   string `validate:"required"`
	Remote  string `validate:"required"`
	OwnerID string `validate:"required"`
}

type OrganizationMemberService struct {
	ID              string
	Name            string
	RoleName        string         `db:"role_name"`
	HasProjectRoles bool           `db:"has_project_roles"`
	Attributes      map[string]any `db:"attributes"`
	CreatedOn       time.Time      `db:"created_on"`
	UpdatedOn       time.Time      `db:"updated_on"`
}

type ProjectMemberService struct {
	ID          string
	Name        string
	RoleName    string         `db:"role_name"`
	OrgRoleName string         `db:"org_role_name"`
	Attributes  map[string]any `db:"attributes"`
	CreatedOn   time.Time      `db:"created_on"`
	UpdatedOn   time.Time      `db:"updated_on"`
}

type ProjectMemberServiceWithProject struct {
	ID          string
	Name        string
	ProjectID   string         `db:"project_id"`
	ProjectName string         `db:"project_name"`
	RoleName    string         `db:"role_name"`
	OrgRoleName string         `db:"org_role_name"`
	Attributes  map[string]any `db:"attributes"`
	CreatedOn   time.Time      `db:"created_on"`
	UpdatedOn   time.Time      `db:"updated_on"`
}

// GitRepoTransfer tracks a transfer of a project between two Git repositories.
// This is set when a user switches a rill managed repo to self hosted Git repo.
type GitRepoTransfer struct {
	From string `db:"from_git_remote"`
	To   string `db:"to_git_remote"`
}
