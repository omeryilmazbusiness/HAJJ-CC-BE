package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/apperr"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/tenantctx"
)

// org is a company staffed top-down through the use cases under test, the
// way a real one is: the administrator makes the GPM, the GPM the sector's
// general manager, and so on down to the amirs.
//
//	Mina ── Türkiye ── Camp A ── A-1, A-2
//	     │          └─ Camp B ── B-1
//	     └─ Indonesia
//	Arafat
type org struct {
	*world
	staff *app.Staff

	mina, arafat, turkey, indonesia scope.Path
	campA, campB                    scope.Path
	a1, a2, b1                      scope.Path

	admin, gpm, minaGM, supervisor, managerA, managerB, amirA1 account
}

func newOrg(t *testing.T) *org {
	t.Helper()
	w := newWorld(t)
	staff, err := app.NewStaff(app.StaffDeps{
		Tx: w.store, Users: w.store.Users(), Roles: w.store.Roles(), Sessions: w.store.Sessions(), Resets: w.store.Resets(), Links: w.store.Links(),
		Directory: w.store.Directory(), Hasher: w.hasher, Log: w.store.Audit(), Now: w.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	o := &org{world: w, staff: staff}
	o.mina, o.arafat = scope.Path{SectorID: uuid.New()}, scope.Path{SectorID: uuid.New()}
	o.turkey = scope.Path{SectorID: o.mina.SectorID, RegionID: uuid.New()}
	o.indonesia = scope.Path{SectorID: o.mina.SectorID, RegionID: uuid.New()}
	o.campA = scope.Path{SectorID: o.mina.SectorID, RegionID: o.turkey.RegionID, CampID: uuid.New()}
	o.campB = scope.Path{SectorID: o.mina.SectorID, RegionID: o.turkey.RegionID, CampID: uuid.New()}
	o.a1 = scope.Path{SectorID: o.mina.SectorID, RegionID: o.turkey.RegionID, CampID: o.campA.CampID, TentID: uuid.New()}
	o.a2 = scope.Path{SectorID: o.mina.SectorID, RegionID: o.turkey.RegionID, CampID: o.campA.CampID, TentID: uuid.New()}
	o.b1 = scope.Path{SectorID: o.mina.SectorID, RegionID: o.turkey.RegionID, CampID: o.campB.CampID, TentID: uuid.New()}
	w.store.Directory().Put(o.mina, o.arafat, o.turkey, o.indonesia, o.campA, o.campB, o.a1, o.a2, o.b1)

	o.admin, _ = w.activated(w.acme, w.admin(w.acme, adminEmail))
	o.gpm = o.hire(o.admin, "gpm@acme.example", "GPM", scope.Path{})
	o.minaGM = o.hire(o.gpm, "mina@acme.example", "Sector GM", o.mina)
	o.supervisor = o.hire(o.minaGM, "turkey@acme.example", "Region Supervisor", o.turkey)
	o.managerA = o.hire(o.supervisor, "camp-a@acme.example", "Camp Manager", o.campA)
	o.managerB = o.hire(o.supervisor, "camp-b@acme.example", "Camp Manager", o.campB)
	o.amirA1 = o.hire(o.managerA, "amir-a1@acme.example", "Amir", o.a1)
	return o
}

// ctx signs the account in and returns the context of its requests.
func (o *org) ctx(a account) context.Context {
	o.t.Helper()
	return o.as(o.acme, o.signIn(o.acme, a).AccessToken)
}

func (o *org) role(name string) uuid.UUID { return o.roleNamed(o.acme, name).ID() }

func (o *org) assignment(roleName string, path scope.Path) app.AssignmentInput {
	return app.AssignmentInput{RoleID: o.role(roleName), ScopeID: path.NodeID()}
}

// create is CreateUser by the given account.
func (o *org) create(by account, email string, assignments ...app.AssignmentInput) (app.NewUser, error) {
	o.t.Helper()
	return o.staff.Create.Execute(o.ctx(by), app.CreateUserCommand{
		FullName: "Staff Member", Email: email, Assignments: assignments,
	})
}

// hire creates a user holding one role and takes them through their first
// sign-in, so that they can act.
func (o *org) hire(by account, email, roleName string, path scope.Path) account {
	o.t.Helper()
	created, err := o.create(by, email, o.assignment(roleName, path))
	if err != nil {
		o.t.Fatalf("%s hires %s as %s: %v", by.identifier, email, roleName, err)
	}
	hired, _ := o.activated(o.acme, account{id: created.User.ID, identifier: email, password: created.TemporaryPassword})
	return hired
}

func (o *org) mark() int { return len(o.store.Audit().Actions(o.acme.ID)) }

// changes returns what was audited since mark, sign-ins aside: the tests
// sign in to act, and that is not what they are about.
func (o *org) changes(mark int) []string {
	var out []string
	for _, action := range o.store.Audit().Actions(o.acme.ID)[mark:] {
		if !strings.HasPrefix(action, "auth.") {
			out = append(out, action)
		}
	}
	return out
}

func (o *org) stored(a account) domain.UserSnapshot {
	o.t.Helper()
	snap, ok := o.store.User(a.id)
	if !ok {
		o.t.Fatalf("user %s is not stored", a.identifier)
	}
	return snap
}

func (o *org) userCount() int {
	n := 0
	_ = o.store.WithinTenantTx(context.Background(), o.acme.ID, func(ctx context.Context) error {
		users, _ := o.store.Users().List(ctx, app.UserFilter{Visible: scope.All(), Limit: 1 << 20})
		n = len(users)
		return nil
	})
	return n
}

func (o *org) grantsOf(a account) []app.RoleGrant {
	var grants []app.RoleGrant
	_ = o.store.WithinTenantTx(context.Background(), o.acme.ID, func(ctx context.Context) (err error) {
		grants, err = o.store.Users().ListGrants(ctx, a.id)
		return err
	})
	return grants
}

func fieldsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	e, ok := apperr.As(err)
	if !ok {
		t.Fatalf("not an application error: %v", err)
	}
	return e.Fields
}

func emails(page app.UserPage) []string {
	out := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		out = append(out, item.User.Email)
	}
	slices.Sort(out)
	return out
}

// --- creating users -------------------------------------------------------------

