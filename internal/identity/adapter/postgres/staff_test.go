package postgres_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/app"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/identity/domain"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/pg/pgtest"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// tree is a small organization stored for one tenant. The tree belongs to
// another module, so it is put there with plain SQL:
//
//	Mina ── Türkiye ── Camp A ── A-1, A-2
//	     │          └─ Camp B ── B-1
//	Arafat
type tree struct {
	tenant        uuid.UUID
	mina, arafat  scope.Path
	turkey        scope.Path
	campA, campB  scope.Path
	a1, a2, b1    scope.Path
	emptySectorID uuid.UUID
}

func (f *fixture) tree() tree {
	f.t.Helper()
	tr := tree{tenant: f.tenant()}
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	tr.mina, tr.arafat = scope.Path{SectorID: id()}, scope.Path{SectorID: id()}
	tr.turkey = scope.Path{SectorID: tr.mina.SectorID, RegionID: id()}
	tr.campA = scope.Path{SectorID: tr.mina.SectorID, RegionID: tr.turkey.RegionID, CampID: id()}
	tr.campB = scope.Path{SectorID: tr.mina.SectorID, RegionID: tr.turkey.RegionID, CampID: id()}
	tr.a1 = scope.Path{SectorID: tr.mina.SectorID, RegionID: tr.turkey.RegionID, CampID: tr.campA.CampID, TentID: id()}
	tr.a2 = scope.Path{SectorID: tr.mina.SectorID, RegionID: tr.turkey.RegionID, CampID: tr.campA.CampID, TentID: id()}
	tr.b1 = scope.Path{SectorID: tr.mina.SectorID, RegionID: tr.turkey.RegionID, CampID: tr.campB.CampID, TentID: id()}
	season := id()

	f.in(tr.tenant, func(ctx context.Context) error {
		q, err := f.db.TenantQuerier(ctx)
		if err != nil {
			return err
		}
		exec := func(sql string, args ...any) {
			if err != nil {
				return
			}
			_, err = q.Exec(ctx, sql, args...)
		}
		exec(`INSERT INTO seasons (id, tenant_id, year, name, starts_on, ends_on, phase, status, created_at, updated_at)
		      VALUES ($1, $2, 2026, 'Hajj 1447', '2026-05-01', '2026-06-30', 'pre', 'planned', now(), now())`, season, tr.tenant)
		for code, sector := range map[string]scope.Path{"MNA": tr.mina, "ARF": tr.arafat} {
			name := map[string]string{"MNA": "Mina", "ARF": "Arafat"}[code]
			exec(`INSERT INTO sectors (id, tenant_id, code, name, created_at, updated_at) VALUES ($1, $2, $3, $4, now(), now())`,
				sector.SectorID, tr.tenant, code, name)
		}
		exec(`INSERT INTO regions (id, tenant_id, sector_id, code, name, country_code, created_at, updated_at)
		      VALUES ($1, $2, $3, 'TUR', 'Türkiye', 'TR', now(), now())`, tr.turkey.RegionID, tr.tenant, tr.turkey.SectorID)
		for _, row := range []struct {
			name   string
			number int
			path   scope.Path
		}{
			{"Camp A", 1, tr.campA},
			{"Camp B", 2, tr.campB},
		} {
			exec(`INSERT INTO camps (id, tenant_id, season_id, sector_id, region_id, number, name, created_at, updated_at)
			      VALUES ($1, $2, $3, $4, $5, $6, $7, now(), now())`,
				row.path.CampID, tr.tenant, season, row.path.SectorID, row.path.RegionID, row.number, row.name)
		}
		for _, row := range []struct {
			name, code string
			number     int
			path       scope.Path
		}{
			{"A-1", "MNA-TUR-C01-T001", 1, tr.a1},
			{"A-2", "MNA-TUR-C01-T002", 2, tr.a2},
			{"B-1", "MNA-TUR-C02-T001", 1, tr.b1},
		} {
			exec(`INSERT INTO tents (id, tenant_id, sector_id, region_id, camp_id, code, number, name,
			      audience, category, service_class, quality_grade, status, created_at, updated_at)
			      VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'private', 'pilgrim_accommodation', 'standard', 'C', 'planned', now(), now())`,
				row.path.TentID, tr.tenant, row.path.SectorID, row.path.RegionID, row.path.CampID, row.code, row.number, row.name)
		}
		return err
	})
	return tr
}

func (f *fixture) scopedRole(tenantID uuid.UUID, name string, level int, kind scope.Kind, permissions ...string) *domain.Role {
	f.t.Helper()
	role, err := domain.NewRole(uuid.Must(uuid.NewV7()), tenantID,
		domain.RoleAttributes{Name: name, Level: level, ScopeType: string(kind)}, permissions, time.Now())
	if err != nil {
		f.t.Fatalf("new role: %v", err)
	}
	f.in(tenantID, func(ctx context.Context) error { return f.roles.Insert(ctx, role) })
	return role
}

