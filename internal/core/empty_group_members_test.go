package core

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/slashdevops/idp-scim-sync/internal/model"
	mocks "github.com/slashdevops/idp-scim-sync/mocks/core"
)

// Regression test for https://github.com/slashdevops/idp-scim-sync/issues/680.
//
// Every run after the first compares the identity provider's groups-members
// hash with the one stored in the state. If the state written by run N does not
// carry the same groups-members as the provider returned, run N+1 logs
// "provider groups-members and state groups-members are different" and
// reconciles again — forever, if nothing ever writes the missing entry.
//
// The tests drive SyncService end to end over several runs, persisting the state
// through a JSON round trip exactly as the S3 repository does, and assert after
// every run that the stored groups-members hash equals the provider's: that
// equality is precisely the check syncGroupsMembersFromState makes next run.

// emptyGroupWorld is the Google Workspace directory as the test sees it: group
// name -> member emails. It is mutated between runs to simulate changes made in
// Google.
type emptyGroupWorld map[string][]string

func (w emptyGroupWorld) groupNames() []string {
	names := make([]string, 0, len(w))
	for n := range w {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func (w emptyGroupWorld) userEmails() []string {
	var emails []string
	for _, members := range w {
		for _, e := range members {
			if !slices.Contains(emails, e) {
				emails = append(emails, e)
			}
		}
	}
	slices.Sort(emails)
	return emails
}

func emptyGroupTestGroup(name, scimID string) *model.Group {
	return model.GroupBuilder().
		WithIPID("ipid-" + name).
		WithSCIMID(scimID).
		WithName(name).
		WithEmail(name + "@example.com").
		Build()
}

func emptyGroupTestUser(email, scimID string) *model.User {
	return model.UserBuilder().
		WithIPID("ipid-" + email).
		WithSCIMID(scimID).
		WithUserName(email).
		WithDisplayName(email).
		WithName(model.NameBuilder().WithGivenName("Given").WithFamilyName("Family").Build()).
		WithEmail(model.EmailBuilder().WithValue(email).WithType("work").WithPrimary(true).Build()).
		WithActive(true).
		Build()
}

func (w emptyGroupWorld) idpGroups() *model.GroupsResult {
	groups := make([]*model.Group, 0, len(w))
	for _, n := range w.groupNames() {
		groups = append(groups, emptyGroupTestGroup(n, ""))
	}
	return model.GroupsResultBuilder().WithResources(groups).Build()
}

// idpGroupsMembers mirrors idp.IdentityProvider.GetGroupsMembers: one entry per
// group in scope, including groups with no members (Google's batch call returns
// an entry for every requested group ID).
func (w emptyGroupWorld) idpGroupsMembers() *model.GroupsMembersResult {
	gms := make([]*model.GroupMembers, 0, len(w))
	for _, n := range w.groupNames() {
		members := make([]*model.Member, 0, len(w[n]))
		for _, e := range w[n] {
			members = append(members, model.MemberBuilder().
				WithIPID("ipid-"+e).
				WithEmail(e).
				WithStatus("ACTIVE").
				Build())
		}
		gms = append(gms, model.GroupMembersBuilder().
			WithGroup(emptyGroupTestGroup(n, "")).
			WithResources(members).
			Build())
	}
	return model.GroupsMembersResultBuilder().WithResources(gms).Build()
}

func (w emptyGroupWorld) idpUsers() *model.UsersResult {
	users := make([]*model.User, 0)
	for _, e := range w.userEmails() {
		users = append(users, emptyGroupTestUser(e, ""))
	}
	return model.UsersResultBuilder().WithResources(users).Build()
}

// scimGroups, scimUsers and scimGroupsMembers describe an AWS side that already
// matches the directory, as after a migration. scimGroupsMembers mirrors
// scim.Provider.GetGroupsMembers: one entry per in-scope group, empty ones
// included.
func (w emptyGroupWorld) scimGroups() *model.GroupsResult {
	groups := make([]*model.Group, 0, len(w))
	for _, n := range w.groupNames() {
		groups = append(groups, emptyGroupTestGroup(n, "scim-"+n))
	}
	return model.GroupsResultBuilder().WithResources(groups).Build()
}

func (w emptyGroupWorld) scimUsers() *model.UsersResult {
	users := make([]*model.User, 0)
	for _, e := range w.userEmails() {
		users = append(users, emptyGroupTestUser(e, "scim-"+e))
	}
	return model.UsersResultBuilder().WithResources(users).Build()
}

func (w emptyGroupWorld) scimGroupsMembers() *model.GroupsMembersResult {
	gms := make([]*model.GroupMembers, 0, len(w))
	for _, n := range w.groupNames() {
		members := make([]*model.Member, 0, len(w[n]))
		for _, e := range w[n] {
			members = append(members, model.MemberBuilder().
				WithIPID("ipid-"+e).
				WithSCIMID("scim-"+e).
				WithEmail(e).
				WithStatus("ACTIVE").
				Build())
		}
		gms = append(gms, model.GroupMembersBuilder().
			WithGroup(emptyGroupTestGroup(n, "scim-"+n)).
			WithResources(members).
			Build())
	}
	return model.GroupsMembersResultBuilder().WithResources(gms).Build()
}

// jsonStateRepository keeps the state as JSON bytes, so every run reads back
// what the S3 repository would: a decoded document whose stored hashes are
// trusted as-is.
type jsonStateRepository struct {
	data []byte
}

func (r *jsonStateRepository) GetState(context.Context) (*model.State, error) {
	if r.data == nil {
		return model.StateBuilder().Build(), nil
	}
	var s model.State
	if err := json.Unmarshal(r.data, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func (r *jsonStateRepository) SetState(_ context.Context, s *model.State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	r.data = b
	return nil
}

func (r *jsonStateRepository) groupsMembers(t *testing.T) *model.GroupsMembersResult {
	t.Helper()
	s, err := r.GetState(t.Context())
	require.NoError(t, err)
	return s.Resources.GroupsMembers
}

// scimWrites records the SCIM write calls of one run, so the tests can assert
// both that a change is applied (access revoked) and that a stable directory
// causes no writes at all.
type scimWrites struct {
	// createdGroups are the group names passed to CreateGroups.
	createdGroups []string
	// joined and removed are "group/email" pairs passed to CreateGroupsMembers
	// and DeleteGroupsMembers.
	joined  []string
	removed []string
}

func groupMemberPairs(gmr *model.GroupsMembersResult) []string {
	var pairs []string
	for _, gm := range gmr.Resources {
		for _, m := range gm.Resources {
			pairs = append(pairs, gm.Group.Name+"/"+m.Email)
		}
	}
	slices.Sort(pairs)
	return pairs
}

// newEmptyGroupSyncService wires a SyncService whose identity provider always
// reflects the current *world, and whose SCIM side starts in step with it.
func newEmptyGroupSyncService(t *testing.T, world *emptyGroupWorld, repo *jsonStateRepository, writes *scimWrites) *SyncService {
	t.Helper()
	ctrl := gomock.NewController(t)

	prov := mocks.NewMockIdentityProviderService(ctrl)
	prov.EXPECT().GetGroups(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, []string) (*model.GroupsResult, error) { return world.idpGroups(), nil }).AnyTimes()
	prov.EXPECT().GetGroupsMembers(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, *model.GroupsResult) (*model.GroupsMembersResult, error) {
			return world.idpGroupsMembers(), nil
		}).AnyTimes()
	prov.EXPECT().GetUsersByGroupsMembers(gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, *model.GroupsMembersResult) (*model.UsersResult, error) {
			return world.idpUsers(), nil
		}).AnyTimes()

	scim := mocks.NewMockSCIMService(ctrl)
	// First run only (scimSync): the AWS side already matches the directory.
	scim.EXPECT().GetGroups(gomock.Any()).DoAndReturn(
		func(context.Context) (*model.GroupsResult, error) { return world.scimGroups(), nil }).AnyTimes()
	scim.EXPECT().GetUsers(gomock.Any()).DoAndReturn(
		func(context.Context) (*model.UsersResult, error) { return world.scimUsers(), nil }).AnyTimes()
	scim.EXPECT().GetGroupsMembers(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(context.Context, *model.GroupsResult, *model.UsersResult) (*model.GroupsMembersResult, error) {
			return world.scimGroupsMembers(), nil
		}).AnyTimes()

	// Writes caused by directory changes between runs.
	scim.EXPECT().CreateGroups(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, gr *model.GroupsResult) (*model.GroupsResult, error) {
			created := make([]*model.Group, 0, len(gr.Resources))
			for _, g := range gr.Resources {
				writes.createdGroups = append(writes.createdGroups, g.Name)
				created = append(created, emptyGroupTestGroup(g.Name, "scim-"+g.Name))
			}
			return model.GroupsResultBuilder().WithResources(created).Build(), nil
		}).AnyTimes()
	scim.EXPECT().CreateGroupsMembers(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, gmr *model.GroupsMembersResult) (*model.GroupsMembersResult, error) {
			writes.joined = append(writes.joined, groupMemberPairs(gmr)...)
			return gmr, nil
		}).AnyTimes()
	scim.EXPECT().DeleteGroupsMembers(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, gmr *model.GroupsMembersResult) error {
			writes.removed = append(writes.removed, groupMemberPairs(gmr)...)
			return nil
		}).AnyTimes()

	svc, err := NewSyncService(prov, scim, repo)
	require.NoError(t, err)
	return svc
}