func TestACompanyStaffsItselfLevelByLevel(t *testing.T) {
	o := newOrg(t)

	// Everyone the chain created holds exactly the role they were given,
	// where they were given it.
	for _, c := range []struct {
		who   account
		role  string
		level int
		kind  scope.Kind
		path  scope.Path
	}{
		{o.gpm, "GPM", 10, scope.Company, scope.Path{}},
		{o.minaGM, "Sector GM", 20, scope.Sector, o.mina},
		{o.supervisor, "Region Supervisor", 30, scope.Region, o.turkey},
		{o.managerA, "Camp Manager", 40, scope.Camp, o.campA},
		{o.managerB, "Camp Manager", 40, scope.Camp, o.campB},
		{o.amirA1, "Amir", 50, scope.Tent, o.a1},
	} {
		grants := o.grantsOf(c.who)
		if len(grants) != 1 {
			t.Fatalf("%s holds %d roles, want one", c.who.identifier, len(grants))
		}
		g := grants[0]
		if g.RoleName != c.role || g.Level != c.level || g.ScopeType != c.kind || g.Path != c.path || g.ScopeID != c.path.NodeID() || g.FullAccess {
			t.Errorf("%s holds %+v", c.who.identifier, g)
		}
		principal, _ := authz.From(o.ctx(c.who))
		if principal.Level != c.level || principal.FullAccess {
			t.Errorf("%s signs in at level %d", c.who.identifier, principal.Level)
		}
		if c.path != (scope.Path{}) && (principal.Scope().Unrestricted() || !principal.Scope().Covers(c.path)) {
			t.Errorf("%s's scope does not follow the assignment", c.who.identifier)
		}
	}

	// What the creator gets back is what they hand over, once.
	created, err := o.create(o.managerA, "amir-a2@acme.example", o.assignment("Amir", o.a2))
	if err != nil {
		t.Fatal(err)
	}
	if len(created.TemporaryPassword) != 16 {
		t.Errorf("temporary password %q, want 16 characters", created.TemporaryPassword)
	}
	stored, _ := o.store.User(created.User.ID)
	if stored.Status != domain.UserInvited || !stored.MustChangePassword || stored.TenantID != o.acme.ID ||
		stored.PasswordHash == created.TemporaryPassword || stored.PasswordHash == "" {
		t.Errorf("unexpected stored user: %+v", stored)
	}
	if created.User.PasswordHash != stored.PasswordHash || !created.Manageable || len(created.Roles) != 1 || created.Roles[0].Path != o.a2 {
		t.Errorf("unexpected result: %+v", created.UserDetails)
	}
	o.wantActions(o.acme, "user.created", "role.assigned")
	records := o.store.Audit().Records(o.acme.ID)
	assigned := records[len(records)-1]
	if assigned.Actor.ID != o.managerA.id || assigned.EntityID != created.User.ID || assigned.Details["role_name"] != "Amir" ||
		assigned.Details["scope_id"] != o.a2.TentID {
		t.Errorf("unexpected audit entry: %+v", assigned)
	}
	for _, record := range records {
		if strings.Contains(fmt.Sprint(record.Before, record.After, record.Details), created.TemporaryPassword) {
			t.Errorf("the temporary password is in the audit log: %s", record.Action)
		}
	}

	// The new user signs in with it and must replace it.
	tokens := o.signIn(o.acme, account{identifier: "amir-a2@acme.example", password: created.TemporaryPassword})
	principal, _ := authz.From(o.as(o.acme, tokens.AccessToken))
	if !principal.PasswordChangeRequired || !principal.Scope().Covers(o.a2) || principal.Scope().Covers(o.a1) {
		t.Errorf("the new amir signs in as %+v", principal)
	}
}

func TestSeveralRolesAtOnce(t *testing.T) {
	o := newOrg(t)
	// An amir of two tents, who also inspects the camp.
	created, err := o.create(o.managerA, "busy@acme.example",
		o.assignment("Amir", o.a1), o.assignment("Amir", o.a2), o.assignment("QMS Inspector", o.campA))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(created.Roles) != 3 {
		t.Fatalf("got %d roles, want 3", len(created.Roles))
	}
	o.wantActions(o.acme, "user.created", "role.assigned", "role.assigned", "role.assigned")

	principal, _ := authz.From(o.ctx(account{identifier: "busy@acme.example", password: created.TemporaryPassword}))
	if principal.Level != 45 || !principal.Scope().Covers(o.campA) || principal.Scope().Covers(o.campB) {
		t.Errorf("unexpected principal: level %d", principal.Level)
	}
}

// The heart of the module: a new user's role must be junior to the
// creator's and their scope inside the creator's. Every refusal leaves
// nothing behind.
func TestCreateUserCannotReachUpOrSideways(t *testing.T) {
	o := newOrg(t)
	// A custom role, junior to a camp manager, that carries more than one holds.
	announcer, err := o.createRole.Execute(o.ctx(o.admin), app.RoleCommand{
		RoleAttributes: domain.RoleAttributes{Name: "Announcer", Level: 48, ScopeType: "camp"},
		Permissions:    []string{"announcement.publish", "checklist.submit"},
	})
	if err != nil {
		t.Fatal(err)
	}
	users, audited := o.userCount(), o.mark()

	cases := []struct {
		name  string
		by    account
		in    app.AssignmentInput
		want  error
		field string
	}{
		// Sideways: another camp's id, which a manager may well know. The
		// answer is the same as for an id that exists nowhere.
		{"an amir in another camp", o.managerA, o.assignment("Amir", o.b1), domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"an inspector of another camp", o.managerA, o.assignment("QMS Inspector", o.campB), domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"an amir of a tent that does not exist", o.managerA,
			app.AssignmentInput{RoleID: o.role("Amir"), ScopeID: uuid.New()}, domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"a supervisor of another region", o.minaGM, o.assignment("Region Supervisor", scope.Path{SectorID: o.arafat.SectorID, RegionID: uuid.New()}),
			domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"a GM of another sector", o.minaGM, o.assignment("Sector GM", o.arafat), domain.ErrAssignmentInvalid, "assignments[0].scope_id"},

		// Upwards in rank.
		{"a peer", o.managerA, o.assignment("Camp Manager", o.campA), domain.ErrRoleNotJunior, ""},
		{"a superior, on the region above", o.managerA, o.assignment("Region Supervisor", o.turkey), scope.ErrOutOfScope, ""},
		{"a GM of one's own sector", o.minaGM, o.assignment("Sector GM", o.mina), domain.ErrRoleNotJunior, ""},
		{"a GPM, by a GPM", o.gpm, o.assignment("GPM", scope.Path{}), domain.ErrRoleNotJunior, ""},
		{"an administrator, by a GPM", o.gpm, o.assignment("Company Admin", scope.Path{}), domain.ErrRoleNotJunior, ""},
		{"an administrator, by a camp manager", o.managerA, o.assignment("Company Admin", scope.Path{}), scope.ErrOutOfScope, ""},
		{"a company-wide role, by a sector GM", o.minaGM, o.assignment("GPM", scope.Path{}), scope.ErrOutOfScope, ""},

		// A junior role that carries a permission the creator does not hold.
		{"a role with more than the creator holds", o.managerA,
			app.AssignmentInput{RoleID: announcer.ID(), ScopeID: o.campA.CampID}, domain.ErrPermissionNotHeld, "assignments[0].role_id"},

		// Someone who cannot provision users at all.
		{"anyone, by an amir", o.amirA1, o.assignment("Amir", o.a1), scope.ErrOutOfScope, ""},

		// Requests that make no sense.
		{"a role that does not exist", o.admin, app.AssignmentInput{RoleID: uuid.New()}, domain.ErrAssignmentInvalid, "assignments[0].role_id"},
		{"a camp role on a tent", o.admin, app.AssignmentInput{RoleID: o.role("Camp Manager"), ScopeID: o.a1.TentID}, domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"a tent role on a camp", o.admin, app.AssignmentInput{RoleID: o.role("Amir"), ScopeID: o.campA.CampID}, domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"a camp role without a camp", o.admin, app.AssignmentInput{RoleID: o.role("Camp Manager")}, domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		{"a company role on a camp", o.admin, app.AssignmentInput{RoleID: o.role("GPM"), ScopeID: o.campA.CampID}, domain.ErrAssignmentInvalid, "assignments[0].scope_id"},
		// Contractors are not part of the tree yet.
		{"a contractor role", o.admin, app.AssignmentInput{RoleID: o.role("Contractor Admin"), ScopeID: uuid.New()}, domain.ErrAssignmentInvalid, "assignments[0].role_id"},
	}
	for i, c := range cases {
		_, err := o.create(c.by, fmt.Sprintf("refused-%d@acme.example", i), c.in)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
			continue
		}
		if c.field != "" && fieldsOf(t, err)[c.field] == "" {
			t.Errorf("%s: fields = %v, want %s", c.name, fieldsOf(t, err), c.field)
		}
	}

	// One bad assignment among good ones refuses the whole user.
	_, err = o.create(o.managerA, "half@acme.example", o.assignment("Amir", o.a1), o.assignment("Amir", o.b1))
	wantErr(t, err, domain.ErrAssignmentInvalid)
	if fieldsOf(t, err)["assignments[1].scope_id"] == "" {
		t.Errorf("the bad assignment must be named by its position: %v", fieldsOf(t, err))
	}

	if got := o.userCount(); got != users {
		t.Errorf("refused requests created %d users", got-users)
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("refused requests were audited: %v", got)
	}
}