func assignment(tenantID uuid.UUID, user *domain.User, role *domain.Role, path scope.Path) domain.RoleAssignment {
	return domain.RoleAssignment{
		ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, UserID: user.ID(), RoleID: role.ID(),
		ScopeID: path.NodeID(), Path: path, CreatedAt: time.Now(),
	}
}

// on stores an assignment of the role to the user on the node.
func (f *fixture) on(tenantID uuid.UUID, user *domain.User, role *domain.Role, path scope.Path) domain.RoleAssignment {
	f.t.Helper()
	a := assignment(tenantID, user, role, path)
	f.in(tenantID, func(ctx context.Context) error { return f.roles.Assign(ctx, a) })
	return a
}

// staffed is the tree with someone on every level.
type staffed struct {
	tree
	admin, gpm, minaGM, managerA, managerB, amirA1, amirB1, unassigned *domain.User
	adminRole, gpmRole, gmRole, managerRole, amirRole                  *domain.Role
}

func (f *fixture) staffed() staffed {
	f.t.Helper()
	s := staffed{tree: f.tree()}
	s.adminRole = domain.NewAdminRole(uuid.Must(uuid.NewV7()), s.tenant, "Company Admin", "", time.Now())
	f.in(s.tenant, func(ctx context.Context) error { return f.roles.Insert(ctx, s.adminRole) })
	s.gpmRole = f.scopedRole(s.tenant, "GPM", 10, scope.Company, "user.provision.child", "task.create")
	s.gmRole = f.scopedRole(s.tenant, "Sector GM", 20, scope.Sector, "user.provision.child", "task.create")
	s.managerRole = f.scopedRole(s.tenant, "Camp Manager", 40, scope.Camp, "user.provision.child", "task.create")
	s.amirRole = f.scopedRole(s.tenant, "Amir", 50, scope.Tent, "checklist.submit")

	s.admin, s.gpm = f.user(s.tenant, "admin@example.com"), f.user(s.tenant, "gpm@example.com")
	s.minaGM = f.user(s.tenant, "mina@example.com")
	s.managerA, s.managerB = f.user(s.tenant, "camp-a@example.com"), f.user(s.tenant, "camp-b@example.com")
	s.amirA1, s.amirB1 = f.user(s.tenant, "amir-a1@example.com"), f.user(s.tenant, "amir-b1@example.com")
	s.unassigned = f.user(s.tenant, "nobody@example.com")

	f.on(s.tenant, s.admin, s.adminRole, scope.Path{})
	f.on(s.tenant, s.gpm, s.gpmRole, scope.Path{})
	f.on(s.tenant, s.minaGM, s.gmRole, s.mina)
	f.on(s.tenant, s.managerA, s.managerRole, s.campA)
	f.on(s.tenant, s.managerB, s.managerRole, s.campB)
	f.on(s.tenant, s.amirA1, s.amirRole, s.a1)
	f.on(s.tenant, s.amirB1, s.amirRole, s.b1)
	return s
}

func emailsOf(users []*domain.User) []string {
	out := make([]string, 0, len(users))
	for _, user := range users {
		out = append(out, user.Snapshot().Email)
	}
	slices.Sort(out)
	return out
}

// --- assignments on the tree ------------------------------------------------------

func TestAssignmentCarriesThePath(t *testing.T) {
	f := setup(t)
	s := f.staffed()

	f.in(s.tenant, func(ctx context.Context) error {
		grants, err := f.users.ListGrants(ctx, s.amirA1.ID(), s.managerA.ID(), s.gpm.ID(), s.unassigned.ID())
		if err != nil {
			return err
		}
		byUser := map[uuid.UUID][]app.RoleGrant{}
		for _, g := range grants {
			byUser[g.UserID] = append(byUser[g.UserID], g)
		}
		if len(grants) != 3 || len(byUser[s.unassigned.ID()]) != 0 {
			t.Fatalf("grants = %+v", grants)
		}
		amir, manager, gpm := byUser[s.amirA1.ID()][0], byUser[s.managerA.ID()][0], byUser[s.gpm.ID()][0]
		if amir.Path != s.a1 || amir.ScopeID != s.a1.TentID || amir.ScopeType != scope.Tent || amir.RoleName != "Amir" || amir.Level != 50 {
			t.Errorf("the amir's grant: %+v", amir)
		}
		if manager.Path != s.campA || manager.ScopeID != s.campA.CampID || manager.ScopeType != scope.Camp {
			t.Errorf("the manager's grant: %+v", manager)
		}
		if gpm.Path != (scope.Path{}) || gpm.ScopeID != uuid.Nil || gpm.ScopeType != scope.Company {
			t.Errorf("the GPM's grant: %+v", gpm)
		}
		// Grouped by user.
		if !slices.IsSortedFunc(grants, func(a, b app.RoleGrant) int { return slices.Compare(a.UserID[:], b.UserID[:]) }) {
			t.Error("grants are not grouped by user")
		}
		none, err := f.users.ListGrants(ctx)
		if err != nil || len(none) != 0 {
			t.Errorf("grants of nobody: %v, %v", none, err)
		}
		return nil
	})
}

