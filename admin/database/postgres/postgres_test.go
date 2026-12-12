package postgres

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rilldata/rill/admin/database"
	"github.com/rilldata/rill/admin/pkg/pgtestcontainer"
	"github.com/stretchr/testify/require"
)

// TestPostgres starts Postgres using testcontainers and runs all other tests in
// this file as sub-tests (to prevent spawning many clusters).
func TestPostgres(t *testing.T) {
	ctx := context.Background()

	pg := pgtestcontainer.New(t)
	defer pg.Terminate(t)

	encKeyRing, err := database.NewRandomKeyring()
	require.NoError(t, err)
	conf, err := json.Marshal(encKeyRing)
	require.NoError(t, err)

	db, err := database.Open("postgres", pg.DatabaseURL, string(conf))
	require.NoError(t, err)
	require.NotNil(t, db)

	require.NoError(t, db.Migrate(ctx))
	defer func() { require.NoError(t, db.Close()) }()

	t.Run("TestOrganizations", func(t *testing.T) { testOrganizations(t, db) })
	t.Run("TestOrgsWithPagination", func(t *testing.T) { testOrgsWithPagination(t, db) })
	t.Run("TestProjects", func(t *testing.T) { testProjects(t, db) })
	t.Run("TestProjectsWithAnnotations", func(t *testing.T) { testProjectsWithAnnotations(t, db) })
	t.Run("TestProjectsWithTags", func(t *testing.T) { testProjectsWithTags(t, db) })
	t.Run("TestProjectsWithPagination", func(t *testing.T) { testProjectsWithPagination(t, db) })
	t.Run("TestProjectsForUsersWithPagination", func(t *testing.T) { testProjectsForUserWithPagination(t, db) })
	t.Run("TestMembersWithPagination", func(t *testing.T) { testOrgsMembersPagination(t, db) })
	t.Run("TestAdminStatusThroughUsergroups", func(t *testing.T) { testAdminStatusThroughUsergroups(t, db) })
	t.Run("TestUpsertProjectVariable", func(t *testing.T) { testUpsertProjectVariable(t, db) })
	t.Run("TestConnectorOAuth", func(t *testing.T) { testConnectorOAuth(t, db) })
	t.Run("TestSlack", func(t *testing.T) { testSlack(t, db) })
	t.Run("TestEmbedUsers", func(t *testing.T) { testEmbedUsers(t, db) })
	t.Run("TestEmbedUsersConcurrentUpsert", func(t *testing.T) { testEmbedUsersConcurrentUpsert(t, db) })
	t.Run("TestManagedGitRepos", func(t *testing.T) { testManagedGitRepos(t, db) })
	t.Run("TestOrganizationMemberUserAttributes", func(t *testing.T) { testOrganizationMemberUserAttributes(t, db) })
	t.Run("TestOrganizationInviteAttributes", func(t *testing.T) { testOrganizationInviteAttributes(t, db) })
	t.Run("TestOrganizationInviteUsergroups", func(t *testing.T) { testOrganizationInviteUsergroups(t, db) })
	t.Run("TestAttributeValidation", func(t *testing.T) { testAttributeValidation(t, db) })
	t.Run("TestNilAttributes", func(t *testing.T) { testNilAttributes(t, db) })

	t.Run("TestOrgNameValidation", func(t *testing.T) {
		cases := []struct {
			name          string
			errorContains string
		}{
			{"", "must be at least 2 characters"},
			{"a", "must be at least 2 characters"},
			{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "must be at most 40 characters"},
			{"foo bar", "must use only letters, numbers, underscores and dashes"},
			{"foo@bar", "must use only letters, numbers, underscores and dashes"},
			{"foo_bar!", "must use only letters, numbers, underscores and dashes"},
			{"-foo", "must use only letters, numbers, underscores and dashes"},
			{"aa", ""},
			{"foo-", ""},
			{"_foo", ""},
			{"foo_bar_baz_123", ""},
			{"hello", ""},
			{"foo-bar", ""},
			{"foo-bar-baz", ""},
			{"foo_bar_baz", ""},
			{"foo_bar_baz_123_", ""},
			{"FooBar", ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := db.InsertOrganization(context.Background(), &database.InsertOrganizationOptions{Name: tc.name})
				if tc.errorContains != "" {
					require.ErrorContains(t, err, tc.errorContains)
				} else {
					require.NoError(t, err)
					require.NoError(t, db.DeleteOrganization(context.Background(), tc.name))
				}
			})
		}
	})

	t.Run("TestProjectNameValidation", func(t *testing.T) {
		org, err := db.InsertOrganization(context.Background(), &database.InsertOrganizationOptions{Name: randomName()})
		require.NoError(t, err)

		cases := []struct {
			name          string
			errorContains string
		}{
			{"", "must be at least 1 character"},
			{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "must be at most 40 characters"},
			{"foo bar", "must use only letters, numbers, underscores and dashes"},
			{"foo!", "must use only letters, numbers, underscores and dashes"},
			{"a", ""},
			{"foo", ""},
			{"Foo-Bar_1", ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err = db.InsertProject(context.Background(), &database.InsertProjectOptions{OrganizationID: org.ID, Name: tc.name})
				if tc.errorContains != "" {
					require.ErrorContains(t, err, tc.errorContains)
				} else {
					require.NoError(t, err)
				}
			})
		}
	})
}

func testOrganizations(t *testing.T, db database.DB) {
	ctx := context.Background()

	org, err := db.FindOrganizationByName(ctx, "foo")
	require.ErrorIs(t, err, database.ErrNotFound)
	require.Nil(t, org)

	org, err = db.InsertOrganization(ctx, &database.InsertOrganizationOptions{
		Name:               "foo",
		Description:        "hello world",
		DefaultProvisioner: "provisioner-a",
	})
	require.NoError(t, err)
	require.Equal(t, "foo", org.Name)
	require.Equal(t, "hello world", org.Description)
	require.Equal(t, "provisioner-a", org.DefaultProvisioner)
	require.Less(t, time.Since(org.CreatedOn), 10*time.Second)
	require.Less(t, time.Since(org.UpdatedOn), 10*time.Second)

	org, err = db.InsertOrganization(ctx, &database.InsertOrganizationOptions{
		Name:        "bar",
		Description: "",
	})
	require.NoError(t, err)
	require.Equal(t, "bar", org.Name)
	require.Equal(t, "", org.DefaultProvisioner)

	orgs, err := db.FindOrganizations(ctx, "", 1000)
	require.NoError(t, err)
	require.Equal(t, "bar", orgs[0].Name)
	require.Equal(t, "foo", orgs[1].Name)

	org, err = db.FindOrganizationByName(ctx, "foo")
	require.NoError(t, err)
	require.Equal(t, "foo", org.Name)
	require.Equal(t, "hello world", org.Description)
	require.Equal(t, "provisioner-a", org.DefaultProvisioner)

	org, err = db.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name:               org.Name,
		Description:        "",
		DefaultProvisioner: "provisioner-b",
	})
	require.NoError(t, err)
	require.Equal(t, "foo", org.Name)
	require.Equal(t, "", org.Description)
	require.Equal(t, "provisioner-b", org.DefaultProvisioner)

	// Check the default provisioner can be cleared
	org, err = db.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name: org.Name,
	})
	require.NoError(t, err)
	require.Equal(t, "", org.DefaultProvisioner)

	// Check that DisableProjectDomainAccess is only changed when set
	disableProjectDomainAccess := true
	org, err = db.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name:                       org.Name,
		DisableProjectDomainAccess: &disableProjectDomainAccess,
	})
	require.NoError(t, err)
	require.True(t, org.DisableProjectDomainAccess)
	org, err = db.UpdateOrganization(ctx, org.ID, &database.UpdateOrganizationOptions{
		Name: org.Name,
	})
	require.NoError(t, err)
	require.True(t, org.DisableProjectDomainAccess)

	err = db.DeleteOrganization(ctx, org.Name)
	require.NoError(t, err)

	org, err = db.FindOrganizationByName(ctx, "foo")
	require.ErrorIs(t, err, database.ErrNotFound)
	require.Nil(t, org)
}

func testOrgsWithPagination(t *testing.T, db database.DB) {
	ctx := context.Background()

	user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test@rilldata.com"})
	require.NoError(t, err)
	require.Equal(t, "test@rilldata.com", user.Email)

	role, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameAdmin)
	require.NoError(t, err)

	// add org and give user permission
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "alpha"})
	require.NoError(t, err)
	require.Equal(t, "alpha", org.Name)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, nil, false)
	require.NoError(t, err)

	// add org and give user permission
	org, err = db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "beta"})
	require.NoError(t, err)
	require.Equal(t, "beta", org.Name)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, nil, false)
	require.NoError(t, err)

	// add org only
	org, err = db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "gamma"})
	require.NoError(t, err)
	require.Equal(t, "gamma", org.Name)

	// fetch org without name filter
	orgs, err := db.FindOrganizationsForUser(ctx, user.ID, "", 1)
	require.NoError(t, err)
	require.Equal(t, len(orgs), 1)
	require.Equal(t, "alpha", orgs[0].Name)

	// fetch org with name filter
	orgs, err = db.FindOrganizationsForUser(ctx, user.ID, orgs[0].Name, 10)
	require.NoError(t, err)
	require.Equal(t, len(orgs), 1)
	require.Equal(t, "beta", orgs[0].Name)

	//cleanup
	require.NoError(t, db.DeleteOrganization(ctx, "alpha"))
	require.NoError(t, db.DeleteOrganization(ctx, "beta"))
	require.NoError(t, db.DeleteOrganization(ctx, "gamma"))
	require.NoError(t, db.DeleteUser(ctx, user.ID))
}