// Whether an id from elsewhere is real must not show: both answers are the
// same, to the last character.
func TestCreateUserDoesNotRevealForeignNodes(t *testing.T) {
	o := newOrg(t)
	_, real := o.create(o.managerA, "x@acme.example", o.assignment("Amir", o.b1))
	_, made := o.create(o.managerA, "x@acme.example", app.AssignmentInput{RoleID: o.role("Amir"), ScopeID: uuid.New()})
	if real == nil || made == nil || real.Error() != made.Error() || fmt.Sprint(fieldsOf(t, real)) != fmt.Sprint(fieldsOf(t, made)) {
		t.Errorf("a tent of another camp: %v %v\na tent that does not exist: %v %v", real, fieldsOf(t, real), made, fieldsOf(t, made))
	}
}

func TestCreateUserValidation(t *testing.T) {
	o := newOrg(t)
	users := o.userCount()
	ctx := o.ctx(o.admin)
	amir := o.assignment("Amir", o.a1)

	_, err := o.staff.Create.Execute(ctx, app.CreateUserCommand{FullName: "No Role", Email: "norole@acme.example"})
	wantErr(t, err, domain.ErrUserInvalid)
	if fieldsOf(t, err)["assignments"] == "" {
		t.Errorf("fields = %v", fieldsOf(t, err))
	}
	tooMany := make([]app.AssignmentInput, 51)
	for i := range tooMany {
		tooMany[i] = amir
	}
	_, err = o.staff.Create.Execute(ctx, app.CreateUserCommand{FullName: "Many", Email: "many@acme.example", Assignments: tooMany})
	wantErr(t, err, domain.ErrUserInvalid)

	_, err = o.staff.Create.Execute(ctx, app.CreateUserCommand{FullName: "X", Email: "nope", Assignments: []app.AssignmentInput{amir}})
	wantErr(t, err, domain.ErrUserInvalid)
	_, err = o.staff.Create.Execute(ctx, app.CreateUserCommand{FullName: "No Identifier", Assignments: []app.AssignmentInput{amir}})
	wantErr(t, err, domain.ErrUserInvalid)

	_, err = o.create(o.admin, "twice@acme.example", amir, amir)
	wantErr(t, err, domain.ErrUserInvalid)
	if fieldsOf(t, err)["assignments[1]"] == "" {
		t.Errorf("fields = %v", fieldsOf(t, err))
	}

	// Identifiers are unique within the company, however they are written.
	_, err = o.create(o.admin, "CAMP-A@acme.example", amir)
	wantErr(t, err, domain.ErrIdentifierTaken)
	if got := o.userCount(); got != users {
		t.Errorf("refused requests created %d users", got-users)
	}

	// A phone number alone identifies a user: field staff have no mailbox.
	byPhone, err := o.staff.Create.Execute(ctx, app.CreateUserCommand{
		FullName: "Field Amir", Phone: "+966 50 123 4567", Assignments: []app.AssignmentInput{amir},
	})
	if err != nil || byPhone.User.Phone != "+966501234567" || byPhone.User.Email != "" {
		t.Fatalf("a user with a phone number only: %+v, %v", byPhone.User, err)
	}
	o.signIn(o.acme, account{identifier: "+966501234567", password: byPhone.TemporaryPassword})

	// Another company may use the same address.
	other, _ := o.activated(o.globex, o.world.admin(o.globex, "root@globex.example"))
	ctx = o.as(o.globex, o.signIn(o.globex, other).AccessToken)
	if _, err := o.staff.Create.Execute(ctx, app.CreateUserCommand{
		FullName: "Their GPM", Email: "gpm@acme.example", Assignments: []app.AssignmentInput{{RoleID: o.roleNamed(o.globex, "GPM").ID()}},
	}); err != nil {
		t.Errorf("the same address in another company: %v", err)
	}
}

