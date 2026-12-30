package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// A small organization for the delegation rules.
var (
	mina                = scope.Path{SectorID: uuid.New()}
	turkey              = scope.Path{SectorID: mina.SectorID, RegionID: uuid.New()}
	campA               = scope.Path{SectorID: mina.SectorID, RegionID: turkey.RegionID, CampID: uuid.New()}
	campB               = scope.Path{SectorID: mina.SectorID, RegionID: turkey.RegionID, CampID: uuid.New()}
	tentA1              = scope.Path{SectorID: mina.SectorID, RegionID: turkey.RegionID, CampID: campA.CampID, TentID: uuid.New()}
	tentB1              = scope.Path{SectorID: mina.SectorID, RegionID: turkey.RegionID, CampID: campB.CampID, TentID: uuid.New()}
	wholeCompany        = scope.Path{}
	managerPermissions  = []authz.Permission{authz.TaskCreate, authz.ChecklistSubmit, authz.QMSIssueCreate, authz.UserProvisionChild}
	amirPermissions     = []string{"checklist.submit", "qms.issue.create"}
	campManagerOfA      = on(40, scope.Camp, campA, managerPermissions...)
	regionSupervisor    = on(30, scope.Region, turkey, managerPermissions...)
	companyAdministator = administrator()
)

func roleOf(t *testing.T, name string, level int, kind scope.Kind, permissions ...string) *domain.Role {
	t.Helper()
	role, err := domain.NewRole(uuid.New(), uuid.New(),
		domain.RoleAttributes{Name: name, Level: level, ScopeType: string(kind)}, permissions, time.Now())
	if err != nil {
		t.Fatalf("new role: %v", err)
	}
	return role
}

func held(level int, kind scope.Kind, path scope.Path) domain.HeldRole {
	return domain.HeldRole{AssignmentID: uuid.New(), RoleID: uuid.New(), Level: level, ScopeType: kind, ScopeID: path.NodeID(), Path: path}
}