// A grant is trusted for its whole path: lists are filtered by the node it
// names, single records by all of it. So the database must never store a
// grant whose path is not the node's.
func TestAssignmentPathCannotLie(t *testing.T) {
	f := setup(t)
	s := f.staffed()
	target := f.user(s.tenant, "target@example.com")
	other := pgtest.NewTenant(t)

	try := func(a domain.RoleAssignment) error {
		return f.db.WithinTenantTx(ctx, s.tenant, func(ctx context.Context) error { return f.roles.Assign(ctx, a) })
	}
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }

	refused := map[string]scope.Path{
		// Camp B's id under made-up parents: listing would match on the camp.
		"a real camp under parents that do not exist": {SectorID: id(), RegionID: id(), CampID: s.campB.CampID},
		// Camp A, said to be in Arafat.
		"a real camp under another real sector": {SectorID: s.arafat.SectorID, RegionID: s.turkey.RegionID, CampID: s.campA.CampID},
		"a real tent under another real camp":   {SectorID: s.mina.SectorID, RegionID: s.turkey.RegionID, CampID: s.campB.CampID, TentID: s.a1.TentID},
		"a tent that does not exist":            {SectorID: s.mina.SectorID, RegionID: s.turkey.RegionID, CampID: s.campA.CampID, TentID: id()},
		"a sector that does not exist":          {SectorID: id()},
	}
	for name, path := range refused {
		a := assignment(s.tenant, target, s.amirRole, path)
		// The repository reports every such refusal as the node being gone.
		if err := try(a); !errors.Is(err, domain.ErrScopeNotFound) {
			t.Errorf("%s: got %v, want ErrScopeNotFound", name, err)
		}
	}

	// Shapes that are not paths at all.
	wantCheck := func(name string, a domain.RoleAssignment) {
		t.Helper()
		var pgErr *pgconn.PgError
		if err := try(a); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Errorf("%s: got %v, want a check violation", name, err)
		}
	}
	gap := assignment(s.tenant, target, s.amirRole, s.campA)
	gap.Path.RegionID = uuid.Nil
	wantCheck("a path with a gap", gap)
	wrongNode := assignment(s.tenant, target, s.managerRole, s.campA)
	wrongNode.ScopeID = s.campB.CampID
	wantCheck("a scope id that is not where the path ends", wrongNode)
	noNode := assignment(s.tenant, target, s.managerRole, s.campA)
	noNode.ScopeID = uuid.Nil
	wantCheck("a path without a scope id", noNode)

	// Another tenant's node, with its true path.
	foreign := f.user(other, "foreign@example.com")
	foreignRole := f.scopedRole(other, "Amir", 50, scope.Tent)
	err := f.db.WithinTenantTx(ctx, other, func(ctx context.Context) error {
		return f.roles.Assign(ctx, assignment(other, foreign, foreignRole, s.a1))
	})
	if !errors.Is(err, domain.ErrScopeNotFound) {
		t.Errorf("a role on another tenant's tent: %v", err)
	}

	f.in(s.tenant, func(ctx context.Context) error {
		grants, err := f.users.ListGrants(ctx, target.ID())
		if err != nil || len(grants) != 0 {
			t.Errorf("a refused assignment was stored: %+v, %v", grants, err)
		}
		return nil
	})
}

func TestAssignIsIdempotentAndUnassignExact(t *testing.T) {
	f := setup(t)
	s := f.staffed()

	// The same role in the same place a second time changes nothing.
	again := f.on(s.tenant, s.amirA1, s.amirRole, s.a1)
	// The same role in another place is another assignment.
	second := f.on(s.tenant, s.amirA1, s.amirRole, s.a2)

	var first uuid.UUID
	f.in(s.tenant, func(ctx context.Context) error {
		grants, err := f.users.ListGrants(ctx, s.amirA1.ID())
		if err != nil {
			return err
		}
		if len(grants) != 2 {
			t.Fatalf("the amir holds %d assignments, want 2: %+v", len(grants), grants)
		}
		for _, g := range grants {
			if g.AssignmentID == again.ID {
				t.Error("a repeated assignment was stored a second time")
			}
			if g.Path == s.a1 {
				first = g.AssignmentID
			}
		}
		return nil
	})

	f.in(s.tenant, func(ctx context.Context) error { return f.roles.Unassign(ctx, second.ID) })
	err := f.db.WithinTenantTx(ctx, s.tenant, func(ctx context.Context) error { return f.roles.Unassign(ctx, second.ID) })
	if !errors.Is(err, domain.ErrAssignmentNotFound) {
		t.Errorf("unassigning twice: %v", err)
	}
	// Another tenant cannot take it away.
	other := pgtest.NewTenant(t)
	err = f.db.WithinTenantTx(ctx, other, func(ctx context.Context) error { return f.roles.Unassign(ctx, first) })
	if !errors.Is(err, domain.ErrAssignmentNotFound) {
		t.Errorf("another tenant unassigned: %v", err)
	}
	f.in(s.tenant, func(ctx context.Context) error {
		grants, err := f.users.ListGrants(ctx, s.amirA1.ID())
		if err != nil || len(grants) != 1 || grants[0].Path != s.a1 {
			t.Errorf("after unassigning: %+v, %v", grants, err)
		}
		return nil
	})
}