// A node deleted between the check and the insert is the one race the
// transaction cannot see coming: the foreign key catches it, and no user
// is left behind.
func TestCreateUserWhenTheNodeVanishes(t *testing.T) {
	o := newOrg(t)
	users := o.userCount()
	ctx := o.ctx(o.managerA)
	gone := scope.Path{SectorID: o.mina.SectorID, RegionID: o.turkey.RegionID, CampID: o.campA.CampID, TentID: uuid.New()}

	// The directory still knows the tent; the assignment table's foreign
	// key no longer finds it.
	directory := &staleDirectory{known: gone}
	staff, err := app.NewStaff(app.StaffDeps{
		Tx: o.store, Users: o.store.Users(), Roles: o.store.Roles(), Sessions: o.store.Sessions(), Resets: o.store.Resets(), Links: o.store.Links(),
		Directory: directory, Hasher: o.hasher, Log: o.store.Audit(), Now: o.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = staff.Create.Execute(ctx, app.CreateUserCommand{
		FullName: "Late Amir", Email: "late@acme.example", Assignments: []app.AssignmentInput{{RoleID: o.role("Amir"), ScopeID: gone.TentID}},
	})
	wantErr(t, err, domain.ErrAssignmentInvalid)
	if got := o.userCount(); got != users {
		t.Errorf("a user was left behind without the role they were created for")
	}
}

type staleDirectory struct{ known scope.Path }

func (d *staleDirectory) Locate(context.Context, scope.Kind, uuid.UUID) (scope.Path, error) {
	return d.known, nil
}

func TestNewStaffNeedsItsPorts(t *testing.T) {
	if _, err := app.NewStaff(app.StaffDeps{}); err == nil {
		t.Error("user management was wired without its ports")
	}
}

// --- reading users ------------------------------------------------------------

func TestUsersAreVisibleToWhoeverStaffsTheirPlace(t *testing.T) {
	o := newOrg(t)
	amirB1 := o.hire(o.managerB, "amir-b1@acme.example", "Amir", o.b1)
	everyone := []string{adminEmail, "gpm@acme.example", "mina@acme.example", "turkey@acme.example",
		"camp-a@acme.example", "camp-b@acme.example", "amir-a1@acme.example", "amir-b1@acme.example"}
	slices.Sort(everyone)

	views := []struct {
		who  account
		want []string
	}{
		{o.admin, everyone},
		{o.gpm, everyone},
		// Company-wide roles are not held in Mina: its GM does not see them.
		{o.minaGM, []string{"mina@acme.example", "turkey@acme.example", "camp-a@acme.example", "camp-b@acme.example", "amir-a1@acme.example", "amir-b1@acme.example"}},
		{o.supervisor, []string{"turkey@acme.example", "camp-a@acme.example", "camp-b@acme.example", "amir-a1@acme.example", "amir-b1@acme.example"}},
		// Camp A: its manager, who is in it, and its amir. Not camp B's.
		{o.managerA, []string{"camp-a@acme.example", "amir-a1@acme.example"}},
		{o.managerB, []string{"camp-b@acme.example", "amir-b1@acme.example"}},
		// An amir provisions nobody and sees nobody.
		{o.amirA1, nil},
	}
	for _, v := range views {
		page, err := o.staff.Queries.List(o.ctx(v.who), app.ListUsersQuery{})
		if err != nil {
			t.Fatalf("%s lists users: %v", v.who.identifier, err)
		}
		want := slices.Clone(v.want)
		slices.Sort(want)
		if got := emails(page); !slices.Equal(got, want) {
			t.Errorf("%s sees %v\nwant %v", v.who.identifier, got, want)
		}
	}

	// One user: the same rule, and "not found" for everyone else.
	ctx := o.ctx(o.managerA)
	for _, hidden := range []account{amirB1, o.managerB, o.supervisor, o.gpm, o.admin} {
		if _, err := o.staff.Queries.Get(ctx, hidden.id); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("the manager of camp A read %s: %v", hidden.identifier, err)
		}
	}
	if _, err := o.staff.Queries.Get(ctx, uuid.New()); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("an unknown user: %v", err)
	}
	amir, err := o.staff.Queries.Get(ctx, o.amirA1.id)
	if err != nil || !amir.Manageable || len(amir.Roles) != 1 || amir.Roles[0].RoleName != "Amir" {
		t.Errorf("the manager of camp A reads their amir: %+v, %v", amir, err)
	}
	// Oneself: visible, never manageable.
	self, err := o.staff.Queries.Get(ctx, o.managerA.id)
	if err != nil || self.Manageable {
		t.Errorf("the manager reads themselves: %+v, %v", self, err)
	}
	if _, err := o.staff.Queries.Get(o.ctx(o.amirA1), o.amirA1.id); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("an amir read a user through user management: %v", err)
	}
}

// What a user holds outside the caller's part of the organization is not
// the caller's to know, and such a user's account is not theirs to change.
func TestRolesElsewhereStayHidden(t *testing.T) {
	o := newOrg(t)
	// The amir of A-1 is also given tent B-1 by camp B's side of the house.
	if _, err := o.staff.Assign.Execute(o.ctx(o.supervisor), o.amirA1.id, o.assignment("Amir", o.b1)); err != nil {
		t.Fatal(err)
	}

	seen, err := o.staff.Queries.Get(o.ctx(o.managerA), o.amirA1.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen.Roles) != 1 || seen.Roles[0].Path != o.a1 {
		t.Errorf("the manager of camp A sees %+v, want only the role in camp A", seen.Roles)
	}
	if seen.Manageable {
		t.Error("someone who also works elsewhere must not be manageable from one camp")
	}
	all, err := o.staff.Queries.Get(o.ctx(o.supervisor), o.amirA1.id)
	if err != nil || len(all.Roles) != 2 || !all.Manageable {
		t.Errorf("the supervisor sees %+v, %v", all, err)
	}
	// Both camp managers list the user, each with their own half.
	page, _ := o.staff.Queries.List(o.ctx(o.managerB), app.ListUsersQuery{})
	for _, item := range page.Items {
		if item.User.ID == o.amirA1.id && (len(item.Roles) != 1 || item.Roles[0].Path != o.b1 || item.Manageable) {
			t.Errorf("the manager of camp B sees %+v", item)
		}
	}
}

func TestListUsersFilters(t *testing.T) {
	o := newOrg(t)
	ctx := o.ctx(o.admin)
	list := func(q app.ListUsersQuery) []string {
		t.Helper()
		page, err := o.staff.Queries.List(ctx, q)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return emails(page)
	}
	want := func(what string, got []string, want ...string) {
		t.Helper()
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}

	want("camp managers", list(app.ListUsersQuery{RoleID: o.role("Camp Manager")}), "camp-a@acme.example", "camp-b@acme.example")
	// Holding a role on the node or anywhere below it.
	want("people of camp A", list(app.ListUsersQuery{ScopeID: o.campA.CampID}), "camp-a@acme.example", "amir-a1@acme.example")
	want("people of Türkiye", list(app.ListUsersQuery{ScopeID: o.turkey.RegionID}),
		"turkey@acme.example", "camp-a@acme.example", "camp-b@acme.example", "amir-a1@acme.example")
	want("amirs of camp B", list(app.ListUsersQuery{ScopeID: o.campB.CampID, RoleID: o.role("Amir")}))
	want("search by address", list(app.ListUsersQuery{Search: "CAMP-"}), "camp-a@acme.example", "camp-b@acme.example")
	want("search by name", list(app.ListUsersQuery{Search: "aisha"}), adminEmail)

	// Everyone in the chain has signed in and chosen a password.
	created, err := o.create(o.managerA, "new@acme.example", o.assignment("Amir", o.a2))
	if err != nil {
		t.Fatal(err)
	}
	want("invited", list(app.ListUsersQuery{Status: domain.UserInvited}), "new@acme.example")
	if _, err := o.staff.SetStatus.Disable(ctx, created.User.ID); err != nil {
		t.Fatal(err)
	}
	want("disabled", list(app.ListUsersQuery{Status: domain.UserDisabled}), "new@acme.example")

	// A filter narrows the caller's view; it is no way around it.
	theirs, err := o.staff.Queries.List(o.ctx(o.managerA), app.ListUsersQuery{ScopeID: o.campB.CampID})
	if err != nil || len(theirs.Items) != 0 {
		t.Errorf("the manager of camp A listed %v of camp B, %v", emails(theirs), err)
	}
	theirs, _ = o.staff.Queries.List(o.ctx(o.managerA), app.ListUsersQuery{RoleID: o.role("Region Supervisor")})
	if len(theirs.Items) != 0 {
		t.Errorf("the manager of camp A listed supervisors: %v", emails(theirs))
	}

	// Paging.
	var paged []string
	query := app.ListUsersQuery{Limit: 3}
	for {
		page, err := o.staff.Queries.List(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, emails(page)...)
		if page.Next == uuid.Nil {
			break
		}
		if len(page.Items) != 3 {
			t.Fatalf("a page with a next cursor has %d items", len(page.Items))
		}
		query.After = page.Next
	}
	slices.Sort(paged)
	if all := list(app.ListUsersQuery{}); !slices.Equal(paged, all) || len(all) != 8 {
		t.Errorf("paged %v\n  all %v", paged, all)
	}
}