func testProjects(t *testing.T, db database.DB) {
	ctx := context.Background()

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "foo"})
	require.NoError(t, err)
	require.Equal(t, "foo", org.Name)

	proj, err := db.FindProjectByName(ctx, org.Name, "bar")
	require.ErrorIs(t, err, database.ErrNotFound)
	require.Nil(t, proj)

	proj, err = db.InsertProject(ctx, &database.InsertProjectOptions{
		OrganizationID: org.ID,
		Name:           "bar",
		Description:    "hello world",
	})
	require.NoError(t, err)
	require.Equal(t, org.ID, proj.OrganizationID)
	require.Equal(t, "bar", proj.Name)
	require.Equal(t, "hello world", proj.Description)
	require.Less(t, time.Since(proj.CreatedOn), 10*time.Second)
	require.Less(t, time.Since(proj.UpdatedOn), 10*time.Second)

	proj, err = db.FindProjectByName(ctx, org.Name, proj.Name)
	require.NoError(t, err)
	require.Equal(t, org.ID, proj.OrganizationID)
	require.Equal(t, "bar", proj.Name)
	require.Equal(t, "hello world", proj.Description)

	proj.Description = ""
	proj, err = db.UpdateProject(ctx, proj.ID, &database.UpdateProjectOptions{
		Name:        proj.Name,
		Description: proj.Description,
	})
	require.NoError(t, err)
	require.Equal(t, org.ID, proj.OrganizationID)
	require.Equal(t, "bar", proj.Name)
	require.Equal(t, "", proj.Description)

	err = db.DeleteOrganization(ctx, org.Name)
	require.ErrorContains(t, err, "constraint")

	err = db.DeleteProject(ctx, proj.ID)
	require.NoError(t, err)

	proj, err = db.FindProjectByName(ctx, org.Name, "bar")
	require.ErrorIs(t, err, database.ErrNotFound)
	require.Nil(t, proj)

	err = db.DeleteOrganization(ctx, org.Name)
	require.NoError(t, err)

	org, err = db.FindOrganizationByName(ctx, "foo")
	require.ErrorIs(t, err, database.ErrNotFound)
	require.Nil(t, org)
}

func testProjectsWithAnnotations(t *testing.T, db database.DB) {
	ctx := context.Background()

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "foo"})
	require.NoError(t, err)
	require.Equal(t, "foo", org.Name)

	opts := &database.InsertProjectOptions{
		OrganizationID: org.ID,
		Name:           "bar",
	}
	proj, err := db.InsertProject(ctx, opts)
	require.NoError(t, err)
	require.Empty(t, proj.Annotations)

	annotations := map[string]string{"foo": "bar", "bar": "baz"}
	_, err = db.UpdateProject(ctx, proj.ID, &database.UpdateProjectOptions{
		Name:        proj.Name,
		Annotations: annotations,
	})
	require.NoError(t, err)

	proj, err = db.FindProjectByName(ctx, org.Name, proj.Name)
	require.NoError(t, err)
	require.Equal(t, "bar", proj.Name)
	require.Equal(t, annotations, proj.Annotations)

	projs, err := db.FindProjectPathsByPatternAndAnnotations(ctx, "%", "", []string{"foo"}, nil, 10)
	require.NoError(t, err)
	require.Equal(t, "foo/bar", projs[0])

	projs, err = db.FindProjectPathsByPatternAndAnnotations(ctx, "%", "", nil, map[string]string{"foo": "bar"}, 1)
	require.NoError(t, err)
	require.Equal(t, "foo/bar", projs[0])

	projs, err = db.FindProjectPathsByPatternAndAnnotations(ctx, "%", "", nil, map[string]string{"foo": ""}, 1)
	require.NoError(t, err)
	require.Len(t, projs, 0)

	err = db.DeleteProject(ctx, proj.ID)
	require.NoError(t, err)

	err = db.DeleteOrganization(ctx, org.Name)
	require.NoError(t, err)
}

func testProjectsWithTags(t *testing.T, db database.DB) {
	ctx := context.Background()

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "tags"})
	require.NoError(t, err)
	user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "tags@example.com"})
	require.NoError(t, err)
	viewer, err := db.FindProjectRole(ctx, database.ProjectRoleNameViewer)
	require.NoError(t, err)

	// Tags default to empty and are normalized on insert
	untagged, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "untagged"})
	require.NoError(t, err)
	require.Empty(t, untagged.Tags)
	prod, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "prod", Tags: []string{"Prod", "eu", "prod"}, Public: true})
	require.NoError(t, err)
	require.Equal(t, []string{"eu", "prod"}, prod.Tags)
	stage, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "stage", Tags: []string{"stage"}})
	require.NoError(t, err)
	sandbox, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "sandbox", Tags: []string{"sandbox"}})
	require.NoError(t, err)
	require.NoError(t, db.InsertProjectMemberUser(ctx, sandbox.ID, user.ID, viewer.ID, false, nil))
	_, err = db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "invalid", Tags: []string{"not valid"}})
	require.ErrorIs(t, err, database.ErrValidation)

	// UpdateProjectTags adds and removes tags
	stage, err = db.UpdateProjectTags(ctx, stage.ID, []string{"EU", "tmp"}, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"eu", "stage", "tmp"}, stage.Tags)
	stage, err = db.UpdateProjectTags(ctx, stage.ID, nil, []string{"tmp"})
	require.NoError(t, err)
	require.Equal(t, []string{"eu", "stage"}, stage.Tags)
	_, err = db.UpdateProjectTags(ctx, stage.ID, []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, nil)
	require.ErrorIs(t, err, database.ErrValidation)

	// Concurrent updates keep each other's changes, and the limit applies to the tags they add together
	concurrent, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "concurrent"})
	require.NoError(t, err)
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, database.MaxProjectTags+1)
	for i := range errs {
		wg.Go(func() {
			<-start
			_, errs[i] = db.UpdateProjectTags(ctx, concurrent.ID, []string{fmt.Sprintf("tag%d", i)}, nil)
		})
	}
	close(start)
	wg.Wait()
	var added []string
	for i, err := range errs {
		if err == nil {
			added = append(added, fmt.Sprintf("tag%d", i))
		} else {
			require.ErrorIs(t, err, database.ErrValidation)
		}
	}
	require.Len(t, added, database.MaxProjectTags)
	concurrent, err = db.FindProject(ctx, concurrent.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, added, concurrent.Tags)
	require.NoError(t, db.DeleteProject(ctx, concurrent.ID))

	// Updating the other fields keeps the tags
	stage, err = db.UpdateProject(ctx, stage.ID, &database.UpdateProjectOptions{Name: stage.Name, Description: "staging"})
	require.NoError(t, err)
	require.Equal(t, "staging", stage.Description)
	require.Equal(t, []string{"eu", "stage"}, stage.Tags)
	stage, err = db.FindProject(ctx, stage.ID)
	require.NoError(t, err)
	require.Equal(t, []string{"eu", "stage"}, stage.Tags)

	names := func(projs []*database.Project) []string {
		res := make([]string, len(projs))
		for i, p := range projs {
			res[i] = p.Name
		}
		return res
	}

	// Filtering matches any of the tags, and nil or empty tags mean no filter
	projs, err := db.FindProjectsForOrganization(ctx, org.ID, nil, "", 10)
	require.NoError(t, err)
	require.Equal(t, []string{"prod", "sandbox", "stage", "untagged"}, names(projs))
	projs, err = db.FindProjectsForOrganization(ctx, org.ID, []string{}, "", 10)
	require.NoError(t, err)
	require.Len(t, projs, 4)
	projs, err = db.FindProjectsForOrganization(ctx, org.ID, []string{"eu", "sandbox"}, "", 10)
	require.NoError(t, err)
	require.Equal(t, []string{"prod", "sandbox", "stage"}, names(projs))
	projs, err = db.FindProjectsForOrganization(ctx, org.ID, []string{"missing"}, "", 10)
	require.NoError(t, err)
	require.Empty(t, projs)

	// Pagination continues after the last project of the filtered page
	projs, err = db.FindProjectsForOrganization(ctx, org.ID, []string{"eu", "sandbox"}, "", 2)
	require.NoError(t, err)
	require.Equal(t, []string{"prod", "sandbox"}, names(projs))
	projs, err = db.FindProjectsForOrganization(ctx, org.ID, []string{"eu", "sandbox"}, projs[1].Name, 2)
	require.NoError(t, err)
	require.Equal(t, []string{"stage"}, names(projs))

	// The user sees the public project and the project they are a member of
	projs, err = db.FindProjectsForOrgAndUser(ctx, org.ID, user.ID, true, true, nil, "", 10)
	require.NoError(t, err)
	require.Equal(t, []string{"prod", "sandbox"}, names(projs))
	projs, err = db.FindProjectsForOrgAndUser(ctx, org.ID, user.ID, true, true, []string{"sandbox", "stage"}, "", 10)
	require.NoError(t, err)
	require.Equal(t, []string{"sandbox"}, names(projs))

	projs, err = db.FindPublicProjectsInOrganization(ctx, org.ID, []string{"prod"}, "", 10)
	require.NoError(t, err)
	require.Equal(t, []string{"prod"}, names(projs))
	projs, err = db.FindPublicProjectsInOrganization(ctx, org.ID, []string{"sandbox"}, "", 10)
	require.NoError(t, err)
	require.Empty(t, projs)

	for _, p := range []*database.Project{untagged, prod, stage, sandbox} {
		require.NoError(t, db.DeleteProject(ctx, p.ID))
	}
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
	require.NoError(t, db.DeleteUser(ctx, user.ID))
}

func testProjectsWithPagination(t *testing.T, db database.DB) {
	ctx := context.Background()

	// add org
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test"})
	require.NoError(t, err)
	require.Equal(t, "test", org.Name)

	// add another org
	org2, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test2"})
	require.NoError(t, err)
	require.Equal(t, "test2", org2.Name)

	// add projects
	proj, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "alpha"})
	require.NoError(t, err)
	require.Equal(t, "alpha", proj.Name)

	proj1, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "beta"})
	require.NoError(t, err)
	require.Equal(t, "beta", proj1.Name)

	proj2, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "gamma"})
	require.NoError(t, err)
	require.Equal(t, "gamma", proj2.Name)

	proj3, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org2.ID, Name: "other"})
	require.NoError(t, err)
	require.Equal(t, "other", proj3.Name)

	// fetch project name without name filter
	projs, err := db.FindProjectsForOrganization(ctx, org.ID, nil, "", 2)
	require.NoError(t, err)
	require.Equal(t, len(projs), 2)
	require.Equal(t, "alpha", projs[0].Name)
	require.Equal(t, "beta", projs[1].Name)

	// fetch project with name filter
	projs, err = db.FindProjectsForOrganization(ctx, org.ID, nil, projs[1].Name, 2)
	require.NoError(t, err)
	require.Equal(t, len(projs), 1)
	require.Equal(t, "gamma", projs[0].Name)

	//cleanup
	require.NoError(t, db.DeleteProject(ctx, proj.ID))
	require.NoError(t, db.DeleteProject(ctx, proj1.ID))
	require.NoError(t, db.DeleteProject(ctx, proj2.ID))
	require.NoError(t, db.DeleteProject(ctx, proj3.ID))
	require.NoError(t, db.DeleteOrganization(ctx, "test"))
	require.NoError(t, db.DeleteOrganization(ctx, "test2"))
}