// An assignment keeps its node from being deleted, and the other way round
// nothing is left pointing at a node that is gone.
func TestAStaffedNodeCannotBeDeleted(t *testing.T) {
	f := setup(t)
	s := f.staffed()

	for table, nodeID := range map[string]uuid.UUID{"tents": s.a1.TentID, "camps": s.campA.CampID, "sectors": s.mina.SectorID} {
		err := f.db.WithinTenantTx(ctx, s.tenant, func(ctx context.Context) error {
			q, err := f.db.TenantQuerier(ctx)
			if err != nil {
				return err
			}
			_, err = q.Exec(ctx, "DELETE FROM "+table+" WHERE id = $1", nodeID)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
			t.Errorf("deleting from %s: got %v, want a foreign key violation", table, err)
		}
	}
	// A tent nobody holds goes.
	f.in(s.tenant, func(ctx context.Context) error {
		q, _ := f.db.TenantQuerier(ctx)
		_, err := q.Exec(ctx, "DELETE FROM tents WHERE id = $1", s.a2.TentID)
		return err
	})
}

// --- principals -------------------------------------------------------------------

func TestLoadPrincipalCarriesWhereEachRoleIsHeld(t *testing.T) {
	f := setup(t)
	s := f.staffed()
	// The amir of A-1 also leads B-1 and inspects camp A.
	inspector := f.scopedRole(s.tenant, "Inspector", 45, scope.Camp, "qms.issue.create")
	f.on(s.tenant, s.amirA1, s.amirRole, s.b1)
	f.on(s.tenant, s.amirA1, inspector, s.campA)
	now := time.Now()
	session := newSession(s.tenant, s.amirA1, now)
	f.in(s.tenant, func(ctx context.Context) error { return f.sessions.Insert(ctx, session) })

	var state app.PrincipalState
	f.in(s.tenant, func(ctx context.Context) (err error) {
		state, err = f.users.LoadPrincipal(ctx, s.amirA1.ID(), session.ID(), now)
		return err
	})
	if len(state.Grants) != 3 || state.Grants[0].Level != 45 {
		t.Fatalf("grants = %+v, want three, most senior first", state.Grants)
	}
	principal := authz.NewPrincipal(s.amirA1.ID(), s.tenant, session.ID(), state.Grants)

	// Exactly what the three assignments say, and nothing by association.
	for name, c := range map[string]struct {
		path  scope.Path
		perm  authz.Permission
		holds bool
	}{
		"checklists in A-1":                    {s.a1, authz.ChecklistSubmit, true},
		"checklists in B-1":                    {s.b1, authz.ChecklistSubmit, true},
		"issues anywhere in camp A":            {s.a2, authz.QMSIssueCreate, true},
		"issues in the camp itself":            {s.campA, authz.QMSIssueCreate, true},
		"checklists in A-2, a tent not theirs": {s.a2, authz.ChecklistSubmit, false},
		"issues in B-1, where they only lead":  {s.b1, authz.QMSIssueCreate, false},
		"issues in camp B":                     {s.campB, authz.QMSIssueCreate, false},
		"anything in the region":               {s.turkey, authz.QMSIssueCreate, false},
		"anything company-wide":                {scope.Path{}, authz.ChecklistSubmit, false},
	} {
		if got := principal.CanIn(c.perm, c.path); got != c.holds {
			t.Errorf("%s: %t, want %t", name, got, c.holds)
		}
	}
	if principal.Level != 45 || principal.FullAccess || principal.Scope().Unrestricted() {
		t.Errorf("unexpected principal: %+v", principal)
	}

	// Company-wide roles reach everything.
	for name, user := range map[string]*domain.User{"the GPM": s.gpm, "the administrator": s.admin} {
		f.in(s.tenant, func(ctx context.Context) error {
			state, err := f.users.LoadPrincipal(ctx, user.ID(), uuid.Nil, now)
			if err != nil {
				return err
			}
			p := authz.NewPrincipal(user.ID(), s.tenant, uuid.Nil, state.Grants)
			if !p.Scope().Unrestricted() || !p.CanIn(authz.TaskCreate, s.b1) || !p.CanIn(authz.UserProvisionChild, scope.Path{}) {
				t.Errorf("%s does not reach the whole company: %+v", name, state.Grants)
			}
			return nil
		})
	}
	f.in(s.tenant, func(ctx context.Context) error {
		state, err := f.users.LoadPrincipal(ctx, s.unassigned.ID(), uuid.Nil, now)
		if err != nil {
			return err
		}
		p := authz.NewPrincipal(s.unassigned.ID(), s.tenant, uuid.Nil, state.Grants)
		if len(state.Grants) != 0 || !p.Scope().Empty() || p.Level != authz.Unranked {
			t.Errorf("a user without roles: %+v", state.Grants)
		}
		return nil
	})
}

// --- listing users ----------------------------------------------------------------

func TestListUsersByStaffingScope(t *testing.T) {
	f := setup(t)
	s := f.staffed()
	const all = 100
	everyone := []string{"admin@example.com", "gpm@example.com", "mina@example.com", "camp-a@example.com",
		"camp-b@example.com", "amir-a1@example.com", "amir-b1@example.com", "nobody@example.com"}
	slices.Sort(everyone)

	views := []struct {
		name    string
		visible scope.Set
		want    []string
	}{
		// Only whoever staffs the whole company sees company-wide roles and
		// users without any.
		{"the whole company", scope.All(), everyone},
		{"nothing", scope.Set{}, nil},
		{"Mina", scope.Of(s.mina), []string{"mina@example.com", "camp-a@example.com", "camp-b@example.com", "amir-a1@example.com", "amir-b1@example.com"}},
		{"Arafat", scope.Of(s.arafat), nil},
		{"Türkiye", scope.Of(s.turkey), []string{"camp-a@example.com", "camp-b@example.com", "amir-a1@example.com", "amir-b1@example.com"}},
		{"camp A", scope.Of(s.campA), []string{"camp-a@example.com", "amir-a1@example.com"}},
		{"camp B", scope.Of(s.campB), []string{"camp-b@example.com", "amir-b1@example.com"}},
		{"tent A-1", scope.Of(s.a1), []string{"amir-a1@example.com"}},
		{"tent A-2, which nobody leads", scope.Of(s.a2), nil},
		{"camp A and tent B-1", scope.Of(s.campA, s.b1), []string{"camp-a@example.com", "amir-a1@example.com", "amir-b1@example.com"}},
		{"a camp that does not exist", scope.Of(scope.Path{SectorID: uuid.New(), RegionID: uuid.New(), CampID: uuid.New()}), nil},
	}
	for _, v := range views {
		f.in(s.tenant, func(ctx context.Context) error {
			users, err := f.users.List(ctx, app.UserFilter{Visible: v.visible, Limit: all})
			if err != nil {
				return err
			}
			want := slices.Clone(v.want)
			slices.Sort(want)
			if got := emailsOf(users); !slices.Equal(got, want) {
				t.Errorf("%s: %v\nwant %v", v.name, got, want)
			}
			return nil
		})
	}

	// Another tenant sees none of them, whatever its scope.
	other := pgtest.NewTenant(t)
	f.in(other, func(ctx context.Context) error {
		users, err := f.users.List(ctx, app.UserFilter{Visible: scope.All(), Limit: all})
		if err != nil || len(users) != 0 {
			t.Errorf("another tenant lists %v, %v", emailsOf(users), err)
		}
		grants, err := f.users.ListGrants(ctx, s.amirA1.ID(), s.admin.ID())
		if err != nil || len(grants) != 0 {
			t.Errorf("another tenant reads grants: %+v, %v", grants, err)
		}
		return nil
	})
}

func TestListUsersFiltersAndPaging(t *testing.T) {
	f := setup(t)
	s := f.staffed()
	const all = 100
	list := func(filter app.UserFilter) []string {
		t.Helper()
		var users []*domain.User
		f.in(s.tenant, func(ctx context.Context) (err error) {
			users, err = f.users.List(ctx, filter)
			return err
		})
		return emailsOf(users)
	}
	want := func(what string, got []string, want ...string) {
		t.Helper()
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s = %v, want %v", what, got, want)
		}
	}
	everything := scope.All()

	want("camp managers", list(app.UserFilter{Visible: everything, RoleID: s.managerRole.ID(), Limit: all}), "camp-a@example.com", "camp-b@example.com")
	want("people of camp A", list(app.UserFilter{Visible: everything, ScopeID: s.campA.CampID, Limit: all}), "camp-a@example.com", "amir-a1@example.com")
	want("people of Mina", list(app.UserFilter{Visible: everything, ScopeID: s.mina.SectorID, Limit: all}),
		"mina@example.com", "camp-a@example.com", "camp-b@example.com", "amir-a1@example.com", "amir-b1@example.com")
	want("amirs of camp B", list(app.UserFilter{Visible: everything, ScopeID: s.campB.CampID, RoleID: s.amirRole.ID(), Limit: all}), "amir-b1@example.com")
	want("people of a node that does not exist", list(app.UserFilter{Visible: everything, ScopeID: uuid.New(), Limit: all}))

	// A filter is one more condition, never a way around the scope.
	want("people of camp B, for someone who staffs camp A",
		list(app.UserFilter{Visible: scope.Of(s.campA), ScopeID: s.campB.CampID, Limit: all}))
	want("GPMs, for someone who staffs camp A",
		list(app.UserFilter{Visible: scope.Of(s.campA), RoleID: s.gpmRole.ID(), Limit: all}))

	// Search: part of the name, the address or the number, as typed.
	withPhone := newUser(t, s.tenant, "", "+966501112233")
	percent := newUser(t, s.tenant, "100%_done@example.com", "")
	f.in(s.tenant, func(ctx context.Context) error {
		if err := f.users.Insert(ctx, withPhone); err != nil {
			return err
		}
		return f.users.Insert(ctx, percent)
	})
	want("by part of an address", list(app.UserFilter{Visible: everything, Search: "CAMP-", Limit: all}), "camp-a@example.com", "camp-b@example.com")
	want("by part of a number", list(app.UserFilter{Visible: everything, Search: "50111", Limit: all}), "")
	// Every user of the fixture is called Aisha Admin.
	if got := list(app.UserFilter{Visible: everything, Search: "aisha adm", Limit: all}); len(got) != 10 {
		t.Errorf("by name, however it is capitalised: %d users, want all 10", len(got))
	}
	want("by a name nobody has", list(app.UserFilter{Visible: everything, Search: "aisha admiral", Limit: all}))
	// What a person types is text, not a pattern.
	want("a percent sign", list(app.UserFilter{Visible: everything, Search: "%", Limit: all}), "100%_done@example.com")
	want("an underscore", list(app.UserFilter{Visible: everything, Search: "_", Limit: all}), "100%_done@example.com")
	want("a quote", list(app.UserFilter{Visible: everything, Search: "' OR 1=1 --", Limit: all}))
	want("search within a scope", list(app.UserFilter{Visible: scope.Of(s.campA), Search: "camp-", Limit: all}), "camp-a@example.com")

	// Status.
	f.in(s.tenant, func(ctx context.Context) error {
		user, err := f.users.LockByID(ctx, s.amirB1.ID())
		if err != nil {
			return err
		}
		user.Disable(time.Now())
		return f.users.Update(ctx, user)
	})
	want("disabled", list(app.UserFilter{Visible: everything, Status: domain.UserDisabled, Limit: all}), "amir-b1@example.com")
	want("disabled in camp A", list(app.UserFilter{Visible: scope.Of(s.campA), Status: domain.UserDisabled, Limit: all}))

	// Paging: id order, the cursor excluded, nothing twice.
	var paged []string
	var cursor uuid.UUID
	for {
		var page []*domain.User
		f.in(s.tenant, func(ctx context.Context) (err error) {
			page, err = f.users.List(ctx, app.UserFilter{Visible: everything, After: cursor, Limit: 3})
			return err
		})
		if len(page) == 0 {
			break
		}
		for i := 1; i < len(page); i++ {
			a, b := page[i-1].ID(), page[i].ID()
			if slices.Compare(a[:], b[:]) >= 0 {
				t.Fatal("a page is not in id order")
			}
		}
		paged = append(paged, emailsOf(page)...)
		cursor = page[len(page)-1].ID()
	}
	slices.Sort(paged)
	if everyone := list(app.UserFilter{Visible: everything, Limit: all}); !slices.Equal(paged, everyone) || len(everyone) != 10 {
		t.Errorf("paged %v\n  all %v", paged, everyone)
	}
}

