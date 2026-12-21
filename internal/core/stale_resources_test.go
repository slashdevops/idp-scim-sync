package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/slashdevops/idp-scim-sync/internal/model"
	mocks "github.com/slashdevops/idp-scim-sync/mocks/core"
)

// Regression tests for https://github.com/slashdevops/idp-scim-sync/issues/689
// and the family of failures it belongs to: a write sent to an AWS resource
// that is already gone, which aborts the run before the state is stored, so
// every following run replays the same write and fails the same way.
//
// Google Workspace is the source of truth, and every change made there must
// reach AWS. Every scenario therefore asserts that AWS converges to the
// directory and that the run after that writes nothing.
//
// The SCIM side is fakeAWS, a stateful stand-in for AWS IAM Identity Center.
// Each rule it follows is one of:
//
// Documented by AWS:
//   - PatchGroup on a group that does not exist answers 404
//     ResourceNotFoundException
//     (https://docs.aws.amazon.com/singlesignon/latest/developerguide/patchgroup.html).
//
// Mirroring pkg/aws:
//   - DeleteGroup and DeleteUser treat a 404 as success.
//   - Create is "create or get": an existing group with the same name, or user
//     with the same user name, is returned instead of a duplicate.
//
// Assumed, not verified against AWS:
//   - A group deleted earlier in the same run already answers 404 to PatchGroup
//     (no eventual-consistency window).
//   - Deleting a group or a user removes its memberships.
//   - Adding a user ID that does not exist answers 404.
//   - Adding an existing member, or removing a non-member, succeeds.
//   - Removing a user ID that was deleted: undocumented, so
//     fakeAWS.strictMemberRemoval selects between ignoring it and a 404.

// errFakeNotFound marks the fake's 404 answers.
var errFakeNotFound = errors.New("statusCode: 404")

type fakeAWSGroup struct {
	ipid, name, email string
}

type fakeAWSUser struct {
	ipid, email string
}

// fakeAWS is an in-memory AWS IAM Identity Center that implements SCIMService.
type fakeAWS struct {
	groups  map[string]fakeAWSGroup        // SCIM ID -> group
	users   map[string]fakeAWSUser         // SCIM ID -> user
	members map[string]map[string]struct{} // group SCIM ID -> user SCIM IDs

	// failOnce makes the next call of the named operation fail, once.
	failOnce map[string]error

	// writes records every write applied, in order, for the current run.
	writes []string

	seq int

	// strictMemberRemoval makes a member removal that names a deleted user
	// fail with 404 instead of being ignored.
	strictMemberRemoval bool
}

func newFakeAWS() *fakeAWS {
	return &fakeAWS{
		groups:   make(map[string]fakeAWSGroup),
		users:    make(map[string]fakeAWSUser),
		members:  make(map[string]map[string]struct{}),
		failOnce: make(map[string]error),
	}
}

func (f *fakeAWS) newID(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s-%d", prefix, f.seq)
}

func (f *fakeAWS) fail(op string) error {
	if err, ok := f.failOnce[op]; ok {
		delete(f.failOnce, op)
		return err
	}
	return nil
}

func (f *fakeAWS) groupIDByName(name string) (string, bool) {
	for id, g := range f.groups {
		if g.name == name {
			return id, true
		}
	}
	return "", false
}

func (f *fakeAWS) userIDByEmail(email string) (string, bool) {
	for id, u := range f.users {
		if u.email == email {
			return id, true
		}
	}
	return "", false
}

// addGroup and addUser seed the fake directly, outside any sync run.
func (f *fakeAWS) addGroup(name string, emails ...string) {
	id := f.newID("g")
	f.groups[id] = fakeAWSGroup{ipid: "ipid-" + name, name: name, email: name + "@example.com"}
	f.members[id] = make(map[string]struct{})
	for _, e := range emails {
		uid, ok := f.userIDByEmail(e)
		if !ok {
			uid = f.newID("u")
			f.users[uid] = fakeAWSUser{ipid: "ipid-" + e, email: e}
		}
		f.members[id][uid] = struct{}{}
	}
}