func testProjectsForUserWithPagination(t *testing.T, db database.DB) {
	ctx := context.Background()

	// add user
	user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test@rilldata.com"})
	require.NoError(t, err)
	require.Equal(t, "test@rilldata.com", user.Email)

	// fetch role
	role, err := db.FindProjectRole(ctx, database.ProjectRoleNameEditor)
	require.NoError(t, err)

	// add org
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test"})
	require.NoError(t, err)
	require.Equal(t, "test", org.Name)

	// add projects
	// public project
	proj, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "alpha", Public: true})
	require.NoError(t, err)

	// user added as collaborator
	proj1, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "beta"})
	require.NoError(t, err)
	require.Equal(t, "beta", proj1.Name)
	require.NoError(t, db.InsertProjectMemberUser(ctx, proj1.ID, user.ID, role.ID, false, nil))

	// public project and user added as collaborator
	proj2, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "gamma", Public: true})
	require.NoError(t, err)
	require.Equal(t, "gamma", proj2.Name)
	require.NoError(t, db.InsertProjectMemberUser(ctx, proj2.ID, user.ID, role.ID, false, nil))

	// internal project
	proj3, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "internal"})
	require.NoError(t, err)
	require.Equal(t, "internal", proj3.Name)

	// fetch projects without name filter
	projs, err := db.FindProjectsForOrgAndUser(ctx, org.ID, user.ID, true, true, nil, "", 2)
	require.NoError(t, err)
	require.Equal(t, len(projs), 2)
	require.Equal(t, "alpha", projs[0].Name)
	require.Equal(t, "beta", projs[1].Name)

	// fetch project with name filter
	projs, err = db.FindProjectsForOrgAndUser(ctx, org.ID, user.ID, true, true, nil, projs[1].Name, 2)
	require.NoError(t, err)
	require.Equal(t, len(projs), 1)
	require.Equal(t, "gamma", projs[0].Name)

	//cleanup
	require.NoError(t, db.DeleteProject(ctx, proj.ID))
	require.NoError(t, db.DeleteProject(ctx, proj1.ID))
	require.NoError(t, db.DeleteProject(ctx, proj2.ID))
	require.NoError(t, db.DeleteProject(ctx, proj3.ID))
	require.NoError(t, db.DeleteOrganization(ctx, "test"))
	require.NoError(t, db.DeleteUser(ctx, user.ID))
}

func testOrgsMembersPagination(t *testing.T, db database.DB) {
	ctx := context.Background()

	adminUser, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test1@rilldata.com", DisplayName: "John Admin"})
	require.NoError(t, err)

	viewerUser, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test2@rilldata.com", DisplayName: "Jane Viewer"})
	require.NoError(t, err)

	admin, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameAdmin)
	require.NoError(t, err)
	viewer, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)

	// add org and give user permission
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "alpha"})
	require.NoError(t, err)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, adminUser.ID, admin.ID, nil, false)
	require.NoError(t, err)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, viewerUser.ID, viewer.ID, nil, false)
	require.NoError(t, err)
	require.NoError(t, db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{Email: "test3@rilldata.com", InviterID: adminUser.ID, OrgID: org.ID, RoleID: viewer.ID}))

	// fetch members without name filter
	users, err := db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 1, "")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test1@rilldata.com", users[0].Email)

	// fetch members with name filter
	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, users[0].Email, 1, "")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test2@rilldata.com", users[0].Email)

	// test search pattern functionality
	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "test1%")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test1@rilldata.com", users[0].Email)

	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "test2%")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test2@rilldata.com", users[0].Email)

	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "test%")
	require.NoError(t, err)
	require.Equal(t, len(users), 2)

	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "%nonexistent%")
	require.NoError(t, err)
	require.Equal(t, len(users), 0)

	// test display name search functionality
	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "John%")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test1@rilldata.com", users[0].Email)

	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "%Jane%")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test2@rilldata.com", users[0].Email)

	users, err = db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 10, "%Admin")
	require.NoError(t, err)
	require.Equal(t, len(users), 1)
	require.Equal(t, "test1@rilldata.com", users[0].Email)

	// fetch invites without name filter
	invites, err := db.FindOrganizationInvites(ctx, org.ID, "", 1)
	require.NoError(t, err)
	require.Equal(t, len(invites), 1)
	require.Equal(t, "test3@rilldata.com", invites[0].Email)

	invites, err = db.FindOrganizationInvites(ctx, org.ID, invites[0].Email, 1)
	require.NoError(t, err)
	require.Equal(t, len(invites), 0)

	//cleanup
	require.NoError(t, db.DeleteOrganization(ctx, "alpha"))
}

func testAdminStatusThroughUsergroups(t *testing.T, db database.DB) {
	ctx := context.Background()

	orgAdmin, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameAdmin)
	require.NoError(t, err)
	orgViewer, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)
	projAdmin, err := db.FindProjectRole(ctx, database.ProjectRoleNameAdmin)
	require.NoError(t, err)
	projViewer, err := db.FindProjectRole(ctx, database.ProjectRoleNameViewer)
	require.NoError(t, err)

	// Create an org with a direct admin, a viewer and two projects.
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test-admin-status-org"})
	require.NoError(t, err)
	adminUser, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "admin-status-admin@rilldata.com"})
	require.NoError(t, err)
	viewerUser, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "admin-status-viewer@rilldata.com"})
	require.NoError(t, err)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, adminUser.ID, orgAdmin.ID, nil, false)
	require.NoError(t, err)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, viewerUser.ID, orgViewer.ID, nil, false)
	require.NoError(t, err)
	proj1, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "proj1"})
	require.NoError(t, err)
	proj2, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "proj2"})
	require.NoError(t, err)

	// Another org's admin usergroup must not affect the results.
	otherOrg, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test-admin-status-other-org"})
	require.NoError(t, err)
	otherGroup, err := db.InsertUsergroup(ctx, &database.InsertUsergroupOptions{OrgID: otherOrg.ID, Name: "admins"})
	require.NoError(t, err)
	require.NoError(t, db.InsertOrganizationMemberUsergroup(ctx, otherGroup.ID, otherOrg.ID, orgAdmin.ID))
	require.NoError(t, db.InsertUsergroupMemberUser(ctx, otherGroup.ID, viewerUser.ID))

	// Create a usergroup that initially has no roles, and add the viewer and a pending invite to it.
	group, err := db.InsertUsergroup(ctx, &database.InsertUsergroupOptions{OrgID: org.ID, Name: "admins"})
	require.NoError(t, err)
	require.NoError(t, db.InsertUsergroupMemberUser(ctx, group.ID, viewerUser.ID))
	require.NoError(t, db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
		Email:        "admin-status-invitee@rilldata.com",
		OrgID:        org.ID,
		RoleID:       orgViewer.ID,
		UsergroupIDs: []string{otherGroup.ID, group.ID},
	}))
	groupInvite, err := db.FindOrganizationInvite(ctx, org.ID, "admin-status-invitee@rilldata.com")
	require.NoError(t, err)
	require.NoError(t, db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
		Email:  "admin-status-admin-invitee@rilldata.com",
		OrgID:  org.ID,
		RoleID: orgAdmin.ID,
	}))
	adminInvite, err := db.FindOrganizationInvite(ctx, org.ID, "admin-status-admin-invitee@rilldata.com")
	require.NoError(t, err)

	requireStatus := func(userID string, wantAdmin, wantLastAdmin bool) {
		t.Helper()
		isAdmin, isLastAdmin, err := db.FindOrganizationMemberUserAdminStatus(ctx, org.ID, userID)
		require.NoError(t, err)
		require.Equal(t, wantAdmin, isAdmin, "isAdmin")
		require.Equal(t, wantLastAdmin, isLastAdmin, "isLastAdmin")
	}
	requireInviteAdmin := func(inviteID string, want bool) {
		t.Helper()
		isAdmin, err := db.FindOrganizationInviteAdminStatus(ctx, inviteID)
		require.NoError(t, err)
		require.Equal(t, want, isAdmin)
	}

	// Without roles on the usergroup, only the directly assigned roles count.
	requireStatus(adminUser.ID, true, true)
	requireStatus(viewerUser.ID, false, false)
	requireInviteAdmin(adminInvite.ID, true)
	requireInviteAdmin(groupInvite.ID, false)
	projectIDs, err := db.FindProjectIDsForAdminUsergroup(ctx, group.ID)
	require.NoError(t, err)
	require.Empty(t, projectIDs)

	// A non-admin role on the usergroup does not make its members admins.
	require.NoError(t, db.InsertOrganizationMemberUsergroup(ctx, group.ID, org.ID, orgViewer.ID))
	requireStatus(viewerUser.ID, false, false)
	requireInviteAdmin(groupInvite.ID, false)

	// An admin role on the usergroup makes its members and pending invitees admins.
	// It does not count for the last admin check, which only considers directly assigned admin roles.
	require.NoError(t, db.UpdateOrganizationMemberUsergroup(ctx, group.ID, org.ID, orgViewer.ID, orgAdmin.ID))
	requireStatus(viewerUser.ID, true, false)
	requireStatus(adminUser.ID, true, true)
	requireInviteAdmin(groupInvite.ID, true)

	// Only projects where the usergroup has an admin role are returned.
	require.NoError(t, db.InsertProjectMemberUsergroup(ctx, group.ID, proj1.ID, projViewer.ID, false, nil))
	require.NoError(t, db.InsertProjectMemberUsergroup(ctx, group.ID, proj2.ID, projAdmin.ID, false, nil))
	projectIDs, err = db.FindProjectIDsForAdminUsergroup(ctx, group.ID)
	require.NoError(t, err)
	require.Equal(t, []string{proj2.ID}, projectIDs)

	// The usergroup's members and pending invitees are admins of those projects too.
	projectIDs, err = db.FindProjectIDsForAdminOrganizationMemberUser(ctx, org.ID, viewerUser.ID)
	require.NoError(t, err)
	require.Equal(t, []string{proj2.ID}, projectIDs)
	projectIDs, err = db.FindProjectIDsForAdminOrganizationInvite(ctx, groupInvite.ID)
	require.NoError(t, err)
	require.Equal(t, []string{proj2.ID}, projectIDs)
	projectIDs, err = db.FindProjectIDsForAdminOrganizationInvite(ctx, adminInvite.ID)
	require.NoError(t, err)
	require.Empty(t, projectIDs)

	// So are users with a direct admin role or a project invite with one, and the members of the managed usergroup for their org role.
	require.NoError(t, db.InsertProjectMemberUser(ctx, proj1.ID, viewerUser.ID, projAdmin.ID, false, nil))
	projectIDs, err = db.FindProjectIDsForAdminOrganizationMemberUser(ctx, org.ID, viewerUser.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{proj1.ID, proj2.ID}, projectIDs)
	require.NoError(t, db.InsertProjectInvite(ctx, &database.InsertProjectInviteOptions{
		Email:       "admin-status-admin-invitee@rilldata.com",
		OrgInviteID: adminInvite.ID,
		ProjectID:   proj1.ID,
		RoleID:      projAdmin.ID,
	}))
	require.NoError(t, db.InsertManagedUsergroups(ctx, org.ID))
	members, err := db.FindUsergroupByName(ctx, org.Name, database.UsergroupNameAutogroupMembers)
	require.NoError(t, err)
	require.NoError(t, db.InsertProjectMemberUsergroup(ctx, members.ID, proj2.ID, projAdmin.ID, false, nil))
	projectIDs, err = db.FindProjectIDsForAdminOrganizationInvite(ctx, adminInvite.ID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{proj1.ID, proj2.ID}, projectIDs)

	// A user who is not a member of the org is not found.
	outsider, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "admin-status-outsider@rilldata.com"})
	require.NoError(t, err)
	_, _, err = db.FindOrganizationMemberUserAdminStatus(ctx, org.ID, outsider.ID)
	require.ErrorIs(t, err, database.ErrNotFound)
	_, err = db.FindOrganizationInviteAdminStatus(ctx, uuid.NewString())
	require.ErrorIs(t, err, database.ErrNotFound)

	// Cleanup
	require.NoError(t, db.DeleteProject(ctx, proj1.ID))
	require.NoError(t, db.DeleteProject(ctx, proj2.ID))
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
	require.NoError(t, db.DeleteOrganization(ctx, otherOrg.Name))
	for _, u := range []*database.User{adminUser, viewerUser, outsider} {
		require.NoError(t, db.DeleteUser(ctx, u.ID))
	}
}

