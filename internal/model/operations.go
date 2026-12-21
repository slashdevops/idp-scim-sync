package model

import (
	"errors"
)

var (
	// ErrIdentityProviderGroupsMembersNil is returned when the idp *GroupsMembersResult argument is nil
	ErrIdentityProviderGroupsMembersNil = errors.New("identity provider groups members is nil")

	// ErrSCIMGroupsMembersNil is returned when the scim *GroupsMembersResult argument is nil
	ErrSCIMGroupsMembersNil = errors.New("scim groups members is nil")

	// ErrIdentityProviderGroupsNil is returned when the idp *GroupsResult argument is nil
	ErrIdentityProviderGroupsNil = errors.New("identity provider groups is nil")

	// ErrSCIMGroupsNil is returned when the scim *GroupsResult argument is nil
	ErrSCIMGroupsNil = errors.New("scim groups is nil")

	// ErrIdentityProviderUsersNil is returned when the idp *UsersResult argument is nil
	ErrIdentityProviderUsersNil = errors.New("identity provider users is nil")

	// ErrSCIMUsersNil is returned when the scim *UsersResult argument is nil
	ErrSCIMUsersNil = errors.New("scim users is nil")
)

// MembersOperations returns datasets used to perform different operations over the SCIM side
// return 4 objet of GroupsMembersResult
// create: groups that exist in "idp" but not in "scim" or "state"
// update: groups that exist in "idp" and in "scim" or "state" but attributes changed in idp
// equal: groups that exist in both "idp" and "scim" or "state" and their attributes are equal
// remove: members that exist in "scim" or "state" but not in "idp", only for
// groups and users that are still in "idp"; a group or user that left "idp" is
// deleted as a whole, which already removes the access it granted
//
// also this extract the id from scim to fill the results
func MembersOperations(idp, scim *GroupsMembersResult) (create, equal, remove *GroupsMembersResult, err error) {
	if idp == nil {
		return nil, nil, nil, ErrIdentityProviderGroupsMembersNil
	}
	if scim == nil {
		return nil, nil, nil, ErrSCIMGroupsMembersNil
	}

	toCreate, toEqual, toRemove := membersDataSets(idp.Resources, scim.Resources)

	create = GroupsMembersResultBuilder().WithResources(toCreate).Build()
	equal = GroupsMembersResultBuilder().WithResources(toEqual).Build()
	remove = GroupsMembersResultBuilder().WithResources(toRemove).Build()

	return create, equal, remove, nil
}

// GroupsOperations returns the differences between the groups in the
// this use the Groups Name as the key.
// SCIM Groups cannot be updated.
// return 4 objet of GroupsResult
// create: groups that exist in "idp" but not in "scim" or "state"
// update: groups that exist in "idp" and in "scim" or "state" but attributes changed in idp
// equal: groups that exist in both "idp" and "scim" or "state" and their attributes are equal
// remove: groups that exist in "scim" or "state" but not in "idp"
//
// also this extract the id from scim to fill the results
func GroupsOperations(idp, scim *GroupsResult) (create, update, equal, remove *GroupsResult, err error) {
	if idp == nil {
		return nil, nil, nil, nil, ErrIdentityProviderGroupsNil
	}
	if scim == nil {
		return nil, nil, nil, nil, ErrSCIMGroupsNil
	}

	idpGroups := make(map[string]struct{})
	scimGroups := make(map[string]Group)

	toCreate := make([]*Group, 0)
	toUpdate := make([]*Group, 0)
	toEqual := make([]*Group, 0)
	toRemove := make([]*Group, 0)

	for _, gr := range idp.Resources {
		idpGroups[gr.Name] = struct{}{}
	}

	for _, gr := range scim.Resources {
		scimGroups[gr.Name] = *gr
	}

	// loop over idp to see what to create and what to update
	for _, group := range idp.Resources {
		if _, ok := scimGroups[group.Name]; !ok {
			toCreate = append(toCreate, group)
		} else {
			group.SCIMID = scimGroups[group.Name].SCIMID

			if group.IPID != scimGroups[group.Name].IPID {
				toUpdate = append(toUpdate, group)
			} else {
				toEqual = append(toEqual, group)
			}
		}
	}

	// loop over scim to see what to remove
	for _, group := range scim.Resources {
		if _, ok := idpGroups[group.Name]; !ok {
			toRemove = append(toRemove, group)
		}
	}

	create = GroupsResultBuilder().WithResources(toCreate).Build()
	update = GroupsResultBuilder().WithResources(toUpdate).Build()
	equal = GroupsResultBuilder().WithResources(toEqual).Build()
	remove = GroupsResultBuilder().WithResources(toRemove).Build()

	return create, update, equal, remove, nil
}