// deleteGroupOutOfBand simulates a group already gone from AWS when a run
// starts, as after an earlier run that deleted it and then failed.
func (f *fakeAWS) deleteGroupOutOfBand(name string) {
	id, ok := f.groupIDByName(name)
	if !ok {
		panic("no such group " + name)
	}
	delete(f.groups, id)
	delete(f.members, id)
}

// snapshot returns group name -> sorted member emails, the shape of
// emptyGroupWorld, so it compares directly with the directory.
func (f *fakeAWS) snapshot() emptyGroupWorld {
	w := make(emptyGroupWorld, len(f.groups))
	for id, g := range f.groups {
		emails := make([]string, 0, len(f.members[id]))
		for uid := range f.members[id] {
			emails = append(emails, f.users[uid].email)
		}
		slices.Sort(emails)
		w[g.name] = emails
	}
	return w
}

func (f *fakeAWS) userEmails() []string {
	emails := make([]string, 0, len(f.users))
	for _, u := range f.users {
		emails = append(emails, u.email)
	}
	slices.Sort(emails)
	return emails
}

func (f *fakeAWS) modelGroup(id string) *model.Group {
	g := f.groups[id]
	return model.GroupBuilder().WithIPID(g.ipid).WithSCIMID(id).WithName(g.name).WithEmail(g.email).Build()
}

func (f *fakeAWS) modelUser(id string) *model.User {
	u := f.users[id]
	return emptyGroupTestUser(u.email, id)
}

func (f *fakeAWS) GetGroups(context.Context) (*model.GroupsResult, error) {
	if err := f.fail("GetGroups"); err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(f.groups))
	groups := make([]*model.Group, 0, len(ids))
	for _, id := range ids {
		groups = append(groups, f.modelGroup(id))
	}
	return model.GroupsResultBuilder().WithResources(groups).Build(), nil
}

func (f *fakeAWS) CreateGroups(_ context.Context, gr *model.GroupsResult) (*model.GroupsResult, error) {
	if err := f.fail("CreateGroups"); err != nil {
		return nil, err
	}
	created := make([]*model.Group, 0, len(gr.Resources))
	for _, g := range gr.Resources {
		id, exists := f.groupIDByName(g.Name)
		if !exists {
			id = f.newID("g")
			f.groups[id] = fakeAWSGroup{ipid: g.IPID, name: g.Name, email: g.Email}
			f.members[id] = make(map[string]struct{})
			f.writes = append(f.writes, "CreateGroup "+g.Name)
		}
		created = append(created, model.GroupBuilder().
			WithIPID(g.IPID).WithSCIMID(id).WithName(g.Name).WithEmail(g.Email).Build())
	}
	return model.GroupsResultBuilder().WithResources(created).Build(), nil
}

func (f *fakeAWS) UpdateGroups(_ context.Context, gr *model.GroupsResult) (*model.GroupsResult, error) {
	if err := f.fail("UpdateGroups"); err != nil {
		return nil, err
	}
	for _, g := range gr.Resources {
		cur, ok := f.groups[g.SCIMID]
		if !ok {
			return nil, fmt.Errorf("fake PatchGroup %q (%s): %w GROUP does not exist", g.Name, g.SCIMID, errFakeNotFound)
		}
		cur.ipid = g.IPID
		f.groups[g.SCIMID] = cur
		f.writes = append(f.writes, "UpdateGroup "+g.Name)
	}
	return gr, nil
}

func (f *fakeAWS) DeleteGroups(_ context.Context, gr *model.GroupsResult) error {
	if err := f.fail("DeleteGroups"); err != nil {
		return err
	}
	for _, g := range gr.Resources {
		if g.SCIMID == "" {
			return fmt.Errorf("fake DeleteGroup %q: group id is empty", g.Name)
		}
		if _, ok := f.groups[g.SCIMID]; !ok {
			// pkg/aws turns this 404 into success.
			continue
		}
		delete(f.groups, g.SCIMID)
		delete(f.members, g.SCIMID)
		f.writes = append(f.writes, "DeleteGroup "+g.Name)
	}
	return nil
}

func (f *fakeAWS) GetUsers(context.Context) (*model.UsersResult, error) {
	if err := f.fail("GetUsers"); err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(f.users))
	users := make([]*model.User, 0, len(ids))
	for _, id := range ids {
		users = append(users, f.modelUser(id))
	}
	return model.UsersResultBuilder().WithResources(users).Build(), nil
}