// --- assignments --------------------------------------------------------------

func TestAssignmentChangesTakeEffectAtOnce(t *testing.T) {
	o := newOrg(t)
	amirTokens := o.signIn(o.acme, o.amirA1)
	version := o.stored(o.amirA1).ScopeVersion

	grant, err := o.staff.Assign.Execute(o.ctx(o.managerA), o.amirA1.id, o.assignment("Amir", o.a2))
	if err != nil {
		t.Fatalf("assign: %v", err)
	}
	if grant.AssignmentID == uuid.Nil || grant.Path != o.a2 || grant.RoleName != "Amir" {
		t.Errorf("unexpected grant: %+v", grant)
	}
	o.wantActions(o.acme, "role.assigned")
	if got := o.stored(o.amirA1).ScopeVersion; got != version+1 {
		t.Errorf("scope version = %d, want %d", got, version+1)
	}

	// The token issued before the change says what the amir could reach
	// then. It is refused; a refreshed one carries the new scope.
	if _, err := o.authenticate.Execute(in(o.acme), amirTokens.AccessToken); !errors.Is(err, domain.ErrTokenStale) {
		t.Fatalf("an old token after an assignment: %v, want ErrTokenStale", err)
	}
	refreshed, err := o.refresh.Execute(in(o.acme), amirTokens.RefreshToken)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	principal, _ := authz.From(o.as(o.acme, refreshed.AccessToken))
	if !principal.Scope().Covers(o.a1) || !principal.Scope().Covers(o.a2) || principal.Scope().Covers(o.b1) {
		t.Error("the refreshed token does not carry the new scope")
	}

	// Taking it away again.
	if err := o.staff.Unassign.Execute(o.ctx(o.managerA), o.amirA1.id, grant.AssignmentID); err != nil {
		t.Fatalf("unassign: %v", err)
	}
	o.wantActions(o.acme, "role.unassigned")
	if _, err := o.authenticate.Execute(in(o.acme), refreshed.AccessToken); !errors.Is(err, domain.ErrTokenStale) {
		t.Fatalf("an old token after an unassignment: %v, want ErrTokenStale", err)
	}
	principal, _ = authz.From(o.ctx(o.amirA1))
	if !principal.Scope().Covers(o.a1) || principal.Scope().Covers(o.a2) {
		t.Error("the tent taken away is still in scope")
	}
	// Nobody else is disturbed.
	if got := o.stored(o.managerB).ScopeVersion; got != 1 {
		t.Errorf("another user's scope version moved to %d", got)
	}
}

func TestAssignRoleRules(t *testing.T) {
	o := newOrg(t)
	audited := o.mark()
	asManagerA := o.ctx(o.managerA)

	cases := []struct {
		name string
		ctx  context.Context
		user account
		in   app.AssignmentInput
		want error
	}{
		{"the same role in the same place", asManagerA, o.amirA1, o.assignment("Amir", o.a1), domain.ErrAssignmentExists},
		{"a tent of another camp", asManagerA, o.amirA1, o.assignment("Amir", o.b1), domain.ErrAssignmentInvalid},
		{"a peer's role", asManagerA, o.amirA1, o.assignment("Camp Manager", o.campA), domain.ErrRoleNotJunior},
		{"a role on the region above", asManagerA, o.amirA1, o.assignment("Region Supervisor", o.turkey), scope.ErrOutOfScope},
		// Camp B's manager is not someone camp A's manager can know.
		{"a user of another camp", asManagerA, o.managerB, o.assignment("Amir", o.a1), domain.ErrUserNotFound},
		{"a user that does not exist", asManagerA, account{id: uuid.New()}, o.assignment("Amir", o.a1), domain.ErrUserNotFound},
		// Nobody gives themselves anything, not even what they could give others.
		{"oneself", asManagerA, o.managerA, o.assignment("Amir", o.a1), domain.ErrCannotManageSelf},
		{"oneself, as an administrator", o.ctx(o.admin), o.admin, o.assignment("GPM", scope.Path{}), domain.ErrCannotManageSelf},
		{"by an amir", o.ctx(o.amirA1), o.managerA, o.assignment("Amir", o.a1), domain.ErrUserNotFound},
	}
	for _, c := range cases {
		if _, err := o.staff.Assign.Execute(c.ctx, c.user.id, c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("refused assignments were audited: %v", got)
	}
	if got := o.stored(o.amirA1).ScopeVersion; got != 1 {
		t.Errorf("a refused assignment made tokens stale: scope version %d", got)
	}
	if got := len(o.grantsOf(o.amirA1)); got != 1 {
		t.Errorf("the amir holds %d roles after refused assignments", got)
	}

	// A peer may be given something junior in the caller's own place.
	if _, err := o.staff.Assign.Execute(o.ctx(o.supervisor), o.managerA.id, o.assignment("QMS Inspector", o.campB)); err != nil {
		t.Errorf("a supervisor lends a camp manager to another camp as inspector: %v", err)
	}
}

func TestUnassignRoleRules(t *testing.T) {
	o := newOrg(t)
	amirGrant := o.grantsOf(o.amirA1)[0]
	managerAGrant, managerBGrant := o.grantsOf(o.managerA)[0], o.grantsOf(o.managerB)[0]
	supervisorGrant := o.grantsOf(o.supervisor)[0]
	// The amir of A-1 also holds B-1, given by the supervisor.
	elsewhere, err := o.staff.Assign.Execute(o.ctx(o.supervisor), o.amirA1.id, o.assignment("Amir", o.b1))
	if err != nil {
		t.Fatal(err)
	}
	audited := o.mark()
	asManagerA := o.ctx(o.managerA)

	cases := []struct {
		name       string
		ctx        context.Context
		user       account
		assignment uuid.UUID
		want       error
	}{
		// The role the amir holds in camp B is invisible from camp A, so
		// for camp A's manager it is not there to take.
		{"a role held elsewhere", asManagerA, o.amirA1, elsewhere.AssignmentID, domain.ErrAssignmentNotFound},
		{"a role of a user of another camp", asManagerA, o.managerB, managerBGrant.AssignmentID, domain.ErrUserNotFound},
		{"an assignment that does not exist", asManagerA, o.amirA1, uuid.New(), domain.ErrAssignmentNotFound},
		// Another user's assignment id under this user's path.
		{"an assignment of someone else", o.ctx(o.supervisor), o.amirA1, managerBGrant.AssignmentID, domain.ErrAssignmentNotFound},
		{"one's own role", asManagerA, o.managerA, managerAGrant.AssignmentID, domain.ErrCannotManageSelf},
		{"a peer's role", o.ctx(o.managerB), o.managerB, managerBGrant.AssignmentID, domain.ErrCannotManageSelf},
		{"a superior's role", asManagerA, o.supervisor, supervisorGrant.AssignmentID, domain.ErrUserNotFound},
		{"by an amir", o.ctx(o.amirA1), o.managerA, managerAGrant.AssignmentID, domain.ErrUserNotFound},
	}
	for _, c := range cases {
		if err := o.staff.Unassign.Execute(c.ctx, c.user.id, c.assignment); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
	// A peer in the same place is visible but outranks nobody... and is
	// outranked by nobody of their own level.
	peer := o.hire(o.supervisor, "camp-a2@acme.example", "Camp Manager", o.campA)
	audited = o.mark()
	if err := o.staff.Unassign.Execute(o.ctx(o.managerA), peer.id, o.grantsOf(peer)[0].AssignmentID); !errors.Is(err, domain.ErrUserNotManageable) {
		t.Errorf("taking a peer's role: %v", err)
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("refused unassignments were audited: %v", got)
	}
	if got := len(o.grantsOf(o.amirA1)); got != 2 {
		t.Errorf("the amir holds %d roles after refused unassignments", got)
	}

	// The manager takes what is theirs to take.
	if err := o.staff.Unassign.Execute(asManagerA, o.amirA1.id, amirGrant.AssignmentID); err != nil {
		t.Fatalf("unassign: %v", err)
	}
	// With no role left in camp A the user is gone from its manager's view.
	if _, err := o.staff.Queries.Get(asManagerA, o.amirA1.id); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("a user without a role in the camp is still visible to its manager: %v", err)
	}
	if got := o.grantsOf(o.amirA1); len(got) != 1 || got[0].Path != o.b1 {
		t.Errorf("the wrong role was taken: %+v", got)
	}
}

// --- changing the account -------------------------------------------------------

func TestUpdateUser(t *testing.T) {
	o := newOrg(t)
	asManagerA := o.ctx(o.managerA)
	profile := domain.Profile{FullName: "Omar Al-Amir", Email: "omar@acme.example", Phone: "+966 50 765 4321"}

	updated, err := o.staff.Update.Execute(asManagerA, o.amirA1.id, profile)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.User.FullName != "Omar Al-Amir" || updated.User.Email != "omar@acme.example" || updated.User.Phone != "+966507654321" {
		t.Errorf("unexpected user: %+v", updated.User)
	}
	o.wantActions(o.acme, "user.updated")
	records := o.store.Audit().Records(o.acme.ID)
	if last := records[len(records)-1]; last.Before == nil || last.After == nil || last.Actor.ID != o.managerA.id {
		t.Errorf("unexpected audit entry: %+v", last)
	}
	// The password and the sessions are untouched: the user signs in under
	// the new address with the old password.
	o.signIn(o.acme, account{identifier: "omar@acme.example", password: o.amirA1.password})
	o.signIn(o.acme, account{identifier: "+966507654321", password: o.amirA1.password})
	if _, err := o.login.Execute(in(o.acme), app.LoginCommand{Identifier: o.amirA1.identifier, Password: o.amirA1.password}); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Errorf("the old address still signs in: %v", err)
	}

	audited := o.mark()
	_, err = o.staff.Update.Execute(asManagerA, o.amirA1.id, domain.Profile{FullName: "", Email: "nope"})
	wantErr(t, err, domain.ErrUserInvalid)
	_, err = o.staff.Update.Execute(asManagerA, o.amirA1.id, domain.Profile{FullName: "Omar", Email: "camp-a@acme.example"})
	wantErr(t, err, domain.ErrIdentifierTaken)

	for name, c := range map[string]struct {
		ctx  context.Context
		user account
		want error
	}{
		"oneself":                      {asManagerA, o.managerA, domain.ErrCannotManageSelf},
		"a user of another camp":       {asManagerA, o.managerB, domain.ErrUserNotFound},
		"a superior":                   {asManagerA, o.supervisor, domain.ErrUserNotFound},
		"an administrator, by the GPM": {o.ctx(o.gpm), o.admin, domain.ErrUserNotManageable},
		"a peer, by a GPM":             {o.ctx(o.gpm), o.gpm, domain.ErrCannotManageSelf},
		"by an amir":                   {o.ctx(account{identifier: "omar@acme.example", password: o.amirA1.password}), o.managerA, domain.ErrUserNotFound},
		"an unknown user":              {asManagerA, account{id: uuid.New()}, domain.ErrUserNotFound},
	} {
		if _, err := o.staff.Update.Execute(c.ctx, c.user.id, profile); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("refused updates were audited: %v", got)
	}
	if got := o.stored(o.managerB); got.Email != "camp-b@acme.example" {
		t.Errorf("a refused update went through: %+v", got)
	}
}

