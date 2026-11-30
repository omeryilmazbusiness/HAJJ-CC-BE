package authz_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

var (
	sector, region, camp, tent = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	otherCamp, otherTent       = uuid.New(), uuid.New()

	inSector    = scope.Path{SectorID: sector}
	inRegion    = scope.Path{SectorID: sector, RegionID: region}
	inCamp      = scope.Path{SectorID: sector, RegionID: region, CampID: camp}
	inTent      = scope.Path{SectorID: sector, RegionID: region, CampID: camp, TentID: tent}
	inOtherCamp = scope.Path{SectorID: sector, RegionID: region, CampID: otherCamp}
	inOtherTent = scope.Path{SectorID: sector, RegionID: region, CampID: otherCamp, TentID: otherTent}
)

func grant(level int, kind scope.Kind, path scope.Path, perms ...authz.Permission) authz.Grant {
	return authz.Grant{RoleID: uuid.New(), Level: level, Kind: kind, Path: path, Permissions: perms}
}

func principal(grants ...authz.Grant) authz.Principal {
	return authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), grants)
}

func TestNewPrincipalDerivesTheSummary(t *testing.T) {
	p := principal(
		grant(40, scope.Camp, inCamp, authz.TaskCreate, authz.ChecklistSubmit),
		grant(50, scope.Tent, inOtherTent, authz.ChecklistSubmit, authz.QMSIssueCreate),
	)
	if p.Level != 40 || p.FullAccess {
		t.Errorf("level %d, full access %t; want the most senior level 40", p.Level, p.FullAccess)
	}
	want := []authz.Permission{authz.ChecklistSubmit, authz.QMSIssueCreate, authz.TaskCreate}
	if !slices.Equal(p.Granted, want) {
		t.Errorf("granted %v, want %v", p.Granted, want)
	}

	bare := principal()
	if bare.Level != authz.Unranked || bare.FullAccess || len(bare.Granted) != 0 || !bare.Scope().Empty() {
		t.Errorf("a principal without roles: %+v", bare)
	}

	admin := principal(authz.Grant{Level: 0, FullAccess: true, Kind: scope.Company})
	if !admin.FullAccess || admin.Level != 0 || !admin.Can(authz.SeasonManage) || !admin.Scope().Unrestricted() {
		t.Errorf("an administrator: %+v", admin)
	}
}

func TestAPermissionIsHeldWhereItsRoleIs(t *testing.T) {
	// Manages one camp; is a mere amir of a tent in another.
	p := principal(
		grant(40, scope.Camp, inCamp, authz.TaskCreate, authz.UserProvisionChild),
		grant(50, scope.Tent, inOtherTent, authz.ChecklistSubmit),
	)

	if !p.Can(authz.TaskCreate) || !p.Can(authz.ChecklistSubmit) || p.Can(authz.RoleManage) {
		t.Error("Can must report the permissions held anywhere")
	}

	cases := []struct {
		name string
		perm authz.Permission
		path scope.Path
		want bool
	}{
		{"in the managed camp", authz.TaskCreate, inCamp, true},
		{"in a tent of the managed camp", authz.TaskCreate, inTent, true},
		{"in the tent where only the amir role applies", authz.TaskCreate, inOtherTent, false},
		{"the amir's permission in the amir's tent", authz.ChecklistSubmit, inOtherTent, true},
		{"the amir's permission in the managed camp", authz.ChecklistSubmit, inCamp, false},
		{"in the camp above the amir's tent", authz.ChecklistSubmit, inOtherCamp, false},
		{"in the region above", authz.TaskCreate, inRegion, false},
		{"company-wide", authz.TaskCreate, scope.Path{}, false},
		{"a permission not held at all", authz.RoleManage, inCamp, false},
	}
	for _, c := range cases {
		if got := p.CanIn(c.perm, c.path); got != c.want {
			t.Errorf("%s: CanIn(%s) = %t", c.name, c.perm, got)
		}
	}

	if !p.Scope().Covers(inTent) || !p.Scope().Covers(inOtherTent) || p.Scope().Covers(inOtherCamp) {
		t.Error("Scope must be the union of every role's reach")
	}
	if set := p.ScopeFor(authz.RoleManage); !set.Empty() {
		t.Errorf("ScopeFor a permission not held = %+v", set)
	}
}