func testConnectorOAuth(t *testing.T, db database.DB) {
	ctx := context.Background()
	_, projectID, userID := seed(t, db)

	// Clients are unique per connector and configuration hash; a duplicate insert returns the existing client
	c1, err := db.FindOrInsertConnectorOAuthClient(ctx, &database.InsertConnectorOAuthClientOptions{
		ProjectID:  projectID,
		Connector:  "notion",
		ConfigHash: "hash1",
		Client:     []byte(`{"client_id":"a"}`),
	})
	require.NoError(t, err)
	require.Equal(t, `{"client_id":"a"}`, string(c1.Client))
	dup, err := db.FindOrInsertConnectorOAuthClient(ctx, &database.InsertConnectorOAuthClientOptions{
		ProjectID:  projectID,
		Connector:  "notion",
		ConfigHash: "hash1",
		Client:     []byte(`{"client_id":"b"}`),
	})
	require.NoError(t, err)
	require.Equal(t, c1.ID, dup.ID)
	require.Equal(t, `{"client_id":"a"}`, string(dup.Client))
	c2, err := db.FindOrInsertConnectorOAuthClient(ctx, &database.InsertConnectorOAuthClientOptions{
		ProjectID:  projectID,
		Connector:  "notion",
		ConfigHash: "hash2",
		Client:     []byte(`{"client_id":"c"}`),
	})
	require.NoError(t, err)

	found, err := db.FindConnectorOAuthClient(ctx, projectID, "notion", "hash1")
	require.NoError(t, err)
	require.Equal(t, c1.ID, found.ID)
	require.Equal(t, `{"client_id":"a"}`, string(found.Client))
	_, err = db.FindConnectorOAuthClient(ctx, projectID, "linear", "hash1")
	require.ErrorIs(t, err, database.ErrNotFound)

	// Tokens are unique per client and user, and are replaced on upsert
	_, err = db.UpsertConnectorOAuthToken(ctx, &database.UpsertConnectorOAuthTokenOptions{OAuthClientID: c1.ID, UserID: userID, Token: []byte(`{"access_token":"t1"}`)})
	require.NoError(t, err)
	_, err = db.UpsertConnectorOAuthToken(ctx, &database.UpsertConnectorOAuthTokenOptions{OAuthClientID: c1.ID, UserID: userID, Token: []byte(`{"access_token":"t2"}`)})
	require.NoError(t, err)
	_, err = db.UpsertConnectorOAuthToken(ctx, &database.UpsertConnectorOAuthTokenOptions{OAuthClientID: c2.ID, UserID: userID, Token: []byte(`{"access_token":"t3"}`)})
	require.NoError(t, err)
	tok, err := db.FindConnectorOAuthToken(ctx, c1.ID, userID)
	require.NoError(t, err)
	require.Equal(t, `{"access_token":"t2"}`, string(tok.Token))

	require.NoError(t, db.DeleteConnectorOAuthToken(ctx, c1.ID, userID))
	_, err = db.FindConnectorOAuthToken(ctx, c1.ID, userID)
	require.ErrorIs(t, err, database.ErrNotFound)
	require.ErrorIs(t, db.DeleteConnectorOAuthToken(ctx, c1.ID, userID), database.ErrNotFound)

	// A connector has a client per configuration; clients without tokens are deleted, except the current one
	clients, err := db.FindConnectorOAuthClients(ctx, projectID, "notion")
	require.NoError(t, err)
	require.Len(t, clients, 2)
	require.NoError(t, db.DeleteConnectorOAuthClientsWithoutTokens(ctx, projectID, "notion", "hash1"))
	clients, err = db.FindConnectorOAuthClients(ctx, projectID, "notion")
	require.NoError(t, err)
	require.Len(t, clients, 2, "c1 is current and c2 holds a token")
	require.NoError(t, db.DeleteConnectorOAuthClientsWithoutTokens(ctx, projectID, "notion", "hash2"))
	_, err = db.FindConnectorOAuthClientByID(ctx, c1.ID)
	require.ErrorIs(t, err, database.ErrNotFound)
	_, err = db.FindConnectorOAuthClientByID(ctx, c2.ID)
	require.NoError(t, err)

	// Deleting a client deletes its tokens
	require.NoError(t, db.DeleteConnectorOAuthClient(ctx, c2.ID))
	_, err = db.FindConnectorOAuthToken(ctx, c2.ID, userID)
	require.ErrorIs(t, err, database.ErrNotFound)
}