func (f *fakeAWS) CreateUsers(_ context.Context, ur *model.UsersResult) (*model.UsersResult, error) {
	if err := f.fail("CreateUsers"); err != nil {
		return nil, err
	}
	created := make([]*model.User, 0, len(ur.Resources))
	for _, u := range ur.Resources {
		email := u.GetPrimaryEmailAddress()
		id, exists := f.userIDByEmail(email)
		if !exists {
			id = f.newID("u")
			f.users[id] = fakeAWSUser{ipid: u.IPID, email: email}
			f.writes = append(f.writes, "CreateUser "+email)
		}
		created = append(created, emptyGroupTestUser(email, id))
	}
	return model.UsersResultBuilder().WithResources(created).Build(), nil
}

func (f *fakeAWS) UpdateUsers(_ context.Context, ur *model.UsersResult) (*model.UsersResult, error) {
	if err := f.fail("UpdateUsers"); err != nil {
		return nil, err
	}
	for _, u := range ur.Resources {
		if _, ok := f.users[u.SCIMID]; !ok {
			return nil, fmt.Errorf("fake PutUser %s: %w USER does not exist", u.SCIMID, errFakeNotFound)
		}
		f.writes = append(f.writes, "UpdateUser "+u.GetPrimaryEmailAddress())
	}
	return ur, nil
}

func (f *fakeAWS) DeleteUsers(_ context.Context, ur *model.UsersResult) error {
	if err := f.fail("DeleteUsers"); err != nil {
		return err
	}
	for _, u := range ur.Resources {
		if u.SCIMID == "" {
			return fmt.Errorf("fake DeleteUser %q: user id is empty", u.GetPrimaryEmailAddress())
		}
		if _, ok := f.users[u.SCIMID]; !ok {
			// pkg/aws turns this 404 into success.
			continue
		}
		delete(f.users, u.SCIMID)
		for _, m := range f.members {
			delete(m, u.SCIMID)
		}
		f.writes = append(f.writes, "DeleteUser "+u.GetPrimaryEmailAddress())
	}
	return nil
}

// GetGroupsMembers mirrors scim.Provider.GetGroupsMembers: memberships are
// found per user in ur and kept only for groups in gr, one entry per group in
// gr, empty ones included.
func (f *fakeAWS) GetGroupsMembers(_ context.Context, gr *model.GroupsResult, ur *model.UsersResult) (*model.GroupsMembersResult, error) {
	if err := f.fail("GetGroupsMembers"); err != nil {
		return nil, err
	}
	gms := make([]*model.GroupMembers, 0, len(gr.Resources))
	for _, g := range gr.Resources {
		members := make([]*model.Member, 0)
		for _, u := range ur.Resources {
			if _, ok := f.members[g.SCIMID][u.SCIMID]; !ok {
				continue
			}
			members = append(members, model.MemberBuilder().
				WithIPID(u.IPID).
				WithSCIMID(u.SCIMID).
				WithEmail(u.GetPrimaryEmailAddress()).
				WithStatus("ACTIVE").
				Build())
		}
		gms = append(gms, model.GroupMembersBuilder().WithGroup(g).WithResources(members).Build())
	}
	return model.GroupsMembersResultBuilder().WithResources(gms).Build(), nil
}

func (f *fakeAWS) checkGroup(op string, g *model.Group) error {
	if g.SCIMID == "" {
		return fmt.Errorf("fake %s %q: group id is empty", op, g.Name)
	}
	if _, ok := f.groups[g.SCIMID]; !ok {
		return fmt.Errorf("fake %s %q (%s): %w GROUP does not exist", op, g.Name, g.SCIMID, errFakeNotFound)
	}
	return nil
}