func TestCompanyWideGrantsReachEverything(t *testing.T) {
	p := principal(grant(10, scope.Company, scope.Path{}, authz.TopologyManage))
	if !p.ScopeFor(authz.TopologyManage).Unrestricted() || !p.CanIn(authz.TopologyManage, scope.Path{}) || !p.CanIn(authz.TopologyManage, inTent) {
		t.Error("a company-wide role must reach the company and everything in it")
	}
	if p.CanIn(authz.SeasonManage, inTent) {
		t.Error("a permission the role lacks must not be held anywhere")
	}
}

// Whatever went wrong in the data, a grant must fail towards less access.
func TestMalformedGrantsReachNothing(t *testing.T) {
	cases := map[string]authz.Grant{
		"a company role with a path":       grant(10, scope.Company, inCamp, authz.TaskCreate),
		"a camp role without a path":       grant(40, scope.Camp, scope.Path{}, authz.TaskCreate),
		"a camp role on a tent path":       grant(40, scope.Camp, inTent, authz.TaskCreate),
		"a tent role on a camp path":       grant(50, scope.Tent, inCamp, authz.TaskCreate),
		"a contractor role":                grant(60, scope.Contractor, scope.Path{}, authz.TaskCreate),
		"a role of an unknown kind":        grant(40, scope.Kind("galaxy"), scope.Path{}, authz.TaskCreate),
		"a role on a path with a gap":      grant(40, scope.Camp, scope.Path{SectorID: sector, CampID: camp}, authz.TaskCreate),
		"an administrator role on a camp?": {Level: 0, FullAccess: true, Kind: scope.Camp},
	}
	for name, g := range cases {
		if reach := g.Reach(); !reach.Empty() {
			t.Errorf("%s reaches %+v", name, reach)
		}
		p := principal(g)
		if p.CanIn(authz.TaskCreate, inCamp) || p.CanIn(authz.TaskCreate, scope.Path{}) {
			t.Errorf("%s grants a permission somewhere", name)
		}
	}
}

func TestAuthorityIsLocal(t *testing.T) {
	p := principal(
		grant(30, scope.Region, inRegion, authz.UserProvisionChild),
		grant(20, scope.Sector, inSector, authz.TaskReadSubtree), // senior, but cannot provision
		grant(50, scope.Tent, inOtherTent, authz.ChecklistSubmit),
	)

	a, ok := p.AuthorityIn(authz.UserProvisionChild, inCamp)
	if !ok || a.Level != 30 || a.FullAccess {
		t.Errorf("authority in the camp = %+v, %t; want the supervisor's level 30", a, ok)
	}
	if !a.Outranks(40) || a.Outranks(30) || a.Outranks(20) {
		t.Error("a role outranks strictly junior roles only")
	}
	if _, ok := p.AuthorityIn(authz.UserProvisionChild, inSector); ok {
		t.Error("the sector role does not provision users, so there is no authority in the sector")
	}
	if _, ok := p.AuthorityIn(authz.UserProvisionChild, scope.Path{}); ok {
		t.Error("no authority company-wide")
	}

	admin := principal(authz.Grant{Level: 0, FullAccess: true, Kind: scope.Company})
	a, ok = admin.AuthorityIn(authz.UserProvisionChild, scope.Path{})
	if !ok || !a.FullAccess || !a.Outranks(0) {
		t.Errorf("an administrator's authority = %+v, %t; administrators outrank even each other", a, ok)
	}
}

func TestPermissionsOfAnAdministratorAreTheCatalog(t *testing.T) {
	admin := principal(authz.Grant{Level: 0, FullAccess: true, Kind: scope.Company})
	if got := admin.Permissions(); len(got) != len(authz.Catalog()) || !slices.IsSorted(got) {
		t.Errorf("got %d permissions, want the %d of the catalog, sorted", len(got), len(authz.Catalog()))
	}
	for _, code := range []authz.Permission{authz.TopologyManage, authz.SeasonManage} {
		if !authz.Known(code) {
			t.Errorf("%s is missing from the catalog", code)
		}
	}
}
