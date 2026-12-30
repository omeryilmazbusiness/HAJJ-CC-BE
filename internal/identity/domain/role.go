package domain

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/authz"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/shared/scope"
)

// ScopeType is the kind of organization node a role is held on.
type ScopeType = scope.Kind

const (
	ScopeCompany    = scope.Company
	ScopeSector     = scope.Sector
	ScopeRegion     = scope.Region
	ScopeCamp       = scope.Camp
	ScopeTent       = scope.Tent
	ScopeContractor = scope.Contractor
)

// Levels order roles by seniority and grow downwards.
const (
	// AdminLevel is reserved for the administrator role.
	AdminLevel = 0
	MinLevel   = 1
	MaxLevel   = 999
)

const (
	minRoleNameLength        = 2
	maxRoleNameLength        = 80
	maxRoleDescriptionLength = 500
)

// RoleAttributes are the editable properties of a role, as received from a
// client.
type RoleAttributes struct {
	Name        string
	Description string
	Level       int
	ScopeType   string
}

// Role is a named set of permissions, defined by a tenant for itself.
type Role struct {
	id          uuid.UUID
	tenantID    uuid.UUID
	name        string
	description string
	level       int
	scopeType   ScopeType
	fullAccess  bool
	permissions []authz.Permission // sorted, without duplicates
	createdAt   time.Time
	updatedAt   time.Time
}

// NewRole validates the input and returns a role. All invalid fields are
// reported together.
func NewRole(id, tenantID uuid.UUID, attrs RoleAttributes, permissions []string, now time.Time) (*Role, error) {
	if id == uuid.Nil || tenantID == uuid.Nil {
		return nil, errors.New("identity: role id and tenant id are required")
	}
	role := &Role{id: id, tenantID: tenantID, createdAt: storable(now)}
	fields := role.apply(attrs)
	perms, problem := parsePermissions(permissions)
	if problem != "" {
		fields["permissions"] = problem
	}
	if len(fields) > 0 {
		return nil, ErrRoleInvalid.WithFields(fields)
	}
	role.permissions = perms
	role.updatedAt = role.createdAt
	return role, nil
}

// NewAdminRole returns the tenant's administrator role. It holds every
// permission by definition rather than by enumeration, so permissions added
// by later releases need no data migration.
func NewAdminRole(id, tenantID uuid.UUID, name, description string, now time.Time) *Role {
	return &Role{
		id:          id,
		tenantID:    tenantID,
		name:        name,
		description: description,
		level:       AdminLevel,
		scopeType:   ScopeCompany,
		fullAccess:  true,
		createdAt:   storable(now),
		updatedAt:   storable(now),
	}
}

func (r *Role) ID() uuid.UUID                   { return r.id }
func (r *Role) Level() int                      { return r.level }
func (r *Role) ScopeType() ScopeType            { return r.scopeType }
func (r *Role) FullAccess() bool                { return r.fullAccess }
func (r *Role) Permissions() []authz.Permission { return slices.Clone(r.permissions) }

// Update replaces the editable attributes. The administrator role can be
// renamed and described, nothing more.
func (r *Role) Update(attrs RoleAttributes, now time.Time) error {
	if r.fullAccess && (attrs.Level != AdminLevel || attrs.ScopeType != string(ScopeCompany)) {
		return ErrRoleProtected
	}
	changed := *r
	if fields := changed.apply(attrs); len(fields) > 0 {
		return ErrRoleInvalid.WithFields(fields)
	}
	changed.updatedAt = storable(now)
	*r = changed
	return nil
}

// SetPermissions replaces the role's permissions and reports what changed.
func (r *Role) SetPermissions(permissions []string, now time.Time) (added, removed []authz.Permission, err error) {
	if r.fullAccess {
		return nil, nil, ErrRoleProtected
	}
	perms, problem := parsePermissions(permissions)
	if problem != "" {
		return nil, nil, ErrRoleInvalid.WithFields(map[string]string{"permissions": problem})
	}
	for _, p := range perms {
		if !slices.Contains(r.permissions, p) {
			added = append(added, p)
		}
	}
	for _, p := range r.permissions {
		if !slices.Contains(perms, p) {
			removed = append(removed, p)
		}
	}
	r.permissions = perms
	r.updatedAt = storable(now)
	return added, removed, nil
}