// UsersOperations returns datasets used to perform different operations over the SCIM side
// return 4 objet of UsersResult
// create: users that exist in "idp" but not in "scim" or "state"
// update: users that exist in "idp" and in "scim" or "state" but attributes changed in idp
// equal: users that exist in both "idp" and "scim" or "state" and their attributes are equal
// remove: users that exist in "scim" or "state" but not in "idp"
func UsersOperations(idp, scim *UsersResult) (create, update, equal, remove *UsersResult, err error) {
	if idp == nil {
		return nil, nil, nil, nil, ErrIdentityProviderUsersNil
	}
	if scim == nil {
		return nil, nil, nil, nil, ErrSCIMUsersNil
	}

	idpUsers := make(map[string]struct{})
	scimUsers := make(map[string]User)

	toCreate := make([]*User, 0)
	toUpdate := make([]*User, 0)
	toEqual := make([]*User, 0)
	toRemove := make([]*User, 0)

	for _, usr := range idp.Resources {
		idpUsers[usr.GetPrimaryEmailAddress()] = struct{}{}
	}

	for _, usr := range scim.Resources {
		scimUsers[usr.GetPrimaryEmailAddress()] = *usr
	}

	// new users and what equal to them
	for _, usr := range idp.Resources {
		primaryEmail := usr.GetPrimaryEmailAddress()

		if _, ok := scimUsers[primaryEmail]; !ok {
			toCreate = append(toCreate, usr)
		} else {
			usr.SCIMID = scimUsers[primaryEmail].SCIMID

			if usr.HashCode != scimUsers[primaryEmail].HashCode {
				toUpdate = append(toUpdate, usr)
			} else {
				toEqual = append(toEqual, usr)
			}
		}
	}

	for _, usr := range scim.Resources {
		if _, ok := idpUsers[usr.GetPrimaryEmailAddress()]; !ok {
			toRemove = append(toRemove, usr)
		}
	}

	create = UsersResultBuilder().WithResources(toCreate).Build()
	update = UsersResultBuilder().WithResources(toUpdate).Build()
	equal = UsersResultBuilder().WithResources(toEqual).Build()
	remove = UsersResultBuilder().WithResources(toRemove).Build()

	return create, update, equal, remove, nil
}

// MergeGroupsResult merges n GroupsResult result
// NOTE: this function does not check the content of the GroupsResult, so
// the return could have duplicated groups
func MergeGroupsResult(grs ...*GroupsResult) *GroupsResult {
	groups := make([]*Group, 0)

	for _, gr := range grs {
		groups = append(groups, gr.Resources...)
	}

	return GroupsResultBuilder().WithResources(groups).Build()
}

// MergeUsersResult merges n UsersResult result
// NOTE: this function does not check the content of the UsersResult, so
// the return could have duplicated users
func MergeUsersResult(urs ...*UsersResult) *UsersResult {
	users := make([]*User, 0)

	for _, u := range urs {
		users = append(users, u.Resources...)
	}

	return UsersResultBuilder().WithResources(users).Build()
}

