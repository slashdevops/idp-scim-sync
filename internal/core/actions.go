package core

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/slashdevops/idp-scim-sync/internal/model"
)

// scimSync executes the sync of the data on the SCIM side and
// returns the datasets synced
func scimSync(
	ctx context.Context,
	scim SCIMService,
	idpGroupsResult *model.GroupsResult,
	idpUsersResult *model.UsersResult,
	idpGroupsMembersResult *model.GroupsMembersResult,
) (*model.GroupsResult, *model.UsersResult, *model.GroupsMembersResult, error) {
	slog.Warn("reconciling the SCIM data with the Identity Provider data")

	var totalGroupsResult *model.GroupsResult
	var totalUsersResult *model.UsersResult
	var totalGroupsMembersResult *model.GroupsMembersResult

	slog.Info("getting SCIM Groups")
	scimGroupsResult, err := scim.GetGroups(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error getting groups from the SCIM service: %w", err)
	}

	slog.Info("reconciling groups",
		"idp", idpGroupsResult.Items,
		"scim", scimGroupsResult.Items,
	)

	groupsCreate, groupsUpdate, groupsEqual, groupsDelete, err := model.GroupsOperations(idpGroupsResult, scimGroupsResult)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error operating with groups: %w", err)
	}

	groupsCreated, groupsUpdated, err := reconcilingGroups(ctx, scim, groupsCreate, groupsUpdate, groupsDelete)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error reconciling groups: %w", err)
	}

	// groupsCreated + groupsUpdated + groupsEqual = groups total
	totalGroupsResult = model.MergeGroupsResult(groupsCreated, groupsUpdated, groupsEqual)

	slog.Info("getting SCIM Users")
	scimUsersResult, err := scim.GetUsers(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error getting users from the SCIM service: %w", err)
	}

	slog.Info("reconciling users",
		"idp", idpUsersResult.Items,
		"scim", scimUsersResult.Items,
	)
	usersCreate, usersUpdate, usersEqual, usersDelete, err := model.UsersOperations(idpUsersResult, scimUsersResult)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error operating with users: %w", err)
	}

	usersCreated, usersUpdated, err := reconcilingUsers(ctx, scim, usersCreate, usersUpdate, usersDelete)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error reconciling users: %w", err)
	}

	// usersCreated + usersUpdated + usersEqual = users total
	totalUsersResult = model.MergeUsersResult(usersCreated, usersUpdated, usersEqual)

	slog.Info("getting SCIM Groups Members")
	scimGroupsMembersResult, err := scim.GetGroupsMembers(ctx, totalGroupsResult, totalUsersResult)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error getting groups members from the SCIM service: %w", err)
	}

	slog.Info("reconciling groups members",
		"idp", idpGroupsMembersResult.Items,
		"scim", scimGroupsMembersResult.Items,
	)

	// Update the IDP group members with SCIM IDs from the created/updated groups and users
	groupsMembers := model.UpdateGroupsMembersSCIMID(idpGroupsMembersResult, totalGroupsResult, totalUsersResult)

	membersCreate, membersEqual, membersDelete, err := model.MembersOperations(groupsMembers, scimGroupsMembersResult)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error reconciling groups members: %w", err)
	}

	membersCreated, err := reconcilingGroupsMembers(ctx, scim, membersCreate, membersDelete)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error reconciling groups members: %w", err)
	}

	// membersCreate + membersEqual = members total
	totalGroupsMembersResult = model.MergeGroupsMembersResult(membersCreated, membersEqual)

	return totalGroupsResult, totalUsersResult, totalGroupsMembersResult, nil
}

// stateSync executes the sync of the data on the state side and
// returns the datasets synced
func stateSync(
	ctx context.Context,
	state *model.State,
	scim SCIMService,
	idpGroupsResult *model.GroupsResult,
	idpUsersResult *model.UsersResult,
	idpGroupsMembersResult *model.GroupsMembersResult,
) (*model.GroupsResult, *model.UsersResult, *model.GroupsMembersResult, error) {
	slog.Info("reconciling the state data with the Identity Provider data")

	lastSyncTime, err := time.Parse(time.RFC3339, state.LastSync)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("error parsing last sync time: %w", err)
	}

	slog.Info("syncing from state",
		"lastsync", state.LastSync,
		"since", time.Since(lastSyncTime).String(),
	)

	totalGroupsResult, err := syncGroupsFromState(ctx, scim, idpGroupsResult, state.Resources.Groups)
	if err != nil {
		return nil, nil, nil, err
	}

	totalUsersResult, err := syncUsersFromState(ctx, scim, idpUsersResult, state.Resources.Users)
	if err != nil {
		return nil, nil, nil, err
	}

	totalGroupsMembersResult, err := syncGroupsMembersFromState(ctx, scim, idpGroupsMembersResult, state.Resources.GroupsMembers, totalGroupsResult, totalUsersResult)
	if err != nil {
		return nil, nil, nil, err
	}

	return totalGroupsResult, totalUsersResult, totalGroupsMembersResult, nil
}