// Changing the account reaches everything the user does. Someone who also
// works where the caller has no say is not the caller's to change.
func TestAccountChangesNeedAuthorityEverywhere(t *testing.T) {
	o := newOrg(t)
	if _, err := o.staff.Assign.Execute(o.ctx(o.supervisor), o.amirA1.id, o.assignment("Amir", o.b1)); err != nil {
		t.Fatal(err)
	}
	asManagerA := o.ctx(o.managerA)

	_, err := o.staff.Update.Execute(asManagerA, o.amirA1.id, domain.Profile{FullName: "Mine Now", Email: "mine@acme.example"})
	wantErr(t, err, domain.ErrUserNotManageable)
	_, err = o.staff.SetStatus.Disable(asManagerA, o.amirA1.id)
	wantErr(t, err, domain.ErrUserNotManageable)
	_, err = o.staff.ResetPassword.Execute(asManagerA, o.amirA1.id)
	wantErr(t, err, domain.ErrUserNotManageable)

	// The supervisor is over both camps.
	if _, err := o.staff.SetStatus.Disable(o.ctx(o.supervisor), o.amirA1.id); err != nil {
		t.Errorf("the supervisor could not disable the amir: %v", err)
	}
}

func TestDisableAndEnableUser(t *testing.T) {
	o := newOrg(t)
	asManagerA := o.ctx(o.managerA)
	tokens := o.signIn(o.acme, o.amirA1)
	o.signIn(o.acme, o.amirA1) // a second device

	disabled, err := o.staff.SetStatus.Disable(asManagerA, o.amirA1.id)
	if err != nil || disabled.User.Status != domain.UserDisabled {
		t.Fatalf("disable: %+v, %v", disabled.User, err)
	}
	o.wantActions(o.acme, "user.disabled")

	// Out at once, on every device, and not back in.
	if _, err := o.authenticate.Execute(in(o.acme), tokens.AccessToken); !errors.Is(err, domain.ErrInvalidAccessToken) {
		t.Errorf("a disabled user's access token: %v", err)
	}
	if _, err := o.refresh.Execute(in(o.acme), tokens.RefreshToken); !errors.Is(err, domain.ErrInvalidRefreshToken) {
		t.Errorf("a disabled user's refresh token: %v", err)
	}
	for _, session := range o.store.SessionsOf(o.amirA1.id) {
		if session.RevokedAt.IsZero() || session.RevokeReason != domain.RevokedUserDisabled {
			t.Errorf("a session survived: %+v", session)
		}
	}
	if _, err := o.login.Execute(in(o.acme), app.LoginCommand{Identifier: o.amirA1.identifier, Password: o.amirA1.password}); err == nil {
		t.Error("a disabled user signed in")
	}

	// Doing it again changes nothing and records nothing.
	audited := o.mark()
	if again, err := o.staff.SetStatus.Disable(asManagerA, o.amirA1.id); err != nil || again.User.Status != domain.UserDisabled {
		t.Errorf("disabling twice: %v", err)
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("a no-op was audited: %v", got)
	}

	enabled, err := o.staff.SetStatus.Enable(asManagerA, o.amirA1.id)
	if err != nil || enabled.User.Status != domain.UserActive {
		t.Fatalf("enable: %+v, %v", enabled.User, err)
	}
	o.wantActions(o.acme, "user.enabled")
	// Back with the same password; the old sessions stay dead.
	o.signIn(o.acme, o.amirA1)
	if _, err := o.refresh.Execute(in(o.acme), tokens.RefreshToken); err == nil {
		t.Error("a session from before the account was disabled came back to life")
	}
	audited = o.mark()
	if _, err := o.staff.SetStatus.Enable(asManagerA, o.amirA1.id); err != nil {
		t.Errorf("enabling twice: %v", err)
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("a no-op was audited: %v", got)
	}

	for name, c := range map[string]struct {
		ctx  context.Context
		user account
		want error
	}{
		"oneself":                {asManagerA, o.managerA, domain.ErrCannotManageSelf},
		"a user of another camp": {asManagerA, o.managerB, domain.ErrUserNotFound},
		"a superior":             {asManagerA, o.supervisor, domain.ErrUserNotFound},
		"an administrator":       {o.ctx(o.gpm), o.admin, domain.ErrUserNotManageable},
		"by an amir":             {o.ctx(o.amirA1), o.managerA, domain.ErrUserNotFound},
	} {
		if _, err := o.staff.SetStatus.Disable(c.ctx, c.user.id); !errors.Is(err, c.want) {
			t.Errorf("disable %s: got %v, want %v", name, err, c.want)
		}
		if _, err := o.staff.SetStatus.Enable(c.ctx, c.user.id); !errors.Is(err, c.want) {
			t.Errorf("enable %s: got %v, want %v", name, err, c.want)
		}
	}
	if got := o.stored(o.managerB).Status; got != domain.UserActive {
		t.Errorf("a refused disable went through: %s", got)
	}
}