func (f *fakeAWS) CreateGroupsMembers(_ context.Context, gmr *model.GroupsMembersResult) (*model.GroupsMembersResult, error) {
	if err := f.fail("CreateGroupsMembers"); err != nil {
		return nil, err
	}
	out := make([]*model.GroupMembers, 0, len(gmr.Resources))
	for _, gm := range gmr.Resources {
		if err := f.checkGroup("PatchGroup add", gm.Group); err != nil {
			return nil, err
		}
		members := make([]*model.Member, 0, len(gm.Resources))
		for _, m := range gm.Resources {
			uid := m.SCIMID
			if uid == "" {
				// scim.Provider looks the user up by user name.
				id, ok := f.userIDByEmail(m.Email)
				if !ok {
					return nil, fmt.Errorf("fake GetUserByUserName %q: %w", m.Email, errFakeNotFound)
				}
				uid = id
			}
			if _, ok := f.users[uid]; !ok {
				return nil, fmt.Errorf("fake PatchGroup add %q to %q: user %s: %w USER does not exist", m.Email, gm.Group.Name, uid, errFakeNotFound)
			}
			f.members[gm.Group.SCIMID][uid] = struct{}{}
			f.writes = append(f.writes, "AddMember "+gm.Group.Name+"/"+m.Email)
			members = append(members, model.MemberBuilder().
				WithIPID(m.IPID).WithSCIMID(uid).WithEmail(m.Email).WithStatus(m.Status).Build())
		}
		out = append(out, model.GroupMembersBuilder().WithGroup(gm.Group).WithResources(members).Build())
	}
	return model.GroupsMembersResultBuilder().WithResources(out).Build(), nil
}

func (f *fakeAWS) DeleteGroupsMembers(_ context.Context, gmr *model.GroupsMembersResult) error {
	if err := f.fail("DeleteGroupsMembers"); err != nil {
		return err
	}
	for _, gm := range gmr.Resources {
		if err := f.checkGroup("PatchGroup remove", gm.Group); err != nil {
			return err
		}
		for _, m := range gm.Resources {
			if _, ok := f.users[m.SCIMID]; !ok && f.strictMemberRemoval {
				return fmt.Errorf("fake PatchGroup remove %q from %q: user %s: %w USER does not exist", m.Email, gm.Group.Name, m.SCIMID, errFakeNotFound)
			}
			delete(f.members[gm.Group.SCIMID], m.SCIMID)
			f.writes = append(f.writes, "RemoveMember "+gm.Group.Name+"/"+m.Email)
		}
	}
	return nil
}

var _ SCIMService = (*fakeAWS)(nil)

// failingStateRepository wraps jsonStateRepository so a run can lose its
// SetState, as when S3 refuses the write after every AWS change was applied.
type failingStateRepository struct {
	jsonStateRepository
	failNextSet bool
}

func (r *failingStateRepository) SetState(ctx context.Context, s *model.State) error {
	if r.failNextSet {
		r.failNextSet = false
		return errors.New("fake S3: PutObject failed")
	}
	return r.jsonStateRepository.SetState(ctx, s)
}

func newFakeAWSSyncService(t *testing.T, world *emptyGroupWorld, aws *fakeAWS, repo StateRepository) *SyncService {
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

	svc, err := NewSyncService(prov, aws, repo)
	require.NoError(t, err)
	return svc
}

// sortedWorld returns w with every member list sorted, for comparison with
// fakeAWS.snapshot.
func sortedWorld(w emptyGroupWorld) emptyGroupWorld {
	out := make(emptyGroupWorld, len(w))
	for name, emails := range w {
		e := slices.Clone(emails)
		if e == nil {
			e = []string{}
		}
		slices.Sort(e)
		out[name] = e
	}
	return out
}

