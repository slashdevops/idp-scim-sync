package core

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/slashdevops/idp-scim-sync/internal/model"
	mocks "github.com/slashdevops/idp-scim-sync/mocks/core"
)

func emptyGroupsResult() *model.GroupsResult {
	return model.GroupsResultBuilder().WithResources([]*model.Group{}).Build()
}

func emptyUsersResult() *model.UsersResult {
	return model.UsersResultBuilder().WithResources([]*model.User{}).Build()
}

func emptyGroupsMembersResult() *model.GroupsMembersResult {
	r := &model.GroupsMembersResult{
		Items:     0,
		Resources: make([]*model.GroupMembers, 0),
	}
	r.SetHashCode()
	return r
}

func TestSyncGroupsFromState(t *testing.T) {
	ctx := context.Background()

	t.Run("no changes when hashes match", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		groups := emptyGroupsResult()
		got, err := syncGroupsFromState(ctx, mockSCIM, groups, groups)
		assert.NoError(t, err)
		assert.NotNil(t, got)
		assert.Equal(t, groups.HashCode, got.HashCode)
	})

	t.Run("creates new groups when state is empty", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		idpGroups := model.GroupsResultBuilder().WithResources([]*model.Group{
			model.GroupBuilder().WithIPID("g1").WithName("Group1").WithEmail("g1@test.com").Build(),
		}).Build()
		stateGroups := emptyGroupsResult()

		createdGroup := model.GroupsResultBuilder().WithResources([]*model.Group{
			model.GroupBuilder().WithIPID("g1").WithSCIMID("scim-g1").WithName("Group1").WithEmail("g1@test.com").Build(),
		}).Build()

		mockSCIM.EXPECT().CreateGroups(gomock.Any(), gomock.Any()).Return(createdGroup, nil)
		// DeleteGroups is NOT called because there are no groups to delete (state was empty)

		got, err := syncGroupsFromState(ctx, mockSCIM, idpGroups, stateGroups)
		assert.NoError(t, err)
		assert.NotNil(t, got)
		assert.Equal(t, 1, got.Items)
	})

	t.Run("returns error when create fails", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		idpGroups := model.GroupsResultBuilder().WithResources([]*model.Group{
			model.GroupBuilder().WithIPID("g1").WithName("Group1").WithEmail("g1@test.com").Build(),
		}).Build()
		stateGroups := emptyGroupsResult()

		mockSCIM.EXPECT().CreateGroups(gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("create failed"))

		got, err := syncGroupsFromState(ctx, mockSCIM, idpGroups, stateGroups)
		assert.Error(t, err)
		assert.Nil(t, got)
		assert.Contains(t, err.Error(), "create failed")
	})
}

func TestSyncUsersFromState(t *testing.T) {
	ctx := context.Background()

	t.Run("no changes when hashes match", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		users := emptyUsersResult()
		got, err := syncUsersFromState(ctx, mockSCIM, users, users)
		assert.NoError(t, err)
		assert.NotNil(t, got)
		assert.Equal(t, users.HashCode, got.HashCode)
	})

	t.Run("creates new users when state is empty", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		idpUsers := model.UsersResultBuilder().WithResources([]*model.User{
			model.UserBuilder().WithIPID("u1").WithUserName("user@test.com").WithDisplayName("User").
				WithName(model.NameBuilder().WithGivenName("U").WithFamilyName("Ser").Build()).
				WithActive(true).Build(),
		}).Build()
		stateUsers := emptyUsersResult()

		createdUsers := model.UsersResultBuilder().WithResources([]*model.User{
			model.UserBuilder().WithIPID("u1").WithSCIMID("scim-u1").WithUserName("user@test.com").WithDisplayName("User").
				WithName(model.NameBuilder().WithGivenName("U").WithFamilyName("Ser").Build()).
				WithActive(true).Build(),
		}).Build()

		mockSCIM.EXPECT().CreateUsers(gomock.Any(), gomock.Any()).Return(createdUsers, nil)
		// DeleteUsers is NOT called because there are no users to delete (state was empty)

		got, err := syncUsersFromState(ctx, mockSCIM, idpUsers, stateUsers)
		assert.NoError(t, err)
		assert.NotNil(t, got)
		assert.Equal(t, 1, got.Items)
	})

	t.Run("returns error when create fails", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		idpUsers := model.UsersResultBuilder().WithResources([]*model.User{
			model.UserBuilder().WithIPID("u1").WithUserName("user@test.com").WithDisplayName("User").
				WithName(model.NameBuilder().WithGivenName("U").WithFamilyName("Ser").Build()).
				WithActive(true).Build(),
		}).Build()
		stateUsers := emptyUsersResult()

		mockSCIM.EXPECT().CreateUsers(gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("create failed"))

		got, err := syncUsersFromState(ctx, mockSCIM, idpUsers, stateUsers)
		assert.Error(t, err)
		assert.Nil(t, got)
	})
}