func TestAssignableWithinTheActorsScopeBelowTheActorsRank(t *testing.T) {
	amir := roleOf(t, "Amir", 50, scope.Tent, amirPermissions...)
	campManager := roleOf(t, "Camp Manager", 40, scope.Camp, "task.create", "checklist.submit")
	inspector := roleOf(t, "Inspector", 45, scope.Camp, "qms.issue.create")
	deputy := roleOf(t, "Deputy", 41, scope.Camp, "task.create", "announcement.publish")
	gpm := roleOf(t, "GPM", 10, scope.Company, "task.create")
	admin := domain.NewAdminRole(uuid.New(), uuid.New(), "Admin", "", time.Now())

	cases := []struct {
		name  string
		actor authz.Principal
		role  *domain.Role
		path  scope.Path
		want  error
	}{
		{"a camp manager makes an amir of a tent of the camp", campManagerOfA, amir, tentA1, nil},
		{"a camp manager makes an inspector of the camp", campManagerOfA, inspector, campA, nil},
		{"a supervisor makes a camp manager in the region", regionSupervisor, campManager, campB, nil},
		{"an administrator makes a GPM", companyAdministator, gpm, wholeCompany, nil},
		{"an administrator makes another administrator", companyAdministator, admin, wholeCompany, nil},

		// Sideways: another camp, with a camp_id the actor merely knows.
		{"an amir of a tent of another camp", campManagerOfA, amir, tentB1, scope.ErrOutOfScope},
		{"an inspector of another camp", campManagerOfA, inspector, campB, scope.ErrOutOfScope},
		// Upwards in the tree: the camp is in the region, not the reverse.
		{"a role on the region above", campManagerOfA, roleOf(t, "Helper", 60, scope.Region), turkey, scope.ErrOutOfScope},
		{"a company-wide role from a camp", campManagerOfA, roleOf(t, "Helper", 60, scope.Company), wholeCompany, scope.ErrOutOfScope},

		// Upwards in rank.
		{"a peer", campManagerOfA, campManager, campA, domain.ErrRoleNotJunior},
		{"a superior", campManagerOfA, roleOf(t, "Chief", 20, scope.Camp), campA, domain.ErrRoleNotJunior},
		{"an administrator, by a GPM", companyWide(10, authz.UserProvisionChild), admin, wholeCompany, domain.ErrRoleNotJunior},

		// A junior role that carries more than the actor holds.
		{"a junior role with a permission the actor lacks", campManagerOfA, deputy, campA, domain.ErrPermissionNotHeld},

		// The node must be of the kind the role is held on.
		{"a tent role on a camp", campManagerOfA, amir, campA, domain.ErrAssignmentInvalid},
		{"a camp role on the company", companyAdministator, campManager, wholeCompany, domain.ErrAssignmentInvalid},
		{"a company role on a camp", companyAdministator, gpm, campA, domain.ErrAssignmentInvalid},
		{"a role on a path with a gap", companyAdministator, campManager, scope.Path{SectorID: mina.SectorID, CampID: campA.CampID}, domain.ErrAssignmentInvalid},

		// Without the permission there is nothing to delegate.
		{"an actor who cannot provision users", on(40, scope.Camp, campA, authz.TaskCreate), amir, tentA1, scope.ErrOutOfScope},
		{"an actor without any role", authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), nil), amir, tentA1, scope.ErrOutOfScope},
	}
	for _, c := range cases {
		if err := domain.EnsureAssignable(c.actor, c.role, c.path); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

// Rank is judged where the role is to be held: being senior somewhere else
// gives nothing here.
func TestSeniorityElsewhereDoesNotCount(t *testing.T) {
	// Supervises a region in another sector; is a camp manager of camp A.
	elsewhere := scope.Path{SectorID: uuid.New(), RegionID: uuid.New()}
	actor := authz.NewPrincipal(uuid.New(), uuid.New(), uuid.New(), []authz.Grant{
		{RoleID: uuid.New(), Level: 30, Kind: scope.Region, Path: elsewhere, Permissions: managerPermissions},
		{RoleID: uuid.New(), Level: 40, Kind: scope.Camp, Path: campA, Permissions: managerPermissions},
	})
	campManager := roleOf(t, "Camp Manager", 40, scope.Camp, "task.create")

	if err := domain.EnsureAssignable(actor, campManager, campA); !errors.Is(err, domain.ErrRoleNotJunior) {
		t.Errorf("made a peer in camp A on the strength of a role elsewhere: %v", err)
	}
	inTheirRegion := scope.Path{SectorID: elsewhere.SectorID, RegionID: elsewhere.RegionID, CampID: uuid.New()}
	if err := domain.EnsureAssignable(actor, campManager, inTheirRegion); err != nil {
		t.Errorf("a supervisor could not make a camp manager in their own region: %v", err)
	}
}

func TestMissingPermissionsAreNamed(t *testing.T) {
	role := roleOf(t, "Deputy", 41, scope.Camp, "task.create", "announcement.publish", "role.manage")
	err := domain.EnsureAssignable(campManagerOfA, role, campA)
	if !errors.Is(err, domain.ErrPermissionNotHeld) {
		t.Fatalf("got %v, want ErrPermissionNotHeld", err)
	}
	detail := fieldsOf(t, err)["role_id"]
	if !strings.Contains(detail, "announcement.publish") || !strings.Contains(detail, "role.manage") || strings.Contains(detail, "task.create") {
		t.Errorf("the error must name exactly what is missing: %q", detail)
	}
}

func TestManageableOnlyWhenOutrankedEverywhere(t *testing.T) {
	me := campManagerOfA
	amirHere := held(50, scope.Tent, tentA1)
	amirThere := held(50, scope.Tent, tentB1)
	peerHere := held(40, scope.Camp, campA)

	cases := []struct {
		name  string
		actor authz.Principal
		user  uuid.UUID
		held  []domain.HeldRole
		want  error
	}{
		{"an amir of the camp", me, uuid.New(), []domain.HeldRole{amirHere}, nil},
		{"an amir who also works in another camp", me, uuid.New(), []domain.HeldRole{amirHere, amirThere}, domain.ErrUserNotManageable},
		{"a peer in the same camp", me, uuid.New(), []domain.HeldRole{peerHere}, domain.ErrUserNotManageable},
		{"a superior", me, uuid.New(), []domain.HeldRole{held(30, scope.Region, turkey)}, domain.ErrUserNotManageable},
		{"someone with no role at all", me, uuid.New(), nil, domain.ErrUserNotManageable},
		{"someone with no role, by whoever staffs the company", companyWide(10, authz.UserProvisionChild), uuid.New(), nil, nil},
		{"oneself", me, me.UserID, []domain.HeldRole{amirHere}, domain.ErrCannotManageSelf},
		{"the supervisor reaches both camps", regionSupervisor, uuid.New(), []domain.HeldRole{amirHere, amirThere}, nil},
		{"an administrator, by an administrator", companyAdministator, uuid.New(), []domain.HeldRole{{Level: 0, FullAccess: true, ScopeType: scope.Company}}, nil},
		{"an administrator, by a GPM", companyWide(10, authz.UserProvisionChild), uuid.New(), []domain.HeldRole{{Level: 0, FullAccess: true, ScopeType: scope.Company}}, domain.ErrUserNotManageable},
		{"oneself, as an administrator", companyAdministator, companyAdministator.UserID, nil, domain.ErrCannotManageSelf},
	}
	for _, c := range cases {
		if err := domain.EnsureManageable(c.actor, c.user, c.held); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestRevocable(t *testing.T) {
	if err := domain.EnsureRevocable(campManagerOfA, held(50, scope.Tent, tentA1)); err != nil {
		t.Errorf("a camp manager could not take an amir's tent away: %v", err)
	}
	for name, h := range map[string]domain.HeldRole{
		"a role in another camp": held(50, scope.Tent, tentB1),
		"a peer's role":          held(40, scope.Camp, campA),
		"a company-wide role":    held(60, scope.Company, wholeCompany),
	} {
		if err := domain.EnsureRevocable(campManagerOfA, h); !errors.Is(err, domain.ErrUserNotManageable) {
			t.Errorf("%s: got %v, want ErrUserNotManageable", name, err)
		}
	}
}

func TestVisibility(t *testing.T) {
	here, there, companyWideRole := held(50, scope.Tent, tentA1), held(50, scope.Tent, tentB1), held(60, scope.Company, wholeCompany)

	if !domain.VisibleTo(campManagerOfA, []domain.HeldRole{there, here}) {
		t.Error("a user with a role in the camp must be visible to its manager")
	}
	if got := domain.VisibleRoles(campManagerOfA, []domain.HeldRole{there, here, companyWideRole}); len(got) != 1 || got[0].AssignmentID != here.AssignmentID {
		t.Errorf("visible roles = %+v, want only the one in the camp", got)
	}
	for name, roles := range map[string][]domain.HeldRole{
		"only works in another camp": {there},
		"holds a company-wide role":  {companyWideRole},
		"holds nothing":              nil,
	} {
		if domain.VisibleTo(campManagerOfA, roles) {
			t.Errorf("a user who %s is visible to the manager of camp A", name)
		}
		if !domain.VisibleTo(companyAdministator, roles) {
			t.Errorf("a user who %s is hidden from an administrator", name)
		}
	}
	// Seeing a place is not staffing it.
	watcher := on(45, scope.Camp, campA, authz.QMSIssueCreate)
	if domain.VisibleTo(watcher, []domain.HeldRole{here}) || !domain.StaffingScope(watcher).Empty() {
		t.Error("someone who cannot provision users sees them")
	}
}

func TestHoldsFullAccess(t *testing.T) {
	if domain.HoldsFullAccess([]domain.HeldRole{held(40, scope.Camp, campA)}) || domain.HoldsFullAccess(nil) {
		t.Error("an ordinary user reported as administrator")
	}
	if !domain.HoldsFullAccess([]domain.HeldRole{held(40, scope.Camp, campA), {FullAccess: true}}) {
		t.Error("an administrator not recognised")
	}
}

// --- the account ---------------------------------------------------------------

func someUser(t *testing.T) *domain.User {
	t.Helper()
	user, err := domain.NewUser(domain.NewUserParams{
		ID: uuid.New(), TenantID: uuid.New(), Email: "omar@example.com", FullName: "Omar Amir", PasswordHash: "hash", Now: t0,
	})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestUpdateProfile(t *testing.T) {
	user := someUser(t)
	later := t0.Add(time.Hour)

	if err := user.UpdateProfile(domain.Profile{FullName: "  Omar Al-Amir ", Email: "Omar.Amir@Example.com", Phone: "+966 50 123 4567"}, later); err != nil {
		t.Fatalf("update: %v", err)
	}
	s := user.Snapshot()
	if s.FullName != "Omar Al-Amir" || s.Email != "omar.amir@example.com" || s.Phone != "+966501234567" || !s.UpdatedAt.Equal(later) {
		t.Errorf("unexpected profile: %+v", s)
	}

	err := user.UpdateProfile(domain.Profile{FullName: "O", Email: "not-an-address", Phone: "12"}, later.Add(time.Hour))
	if !errors.Is(err, domain.ErrUserInvalid) {
		t.Fatalf("got %v, want ErrUserInvalid", err)
	}
	if fields := fieldsOf(t, err); fields["full_name"] == "" || fields["email"] == "" || fields["phone"] == "" {
		t.Errorf("every invalid field must be reported: %v", fields)
	}
	if got := user.Snapshot(); got != s {
		t.Errorf("a refused update changed the user: %+v", got)
	}

	if err := user.UpdateProfile(domain.Profile{FullName: "Omar"}, later); !errors.Is(err, domain.ErrUserInvalid) {
		t.Errorf("a user without any identifier: %v", err)
	}
}

func TestDisableAndEnable(t *testing.T) {
	user := someUser(t)

	if !user.Disable(t0.Add(time.Minute)) || user.Status() != domain.UserDisabled {
		t.Fatal("disable did nothing")
	}
	if user.Disable(t0.Add(time.Hour)) {
		t.Error("disabling twice reported a change")
	}
	if !errors.Is(user.EnsureCanSignIn(t0.Add(time.Hour)), domain.ErrUserDisabled) {
		t.Error("a disabled user may sign in")
	}
	// Never chose a password: back to invited.
	if !user.Enable(t0.Add(2*time.Hour)) || user.Status() != domain.UserInvited {
		t.Errorf("status after enabling = %s, want invited", user.Status())
	}
	if user.Enable(t0.Add(3 * time.Hour)) {
		t.Error("enabling twice reported a change")
	}

	user.SetPassword("own", t0.Add(4*time.Hour))
	user.Disable(t0.Add(5 * time.Hour))
	if user.Enable(t0.Add(6 * time.Hour)); user.Status() != domain.UserActive {
		t.Errorf("status after enabling = %s, want active: the user had chosen a password", user.Status())
	}
}

func TestTemporaryPasswordMustBeReplaced(t *testing.T) {
	user := someUser(t)
	user.SetPassword("own", t0)
	policy := domain.LockoutPolicy{MaxFailedLogins: 1, LockDuration: time.Hour}
	if !user.RecordFailedLogin(t0, policy) {
		t.Fatal("the account did not lock")
	}

	user.SetTemporaryPassword("temporary", t0.Add(time.Minute))
	if user.PasswordHash() != "temporary" || !user.MustChangePassword() {
		t.Error("the temporary password was not stored as one that must be replaced")
	}
	if err := user.EnsureCanSignIn(t0.Add(2 * time.Minute)); err != nil {
		t.Errorf("a reset must lift the lock: %v", err)
	}
	if user.Status() != domain.UserActive {
		t.Errorf("status = %s: a reset must not change it", user.Status())
	}
}

func TestDefaultRolesFitTheTree(t *testing.T) {
	kinds := map[string]scope.Kind{}
	for _, role := range domain.DefaultRoles() {
		kinds[role.Name] = role.ScopeType
	}
	want := map[string]scope.Kind{
		"Company Admin": scope.Company, "GPM": scope.Company, "Sector GM": scope.Sector,
		"Region Supervisor": scope.Region, "Field Test Engineer": scope.Region,
		"Camp Manager": scope.Camp, "QMS Inspector": scope.Camp,
		"Amir": scope.Tent, "Contractor Admin": scope.Contractor,
	}
	for name, kind := range want {
		if kinds[name] != kind {
			t.Errorf("%s is held on a %q, want a %q", name, kinds[name], kind)
		}
	}
	// An amir sees and finishes the tasks of their tents, their manager checks them.
	// migrations/0040 gives the same to companies that already exist.
	needs := map[string][]authz.Permission{
		"Amir":         {authz.TaskReadSubtree, authz.TaskSubmitTest},
		"Camp Manager": {authz.TaskReadSubtree, authz.TaskSubmitTest, authz.TaskVerify},
	}
	for _, role := range domain.DefaultRoles() {
		for _, p := range needs[role.Name] {
			if !containsPermission(role.Permissions, p) {
				t.Errorf("the %s lacks %s", role.Name, p)
			}
		}
	}
	// The tree and the seasons are set up by whoever owns the operation.
	for _, role := range domain.DefaultRoles() {
		if role.Name != "GPM" {
			continue
		}
		for _, p := range []authz.Permission{authz.TopologyManage, authz.SeasonManage, authz.UserProvisionChild} {
			if !containsPermission(role.Permissions, p) {
				t.Errorf("the GPM lacks %s", p)
			}
		}
	}
}

func containsPermission(perms []authz.Permission, p authz.Permission) bool {
	for _, held := range perms {
		if held == p {
			return true
		}
	}
	return false
}