func syncGroupsFromState(
	ctx context.Context,
	scim SCIMService,
	idpGroupsResult *model.GroupsResult,
	stateGroupsResult *model.GroupsResult,
) (*model.GroupsResult, error) {
	if idpGroupsResult.HashCode == stateGroupsResult.HashCode {
		slog.Info("provider groups and state groups are the same, nothing to do with groups")
		return stateGroupsResult, nil
	}

	slog.Warn("provider groups and state groups are different")
	slog.Info("reconciling groups",
		"idp", idpGroupsResult.Items,
		"state", stateGroupsResult.Items,
	)
	groupsCreate, groupsUpdate, groupsEqual, groupsDelete, err := model.GroupsOperations(idpGroupsResult, stateGroupsResult)
	if err != nil {
		return nil, fmt.Errorf("error reconciling groups: %w", err)
	}

	groupsCreated, groupsUpdated, err := reconcilingGroups(ctx, scim, groupsCreate, groupsUpdate, groupsDelete)
	if err != nil {
		return nil, fmt.Errorf("error reconciling groups: %w", err)
	}

	return model.MergeGroupsResult(groupsCreated, groupsUpdated, groupsEqual), nil
}

func syncUsersFromState(
	ctx context.Context,
	scim SCIMService,
	idpUsersResult *model.UsersResult,
	stateUsersResult *model.UsersResult,
) (*model.UsersResult, error) {
	if idpUsersResult.HashCode == stateUsersResult.HashCode {
		slog.Info("provider users and state users are the same, nothing to do with users")
		return stateUsersResult, nil
	}

	slog.Warn("provider users and state users are different")
	slog.Info("reconciling users",
		"idp", idpUsersResult.Items,
		"state", stateUsersResult.Items,
	)
	usersCreate, usersUpdate, usersEqual, usersDelete, err := model.UsersOperations(idpUsersResult, stateUsersResult)
	if err != nil {
		return nil, fmt.Errorf("error operating with users: %w", err)
	}

	usersCreated, usersUpdated, err := reconcilingUsers(ctx, scim, usersCreate, usersUpdate, usersDelete)
	if err != nil {
		return nil, fmt.Errorf("error reconciling users: %w", err)
	}

	return model.MergeUsersResult(usersCreated, usersUpdated, usersEqual), nil
}

func syncGroupsMembersFromState(
	ctx context.Context,
	scim SCIMService,
	idpGroupsMembersResult *model.GroupsMembersResult,
	stateGroupsMembersResult *model.GroupsMembersResult,
	totalGroupsResult *model.GroupsResult,
	totalUsersResult *model.UsersResult,
) (*model.GroupsMembersResult, error) {
	if idpGroupsMembersResult.HashCode == stateGroupsMembersResult.HashCode {
		slog.Info("provider groups-members and state groups-members are the same, nothing to do with groups-members")
		return stateGroupsMembersResult, nil
	}

	slog.Warn("provider groups-members and state groups-members are different")

	groupsMembers := model.UpdateGroupsMembersSCIMID(idpGroupsMembersResult, totalGroupsResult, totalUsersResult)

	slog.Info("reconciling groups members",
		"idp", idpGroupsMembersResult.Items,
		"state", stateGroupsMembersResult.Items,
	)

	membersCreate, membersEqual, membersDelete, err := model.MembersOperations(groupsMembers, stateGroupsMembersResult)
	if err != nil {
		return nil, fmt.Errorf("error reconciling groups members: %w", err)
	}

	membersDelete = excludeDeletedGroupsMembers(membersDelete, totalGroupsResult)

	membersCreated, err := reconcilingGroupsMembers(ctx, scim, membersCreate, membersDelete)
	if err != nil {
		return nil, fmt.Errorf("error reconciling groups members: %w", err)
	}

	return model.MergeGroupsMembersResult(membersCreated, membersEqual), nil
}

// excludeDeletedGroupsMembers drops from remove the entries of the groups that
// are not in groups.
//
// The members to remove are computed against the state, so a group that left
// the identity provider (deleted, or removed from the groups filter) shows up
// there with all of its members. That group has already been deleted from the
// SCIM provider by reconcilingGroups, and deleting a group removes its
// members, so patching them afterwards is pointless. Worse, the SCIM provider
// answers "404 GROUP does not exist", which aborts the sync before the new
// state is stored, and every following run fails the same way because the
// stale group stays in the state.
//
// groups must be the groups that remain after reconcilingGroups (created,
// updated and equal); groups are matched by name, like model.MembersOperations.
func excludeDeletedGroupsMembers(remove *model.GroupsMembersResult, groups *model.GroupsResult) *model.GroupsMembersResult {
	existing := make(map[string]struct{}, len(groups.Resources))
	for _, group := range groups.Resources {
		existing[group.Name] = struct{}{}
	}

	kept := make([]*model.GroupMembers, 0, len(remove.Resources))
	for _, groupMembers := range remove.Resources {
		if _, ok := existing[groupMembers.Group.Name]; !ok {
			slog.Info("skipping the removal of members from a deleted group",
				"group", groupMembers.Group.Name,
				"members", len(groupMembers.Resources),
			)

			continue
		}

		kept = append(kept, groupMembers)
	}

	return model.GroupsMembersResultBuilder().WithResources(kept).Build()
}