func TestSyncGroupsMembersFromState(t *testing.T) {
	ctx := context.Background()

	t.Run("no changes when hashes match", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		members := emptyGroupsMembersResult()
		groups := emptyGroupsResult()
		users := emptyUsersResult()

		got, err := syncGroupsMembersFromState(ctx, mockSCIM, members, members, groups, users)
		assert.NoError(t, err)
		assert.NotNil(t, got)
		assert.Equal(t, members.HashCode, got.HashCode)
	})

	t.Run("creates members when state differs", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		group := model.GroupBuilder().WithIPID("g1").WithSCIMID("scim-g1").WithName("Group1").Build()
		member := model.MemberBuilder().WithIPID("u1").WithSCIMID("scim-u1").WithEmail("u@test.com").WithStatus("ACTIVE").Build()

		idpMembers := &model.GroupsMembersResult{
			Items: 1,
			Resources: []*model.GroupMembers{
				model.GroupMembersBuilder().WithGroup(group).WithResources([]*model.Member{member}).Build(),
			},
		}
		idpMembers.SetHashCode()

		stateMembers := emptyGroupsMembersResult()

		groups := model.GroupsResultBuilder().WithResources([]*model.Group{group}).Build()
		users := model.UsersResultBuilder().WithResources([]*model.User{
			model.UserBuilder().WithIPID("u1").WithSCIMID("scim-u1").WithUserName("u@test.com").WithDisplayName("U").
				WithName(model.NameBuilder().WithGivenName("U").WithFamilyName("T").Build()).WithActive(true).Build(),
		}).Build()

		mockSCIM.EXPECT().CreateGroupsMembers(gomock.Any(), gomock.Any()).Return(
			&model.GroupsMembersResult{Items: 1, Resources: []*model.GroupMembers{
				model.GroupMembersBuilder().WithGroup(group).WithResources([]*model.Member{member}).Build(),
			}}, nil)
		// DeleteGroupsMembers is NOT called because there are no members to delete (state was empty)

		got, err := syncGroupsMembersFromState(ctx, mockSCIM, idpMembers, stateMembers, groups, users)
		assert.NoError(t, err)
		assert.NotNil(t, got)
	})
}

func TestStateSync(t *testing.T) {
	ctx := context.Background()

	t.Run("returns error on invalid last sync time", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		state := &model.State{
			LastSync:  "not-a-valid-time",
			Resources: &model.StateResources{},
		}

		gr, ur, gmr, err := stateSync(ctx, state, mockSCIM,
			emptyGroupsResult(), emptyUsersResult(), emptyGroupsMembersResult())
		assert.Error(t, err)
		assert.Nil(t, gr)
		assert.Nil(t, ur)
		assert.Nil(t, gmr)
		assert.Contains(t, err.Error(), "error parsing last sync time")
	})

	t.Run("succeeds with no changes when everything matches", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		groups := emptyGroupsResult()
		users := emptyUsersResult()
		members := emptyGroupsMembersResult()

		state := &model.State{
			LastSync: time.Now().Format(time.RFC3339),
			Resources: &model.StateResources{
				Groups:        groups,
				Users:         users,
				GroupsMembers: members,
			},
		}

		gr, ur, gmr, err := stateSync(ctx, state, mockSCIM, groups, users, members)
		assert.NoError(t, err)
		assert.NotNil(t, gr)
		assert.NotNil(t, ur)
		assert.NotNil(t, gmr)
	})

	t.Run("propagates group sync error", func(t *testing.T) {
		mockCtrl := gomock.NewController(t)
		defer mockCtrl.Finish()
		mockSCIM := mocks.NewMockSCIMService(mockCtrl)

		idpGroups := model.GroupsResultBuilder().WithResources([]*model.Group{
			model.GroupBuilder().WithIPID("g1").WithName("NewGroup").Build(),
		}).Build()

		state := &model.State{
			LastSync: time.Now().Format(time.RFC3339),
			Resources: &model.StateResources{
				Groups:        emptyGroupsResult(),
				Users:         emptyUsersResult(),
				GroupsMembers: emptyGroupsMembersResult(),
			},
		}

		mockSCIM.EXPECT().CreateGroups(gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("SCIM unavailable"))

		gr, ur, gmr, err := stateSync(ctx, state, mockSCIM, idpGroups, emptyUsersResult(), emptyGroupsMembersResult())
		assert.Error(t, err)
		assert.Nil(t, gr)
		assert.Nil(t, ur)
		assert.Nil(t, gmr)
		assert.Contains(t, err.Error(), "SCIM unavailable")
	})
}

// testSyncUser builds a SCIM user with a primary email, the way the sync
// resolves members to users.
func testSyncUser(ipID, scimID, email string) *model.User {
	return model.UserBuilder().
		WithIPID(ipID).
		WithSCIMID(scimID).
		WithUserName(email).
		WithDisplayName(email).
		WithName(model.NameBuilder().WithGivenName("Given").WithFamilyName("Family").Build()).
		WithEmails([]model.Email{model.EmailBuilder().WithValue(email).WithType("work").WithPrimary(true).Build()}).
		WithActive(true).
		Build()
}