func TestAdminResetsAPassword(t *testing.T) {
	o := newOrg(t)
	asManagerA := o.ctx(o.managerA)
	tokens := o.signIn(o.acme, o.amirA1)
	// The amir asked for a reset link earlier and never used it.
	if err := o.requestReset.Execute(in(o.acme), app.RequestResetCommand{Identifier: o.amirA1.identifier}); err != nil {
		t.Fatal(err)
	}
	notices := o.sender.Notices()
	if len(notices) != 1 {
		t.Fatalf("got %d reset notices", len(notices))
	}

	temporary, err := o.staff.ResetPassword.Execute(asManagerA, o.amirA1.id)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if len(temporary) != 16 || temporary == o.amirA1.password {
		t.Errorf("temporary password %q", temporary)
	}
	o.wantActions(o.acme, "user.password_reset")
	for _, record := range o.store.Audit().Records(o.acme.ID) {
		if strings.Contains(fmt.Sprint(record.Before, record.After, record.Details), temporary) {
			t.Errorf("the temporary password is in the audit log: %s", record.Action)
		}
	}
	stored := o.stored(o.amirA1)
	if !stored.MustChangePassword || stored.PasswordHash == temporary || stored.Status != domain.UserActive {
		t.Errorf("unexpected stored user: %+v", stored)
	}

	// The old password and every session are gone; so is the old link.
	if _, err := o.login.Execute(in(o.acme), app.LoginCommand{Identifier: o.amirA1.identifier, Password: o.amirA1.password}); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Errorf("the old password: %v", err)
	}
	if _, err := o.authenticate.Execute(in(o.acme), tokens.AccessToken); !errors.Is(err, domain.ErrInvalidAccessToken) {
		t.Errorf("an access token from before the reset: %v", err)
	}
	for _, session := range o.store.SessionsOf(o.amirA1.id) {
		if session.RevokedAt.IsZero() {
			t.Errorf("a session survived the reset: %+v", session)
		}
	}
	err = o.resetPassword.Execute(in(o.acme), app.ResetPasswordCommand{Token: notices[0].Token, NewPassword: "a brand new password"})
	wantErr(t, err, domain.ErrInvalidResetToken)

	// The new one works and has to be replaced.
	principal, _ := authz.From(o.as(o.acme, o.signIn(o.acme, account{identifier: o.amirA1.identifier, password: temporary}).AccessToken))
	if !principal.PasswordChangeRequired {
		t.Error("a temporary password must be replaced at the next sign-in")
	}

	audited := o.mark()
	for name, c := range map[string]struct {
		ctx  context.Context
		user account
		want error
	}{
		"oneself":                {asManagerA, o.managerA, domain.ErrCannotManageSelf},
		"a user of another camp": {asManagerA, o.managerB, domain.ErrUserNotFound},
		"a superior":             {asManagerA, o.supervisor, domain.ErrUserNotFound},
		"an administrator":       {o.ctx(o.gpm), o.admin, domain.ErrUserNotManageable},
		"an unknown user":        {asManagerA, account{id: uuid.New()}, domain.ErrUserNotFound},
		"by an amir":             {o.ctx(account{identifier: o.amirA1.identifier, password: temporary}), o.managerA, domain.ErrUserNotFound},
	} {
		if _, err := o.staff.ResetPassword.Execute(c.ctx, c.user.id); !errors.Is(err, c.want) {
			t.Errorf("reset %s: got %v, want %v", name, err, c.want)
		}
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("refused resets were audited: %v", got)
	}
	// The refused resets changed no password.
	o.signIn(o.acme, o.managerB)
	o.signIn(o.acme, o.admin)
}

// A locked account is unlocked by a reset: that is what the user asked
// their manager for.
func TestAdminResetLiftsALock(t *testing.T) {
	o := newOrg(t)
	for range policy.Lockout.MaxFailedLogins {
		_, _ = o.login.Execute(in(o.acme), app.LoginCommand{Identifier: o.amirA1.identifier, Password: "wrong"})
	}
	if _, err := o.login.Execute(in(o.acme), app.LoginCommand{Identifier: o.amirA1.identifier, Password: o.amirA1.password}); err == nil {
		t.Fatal("the account did not lock")
	}
	temporary, err := o.staff.ResetPassword.Execute(o.ctx(o.managerA), o.amirA1.id)
	if err != nil {
		t.Fatal(err)
	}
	o.signIn(o.acme, account{identifier: o.amirA1.identifier, password: temporary})
}

// --- the last administrator -----------------------------------------------------