// MergeGroupsMembersResult merges n GroupMembers results.
// When the same group appears in multiple results (e.g., from "created" and "equal"
// sets), their members are combined into a single GroupMembers entry to prevent
// duplicate group entries in the state file.
func MergeGroupsMembersResult(gms ...*GroupsMembersResult) *GroupsMembersResult {
	// Use group name as key to merge members from the same group
	groupIndex := make(map[string]int) // group name -> index in result slice
	groupsMembers := make([]*GroupMembers, 0)

	for _, gm := range gms {
		for _, entry := range gm.Resources {
			if idx, exists := groupIndex[entry.Group.Name]; exists {
				// Group already seen: merge members into existing entry
				groupsMembers[idx].Resources = append(groupsMembers[idx].Resources, entry.Resources...)
				groupsMembers[idx].Items = len(groupsMembers[idx].Resources)
				groupsMembers[idx].SetHashCode()
			} else {
				// New group: add to result and track index
				groupIndex[entry.Group.Name] = len(groupsMembers)
				groupsMembers = append(groupsMembers, entry)
			}
		}
	}

	return GroupsMembersResultBuilder().WithResources(groupsMembers).Build()
}

// UpdateGroupsMembersSCIMID updates the SCIMID of the group in the idp object
// this is necessary because during the sync process we can create users and groups and to add
// these users to the groups we need to have the SCIMID of the user and the group
func UpdateGroupsMembersSCIMID(idp *GroupsMembersResult, scimGroups *GroupsResult, scimUsers *UsersResult) *GroupsMembersResult {
	groups := make(map[string]Group)
	users := make(map[string]User)

	for _, group := range scimGroups.Resources {
		groups[group.Name] = *group
	}

	for _, user := range scimUsers.Resources {
		users[user.GetPrimaryEmailAddress()] = *user
	}

	gms := make([]*GroupMembers, 0)
	for _, groupMembers := range idp.Resources {
		mbs := make([]*Member, 0)

		g := GroupBuilder().
			WithIPID(groupMembers.Group.IPID).
			WithSCIMID(groups[groupMembers.Group.Name].SCIMID).
			WithName(groupMembers.Group.Name).
			WithEmail(groupMembers.Group.Email).
			Build()

		for _, member := range groupMembers.Resources {
			m := MemberBuilder().
				WithIPID(member.IPID).
				WithSCIMID(users[member.Email].SCIMID).
				WithEmail(member.Email).
				WithStatus(member.Status).
				Build()

			mbs = append(mbs, m)
		}

		gm := GroupMembersBuilder().
			WithGroup(g).
			WithResources(mbs).
			Build()

		gms = append(gms, gm)
	}

	return GroupsMembersResultBuilder().WithResources(gms).Build()
}