// testSyncMembers builds the GroupMembers entry of a group for the given users.
func testSyncMembers(group *model.Group, users ...*model.User) *model.GroupMembers {
	members := make([]*model.Member, 0, len(users))
	for _, u := range users {
		members = append(members, model.MemberBuilder().
			WithIPID(u.IPID).
			WithSCIMID(u.SCIMID).
			WithEmail(u.GetPrimaryEmailAddress()).
			WithStatus("ACTIVE").
			Build())
	}

	return model.GroupMembersBuilder().WithGroup(group).WithResources(members).Build()
}

// TestStateSyncDeletedGroupMembers covers a group that leaves the identity
// provider (deleted in Google, or removed from the groups filter) while it is
// still present in the state file.
//
// reconcilingGroups deletes the group from the SCIM provider first, so the
// members of that group must not be patched afterwards: the group no longer
// exists and AWS answers `404 GROUP does not exist`, which aborts the whole
// run before the new state is stored. Every following run then fails the same
// way, because the stale group is still in the state.
func TestStateSyncDeletedGroupMembers(t *testing.T) {
	ctx := context.Background()

	stay := model.GroupBuilder().WithIPID("g-stay").WithSCIMID("scim-g-stay").WithName("Stay").WithEmail("stay@test.com").Build()
	gone := model.GroupBuilder().WithIPID("g-gone").WithSCIMID("scim-g-gone").WithName("Gone").WithEmail("gone@test.com").Build()
	u1 := testSyncUser("u1", "scim-u1", "u1@test.com")
	u2 := testSyncUser("u2", "scim-u2", "u2@test.com")

	users := func() *model.UsersResult {
		return model.UsersResultBuilder().WithResources([]*model.User{u1, u2}).Build()
	}

	tests := []struct {
		name string
		// idpStay is the members of the surviving group on the identity provider side.
		idpStay []*model.User
		// wantRemovedFrom maps group name to the member emails that
		// DeleteGroupsMembers must be called with; empty means no call at all.
		wantRemovedFrom map[string][]string
	}{
		{
			name:            "members of a deleted group are not patched",
			idpStay:         []*model.User{u1, u2},
			wantRemovedFrom: nil,
		},
		{
			name:            "members of a surviving group are still removed",
			idpStay:         []*model.User{u1},
			wantRemovedFrom: map[string][]string{"Stay": {"u2@test.com"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockCtrl := gomock.NewController(t)
			defer mockCtrl.Finish()
			mockSCIM := mocks.NewMockSCIMService(mockCtrl)

			state := &model.State{
				LastSync: time.Now().Format(time.RFC3339),
				Resources: &model.StateResources{
					Groups: model.GroupsResultBuilder().WithResources([]*model.Group{stay, gone}).Build(),
					Users:  users(),
					GroupsMembers: model.GroupsMembersResultBuilder().WithResources([]*model.GroupMembers{
						testSyncMembers(stay, u1, u2),
						testSyncMembers(gone, u1, u2),
					}).Build(),
				},
			}

			// The identity provider only knows the "Stay" group.
			idpGroups := model.GroupsResultBuilder().WithResources([]*model.Group{
				model.GroupBuilder().WithIPID("g-stay").WithName("Stay").WithEmail("stay@test.com").Build(),
			}).Build()
			idpMembers := model.GroupsMembersResultBuilder().WithResources([]*model.GroupMembers{
				testSyncMembers(model.GroupBuilder().WithIPID("g-stay").WithName("Stay").WithEmail("stay@test.com").Build(), tt.idpStay...),
			}).Build()

			mockSCIM.EXPECT().
				DeleteGroups(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, gr *model.GroupsResult) error {
					if assert.Len(t, gr.Resources, 1) {
						assert.Equal(t, "Gone", gr.Resources[0].Name)
					}
					return nil
				})

			if len(tt.wantRemovedFrom) > 0 {
				mockSCIM.EXPECT().
					DeleteGroupsMembers(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, gmr *model.GroupsMembersResult) error {
						got := make(map[string][]string)
						for _, gm := range gmr.Resources {
							for _, m := range gm.Resources {
								got[gm.Group.Name] = append(got[gm.Group.Name], m.Email)
							}
						}
						assert.Equal(t, tt.wantRemovedFrom, got)
						return nil
					})
			}
			// With no wanted removal there is deliberately no expectation:
			// gomock fails the test on an unexpected DeleteGroupsMembers call.

			groups, _, members, err := stateSync(ctx, state, mockSCIM, idpGroups, users(), idpMembers)
			assert.NoError(t, err)

			if assert.NotNil(t, groups) {
				names := make([]string, 0, len(groups.Resources))
				for _, g := range groups.Resources {
					names = append(names, g.Name)
				}
				assert.Equal(t, []string{"Stay"}, names, "the deleted group must not stay in the new state")
			}
			if assert.NotNil(t, members) {
				for _, gm := range members.Resources {
					assert.NotEqual(t, "Gone", gm.Group.Name, "members of the deleted group must not stay in the new state")
				}
			}
		})
	}
}