func testSlack(t *testing.T, db database.DB) {
	ctx := context.Background()
	conn := db.(*connection)

	user1, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "slack-user1@example.com"})
	require.NoError(t, err)
	user2, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "slack-user2@example.com"})
	require.NoError(t, err)
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "slack-org"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteOrganization(ctx, org.Name)) }()
	otherOrg, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "slack-other-org"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteOrganization(ctx, otherOrg.Name)) }()
	proj1, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "slack-proj1"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteProject(ctx, proj1.ID)) }()
	proj2, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "slack-proj2"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteProject(ctx, proj2.ID)) }()

	install := func(orgID, teamID string) (*database.SlackInstallation, error) {
		return db.UpsertSlackInstallation(ctx, &database.UpsertSlackInstallationOptions{
			OrgID:             orgID,
			TeamID:            teamID,
			TeamName:          "Example",
			TeamURL:           "https://example.slack.com/",
			AppID:             "A1",
			BotUserID:         "UBOT",
			BotToken:          "xoxb-" + teamID,
			Scopes:            []string{"chat:write", "im:history"},
			InstalledByUserID: &user1.ID,
		})
	}

	// The bot token is encrypted at rest and decrypted when read
	inst, err := install(org.ID, "T1")
	require.NoError(t, err)
	require.Equal(t, "xoxb-T1", inst.BotToken)
	require.Equal(t, []string{"chat:write", "im:history"}, inst.Scopes)
	require.True(t, inst.Enabled)
	var stored, keyID string
	require.NoError(t, conn.db.QueryRowxContext(ctx, "SELECT bot_token, bot_token_encryption_key_id FROM slack_installations WHERE id=$1", inst.ID).Scan(&stored, &keyID))
	require.NotEqual(t, "xoxb-T1", stored)
	require.NotEmpty(t, keyID)
	for _, find := range []func() (*database.SlackInstallation, error){
		func() (*database.SlackInstallation, error) { return db.FindSlackInstallation(ctx, inst.ID) },
		func() (*database.SlackInstallation, error) { return db.FindSlackInstallationForOrg(ctx, org.ID) },
		func() (*database.SlackInstallation, error) { return db.FindSlackInstallationForTeam(ctx, "T1") },
	} {
		found, err := find()
		require.NoError(t, err)
		require.Equal(t, inst.ID, found.ID)
		require.Equal(t, "xoxb-T1", found.BotToken)
	}

	// A workspace is connected to one organization
	_, err = install(otherOrg.ID, "T1")
	require.ErrorIs(t, err, database.ErrNotUnique)

	// Pausing, then installing again, resumes the installation and keeps its ID
	inst, err = db.UpdateSlackInstallationEnabled(ctx, inst.ID, false)
	require.NoError(t, err)
	require.False(t, inst.Enabled)
	again, err := install(org.ID, "T1")
	require.NoError(t, err)
	require.Equal(t, inst.ID, again.ID)
	require.True(t, again.Enabled)

	// Connecting another Rill user clears the default project; reconnecting the same user keeps it
	_, err = db.FindSlackUserLink(ctx, inst.ID, "U1")
	require.ErrorIs(t, err, database.ErrNotFound)
	link, err := db.UpsertSlackUserLink(ctx, &database.UpsertSlackUserLinkOptions{InstallationID: inst.ID, SlackUserID: "U1", UserID: user1.ID})
	require.NoError(t, err)
	require.Nil(t, link.DefaultProjectID)
	link, err = db.UpdateSlackUserLinkDefaultProject(ctx, inst.ID, "U1", &proj1.ID)
	require.NoError(t, err)
	require.Equal(t, proj1.ID, *link.DefaultProjectID)
	link, err = db.UpsertSlackUserLink(ctx, &database.UpsertSlackUserLinkOptions{InstallationID: inst.ID, SlackUserID: "U1", UserID: user1.ID})
	require.NoError(t, err)
	require.Equal(t, proj1.ID, *link.DefaultProjectID)
	link, err = db.UpsertSlackUserLink(ctx, &database.UpsertSlackUserLinkOptions{InstallationID: inst.ID, SlackUserID: "U1", UserID: user2.ID})
	require.NoError(t, err)
	require.Equal(t, user2.ID, link.UserID)
	require.Nil(t, link.DefaultProjectID)
	count, err := db.CountSlackUserLinks(ctx, inst.ID)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	// Answers in a thread run one at a time, and the thread keeps its project and conversation
	acquire := func(userID, projectID string, busyUntil time.Time) (*database.SlackThread, bool, error) {
		return db.AcquireSlackThread(ctx, &database.AcquireSlackThreadOptions{
			InstallationID: inst.ID,
			ChannelID:      "D1",
			ThreadTS:       "1700000000.000100",
			UserID:         userID,
			ProjectID:      projectID,
			BusyUntil:      busyUntil,
		})
	}
	thread, ok, err := acquire(user1.ID, proj1.ID, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, proj1.ID, thread.ProjectID)
	require.Empty(t, thread.ConversationID)
	_, ok, err = acquire(user1.ID, proj1.ID, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.False(t, ok, "the thread is busy")
	require.NoError(t, db.ReleaseSlackThread(ctx, thread.ID, "conv1"))
	thread, ok, err = acquire(user1.ID, proj2.ID, time.Now().Add(-time.Second))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, proj1.ID, thread.ProjectID)
	require.Equal(t, "conv1", thread.ConversationID)
	// A lease that has run out (e.g. after a crash) doesn't block the thread
	_, ok, err = acquire(user1.ID, proj1.ID, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, db.ReleaseSlackThread(ctx, thread.ID, ""))
	found, err := db.FindSlackThread(ctx, inst.ID, "D1", "1700000000.000100", user1.ID)
	require.NoError(t, err)
	require.Equal(t, "conv1", found.ConversationID)
	require.Nil(t, found.BusyUntil)
	// Another user in the same thread gets their own conversation
	other, ok, err := acquire(user2.ID, proj2.ID, time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	require.NotEqual(t, thread.ID, other.ID)
	require.Equal(t, proj2.ID, other.ProjectID)

	// A channel is connected to one project at a time
	_, err = db.FindSlackChannel(ctx, inst.ID, "C1")
	require.ErrorIs(t, err, database.ErrNotFound)
	channel, err := db.UpsertSlackChannel(ctx, &database.UpsertSlackChannelOptions{InstallationID: inst.ID, ChannelID: "C1", ProjectID: proj1.ID, Explore: "", ConnectedByUserID: &user1.ID})
	require.NoError(t, err)
	require.Equal(t, proj1.ID, channel.ProjectID)
	channel, err = db.UpsertSlackChannel(ctx, &database.UpsertSlackChannelOptions{InstallationID: inst.ID, ChannelID: "C1", ProjectID: proj2.ID, Explore: "sales", ConnectedByUserID: &user2.ID})
	require.NoError(t, err)
	require.Equal(t, proj2.ID, channel.ProjectID)
	require.Equal(t, "sales", channel.Explore)
	found2, err := db.FindSlackChannel(ctx, inst.ID, "C1")
	require.NoError(t, err)
	require.Equal(t, user2.ID, *found2.ConnectedByUserID)
	require.NoError(t, db.DeleteSlackChannel(ctx, inst.ID, "C1"))
	require.ErrorIs(t, db.DeleteSlackChannel(ctx, inst.ID, "C1"), database.ErrNotFound)

	// Installing into another workspace drops the connections and threads of the previous one
	moved, err := install(org.ID, "T2")
	require.NoError(t, err)
	require.NotEqual(t, inst.ID, moved.ID)
	_, err = db.FindSlackUserLink(ctx, inst.ID, "U1")
	require.ErrorIs(t, err, database.ErrNotFound)
	_, err = db.FindSlackThread(ctx, inst.ID, "D1", "1700000000.000100", user1.ID)
	require.ErrorIs(t, err, database.ErrNotFound)
	_, err = db.FindSlackInstallationForTeam(ctx, "T1")
	require.ErrorIs(t, err, database.ErrNotFound)

	require.NoError(t, db.DeleteSlackInstallation(ctx, moved.ID))
	_, err = db.FindSlackInstallationForOrg(ctx, org.ID)
	require.ErrorIs(t, err, database.ErrNotFound)
}

func testEmbedUsers(t *testing.T, db database.DB) {
	ctx := context.Background()
	conn := db.(*connection)

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "embed-users"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteOrganization(ctx, org.Name)) }()
	proj, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "embed-users"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteProject(ctx, proj.ID)) }()
	projectID := proj.ID

	_, err = db.FindEmbedUser(ctx, "ext_1")
	require.ErrorIs(t, err, database.ErrNotFound)

	// Insert with attributes
	inserted, err := db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_1",
		ProjectID:      projectID,
		ExternalUserID: "tenant1:user1",
		Attributes:     map[string]any{"tenant": "t1"},
	})
	require.NoError(t, err)
	u, err := db.FindEmbedUser(ctx, "ext_1")
	require.NoError(t, err)
	require.Equal(t, u, inserted)
	require.Equal(t, projectID, u.ProjectID)
	require.Equal(t, "tenant1:user1", u.ExternalUserID)
	require.Nil(t, u.Email)
	require.Equal(t, map[string]any{"tenant": "t1"}, u.Attributes)

	// An unchanged identity within a day doesn't write, and returns the existing row
	u2, err := db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_1",
		ProjectID:      projectID,
		ExternalUserID: "tenant1:user1",
		Attributes:     map[string]any{"tenant": "t1"},
	})
	require.NoError(t, err)
	require.Equal(t, u, u2)

	// Changed attributes are written, and the updated row is returned
	u2, err = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_1",
		ProjectID:      projectID,
		ExternalUserID: "tenant1:user1",
		Attributes:     map[string]any{"tenant": "t2"},
	})
	require.NoError(t, err)
	require.Equal(t, map[string]any{"tenant": "t2"}, u2.Attributes)
	require.True(t, u2.UpdatedOn.After(u.UpdatedOn))

	// Switching to an email clears the attributes
	email := "user1@example.com"
	_, err = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_1",
		ProjectID:      projectID,
		ExternalUserID: "tenant1:user1",
		Email:          &email,
	})
	require.NoError(t, err)
	u, err = db.FindEmbedUser(ctx, "ext_1")
	require.NoError(t, err)
	require.Equal(t, email, *u.Email)
	require.Nil(t, u.Attributes)

	// Empty attributes are stored as NULL, so they don't count as a change
	_, err = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_1",
		ProjectID:      projectID,
		ExternalUserID: "tenant1:user1",
		Email:          &email,
		Attributes:     map[string]any{},
	})
	require.NoError(t, err)
	u2, err = db.FindEmbedUser(ctx, "ext_1")
	require.NoError(t, err)
	require.Equal(t, u.UpdatedOn, u2.UpdatedOn)

	// An unchanged identity bumps last_seen_on when it is more than a day old
	_, err = conn.db.ExecContext(ctx, "UPDATE embed_users SET last_seen_on = now() - INTERVAL '2 days' WHERE id = 'ext_1'")
	require.NoError(t, err)
	_, err = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_1",
		ProjectID:      projectID,
		ExternalUserID: "tenant1:user1",
		Email:          &email,
	})
	require.NoError(t, err)
	u2, err = db.FindEmbedUser(ctx, "ext_1")
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), u2.LastSeenOn, time.Minute)

	// Virtual files reference their embed owner, which blocks deleting the embed user until the files are soft-deleted
	ownerID := "ext_1"
	err = db.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:    projectID,
		Environment:  "prod",
		Path:         "reports/r1.yaml",
		Data:         []byte("type: report"),
		EmbedOwnerID: &ownerID,
	})
	require.NoError(t, err)
	vf, err := db.FindVirtualFile(ctx, projectID, "prod", "reports/r1.yaml")
	require.NoError(t, err)
	require.Equal(t, ownerID, *vf.EmbedOwnerID)
	_, err = conn.db.ExecContext(ctx, "DELETE FROM embed_users WHERE id = 'ext_1'")
	require.Error(t, err)
	envs, err := db.UpdateVirtualFilesDeletedByEmbedOwner(ctx, projectID, "ext_1")
	require.NoError(t, err)
	require.Equal(t, []string{"prod"}, envs)
	vf, err = db.FindVirtualFile(ctx, projectID, "prod", "reports/r1.yaml")
	require.NoError(t, err)
	require.True(t, vf.Deleted)
	require.Nil(t, vf.EmbedOwnerID)
	_, err = conn.db.ExecContext(ctx, "DELETE FROM embed_users WHERE id = 'ext_1'")
	require.NoError(t, err)

	// An external user ID of the maximum size that GetIFrame accepts (2048 bytes) fits in the unique index on it.
	// The ID is random, since Postgres compresses large index entries and only rejects those that are still too large.
	longID := make([]byte, 1536)
	_, err = rand.Read(longID)
	require.NoError(t, err)
	externalUserID := base64.RawURLEncoding.EncodeToString(longID)
	require.Len(t, externalUserID, 2048)
	_, err = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_2",
		ProjectID:      projectID,
		ExternalUserID: externalUserID,
	})
	require.NoError(t, err)
	u, err = db.FindEmbedUser(ctx, "ext_2")
	require.NoError(t, err)
	require.Equal(t, externalUserID, u.ExternalUserID)

	// Only users marked as deleting can be deleted
	require.ErrorIs(t, db.DeleteEmbedUser(ctx, "ext_2"), database.ErrNotFound)

	// A user marked as deleting is hidden from FindEmbedUser, and upserts don't undo the mark or update the user
	deletedOn, err := db.UpdateEmbedUserDeleted(ctx, "ext_2")
	require.NoError(t, err)
	_, err = db.FindEmbedUser(ctx, "ext_2")
	require.ErrorIs(t, err, database.ErrNotFound)
	u, err = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
		ID:             "ext_2",
		ProjectID:      projectID,
		ExternalUserID: externalUserID,
		Email:          &email,
	})
	require.NoError(t, err)
	require.Equal(t, deletedOn, *u.DeletedOn)
	require.Nil(t, u.Email)

	// Marking a user as deleting again keeps the original time, so retries of the deletion dedupe
	deletedOn2, err := db.UpdateEmbedUserDeleted(ctx, "ext_2")
	require.NoError(t, err)
	require.Equal(t, deletedOn, deletedOn2)

	// Deleting fails while the user owns a virtual file in any environment, until the file is soft-deleted
	ownerID = "ext_2"
	err = db.UpsertVirtualFile(ctx, &database.InsertVirtualFileOptions{
		ProjectID:    projectID,
		Environment:  "dev",
		Path:         "personal/c1.yaml",
		Data:         []byte("type: canvas"),
		EmbedOwnerID: &ownerID,
	})
	require.NoError(t, err)
	require.Error(t, db.DeleteEmbedUser(ctx, "ext_2"))
	envs, err = db.UpdateVirtualFilesDeletedByEmbedOwner(ctx, projectID, "ext_2")
	require.NoError(t, err)
	require.Equal(t, []string{"dev"}, envs)
	require.NoError(t, db.DeleteEmbedUser(ctx, "ext_2"))
	_, err = db.FindEmbedUserIncludingDeleted(ctx, "ext_2")
	require.ErrorIs(t, err, database.ErrNotFound)
}