func TestTheLastAdministratorStays(t *testing.T) {
	o := newOrg(t)
	asAdmin := o.ctx(o.admin)

	// A second administrator, made by the first.
	second := o.hire(o.admin, "second@acme.example", "Company Admin", scope.Path{})
	asSecond := o.ctx(second)
	adminGrant, secondGrant := o.grantsOf(o.admin)[0], o.grantsOf(second)[0]

	// Nobody removes themselves, so the last administrator cannot leave by
	// their own hand whatever the count.
	wantErr(t, o.staff.Unassign.Execute(asAdmin, o.admin.id, adminGrant.AssignmentID), domain.ErrCannotManageSelf)
	_, err := o.staff.SetStatus.Disable(asAdmin, o.admin.id)
	wantErr(t, err, domain.ErrCannotManageSelf)

	// With two, one may disable the other, and bring them back.
	if _, err := o.staff.SetStatus.Disable(asSecond, o.admin.id); err != nil {
		t.Fatalf("one of two administrators disables the other: %v", err)
	}
	if _, err := o.staff.SetStatus.Enable(asSecond, o.admin.id); err != nil {
		t.Fatal(err)
	}
	asAdmin = o.ctx(o.admin)

	// The first takes the second's role away: one administrator remains.
	if err := o.staff.Unassign.Execute(asAdmin, second.id, secondGrant.AssignmentID); err != nil {
		t.Fatalf("unassign the second administrator: %v", err)
	}
	if n := o.activeAdmins(uuid.Nil); n != 1 {
		t.Fatalf("%d active administrators, want 1", n)
	}
}

func (o *org) activeAdmins(except uuid.UUID) int {
	n := 0
	_ = o.store.WithinTenantTx(context.Background(), o.acme.ID, func(ctx context.Context) (err error) {
		n, err = o.store.Roles().CountActiveAdministrators(ctx, except)
		return err
	})
	return n
}

// The guard itself. An administrator cannot disable or demote themselves,
// so the last one can only be removed by a second administrator who is not
// counted: one who is disabled. That cannot be reached through the API
// today, which is exactly why the guard is tested directly: it is the
// backstop for the day another path appears.
func TestLastAdministratorGuard(t *testing.T) {
	o := newOrg(t)
	second := o.hire(o.admin, "second@acme.example", "Company Admin", scope.Path{})
	asSecond := o.ctx(second)
	adminGrant := o.grantsOf(o.admin)[0]

	// Take the second administrator out of the count behind the API's back.
	snap := o.stored(second)
	snap.Status = domain.UserDisabled
	o.store.PutUser(snap)
	if n := o.activeAdmins(o.admin.id); n != 0 {
		t.Fatalf("%d other active administrators, want none", n)
	}
	audited := o.mark()

	_, err := o.staff.SetStatus.Disable(asSecond, o.admin.id)
	wantErr(t, err, domain.ErrLastAdmin)
	wantErr(t, o.staff.Unassign.Execute(asSecond, o.admin.id, adminGrant.AssignmentID), domain.ErrLastAdmin)

	if got := o.stored(o.admin).Status; got != domain.UserActive {
		t.Errorf("the last administrator was disabled: %s", got)
	}
	if got := o.grantsOf(o.admin); len(got) != 1 || !got[0].FullAccess {
		t.Errorf("the last administrator lost the role: %+v", got)
	}
	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("refused removals were audited: %v", got)
	}
	// The administrator's sessions are untouched by the refused attempts.
	o.signIn(o.acme, o.admin)

	// A disabled administrator's role may go: they are not one of the
	// administrators the company relies on.
	snap = o.stored(o.admin)
	snap.Status = domain.UserDisabled
	o.store.PutUser(snap)
	snap = o.stored(second)
	snap.Status = domain.UserActive
	o.store.PutUser(snap)
	if err := o.staff.Unassign.Execute(o.ctx(second), o.admin.id, adminGrant.AssignmentID); err != nil {
		t.Errorf("taking the role from a disabled administrator: %v", err)
	}
}

// --- tenants ------------------------------------------------------------------

func TestUserManagementStaysInsideTheCompany(t *testing.T) {
	o := newOrg(t)
	other, _ := o.activated(o.globex, o.world.admin(o.globex, "root@globex.example"))
	asOther := func() context.Context { return o.as(o.globex, o.signIn(o.globex, other).AccessToken) }
	amirGrant := o.grantsOf(o.amirA1)[0]
	audited := o.mark()

	// Another company's administrator, with every id of this one.
	if _, err := o.staff.Queries.Get(asOther(), o.amirA1.id); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("read: %v", err)
	}
	if page, err := o.staff.Queries.List(asOther(), app.ListUsersQuery{}); err != nil || len(page.Items) != 1 {
		t.Errorf("list: %v, %v", emails(page), err)
	}
	if _, err := o.staff.Update.Execute(asOther(), o.amirA1.id, domain.Profile{FullName: "Ours", Email: "ours@globex.example"}); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("update: %v", err)
	}
	if _, err := o.staff.SetStatus.Disable(asOther(), o.amirA1.id); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("disable: %v", err)
	}
	if _, err := o.staff.ResetPassword.Execute(asOther(), o.amirA1.id); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("reset: %v", err)
	}
	if err := o.staff.Unassign.Execute(asOther(), o.amirA1.id, amirGrant.AssignmentID); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("unassign: %v", err)
	}
	// This company's role, this company's tent: neither exists over there.
	_, err := o.staff.Create.Execute(asOther(), app.CreateUserCommand{
		FullName: "Planted", Email: "planted@globex.example", Assignments: []app.AssignmentInput{o.assignment("Amir", o.a1)},
	})
	wantErr(t, err, domain.ErrAssignmentInvalid)
	if fieldsOf(t, err)["assignments[0].role_id"] == "" {
		t.Errorf("fields = %v", fieldsOf(t, err))
	}
	_, err = o.staff.Assign.Execute(asOther(), other.id, o.assignment("Amir", o.a1))
	wantErr(t, err, domain.ErrCannotManageSelf)

	if got := o.changes(audited); len(got) != 0 {
		t.Errorf("another company's attempts were audited here: %v", got)
	}
	if got := o.stored(o.amirA1); got.Status != domain.UserActive || got.Email != o.amirA1.identifier {
		t.Errorf("another company changed the user: %+v", got)
	}
}

// Every user-management route sits behind authentication. If one ever does
// not, the use case fails instead of acting for nobody.
func TestUserManagementWithoutAPrincipal(t *testing.T) {
	o := newOrg(t)
	ctx := tenantctx.With(context.Background(), o.acme)
	for name, do := range map[string]func() error{
		"create":   func() error { _, err := o.staff.Create.Execute(ctx, app.CreateUserCommand{}); return err },
		"update":   func() error { _, err := o.staff.Update.Execute(ctx, o.amirA1.id, domain.Profile{}); return err },
		"assign":   func() error { _, err := o.staff.Assign.Execute(ctx, o.amirA1.id, app.AssignmentInput{}); return err },
		"unassign": func() error { return o.staff.Unassign.Execute(ctx, o.amirA1.id, uuid.New()) },
		"disable":  func() error { _, err := o.staff.SetStatus.Disable(ctx, o.amirA1.id); return err },
		"enable":   func() error { _, err := o.staff.SetStatus.Enable(ctx, o.amirA1.id); return err },
		"reset":    func() error { _, err := o.staff.ResetPassword.Execute(ctx, o.amirA1.id); return err },
		"get":      func() error { _, err := o.staff.Queries.Get(ctx, o.amirA1.id); return err },
		"list":     func() error { _, err := o.staff.Queries.List(ctx, app.ListUsersQuery{}); return err },
	} {
		if err := do(); err == nil {
			t.Errorf("%s without a principal succeeded", name)
		}
	}
}