// assertConverged checks, after a successful run, that AWS holds exactly the
// directory and that the stored state carries the hashes the next run compares
// with the identity provider, and only SCIM IDs that are live in AWS.
func assertConverged(t *testing.T, run int, world emptyGroupWorld, aws *fakeAWS, repo *jsonStateRepository) {
	t.Helper()

	assert.Equalf(t, sortedWorld(world), aws.snapshot(), "run %d: AWS groups and memberships", run)
	assert.Equalf(t, world.userEmails(), aws.userEmails(), "run %d: AWS users", run)

	state, err := repo.GetState(t.Context())
	require.NoError(t, err)

	assert.Equalf(t, world.idpGroups().HashCode, state.Resources.Groups.HashCode, "run %d: state groups hash", run)
	assert.Equalf(t, world.idpUsers().HashCode, state.Resources.Users.HashCode, "run %d: state users hash", run)
	assertStateGroupsMembersMatchProvider(t, run, world, repo)

	for _, g := range state.Resources.Groups.Resources {
		assert.Containsf(t, aws.groups, g.SCIMID, "run %d: state group %q has a SCIM ID AWS does not know", run, g.Name)
	}
	for _, u := range state.Resources.Users.Resources {
		assert.Containsf(t, aws.users, u.SCIMID, "run %d: state user %q has a SCIM ID AWS does not know", run, u.GetPrimaryEmailAddress())
	}
	for _, gm := range state.Resources.GroupsMembers.Resources {
		assert.Containsf(t, aws.groups, gm.Group.SCIMID, "run %d: state groups-members %q has a SCIM ID AWS does not know", run, gm.Group.Name)
	}
}

type staleStep struct {
	// change is applied before the run: to the directory, to AWS, or both.
	change func(w emptyGroupWorld, aws *fakeAWS, repo *failingStateRepository)
	// wantErr, when set, is the injected failure the run must report. The run
	// after it must recover.
	wantErr string
}

type staleScenario struct {
	name    string
	initial emptyGroupWorld
	// seedAWS sets up AWS before the first run. nil means AWS starts empty and
	// the first run creates everything.
	seedAWS func(aws *fakeAWS)
	// steps are applied before runs 2, 3, ... in order. Two further runs follow
	// the last step, and they must write nothing.
	steps               []staleStep
	strictMemberRemoval bool
}

func removeGroup(name string) func(emptyGroupWorld, *fakeAWS, *failingStateRepository) {
	return func(w emptyGroupWorld, _ *fakeAWS, _ *failingStateRepository) { delete(w, name) }
}

func runStaleScenarios(t *testing.T, tests []staleScenario) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			world := sortedWorld(tc.initial)
			aws := newFakeAWS()
			aws.strictMemberRemoval = tc.strictMemberRemoval
			if tc.seedAWS != nil {
				tc.seedAWS(aws)
			}
			repo := &failingStateRepository{}
			svc := newFakeAWSSyncService(t, &world, aws, repo)

			steps := append([]staleStep{{}}, tc.steps...)   // run 1: first sync
			steps = append(steps, staleStep{}, staleStep{}) // two quiet runs

			for i, step := range steps {
				run := i + 1
				if step.change != nil {
					step.change(world, aws, repo)
				}
				aws.writes = nil

				err := svc.SyncGroupsAndTheirMembers(t.Context())
				if step.wantErr != "" {
					require.ErrorContainsf(t, err, step.wantErr, "run %d: expected the injected failure", run)
					continue
				}
				require.NoErrorf(t, err, "run %d: sync failed; writes applied before the failure: %s",
					run, strings.Join(aws.writes, ", "))

				assertConverged(t, run, world, aws, &repo.jsonStateRepository)

				if run > len(steps)-2 {
					assert.Emptyf(t, aws.writes, "run %d: a stable directory must cause no AWS writes", run)
				}
			}
		})
	}
}