// EnsureManageableBy refuses actors who may not change the role.
//
// A role is the whole company's definition: changing what "Camp Manager"
// grants changes it in every camp. So managing roles takes role.manage held
// company-wide; held on a sector or a camp it changes nothing. Beyond that,
// nobody manages a role senior to their own. Together with EnsureGrantable
// this keeps role management from being a way to climb the hierarchy.
func (r *Role) EnsureManageableBy(actor authz.Principal) error {
	authority, ok := actor.AuthorityIn(authz.RoleManage, scope.Path{})
	if !ok {
		return scope.ErrOutOfScope
	}
	if !authority.FullAccess && r.level < authority.Level {
		return ErrRoleOutranksActor
	}
	return nil
}

// EnsureGrantable refuses to put permissions into a role that the actor
// does not hold company-wide: a role can be held anywhere, so what it
// grants must be the actor's to give anywhere.
func EnsureGrantable(actor authz.Principal, permissions []authz.Permission) error {
	var missing []string
	for _, p := range permissions {
		if !actor.CanIn(p, scope.Path{}) {
			missing = append(missing, string(p))
		}
	}
	if len(missing) > 0 {
		return ErrPermissionNotHeld.WithFields(map[string]string{
			"permissions": "you do not hold: " + strings.Join(missing, ", "),
		})
	}
	return nil
}

// apply validates attrs and, if they are valid, stores them. It returns the
// invalid fields keyed by their API name.
func (r *Role) apply(attrs RoleAttributes) map[string]string {
	fields := map[string]string{}

	name := strings.TrimSpace(attrs.Name)
	if n := utf8.RuneCountInString(name); n < minRoleNameLength || n > maxRoleNameLength {
		fields["name"] = "must be between 2 and 80 characters"
	}
	description := strings.TrimSpace(attrs.Description)
	if utf8.RuneCountInString(description) > maxRoleDescriptionLength {
		fields["description"] = "must be at most 500 characters"
	}
	if !r.fullAccess && (attrs.Level < MinLevel || attrs.Level > MaxLevel) {
		fields["level"] = "must be between 1 and 999"
	}
	scope, err := parseScopeType(attrs.ScopeType)
	if err != nil {
		fields["scope_type"] = err.Error()
	}
	if len(fields) == 0 {
		r.name, r.description, r.level, r.scopeType = name, description, attrs.Level, scope
	}
	return fields
}

func parseScopeType(raw string) (ScopeType, error) {
	if s := ScopeType(raw); slices.Contains(scope.Kinds(), s) {
		return s, nil
	}
	return "", errors.New("must be one of company, sector, region, camp, tent, contractor")
}

// parsePermissions returns the codes sorted and without duplicates, or a
// description of what is wrong with them.
func parsePermissions(raw []string) (perms []authz.Permission, problem string) {
	var unknown []string
	for _, code := range raw {
		p := authz.Permission(code)
		if !authz.Known(p) {
			unknown = append(unknown, code)
			continue
		}
		perms = append(perms, p)
	}
	if len(unknown) > 0 {
		return nil, "unknown permissions: " + strings.Join(unknown, ", ")
	}
	slices.Sort(perms)
	return slices.Compact(perms), ""
}

// RoleSnapshot is the plain-data form of a Role.
type RoleSnapshot struct {
	ID          uuid.UUID
	TenantID    uuid.UUID
	Name        string
	Description string
	Level       int
	ScopeType   ScopeType
	FullAccess  bool
	Permissions []authz.Permission
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (r *Role) Snapshot() RoleSnapshot {
	return RoleSnapshot{
		ID:          r.id,
		TenantID:    r.tenantID,
		Name:        r.name,
		Description: r.description,
		Level:       r.level,
		ScopeType:   r.scopeType,
		FullAccess:  r.fullAccess,
		Permissions: slices.Clone(r.permissions),
		CreatedAt:   r.createdAt,
		UpdatedAt:   r.updatedAt,
	}
}

// RehydrateRole rebuilds a Role from stored state. It does not validate.
func RehydrateRole(s RoleSnapshot) *Role {
	perms := slices.Clone(s.Permissions)
	slices.Sort(perms)
	return &Role{
		id:          s.ID,
		tenantID:    s.TenantID,
		name:        s.Name,
		description: s.Description,
		level:       s.Level,
		scopeType:   s.ScopeType,
		fullAccess:  s.FullAccess,
		permissions: perms,
		createdAt:   storable(s.CreatedAt),
		updatedAt:   storable(s.UpdatedAt),
	}
}

// RoleAssignment gives a user a role on one node of the organization.
type RoleAssignment struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	UserID   uuid.UUID
	RoleID   uuid.UUID
	// ScopeID is the node the role is held on; uuid.Nil means the whole
	// company.
	ScopeID uuid.UUID
	// Path locates the node in the organization tree. It is the zero Path
	// for the whole company; otherwise it ends at ScopeID.
	Path      scope.Path
	CreatedAt time.Time
	// CreatedBy is the user who made the assignment; uuid.Nil when it was
	// made through the control plane.
	CreatedBy uuid.UUID
}