// --- account changes --------------------------------------------------------------

func TestUpdateProfile(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user := f.user(tenantID, "omar@example.com")
	f.user(tenantID, "taken@example.com")
	withPhone := newUser(t, tenantID, "", "+966501112233")
	f.in(tenantID, func(ctx context.Context) error { return f.users.Insert(ctx, withPhone) })

	later := time.Now().Add(time.Hour)
	if err := user.UpdateProfile(domain.Profile{FullName: "Omar Al-Amir", Email: "omar.amir@example.com", Phone: "+966 50 765 4321"}, later); err != nil {
		t.Fatal(err)
	}
	f.in(tenantID, func(ctx context.Context) error { return f.users.UpdateProfile(ctx, user) })
	f.in(tenantID, func(ctx context.Context) error {
		got, err := f.users.FindByID(ctx, user.ID())
		if err != nil {
			return err
		}
		if got.Snapshot() != user.Snapshot() {
			t.Errorf("after the update:\n got %+v\nwant %+v", got.Snapshot(), user.Snapshot())
		}
		return nil
	})

	photo := *user
	if before := photo.ReplacePhoto("tenants/x/users/y/photo/z.jpg", later); before != "" {
		t.Errorf("a new user had the photo %q", before)
	}
	f.in(tenantID, func(ctx context.Context) error { return f.users.UpdatePhoto(ctx, &photo) })

	// The profile and the account state are stored apart: saving one does
	// not write back a stale copy of the other.
	stale, _ := domain.NewUser(domain.NewUserParams{ID: user.ID(), TenantID: tenantID, Email: "stale@example.com", FullName: "Stale Copy", PasswordHash: "hash", Now: time.Now()})
	stale.Disable(time.Now())
	f.in(tenantID, func(ctx context.Context) error { return f.users.Update(ctx, stale) })
	f.in(tenantID, func(ctx context.Context) error {
		got, _ := f.users.FindByID(ctx, user.ID())
		if s := got.Snapshot(); s.Email != "omar.amir@example.com" || s.FullName != "Omar Al-Amir" || s.PhotoKey != photo.Snapshot().PhotoKey || s.Status != domain.UserDisabled {
			t.Errorf("saving the account state touched the profile: %+v", s)
		}
		return nil
	})

	for name, profile := range map[string]domain.Profile{
		"an address in use":     {FullName: "Omar", Email: "TAKEN@example.com"},
		"a phone number in use": {FullName: "Omar", Email: "omar.amir@example.com", Phone: "+966501112233"},
	} {
		clash := *user
		if err := clash.UpdateProfile(profile, later); err != nil {
			t.Fatal(err)
		}
		err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return f.users.UpdateProfile(ctx, &clash) })
		if !errors.Is(err, domain.ErrIdentifierTaken) {
			t.Errorf("%s: got %v, want ErrIdentifierTaken", name, err)
		}
	}
	// The same address in another tenant is another person.
	other := pgtest.NewTenant(t)
	f.user(other, "omar.amir@example.com")
	err := f.db.WithinTenantTx(ctx, other, func(ctx context.Context) error { return f.users.UpdateProfile(ctx, user) })
	if !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("another tenant updated the user: %v", err)
	}
	err = f.db.WithinTenantTx(ctx, other, func(ctx context.Context) error { return f.users.UpdatePhoto(ctx, user) })
	if !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("another tenant changed the photo: %v", err)
	}
}