// testEmbedUsersConcurrentUpsert tests that concurrent first upserts of the same embed user all succeed, store one row, and return it.
// It covers a host page that loads several iframes in parallel for an external user that isn't stored yet.
func testEmbedUsersConcurrentUpsert(t *testing.T, db database.DB) {
	ctx := context.Background()
	conn := db.(*connection)

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "embed-users-concurrent"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteOrganization(ctx, org.Name)) }()
	proj, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "embed-users-concurrent"})
	require.NoError(t, err)
	defer func() { require.NoError(t, db.DeleteProject(ctx, proj.ID)) }()

	// The race window is narrow, so it takes many new users to hit it reliably.
	// Two calls per user keep the test fast, since database/sql only keeps two idle connections by default.
	const users = 200
	const callsPerUser = 2
	for i := range users {
		// Every other user gets calls with different identities, in which case the identity of any one call may be stored.
		identities := make([]map[string]any, callsPerUser)
		for j := range callsPerUser {
			identities[j] = map[string]any{"tenant": "t1"}
			if i%2 == 1 {
				identities[j]["call"] = float64(j)
			}
		}

		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, callsPerUser)
		res := make([]*database.EmbedUser, callsPerUser)
		for j := range callsPerUser {
			wg.Go(func() {
				<-start
				res[j], errs[j] = db.UpsertEmbedUser(ctx, &database.UpsertEmbedUserOptions{
					ID:             fmt.Sprintf("ext_concurrent_%d", i),
					ProjectID:      proj.ID,
					ExternalUserID: fmt.Sprintf("user%d", i),
					Attributes:     identities[j],
				})
			})
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			require.NoError(t, err)
		}

		u, err := db.FindEmbedUser(ctx, fmt.Sprintf("ext_concurrent_%d", i))
		require.NoError(t, err)
		require.Equal(t, proj.ID, u.ProjectID)
		require.Equal(t, fmt.Sprintf("user%d", i), u.ExternalUserID)
		require.Nil(t, u.Email)
		require.Contains(t, identities, u.Attributes)
		// Embed tokens are tied to the creation time, so every call must return the stored row's.
		for _, r := range res {
			require.Equal(t, u.CreatedOn, r.CreatedOn)
		}
	}

	var count int
	err = conn.db.QueryRowxContext(ctx, "SELECT count(*) FROM embed_users WHERE project_id = $1", proj.ID).Scan(&count)
	require.NoError(t, err)
	require.Equal(t, users, count)
}

func testUpsertProjectVariable(t *testing.T, db database.DB) {
	_, projectID, userID := seed(t, db)

	ctx := context.Background()
	// create project variables
	vars, err := db.UpsertProjectVariable(ctx, projectID, "", map[string]string{"foo1": "bar1", "foo2": "bar2", "foo3": "bar3"}, userID)
	require.NoError(t, err)

	require.Equal(t, len(vars), 3)

	// update some variables
	vars, err = db.UpsertProjectVariable(ctx, projectID, "prod", map[string]string{"foo1": "baz1", "foo2": "baz2"}, userID)
	require.NoError(t, err)
	require.Equal(t, len(vars), 2)

	// update some dev variables
	vars, err = db.UpsertProjectVariable(ctx, projectID, "dev", map[string]string{"foo3": "bad3"}, userID)
	require.NoError(t, err)
	require.Equal(t, len(vars), 1)

	// find all variables
	vars, err = db.FindProjectVariables(ctx, projectID, nil)
	require.NoError(t, err)
	require.Equal(t, len(vars), 6)

	// find project variables
	env := "prod"
	vars, err = db.FindProjectVariables(ctx, projectID, &env)
	require.NoError(t, err)

	require.Equal(t, len(vars), 3)
	for _, v := range vars {
		switch v.Name {
		case "foo1":
			require.Equal(t, "baz1", string(v.Value))
		case "foo2":
			require.Equal(t, "baz2", string(v.Value))
		case "foo3":
			require.Equal(t, "bar3", string(v.Value))
		}
	}

	err = db.DeleteProjectVariables(ctx, projectID, "", []string{"foo1", "foo2", "foo3", "foo4"})
	require.NoError(t, err)

	// find project variables
	vars, err = db.FindProjectVariables(ctx, projectID, &env)
	require.NoError(t, err)
	require.Equal(t, len(vars), 2)

	err = db.DeleteProjectVariables(ctx, projectID, "prod", []string{"foo1", "foo2", "foo3", "foo4"})
	require.NoError(t, err)

	// find project variables
	vars, err = db.FindProjectVariables(ctx, projectID, &env)
	require.NoError(t, err)
	require.Equal(t, len(vars), 0)

	// cleanup
	require.NoError(t, db.DeleteProject(ctx, projectID))
	require.NoError(t, db.DeleteOrganization(ctx, "alpha"))
	require.NoError(t, db.DeleteUser(ctx, userID))
}

func testManagedGitRepos(t *testing.T, db database.DB) {
	// create a user with random email id
	user, err := db.InsertUser(context.Background(), &database.InsertUserOptions{Email: fmt.Sprintf("user%d@rilldata.com", time.Now().UnixNano())})
	require.NoError(t, err)

	// add some orgs
	org1, err := db.InsertOrganization(context.Background(), &database.InsertOrganizationOptions{
		Name:            "test-mgd-repo-1",
		CreatedByUserID: &user.ID,
	})
	require.NoError(t, err)

	org2, err := db.InsertOrganization(context.Background(), &database.InsertOrganizationOptions{
		Name:            "test-mgd-repo-2",
		CreatedByUserID: &user.ID,
	})
	require.NoError(t, err)

	org3, err := db.InsertOrganization(context.Background(), &database.InsertOrganizationOptions{
		Name:            "test-mgd-repo-3",
		CreatedByUserID: &user.ID,
	})
	require.NoError(t, err)

	// insert some repos
	m1, err := db.InsertManagedGitRepo(context.Background(), &database.InsertManagedGitRepoOptions{
		OrgID:   org1.ID,
		Remote:  "https://github.com/rilldata/rill.git",
		OwnerID: user.ID,
	})
	require.NoError(t, err)

	m2, err := db.InsertManagedGitRepo(context.Background(), &database.InsertManagedGitRepoOptions{
		OrgID:   org2.ID,
		Remote:  "https://github.com/rilldata/rill2.git",
		OwnerID: user.ID,
	})
	require.NoError(t, err)

	// there are no unused repos because just created
	mgdRepos, err := db.FindUnusedManagedGitRepos(context.Background(), 100)
	require.NoError(t, err)
	require.Equal(t, 0, len(mgdRepos))

	m3, err := db.InsertManagedGitRepo(context.Background(), &database.InsertManagedGitRepoOptions{
		OrgID:   org3.ID,
		Remote:  "https://github.com/rilldata/rill3.git",
		OwnerID: user.ID,
	})
	require.NoError(t, err)

	// create projects using the repos
	p1, err := db.InsertProject(context.Background(), &database.InsertProjectOptions{
		OrganizationID:   org1.ID,
		Name:             "test-mgd-repo-1",
		ManagedGitRepoID: &m1.ID,
	})
	require.NoError(t, err)

	p3, err := db.InsertProject(context.Background(), &database.InsertProjectOptions{
		OrganizationID:   org3.ID,
		Name:             "test-mgd-repo-3",
		ManagedGitRepoID: &m3.ID,
	})
	require.NoError(t, err)

	// verify 3 repos exist
	repos, err := db.CountManagedGitRepos(context.Background(), org1.ID)
	require.NoError(t, err)
	require.Equal(t, 1, repos)
	repos, err = db.CountManagedGitRepos(context.Background(), org2.ID)
	require.NoError(t, err)
	require.Equal(t, 1, repos)
	repos, err = db.CountManagedGitRepos(context.Background(), org3.ID)
	require.NoError(t, err)
	require.Equal(t, 1, repos)

	// delete org
	require.NoError(t, db.DeleteProject(context.Background(), p3.ID))
	require.NoError(t, db.DeleteOrganization(context.Background(), org3.Name))

	// the mgd repo still exists but org_id is set to null
	repo, err := db.FindManagedGitRepo(context.Background(), "https://github.com/rilldata/rill3.git")
	require.NoError(t, err)
	var res *string = nil
	require.Equal(t, repo.OrgID, res)

	// there are no unused repos because just created
	mgdRepos, err = db.FindUnusedManagedGitRepos(context.Background(), 100)
	require.NoError(t, err)
	require.Equal(t, 0, len(mgdRepos))

	// manually update updated_at to old date for managed repos
	_, err = db.(*connection).db.Exec("UPDATE managed_git_repos SET updated_on = NOW() - INTERVAL '10 DAY'")
	require.NoError(t, err)

	// now we should see 2 unused repos(m2 and m3)
	mgdRepos, err = db.FindUnusedManagedGitRepos(context.Background(), 100)
	require.NoError(t, err)
	require.Equal(t, 2, len(mgdRepos))
	var ids []string
	for _, repo := range mgdRepos {
		ids = append(ids, repo.ID)
	}
	require.NotContains(t, m1.ID, ids)

	// cleanup
	require.NoError(t, db.DeleteProject(context.Background(), p1.ID))
	require.NoError(t, db.DeleteOrganization(context.Background(), org1.Name))
	require.NoError(t, db.DeleteOrganization(context.Background(), org2.Name))
	require.NoError(t, db.DeleteUser(context.Background(), user.ID))
	require.NoError(t, db.DeleteManagedGitRepos(context.Background(), []string{m1.ID, m2.ID, m3.ID}))
}