// RoleTemplate describes a role a new tenant starts with.
type RoleTemplate struct {
	Name        string
	Description string
	Level       int
	ScopeType   ScopeType
	FullAccess  bool
	Permissions []authz.Permission
}

// DefaultRoles is the role set of a new tenant: the operational hierarchy
// (GPM > Sector GM > Region Supervisor > Camp Manager > Amir), the
// cross-cutting roles and the administrator. It is a starting point; from
// then on the roles are the tenant's own data to rename, change and extend.
func DefaultRoles() []RoleTemplate {
	// Field leads execute and submit; only GPM opens/assigns tasks.
	ops := []authz.Permission{
		authz.TaskReadSubtree, authz.TaskSubmitTest, authz.MediaUpload,
		authz.QMSIssueCreate, authz.QMSIssueReadSubtree, authz.ChecklistSubmit, authz.UserProvisionChild,
	}
	return []RoleTemplate{
		{Name: "Company Admin", Description: "Administers the company's account: users, roles and settings.",
			Level: AdminLevel, ScopeType: ScopeCompany, FullAccess: true},
		{Name: "GPM", Description: "General Project Manager: owns the whole operation; sole task creator/assigner.",
			Level: 10, ScopeType: ScopeCompany,
			Permissions: append(slices.Clone(ops), authz.TaskCreate, authz.TaskAssign,
				authz.AnnouncementPublish, authz.RoleManage, authz.TopologyManage, authz.SeasonManage,
				authz.SLAManage, authz.ProgramImport, authz.TaskVerify, authz.QRManage, authz.QMSIssueManage)},
		{Name: "Sector GM", Description: "General manager of one sector.",
			Level: 20, ScopeType: ScopeSector,
			Permissions: append(slices.Clone(ops), authz.AnnouncementPublish, authz.TaskVerify, authz.QRManage, authz.QMSIssueManage)},
		{Name: "Region Supervisor", Description: "Supervises the camps of one region.",
			Level: 30, ScopeType: ScopeRegion, Permissions: append(slices.Clone(ops), authz.TaskVerify, authz.QRManage, authz.QMSIssueManage)},
		{Name: "Field Test Engineer", Description: "Verifies ready-to-test field work in the field.",
			Level: 35, ScopeType: ScopeRegion,
			Permissions: []authz.Permission{authz.TaskReadSubtree, authz.TaskVerify, authz.ChecklistSubmit}},
		{Name: "Camp Manager", Description: "Manages one camp, its tents and its amirs.",
			Level: 40, ScopeType: ScopeCamp, Permissions: append(slices.Clone(ops), authz.TaskVerify, authz.QRManage, authz.QMSIssueManage)},
		{Name: "QMS Inspector", Description: "Inspects quality and reports issues.",
			Level: 45, ScopeType: ScopeCamp,
			Permissions: []authz.Permission{authz.QMSIssueCreate, authz.QMSIssueReadSubtree, authz.ChecklistSubmit, authz.MediaUpload}},
		// Held once per tent: an amir leads the tents assigned to them and
		// sees the camp around those tents, nothing else of it.
		{Name: "Amir", Description: "Field lead of the tents assigned to them.",
			Level: 50, ScopeType: ScopeTent,
			Permissions: []authz.Permission{authz.TaskReadSubtree, authz.TaskSubmitTest, authz.QMSIssueCreate, authz.ChecklistSubmit, authz.MediaUpload}},
		{Name: "Contractor Admin", Description: "Follows the components and issues of one contractor.",
			Level: 60, ScopeType: ScopeContractor,
			Permissions: []authz.Permission{authz.ContractorSelfRead}},
	}
}

// NewRoleFromTemplate builds a default role for a tenant.
func NewRoleFromTemplate(id, tenantID uuid.UUID, t RoleTemplate, now time.Time) *Role {
	if t.FullAccess {
		return NewAdminRole(id, tenantID, t.Name, t.Description, now)
	}
	perms := slices.Clone(t.Permissions)
	slices.Sort(perms)
	return &Role{
		id:          id,
		tenantID:    tenantID,
		name:        t.Name,
		description: t.Description,
		level:       t.Level,
		scopeType:   t.ScopeType,
		permissions: slices.Compact(perms),
		createdAt:   storable(now),
		updatedAt:   storable(now),
	}
}