func TestBumpScopeVersion(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	user, bystander := f.user(tenantID, "omar@example.com"), f.user(tenantID, "other@example.com")

	version := func(u *domain.User) (v int64) {
		f.in(tenantID, func(ctx context.Context) error {
			got, err := f.users.FindByID(ctx, u.ID())
			if err == nil {
				v = got.Snapshot().ScopeVersion
			}
			return err
		})
		return v
	}
	before := version(user)
	f.in(tenantID, func(ctx context.Context) error { return f.users.BumpScopeVersion(ctx, user.ID()) })
	f.in(tenantID, func(ctx context.Context) error { return f.users.BumpScopeVersion(ctx, user.ID()) })
	if got := version(user); got != before+2 {
		t.Errorf("scope version = %d, want %d", got, before+2)
	}
	if got := version(bystander); got != before {
		t.Errorf("another user's scope version moved to %d", got)
	}
	err := f.db.WithinTenantTx(ctx, tenantID, func(ctx context.Context) error { return f.users.BumpScopeVersion(ctx, uuid.New()) })
	if !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("an unknown user: %v", err)
	}
	other := pgtest.NewTenant(t)
	err = f.db.WithinTenantTx(ctx, other, func(ctx context.Context) error { return f.users.BumpScopeVersion(ctx, user.ID()) })
	if !errors.Is(err, domain.ErrUserNotFound) || version(user) != before+2 {
		t.Errorf("another tenant made the user's tokens stale: %v", err)
	}
}