// TestSync_GroupLeavesDirectory covers
// https://github.com/slashdevops/idp-scim-sync/issues/689: a group that leaves
// the directory (deleted, renamed, or filtered out) is deleted from AWS, and
// its members must not be patched afterwards.
func TestSync_GroupLeavesDirectory(t *testing.T) {
	runStaleScenarios(t, []staleScenario{
		{
			name:    "group with members leaves the directory",
			initial: emptyGroupWorld{"eng": {"alice@example.com", "bob@example.com"}, "gone": {"alice@example.com"}},
			steps:   []staleStep{{change: removeGroup("gone")}},
		},
		{
			name:    "control: empty group leaves the directory",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "empty": {}},
			steps:   []staleStep{{change: removeGroup("empty")}},
		},
		{
			name:    "group renamed in the directory",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "ops": {"bob@example.com"}},
			steps: []staleStep{{change: func(w emptyGroupWorld, _ *fakeAWS, _ *failingStateRepository) {
				w["platform"] = w["ops"]
				delete(w, "ops")
			}}},
		},
		{
			name:    "group leaves together with its only member",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "gone": {"carol@example.com"}},
			steps:   []staleStep{{change: removeGroup("gone")}},
		},
		{
			// Guards any fix against under-revoking: the surviving group's
			// removal must still reach AWS.
			name: "group leaves while a surviving group loses a member",
			initial: emptyGroupWorld{
				"eng":   {"alice@example.com", "bob@example.com"},
				"other": {"bob@example.com"},
				"gone":  {"alice@example.com"},
			},
			steps: []staleStep{{change: func(w emptyGroupWorld, _ *fakeAWS, _ *failingStateRepository) {
				delete(w, "gone")
				w["eng"] = []string{"alice@example.com"}
			}}},
		},
		{
			// The reporter's log: DeleteGroup already answers "does not exists".
			name:    "already wedged: group gone from AWS and directory, still in state",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "gone": {"alice@example.com"}},
			steps: []staleStep{{change: func(w emptyGroupWorld, aws *fakeAWS, _ *failingStateRepository) {
				delete(w, "gone")
				aws.deleteGroupOutOfBand("gone")
			}}},
		},
		{
			// A run that deleted the group and then failed (throttling, a Lambda
			// timeout) leaves the group in the state but not in AWS.
			name:    "run fails after the group was deleted in AWS, next run replays",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "gone": {"alice@example.com"}},
			steps: []staleStep{
				{
					change: func(w emptyGroupWorld, aws *fakeAWS, _ *failingStateRepository) {
						delete(w, "gone")
						w["eng"] = append(w["eng"], "bob@example.com")
						aws.failOnce["CreateGroupsMembers"] = errors.New("fake: throttled")
					},
					wantErr: "fake: throttled",
				},
				{},
			},
		},
		{
			name:    "state write fails after every AWS change, next run replays",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "ops": {"bob@example.com"}},
			steps: []staleStep{
				{
					change: func(w emptyGroupWorld, _ *fakeAWS, repo *failingStateRepository) {
						w["eng"] = append(w["eng"], "bob@example.com")
						w["ops"] = []string{}
						repo.failNextSet = true
					},
					wantErr: "fake S3: PutObject failed",
				},
				{},
			},
		},
		{
			name:    "group removed, then added back with the same name",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}, "ops": {"bob@example.com"}},
			steps: []staleStep{
				{change: removeGroup("ops")},
				{change: func(w emptyGroupWorld, _ *fakeAWS, _ *failingStateRepository) {
					w["ops"] = []string{"bob@example.com"}
				}},
			},
		},
		{
			name:    "first run: AWS holds an extra group with members",
			initial: emptyGroupWorld{"eng": {"alice@example.com"}},
			seedAWS: func(aws *fakeAWS) {
				aws.addGroup("eng", "alice@example.com")
				aws.addGroup("legacy", "alice@example.com")
			},
		},
	})
}

// TestSync_UserLeavesDirectory covers a member removal that names a user the
// same run has just deleted. What AWS answers to that is undocumented, so each
// case runs against both answers.
func TestSync_UserLeavesDirectory(t *testing.T) {
	var tests []staleScenario
	for _, strict := range []bool{false, true} {
		suffix := ", AWS ignores removing a deleted user"
		if strict {
			suffix = ", AWS answers 404 to removing a deleted user"
		}
		tests = append(tests,
			staleScenario{
				name:                "user leaves every group (offboarding)" + suffix,
				initial:             emptyGroupWorld{"eng": {"alice@example.com", "bob@example.com"}},
				strictMemberRemoval: strict,
				steps: []staleStep{{change: func(w emptyGroupWorld, _ *fakeAWS, _ *failingStateRepository) {
					w["eng"] = []string{"alice@example.com"}
				}}},
			},
			staleScenario{
				name:                "user primary email changes" + suffix,
				initial:             emptyGroupWorld{"eng": {"alice@example.com"}},
				strictMemberRemoval: strict,
				steps: []staleStep{{change: func(w emptyGroupWorld, _ *fakeAWS, _ *failingStateRepository) {
					w["eng"] = []string{"alice.new@example.com"}
				}}},
			},
		)
	}
	runStaleScenarios(t, tests)
}