func testOrganizationMemberUserAttributes(t *testing.T, db database.DB) {
	ctx := context.Background()

	// Create test data
	user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test@rilldata.com"})
	require.NoError(t, err)

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test-org"})
	require.NoError(t, err)

	role, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)

	// Add user to organization
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, nil, false)
	require.NoError(t, err)

	t.Run("GetOrganizationMemberUserAttributes - no attributes", func(t *testing.T) {
		member, err := db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 1, "")
		require.NoError(t, err)
		require.Len(t, member, 1)
		require.Equal(t, user.Email, member[0].Email)
	})

	attributes := map[string]any{"attr1": "value1", "attr2": "value2"}

	t.Run("UpdateOrganizationMemberUserAttributes - add attributes to existing user", func(t *testing.T) {
		_, err = db.UpdateOrganizationMemberUserAttributes(ctx, org.ID, user.ID, attributes)
		require.NoError(t, err)
	})

	t.Run("GetOrganizationMemberUserAttributes - with attributes", func(t *testing.T) {
		member, err := db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 1, "")
		require.NoError(t, err)
		require.Len(t, member, 1)
		require.Equal(t, user.Email, member[0].Email)
		require.Equal(t, attributes, member[0].Attributes)
	})

	t.Run("UpdateOrganizationMemberUserAttributes - update attributes of existing user", func(t *testing.T) {
		attributes["attr1"] = "new-value1"
		_, err = db.UpdateOrganizationMemberUserAttributes(ctx, org.ID, user.ID, attributes)
		require.NoError(t, err)
	})

	t.Run("GetOrganizationMemberUserAttributes - with updated attributes", func(t *testing.T) {
		member, err := db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 1, "")
		require.NoError(t, err)
		require.Len(t, member, 1)
		require.Equal(t, user.Email, member[0].Email)
		require.Equal(t, attributes, member[0].Attributes)
	})

	// Cleanup
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
	require.NoError(t, db.DeleteUser(ctx, user.ID))
}

// testNilAttributes checks that nil attribute maps are written to NOT NULL JSONB columns as before the move to pgx v5,
// which encodes a nil map argument as SQL NULL instead of a JSON null.
func testNilAttributes(t *testing.T, db database.DB) {
	ctx := context.Background()

	user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "nil-attrs@rilldata.com"})
	require.NoError(t, err)
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "nil-attrs"})
	require.NoError(t, err)
	role, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)
	proj, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "nil-attrs"})
	require.NoError(t, err)

	t.Run("InsertOrganizationMemberUser if not exists", func(t *testing.T) {
		inserted, err := db.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, nil, true)
		require.NoError(t, err)
		require.True(t, inserted)

		members, err := db.FindOrganizationMemberUsers(ctx, org.ID, "", true, "", 1, "")
		require.NoError(t, err)
		require.Len(t, members, 1)
		require.Empty(t, members[0].Attributes)
	})

	t.Run("InsertMagicAuthToken without attributes", func(t *testing.T) {
		tkn, err := db.InsertMagicAuthToken(ctx, &database.InsertMagicAuthTokenOptions{
			ID:         uuid.NewString(),
			SecretHash: []byte("hash"),
			ProjectID:  proj.ID,
		})
		require.NoError(t, err)
		require.Nil(t, tkn.Attributes)
		require.Equal(t, []string{}, tkn.Fields)

		tkn, err = db.FindMagicAuthToken(ctx, tkn.ID, false)
		require.NoError(t, err)
		require.Nil(t, tkn.Attributes)
		require.Equal(t, []string{}, tkn.Fields)
	})

	t.Run("InsertMagicAuthToken with attributes and fields", func(t *testing.T) {
		attrs := map[string]any{"email": "nil-attrs@rilldata.com"}
		fields := []string{"a", "b c", "d,e"}
		tkn, err := db.InsertMagicAuthToken(ctx, &database.InsertMagicAuthTokenOptions{
			ID:         uuid.NewString(),
			SecretHash: []byte("hash"),
			ProjectID:  proj.ID,
			Attributes: attrs,
			Fields:     fields,
		})
		require.NoError(t, err)

		tkn, err = db.FindMagicAuthToken(ctx, tkn.ID, false)
		require.NoError(t, err)
		require.Equal(t, attrs, tkn.Attributes)
		require.Equal(t, fields, tkn.Fields)
	})

	require.NoError(t, db.DeleteProject(ctx, proj.ID))
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
	require.NoError(t, db.DeleteUser(ctx, user.ID))
}

func testOrganizationInviteAttributes(t *testing.T, db database.DB) {
	ctx := context.Background()

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test-invite-attrs-org"})
	require.NoError(t, err)

	role, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)

	email := "invitee-attrs@rilldata.com"
	attributes := map[string]any{"attr1": "value1", "attr2": "value2"}

	t.Run("InsertOrganizationInvite with attributes", func(t *testing.T) {
		err := db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
			Email:      email,
			OrgID:      org.ID,
			RoleID:     role.ID,
			Attributes: attributes,
		})
		require.NoError(t, err)

		invite, err := db.FindOrganizationInvite(ctx, org.ID, email)
		require.NoError(t, err)
		require.Equal(t, attributes, invite.Attributes)

		invites, err := db.FindOrganizationInvitesByEmail(ctx, email)
		require.NoError(t, err)
		require.Len(t, invites, 1)
		require.Equal(t, attributes, invites[0].Attributes)

		invitesWithRole, err := db.FindOrganizationInvites(ctx, org.ID, "", 10)
		require.NoError(t, err)
		require.Len(t, invitesWithRole, 1)
		require.Equal(t, attributes, invitesWithRole[0].Attributes)
	})

	t.Run("UpdateOrganizationInviteAttributes", func(t *testing.T) {
		invite, err := db.FindOrganizationInvite(ctx, org.ID, email)
		require.NoError(t, err)

		updated := map[string]any{"attr1": "new-value1"}
		require.NoError(t, db.UpdateOrganizationInviteAttributes(ctx, invite.ID, updated))

		invite, err = db.FindOrganizationInvite(ctx, org.ID, email)
		require.NoError(t, err)
		require.Equal(t, updated, invite.Attributes)
	})

	t.Run("InsertOrganizationInvite without attributes normalizes to empty map", func(t *testing.T) {
		email2 := "invitee-no-attrs@rilldata.com"
		err := db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
			Email:  email2,
			OrgID:  org.ID,
			RoleID: role.ID,
		})
		require.NoError(t, err)

		invite, err := db.FindOrganizationInvite(ctx, org.ID, email2)
		require.NoError(t, err)
		require.NotNil(t, invite.Attributes)
		require.Empty(t, invite.Attributes)
	})

	t.Run("InsertOrganizationInvite rejects invalid attributes", func(t *testing.T) {
		err := db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
			Email:      "invitee-invalid-attrs@rilldata.com",
			OrgID:      org.ID,
			RoleID:     role.ID,
			Attributes: map[string]any{"invalid-key": "value"},
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid attribute key")
	})

	// Cleanup
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
}