// --- administrators ---------------------------------------------------------------

func TestCountActiveAdministrators(t *testing.T) {
	f := setup(t)
	s := f.staffed()
	second, third := f.user(s.tenant, "second@example.com"), f.user(s.tenant, "third@example.com")
	f.on(s.tenant, second, s.adminRole, scope.Path{})
	f.on(s.tenant, third, s.adminRole, scope.Path{})
	// Holding another role as well does not make one count twice.
	f.on(s.tenant, second, s.gpmRole, scope.Path{})

	count := func(tenantID, except uuid.UUID) (n int) {
		f.in(tenantID, func(ctx context.Context) (err error) {
			n, err = f.roles.CountActiveAdministrators(ctx, except)
			return err
		})
		return n
	}
	if got := count(s.tenant, uuid.Nil); got != 3 {
		t.Errorf("administrators = %d, want 3", got)
	}
	if got := count(s.tenant, s.admin.ID()); got != 2 {
		t.Errorf("administrators other than the first = %d, want 2", got)
	}
	// Someone who is not an administrator is not in the count to begin with.
	if got := count(s.tenant, s.gpm.ID()); got != 3 {
		t.Errorf("administrators other than the GPM = %d, want 3", got)
	}

	// A disabled administrator is not one the company can rely on.
	f.in(s.tenant, func(ctx context.Context) error {
		user, err := f.users.LockByID(ctx, third.ID())
		if err != nil {
			return err
		}
		user.Disable(time.Now())
		return f.users.Update(ctx, user)
	})
	if got := count(s.tenant, s.admin.ID()); got != 1 {
		t.Errorf("active administrators other than the first = %d, want 1", got)
	}
	// An invited one, who has yet to sign in, is.
	if got := count(s.tenant, second.ID()); got != 1 {
		t.Errorf("active administrators other than the second = %d, want 1", got)
	}

	// Another tenant's administrators are another matter.
	other := pgtest.NewTenant(t)
	if got := count(other, uuid.Nil); got != 0 {
		t.Errorf("a tenant without users has %d administrators", got)
	}
}