// membersDataSets returns the data sets of the members of the groups
// given an idp and a scim groups members this function
// this function performs the comparison between the idp and the scim data
// and returns the data sets of the members that need to be created, equal and removed
func membersDataSets(idp, scim []*GroupMembers) (create, equal, remove []*GroupMembers) {
	idpMemberSet := make(map[string]map[string]Member)
	scimMemberSet := make(map[string]map[string]Member)
	scimGroupsSet := make(map[string]Group)
	// idpEmails holds every member of every identity provider group: the users
	// in scope, since the sync takes its users from the groups members.
	idpEmails := make(map[string]struct{})

	for _, grpMembers := range idp {
		idpMemberSet[grpMembers.Group.Name] = make(map[string]Member)
		for _, member := range grpMembers.Resources {
			idpMemberSet[grpMembers.Group.Name][member.Email] = *member
			idpEmails[member.Email] = struct{}{}
		}
	}

	for _, grpMembers := range scim {
		scimGroupsSet[grpMembers.Group.Name] = *grpMembers.Group
		scimMemberSet[grpMembers.Group.Name] = make(map[string]Member)
		for _, member := range grpMembers.Resources {
			scimMemberSet[grpMembers.Group.Name][member.Email] = *member
		}
	}

	toCreate := make([]*GroupMembers, 0)
	toEqual := make([]*GroupMembers, 0)
	toRemove := make([]*GroupMembers, 0)

	for _, grpMembers := range idp {
		toC := make(map[string][]*Member)
		toE := make(map[string][]*Member)

		toC[grpMembers.Group.Name] = make([]*Member, 0)
		toE[grpMembers.Group.Name] = make([]*Member, 0)

		// A group with no members in the identity provider is always carried
		// into the "equal" set, with zero members, whatever the SCIM or state
		// side holds. The state file is built from created + equal, so leaving
		// it out means it never reaches the state, and the groups-members hash
		// compared on the next run never matches the identity provider again
		// (https://github.com/slashdevops/idp-scim-sync/issues/680). Members to
		// remove from SCIM are computed independently in the loop over scim.
		noMembers := 0
		if len(idpMemberSet[grpMembers.Group.Name]) == 0 {
			noMembers++
		}

		// this case is when the groups is not new in scim
		if grpMembers.Group.SCIMID == "" {
			if _, ok := scimGroupsSet[grpMembers.Group.Name]; ok {
				grpMembers.Group.SCIMID = scimGroupsSet[grpMembers.Group.Name].SCIMID
			}
		}

		for _, member := range grpMembers.Resources {
			scimMember, exists := scimMemberSet[grpMembers.Group.Name][member.Email]
			if !exists {
				toC[grpMembers.Group.Name] = append(toC[grpMembers.Group.Name], member)
			} else {
				member.SCIMID = scimMember.SCIMID
				toE[grpMembers.Group.Name] = append(toE[grpMembers.Group.Name], member)
			}
		}

		if len(toC[grpMembers.Group.Name]) > 0 {
			grpMembers.Group.SetHashCode()

			e := GroupMembersBuilder().
				WithGroup(grpMembers.Group).
				WithResources(toC[grpMembers.Group.Name]).
				Build()

			toCreate = append(toCreate, e)
		}

		if noMembers > 0 || len(toE[grpMembers.Group.Name]) > 0 {
			grpMembers.Group.SetHashCode()

			ee := GroupMembersBuilder().
				WithGroup(grpMembers.Group).
				WithResources(toE[grpMembers.Group.Name]).
				Build()

			toEqual = append(toEqual, ee)
		}
	}

	// Members are removed one by one only while both the group and the user
	// stay in the identity provider. A group or a user that leaves it is
	// deleted from SCIM as a whole, and AWS documents that this deletion
	// removes the access it granted, so the patches add nothing:
	//   - for a deleted group they also fail: PatchGroup answers 404 for a
	//     group that does not exist, the run stops before the state is stored,
	//     and every later run fails the same way
	//     (https://github.com/slashdevops/idp-scim-sync/issues/689);
	//   - for a deleted user, AWS does not document its answer, so they are
	//     skipped as a precaution.
	// The users in scope are exactly the members of the identity provider
	// groups, so a user found in none of them is one the sync deletes.
	for _, grpMembers := range scim {
		idpMembers, groupInIdP := idpMemberSet[grpMembers.Group.Name]
		if !groupInIdP {
			continue
		}

		toD := make(map[string][]*Member)
		toD[grpMembers.Group.Name] = make([]*Member, 0)

		for _, member := range grpMembers.Resources {
			if _, ok := idpMembers[member.Email]; ok {
				continue
			}
			if _, userInIdP := idpEmails[member.Email]; !userInIdP {
				continue
			}
			toD[grpMembers.Group.Name] = append(toD[grpMembers.Group.Name], member)
		}

		if len(toD[grpMembers.Group.Name]) > 0 {
			grpMembers.Group.SetHashCode()

			e := GroupMembersBuilder().
				WithGroup(grpMembers.Group).
				WithResources(toD[grpMembers.Group.Name]).
				Build()

			toRemove = append(toRemove, e)
		}
	}

	return toCreate, toEqual, toRemove
}