func testOrganizationInviteUsergroups(t *testing.T, db database.DB) {
	ctx := context.Background()

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test-invite-groups-org"})
	require.NoError(t, err)

	role, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)

	g1, err := db.InsertUsergroup(ctx, &database.InsertUsergroupOptions{OrgID: org.ID, Name: "g1"})
	require.NoError(t, err)
	g2, err := db.InsertUsergroup(ctx, &database.InsertUsergroupOptions{OrgID: org.ID, Name: "g2"})
	require.NoError(t, err)

	email := "invitee-groups@rilldata.com"

	t.Run("InsertOrganizationInvite with usergroups", func(t *testing.T) {
		err := db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
			Email:        email,
			OrgID:        org.ID,
			RoleID:       role.ID,
			UsergroupIDs: []string{g2.ID, g1.ID},
		})
		require.NoError(t, err)

		invite, err := db.FindOrganizationInvite(ctx, org.ID, email)
		require.NoError(t, err)
		require.Equal(t, []string{g2.ID, g1.ID}, invite.UsergroupIDs)

		// The display-friendly listing resolves names, sorted by name
		invitesWithRole, err := db.FindOrganizationInvites(ctx, org.ID, "", 10)
		require.NoError(t, err)
		require.Len(t, invitesWithRole, 1)
		require.Equal(t, []string{"g1", "g2"}, invitesWithRole[0].Usergroups)
	})

	t.Run("InsertOrganizationInvite without usergroups normalizes to empty slice", func(t *testing.T) {
		email2 := "invitee-no-groups@rilldata.com"
		err := db.InsertOrganizationInvite(ctx, &database.InsertOrganizationInviteOptions{
			Email:  email2,
			OrgID:  org.ID,
			RoleID: role.ID,
		})
		require.NoError(t, err)

		invite, err := db.FindOrganizationInvite(ctx, org.ID, email2)
		require.NoError(t, err)
		require.Empty(t, invite.UsergroupIDs)

		invitesWithRole, err := db.FindOrganizationInvites(ctx, org.ID, "", 10)
		require.NoError(t, err)
		require.Len(t, invitesWithRole, 2)
		for _, inv := range invitesWithRole {
			if inv.Email == email2 {
				require.Empty(t, inv.Usergroups)
			}
		}
		require.NoError(t, db.DeleteOrganizationInvite(ctx, invite.ID, "", nil))
	})

	t.Run("FindUsergroupMemberUsers includes pending invitees", func(t *testing.T) {
		user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "member-groups@rilldata.com"})
		require.NoError(t, err)
		_, err = db.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, nil, false)
		require.NoError(t, err)

		// Batch insert is idempotent
		require.NoError(t, db.InsertUsergroupsMemberUser(ctx, user.ID, []string{g1.ID, g2.ID}))
		require.NoError(t, db.InsertUsergroupsMemberUser(ctx, user.ID, []string{g1.ID}))
		require.NoError(t, db.InsertUsergroupsMemberUser(ctx, user.ID, nil))

		members, err := db.FindUsergroupMemberUsers(ctx, g1.ID, "", 10)
		require.NoError(t, err)
		require.Len(t, members, 2)
		// Ordered by email: invitee-groups@ sorts before member-groups@
		require.Equal(t, email, members[0].Email)
		require.True(t, members[0].PendingAcceptance)
		require.Empty(t, members[0].ID)
		require.Equal(t, user.Email, members[1].Email)
		require.False(t, members[1].PendingAcceptance)
		require.Equal(t, user.ID, members[1].ID)

		// Pagination by email spans both real and pending members
		page, err := db.FindUsergroupMemberUsers(ctx, g1.ID, email, 10)
		require.NoError(t, err)
		require.Len(t, page, 1)
		require.Equal(t, user.Email, page[0].Email)
	})

	t.Run("DeleteUsergroup scrubs pending invites", func(t *testing.T) {
		require.NoError(t, db.DeleteUsergroup(ctx, g2.ID, nil))

		invite, err := db.FindOrganizationInvite(ctx, org.ID, email)
		require.NoError(t, err)
		require.Equal(t, []string{g1.ID}, invite.UsergroupIDs)
	})

	// Cleanup
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
}

func testAttributeValidation(t *testing.T, db database.DB) {
	ctx := context.Background()

	user, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test-validation@rilldata.com"})
	require.NoError(t, err)

	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "test-validation-org"})
	require.NoError(t, err)

	role, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameViewer)
	require.NoError(t, err)

	// First add user to organization with valid attributes
	validAttrs := map[string]interface{}{"valid_key": "value"}
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, user.ID, role.ID, validAttrs, false)
	require.NoError(t, err)

	t.Run("InsertOrganizationMemberUser validation", func(t *testing.T) {
		user2, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: "test2-validation@rilldata.com"})
		require.NoError(t, err)

		testCases := []struct {
			name        string
			attributes  map[string]interface{}
			expectError bool
			errorMsg    string
		}{
			{
				name: "valid attributes",
				attributes: map[string]interface{}{
					"valid_key_123": "value",
					"another_key":   "another value",
				},
				expectError: false,
			},
			{
				name: "invalid key with hyphen",
				attributes: map[string]interface{}{
					"invalid-key": "value",
				},
				expectError: true,
				errorMsg:    "invalid attribute key 'invalid-key': must contain only alphanumeric characters and underscores",
			},
			{
				name: "value too long",
				attributes: map[string]interface{}{
					"key": strings.Repeat("a", 257),
				},
				expectError: true,
				errorMsg:    "attribute value for key 'key' too long: maximum 256 characters, got 257",
			},
			{
				name: "too many attributes",
				attributes: func() map[string]interface{} {
					attrs := make(map[string]interface{})
					for i := 0; i < 51; i++ {
						attrs[fmt.Sprintf("key_%d", i)] = "value"
					}
					return attrs
				}(),
				expectError: true,
				errorMsg:    "too many attributes: maximum 50 allowed, got 51",
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := db.InsertOrganizationMemberUser(ctx, org.ID, user2.ID, role.ID, tc.attributes, false)
				if tc.expectError {
					require.Error(t, err)
					if tc.errorMsg != "" {
						require.Contains(t, err.Error(), tc.errorMsg)
					}
				} else {
					require.NoError(t, err)
					require.NoError(t, db.DeleteOrganizationMemberUser(ctx, org.ID, user2.ID, ""))
				}
			})
		}

		// Clean up
		require.NoError(t, db.DeleteUser(ctx, user2.ID))
	})

	// Cleanup
	require.NoError(t, db.DeleteOrganization(ctx, org.Name))
	require.NoError(t, db.DeleteUser(ctx, user.ID))
}

func seed(t *testing.T, db database.DB) (orgID, projectID, userID string) {
	ctx := context.Background()

	// create a user with random email id
	adminUser, err := db.InsertUser(ctx, &database.InsertUserOptions{Email: fmt.Sprintf("user%d@rilldata.com", time.Now().UnixNano())})
	require.NoError(t, err)

	admin, err := db.FindOrganizationRole(ctx, database.OrganizationRoleNameAdmin)
	require.NoError(t, err)

	// add org and give user permission
	org, err := db.InsertOrganization(ctx, &database.InsertOrganizationOptions{Name: "alpha"})
	require.NoError(t, err)
	_, err = db.InsertOrganizationMemberUser(ctx, org.ID, adminUser.ID, admin.ID, nil, false)
	require.NoError(t, err)

	proj, err := db.InsertProject(ctx, &database.InsertProjectOptions{OrganizationID: org.ID, Name: "alpha", Public: true})
	require.NoError(t, err)

	return org.ID, proj.ID, adminUser.ID
}

func TestValidateAttributesUnit(t *testing.T) {
	c := &connection{}

	tests := []struct {
		name        string
		attributes  map[string]any
		expectError bool
		errorMsg    string
	}{
		{
			name: "valid attributes",
			attributes: map[string]any{
				"valid_key_123": "value",
				"another_key":   "another value",
				"key123":        "value123",
				"Key_With_Caps": "value",
			},
			expectError: false,
		},
		{
			name:        "empty attributes",
			attributes:  map[string]any{},
			expectError: false,
		},
		{
			name:        "nil attributes",
			attributes:  nil,
			expectError: false,
		},
		{
			name: "invalid key with hyphen",
			attributes: map[string]any{
				"invalid-key": "value",
			},
			expectError: true,
			errorMsg:    "invalid attribute key 'invalid-key': must contain only alphanumeric characters and underscores",
		},
		{
			name: "invalid key with space",
			attributes: map[string]any{
				"invalid key": "value",
			},
			expectError: true,
			errorMsg:    "invalid attribute key 'invalid key': must contain only alphanumeric characters and underscores",
		},
		{
			name: "invalid key with special characters",
			attributes: map[string]any{
				"key@example": "value",
			},
			expectError: true,
			errorMsg:    "invalid attribute key 'key@example': must contain only alphanumeric characters and underscores",
		},
		{
			name: "empty key",
			attributes: map[string]any{
				"": "value",
			},
			expectError: true,
			errorMsg:    "invalid attribute key '': must contain only alphanumeric characters and underscores",
		},
		{
			name: "value too long",
			attributes: map[string]any{
				"key": strings.Repeat("a", 257),
			},
			expectError: true,
			errorMsg:    "attribute value for key 'key' too long: maximum 256 characters, got 257",
		},
		{
			name: "value exactly 256 characters",
			attributes: map[string]any{
				"key": strings.Repeat("a", 256),
			},
			expectError: false,
		},
		{
			name: "non-string value",
			attributes: map[string]any{
				"key": 123,
			},
			expectError: false,
		},
		{
			name: "too many attributes",
			attributes: func() map[string]any {
				attrs := make(map[string]any)
				for i := 0; i < 51; i++ {
					attrs[fmt.Sprintf("key_%d", i)] = "value"
				}
				return attrs
			}(),
			expectError: true,
			errorMsg:    "too many attributes: maximum 50 allowed, got 51",
		},
		{
			name: "exactly 50 attributes",
			attributes: func() map[string]any {
				attrs := make(map[string]any)
				for i := 0; i < 50; i++ {
					attrs[fmt.Sprintf("key_%d", i)] = "value"
				}
				return attrs
			}(),
			expectError: false,
		},
		{
			name: "mixed valid and invalid keys",
			attributes: map[string]any{
				"valid_key":   "value",
				"invalid-key": "value",
			},
			expectError: true,
			errorMsg:    "invalid attribute key 'invalid-key': must contain only alphanumeric characters and underscores",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := c.validateAttributes(tt.attributes)
			if tt.expectError {
				require.Error(t, err)
				if tt.errorMsg != "" {
					require.Contains(t, err.Error(), tt.errorMsg)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func randomName() string {
	id := make([]byte, 16)
	_, err := rand.Read(id)
	if err != nil {
		panic(err)
	}
	return "test_" + hex.EncodeToString(id)
}