// Two administrators removing each other at the same moment must not both
// succeed. Whoever is about to remove one takes the lock first; the second
// waits, and then counts what is really left.
func TestLockAdministratorsSerialisesRemovals(t *testing.T) {
	f := setup(t)
	s := f.staffed()

	holding, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = f.db.WithinTenantTx(ctx, s.tenant, func(ctx context.Context) error {
			if err := f.roles.LockAdministrators(ctx); err != nil {
				t.Errorf("lock: %v", err)
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding

	second := make(chan error, 1)
	go func() {
		second <- f.db.WithinTenantTx(ctx, s.tenant, func(ctx context.Context) error { return f.roles.LockAdministrators(ctx) })
	}()
	select {
	case err := <-second:
		t.Fatalf("a second removal did not wait for the first: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	// Another tenant's administrators are not held up.
	other := pgtest.NewTenant(t)
	f.in(other, func(ctx context.Context) error { return f.roles.LockAdministrators(ctx) })

	close(release)
	wg.Wait()
	select {
	case err := <-second:
		if err != nil {
			t.Errorf("the second removal after the first finished: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second removal never got the lock")
	}
}

func TestTentRolesCanBeStored(t *testing.T) {
	f := setup(t)
	tenantID := f.tenant()
	role := f.scopedRole(tenantID, "Amir", 50, scope.Tent, "checklist.submit")
	f.in(tenantID, func(ctx context.Context) error {
		got, err := f.roles.FindByID(ctx, role.ID())
		if err != nil {
			return err
		}
		if got.ScopeType() != scope.Tent {
			t.Errorf("scope type = %s", got.ScopeType())
		}
		return nil
	})
}

// --- superiors --------------------------------------------------------------------

func TestListSuperiors(t *testing.T) {
	f := setup(t)
	s := staffed{tree: f.tree()}
	const manage = "qms.issue.manage"
	gpm, gm := f.scopedRole(s.tenant, "GPM", 10, scope.Company, manage), f.scopedRole(s.tenant, "Sector GM", 20, scope.Sector, manage)
	supervisor := f.scopedRole(s.tenant, "Region Supervisor", 30, scope.Region, manage)
	engineer := f.scopedRole(s.tenant, "Field Test Engineer", 35, scope.Region, "task.verify")
	manager, amir := f.scopedRole(s.tenant, "Camp Manager", 40, scope.Camp, manage), f.scopedRole(s.tenant, "Amir", 50, scope.Tent)
	admin := domain.NewAdminRole(uuid.Must(uuid.NewV7()), s.tenant, "Company Admin", "", time.Now())
	f.in(s.tenant, func(ctx context.Context) error { return f.roles.Insert(ctx, admin) })

	person := func(name string, role *domain.Role, path scope.Path) *domain.User {
		u := f.user(s.tenant, name+"@example.com")
		f.on(s.tenant, u, role, path)
		return u
	}
	person("admin", admin, scope.Path{})
	person("engineer", engineer, s.turkey)
	person("gm-arafat", gm, s.arafat)
	person("camp-b", manager, s.campB)
	person("gpm", gpm, scope.Path{})
	person("gm-mina", gm, s.mina)
	person("supervisor", supervisor, s.turkey)
	campA := person("camp-a", manager, s.campA)
	lead := person("amir-a1", amir, s.a1)
	f.on(s.tenant, lead, amir, s.a2)

	for _, v := range []struct {
		user *domain.User
		want []string
	}{
		{lead, []string{"camp-a@example.com", "supervisor@example.com", "gm-mina@example.com", "gpm@example.com"}},
		{campA, []string{"supervisor@example.com", "gm-mina@example.com", "gpm@example.com"}},
	} {
		f.in(s.tenant, func(ctx context.Context) error {
			found, err := f.users.ListSuperiors(ctx, v.user.ID())
			got := []string{}
			for _, x := range found {
				got = append(got, x.User.Email)
			}
			if err != nil || !slices.Equal(got, v.want) {
				t.Errorf("above %s: %v, %v\nwant %v", v.user.Snapshot().Email, got, err, v.want)
			}
			return nil
		})
	}
	f.in(pgtest.NewTenant(t), func(ctx context.Context) error {
		if found, err := f.users.ListSuperiors(ctx, lead.ID()); err != nil || len(found) != 0 {
			t.Errorf("another tenant sees %d superiors, %v", len(found), err)
		}
		return nil
	})
}