// assertStateGroupsMembersMatchProvider is the check the next run makes in
// syncGroupsMembersFromState: equal hashes mean "are the same, nothing to do".
func assertStateGroupsMembersMatchProvider(t *testing.T, run int, world emptyGroupWorld, repo *jsonStateRepository) {
	t.Helper()
	idp := world.idpGroupsMembers()
	state := repo.groupsMembers(t)

	stateGroups := make([]string, 0, len(state.Resources))
	for _, gm := range state.Resources {
		stateGroups = append(stateGroups, gm.Group.Name)
	}
	slices.Sort(stateGroups)

	assert.Equalf(t, world.groupNames(), stateGroups, "run %d: groups in state groupsMembers", run)
	assert.Equalf(t, idp.Items, state.Items, "run %d: state groupsMembers.items", run)
	assert.Equalf(t, idp.HashCode, state.HashCode,
		"run %d: state groupsMembers hash differs from provider; next run will log "+
			"\"provider groups-members and state groups-members are different\"", run)
}

func TestSyncGroupsAndTheirMembers_EmptyGroupConverges(t *testing.T) {
	tests := []struct {
		name string
		// initial is the directory at the first (scimSync) run.
		initial emptyGroupWorld
		// change is applied after the first run; nil means no change.
		change func(w emptyGroupWorld)
		// run2Writes are the SCIM writes the change must cause in run 2. Every
		// other run must write nothing.
		run2Writes scimWrites
	}{
		{
			// Control: the issue says an empty group is "not written by the
			// initial sync". scim.Provider.GetGroupsMembers returns every
			// in-scope group, so it is, and the state then stays stable.
			name: "group empty from the first sync",
			initial: emptyGroupWorld{
				"engineering": {"alice@example.com"},
				"empty":       {},
			},
		},
		{
			name: "group loses all its members after the first sync",
			initial: emptyGroupWorld{
				"engineering": {"alice@example.com", "bob@example.com"},
				"contractors": {"bob@example.com"},
			},
			change: func(w emptyGroupWorld) { w["contractors"] = []string{} },
			// Access must still be revoked: bob leaves contractors in AWS.
			run2Writes: scimWrites{removed: []string{"contractors/bob@example.com"}},
		},
		{
			name: "empty group added to the sync scope after the first sync",
			initial: emptyGroupWorld{
				"engineering": {"alice@example.com"},
			},
			change:     func(w emptyGroupWorld) { w["new-empty"] = []string{} },
			run2Writes: scimWrites{createdGroups: []string{"new-empty"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			world := tc.initial
			repo := &jsonStateRepository{}
			writes := &scimWrites{}
			svc := newEmptyGroupSyncService(t, &world, repo, writes)

			// Run 1: first sync, through scimSync. SCIM already matches.
			require.NoError(t, svc.SyncGroupsAndTheirMembers(t.Context()))
			assertStateGroupsMembersMatchProvider(t, 1, world, repo)
			assert.Equal(t, scimWrites{}, *writes, "run 1: SCIM writes")

			if tc.change != nil {
				tc.change(world)
			}

			// Runs 2..4: through stateSync. Run 2 may legitimately reconcile a
			// change; from then on the state must match the provider.
			for run := 2; run <= 4; run++ {
				*writes = scimWrites{}
				require.NoError(t, svc.SyncGroupsAndTheirMembers(t.Context()))
				assertStateGroupsMembersMatchProvider(t, run, world, repo)

				want := scimWrites{}
				if run == 2 {
					want = tc.run2Writes
				}
				assert.Equalf(t, want, *writes, "run %d: SCIM writes", run)
			}
		})
	}
}
